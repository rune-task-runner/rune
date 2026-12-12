package analyzer

import (
	"testing"

	"github.com/rune-task-runner/rune/internal/diag"
	"github.com/rune-task-runner/rune/internal/parser"
)

func affectedDiags(diags diag.List) []diag.Diagnostic {
	var got []diag.Diagnostic
	for _, d := range diags {
		if d.Code == diag.CodeInvalidAffected {
			got = append(got, d)
		}
	}
	return got
}

const goTest = "\ntest pkgs=\"./...\":\n    @go test {{pkgs}}\n"

// Spec 065 FR-017, FR-027: the forms of [affected] a Runefile may use.
func TestAffectedAccepted(t *testing.T) {
	cases := map[string]string{
		"bare":             "[affected]\ntest:\n    @go test ./...\n",
		"go":               `[affected("go", packages="pkgs")]` + goTest,
		"go variadic":      `[affected("go", packages="pkgs")]` + "\ntest *pkgs:\n    @go test {{pkgs}}\n",
		"with cache":       "[cache(inputs=[\"**/*.go\"])]\n" + `[affected("go", packages="pkgs")]` + goTest,
		"with confirm":     "[confirm]\n[affected]\ndeploy:\n    @./deploy\n",
		"group":            "[affected]\ntest: a b\na:\n    @a\nb:\n    @b\n",
		"with agent-allow": "[agent-allow(pkgs=\"./...\")]\n" + `[affected("go", packages="pkgs")]` + goTest,
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if got := analyzeDiags(t, src); got.HasErrors() {
				t.Errorf("unexpected diagnostics: %v", got)
			}
		})
	}
}

// Spec 065 FR-017, FR-028: each wrong use is one RUNE2025 error, at the part
// that needs the fix.
func TestAffectedRejected(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want []wantDiag
	}{
		{
			"unknown adapter", `[affected("rust", packages="pkgs")]` + goTest,
			[]wantDiag{{`unknown [affected] adapter "rust"; the only adapter is "go"`, `"rust"`, 1}},
		},
		{
			"go without packages", `[affected("go")]` + goTest,
			[]wantDiag{{`[affected("go")] needs packages="NAME", the parameter that holds the package patterns`, `affected("go")`, 1}},
		},
		{
			"unknown argument", `[affected("go", packages="pkgs", tags="x")]` + goTest,
			[]wantDiag{{`unknown [affected] argument "tags" (expected packages)`, "tags", 1}},
		},
		{
			"packages twice", `[affected("go", packages="pkgs", packages="pkgs")]` + goTest,
			[]wantDiag{{`[affected] argument "packages" given twice`, "packages", 1}},
		},
		{
			"not a parameter", `[affected("go", packages="pkg")]` + goTest,
			[]wantDiag{{`"pkg" is not a parameter of task "test" (did you mean "pkgs"?)`, `"pkg"`, 1}},
		},
		{
			"service", "[service(ready=\"http://localhost:3000/\")]\n[affected]\ndev:\n    @serve\n",
			[]wantDiag{{`a [service] task cannot be [affected]: its tools are start, status, logs and stop`, "affected", 2}},
		},
		{
			// The claim of an agent's call would outlive a selection that
			// runs nothing; and the plan, not the change, decides the run.
			"applies", "[plan(file=\"tfplan\", summary=\"tfplan.txt\")]\nplan:\n    @echo p\n\n[affected]\n[applies(\"plan\")]\napply:\n    @cat \"$RUNE_PLAN_FILE\"\n",
			[]wantDiag{{`an [applies] task cannot be [affected]: it applies the reviewed plan, whatever changed`, "affected", 5}},
		},
		{
			"parameter base", "[affected]\ntest base=\"main\":\n    @t {{base}}\n",
			[]wantDiag{{`task "test" has a parameter "base", which its tool test__affected uses for itself; rename the parameter`, `base="main"`, 2}},
		},
		{
			"parameter dryRun", "[affected]\ntest dryRun:\n    @t {{dryRun}}\n",
			[]wantDiag{{`task "test" has a parameter "dryRun", which its tool test__affected uses for itself; rename the parameter`, "dryRun", 2}},
		},
		{
			"tool clash", "[affected]\ntest:\n    @t\ntest__affected:\n    @x\n",
			[]wantDiag{{`the tool "test__affected" of task "test" is also the tool of task "test__affected"; rename one of them`, "affected", 1}},
		},
		{
			"twice", "[affected]\n[affected]\ntest:\n    @t\n",
			[]wantDiag{{`duplicate [affected] on task "test"`, "affected", 2}},
		},
		{
			"empty adapter", `[affected("", packages="pkgs")]` + goTest,
			[]wantDiag{{`unknown [affected] adapter ""; the only adapter is "go"`, `""`, 1}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := affectedDiags(analyzeDiags(t, c.src))
			checkAffectedDiags(t, c.src, got, c.want)
		})
	}
}

// Two tasks whose names give one tool name, as x::y and x__y do, have
// companion tools of one name: the second is reported.
func TestAffectedToolClashBetweenCompanions(t *testing.T) {
	src := "[affected]\na:\n    @x\n[affected]\nb:\n    @y\n"
	f, pdiags := parser.Parse("Runefile", src)
	if pdiags.HasErrors() {
		t.Fatal(pdiags)
	}
	f.Tasks[0].Name = "x::y"
	f.Tasks[1].Name = "x__y"
	want := []wantDiag{{`the tool "x__y__affected" of task "x__y" is also the [affected] tool of task "x::y"; rename one of them`, "affected", 4}}
	checkAffectedDiags(t, src, affectedDiags(Analyze(f)), want)
}

// A second [affected] points back at the first.
func TestAffectedDuplicateRelated(t *testing.T) {
	got := affectedDiags(analyzeDiags(t, "[affected]\n[affected]\ntest:\n    @t\n"))
	if len(got) != 1 || len(got[0].Related) != 1 {
		t.Errorf("diagnostics = %+v", got)
	}
}

func checkAffectedDiags(t *testing.T, src string, got []diag.Diagnostic, want []wantDiag) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d RUNE2025 diagnostics, want %d: %v", len(got), len(want), got)
	}
	for i, d := range got {
		w := want[i]
		if d.Severity != diag.Error {
			t.Errorf("severity = %v, want error", d.Severity)
		}
		if d.Message != w.msg {
			t.Errorf("message = %q, want %q", d.Message, w.msg)
		}
		if span := src[d.Span.Start.Offset:d.Span.End.Offset]; span != w.span || d.Span.Start.Line != w.line {
			t.Errorf("span %q on line %d, want %q on line %d", span, d.Span.Start.Line, w.span, w.line)
		}
	}
}
