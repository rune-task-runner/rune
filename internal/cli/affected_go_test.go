package cli

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/affected"
)

const goRunefile = `[cache(inputs=["gen/**"])]
gen:
    @true

[affected("go", packages="pkgs")]
[cache(inputs=["**/*.go", "**/testdata/**", "**/*.json", "go.mod", "go.sum", "go.work", "go.work.sum"])]
test pkgs="./...":
    @echo "go test -count=1 {{pkgs}}" > test.done

[affected("go", packages="pkgs")]
[cache(inputs=["**/*.go"])]
generated +pkgs: gen
    @true

[affected("go", packages="pkgs")]
[cache(inputs=["**/*.go"])]
[env("GOFLAGS", "-mod=mod")]
modmod pkgs="./...":
    @true
`

// goModule is the example module of spec 065: b imports a, the tests of c
// import b, d stands alone, e embeds a file, f reaches a only through a
// file a build constraint excludes.
func goModule() map[string]string {
	return map[string]string{
		"go.mod":            "module m\n\ngo 1.22\n",
		"a/a.go":            "package a\n\nfunc A() int { return 1 }\n",
		"a/testdata/in.txt": "x\n",
		"b/b.go":            "package b\n\nimport \"m/a\"\n\nfunc B() int { return a.A() }\n",
		"c/c.go":            "package c\n\nfunc C() int { return 3 }\n",
		"c/c_test.go":       "package c\n\nimport (\n\t\"testing\"\n\n\t\"m/b\"\n)\n\nfunc TestC(t *testing.T) { _ = b.B() }\n",
		"d/d.go":            "package d\n\nfunc D() int { return 4 }\n",
		"e/e.go":            "package e\n\nimport _ \"embed\"\n\n//go:embed data/e.json\nvar data string\n\nfunc E() string { return data }\n",
		"e/data/e.json":     "{}\n",
		"f/f.go":            "package f\n\nfunc F() int { return 6 }\n",
		"f/tagged.go":       "//go:build integration\n\npackage f\n\nimport \"m/a\"\n\nvar _ = a.A\n",
		"internal/i/i.go":   "package i\n\nimport \"m/a\"\n\nvar _ = a.A\n",
	}
}

func goProject(t *testing.T, files map[string]string) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	return affectedProject(t, goRunefile, files)
}

// manifests reads the module files a query must never write.
func manifests(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && slices.Contains([]string{"go.mod", "go.sum", "go.work", "go.work.sum"}, d.Name()) {
			b, _ := os.ReadFile(path)
			out[path] = string(b)
		}
		return nil
	})
	return out
}

func goDecision(t *testing.T, dir string, args ...string) affected.Decision {
	t.Helper()
	before := manifests(t, dir)
	r := preview(t, dir, args...)
	if after := manifests(t, dir); !maps.Equal(before, after) {
		t.Errorf("a module file changed:\nbefore %v\nafter  %v", before, after)
	}
	if len(r.Decisions) != 1 {
		t.Fatalf("decisions %+v", r.Decisions)
	}
	return r.Decisions[0]
}

func packageArgs(d affected.Decision) []string {
	if d.Packages == nil {
		return nil
	}
	var out []string
	for _, p := range d.Packages.Selected {
		out = append(out, p.Arg)
	}
	return out
}

// Spec 065 US4, FR-017 to FR-021: the packages a change reaches, through
// imports, test imports, testdata, embedded files and excluded files.
func TestAffectedGoPackages(t *testing.T) {
	cases := []struct {
		path string
		want []string
	}{
		{"a/a.go", []string{"./a", "./b", "./c", "./f", "./internal/i"}},
		{"a/testdata/in.txt", []string{"./a", "./b", "./c", "./f", "./internal/i"}},
		{"d/d.go", []string{"./d"}},
		{"e/data/e.json", []string{"./e"}},
		{"c/c_test.go", []string{"./c"}},
	}
	for _, c := range cases {
		t.Run(c.path, func(t *testing.T) {
			dir := goProject(t, goModule())
			old, _ := os.ReadFile(filepath.Join(dir, c.path))
			change(t, dir, c.path, string(old)+"\n")
			d := goDecision(t, dir, "test")
			if got := packageArgs(d); !d.Run || d.Packages.Whole || !slices.Equal(got, c.want) {
				t.Errorf("packages %v (whole %+v), want %v", got, d.Packages, c.want)
			}
			if d.Packages.ScopeSize != 7 {
				t.Errorf("scope size %d", d.Packages.ScopeSize)
			}
		})
	}
}

// The narrowed value is what the body runs with: one word per package for a
// scalar, joined, the rest of the body as written.
func TestAffectedGoRunsNarrowed(t *testing.T) {
	dir := goProject(t, goModule())
	change(t, dir, "d/d.go", "package d\n\nfunc D() int { return 5 }\n")
	_, stderr, err := runAffected(t, dir, AffectedFlags{}, Options{}, "test")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	body, _ := os.ReadFile(filepath.Join(dir, "test.done"))
	if string(body) != "go test -count=1 ./d\n" {
		t.Errorf("the body ran %q", body)
	}
	if !strings.Contains(stderr, "affected: ran 1 of 7 packages") {
		t.Errorf("stderr %s", stderr)
	}
	// The narrowed run's cache record is not the whole scope's.
	stderr, err = runReceipts(t, dir, Options{}, "test")
	if body, _ := os.ReadFile(filepath.Join(dir, "test.done")); err != nil || string(body) != "go test -count=1 ./...\n" {
		t.Errorf("the whole scope was a cache hit: %v, ran %q\n%s", err, body, stderr)
	}
}

// Every doubt runs the whole scope, and says why.
func TestAffectedGoWholeScope(t *testing.T) {
	cases := []struct {
		name string
		edit func(t *testing.T, dir string)
		args []string
		code string
	}{
		{"go.mod", func(t *testing.T, dir string) { change(t, dir, "go.mod", "module m\n\ngo 1.22\n\n") }, []string{"test"}, affected.CodeGoModuleFile},
		// A syntax error after the imports is the tests' to report: go list
		// reads imports only. A package that cannot load is metadata's.
		{"a package that cannot load", func(t *testing.T, dir string) { change(t, dir, "b/b.go", "package b\n\nimport _ \"m/nope\"\n") }, []string{"test"}, affected.CodeGoMetadata},
		{"a module not downloaded", func(t *testing.T, dir string) {
			change(t, dir, "go.mod", "module m\n\ngo 1.22\n\nrequire example.com/missing v1.0.0\n")
			gitIn(t, dir, "commit", "-qam", "require")
			change(t, dir, "d/d.go", "package d\n\nimport _ \"example.com/missing\"\n")
		}, []string{"test"}, affected.CodeGoMetadata},
		{"a nested module", func(t *testing.T, dir string) {
			change(t, dir, "nested/go.mod", "module n\n")
			change(t, dir, "nested/n.go", "package n\n")
		}, []string{"test"}, affected.CodeGoUnmapped},
		{"a removed package", func(t *testing.T, dir string) { gitIn(t, dir, "rm", "-q", "d/d.go") }, []string{"test"}, affected.CodeGoRemoved},
		{"through a prerequisite", func(t *testing.T, dir string) { change(t, dir, "gen/x", "x\n") }, []string{"generated", "./..."}, affected.CodeGoPrerequisite},
		{"a scope outside the module", func(t *testing.T, dir string) { change(t, dir, "d/d.go", "package d\n") }, []string{"test", "fmt"}, affected.CodeGoOtherModule},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := goProject(t, goModule())
			c.edit(t, dir)
			d := goDecision(t, dir, c.args...)
			if !d.Run || d.Packages == nil || !d.Packages.Whole || d.Packages.WholeReason.Code != c.code {
				t.Errorf("decision %+v, packages %+v", d, d.Packages)
			}
		})
	}
}

// A project reached through a symlink and run from a subdirectory is still
// narrowed: go names its directories by their real path, whatever PWD says.
func TestAffectedGoThroughSymlink(t *testing.T) {
	dir := goProject(t, goModule())
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("no symlink: %v", err)
	}
	change(t, dir, "d/d.go", "package d\n\nfunc D() int { return 5 }\n")
	cwd := filepath.Join(link, "d")
	t.Setenv("PWD", cwd)
	stdout, stderr, err := runAffected(t, cwd, AffectedFlags{DryRun: true, JSON: true}, Options{}, "test")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	var r affected.Report
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, stdout)
	}
	if len(r.Decisions) != 1 {
		t.Fatalf("decisions %+v", r.Decisions)
	}
	d := r.Decisions[0]
	if got := packageArgs(d); !d.Run || d.Packages == nil || d.Packages.Whole || !slices.Equal(got, []string{"./d"}) {
		t.Errorf("packages %v, decision %+v", got, d.Packages)
	}
}

// A user's scope bounds the selection; a change that reaches nothing in it
// skips the task.
func TestAffectedGoScope(t *testing.T) {
	dir := goProject(t, goModule())
	change(t, dir, "a/a.go", "package a\n\nfunc A() int { return 2 }\n")
	d := goDecision(t, dir, "test", "./internal/...")
	if got := packageArgs(d); !slices.Equal(got, []string{"./internal/i"}) || d.Packages.ScopeSize != 1 {
		t.Errorf("packages %v of %d", got, d.Packages.ScopeSize)
	}
	d = goDecision(t, dir, "generated", "./d", "./e")
	if d.Run || d.Reasons[0].Code != affected.CodeNoPackageInScope || d.Packages == nil || d.Packages.ScopeSize != 2 {
		t.Errorf("decision %+v", d)
	}
	r := preview(t, dir, "generated", "./d", "./e")
	if r.Unit != affected.UnitPackages || r.Ran != 0 || r.Of != 2 {
		t.Errorf("report %d of %d %s", r.Ran, r.Of, r.Unit)
	}
	// A variadic gets one element per package.
	d = goDecision(t, dir, "generated", "./a", "./b", "./d")
	if got := packageArgs(d); !slices.Equal(got, []string{"./a", "./b"}) {
		t.Errorf("variadic %v", got)
	}
}

// A narrowed value the parameter's type refuses runs the whole scope, which
// binding accepted; one it allows still narrows.
func TestAffectedGoEnumScope(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	dir := affectedProject(t, `[affected("go", packages="pkgs")]
[cache(inputs=["**/*.go"])]
test pkgs:enum("./...","./d")="./...":
    @true

[affected("go", packages="pkgs")]
[cache(inputs=["**/*.go"])]
each +pkgs:enum("./...","./d"):
    @true
`, goModule())
	change(t, dir, "c/c.go", "package c\n\nfunc C() int { return 4 }\n")
	for _, args := range [][]string{{"test"}, {"each", "./..."}} {
		d := goDecision(t, dir, args...)
		if !d.Run || d.Packages == nil || !d.Packages.Whole || d.Packages.WholeReason.Code != affected.CodeGoScope {
			t.Errorf("%v: decision %+v, packages %+v", args, d, d.Packages)
		}
	}
	change(t, dir, "c/c.go", "package c\n\nfunc C() int { return 3 }\n")
	change(t, dir, "d/d.go", "package d\n\nfunc D() int { return 5 }\n")
	if d := goDecision(t, dir, "each", "./..."); d.Packages == nil || d.Packages.Whole || !slices.Equal(packageArgs(d), []string{"./d"}) {
		t.Errorf("an allowed value: %+v", d.Packages)
	}
}

// GOFLAGS=-mod=mod would let go list write go.mod; the queries override it.
func TestAffectedGoModMod(t *testing.T) {
	files := goModule()
	files["d/d.go"] = "package d\n\nimport _ \"golang.org/x/notthere\"\n"
	dir := goProject(t, files)
	change(t, dir, "a/a.go", "package a\n\nfunc A() int { return 9 }\n")
	d := goDecision(t, dir, "modmod")
	if d.Packages == nil || !d.Packages.Whole || d.Packages.WholeReason.Code != affected.CodeGoMetadata {
		t.Errorf("packages %+v", d.Packages)
	}
}

// A workspace's modules are all main modules.
func TestAffectedGoWorkspace(t *testing.T) {
	files := map[string]string{
		"go.work":      "go 1.22\n\nuse (\n\t./one\n\t./two\n)\n",
		"one/go.mod":   "module one\n\ngo 1.22\n",
		"one/o.go":     "package one\n\nfunc O() int { return 1 }\n",
		"two/go.mod":   "module two\n\ngo 1.22\n\nrequire one v0.0.0\n",
		"two/t.go":     "package two\n\nimport \"one\"\n\nvar _ = one.O\n",
		"three/go.mod": "module three\n\ngo 1.22\n",
		"three/x.go":   "package three\n",
	}
	dir := goProject(t, files)
	change(t, dir, "one/o.go", "package one\n\nfunc O() int { return 2 }\n")
	d := goDecision(t, dir, "test", "./one/... ./two/...")
	if got := packageArgs(d); !slices.Equal(got, []string{"./one", "./two"}) {
		t.Errorf("packages %v (%+v)", got, d.Packages)
	}
}

func TestGoErrorText(t *testing.T) {
	err := goError([]string{"list", "-m", "-json"}, os.ErrNotExist, "  go: no main module\n")
	if err.Error() != "go list -m: go: no main module" {
		t.Errorf("error %q", err)
	}
	if err := goError([]string{"list", "-m"}, os.ErrNotExist, ""); err.Error() != "go list -m: file does not exist" {
		t.Errorf("error %q", err)
	}
}

// The runner caps what go prints.
func TestGoRunnerCap(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	e := &engine{workDir: t.TempDir(), env: os.Environ()}
	run, readonly := e.goRunner(parseRunefile(t, "t:\n    @true\n").Tasks[0])
	if readonly {
		t.Error("readonly without -mod=mod")
	}
	out, err := run(t.Context(), "env", "GOPROXY")
	if err != nil || !bytes.Equal(bytes.TrimSpace(out), []byte("off")) {
		t.Errorf("GOPROXY = %q, %v", out, err)
	}
	if _, err := run(t.Context(), "nonsense", "command"); err == nil || !strings.Contains(err.Error(), "go nonsense command") {
		t.Errorf("error %v", err)
	}
}
