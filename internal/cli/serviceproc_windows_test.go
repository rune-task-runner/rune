package cli

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

// startJobTree starts cmd.exe in a tree of its own, as a service's worker
// is started. After a pause, which lets the tree adopt it first, cmd.exe
// starts the test HTTP server as its child: a grandchild of the server. It
// returns once the grandchild answers.
func startJobTree(t *testing.T) (*procTree, string, int) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	addr := "127.0.0.1:" + freePort(t)
	cmd := exec.Command("cmd.exe")
	tree := ownTree(cmd)
	cmd.SysProcAttr.CmdLine = fmt.Sprintf(`cmd.exe /d /c "ping -n 2 127.0.0.1 >nul & "%s" %s -addr %s"`, exe, serviceTestServerArg, addr)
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
	deadline := time.Now().Add(10 * time.Second)
	for !answers(addr) {
		if time.Now().After(deadline) {
			t.Fatal("the grandchild never answered")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return tree, addr, cmd.Process.Pid
}

func answers(addr string) bool {
	c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

func waitSilent(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for answers(addr) {
		if time.Now().After(deadline) {
			t.Fatal("a process of the job still answers")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Spec 064 R8: ending the job ends the worker's grandchildren.
func TestJobKillEndsGrandchildren(t *testing.T) {
	tree, addr, _ := startJobTree(t)
	tree.kill()
	waitSilent(t, addr)
}

// Spec 064 R9: closing the job, as the end of the server does, ends what is
// in it.
func TestJobCloseEndsGrandchildren(t *testing.T) {
	tree, addr, _ := startJobTree(t)
	tree.release()
	waitSilent(t, addr)
	tree.release()
}

// Spec 067: what a body with credentials leaves behind goes on after the
// program that started it has ended.
func TestJobKeepLeavesGrandchildren(t *testing.T) {
	tree, addr, pid := startJobTree(t)
	t.Cleanup(func() { _ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid)).Run() })
	tree.keep()
	tree.release()
	time.Sleep(500 * time.Millisecond)
	if !answers(addr) {
		t.Error("closing the job ended what was left in it")
	}
}

func TestProcTreeEdges(t *testing.T) {
	(&procTree{}).kill()
	(&procTree{}).keep()
	(&procTree{}).release()
	if (&procTree{}).interrupt() {
		t.Error("an interrupt was sent")
	}
	if got := endCommand(42); got != "taskkill /T /F /PID 42" {
		t.Errorf("endCommand = %q", got)
	}
}

// The worker takes only pipes for its pipes; the engine tests start real
// workers with them.
func TestWorkerPipes(t *testing.T) {
	t.Setenv(workerHandlesVar, "")
	if _, _, err := workerPipes(); err == nil {
		t.Error("no variable gave pipes")
	}
	f, err := os.CreateTemp(t.TempDir(), "x")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	t.Setenv(workerHandlesVar, fmt.Sprintf("%d,%d", f.Fd(), f.Fd()))
	if _, _, err := workerPipes(); err == nil {
		t.Error("a file was taken for a pipe")
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.Close(), w.Close() }()
	cmd := exec.Command("cmd.exe")
	if err := passPipes(cmd, r, w); err != nil {
		t.Fatal(err)
	}
	if len(cmd.SysProcAttr.AdditionalInheritedHandles) != 2 || cmd.Env[len(cmd.Env)-1] != fmt.Sprintf("%s=%d,%d", workerHandlesVar, r.Fd(), w.Fd()) {
		t.Errorf("handles = %v, env %v", cmd.SysProcAttr.AdditionalInheritedHandles, cmd.Env)
	}
}
