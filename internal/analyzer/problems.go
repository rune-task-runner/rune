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

// problemsArguments are the names [problems(...)] takes after the adapter,
// in the order a diagnostic lists them.
var problemsArguments = []string{"format", "report"}

// checkProblems validates [problems] (spec 063, RUNE2023). An attribute the
// engine would not read as written is an error, so a Runefile never reads as
// parsing output it then leaves alone.
func (a *analyzer) checkProblems() {
	for _, t := range a.file.Tasks {
		if attr := a.firstOf(t, ast.AttrProblems, diag.CodeInvalidProblems); attr != nil {
			a.checkProblemsArgs(attr)
		}
	}
}

func (a *analyzer) checkProblemsArgs(attr *ast.Attribute) {
	adapter, known := ast.ProblemAdapterNamed(attr.Str)
	if !known {
		// The parser reported a missing adapter; an unknown one is ours.
		if attr.StrSp != (token.Span{}) {
			names := make([]string, len(ast.ProblemAdapters))
			for i, ad := range ast.ProblemAdapters {
				names[i] = ad.Name
			}
			msg := fmt.Sprintf("unknown problems adapter %q (expected %s)", attr.Str, ast.ProblemAdapterNames())
			if near, found := suggest.Nearest(attr.Str, names); found {
				msg += fmt.Sprintf(" (did you mean %q?)", near)
			}
			a.problemsErrorf(attr.StrSp, "%s", msg)
		}
		return
	}
	seen := map[string]bool{}
	for _, arg := range attr.Allow {
		switch {
		case !slices.Contains(problemsArguments, arg.Name):
			a.problemsErrorf(arg.NameSp, "unknown problems argument %q (expected %s)", arg.Name, strings.Join(problemsArguments, ", "))
		case seen[arg.Name]:
			a.problemsErrorf(arg.NameSp, "duplicate problems argument %q", arg.Name)
		case arg.Name == "format":
			seen[arg.Name] = true
			if !slices.Contains(adapter.Formats, arg.Value) {
				a.problemsErrorf(arg.ValueSp, "%s", formatMessage(adapter, arg.Value))
			}
		default: // report
			seen[arg.Name] = true
			if !adapter.Report {
				a.problemsErrorf(arg.NameSp, "only the pytest adapter reads a report file")
			} else if why := ast.PlanPathError(arg.Value); why != "" {
				a.problemsErrorf(arg.ValueSp, "problems report %q %s", arg.Value, why)
			}
		}
	}
}

// formatMessage says which formats an adapter reads, for a format it does
// not.
func formatMessage(adapter ast.ProblemAdapter, got string) string {
	if len(adapter.Formats) == 1 {
		return fmt.Sprintf("the %s adapter reads format %q only", adapter.Name, adapter.Formats[0])
	}
	quoted := make([]string, len(adapter.Formats))
	for i, f := range adapter.Formats {
		quoted[i] = fmt.Sprintf("%q", f)
	}
	return fmt.Sprintf("the %s adapter reads format %s, not %q", adapter.Name, strings.Join(quoted, " or "), got)
}

func (a *analyzer) problemsErrorf(span token.Span, format string, args ...any) {
	a.diags.Codef(diag.CodeInvalidProblems, span, format, args...)
}
