package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/mcpserver"
)

// Spec 066 US2: what an agent's call says about a check.

func onlyVerification(t *testing.T, res mcpserver.Result) string {
	t.Helper()
	if len(res.Verifications) != 1 {
		t.Fatalf("verifications = %+v, want one", res.Verifications)
	}
	data, err := json.Marshal(res.Verifications[0])
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMCPVerificationOutcomes(t *testing.T) {
	cases := []struct {
		name, attr, body string
		exit             int
		want             string
	}{
		{"passed", `[verify("true")]`, "@echo body", 0, `{"task":"t","bodyExitCode":0,"outcome":"passed","exitCode":0}`},
		{"failed", `[verify("exit 22")]`, "@echo body", 22, `{"task":"t","bodyExitCode":0,"outcome":"failed","exitCode":22}`},
		{"timed out", `[verify("while true; do :; done", timeout="1s")]`, "@echo body", 1, `{"task":"t","bodyExitCode":0,"outcome":"timed-out","timeout":"1s"}`},
		{"could not run", `[verify("if then")]`, "@echo body", 1, `{"task":"t","bodyExitCode":0,"outcome":"error"}`},
		{"body failed", `[verify("true")]`, "@exit 3", 3, `{"task":"t","bodyExitCode":3,"outcome":"not-run"}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := callTask(t, adapterFor(t, c.attr+"\nt:\n    "+c.body+"\n"), "t")
			if res.ExitCode != c.exit {
				t.Errorf("exit = %d, want %d", res.ExitCode, c.exit)
			}
			if got := onlyVerification(t, res); got != c.want {
				t.Errorf("verification = %s, want %s", got, c.want)
			}
			failed := c.exit != 0 && c.name != "body failed"
			if strings.Contains(res.Stderr, `rune: verification of task "t"`) != failed {
				t.Errorf("stderr = %q", res.Stderr)
			}
		})
	}
	if res := callTask(t, adapterFor(t, "t:\n    @exit 1\n"), "t"); res.Verifications != nil {
		t.Errorf("without [verify]: %+v", res.Verifications)
	}
}

// A body that never started has nothing to say about its check.
func TestMCPVerificationOfARefusal(t *testing.T) {
	a := adapterFor(t, "[agent-allow(env=\"staging\")]\n[verify(\"echo x > check.done\")]\ndeploy env:\n    @echo x > body.done\n")
	res, err := a.Call(t.Context(), "deploy", map[string]string{"env": "prod"})
	if err == nil && res.ExitCode == 0 {
		t.Error("the call was allowed")
	}
	if res.Verifications != nil || len(markers(t, a)) != 0 {
		t.Errorf("verifications %+v, ran %v", res.Verifications, markers(t, a))
	}
	res, err = a.Call(t.Context(), "deploy", map[string]string{"env": "staging"})
	if err != nil || res.ExitCode != 0 || len(markers(t, a)) != 2 {
		t.Errorf("staging: %+v, %v, ran %v", res, err, markers(t, a))
	}
}

// Neither has a body that Rune stopped before its first line.
func TestMCPVerificationOfABodyThatNeverStarted(t *testing.T) {
	for name, src := range map[string]string{
		"unset variable":      "[verify(\"true\")]\nt:\n    @echo {{env(\"NO_SUCH_VAR_066\")}}\n",
		"missing interpreter": "[script(\"no-such-interpreter-066\")]\n[verify(\"true\")]\nt:\n    x\n",
	} {
		t.Run(name, func(t *testing.T) {
			res := callTask(t, adapterFor(t, src), "t")
			if res.ExitCode == 0 || res.Verifications != nil {
				t.Errorf("exit %d, verifications %+v", res.ExitCode, res.Verifications)
			}
		})
	}
}

// FR-011: the output of the check is masked and bounded as the body's is,
// and so are the command and the reason of a summary.
func TestMCPVerificationOutput(t *testing.T) {
	const secret = "hunter2-super-secret"
	a := adapterFor(t, "[agent-summary]\n[verify(\"echo out=$MY_API_TOKEN; echo err=$MY_API_TOKEN >&2; test {{env(\\\"MY_API_TOKEN\\\")}} = x\")]\nt:\n    @echo body\n")
	t.Setenv("MY_API_TOKEN", secret)
	a.baseEnv = []string{"MY_API_TOKEN=" + secret}
	a.maskSet = deriveMaskSet(a.baseEnv, a.tasks, nil, nil)
	res := callTask(t, a, "t")
	data, _ := json.Marshal(res)
	if strings.Contains(string(data), secret) || !strings.Contains(res.Stdout, "out=***") || !strings.Contains(res.Stderr, "err=***") {
		t.Errorf("result = %s", data)
	}
	want := mcpserver.FailureSummary{Kind: mcpserver.FailureVerification, Task: "t", FailedTask: "t", Reason: "exit status 1"}
	if res.Failure == nil || res.Failure.Kind != want.Kind || res.Failure.FailedTask != "t" || res.Failure.Reason != want.Reason ||
		!strings.Contains(res.Failure.Command, "test *** = x") || res.Failure.Line != 0 {
		t.Errorf("Failure = %+v", res.Failure)
	}

	b := adapterFor(t, "[verify(\""+strings.ReplaceAll(xs(5000), `"`, `\"`)+"\")]\nt:\n    @echo body\n")
	b.outputLimit = mcpserver.MinOutputLimit
	if res := callTask(t, b, "t"); len(res.Stdout) > mcpserver.MinOutputLimit+64 {
		t.Errorf("%d bytes of stdout", len(res.Stdout))
	}
}

// [problems] reads what the body reported, not the check.
func TestMCPVerificationAndProblems(t *testing.T) {
	a := problemsAdapter(t, "[problems(\"go\")]\n[verify(\"echo 'check.go:1:1: from the check' >&2; exit 1\")]\nt:\n    @echo 'body.go:2:2: from the body' >&2\n")
	rep := onlyReport(t, callTask(t, a, "t"))
	if len(rep.Problems) != 1 || rep.Problems[0].File != "body.go" {
		t.Errorf("problems = %+v", rep.Problems)
	}
}

// The output of a failed check comes before the fix suggestion of its hooks.
func TestMCPVerificationFixSuggestion(t *testing.T) {
	a := adapterFor(t, "[verify(\"echo unhealthy; exit 1\")]\nt: || h\n    @echo body\nh:\n    @echo \"phase $RUNE_FAILED_PHASE\"\n")
	res := callTask(t, a, "t")
	if res.FixSuggestion != "phase verification" || res.Stdout != "body\nunhealthy\n" {
		t.Errorf("result = %+v", res)
	}
}

// A dependency's check is listed too, in the order the runs ended.
func TestMCPVerificationsOfDependencies(t *testing.T) {
	a := adapterFor(t, "[verify(\"true\")]\ndep:\n    @echo dep\n[verify(\"exit 2\")]\nt: dep\n    @echo t\n")
	res := callTask(t, a, "t")
	if len(res.Verifications) != 2 || res.Verifications[0].Task != "dep" || res.Verifications[1].Task != "t" {
		t.Errorf("verifications = %+v", res.Verifications)
	}
}

// Listing the tools runs nothing.
func TestMCPVerifyListingRunsNothing(t *testing.T) {
	a := adapterFor(t, "# Deploy.\n[verify(\"echo x > check.done\")]\nt:\n    @echo x > body.done\n")
	_ = a.Tasks()
	if done, _ := filepath.Glob(filepath.Join(a.workDir, "*.done")); len(done) != 0 {
		t.Errorf("ran %v", done)
	}
}
