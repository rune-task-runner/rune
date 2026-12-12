package affected

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// GoRunner runs the go command with args and returns its standard output.
// An error carries what the command said.
type GoRunner func(ctx context.Context, args ...string) ([]byte, error)

// GoCandidate is a Go candidate that runs because its own inputs changed
// (contracts/go-adapter.md).
type GoCandidate struct {
	// Root is the project root and Dir the task's working directory, both
	// absolute.
	Root, Dir string
	// Scope is the parameter's value: a variadic's elements, or a scalar's
	// words.
	Scope []string
	// Changes are the changed paths that matched the candidate's own inputs,
	// relative to Root.
	Changes []Change
	// Readonly adds -mod=readonly to every query: the task's GOFLAGS set
	// -mod=mod, with which go list may write go.mod.
	Readonly bool
}

// goManifests are the files whose change runs every package.
var goManifests = []string{"go.mod", "go.sum", "go.work", "go.work.sum"}

// SelectGo chooses the packages of c's scope that its change reaches. A
// whole selection says why every package runs.
func SelectGo(ctx context.Context, run GoRunner, c GoCandidate) PackageSelection {
	sel := PackageSelection{Scope: c.Scope}
	whole := func(r Reason) PackageSelection {
		sel.Whole, sel.WholeReason, sel.Selected = true, &r, nil
		return sel
	}
	if r := checkScope(c.Scope); r != nil {
		return whole(*r)
	}
	for _, ch := range c.Changes {
		if slices.Contains(goManifests, path.Base(ch.Path)) || ch.Path == "vendor/modules.txt" || strings.HasSuffix(ch.Path, "/vendor/modules.txt") {
			return whole(Reason{Code: CodeGoModuleFile, Path: ch.Path})
		}
	}
	list := func(args ...string) ([]byte, error) {
		if c.Readonly {
			args = slices.Insert(args, 1, "-mod=readonly")
		}
		return run(ctx, args...)
	}
	metadata := func(err error) PackageSelection {
		return whole(Reason{Code: CodeGoMetadata, Detail: err.Error()})
	}

	out, err := list("list", "-m", "-json")
	if err != nil {
		return metadata(err)
	}
	var mods []goModule
	if err := decodeAll(out, &mods); err != nil {
		return metadata(err)
	}
	mains := map[string]string{}
	for _, m := range mods {
		if m.Main && m.Dir != "" {
			mains[m.Path] = m.Dir
		}
	}
	if len(mains) == 0 {
		return metadata(errors.New("go list -m names no main module"))
	}

	out, err = list(append([]string{"list", "-e", "-json=ImportPath,Dir,Module,Error", "--"}, c.Scope...)...)
	if err != nil {
		return metadata(err)
	}
	var scope []goPackage
	if err := decodeAll(out, &scope); err != nil {
		return metadata(err)
	}
	inScope := map[string]bool{}
	for _, p := range scope {
		switch {
		case p.Error != nil:
			return whole(Reason{Code: CodeGoMetadata, Package: p.ImportPath, Detail: p.Error.Err})
		case p.Module == nil || mains[p.Module.Path] == "":
			return whole(Reason{Code: CodeGoOtherModule, Package: p.ImportPath})
		}
		inScope[p.ImportPath] = true
	}
	sel.ScopeSize = len(inScope)

	g := goGraph{byPath: map[string]*goPackage{}, byDir: map[string]*goPackage{}}
	for _, dir := range slices.Sorted(maps.Values(mains)) {
		out, err := list("list", "-e", "-json=ImportPath,Dir,Imports,TestImports,XTestImports,IgnoredGoFiles,Error,DepsErrors,Incomplete", "--", filepath.Join(dir, "..."))
		if err != nil {
			return metadata(err)
		}
		var pkgs []goPackage
		if err := decodeAll(out, &pkgs); err != nil {
			return metadata(err)
		}
		for _, p := range pkgs {
			switch {
			case p.Error != nil:
				return whole(Reason{Code: CodeGoMetadata, Package: p.ImportPath, Detail: p.Error.Err})
			case len(p.DepsErrors) > 0:
				return whole(Reason{Code: CodeGoMetadata, Package: p.ImportPath, Detail: p.DepsErrors[0].Err})
			case p.Incomplete:
				return whole(Reason{Code: CodeGoMetadata, Package: p.ImportPath, Detail: "incomplete package metadata"})
			}
			if err := p.addIgnoredImports(); err != nil {
				return whole(Reason{Code: CodeGoMetadata, Package: p.ImportPath, Detail: err.Error()})
			}
			g.byPath[p.ImportPath] = &p
			g.byDir[filepath.Clean(p.Dir)] = &p
		}
	}

	changed := map[string]string{}
	for _, ch := range c.Changes {
		pkg, r := g.mapPath(c.Root, ch, slices.Collect(maps.Values(mains)))
		if r != nil {
			return whole(*r)
		}
		if _, ok := changed[pkg]; !ok {
			changed[pkg] = ch.Path
		}
	}

	for _, p := range g.affected(changed) {
		if inScope[p.ImportPath] {
			p.Arg = goArg(c.Dir, g.byPath[p.ImportPath])
			sel.Selected = append(sel.Selected, p)
		}
	}
	return sel
}

// checkScope refuses a scope it cannot pass on as package patterns.
func checkScope(scope []string) *Reason {
	if len(scope) == 0 {
		return &Reason{Code: CodeGoScope, Detail: "no package pattern"}
	}
	for _, p := range scope {
		if p == "" || strings.HasPrefix(p, "-") || strings.ContainsFunc(p, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return &Reason{Code: CodeGoScope, Detail: strconv.Quote(p)}
		}
	}
	return nil
}

// GoReadonly reports whether a GOFLAGS value sets -mod=mod, with which go
// list may write go.mod and go.sum.
func GoReadonly(goflags string) bool {
	return slices.ContainsFunc(strings.Fields(goflags), func(f string) bool {
		return f == "-mod=mod" || f == "--mod=mod"
	})
}

type goModule struct {
	Path string
	Dir  string
	Main bool
}

type goError struct{ Err string }

type goPackage struct {
	ImportPath     string
	Dir            string
	Module         *goModule
	Imports        []string
	TestImports    []string
	XTestImports   []string
	IgnoredGoFiles []string
	Error          *goError
	DepsErrors     []goError
	Incomplete     bool
}

// addIgnoredImports adds the imports of the files a build constraint
// excludes: a file of another build is still an edge.
func (p *goPackage) addIgnoredImports() error {
	fset := token.NewFileSet()
	for _, name := range p.IgnoredGoFiles {
		f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range f.Imports {
			imp, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if strings.HasSuffix(name, "_test.go") {
				p.TestImports = append(p.TestImports, imp)
			} else {
				p.Imports = append(p.Imports, imp)
			}
		}
	}
	return nil
}

type goGraph struct {
	byPath map[string]*goPackage
	byDir  map[string]*goPackage
}

// mapPath finds the package a changed path belongs to (contracts/go-adapter.md,
// "Mapping a path").
func (g goGraph) mapPath(root string, ch Change, moduleDirs []string) (string, *Reason) {
	unmapped := &Reason{Code: CodeGoUnmapped, Path: ch.Path}
	// A submodule stands for every path under it, which can hold packages
	// of its own: the package above it is not the one that changed.
	if ch.Kind == KindSubmodule {
		return "", unmapped
	}
	abs := filepath.Join(root, filepath.FromSlash(ch.Path))
	dir := filepath.Dir(abs)
	if strings.HasSuffix(ch.Path, ".go") && !goIgnoredDir(ch.Path) {
		if p := g.byDir[dir]; p != nil {
			return p.ImportPath, nil
		}
		if ch.Kind == KindDeleted {
			return "", &Reason{Code: CodeGoRemoved, Path: ch.Path}
		}
		return "", unmapped
	}
	for {
		if p := g.byDir[dir]; p != nil {
			return p.ImportPath, nil
		}
		if slices.Contains(moduleDirs, dir) {
			return "", unmapped
		}
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return "", unmapped
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", unmapped
		}
		dir = parent
	}
}

// goIgnoredDir reports whether a directory on a path is one the go command
// skips: testdata, or one whose name starts with _ or a dot.
func goIgnoredDir(p string) bool {
	dirs := strings.Split(p, "/")
	return slices.ContainsFunc(dirs[:len(dirs)-1], func(d string) bool {
		return d == "testdata" || strings.HasPrefix(d, "_") || strings.HasPrefix(d, ".")
	})
}

// affected lists, in import path order, the changed packages, those that
// import one, transitively, and those whose tests import one of these.
func (g goGraph) affected(changed map[string]string) []Package {
	importers := map[string][]string{}
	for _, p := range g.byPath {
		for _, imp := range slices.Compact(slices.Sorted(slices.Values(p.Imports))) {
			importers[imp] = append(importers[imp], p.ImportPath)
		}
	}
	why := map[string]Reason{}
	var queue []string
	for _, pkg := range slices.Sorted(maps.Keys(changed)) {
		why[pkg] = Reason{Code: CodeChanged, Path: changed[pkg]}
		queue = append(queue, pkg)
	}
	for len(queue) > 0 {
		pkg := queue[0]
		queue = queue[1:]
		for _, imp := range slices.Sorted(slices.Values(importers[pkg])) {
			if _, ok := why[imp]; !ok {
				why[imp] = Reason{Code: CodeImports, Package: pkg}
				queue = append(queue, imp)
			}
		}
	}
	reached := slices.Sorted(maps.Keys(why))
	for _, p := range g.byPath {
		if _, ok := why[p.ImportPath]; ok {
			continue
		}
		tests := slices.Concat(p.TestImports, p.XTestImports)
		for _, r := range reached {
			if slices.Contains(tests, r) {
				why[p.ImportPath] = Reason{Code: CodeTestsImport, Package: r}
				break
			}
		}
	}
	out := make([]Package, 0, len(why))
	for _, pkg := range slices.Sorted(maps.Keys(why)) {
		out = append(out, Package{ImportPath: pkg, Reasons: []Reason{why[pkg]}})
	}
	return out
}

// goArg is how a package is passed: relative to the task's working
// directory, else by import path.
func goArg(dir string, p *goPackage) string {
	rel, err := filepath.Rel(dir, p.Dir)
	switch {
	case err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)):
		return p.ImportPath
	case rel == ".":
		return "."
	}
	return "./" + filepath.ToSlash(rel)
}

// decodeAll decodes the stream of JSON objects go list prints.
func decodeAll[T any](out []byte, into *[]T) error {
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var v T
		switch err := dec.Decode(&v); {
		case errors.Is(err, io.EOF):
			return nil
		case err != nil:
			return fmt.Errorf("cannot read go list output: %w", err)
		}
		*into = append(*into, v)
	}
}
