package parser

import (
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/ast"
)

// Spec 066 FR-001: [verify] is a command and its named arguments, with the
// spans its diagnostics point at.
func TestParseVerify(t *testing.T) {
	src := "[verify(\"test {{env}} = \\\"prod\\\"\", timeout=\"30s\")]\ndeploy env:\n    @echo hi\n"
	a := mustParse(t, src).Tasks[0].Attr(ast.AttrVerify)
	if a == nil || a.Str != `test {{env}} = "prod"` || len(a.Allow) != 1 || a.Allow[0].Name != "timeout" || a.Allow[0].Value != "30s" {
		t.Fatalf("attribute = %+v", a)
	}
	if got := spanText(src, a.Sp); got != `verify("test {{env}} = \"prod\"", timeout="30s")` {
		t.Errorf("attribute span covers %q", got)
	}
	if got := spanText(src, a.StrSp); got != `"test {{env}} = \"prod\""` {
		t.Errorf("command span covers %q", got)
	}

	a = mustParse(t, "[verify(\"true\")]\nbuild:\n    @echo hi\n").Tasks[0].Attr(ast.AttrVerify)
	if a == nil || a.Str != "true" || len(a.Allow) != 0 {
		t.Errorf("command only = %+v", a)
	}
}

// A malformed [verify] is one syntax error, never an unknown attribute.
func TestParseVerifyErrors(t *testing.T) {
	for _, attr := range []string{
		`[verify]`,
		`[verify()]`,
		`[verify(true)]`,
		`[verify(timeout="3s")]`,
		`[verify("true" timeout="3s")]`,
		`[verify("true", timeout=x)]`,
		`[verify("true",)]`,
	} {
		t.Run(attr, func(t *testing.T) {
			_, diags := Parse("Runefile", attr+"\ndeploy:\n    @echo hi\n")
			if n := countErrors(diags); n != 1 {
				t.Errorf("%d errors, want 1: %v", n, diags)
			}
			for _, d := range diags {
				if strings.Contains(d.Message, "unknown attribute") {
					t.Errorf("reported as unknown: %s", d.Message)
				}
			}
		})
	}
	_, diags := Parse("Runefile", "[verify()]\ndeploy:\n    @echo hi\n")
	if len(diags) == 0 || diags[0].Message != "verify(...) requires a command" {
		t.Errorf("message = %v", diags)
	}
}
