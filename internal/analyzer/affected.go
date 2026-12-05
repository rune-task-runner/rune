package analyzer

import (
	"fmt"
	"slices"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/diag"
	"github.com/rune-task-runner/rune/internal/suggest"
	"github.com/rune-task-runner/rune/internal/token"
)

// affectedToolParams are the arguments the [affected] tool adds to the
// task's own (spec 065 FR-027), so no parameter may have their names.
var affectedToolParams = []string{"base", "dryRun"}

// checkAffected validates [affected] (spec 065, RUNE2025): its adapter and
// arguments, what it cannot be combined with, and the name of its tool.
func (a *analyzer) checkAffected() {
	var marked []*ast.Task
	for _, t := range a.file.Tasks {
		attr := a.firstOf(t, ast.AttrAffected, diag.CodeInvalidAffected)
		if attr == nil {
			continue
		}
		marked = append(marked, t)
		a.checkAffectedArgs(t, attr)
		if t.Attr(ast.AttrService) != nil {
			a.affectedErrorf(attr.Sp, "a [service] task cannot be [affected]: its tools are start, status, logs and stop")
		}
		if t.AppliesPlan() != "" {
			a.affectedErrorf(attr.Sp, "an [applies] task cannot be [affected]: it applies the reviewed plan, whatever changed")
		}
		for _, p := range t.Params {
			if slices.Contains(affectedToolParams, p.Name) {
				a.affectedErrorf(p.Sp, "task %q has a parameter %q, which its tool %s uses for itself; rename the parameter",
					t.Name, p.Name, ast.ToolName(t.Name)+ast.AffectedSuffix)
			}
		}
	}
	a.checkAffectedToolNames(marked)
}

// checkAffectedArgs reports what is wrong with the adapter and arguments of
// one [affected]. A bare [affected] has neither.
func (a *analyzer) checkAffectedArgs(t *ast.Task, attr *ast.Attribute) {
	if attr.StrSp == (token.Span{}) {
		return
	}
	if attr.Str != ast.AffectedAdapterGo {
		a.affectedErrorf(attr.StrSp, "unknown [affected] adapter %q; the only adapter is %q", attr.Str, ast.AffectedAdapterGo)
		return
	}
	var packages *ast.AllowPredicate
	for _, arg := range attr.Allow {
		switch {
		case arg.Name != "packages":
			a.affectedErrorf(arg.NameSp, "unknown [affected] argument %q (expected packages)", arg.Name)
		case packages != nil:
			a.affectedErrorf(arg.NameSp, "[affected] argument %q given twice", arg.Name)
		default:
			packages = arg
		}
	}
	if packages == nil {
		a.affectedErrorf(attr.Sp, `[affected("go")] needs packages="NAME", the parameter that holds the package patterns`)
		return
	}
	names := make([]string, len(t.Params))
	for i, p := range t.Params {
		names[i] = p.Name
	}
	if !slices.Contains(names, packages.Value) {
		msg := fmt.Sprintf("%q is not a parameter of task %q", packages.Value, t.Name)
		if near, found := suggest.Nearest(packages.Value, names); found {
			msg += fmt.Sprintf(" (did you mean %q?)", near)
		}
		a.affectedErrorf(packages.ValueSp, "%s", msg)
	}
}

// checkAffectedToolNames reports an [affected] tool whose name another
// task's tool, or another [affected] tool, already has. Every task counts,
// whatever its platform or [private] says, so that a Runefile is valid
// everywhere or nowhere.
func (a *analyzer) checkAffectedToolNames(marked []*ast.Task) {
	tasks := map[string]string{}
	for _, t := range a.file.Tasks {
		tasks[ast.ToolName(t.Name)] = t.Name
	}
	owners := map[string]string{}
	for _, t := range marked {
		span := t.Attr(ast.AttrAffected).Sp
		name := ast.ToolName(t.Name) + ast.AffectedSuffix
		if other, ok := tasks[name]; ok {
			a.affectedErrorf(span, "the tool %q of task %q is also the tool of task %q; rename one of them", name, t.Name, other)
			continue
		}
		if other, ok := owners[name]; ok {
			a.affectedErrorf(span, "the tool %q of task %q is also the [affected] tool of task %q; rename one of them", name, t.Name, other)
			continue
		}
		owners[name] = t.Name
	}
}

func (a *analyzer) affectedErrorf(span token.Span, format string, args ...any) {
	a.diags.Codef(diag.CodeInvalidAffected, span, format, args...)
}
