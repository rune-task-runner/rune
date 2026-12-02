//go:build unix

package cli

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/sandbox"
	"github.com/rune-task-runner/rune/mcpserver"
)

// Spec 064 US5: a service is refused as a call is when the sandbox is
// unavailable, and nothing of it runs.
func TestStartServiceSandboxUnavailable(t *testing.T) {
	port := freePort(t)
	a, stub := confinedAdapter(t, serviceFile(port, "", "touch marker", testServerCmd(t, port)))
	stub.setProbe(sandbox.ErrNotFound)
	s := startService(t, context.Background(), a, "dev", nil)
	want := `task "dev" was not run: the sandbox is unavailable: bubblewrap (bwrap) was not found on the PATH. Install bubblewrap, or turn the sandbox off with --sandbox off or RUNE_SANDBOX=off to run tasks unsandboxed.`
	if s.err == nil || s.err.Error() != want {
		t.Fatalf("error = %v, want %q", s.err, want)
	}
	if exists(filepath.Join(a.root, "marker")) || len(stub.specs) != 0 {
		t.Error("the service ran")
	}
}

// Review finding: a sandbox that did not start is not trusted for the next
// start, as for a call: the backend is asked again.
func TestStartServiceSandboxStartFailure(t *testing.T) {
	a, stub := confinedAdapter(t, serviceFile(freePort(t), "10s", "exit 0"))
	stub.command = func(ctx context.Context, _ []string) *exec.Cmd {
		return exec.CommandContext(ctx, "sh", "-c", "echo 'bwrap: no namespaces' >&2; exit 1")
	}
	se := startErr(t, startService(t, context.Background(), a, "dev", nil))
	if se.Cause != mcpserver.CauseWorker {
		t.Errorf("start = %+v, want the cause worker", se)
	}
	before := stub.probeCount()
	if err := a.sandbox.ready(context.Background()); err != nil || stub.probeCount() != before+1 {
		t.Errorf("after a failed start: %v, %d probes, want %d", err, stub.probeCount(), before+1)
	}
}

// A service whose body is a script runs it under its interpreter, as a
// call's body does.
func TestStartServiceScriptBody(t *testing.T) {
	port := freePort(t)
	a := serviceAdapterFor(t, "[script(\"/bin/sh\")]\n"+serviceFile(port, "10s", "echo from the script", testServerCmd(t, port)))
	s := startService(t, context.Background(), a, "dev", nil)
	if s.err != nil {
		t.Fatalf("start: %v\nstderr: %s", s.err, s.stderr.String())
	}
	if got := s.stdout.String(); !strings.HasPrefix(got, "from the script\n") {
		t.Errorf("stdout = %q", got)
	}
}

// A service in the sandbox is launched through the backend with the task's
// spec, and leaves no orphan record: the sandbox ends with the server.
func TestStartServiceConfined(t *testing.T) {
	a, stub := confinedAdapter(t, serviceFile(freePort(t), "10s", "exit 3"))
	se := startErr(t, startService(t, context.Background(), a, "dev", nil))
	if se.Cause != mcpserver.CauseExited || se.ExitCode == nil || *se.ExitCode != 3 {
		t.Errorf("start = %+v", se)
	}
	if spec := stub.lastSpec(); spec.Workspace != a.root || spec.Network {
		t.Errorf("spec = %+v", spec)
	}
	if exists(orphanDir(a.root)) {
		t.Error("a service in the sandbox left a record")
	}

	outside, _ := confinedAdapter(t, "[working-directory(\"/\")]\n"+serviceFile(freePort(t), "10s", "exit 0"))
	s := startService(t, context.Background(), outside, "dev", nil)
	if s.err == nil || !strings.Contains(s.err.Error(), "is outside the project") {
		t.Errorf("start outside the project = %v", s.err)
	}
}
