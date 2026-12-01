package analyzer

import (
	"testing"

	"github.com/rune-task-runner/rune/internal/diag"
	"github.com/rune-task-runner/rune/internal/parser"
)

func problemsDiags(t *testing.T, src string) []diag.Diagnostic {
	t.Helper()
	var got []diag.Diagnostic
	for _, d := range analyzeDiags(t, src) {
		if d.Code == diag.CodeInvalidProblems {
			got = append(got, d)
		}
	}
	return got
}

// Spec 063 FR-001, FR-002: every adapter with each format it reads, and a
// report for pytest, on any task.
func TestProblemsAccepted(t *testing.T) {
	cases := map[string]string{
		"go":                `[problems("go")]`,
		"go text":           `[problems("go", format="text")]`,
		"go json":           `[problems("go", format="json")]`,
		"tsc":               `[problems("tsc")]`,
		"eslint json":       `[problems("eslint", format="json")]`,
		"pytest":            `[problems("pytest")]`,
		"pytest report":     `[problems("pytest", report="build/junit.xml")]`,
		"report and format": `[problems("pytest", report="r.xml", format="text")]`,
		"tofu json":         `[problems("tofu", format="json")]`,
		"on a private task": "[private]\n[problems(\"go\")]",
		"with agent-output": `[problems("go"), agent-output(tail="5"), agent-summary]`,
	}
	for name, attrs := range cases {
		t.Run(name, func(t *testing.T) {
			src := attrs + "\ntest:\n    @echo hi\n"
			if got := analyzeDiags(t, src); got.HasErrors() {
				t.Errorf("unexpected diagnostics: %v", got)
			}
		})
	}
}

// Spec 063 FR-003: each invalid attribute is a RUNE2023 error at the part
// that needs the fix.
func TestProblemsRejected(t *testing.T) {
	const task = "\ntest:\n    @echo hi\n"
	badReport := func(v, why string) wantDiag {
		return wantDiag{`problems report "` + v + `" ` + why, `"` + v + `"`, 1}
	}
	cases := []struct {
		name string
		src  string
		want []wantDiag
	}{
		{
			"unknown adapter",
			`[problems("ruff")]` + task,
			[]wantDiag{{`unknown problems adapter "ruff" (expected go, tsc, eslint, pytest or tofu)`, `"ruff"`, 1}},
		},
		{
			"near miss",
			`[problems("tcs")]` + task,
			[]wantDiag{{`unknown problems adapter "tcs" (expected go, tsc, eslint, pytest or tofu) (did you mean "tsc"?)`, `"tcs"`, 1}},
		},
		{
			"unknown argument",
			`[problems("go", style="x")]` + task,
			[]wantDiag{{`unknown problems argument "style" (expected format, report)`, "style", 1}},
		},
		{
			"argument twice",
			`[problems("go", format="json", format="text")]` + task,
			[]wantDiag{{`duplicate problems argument "format"`, "format", 1}},
		},
		{
			"json on tsc",
			`[problems("tsc", format="json")]` + task,
			[]wantDiag{{`the tsc adapter reads format "text" only`, `"json"`, 1}},
		},
		{
			"xml on go",
			`[problems("go", format="xml")]` + task,
			[]wantDiag{{`the go adapter reads format "text" or "json", not "xml"`, `"xml"`, 1}},
		},
		{
			"report on go",
			`[problems("go", report="r.xml")]` + task,
			[]wantDiag{{`only the pytest adapter reads a report file`, "report", 1}},
		},
		{"empty report", `[problems("pytest", report="")]` + task, []wantDiag{badReport("", "is empty")}},
		{"absolute report", `[problems("pytest", report="/r.xml")]` + task, []wantDiag{badReport("/r.xml", "is not a relative path with forward slashes")}},
		{"drive report", `[problems("pytest", report="C:/r.xml")]` + task, []wantDiag{badReport("C:/r.xml", "has a drive prefix")}},
		{"backslash report", `[problems("pytest", report="b\\r.xml")]` + task, []wantDiag{badReport(`b\\r.xml`, "is not a relative path with forward slashes")}},
		{"parent report", `[problems("pytest", report="../r.xml")]` + task, []wantDiag{badReport("../r.xml", "leaves the task's directory")}},
		{"deep parent report", `[problems("pytest", report="a/../../r.xml")]` + task, []wantDiag{badReport("a/../../r.xml", "leaves the task's directory")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := problemsDiags(t, c.src)
			if len(got) != len(c.want) {
				t.Fatalf("got %d RUNE2023 diagnostics, want %d: %v", len(got), len(c.want), got)
			}
			for i, d := range got {
				w := c.want[i]
				if d.Severity != diag.Error {
					t.Errorf("severity = %v, want error", d.Severity)
				}
				if d.Message != w.msg {
					t.Errorf("message = %q, want %q", d.Message, w.msg)
				}
				if span := c.src[d.Span.Start.Offset:d.Span.End.Offset]; span != w.span || d.Span.Start.Line != w.line {
					t.Errorf("span %q on line %d, want %q on line %d", span, d.Span.Start.Line, w.span, w.line)
				}
			}
		})
	}
}

// A second [problems] is an error at the second one, pointing back at the
// first, and the parse error of a missing adapter adds no RUNE2023.
func TestProblemsDuplicateAttribute(t *testing.T) {
	src := "[problems(\"go\")]\n[problems(\"tsc\")]\ntest:\n    @echo hi\n"
	got := problemsDiags(t, src)
	if len(got) != 1 {
		t.Fatalf("got %d RUNE2023 diagnostics, want 1: %v", len(got), got)
	}
	d := got[0]
	if d.Message != `duplicate [problems] on task "test"` {
		t.Errorf("message = %q", d.Message)
	}
	if span := src[d.Span.Start.Offset:d.Span.End.Offset]; span != `problems("tsc")` {
		t.Errorf("span covers %q", span)
	}
	if len(d.Related) != 1 || d.Related[0].Message != "first [problems] declared here" {
		t.Errorf("related = %+v", d.Related)
	}
	f, _ := parser.Parse("Runefile", "[problems()]\ntest:\n    @echo hi\n")
	if d := hasCode(Analyze(f), diag.CodeInvalidProblems); d != nil {
		t.Errorf("a missing adapter gave RUNE2023 too: %v", d)
	}
}
