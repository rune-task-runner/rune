//go:build unix

package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// killableServer starts `rune mcp` in dir and returns a session, its
// standard error and its process.
func killableServer(t *testing.T, dir string) (*mcp.ClientSession, *syncBuffer, *exec.Cmd) {
	t.Helper()
	cmd := exec.Command(runeBin, "mcp", "--color=never")
	cmd.Dir = dir
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "it", Version: "v1"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.CommandTransport{Command: cmd, TerminateDuration: serviceTimeout}, nil)
	if err != nil {
		t.Fatalf("connecting over stdio: %v\nstderr:\n%s", err, stderr.String())
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, stderr, cmd
}

// Spec 064 R9, US7: a server killed with a service running outside the
// sandbox leaves a record; the next server warns with the command that ends
// what is left, and once that is gone removes the record.
func TestServiceMCP_KilledServerWarns(t *testing.T) {
	dir, port := devServer(t)
	cs, _, cmd := killableServer(t, dir)
	text, isErr := serviceCall(t, cs, "dev__start", nil)
	wantServiceText(t, text, isErr, "dev: ready at ")
	records := filepath.Join(dir, ".rune", "services")
	entries, _ := os.ReadDir(records)
	if len(entries) != 1 {
		t.Fatalf("records = %v", entries)
	}
	data, err := os.ReadFile(filepath.Join(records, entries[0].Name()))
	if err != nil {
		t.Fatal(err)
	}
	var rec struct{ Pid int }
	if err := json.Unmarshal(data, &rec); err != nil || rec.Pid <= 0 {
		t.Fatalf("record %s: %v", data, err)
	}
	// The worker dies before the server: a worker that outlives the server
	// asks the body to end, and whether it can before its parent-death
	// signal arrives is a race. The server is held stopped meanwhile, so
	// that it does not end the group when its worker dies.
	if err := cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(rec.Pid, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = cmd.Process.Wait()
	// The body outlives the worker and the server. A request it would log
	// is not made: its output has nowhere to go now, and the write would
	// end it.
	getPage(t, port, "/health")

	_, stderr, _ := killableServer(t, dir)
	deadline := time.Now().Add(10 * time.Second)
	re := regexp.MustCompile(`warning: service "dev" \(instance [0-9a-f]{16}\) of an earlier server may still be running as process group (\d+); end it with: (kill -TERM -\d+)`)
	var m []string
	for m = re.FindStringSubmatch(stderr.String()); m == nil; m = re.FindStringSubmatch(stderr.String()) {
		if time.Now().After(deadline) {
			t.Fatalf("no warning:\n%s", stderr.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if out, err := exec.Command("sh", "-c", m[2]).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v %s", m[2], err, out)
	}
	waitPortClosed(t, port)

	_, again, _ := killableServer(t, dir)
	time.Sleep(200 * time.Millisecond)
	if strings.Contains(again.String(), "earlier server") {
		t.Errorf("a warning about a service that has ended:\n%s", again.String())
	}
	if entries, _ := os.ReadDir(records); len(entries) != 0 {
		t.Errorf("the record of an ended service was kept: %v", entries)
	}
}
