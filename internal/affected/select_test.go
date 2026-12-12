package affected

import (
	"slices"
	"testing"
)

func changed(paths ...string) ChangeSet {
	cs := ChangeSet{Baseline: Baseline{Kind: BaselineHead, Commit: "c", Head: "c"}}
	for _, p := range paths {
		cs.Changes = append(cs.Changes, Change{Path: p, Kind: KindModified, Origins: []string{OriginWorktree}})
	}
	return cs
}

func cand(task string, closure ...string) Candidate {
	return Candidate{Task: task, Args: map[string]any{}, Closure: append([]string{task}, closure...)}
}

func node(name string, patterns ...string) Node {
	return Node{Name: name, Inputs: Inputs{Patterns: patterns}}
}

type verdict struct {
	run     bool
	reasons []Reason
}

func verdicts(ds []Decision) []verdict {
	out := make([]verdict, len(ds))
	for i, d := range ds {
		out[i] = verdict{d.Run, d.Reasons}
	}
	return out
}

func checkDecisions(t *testing.T, got []Decision, want ...verdict) {
	t.Helper()
	g := verdicts(got)
	if len(g) != len(want) {
		t.Fatalf("%d decisions, want %d: %+v", len(g), len(want), g)
	}
	for i := range want {
		if g[i].run != want[i].run || !slices.Equal(g[i].reasons, want[i].reasons) {
			t.Errorf("decision %d = %+v, want %+v", i, g[i], want[i])
		}
	}
}

var nodes = map[string]Node{
	"web-test": node("web-test", "web/**"),
	"api-test": node("api-test", "api/**"),
	"lint":     node("lint", "**/*.js"),
	"build":    node("build", "src/**"),
	"test":     node("test", "test/**"),
	"notify":   node("notify", "notify/**"),
	"diagnose": node("diagnose", "diag/**"),
	"bare":     {Name: "bare", Inputs: Inputs{Unknown: &Reason{Code: CodeNoInputs}}},
	"ignored":  {Name: "ignored", Inputs: Inputs{Patterns: []string{"gen/**"}, Unknown: &Reason{Code: CodeIgnoredInput, Detail: "gen/x.js"}}},
}

// Spec 065 US1, FR-010, FR-015: a change runs the tasks whose inputs it
// touches and skips the others, saying why.
func TestSelectDirect(t *testing.T) {
	got := Select(changed("web/app.js"), nil, []Candidate{cand("web-test"), cand("api-test"), cand("lint")}, nodes)
	checkDecisions(t, got,
		verdict{true, []Reason{{Code: CodeInput, Path: "web/app.js", Pattern: "web/**"}}},
		verdict{false, []Reason{{Code: CodeNoInputChanged}}},
		verdict{true, []Reason{{Code: CodeInput, Path: "web/app.js", Pattern: "**/*.js"}}},
	)
	if got[0].Task != "web-test" || got[0].Args == nil {
		t.Errorf("decision names %q, args %v", got[0].Task, got[0].Args)
	}
}

// A deleted path still matches: it is a changed path, not a file on disk.
func TestSelectDeletedPath(t *testing.T) {
	cs := changed()
	cs.Changes = []Change{{Path: "api/old.go", Kind: KindDeleted, Origins: []string{OriginIndex}}}
	got := Select(cs, nil, []Candidate{cand("api-test")}, nodes)
	checkDecisions(t, got, verdict{true, []Reason{{Code: CodeInput, Path: "api/old.go", Pattern: "api/**"}}})
}

// FR-011: a change to a task the run includes, a dependency or a hook, runs
// the candidate, and the reason names the task it came through.
func TestSelectThroughClosure(t *testing.T) {
	cands := []Candidate{cand("test", "build", "notify", "diagnose")}
	for path, via := range map[string]string{"src/main.c": "build", "notify/x": "notify", "diag/y": "diagnose"} {
		got := Select(changed(path), nil, cands, nodes)
		checkDecisions(t, got, verdict{true, []Reason{{Code: CodeInput, Path: path, Pattern: nodes[via].Inputs.Patterns[0], Via: via}}})
	}
	got := Select(changed("test/a_test.c"), nil, cands, nodes)
	checkDecisions(t, got, verdict{true, []Reason{{Code: CodeInput, Path: "test/a_test.c", Pattern: "test/**"}}})
}

// FR-012, R10: a task that cannot be judged runs, even when nothing changed,
// and a task of its closure that cannot be judged runs it too.
func TestSelectUnknown(t *testing.T) {
	got := Select(changed(), nil, []Candidate{cand("bare"), cand("test", "bare"), cand("api-test")}, nodes)
	checkDecisions(t, got,
		verdict{true, []Reason{{Code: CodeNoInputs}}},
		verdict{true, []Reason{{Code: CodeNoInputs, Via: "bare"}}},
		verdict{false, []Reason{{Code: CodeNoChange}}},
	)
	got = Select(changed("gen/a.js"), nil, []Candidate{cand("ignored")}, nodes)
	checkDecisions(t, got, verdict{true, []Reason{
		{Code: CodeIgnoredInput, Detail: "gen/x.js"},
		{Code: CodeInput, Path: "gen/a.js", Pattern: "gen/**"},
	}})
}

// FR-013, FR-014: a change to a file of the load, or a change that cannot be
// read, runs every candidate.
func TestSelectEveryCandidate(t *testing.T) {
	cands := []Candidate{cand("web-test"), cand("api-test")}
	got := Select(changed("Runefile", "web/x"), []string{"Runefile", "web.rune"}, cands, nodes)
	all := []Reason{{Code: CodeRunefile, Path: "Runefile"}}
	checkDecisions(t, got, verdict{true, all}, verdict{true, all})

	got = Select(changed("../shared.rune"), []string{"../shared.rune"}, cands, nodes)
	all = []Reason{{Code: CodeRunefile, Path: "../shared.rune"}}
	checkDecisions(t, got, verdict{true, all}, verdict{true, all})

	cs := ChangeSet{Fallback: &Reason{Code: CodeNoRepository}}
	got = Select(cs, nil, cands, nodes)
	all = []Reason{{Code: CodeNoRepository}}
	checkDecisions(t, got, verdict{true, all}, verdict{true, all})
}

// Paths outside the project and under .rune match nothing: the cache never
// reads them.
func TestSelectIgnoredPaths(t *testing.T) {
	cs := changed(".rune/cache/x.js", ".rune")
	cs.Changes = append(cs.Changes, Change{Path: "../lib/x.js", Kind: KindModified, Origins: []string{OriginWorktree}, Outside: true})
	got := Select(cs, nil, []Candidate{cand("lint")}, nodes)
	checkDecisions(t, got, verdict{false, []Reason{{Code: CodeNoInputChanged}}})
}

// R6: a submodule matches a pattern whose literal prefix is on its branch.
func TestSelectSubmodule(t *testing.T) {
	cs := changed()
	cs.Changes = []Change{{Path: "third_party/lib", Kind: KindSubmodule, Origins: []string{OriginWorktree}}}
	ns := map[string]Node{
		"go":     node("go", "**/*.go"),
		"third":  node("third", "third_party/**"),
		"file":   node("file", "third_party/lib/x.c"),
		"web":    node("web", "web/**"),
		"parent": node("parent", "third_party"),
	}
	var cands []Candidate
	for _, n := range []string{"go", "third", "file", "web", "parent"} {
		cands = append(cands, cand(n))
	}
	var run []bool
	for _, d := range Select(cs, nil, cands, ns) {
		run = append(run, d.Run)
	}
	if want := []bool{true, true, true, false, true}; !slices.Equal(run, want) {
		t.Errorf("runs %v, want %v", run, want)
	}
}

// Reasons are sorted and the same input gives the same decisions.
func TestSelectDeterministic(t *testing.T) {
	cs := changed("web/b.js", "web/a.js")
	cands := []Candidate{cand("web-test", "lint")}
	a := Select(cs, nil, cands, nodes)
	b := Select(cs, nil, cands, nodes)
	if !slices.EqualFunc(a, b, func(x, y Decision) bool { return slices.Equal(x.Reasons, y.Reasons) }) {
		t.Fatal("two selections differ")
	}
	want := []Reason{
		{Code: CodeInput, Path: "web/a.js", Pattern: "**/*.js", Via: "lint"},
		{Code: CodeInput, Path: "web/a.js", Pattern: "web/**"},
		{Code: CodeInput, Path: "web/b.js", Pattern: "**/*.js", Via: "lint"},
		{Code: CodeInput, Path: "web/b.js", Pattern: "web/**"},
	}
	if !slices.Equal(a[0].Reasons, want) {
		t.Errorf("reasons %+v, want %+v", a[0].Reasons, want)
	}
}

func TestOnlyOwnInputs(t *testing.T) {
	own := Decision{Run: true, Reasons: []Reason{{Code: CodeInput, Path: "a.go"}, {Code: CodeInput, Path: "b.go"}}}
	if paths, ok := own.OnlyOwnInputs(); !ok || !slices.Equal(paths, []string{"a.go", "b.go"}) {
		t.Errorf("own = %v, %v", paths, ok)
	}
	for name, d := range map[string]Decision{
		"via":     {Run: true, Reasons: []Reason{{Code: CodeInput, Path: "a.go", Via: "gen"}}},
		"unknown": {Run: true, Reasons: []Reason{{Code: CodeNoInputs}}},
		"skipped": {Run: false, Reasons: []Reason{{Code: CodeNoInputChanged}}},
	} {
		if _, ok := d.OnlyOwnInputs(); ok {
			t.Errorf("%s: OnlyOwnInputs is true", name)
		}
	}
}

func TestOutsidePattern(t *testing.T) {
	for p, want := range map[string]bool{
		"src/**":     false,
		"../x/**":    true,
		"a/../b":     true,
		"/etc/x":     true,
		"a..b/c":     false,
		"..foo":      false,
		"**/*.go":    false,
		"./src/a.go": false,
	} {
		if got := OutsidePattern(p); got != want {
			t.Errorf("OutsidePattern(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestLiteralPrefix(t *testing.T) {
	for p, want := range map[string]string{
		"**/*.go":         "",
		"web/**":          "web",
		"a/b/c?.txt":      "a/b",
		"go.mod":          "go.mod",
		"third_party/x.c": "third_party/x.c",
	} {
		if got := literalPrefix(p); got != want {
			t.Errorf("literalPrefix(%q) = %q, want %q", p, got, want)
		}
	}
}
