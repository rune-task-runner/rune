package cli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rune-task-runner/rune/internal/receipt"
	"github.com/rune-task-runner/rune/mcpserver"
)

// receiptServiceAdapter is a service adapter whose project is a git
// repository with `set receipts`.
func receiptServiceAdapter(t *testing.T, src string) *mcpAdapter {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	src = "set receipts\n\n" + src
	a := serviceAdapterFor(t, src)
	runefile := filepath.Join(a.root, "Runefile")
	if err := os.WriteFile(runefile, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, a.root, "init", "-q")
	a.loaded = []string{runefile}
	signer, err := newReceiptSigner(context.Background(), Options{Stderr: &bytes.Buffer{}}, runefile, a.loaded, func(s string) string { return s })
	if err != nil {
		t.Fatal(err)
	}
	a.receipts = signer
	return a
}

// receiptsOf returns the receipts of task.
func receiptsOf(t *testing.T, dir, task string) []receipt.Receipt {
	t.Helper()
	all := readReceipts(t, dir)
	return slices.DeleteFunc(all, func(r receipt.Receipt) bool { return r.Task != task })
}

// Spec 064 FR-042: a service run leaves one receipt, written when it ends,
// with status service, when it was ready and why it ended; its dependency
// leaves its own, as in a call.
func TestServiceReceiptStopped(t *testing.T) {
	port := freePort(t)
	src := strings.Replace(serviceFile(port, "10s", testServerCmd(t, port)), "dev:", "dev: prepare", 1) + "prepare:\n    @echo prepared\n"
	a := receiptServiceAdapter(t, src)
	s := startService(t, context.Background(), a, "dev", nil)
	if s.err != nil {
		t.Fatalf("start: %v", s.err)
	}
	deps := receiptsOf(t, a.root, "prepare")
	if len(deps) != 1 || deps[0].Status != receipt.StatusPassed {
		t.Fatalf("the dependency's receipts = %+v", deps)
	}
	if got := receiptsOf(t, a.root, "dev"); len(got) != 0 {
		t.Fatalf("a receipt was written while the service runs: %+v", got)
	}
	if err := s.proc.Stop(mcpserver.StopLeaseExpired); err != nil {
		t.Fatal(err)
	}
	got := receiptsOf(t, a.root, "dev")
	if len(got) != 1 {
		t.Fatalf("%d receipts for the service", len(got))
	}
	rc := got[0]
	if rc.Status != receipt.StatusService || rc.Service == nil || rc.Service.End != receipt.ServiceStopped || rc.Service.Reason != mcpserver.StopLeaseExpired || rc.Service.ReadyAt == nil {
		t.Fatalf("receipt = %+v, service %+v", rc, rc.Service)
	}
	if !rc.Service.ReadyAt.After(rc.StartedAt) || rc.FinishedAt.Before(*rc.Service.ReadyAt) {
		t.Errorf("started %v, ready %v, finished %v", rc.StartedAt, rc.Service.ReadyAt, rc.FinishedAt)
	}
	if want := s.proc.Exit(); (want == nil) != (rc.ExitCode == nil) || want != nil && *want != *rc.ExitCode {
		t.Errorf("exit code = %v, want %v", rc.ExitCode, want)
	}
	if rc.Related == nil || !slices.Equal(rc.Related.Dependencies, []string{deps[0].ID}) || rc.Channel != receipt.ChannelMCP {
		t.Errorf("related %+v, channel %s", rc.Related, rc.Channel)
	}
}

// A service that ends by itself after it was ready says it exited, with
// its status.
func TestServiceReceiptExited(t *testing.T) {
	port := freePort(t)
	a := receiptServiceAdapter(t, serviceFile(port, "10s", testServerCmd(t, port)+"; exit 7"))
	s := startService(t, context.Background(), a, "dev", nil)
	if s.err != nil {
		t.Fatalf("start: %v", s.err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	if resp, err := client.Get("http://127.0.0.1:" + port + "/exit"); err == nil {
		_ = resp.Body.Close()
	}
	<-s.proc.Done()
	got := receiptsOf(t, a.root, "dev")
	if len(got) != 1 || got[0].Status != receipt.StatusService || got[0].ExitCode == nil || *got[0].ExitCode != 7 {
		t.Fatalf("receipts = %+v", got)
	}
	if sv := got[0].Service; sv.End != receipt.ServiceExited || sv.Reason != mcpserver.CauseExited || sv.ReadyAt == nil {
		t.Errorf("service = %+v", sv)
	}
}

// A start that failed leaves its receipt when the start returns: never
// ready, the cause, and the body's status when it had one.
func TestServiceReceiptFailed(t *testing.T) {
	a := receiptServiceAdapter(t, serviceFile(freePort(t), "10s", "exit 3"))
	_ = startErr(t, startService(t, context.Background(), a, "dev", nil))
	got := receiptsOf(t, a.root, "dev")
	if len(got) != 1 || got[0].Status != receipt.StatusService || got[0].ExitCode == nil || *got[0].ExitCode != 3 {
		t.Fatalf("receipts = %+v", got)
	}
	if sv := got[0].Service; sv.End != receipt.ServiceFailed || sv.Reason != mcpserver.CauseExited || sv.ReadyAt != nil {
		t.Errorf("service = %+v", sv)
	}

	slow := receiptServiceAdapter(t, serviceFile(freePort(t), "1s", "sleep 5"))
	_ = startErr(t, startService(t, context.Background(), slow, "dev", nil))
	got = receiptsOf(t, slow.root, "dev")
	if len(got) != 1 || got[0].ExitCode != nil || got[0].Service.Reason != mcpserver.CauseDeadline {
		t.Fatalf("a start past its deadline: %+v", got)
	}
}

// A run whose gate declined launched nothing: its receipt is a call's.
func TestServiceReceiptRefused(t *testing.T) {
	a := receiptServiceAdapter(t, "[confirm(\"sure?\")]\n"+serviceFile(freePort(t), "10s", "exit 3"))
	s := startService(t, context.Background(), a, "dev", nil)
	if s.err == nil {
		t.Fatal("a start that needs a confirmation started")
	}
	got := receiptsOf(t, a.root, "dev")
	if len(got) != 1 || got[0].Status != receipt.StatusRefused || got[0].Service != nil {
		t.Fatalf("receipts = %+v", got)
	}
}

func TestServiceLaunchEnd(t *testing.T) {
	var order []string
	l := &serviceLaunch{ended: func() { order = append(order, "flushed") }}
	l.whenEnded(func() { order = append(order, "receipt") })
	if len(order) != 0 {
		t.Fatal("whenEnded ran before the end")
	}
	l.end()
	if !slices.Equal(order, []string{"flushed", "receipt"}) {
		t.Errorf("order = %v", order)
	}
	l.whenEnded(func() { order = append(order, "late") })
	if order[len(order)-1] != "late" {
		t.Error("whenEnded after the end did not run at once")
	}

	if l.launched() {
		t.Error("a launch with no process and no error launched")
	}
	l.err = errors.New("odd")
	if end := l.receiptEnd(); !l.launched() || end.End != receipt.ServiceFailed || end.Reason != mcpserver.CauseWorker || end.exit != nil || end.ReadyAt != nil {
		t.Errorf("end of a launch that failed oddly = %+v", end)
	}
}
