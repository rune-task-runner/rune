package parser

import (
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/diag"
	"github.com/rune-task-runner/rune/internal/token"
)

// Spec 065 FR-017, FR-027: [affected] is bare, or an adapter and its named
// arguments, with the spans its diagnostics point at.
func TestParseAffected(t *testing.T) {
	t.Run("bare", func(t *testing.T) {
		src := "[affected]\ntest:\n    @go test ./...\n"
		a := mustParse(t, src).Tasks[0].Attr(ast.AttrAffected)
		if a == nil || a.Str != "" || len(a.Allow) != 0 || a.StrSp != (token.Span{}) {
			t.Fatalf("attribute = %+v", a)
		}
		if got := spanText(src, a.Sp); got != "affected" {
			t.Errorf("attribute span covers %q", got)
		}
	})

	t.Run("go", func(t *testing.T) {
		src := "[affected(\"go\", packages=\"pkgs\")]\ntest pkgs=\"./...\":\n    @go test {{pkgs}}\n"
		a := mustParse(t, src).Tasks[0].Attr(ast.AttrAffected)
		if a == nil || a.Str != "go" || len(a.Allow) != 1 || a.Allow[0].Name != "packages" || a.Allow[0].Value != "pkgs" {
			t.Fatalf("attribute = %+v", a)
		}
		if got := spanText(src, a.Sp); got != `affected("go", packages="pkgs")` {
			t.Errorf("attribute span covers %q", got)
		}
		if got := spanText(src, a.StrSp); got != `"go"` {
			t.Errorf("adapter span covers %q", got)
		}
	})

	t.Run("adapter only", func(t *testing.T) {
		a := mustParse(t, "[affected(\"go\")]\ntest:\n    @go test ./...\n").Tasks[0].Attr(ast.AttrAffected)
		if a == nil || a.Str != "go" || len(a.Allow) != 0 {
			t.Fatalf("attribute = %+v", a)
		}
	})

	t.Run("beside other attributes", func(t *testing.T) {
		task := mustParse(t, "[private, affected, readonly]\ntest:\n    @go test ./...\n").Tasks[0]
		if task.Attr(ast.AttrAffected) == nil || task.Attr(ast.AttrReadonly) == nil {
			t.Errorf("attributes = %+v", task.Attributes)
		}
	})
}

// A malformed [affected] is one syntax error at the token found, never an
// unknown attribute.
func TestParseAffectedErrors(t *testing.T) {
	for _, attr := range []string{
		`[affected()]`,
		`[affected(go)]`,
		`[affected(packages="pkgs")]`,
		`[affected("go" packages="pkgs")]`,
		`[affected("go", packages=pkgs)]`,
		`[affected("go",)]`,
	} {
		t.Run(attr, func(t *testing.T) {
			_, diags := Parse("Runefile", attr+"\ntest pkgs=\"./...\":\n    @echo hi\n")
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
	_, diags := Parse("Runefile", "[affected()]\ntest:\n    @echo hi\n")
	if len(diags) == 0 || !strings.Contains(diags[0].Message, `affected(...) requires an adapter name: go`) {
		t.Errorf("message = %v", diags)
	}
}
