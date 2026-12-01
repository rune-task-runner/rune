package parser

import (
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/diag"
)

// Spec 063 FR-001, FR-002: [problems("adapter", ...)] holds the adapter in
// Str, with its span, and the named arguments in source order.
func TestParseProblems(t *testing.T) {
	t.Run("adapter only", func(t *testing.T) {
		src := "[problems(\"go\")]\ntest:\n    @go test ./...\n"
		a := mustParse(t, src).Tasks[0].Attr(ast.AttrProblems)
		if a == nil || a.Str != "go" || len(a.Allow) != 0 {
			t.Fatalf("attribute = %+v", a)
		}
		if got := spanText(src, a.Sp); got != `problems("go")` {
			t.Errorf("attribute span covers %q", got)
		}
		if got := spanText(src, a.StrSp); got != `"go"` {
			t.Errorf("adapter span covers %q", got)
		}
	})

	t.Run("named arguments in the order written", func(t *testing.T) {
		src := "[problems(\"pytest\", report=\"r.xml\", format=\"text\")]\ntest:\n    @pytest\n"
		a := mustParse(t, src).Tasks[0].Attr(ast.AttrProblems)
		if a == nil || a.Str != "pytest" || len(a.Allow) != 2 || a.Allow[0].Name != "report" || a.Allow[1].Name != "format" {
			t.Fatalf("attribute = %+v", a)
		}
		if got := spanText(src, a.Allow[0].ValueSp); got != `"r.xml"` {
			t.Errorf("value span covers %q", got)
		}
		if got := spanText(src, a.Sp); got != `problems("pytest", report="r.xml", format="text")` {
			t.Errorf("attribute span covers %q", got)
		}
	})

	t.Run("beside other attributes", func(t *testing.T) {
		task := mustParse(t, "[private, problems(\"go\", format=\"json\"), agent-summary]\ntest:\n    @go test -json ./...\n").Tasks[0]
		a := task.Attr(ast.AttrProblems)
		if a == nil || a.Str != "go" || len(a.Allow) != 1 || a.Allow[0].Value != "json" || task.Attr(ast.AttrAgentSummary) == nil {
			t.Errorf("attributes = %+v", task.Attributes)
		}
	})
}

// A malformed [problems] is one syntax error at the token found, never an
// unknown attribute.
func TestParseProblemsErrors(t *testing.T) {
	for _, attr := range []string{
		`[problems]`,
		`[problems()]`,
		`[problems(go)]`,
		`[problems("go" format="json")]`,
		`[problems("go", format=json)]`,
		`[problems("go", format)]`,
		`[problems("go",)]`,
		`[problems(format="json")]`,
	} {
		t.Run(attr, func(t *testing.T) {
			_, diags := Parse("Runefile", attr+"\ntask:\n    @echo hi\n")
			if !diags.HasErrors() {
				t.Fatalf("no error for %s", attr)
			}
			if n := countErrors(diags); n != 1 {
				t.Errorf("%d errors, want 1: %v", n, diags)
			}
			for _, d := range diags {
				if d.Severity == diag.Error && d.Code != diag.CodeUnexpectedToken && d.Code != diag.CodeInvalidAttribute {
					t.Errorf("code = %s, want a syntax error: %s", d.Code, d.Message)
				}
				if strings.Contains(d.Message, "unknown attribute") {
					t.Errorf("reported as unknown: %s", d.Message)
				}
			}
		})
	}
}

// The message of a missing adapter names the adapters.
func TestParseProblemsMissingAdapterMessage(t *testing.T) {
	for _, src := range []string{`[problems()]`, `[problems(go)]`, `[problems(format="json")]`} {
		_, diags := Parse("Runefile", src+"\ntask:\n    @echo hi\n")
		want := "problems(...) requires an adapter name: go, tsc, eslint, pytest or tofu"
		if len(diags) == 0 || diags[0].Message != want || diags[0].Code != diag.CodeInvalidAttribute {
			t.Errorf("%s: diagnostics = %v, want %q", src, diags, want)
		}
	}
}

func countErrors(diags diag.List) int {
	n := 0
	for _, d := range diags {
		if d.Severity == diag.Error {
			n++
		}
	}
	return n
}
