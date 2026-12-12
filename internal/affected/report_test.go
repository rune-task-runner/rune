package affected

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/style"
)

func sampleReport(dry bool) Report {
	cs := ChangeSet{
		Baseline: Baseline{Kind: BaselineHead, Commit: "c0ffee", Head: "c0ffee"},
		Changes: []Change{
			{Path: "api/old.go", Kind: KindDeleted, Origins: []string{OriginWorktree}},
			{Path: "web/app.js", Kind: KindModified, Origins: []string{OriginIndex}},
			{Path: "web/new.js", Kind: KindAdded, Origins: []string{OriginUntracked}},
		},
	}
	decisions := []Decision{
		{Task: "web-test", Args: map[string]any{}, Run: true, Reasons: []Reason{
			{Code: CodeInput, Path: "web/app.js", Pattern: "web/**"},
			{Code: CodeInput, Path: "web/new.js", Pattern: "web/**"},
		}},
		{Task: "api-test", Args: map[string]any{"target": "dev"}, Group: "test", Run: false, Reasons: []Reason{{Code: CodeNoInputChanged}}},
	}
	r := NewReport(cs, nil, decisions, dry)
	r.SelectionMs = 84
	return r
}

func text(r Report) string {
	var b bytes.Buffer
	r.Text(&b, style.Theme{})
	return b.String()
}

// Spec 065 FR-024, FR-025, contracts/cli.md: the terminal report.
func TestReportText(t *testing.T) {
	want := `affected: changes since HEAD (3 files: 1 staged, 1 unstaged, 1 untracked) in 84ms
  D  api/old.go  (unstaged)
  M  web/app.js  (staged)
  A  web/new.js  (untracked)
affected: run  web-test            web/app.js matches web/** (and 1 more)
affected: skip api-test (in test)  no input changed
affected: ran 1 of 2 tasks
`
	if got := text(sampleReport(false)); got != want {
		t.Errorf("text\n%s\nwant\n%s", got, want)
	}
	if got := text(sampleReport(true)); !strings.HasSuffix(got, "affected: would run 1 of 2 tasks\n") {
		t.Errorf("dry run ends %q", got)
	}
}

func TestReportTextFallbacks(t *testing.T) {
	d := []Decision{{Task: "test", Run: true, Reasons: []Reason{{Code: CodeNoRepository}}}}
	r := NewReport(ChangeSet{Baseline: Baseline{Kind: BaselineHead}, Fallback: &Reason{Code: CodeNoRepository}}, nil, d, false)
	want := `affected: changes since HEAD could not be read in 0ms
affected: the project is not in a git repository: every task runs
affected: run  test  the project is not in a git repository
affected: ran 1 of 1 tasks
`
	if got := text(r); got != want {
		t.Errorf("text\n%s\nwant\n%s", got, want)
	}

	cs := ChangeSet{Baseline: Baseline{Kind: BaselineMergeBase, Rev: "main", Commit: "0123456789abcdef", Head: "h"}, Changes: []Change{{Path: "Runefile", Kind: KindModified, Origins: []string{OriginCommit, OriginWorktree}}}}
	d = []Decision{{Task: "test", Run: true, Reasons: []Reason{{Code: CodeRunefile, Path: "Runefile"}}}}
	r = NewReport(cs, []string{"Runefile"}, d, false)
	want = `affected: changes since main (merge base 0123456789ab) (1 file: 1 committed, 1 unstaged) in 0ms
  M  Runefile  (committed, unstaged)
affected: Runefile changed: every task runs
affected: run  test  Runefile changed
affected: ran 1 of 1 tasks
`
	if got := text(r); got != want {
		t.Errorf("text\n%s\nwant\n%s", got, want)
	}

	r = NewReport(ChangeSet{Baseline: Baseline{Kind: BaselineHead}}, nil, []Decision{{Task: "t", Reasons: []Reason{{Code: CodeNoChange}}}}, false)
	if got := text(r); !strings.HasPrefix(got, "affected: no file changed since HEAD in 0ms\naffected: skip t  no file changed\n") {
		t.Errorf("no change\n%s", got)
	}
}

// Long change lists are cut in the terminal, never in JSON; odd paths are
// quoted.
func TestReportTextLongAndOdd(t *testing.T) {
	cs := ChangeSet{Baseline: Baseline{Kind: BaselineHead}}
	for i := range maxChangeLines + 3 {
		cs.Changes = append(cs.Changes, Change{Path: fmt.Sprintf("f%02d", i), Kind: KindAdded, Origins: []string{OriginUntracked}})
	}
	cs.Changes[0] = Change{Path: "a b", Kind: KindSubmodule, Origins: []string{OriginWorktree}, Outside: true}
	cs.Changes[1] = Change{Path: "t", Kind: KindTypeChanged, Origins: []string{OriginIndex}}
	got := text(NewReport(cs, nil, nil, false))
	for _, want := range []string{`  S  "a b"  (unstaged, outside the project)`, "  T  t  (staged)", "  ... and 3 more\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("text lacks %q:\n%s", want, got)
		}
	}
}

// A Go candidate lists the packages it runs; one that runs its whole scope
// says why.
func TestReportTextPackages(t *testing.T) {
	d := Decision{Task: "test", Run: true, Reasons: []Reason{{Code: CodeInput, Path: "a/a.go", Pattern: "**/*.go"}}, Packages: &PackageSelection{
		Scope: []string{"./..."}, ScopeSize: 4,
		Selected: []Package{
			{ImportPath: "m/a", Arg: "./a", Reasons: []Reason{{Code: CodeChanged, Path: "a/a.go"}}},
			{ImportPath: "m/b", Arg: "./b", Reasons: []Reason{{Code: CodeImports, Package: "m/a"}}},
			{ImportPath: "m/c", Arg: "./c", Reasons: []Reason{{Code: CodeTestsImport, Package: "m/b"}}},
		},
	}}
	r := NewReport(changed("a/a.go"), nil, []Decision{d}, false)
	got := text(r)
	for _, want := range []string{
		"affected: run  test  3 of 4 packages\n",
		fmt.Sprintf("    %-30s  %s\n", "./a", "changed: a/a.go"),
		fmt.Sprintf("    %-30s  %s\n", "./b", "imports m/a"),
		fmt.Sprintf("    %-30s  %s\n", "./c", "tests import m/b"),
		"affected: ran 3 of 4 packages\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("text lacks %q:\n%s", want, got)
		}
	}
	d.Packages = &PackageSelection{Scope: []string{"./..."}, Whole: true, WholeReason: &Reason{Code: CodeGoModuleFile, Path: "go.mod"}}
	r = NewReport(changed("go.mod"), nil, []Decision{d}, false)
	got = text(r)
	if !strings.Contains(got, "affected: run  test  every package of ./...: go.mod changed, so every package runs\n") || !strings.HasSuffix(got, "ran 1 of 1 tasks\n") {
		t.Errorf("whole scope:\n%s", got)
	}
}

// FR-026, contracts/report.md: one JSON document, its lists in order, with
// pathBytes for a path that is not UTF-8.
func TestReportJSON(t *testing.T) {
	r := sampleReport(true)
	r.Changes = append(r.Changes, Change{Path: "caf\xe9", PathBytes: []byte("caf\xe9"), Kind: KindAdded, Origins: []string{OriginUntracked}})
	b, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(b, &doc); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, b)
	}
	for _, key := range []string{"baseline", "fallback", "changes", "decisions", "ran", "of", "unit", "dryRun", "selectionMs"} {
		if _, ok := doc[key]; !ok {
			t.Errorf("no %q in %s", key, b)
		}
	}
	if !strings.Contains(string(b), `"pathBytes": "Y2Fm6Q=="`) {
		t.Errorf("no pathBytes in %s", b)
	}
	if doc["fallback"] != nil || doc["unit"] != "tasks" || doc["dryRun"] != true {
		t.Errorf("document %s", b)
	}
	b2, _ := sampleReport(true).JSON()
	r2 := sampleReport(true)
	r2.SelectionMs = 999
	b3, _ := r2.JSON()
	if bytes.Equal(b2, b3) || !bytes.Equal(bytes.Replace(b3, []byte(`"selectionMs": 999`), []byte(`"selectionMs": 84`), 1), b2) {
		t.Error("two reports differ in more than selectionMs")
	}
	empty, _ := NewReport(ChangeSet{}, nil, nil, false).JSON()
	if !strings.Contains(string(empty), `"changes": []`) {
		t.Errorf("no changes is not an empty list: %s", empty)
	}
}

// contracts/mcp-tool.md: the first line of a result.
func TestReportSummary(t *testing.T) {
	r := sampleReport(false)
	if got := r.Summary("web__test"); got != "web__test: ran 1 of 2 tasks (changes since HEAD)" {
		t.Errorf("summary %q", got)
	}
	r.DryRun = true
	if got := r.Summary("t"); got != "t: would run 1 of 2 tasks (changes since HEAD)" {
		t.Errorf("dry summary %q", got)
	}
	r.DryRun, r.Ran = false, 0
	if got := r.Summary("t"); got != "t: ran nothing: no input changed (changes since HEAD)" {
		t.Errorf("nothing %q", got)
	}
	r.Changes = nil
	if got := r.Summary("t"); got != "t: ran nothing: no file changed (changes since HEAD)" {
		t.Errorf("no change %q", got)
	}
	r.Changes, r.Unit = []Change{{Path: "x"}}, UnitPackages
	r.Baseline = Baseline{Kind: BaselineMergeBase, Rev: "main"}
	if got := r.Summary("t"); got != "t: ran nothing: the change reaches no package in the scope (changes since main)" {
		t.Errorf("no package %q", got)
	}
	r.Fallback = &Reason{Code: CodeRunefile, Path: "Runefile"}
	if got := r.Summary("t"); got != "t: ran every task: Runefile changed" {
		t.Errorf("fallback %q", got)
	}
	r.Ran, r.Of, r.Fallback = 3, 41, nil
	if got := r.Summary("t"); got != "t: ran 3 of 41 packages (changes since main)" {
		t.Errorf("packages %q", got)
	}
}

// Every reason code reads as words, with where it came through and why.
func TestReasonText(t *testing.T) {
	codes := []string{
		CodeInput, CodeNoInputs, CodeInputsError, CodeOutsideInput, CodeIgnoredInput,
		CodeRunefile, CodeNoRepository, CodeNoGit, CodeNoCommit, CodeBaseUnresolved,
		CodeShallow, CodeNoMergeBase, CodeHiddenChanges, CodeGitFailed,
		CodeNoChange, CodeNoInputChanged, CodeNoPackageInScope,
		CodeGoPrerequisite, CodeGoModuleFile, CodeGoScope, CodeGoMetadata,
		CodeGoOtherModule, CodeGoUnmapped, CodeGoRemoved, CodeGoPolicy,
		CodeChanged, CodeImports, CodeTestsImport,
	}
	seen := map[string]string{}
	for _, c := range codes {
		got := Reason{Code: c, Path: "p", Package: "m/p", Pattern: "**"}.Text()
		if got == c || got == "" {
			t.Errorf("%s has no words: %q", c, got)
		}
		if other, dup := seen[got]; dup {
			t.Errorf("%s and %s both read %q", c, other, got)
		}
		seen[got] = c
	}
	if got := (Reason{Code: "x"}).Text(); got != "x" {
		t.Errorf("unknown code %q", got)
	}
	r := Reason{Code: CodeNoInputs, Via: "build", Detail: "line one\nline two"}
	if got := r.Text(); got != "declares no inputs (through build): line one" {
		t.Errorf("text %q", got)
	}
}
