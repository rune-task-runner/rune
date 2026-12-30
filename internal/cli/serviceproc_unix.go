//go:build unix

package cli

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"syscall"
)

// procTree is the process tree of a service that runs outside the sandbox:
// the worker's process group (spec 064 R8). A process that starts a session
// or a group of its own leaves it (R9).
type procTree struct{ pgid int }

// ownTree makes cmd start in a process group of its own, and on Linux end
// when the server does.
func ownTree(cmd *exec.Cmd) *procTree {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	dieWithServer(cmd.SysProcAttr)
	return &procTree{}
}

// ownSession is ownTree in a session of its own, which has no terminal: a
// program that asks for a password there fails instead of stopping.
func ownSession(cmd *exec.Cmd) *procTree {
	tree := ownTree(cmd)
	// The leader of a session leads a process group too.
	cmd.SysProcAttr.Setpgid, cmd.SysProcAttr.Setsid = false, true
	return tree
}

// adopt records the group of the started worker. It runs before the worker
// reads its job, so nothing of the body runs outside the group.
func (t *procTree) adopt(p *os.Process) error {
	t.pgid = p.Pid
	return nil
}

// kill ends every process of the group.
func (t *procTree) kill() {
	if t.pgid > 0 {
		_ = syscall.Kill(-t.pgid, syscall.SIGKILL)
	}
}

// interrupt asks every process of the group to end, as Ctrl-C does, and
// reports whether it could.
func (t *procTree) interrupt() bool {
	return t.pgid > 0 && syscall.Kill(-t.pgid, syscall.SIGINT) == nil
}

// keep lets what is left of the tree outlive release, as a group does.
func (t *procTree) keep() {}

// release frees what the tree holds. A process group holds nothing.
func (t *procTree) release() {}

// treeWord names the tree in the warning about a service a dead server left.
const treeWord = "process group"

// processExists reports whether a process with this id exists. Anything but
// a clear "no such process" counts as existing.
func processExists(pid int) bool {
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}

// endCommand is the command that ends the tree by hand, for the warning
// about a service a dead server left.
func endCommand(pid int) string {
	return "kill -TERM -" + strconv.Itoa(pid)
}

// passPipes gives the worker its job and result pipes as descriptors 3 and
// 4.
func passPipes(cmd *exec.Cmd, job, result *os.File) error {
	cmd.ExtraFiles = []*os.File{job, result}
	return nil
}

// stopBody asks every process of the body to end, from the worker. In the
// sandbox the worker shares a PID namespace with the body alone, and
// kill(-1) reaches every process of it but its init and the worker. Outside
// it the worker leads the body's process group, and catches the signal it
// sends to the group: a caught signal, unlike an ignored one, is not passed
// on to the programs the body starts later.
//
// Each signal goes only where the worker can see it is safe: kill(-1) in a
// PID namespace of its own, where the worker is process 1 or 2, and kill(0)
// in a group it leads. Elsewhere it sends nothing, and the server ends the
// tree after the grace period.
func stopBody(namespace bool) {
	signal.Notify(make(chan os.Signal, 1), syscall.SIGTERM)
	if target := stopTarget(namespace, os.Getpid(), syscall.Getpgrp()); target != 0 {
		_ = syscall.Kill(target, syscall.SIGTERM)
	}
}

// stopTarget is where stopBody sends its signal: -1 for every process of
// the namespace, the negated group, or 0 for nowhere.
func stopTarget(namespace bool, pid, pgrp int) int {
	switch {
	case namespace && pid <= 2:
		return -1
	case !namespace && pgrp == pid:
		return -pgrp
	}
	return 0
}
