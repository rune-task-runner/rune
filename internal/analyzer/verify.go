package analyzer

import (
	"fmt"
	"strings"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/diag"
	"github.com/rune-task-runner/rune/internal/suggest"
	"github.com/rune-task-runner/rune/internal/token"
)

// verifyConflicts are the attributes [verify] cannot be combined with, and
// why (spec 066 research R11).
var verifyConflicts = []struct{ kind, why string }{
	{ast.AttrService, "its ready URL is its check"},
	{ast.AttrPlan, "its plan is stored before a check could fail"},
}

// checkVerify validates [verify] (spec 066, RUNE2026): its command, its
// arguments and what it cannot be combined with. The names in its command
// are checkExpressions' to resolve.
func (a *analyzer) checkVerify() {
	for _, t := range a.file.Tasks {
		attr := a.firstOf(t, ast.AttrVerify, diag.CodeInvalidVerify)
		if attr == nil {
			continue
		}
		// The parser reported a missing command; a blank one is ours.
		if attr.StrSp != (token.Span{}) && strings.TrimSpace(attr.Str) == "" {
			a.verifyErrorf(attr.StrSp, "[verify] needs a command that checks the task's result")
		}
		a.checkVerifyArgs(attr)
		for _, c := range verifyConflicts {
			if t.Attr(c.kind) != nil {
				a.verifyErrorf(attr.Sp, "a [%s] task cannot use [verify]: %s", c.kind, c.why)
			}
		}
	}
}

func (a *analyzer) checkVerifyArgs(attr *ast.Attribute) {
	seen := false
	for _, arg := range attr.Allow {
		switch {
		case arg.Name != "timeout":
			msg := fmt.Sprintf("unknown [verify] argument %q (expected timeout)", arg.Name)
			if near, found := suggest.Nearest(arg.Name, []string{"timeout"}); found {
				msg += fmt.Sprintf(" (did you mean %q?)", near)
			}
			a.verifyErrorf(arg.NameSp, "%s", msg)
		case seen:
			a.verifyErrorf(arg.NameSp, "[verify] argument %q given twice", arg.Name)
		default:
			seen = true
			if _, why := ast.VerifyTimeout(arg.Value); why != "" {
				a.verifyErrorf(arg.ValueSp, "timeout %q %s", arg.Value, why)
			}
		}
	}
}

func (a *analyzer) verifyErrorf(span token.Span, format string, args ...any) {
	a.diags.Codef(diag.CodeInvalidVerify, span, format, args...)
}

// verifyLine is the command of t's [verify] as a body line, so that its
// interpolations are checked as a body's are, or nil without one. The text
// of a string literal is decoded, so every diagnostic points at the whole
// literal.
func verifyLine(t *ast.Task) *ast.BodyLine {
	attr := t.Attr(ast.AttrVerify)
	if attr == nil || attr.StrSp == (token.Span{}) {
		return nil
	}
	return &ast.BodyLine{Raw: attr.Str, Sp: attr.StrSp}
}
