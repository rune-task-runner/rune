package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rune-task-runner/rune/internal/receipt"
)

// Spec 064 US7: through the binary, a start and a stop leave the calls and
// the service's events in the audit log, and with `set receipts` one
// `service` receipt, which `rune verify` does not accept.
func TestServiceMCP_RecordsAndReceipt(t *testing.T) {
	dir, _ := devServer(t)
	runefile := filepath.Join(dir, "Runefile")
	data, err := os.ReadFile(runefile)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, runefile, "set receipts\n\n"+string(data))
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	rcptGit(t, dir, "init", "-q")
	rcptGit(t, dir, "add", "-A")
	rcptGit(t, dir, "commit", "-qm", "init")
	env := []string{"XDG_STATE_HOME=" + t.TempDir(), "RUNE_RECEIPT_KEY="}

	cmd := exec.Command(runeBin, "mcp", "--color=never")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "it", Version: "v1"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.CommandTransport{Command: cmd, TerminateDuration: serviceTimeout}, nil)
	if err != nil {
		t.Fatalf("connecting: %v\n%s", err, stderr.String())
	}
	text, isErr := serviceCall(t, cs, "dev__start", nil)
	wantServiceText(t, text, isErr, "dev: ready at ")
	text, isErr = serviceCall(t, cs, "dev__stop", nil)
	wantServiceText(t, text, isErr, "dev: stopped at ")
	if err := cs.Close(); err != nil {
		t.Logf("close: %v", err)
	}

	log := run(t, dir, env, "log", "--json")
	if log.code != 0 {
		t.Fatalf("rune log: %d %s", log.code, log.stderr)
	}
	var startID string
	var events []map[string]any
	for line := range strings.Lines(log.stdout) {
		var a map[string]any
		if err := json.Unmarshal([]byte(line), &a); err != nil {
			t.Fatalf("a line is not JSON: %q", line)
		}
		switch {
		case a["type"] == "call" && a["tool"] == "dev__start":
			startID, _ = a["id"].(string)
			if a["outcome"] != "completed" || a["exitCode"] != float64(0) {
				t.Errorf("start call = %v", a)
			}
		case a["type"] == "service":
			events = append(events, a)
		}
	}
	if len(events) != 2 || events[0]["event"] != "ready" || events[1]["event"] != "stopped" || events[1]["reason"] != "requested" {
		t.Fatalf("service records = %v\nlog:\n%s", events, log.stdout)
	}
	for _, ev := range events {
		if ev["call"] != startID || ev["task"] != "dev" || ev["instance"] == "" {
			t.Errorf("event %v does not name the start call %s", ev, startID)
		}
	}
	text = run(t, dir, env, "log").stdout
	if !strings.Contains(text, "dev__start") || !strings.Contains(text, " ready after ") || !strings.Contains(text, ": requested\n") {
		t.Errorf("rune log:\n%s", text)
	}

	var services []receipt.Receipt
	for _, rc := range rcptRead(t, dir, env) {
		if rc.Task == "dev" {
			services = append(services, rc)
		}
	}
	if len(services) != 1 || services[0].Status != receipt.StatusService || services[0].Service == nil ||
		services[0].Service.End != receipt.ServiceStopped || services[0].Service.Reason != "requested" || services[0].Service.ReadyAt == nil {
		t.Fatalf("receipts = %+v", services)
	}
	verify := run(t, dir, env, "verify", "HEAD", "dev")
	if verify.code != 1 || !strings.Contains(verify.stdout+verify.stderr, "a service run, not evidence that the task passes") {
		t.Errorf("rune verify HEAD dev: exit %d\n%s%s", verify.code, verify.stdout, verify.stderr)
	}
}
