//go:build unix

package cli

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/rune-task-runner/rune/internal/runtime/shell"
)

func checkShell(ctx context.Context, dir, text string) error {
	return runCheckShell(ctx, "t", []shell.Line{{Text: text, NoEcho: true}}, shell.Options{Stdout: io.Discard, Stderr: io.Discard, Dir: dir})
}

// running reports whether pid is a live process. A zombie is not: in a
// container without an init nothing may ever reap it.
func running(pid int) bool {
	if syscall.Kill(pid, 0) != nil {
		return false
	}
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	return err != nil || !strings.Contains(string(stat), ") Z ")
}

// Spec 066 research R5: a program the check left in the background has ended,
// with what it started, when the check returns.
func TestRunCheckShellEndsBackgroundPrograms(t *testing.T) {
	dir := t.TempDir()
	const probe = "sh -c 'sleep 30 & echo $! > pid.tmp; mv pid.tmp pid; wait' & until test -f pid; do sleep 0.05; done"
	for text, code := range map[string]int{probe: 0, probe + "; exit 3": 3} {
		_ = os.Remove(filepath.Join(dir, "pid"))
		err := checkShell(t.Context(), dir, text)
		if bodyStatus(err) != code || (err == nil) != (code == 0) {
			t.Fatalf("err = %v, want exit %d", err, code)
		}
		data, err := os.ReadFile(filepath.Join(dir, "pid"))
		if err != nil {
			t.Fatal(err)
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for running(pid) {
			if time.Now().After(deadline) {
				_ = syscall.Kill(pid, syscall.SIGKILL)
				t.Fatalf("process %d is still running", pid)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
}

// SC-002: the time limit holds for a shell that cannot be stopped, here one
// that opens a named pipe nobody writes to.
func TestRunCheckShellGivesUp(t *testing.T) {
	dir := t.TempDir()
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := checkShell(ctx, dir, "read x < fifo")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("took %v", took)
	}
	// Let the shell that was left behind go.
	if w, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
		_ = w.Close()
	}
}
