package analyzer

import (
	"fmt"
	"slices"
	"strings"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/diag"
	"github.com/rune-task-runner/rune/internal/secrets"
	"github.com/rune-task-runner/rune/internal/suggest"
	"github.com/rune-task-runner/rune/internal/token"
)

// checkSecrets validates [secret] (spec 067, RUNE2027): the variable, the
// reference, and what the attribute cannot be combined with.
func (a *analyzer) checkSecrets() {
	for _, t := range a.file.Tasks {
		var set []string // compared with SameName: on Windows case does not count
		bundle := false
		for _, attr := range t.Attributes {
			switch attr.Kind {
			case ast.AttrEnv:
				set = append(set, attr.Str)
			case ast.AttrSecret:
				bundle = bundle || attr.Str == secrets.AWSProfile
			}
		}
		for _, attr := range t.Attributes {
			// The body would not get it: the profile's credentials replace it.
			if attr.Kind == ast.AttrEnv && bundle && !secrets.SameName(attr.Str, secrets.AWSProfile) && secrets.IsAWSVariable(attr.Str) {
				a.secretErrorf(attr.Sp, "%q is one of the variables %s sets", attr.Str, secrets.AWSProfile)
			}
			// The parser reported a missing name.
			if attr.Kind != ast.AttrSecret || attr.StrSp == (token.Span{}) {
				continue
			}
			switch {
			case t.Executor == ast.ExecAgent:
				a.secretErrorf(attr.Sp, "an (agent) task cannot use [secret]: its agent would hold the credential")
			case t.Attr(ast.AttrService) != nil:
				a.secretErrorf(attr.Sp, "a [service] task cannot use [secret]: the service outlives the credential")
			}
			name := attr.Str
			switch {
			case !secrets.ValidName(name):
				a.secretErrorf(attr.StrSp, "%q is not a variable name", name)
			case secrets.SameName(name, secrets.AgentRunVariable):
				a.secretErrorf(attr.StrSp, "%q is a variable Rune sets", name)
			case slices.ContainsFunc(set, func(s string) bool { return secrets.SameName(s, name) }):
				a.secretErrorf(attr.StrSp, "variable %q is set twice", name)
			case bundle && !secrets.SameName(name, secrets.AWSProfile) && secrets.IsAWSVariable(name):
				a.secretErrorf(attr.StrSp, "%q is one of the variables %s sets", name, secrets.AWSProfile)
			}
			set = append(set, name)
			a.checkSecretFrom(attr)
		}
	}
}

// checkSecretFrom reports what is wrong with the arguments of one [secret].
func (a *analyzer) checkSecretFrom(attr *ast.Attribute) {
	seen := false
	for _, arg := range attr.Allow {
		switch {
		case arg.Name != "from":
			msg := fmt.Sprintf("unknown [secret] argument %q (expected from)", arg.Name)
			if near, found := suggest.Nearest(arg.Name, []string{"from"}); found {
				msg += fmt.Sprintf(" (did you mean %q?)", near)
			}
			a.secretErrorf(arg.NameSp, "%s", msg)
		case seen:
			a.secretErrorf(arg.NameSp, "[secret] argument %q given twice", arg.Name)
		default:
			seen = true
			ref, err := secrets.Parse(arg.Value)
			switch {
			case strings.Contains(arg.Value, "{{"):
				a.secretErrorf(arg.ValueSp, "from is fixed text: no argument or variable can choose a secret")
			case err != nil:
				a.secretErrorf(arg.ValueSp, "from %q %v", arg.Value, err)
			case ref.Provider == secrets.ProviderAWS && attr.Str != secrets.AWSProfile:
				a.secretErrorf(attr.StrSp, "%s: gives AWS credentials: bind it to %s", secrets.ProviderAWS, secrets.AWSProfile)
			case ref.Provider != secrets.ProviderAWS && secrets.SameName(attr.Str, secrets.AWSProfile):
				a.secretErrorf(attr.StrSp, "%s holds a profile, not a credential: bind it from %s:", secrets.AWSProfile, secrets.ProviderAWS)
			}
		}
	}
	if !seen {
		a.secretErrorf(attr.Sp, `[secret] needs from="provider:reference"`)
	}
}

func (a *analyzer) secretErrorf(span token.Span, format string, args ...any) {
	a.diags.Codef(diag.CodeInvalidSecret, span, format, args...)
}
