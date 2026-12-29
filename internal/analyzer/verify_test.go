package analyzer

import (
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/diag"
	"github.com/rune-task-runner/rune/internal/parser"
)

// Spec 066 FR-003, research R11: the forms of [verify] a Runefile may use.
func TestVerifyAccepted(t *testing.T) {
	cases := map[string]string{
		"command":       "[verify(\"true\")]\nt:\n    @x\n",
		"timeout":       "[verify(\"true\", timeout=\"10m\")]\nt:\n    @x\n",
		"interpolation": "v := \"1\"\n[verify(\"test {{quote(env)}} = {{v}} {{{{\")]\nt env:\n    @x\n",
		"no body":       "[verify(\"true\")]\nt: u\nu:\n    @x\n",
		"cache":         "[cache(inputs=[\"a\"])]\n[verify(\"true\")]\nt:\n    @x\n",
		"reuse":         "[reuse]\n[verify(\"true\")]\nt:\n    @x\n",
		"confirm":       "[confirm]\n[verify(\"true\")]\nt:\n    @x\n",
		"affected":      "[affected]\n[verify(\"true\")]\nt:\n    @x\n",
		"problems":      "[problems(\"go\")]\n[verify(\"true\")]\nt:\n    @x\n",
		"agent body":    "[verify(\"true\")]\nt (agent):\n    do it\n",
		"applies":       "[plan(file=\"p\", summary=\"s\")]\np:\n    @x\n[applies(\"p\")]\n[verify(\"true\")]\na:\n    @x $RUNE_PLAN_FILE\n",
		"failure hook":  "t: || h\n    @x\n[verify(\"true\")]\nh:\n    @x\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if got := analyzeDiags(t, src); got.HasErrors() {
				t.Errorf("unexpected diagnostics: %v", got)
			}
		})
	}
}

// Spec 066 FR-004: each wrong use is one RUNE2026 error, at the part that
// needs the fix.
func TestVerifyRejected(t *testing.T) {
	const body = "\nt:\n    @x\n"
	cases := []struct {
		name, src string
		want      wantDiag
	}{
		{"blank", `[verify("  ")]` + body, wantDiag{"[verify] needs a command that checks the task's result", `"  "`, 1}},
		{"unknown argument", `[verify("true", timeot="3s")]` + body, wantDiag{`unknown [verify] argument "timeot" (expected timeout) (did you mean "timeout"?)`, "timeot", 1}},
		{"far argument", `[verify("true", attempts="3")]` + body, wantDiag{`unknown [verify] argument "attempts" (expected timeout)`, "attempts", 1}},
		{"timeout twice", `[verify("true", timeout="3s", timeout="4s")]` + body, wantDiag{`[verify] argument "timeout" given twice`, "timeout", 1}},
		{"timeout range", `[verify("true", timeout="2h")]` + body, wantDiag{`timeout "2h" must be from 1s to 10m`, `"2h"`, 1}},
		{"twice", "[verify(\"true\")]\n[verify(\"false\")]" + body, wantDiag{`duplicate [verify] on task "t"`, `verify("false")`, 2}},
		{"service", "[service(ready=\"http://localhost:1/\")]\n[verify(\"true\")]" + body, wantDiag{"a [service] task cannot use [verify]: its ready URL is its check", `verify("true")`, 2}},
		{"plan", "[plan(file=\"p\", summary=\"s\")]\n[verify(\"true\")]" + body, wantDiag{"a [plan] task cannot use [verify]: its plan is stored before a check could fail", `verify("true")`, 2}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []diag.Diagnostic
			for _, d := range analyzeDiags(t, c.src) {
				if d.Code == diag.CodeInvalidVerify {
					got = append(got, d)
				}
			}
			if len(got) != 1 {
				t.Fatalf("got %d RUNE2026 diagnostics: %v", len(got), got)
			}
			d := got[0]
			if d.Message != c.want.msg || d.Severity != diag.Error {
				t.Errorf("message = %q (%v), want %q", d.Message, d.Severity, c.want.msg)
			}
			if span := c.src[d.Span.Start.Offset:d.Span.End.Offset]; span != c.want.span || d.Span.Start.Line != c.want.line {
				t.Errorf("span %q on line %d, want %q on line %d", span, d.Span.Start.Line, c.want.span, c.want.line)
			}
		})
	}
}

// Spec 066 FR-004: the {{...}} of the command are resolved as a body's are.
func TestVerifyInterpolationsResolved(t *testing.T) {
	cases := map[string]string{
		"test {{nope}} = 1":  "undefined variable: nope",
		"test {{nope()}}":    "unknown function: nope",
		"test {{env +}} = 1": "invalid interpolation",
	}
	for command, want := range cases {
		src := `[verify("` + command + `")]` + "\nt env:\n    @x {{env}}\n"
		got := analyzeDiags(t, src)
		if len(got) != 1 || !strings.Contains(got[0].Message, want) || got[0].Span.Start.Line != 1 {
			t.Errorf("%s: diagnostics = %v, want one with %q", command, got, want)
		}
	}
}

// The unquoted parameter of a check is warned about, whatever runs the body,
// unless the file's shell is not one.
func TestVerifyQuoting(t *testing.T) {
	warnings := func(src string) int {
		f, pdiags := parser.Parse("Runefile", src)
		if pdiags.HasErrors() {
			t.Fatal(pdiags)
		}
		return len(CheckQuoting(f))
	}
	for src, want := range map[string]int{
		"[verify(\"test {{a}}\")]\nt a:\n    @x\n":                                1,
		"[verify(\"test {{quote(a)}}\")]\nt a:\n    @x\n":                         0,
		"[verify(\"test {{a}}\")]\nt a (python):\n    print({{a}})\n":             1,
		"set shell := [\"node\"]\n[verify(\"test {{a}}\")]\nt a:\n    @x {{a}}\n": 0,
		"[verify(\"test {{a}}\")]\nt a:\n    @x {{a}}\n":                          2,
	} {
		if got := warnings(src); got != want {
			t.Errorf("%d warnings, want %d for:\n%s", got, want, src)
		}
	}
}
