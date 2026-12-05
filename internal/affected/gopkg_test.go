package affected

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// goFake answers go list from a module laid out in memory: dirs maps a
// package's directory under root to its import path and imports.
type goFake struct {
	root     string
	modules  []goModule
	pkgs     []goPackage
	scope    []string // import paths the scope query returns
	scopeErr map[string]string
	fail     map[string]error // by the query's first distinctive flag
	calls    [][]string
}

func (f *goFake) run(_ context.Context, args ...string) ([]byte, error) {
	f.calls = append(f.calls, args)
	key := strings.Join(args, " ")
	for k, err := range f.fail {
		if strings.Contains(key, k) {
			return nil, err
		}
	}
	var out []byte
	emit := func(v any) {
		b, _ := json.Marshal(v)
		out = append(out, b...)
		out = append(out, '\n')
	}
	switch {
	case slices.Contains(args, "-m"):
		for _, m := range f.modules {
			emit(m)
		}
	case strings.Contains(key, "-json=ImportPath,Dir,Module,Error"):
		for _, ip := range f.scope {
			p := goPackage{ImportPath: ip, Dir: f.dirOf(ip), Module: &goModule{Path: modOf(ip)}}
			if msg, ok := f.scopeErr[ip]; ok {
				p.Error = &goError{Err: msg}
			}
			emit(p)
		}
	default:
		for _, p := range f.pkgs {
			emit(p)
		}
	}
	return out, nil
}

func (f *goFake) dirOf(ip string) string {
	for _, p := range f.pkgs {
		if p.ImportPath == ip {
			return p.Dir
		}
	}
	return ""
}

func modOf(ip string) string {
	if strings.HasPrefix(ip, "m/") || ip == "m" {
		return "m"
	}
	return strings.SplitN(ip, "/", 2)[0]
}

// newGoFake is module m in a temporary root: a, b imports a, c's tests
// import b, d, e's external tests import c, f imports a through a file a
// build constraint excludes.
func newGoFake(t *testing.T) *goFake {
	t.Helper()
	root := t.TempDir()
	write(t, filepath.Join(root, "go.mod"), "module m\n")
	write(t, filepath.Join(root, "f", "tagged.go"), "//go:build integration\n\npackage f\n\nimport \"m/a\"\n")
	write(t, filepath.Join(root, "f", "tagged_test.go"), "//go:build integration\n\npackage f\n\nimport \"m/d\"\n")
	write(t, filepath.Join(root, "nested", "go.mod"), "module n\n")
	dir := func(d string) string { return filepath.Join(root, d) }
	f := &goFake{
		root:    root,
		modules: []goModule{{Path: "m", Dir: root, Main: true}, {Path: "golang.org/x/dep", Dir: "/mod/dep"}},
		pkgs: []goPackage{
			{ImportPath: "m/a", Dir: dir("a"), Imports: []string{"fmt"}},
			{ImportPath: "m/b", Dir: dir("b"), Imports: []string{"m/a", "m/a"}},
			{ImportPath: "m/c", Dir: dir("c"), TestImports: []string{"m/b"}},
			{ImportPath: "m/d", Dir: dir("d")},
			{ImportPath: "m/e", Dir: dir("e"), XTestImports: []string{"m/c"}},
			{ImportPath: "m/f", Dir: dir("f"), IgnoredGoFiles: []string{"tagged.go", "tagged_test.go"}},
			{ImportPath: "m/g", Dir: dir("g"), Imports: []string{"m/f"}},
		},
	}
	for _, p := range f.pkgs {
		f.scope = append(f.scope, p.ImportPath)
	}
	return f
}

func (f *goFake) candidate(paths ...string) GoCandidate {
	c := GoCandidate{Root: f.root, Dir: f.root, Scope: []string{"./..."}}
	for _, p := range paths {
		kind := KindModified
		if rest, ok := strings.CutPrefix(p, "-"); ok {
			p, kind = rest, KindDeleted
		}
		c.Changes = append(c.Changes, Change{Path: p, Kind: kind})
	}
	return c
}

func selected(sel PackageSelection) []string {
	var out []string
	for _, p := range sel.Selected {
		out = append(out, p.Arg+" "+p.Reasons[0].Text())
	}
	return out
}

// Spec 065 FR-017 to FR-019, contracts/go-adapter.md: the changed packages,
// those that import them, and those whose tests import one of these.
func TestSelectGoAffectedSet(t *testing.T) {
	f := newGoFake(t)
	sel := SelectGo(context.Background(), f.run, f.candidate("a/a.go"))
	want := []string{
		"./a changed: a/a.go",
		"./b imports m/a",
		"./c tests import m/b",
		"./f imports m/a",
		"./g imports m/f",
	}
	if got := selected(sel); !slices.Equal(got, want) || sel.Whole || sel.ScopeSize != 7 {
		t.Errorf("selected %v (whole %v, scope %d), want %v", got, sel.Whole, sel.ScopeSize, want)
	}

	// Tests are one hop: e's tests import c, whose own code did not change.
	if got := selected(SelectGo(context.Background(), f.run, f.candidate("b/b.go"))); !slices.Equal(got, []string{"./b changed: b/b.go", "./c tests import m/b"}) {
		t.Errorf("b: %v", got)
	}
	// An excluded test file's import is a test edge.
	if got := selected(SelectGo(context.Background(), f.run, f.candidate("d/d.go"))); !slices.Equal(got, []string{"./d changed: d/d.go", "./f tests import m/d"}) {
		t.Errorf("d: %v", got)
	}
	// External tests.
	if got := selected(SelectGo(context.Background(), f.run, f.candidate("c/c.go"))); !slices.Equal(got, []string{"./c changed: c/c.go", "./e tests import m/c"}) {
		t.Errorf("c: %v", got)
	}
}

// Mapping: walking up for data files, never for a .go file, testdata and
// ignored directories, nested modules, removed packages.
func TestSelectGoMapping(t *testing.T) {
	f := newGoFake(t)
	cases := []struct {
		path string
		want string // the first selected package, or a whole reason
	}{
		{"a/testdata/in.txt", "./a"},
		{"a/deep/embed/x.json", "./a"},
		{"a/testdata/fixture.go", "./a"},
		{"a/_skip/x.go", "./a"},
		{"a/.hidden/x.go", "./a"},
		{"a/sub/x.go", CodeGoUnmapped},
		{"-gone/x.go", CodeGoRemoved},
		{"-a/old.go", "./a"},
		{"nested/x.txt", CodeGoUnmapped},
		{"README.md", CodeGoUnmapped},
	}
	for _, c := range cases {
		sel := SelectGo(context.Background(), f.run, f.candidate(c.path))
		got := ""
		switch {
		case sel.Whole:
			got = sel.WholeReason.Code
		case len(sel.Selected) > 0:
			got = sel.Selected[0].Arg
		}
		if got != c.want {
			t.Errorf("%s: %q, want %q", c.path, got, c.want)
		}
	}

	// A submodule under a package may hold packages the package above it
	// does not stand for.
	cand := f.candidate("a/vendored")
	cand.Changes[0].Kind = KindSubmodule
	if sel := SelectGo(context.Background(), f.run, cand); !sel.Whole || sel.WholeReason.Code != CodeGoUnmapped {
		t.Errorf("a submodule: %+v", sel)
	}
}

// Every doubt runs the whole scope with its reason.
func TestSelectGoWhole(t *testing.T) {
	boom := errors.New("go: boom")
	cases := []struct {
		name  string
		edit  func(*goFake, *GoCandidate)
		code  string
		calls int
	}{
		{"go.mod", func(_ *goFake, c *GoCandidate) { c.Changes[0].Path = "go.mod" }, CodeGoModuleFile, 0},
		{"go.work.sum", func(_ *goFake, c *GoCandidate) { c.Changes[0].Path = "sub/go.work.sum" }, CodeGoModuleFile, 0},
		{"vendor", func(_ *goFake, c *GoCandidate) { c.Changes[0].Path = "vendor/modules.txt" }, CodeGoModuleFile, 0},
		{"empty scope", func(_ *goFake, c *GoCandidate) { c.Scope = nil }, CodeGoScope, 0},
		{"flag scope", func(_ *goFake, c *GoCandidate) { c.Scope = []string{"-exec=evil"} }, CodeGoScope, 0},
		{"blank scope", func(_ *goFake, c *GoCandidate) { c.Scope = []string{""} }, CodeGoScope, 0},
		{"spaced scope", func(_ *goFake, c *GoCandidate) { c.Scope = []string{"./a ./b"} }, CodeGoScope, 0},
		{"modules fail", func(f *goFake, _ *GoCandidate) { f.fail = map[string]error{"-m": boom} }, CodeGoMetadata, 1},
		{"no main module", func(f *goFake, _ *GoCandidate) { f.modules = f.modules[1:] }, CodeGoMetadata, 1},
		{"scope fails", func(f *goFake, _ *GoCandidate) { f.fail = map[string]error{"Module,Error": boom} }, CodeGoMetadata, 2},
		{"scope error", func(f *goFake, _ *GoCandidate) { f.scopeErr = map[string]string{"m/b": "no Go files"} }, CodeGoMetadata, 2},
		{"other module", func(f *goFake, _ *GoCandidate) { f.scope = append(f.scope, "golang.org/x/dep") }, CodeGoOtherModule, 2},
		{"standard library", func(f *goFake, _ *GoCandidate) { f.scope = append(f.scope, "fmt") }, CodeGoOtherModule, 2},
		{"graph fails", func(f *goFake, _ *GoCandidate) { f.fail = map[string]error{"IgnoredGoFiles": boom} }, CodeGoMetadata, 3},
		{"package error", func(f *goFake, _ *GoCandidate) { f.pkgs[1].Error = &goError{Err: "bad"} }, CodeGoMetadata, 3},
		{"deps error", func(f *goFake, _ *GoCandidate) { f.pkgs[1].DepsErrors = []goError{{Err: "missing"}} }, CodeGoMetadata, 3},
		{"incomplete", func(f *goFake, _ *GoCandidate) { f.pkgs[1].Incomplete = true }, CodeGoMetadata, 3},
		{"unparsable ignored file", func(f *goFake, _ *GoCandidate) { f.pkgs[0].IgnoredGoFiles = []string{"missing.go"} }, CodeGoMetadata, 3},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newGoFake(t)
			cand := f.candidate("a/a.go")
			c.edit(f, &cand)
			sel := SelectGo(context.Background(), f.run, cand)
			if !sel.Whole || sel.WholeReason == nil || sel.WholeReason.Code != c.code || sel.Selected != nil {
				t.Fatalf("selection %+v, want whole with %s", sel, c.code)
			}
			if len(f.calls) != c.calls {
				t.Errorf("%d queries, want %d", len(f.calls), c.calls)
			}
			if !slices.Equal(sel.Scope, cand.Scope) {
				t.Errorf("scope %v", sel.Scope)
			}
		})
	}
	t.Run("undecodable output", func(t *testing.T) {
		run := func(context.Context, ...string) ([]byte, error) { return []byte("{not json"), nil }
		sel := SelectGo(context.Background(), run, GoCandidate{Scope: []string{"./..."}, Changes: []Change{{Path: "a.go"}}})
		if !sel.Whole || sel.WholeReason.Code != CodeGoMetadata || !strings.Contains(sel.WholeReason.Detail, "cannot read go list output") {
			t.Errorf("selection %+v", sel)
		}
	})
}

// The scope bounds the selection, and the queries ask for what they need.
func TestSelectGoScopeAndQueries(t *testing.T) {
	f := newGoFake(t)
	f.scope = []string{"m/b", "m/d"}
	cand := f.candidate("a/a.go")
	cand.Scope = []string{"./b", "./d"}
	cand.Readonly = true
	sel := SelectGo(context.Background(), f.run, cand)
	if got := selected(sel); !slices.Equal(got, []string{"./b imports m/a"}) || sel.ScopeSize != 2 {
		t.Errorf("selected %v of %d", got, sel.ScopeSize)
	}
	want := [][]string{
		{"list", "-mod=readonly", "-m", "-json"},
		{"list", "-mod=readonly", "-e", "-json=ImportPath,Dir,Module,Error", "--", "./b", "./d"},
		{"list", "-mod=readonly", "-e", "-json=ImportPath,Dir,Imports,TestImports,XTestImports,IgnoredGoFiles,Error,DepsErrors,Incomplete", "--", filepath.Join(f.root, "...")},
	}
	if !slices.EqualFunc(f.calls, want, slices.Equal) {
		t.Errorf("queries\n got %q\nwant %q", f.calls, want)
	}

	f.calls = nil
	cand = f.candidate("d/d.go")
	cand.Scope = []string{"./a"}
	f.scope = []string{"m/a"}
	if sel := SelectGo(context.Background(), f.run, cand); sel.Whole || len(sel.Selected) != 0 || sel.ScopeSize != 1 {
		t.Errorf("no package in scope: %+v", sel)
	}
}

func TestGoArg(t *testing.T) {
	root := filepath.FromSlash("/w/m")
	for dir, want := range map[string]string{
		"/w/m":       ".",
		"/w/m/a":     "./a",
		"/w/m/a/b/c": "./a/b/c",
		"/w/other":   "x/p",
	} {
		if got := goArg(root, &goPackage{ImportPath: "x/p", Dir: filepath.FromSlash(dir)}); got != want {
			t.Errorf("goArg(%s) = %q, want %q", dir, got, want)
		}
	}
}

func TestGoReadonly(t *testing.T) {
	for flags, want := range map[string]bool{
		"":                      false,
		"-mod=mod":              true,
		"-tags=x --mod=mod":     true,
		"-mod=readonly":         false,
		"-mod=vendor -race":     false,
		"-modfile=mod -mod=mod": true,
	} {
		if got := GoReadonly(flags); got != want {
			t.Errorf("GoReadonly(%q) = %v", flags, got)
		}
	}
}

func TestGoIgnoredDir(t *testing.T) {
	for p, want := range map[string]bool{
		"a/b.go":            false,
		"a/testdata/b.go":   true,
		"_x/b.go":           true,
		"a/.git/b.go":       true,
		"testdata.go":       false,
		"a/_b.go":           false,
		"a/testdatax/b.go":  false,
		"deep/a/_gen/x.go":  true,
		".github/x/tool.go": true,
	} {
		if got := goIgnoredDir(p); got != want {
			t.Errorf("goIgnoredDir(%q) = %v", p, got)
		}
	}
}

// A file with no package of its own, read from disk.
func TestAddIgnoredImports(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "x.go"), "package x\n\nimport (\n\t\"m/a\"\n\tb \"m/b\"\n)\n")
	write(t, filepath.Join(dir, "x_test.go"), "package x\n\nimport \"m/c\"\n")
	p := goPackage{Dir: dir, IgnoredGoFiles: []string{"x.go", "x_test.go"}}
	if err := p.addIgnoredImports(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Imports, []string{"m/a", "m/b"}) || !slices.Equal(p.TestImports, []string{"m/c"}) {
		t.Errorf("imports %v, test imports %v", p.Imports, p.TestImports)
	}
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte("not go"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (&goPackage{Dir: dir, IgnoredGoFiles: []string{"x.go"}}).addIgnoredImports(); err == nil {
		t.Error("a file that does not parse gave no error")
	}
}
