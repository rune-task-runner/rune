package analyzer

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/diag"
	"github.com/rune-task-runner/rune/internal/suggest"
	"github.com/rune-task-runner/rune/internal/token"
)

// shapesResult is why the attributes that shape a finished result cannot be
// on a service.
const shapesResult = "it shapes the result of a run that ends; read a service's output with its logs tool"

// serviceConflicts are the attributes [service] cannot be combined with, and
// why (spec 064 research R23).
var serviceConflicts = []struct{ kind, why string }{
	{ast.AttrCache, "a service always runs when it is started"},
	{ast.AttrReuse, "a service always runs when it is started"},
	{ast.AttrPlan, "it stores the plan of a run that ends"},
	{ast.AttrApplies, "it applies a plan in a run that ends"},
	{ast.AttrContext, "it runs once and returns text"},
	{ast.AttrAgentOutput, shapesResult},
	{ast.AttrAgentSummary, shapesResult},
	{ast.AttrProblems, shapesResult},
}

// checkService validates [service] (spec 064, RUNE2024): its arguments, what
// it cannot be combined with, the tasks that would wait for a service to end,
// and the names of its four tools.
func (a *analyzer) checkService() {
	services := map[string]bool{}
	var ordered []*ast.Task
	for _, t := range a.file.Tasks {
		attr := a.firstOf(t, ast.AttrService, diag.CodeInvalidService)
		if attr == nil {
			continue
		}
		services[t.Name] = true
		ordered = append(ordered, t)
		a.checkServiceArgs(attr)
		for _, c := range serviceConflicts {
			if other := t.Attr(c.kind); other != nil {
				a.serviceErrorf(other.Sp, "a [service] task cannot use [%s]: %s", c.kind, c.why)
			}
		}
		if t.Executor == ast.ExecAgent {
			a.serviceErrorf(attr.Sp, "a [service] task cannot have an agent body: it ends when the agent answers")
		}
		for _, hook := range slices.Concat(t.PostHooks, t.FailHooks) {
			a.serviceErrorf(hook.Sp, "a [service] task cannot have hooks: nothing runs after a service, which runs until it is stopped")
		}
	}
	for _, t := range a.file.Tasks {
		a.checkServiceUse(t, services)
	}
	a.checkServiceToolNames(ordered)
}

// checkServiceArgs reports what is wrong with the arguments of one
// [service].
func (a *analyzer) checkServiceArgs(attr *ast.Attribute) {
	seen := map[string]bool{}
	for _, arg := range attr.Allow {
		switch {
		case !slices.Contains(ast.ServiceArguments, arg.Name):
			msg := fmt.Sprintf("unknown [service] argument %q (expected %s)", arg.Name, strings.Join(ast.ServiceArguments, ", "))
			if near, found := suggest.Nearest(arg.Name, ast.ServiceArguments); found {
				msg += fmt.Sprintf(" (did you mean %q?)", near)
			}
			a.serviceErrorf(arg.NameSp, "%s", msg)
		case seen[arg.Name]:
			a.serviceErrorf(arg.NameSp, "[service] argument %q given twice", arg.Name)
		case arg.Name == "ready":
			seen[arg.Name] = true
			if why := ast.ServiceReadyError(arg.Value); why != "" {
				a.serviceErrorf(arg.ValueSp, "ready %q %s", arg.Value, why)
			}
		default: // timeout
			seen[arg.Name] = true
			if _, why := ast.ServiceTimeout(arg.Value); why != "" {
				a.serviceErrorf(arg.ValueSp, "timeout %q %s", arg.Value, why)
			}
		}
	}
	if !seen["ready"] {
		a.serviceErrorf(attr.Sp, `[service] needs ready="URL", the address Rune checks to know the service is ready`)
	}
}

// checkServiceUse reports each place t would run a service and wait for it
// to end: as a dependency or a hook. The hooks of a service are reported
// already.
func (a *analyzer) checkServiceUse(t *ast.Task, services map[string]bool) {
	edges := t.Edges()
	if services[t.Name] {
		edges = t.Deps
	}
	for _, e := range edges {
		if !services[e.Name] {
			continue
		}
		if services[t.Name] {
			a.serviceErrorf(e.Sp, "service task %q cannot depend on service task %q", t.Name, e.Name)
			continue
		}
		a.serviceErrorf(e.Sp, "task %q cannot run service task %q as a dependency or hook: a service runs until it is stopped. Start it with its %s__start tool",
			t.Name, e.Name, ast.ToolName(e.Name))
	}
}

// checkServiceToolNames reports a tool of a service task whose name another
// task's tool, or another service task's tool, already has. Every task
// counts, whatever its platform or [private] says, so that a Runefile is
// valid everywhere or nowhere.
func (a *analyzer) checkServiceToolNames(services []*ast.Task) {
	tasks := map[string]string{}
	for _, t := range a.file.Tasks {
		tasks[ast.ToolName(t.Name)] = t.Name
	}
	owners := map[string]string{}
	for _, s := range services {
		span := s.Attr(ast.AttrService).Sp
		for _, suffix := range ast.ServiceToolSuffixes {
			name := ast.ToolName(s.Name) + suffix
			if other, ok := tasks[name]; ok {
				a.serviceErrorf(span, "the tool %q of service task %q is also the tool of task %q; rename one of them", name, s.Name, other)
				continue
			}
			if other, ok := owners[name]; ok {
				a.serviceErrorf(span, "the tool %q of service task %q is also a tool of service task %q; rename one of them", name, s.Name, other)
				continue
			}
			owners[name] = s.Name
		}
	}
}

func (a *analyzer) serviceErrorf(span token.Span, format string, args ...any) {
	a.diags.Codef(diag.CodeInvalidService, span, format, args...)
}
