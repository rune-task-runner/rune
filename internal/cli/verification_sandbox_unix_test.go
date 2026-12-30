//go:build unix

package cli

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// Spec 066 FR-012: the check is confined as the body is. The stub backend
// runs the preflight, the launcher and the worker.

func TestVerifyConfined(t *testing.T) {
	a, stub := confinedAdapter(t, "[verify(\"echo check; echo err >&2; exit 4\")]\nt:\n    @echo body\n\n[network]\n[verify(\"true\")]\nnet:\n    @echo body\n")
	res := callTask(t, a, "t")
	if res.ExitCode != 4 || res.Stdout != "body\ncheck\n" || !strings.Contains(res.Stderr, "err\n") {
		t.Errorf("result = %+v", res)
	}
	if got := onlyVerification(t, res); got != `{"task":"t","bodyExitCode":0,"outcome":"failed","exitCode":4}` {
		t.Errorf("verification = %s", got)
	}
	if len(stub.specs) != 2 || stub.specs[0].Network || stub.specs[1].Network || stub.specs[1].Workspace != stub.specs[0].Workspace {
		t.Errorf("sandboxes = %+v", stub.specs)
	}
	// The sandbox can be why a check fails, as it can be for a body.
	if !strings.Contains(res.Stderr, hintLine("t", false, a.root)) {
		t.Errorf("no hint: stderr %q", res.Stderr)
	}
	if res := callTask(t, a, "net"); res.ExitCode != 0 || len(stub.specs) != 4 || !stub.specs[3].Network {
		t.Errorf("net: %+v, sandboxes %+v", res, stub.specs)
	}
}

func TestVerifyConfinedTimeout(t *testing.T) {
	a, _ := confinedAdapter(t, "[verify(\"while true; do :; done\", timeout=\"1s\")]\nt:\n    @echo body\n")
	start := time.Now()
	res := callTask(t, a, "t")
	if got := onlyVerification(t, res); got != `{"task":"t","bodyExitCode":0,"outcome":"timed-out","timeout":"1s"}` || res.ExitCode != 1 {
		t.Errorf("exit %d, verification = %s", res.ExitCode, got)
	}
	if took := time.Since(start); took > 11*time.Second {
		t.Errorf("took %v", took)
	}
}

// A sandbox that does not start for the check: the body did run, so this is
// a failed check with its hooks, and not a body that never ran.
func TestVerifyConfinedDoesNotStart(t *testing.T) {
	a, stub := confinedAdapter(t, "[verify(\"true\")]\nt: || h\n    @echo body\nh:\n    @echo \"phase $RUNE_FAILED_PHASE\"\n")
	starts := 0
	stub.command = func(ctx context.Context, argv []string) *exec.Cmd {
		if starts++; starts == 2 {
			return exec.CommandContext(ctx, "sh", "-c", "exit 1")
		}
		return exec.CommandContext(ctx, argv[0], argv[1:]...)
	}
	res := callTask(t, a, "t")
	if got := onlyVerification(t, res); got != `{"task":"t","bodyExitCode":0,"outcome":"error"}` || res.ExitCode != 1 {
		t.Errorf("exit %d, verification = %s", res.ExitCode, got)
	}
	if !strings.Contains(res.Stderr, `verification of task "t" could not run: `) || res.FixSuggestion != "phase verification" {
		t.Errorf("result = %+v", res)
	}
}

// The check has the /tmp of its body, and another run has not.
func TestVerifyConfinedSharesTmp(t *testing.T) {
	a, stub := confinedAdapter(t, "[verify(\"true\")]\nt: || h\n    @echo body\n[verify(\"true\")]\nfails: || h\n    @exit 3\n[verify(\"true\")]\nh:\n    @echo hook\n\nplain:\n    @echo body\n")
	callTask(t, a, "t")
	callTask(t, a, "plain")
	callTask(t, a, "fails")
	if len(stub.specs) != 6 {
		t.Fatalf("%d sandboxes, want 6", len(stub.specs))
	}
	tmp := make([]string, len(stub.specs))
	for i, spec := range stub.specs {
		tmp[i] = spec.Tmp
		if _, err := os.Stat(spec.Tmp); !os.IsNotExist(err) {
			t.Errorf("sandbox %d left %s: %v", i, spec.Tmp, err)
		}
	}
	// The body and check of t, plain, the body of fails, and those of h.
	if tmp[0] != tmp[1] || tmp[4] != tmp[5] {
		t.Errorf("a check has another /tmp than its body: %q", tmp)
	}
	if tmp[1] == tmp[2] || tmp[2] == tmp[3] || tmp[3] == tmp[4] {
		t.Errorf("two runs share a /tmp: %q", tmp)
	}
}
