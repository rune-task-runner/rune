package cli

import (
	"bytes"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// startTree starts script in a tree of its own, as a service's worker is
// started, and waits until want processes are in its group.
func startTree(t *testing.T, script string, want int) (*exec.Cmd, *procTree) {
	t.Helper()
	cmd := exec.Command("sh", "-c", script)
	tree := ownTree(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := tree.adopt(cmd.Process); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		tree.kill()
		_ = cmd.Wait()
	})
	deadline := time.Now().Add(5 * time.Second)
	for len(groupMembers(tree.pgid)) < want {
		if time.Now().After(deadline) {
			t.Fatalf("group %d has %v, want %d processes", tree.pgid, groupMembers(tree.pgid), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cmd, tree
}

// Spec 064 R8: the worker leads a process group of its own, which ends with
// the server.
func TestOwnTreeGroup(t *testing.T) {
	cmd, tree := startTree(t, "sleep 30 & sleep 30 & wait", 3)
	if tree.pgid != cmd.Process.Pid {
		t.Errorf("pgid = %d, want the worker's pid %d", tree.pgid, cmd.Process.Pid)
	}
	if pgid, _ := syscall.Getpgid(cmd.Process.Pid); pgid != cmd.Process.Pid {
		t.Errorf("the worker is in group %d, not its own", pgid)
	}
	if own, _ := syscall.Getpgid(os.Getpid()); slices.Contains(groupMembers(tree.pgid), os.Getpid()) || own == tree.pgid {
		t.Error("the server is in the service's group")
	}
	if cmd.SysProcAttr.Pdeathsig != syscall.SIGKILL {
		t.Errorf("Pdeathsig = %v, want SIGKILL", cmd.SysProcAttr.Pdeathsig)
	}
}

// SIGTERM to the group reaches a child and a grandchild of the worker.
func TestTreeTermReachesGrandchildren(t *testing.T) {
	_, tree := startTree(t, "sh -c 'sleep 30 & wait' & sleep 30 & wait", 4)
	if err := syscall.Kill(-tree.pgid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitGroupGone(t, tree.pgid)
}

// kill ends a group whose processes ignore SIGTERM.
func TestTreeKillEndsWhatIgnoresTerm(t *testing.T) {
	_, tree := startTree(t, "trap '' TERM; sh -c \"trap '' TERM; sleep 30 & wait\" & sleep 30 & wait", 4)
	_ = syscall.Kill(-tree.pgid, syscall.SIGTERM)
	time.Sleep(100 * time.Millisecond)
	if len(groupMembers(tree.pgid)) == 0 {
		t.Fatal("the group ended on SIGTERM; the test proves nothing")
	}
	tree.kill()
	waitGroupGone(t, tree.pgid)
	tree.release()
}

func TestProcTreeEdges(t *testing.T) {
	// A tree that never adopted a worker kills nothing.
	(&procTree{}).kill()
	if (&procTree{}).interrupt() {
		t.Error("an interrupt was sent")
	}
	if got := endCommand(42); got != "kill -TERM -42" {
		t.Errorf("endCommand = %q", got)
	}
	cmd := exec.Command("true")
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = r.Close(), w.Close() }()
	if err := passPipes(cmd, r, w); err != nil || !slices.Equal(cmd.ExtraFiles, []*os.File{r, w}) {
		t.Errorf("passPipes = %v, extra files %v", err, cmd.ExtraFiles)
	}
}

// stopBody signals the whole namespace only from inside a fresh one, and
// the group only when the worker leads it.
func TestStopTarget(t *testing.T) {
	for _, tc := range []struct {
		namespace bool
		pid, pgrp int
		want      int
	}{
		{true, 2, 1, -1},
		{true, 1, 1, -1},
		{true, 4242, 4242, 0},
		{false, 4242, 4242, -4242},
		{false, 4242, 100, 0},
	} {
		if got := stopTarget(tc.namespace, tc.pid, tc.pgrp); got != tc.want {
			t.Errorf("stopTarget(%v, %d, %d) = %d, want %d", tc.namespace, tc.pid, tc.pgrp, got, tc.want)
		}
	}
}

// A group left with only a zombie, which nothing may ever reap in a
// container without an init, is not a service that may still run.
func TestTreeExistsIgnoresZombies(t *testing.T) {
	cmd := exec.Command("sh", "-c", "exit 0")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	pid := cmd.Process.Pid
	deadline := time.Now().Add(5 * time.Second)
	for treeExists(pid) {
		if time.Now().After(deadline) {
			t.Fatal("the group of an ended process still exists")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !processExists(-pid) {
		t.Fatal("the zombie was reaped; the test proves nothing")
	}
	if live := liveTree(t); !treeExists(live) {
		t.Error("a live group does not exist")
	}
}

// Once the worker was waited for, a stop kills nothing: the group id may
// already be another process's.
func TestWorkerKillAfterReapSignalsNothing(t *testing.T) {
	_, tree := startTree(t, "sleep 30 & wait", 2)
	p := &workerProcess{tree: tree, reaped: true}
	p.kill()
	time.Sleep(100 * time.Millisecond)
	if len(groupMembers(tree.pgid)) == 0 {
		t.Fatal("kill after the worker was reaped ended the group")
	}
	p.reaped = false
	p.kill()
	waitGroupGone(t, tree.pgid)
}

// Spec 067 FR-014: a provider's program leads a session of its own, so it has
// no terminal to ask for a password on.
func TestRunProviderHasNoTerminal(t *testing.T) {
	var out bytes.Buffer
	cmd := exec.CommandContext(t.Context(), "sh", "-c", `echo $$; cut -d" " -f6,7 /proc/$$/stat`)
	cmd.Stdout = &out
	if err := runProvider(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	// Its process id, then its session and the number of its terminal.
	if got := strings.Fields(out.String()); len(got) != 3 || got[0] != got[1] || got[2] != "0" {
		t.Errorf("pid, session and terminal = %q", got)
	}
}
