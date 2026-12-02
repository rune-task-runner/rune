package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/rune-task-runner/rune/internal/style"
	"github.com/rune-task-runner/rune/mcpserver"
)

// Spec 064 R9: a service outside the sandbox has a record while it runs,
// named by its instance, that its end removes.
func TestServiceOrphanRecordLifetime(t *testing.T) {
	port := freePort(t)
	a := serviceAdapterFor(t, serviceFile(port, "10s", testServerCmd(t, port)))
	s := &serviceStart{stdout: mcpserver.NewLineBuffer(mcpserver.ServiceLogLimit, 0, 1), stderr: mcpserver.NewLineBuffer(mcpserver.ServiceLogLimit, 0, 1)}
	proc, err := a.StartService(context.Background(), mcpserver.ServiceRequest{
		Task: "dev", Instance: "3f2a9c1e07b5a448", Stdout: s.stdout, Stderr: s.stderr,
		Admit: func(mcpserver.ServiceIdentity) error { return nil },
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	p := proc.(*workerProcess)
	t.Cleanup(func() { _ = p.Stop(mcpserver.StopRequested) })

	path := filepath.Join(orphanDir(a.root), "3f2a9c1e07b5a448.json")
	rec, err := readOrphanRecord(path)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Task != "dev" || rec.Instance != "3f2a9c1e07b5a448" || rec.ServerPid != os.Getpid() || rec.Pid != p.cmd.Process.Pid || time.Since(rec.Started) > time.Minute {
		t.Errorf("record = %+v", rec)
	}
	if err := p.Stop(mcpserver.StopRequested); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the record outlived the service: %v", err)
	}
}

// A record that cannot be written is a warning in the service's log, and
// the service runs.
func TestServiceOrphanRecordNotWritten(t *testing.T) {
	port := freePort(t)
	a := serviceAdapterFor(t, serviceFile(port, "10s", testServerCmd(t, port)))
	if err := os.MkdirAll(filepath.Join(a.root, runeDir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(orphanDir(a.root), []byte("a file"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := startService(t, context.Background(), a, "dev", nil)
	if s.err != nil {
		t.Fatalf("start: %v", s.err)
	}
	if got := s.stderr.String(); !strings.Contains(got, "warning: the record of service dev was not written: ") {
		t.Errorf("stderr = %q", got)
	}
}

// deadPid is the id of a process that has ended.
func deadPid(t *testing.T) int {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

// liveTree starts a worker's stand-in in a tree of its own, as a service
// outside the sandbox is, and returns its id.
func liveTree(t *testing.T) int {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, serviceTestServerArg, "-addr", "127.0.0.1:0")
	tree := ownTree(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := tree.adopt(cmd.Process); err != nil {
		_ = cmd.Process.Kill()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		tree.kill()
		tree.release()
		_ = cmd.Wait()
	})
	return cmd.Process.Pid
}

func writeRecord(t *testing.T, dir, name string, rec any) string {
	t.Helper()
	data, err := json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := rec.(string); ok {
		data = []byte(s)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// Spec 064 contracts/records.md: at the start of a server, a record of a
// running server is left alone; one whose server is gone warns when its
// service may still run and is removed when that is gone too; one that
// cannot be read is reported and kept.
func TestCheckServiceOrphans(t *testing.T) {
	dir := t.TempDir()
	dead, live := deadPid(t), liveTree(t)
	owned := writeRecord(t, dir, "a.json", orphanRecord{Task: "dev", Instance: "a", ServerPid: os.Getppid(), Pid: dead})
	reused := writeRecord(t, dir, "g.json", orphanRecord{Task: "dev", Instance: "g", ServerPid: os.Getpid(), Pid: dead})
	orphan := writeRecord(t, dir, "b.json", orphanRecord{Task: "dev", Instance: "b", ServerPid: dead, Pid: live})
	gone := writeRecord(t, dir, "c.json", orphanRecord{Task: "api", Instance: "c", ServerPid: dead, Pid: dead})
	broken := writeRecord(t, dir, "d.json", "{")
	empty := writeRecord(t, dir, "e.json", orphanRecord{Task: "x", Instance: "e"})
	other := writeRecord(t, dir, "notes.txt", "not a record")
	if err := os.Mkdir(filepath.Join(dir, "f.json"), 0o755); err != nil {
		t.Fatal(err)
	}

	var warnings []string
	checkServiceOrphans(dir, func(s string) { warnings = append(warnings, s) })
	want := `service "dev" (instance b) of an earlier server may still be running as ` + treeWord + " " + strconv.Itoa(live) + "; end it with: " + endCommand(live)
	if len(warnings) != 3 || !slices.Contains(warnings, want) {
		t.Fatalf("warnings = %q\nwant one of them %q", warnings, want)
	}
	for _, w := range warnings {
		if w != want && !strings.HasPrefix(w, "the service record "+broken+" cannot be read: ") && !strings.HasPrefix(w, "the service record "+empty+" cannot be read: it names no process") {
			t.Errorf("warning %q", w)
		}
	}
	for path, kept := range map[string]bool{owned: true, orphan: true, gone: false, broken: true, empty: true, other: true, reused: false} {
		if _, err := os.Stat(path); (err == nil) != kept {
			t.Errorf("%s: kept = %v, want %v", filepath.Base(path), err == nil, kept)
		}
	}

	warnings = nil
	checkServiceOrphans(filepath.Join(dir, "none"), func(s string) { warnings = append(warnings, s) })
	checkServiceOrphans(other, func(s string) { warnings = append(warnings, s) })
	if len(warnings) != 1 || warnings[0] != "the service records in "+other+" cannot be read: it is not a directory" {
		t.Errorf("warnings = %q", warnings)
	}
}

func TestWarnServiceOrphans(t *testing.T) {
	dir := t.TempDir()
	writeRecord(t, dir, "d.json", "{")
	var out bytes.Buffer
	warnServiceOrphans(&out, style.New(false, &out), dir)
	if !strings.HasPrefix(out.String(), "warning: the service record ") || strings.Count(out.String(), "\n") != 1 {
		t.Errorf("output = %q", out.String())
	}
}

func TestProcessExists(t *testing.T) {
	if !processExists(os.Getpid()) {
		t.Error("this process does not exist")
	}
	if processExists(deadPid(t)) {
		t.Error("an ended process exists")
	}
	if live := liveTree(t); !treeExists(live) {
		t.Error("a live tree does not exist")
	}
}
