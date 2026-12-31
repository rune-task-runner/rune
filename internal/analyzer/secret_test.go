package analyzer

import (
	"runtime"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/diag"
)

// Spec 067 contracts/runefile-attribute.md.
func TestSecretAccepted(t *testing.T) {
	for name, src := range map[string]string{
		"every provider": `[secret("AWS_PROFILE", from="aws-sso:prod")]
[secret("A", from="vault:secret/data/app#password")]
[secret("B", from="op://Prod/db main/password")]
[secret("C", from="gcp-sm:projects/p/secrets/s/versions/latest")]
t:
    @x
`,
		"one list":    "[secret(\"A\", from=\"op://a/b/c\"), secret(\"B\", from=\"op://a/b/d\"), confirm]\nt:\n    @x\n",
		"with others": "[env(\"E\", \"1\")]\n[cache(inputs=[\"a\"])]\n[verify(\"true\")]\n[secret(\"A\", from=\"op://a/b/c\")]\nt:\n    @x\n",
		"two tasks":   "[secret(\"A\", from=\"op://a/b/c\")]\nt:\n    @x\n[secret(\"A\", from=\"op://a/b/c\")]\nu (python):\n    x\n",
	} {
		t.Run(name, func(t *testing.T) {
			if got := analyzeDiags(t, src); got.HasErrors() {
				t.Errorf("unexpected diagnostics: %v", got)
			}
		})
	}
}

func TestSecretRejected(t *testing.T) {
	const ok = `[secret("A", from="op://a/b/c")]`
	const body = "\nt:\n    @x\n"
	cases := []struct {
		name, src string
		want      wantDiag
	}{
		{"name", `[secret("A-B", from="op://a/b/c")]` + body, wantDiag{`"A-B" is not a variable name`, `"A-B"`, 1}},
		{"no from", `[secret("A")]` + body, wantDiag{`[secret] needs from="provider:reference"`, `secret("A")`, 1}},
		{"from twice", `[secret("A", from="op://a/b/c", from="op://a/b/d")]` + body, wantDiag{`[secret] argument "from" given twice`, "from", 1}},
		{"reference", `[secret("A", from="vault:x")]` + body, wantDiag{`from "vault:x" does not name a Vault path and a field: vault:PATH#FIELD`, `"vault:x"`, 1}},
		{"interpolation", `[secret("A", from="aws-sso:{{env}}")]` + body, wantDiag{"from is fixed text: no argument or variable can choose a secret", `"aws-sso:{{env}}"`, 1}},
		{"aws in another name", `[secret("KEY", from="aws-sso:prod")]` + body, wantDiag{"aws-sso: gives AWS credentials: bind it to AWS_PROFILE", `"KEY"`, 1}},
		{"profile from another", `[secret("AWS_PROFILE", from="op://a/b/c")]` + body, wantDiag{"AWS_PROFILE holds a profile, not a credential: bind it from aws-sso:", `"AWS_PROFILE"`, 1}},
		{"the mark of an agent's run", `[secret("RUNE_AGENT_RUN", from="op://a/b/c")]` + body, wantDiag{`"RUNE_AGENT_RUN" is a variable Rune sets`, `"RUNE_AGENT_RUN"`, 1}},
		{"a token in the bundle", "[secret(\"AWS_BEARER_TOKEN_BEDROCK\", from=\"op://a/b/c\")]\n[secret(\"AWS_PROFILE\", from=\"aws-sso:p\")]" + body, wantDiag{`"AWS_BEARER_TOKEN_BEDROCK" is one of the variables AWS_PROFILE sets`, `"AWS_BEARER_TOKEN_BEDROCK"`, 1}},
		{"twice", ok + "\n" + ok + body, wantDiag{`variable "A" is set twice`, `"A"`, 2}},
		{"env too", ok + "\n[env(\"A\", \"1\")]" + body, wantDiag{`variable "A" is set twice`, `"A"`, 1}},
		{"in the bundle", "[secret(\"AWS_SESSION_TOKEN\", from=\"op://a/b/c\")]\n[secret(\"AWS_PROFILE\", from=\"aws-sso:p\")]" + body, wantDiag{`"AWS_SESSION_TOKEN" is one of the variables AWS_PROFILE sets`, `"AWS_SESSION_TOKEN"`, 1}},
		{"env in the bundle", "[env(\"AWS_SESSION_TOKEN\", \"x\")]\n[secret(\"AWS_PROFILE\", from=\"aws-sso:p\")]" + body, wantDiag{`"AWS_SESSION_TOKEN" is one of the variables AWS_PROFILE sets`, `env("AWS_SESSION_TOKEN", "x")`, 1}},
		{"agent", ok + "\nt (agent):\n    do it\n", wantDiag{"an (agent) task cannot use [secret]: its agent would hold the credential", `secret("A", from="op://a/b/c")`, 1}},
		{"service", "[service(ready=\"http://localhost:1/\")]\n" + ok + body, wantDiag{"a [service] task cannot use [secret]: the service outlives the credential", `secret("A", from="op://a/b/c")`, 2}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var got []diag.Diagnostic
			for _, d := range analyzeDiags(t, c.src) {
				if d.Code == diag.CodeInvalidSecret {
					got = append(got, d)
				}
			}
			if len(got) != 1 {
				t.Fatalf("got %d RUNE2027 diagnostics: %v", len(got), got)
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
	// A misspelled from is reported with the argument it was meant to be, and
	// as missing.
	got := analyzeDiags(t, `[secret("A", form="op://a/b/c")]`+body)
	if len(got) != 2 || !strings.Contains(got[0].Message, `unknown [secret] argument "form" (expected from) (did you mean "from"?)`) {
		t.Errorf("misspelled from: %v", got)
	}
}

// Windows has one variable where other systems have two.
func TestSecretNamesThatDifferInCase(t *testing.T) {
	const a, aws = `[secret("TOKEN", from="op://a/b/c")]`, `[secret("AWS_PROFILE", from="aws-sso:p")]`
	for src, want := range map[string]string{
		a + "\n" + `[secret("token", from="op://a/b/d")]`:               `variable "token" is set twice`,
		`[env("token", "x")]` + "\n" + a:                                `variable "TOKEN" is set twice`,
		aws + "\n" + `[secret("aws_session_token", from="op://a/b/c")]`: `"aws_session_token" is one of the variables AWS_PROFILE sets`,
		aws + "\n" + `[env("aws_session_token", "x")]`:                  `"aws_session_token" is one of the variables AWS_PROFILE sets`,
		`[secret("aws_profile", from="op://a/b/c")]`:                    "AWS_PROFILE holds a profile, not a credential: bind it from aws-sso:",
		`[secret("rune_agent_run", from="op://a/b/c")]`:                 `"rune_agent_run" is a variable Rune sets`,
	} {
		got := analyzeDiags(t, src+"\nt:\n    @x\n")
		if runtime.GOOS != "windows" {
			if got.HasErrors() {
				t.Errorf("%s: %v", src, got)
			}
			continue
		}
		if len(got) != 1 || got[0].Message != want {
			t.Errorf("%s: %v, want %q", src, got, want)
		}
	}
}
