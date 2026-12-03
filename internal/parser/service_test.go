package parser

import (
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/diag"
)

// Spec 064 FR-001: [service(name="value", ...)] keeps its named arguments in
// source order, with their spans.
func TestParseService(t *testing.T) {
	t.Run("ready", func(t *testing.T) {
		src := "[service(ready=\"http://localhost:3000/health\")]\ndev:\n    @npm run dev\n"
		a := mustParse(t, src).Tasks[0].Attr(ast.AttrService)
		if a == nil || len(a.Allow) != 1 || a.Allow[0].Name != "ready" || a.Allow[0].Value != "http://localhost:3000/health" {
			t.Fatalf("attribute = %+v", a)
		}
		if got := spanText(src, a.Sp); got != `service(ready="http://localhost:3000/health")` {
			t.Errorf("attribute span covers %q", got)
		}
		if got := spanText(src, a.Allow[0].ValueSp); got != `"http://localhost:3000/health"` {
			t.Errorf("value span covers %q", got)
		}
	})

	t.Run("both arguments in the order written", func(t *testing.T) {
		src := "[service(timeout=\"2m\", ready=\"http://localhost:3000/\")]\ndev:\n    @npm run dev\n"
		a := mustParse(t, src).Tasks[0].Attr(ast.AttrService)
		if a == nil || len(a.Allow) != 2 || a.Allow[0].Name != "timeout" || a.Allow[1].Name != "ready" {
			t.Fatalf("attribute = %+v", a)
		}
	})

	t.Run("beside other attributes", func(t *testing.T) {
		task := mustParse(t, "[network, service(ready=\"http://localhost:3000/\")]\ndev:\n    @npm run dev\n").Tasks[0]
		if task.Attr(ast.AttrService) == nil || task.Attr(ast.AttrNetwork) == nil {
			t.Errorf("attributes = %+v", task.Attributes)
		}
	})
}

// A malformed [service] is one syntax error, never an unknown attribute: a
// bare name, empty parentheses, a positional value, and broken pairs.
func TestParseServiceErrors(t *testing.T) {
	for _, attr := range []string{
		`[service]`,
		`[service()]`,
		`[service("http://localhost:3000/")]`,
		`[service(ready=x)]`,
		`[service(ready="a" timeout="b")]`,
		`[service(ready)]`,
	} {
		t.Run(attr, func(t *testing.T) {
			_, diags := Parse("Runefile", attr+"\ndev:\n    @npm run dev\n")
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
