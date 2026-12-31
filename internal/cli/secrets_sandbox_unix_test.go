//go:build unix

package cli

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

// Spec 067 FR-009: the fetch happens in the server, the value reaches the
// worker, and the task gets no network from it. The stub backend runs the
// preflight, the launcher and the worker.
func TestSecretConfined(t *testing.T) {
	p := fakeProviders(t)
	a, stub := confinedAdapter(t, secretAttr+"[verify(\"test ${#DB_PASSWORD} = 14\")]\nt:\n    @echo \"${#DB_PASSWORD} $DB_PASSWORD\"\n")
	allowSecrets(a, "t"+secretGrant)
	if res := callTask(t, a, "t"); res.ExitCode != 0 || res.Stdout != "14 ***\n" {
		t.Errorf("result = %+v", res)
	}
	if len(stub.specs) != 2 || stub.specs[0].Network || stub.specs[1].Network {
		t.Errorf("sandboxes = %+v", stub.specs)
	}
	p.wantCalls(1)
}

// The value is in no argument of the sandbox, which every user can read.
func TestSecretIsNotAnArgumentOfTheSandbox(t *testing.T) {
	fakeProviders(t)
	a, stub := confinedAdapter(t, secretAttr+"t:\n    @echo \"${#DB_PASSWORD}\"\n")
	allowSecrets(a, "t"+secretGrant)
	var args []string
	stub.command = func(ctx context.Context, argv []string) *exec.Cmd {
		args = append(args, argv...)
		return exec.CommandContext(ctx, argv[0], argv[1:]...)
	}
	if res := callTask(t, a, "t"); res.ExitCode != 0 || res.Stdout != "14\n" {
		t.Fatalf("result = %+v", res)
	}
	if len(args) == 0 || strings.Contains(strings.Join(args, " "), fetched) {
		t.Errorf("arguments %q", args)
	}
}
