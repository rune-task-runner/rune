//go:build unix

package integration

import (
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// An interrupt during the check ends it with what it started, as one during
// a body does: exit 130 and no failure hook.
func TestVerifyInterrupted(t *testing.T) {
	dir := writeRunefile(t, "[verify(\"echo ready; sh -c 'sleep 30 & wait'\")]\nt: || h\n    @echo body\nh:\n    @echo hook\n")
	cmd := exec.Command(runeBin, "t")
	cmd.Dir = dir
	ready := &readyWriter{ready: make(chan struct{})}
	var stderr strings.Builder
	cmd.Stdout, cmd.Stderr = ready, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready.ready:
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("the check did not start")
	}
	start := time.Now()
	_ = cmd.Process.Signal(os.Interrupt)
	_ = cmd.Wait()
	if code := cmd.ProcessState.ExitCode(); code != 130 || strings.Contains(stderr.String(), "diagnosing") {
		t.Errorf("exit %d, stderr %q", code, stderr.String())
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %v", took)
	}
}

// Spec 066 FR-012 in a real sandbox: the check can write in the project and
// nowhere else, and has no network without [network].
func TestSandboxVerify(t *testing.T) {
	requireSandbox(t)
	f := sandboxProject(t, "")
	f.write(t, "Runefile", "# Check where it can write.\n[verify(\"echo x > inside.done; ! (echo x > '"+f.outside+"/leak') 2>/dev/null\")]\nconfined:\n    @echo body\n\n# Check what it left in /tmp.\n[verify(\"test -s /tmp/rune-066-report\")]\nreport:\n    @echo ok > /tmp/rune-066-report\n")
	cs, _, _ := f.server(t, nil)
	res := callTask(t, cs, "confined", nil)
	if res.exit != 0 || !strings.Contains(res.text, "[verification - from rune]\nconfined: passed (body exit 0)") {
		t.Errorf("result = %+v", res)
	}
	if !hasMarker(f.dir, "inside.done") || hasMarker(f.outside, "leak") {
		t.Error("the check wrote outside the project, or could not write in it")
	}
	if res := callTask(t, cs, "report", nil); res.exit != 0 {
		t.Errorf("the check does not see its body's /tmp: %+v", res)
	}
}
