//go:build windows

package cli

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// procTree is the process tree of a service on Windows: a job object that
// ends every process in it when it is closed, also when the server dies
// (spec 064 R8, R9). A process created with breakaway allowed leaves it.
type procTree struct{ job windows.Handle }

// ownTree makes cmd start in a process group of its own, so that a console
// interrupt of the server does not reach the service.
func ownTree(cmd *exec.Cmd) *procTree {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_PROCESS_GROUP}
	return &procTree{}
}

// ownSession is ownTree without a console window: a program that asks for a
// password there fails instead of waiting for one.
func ownSession(cmd *exec.Cmd) *procTree {
	tree := ownTree(cmd)
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	return tree
}

// adopt puts the started worker in a new job object. It runs before the
// worker reads its job, and the worker starts nothing before that, so no
// process of the body is created outside the job.
func (t *procTree) adopt(p *os.Process) error {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return err
	}
	if err := limitJob(job, windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE); err != nil {
		_ = windows.CloseHandle(job)
		return err
	}
	proc, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		_ = windows.CloseHandle(job)
		return err
	}
	defer func() { _ = windows.CloseHandle(proc) }()
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		_ = windows.CloseHandle(job)
		return err
	}
	t.job = job
	return nil
}

// limitJob sets the limits of job to flags alone.
func limitJob(job windows.Handle, flags uint32) error {
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: flags},
	}
	_, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	return err
}

// interrupt reports that Windows has no interrupt to send to a job.
func (t *procTree) interrupt() bool { return false }

// keep lets what is left in the job outlive release.
func (t *procTree) keep() {
	if t.job != 0 {
		_ = limitJob(t.job, 0)
	}
}

// kill ends every process of the job.
func (t *procTree) kill() {
	if t.job != 0 {
		_ = windows.TerminateJobObject(t.job, 1)
	}
}

// release closes the job, which ends what is left in it unless keep was
// called.
func (t *procTree) release() {
	if t.job != 0 {
		_ = windows.CloseHandle(t.job)
		t.job = 0
	}
}

// treeWord names the tree in the warning about a service a dead server left.
const treeWord = "process"

// stillActive is the exit code Windows reports for a running process.
const stillActive = 259

// processExists reports whether a process with this id is running. Anything
// but a clear answer that it is not counts as running.
func processExists(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		// Windows answers "invalid parameter" for an id no process has.
		return !errors.Is(err, windows.ERROR_INVALID_PARAMETER)
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return true
	}
	return code == stillActive
}

// treeExists reports whether the worker runs. The job object ended its
// tree with the server that held it, so the worker is all that can be left.
func treeExists(pid int) bool { return processExists(pid) }

// endCommand is the command that ends the tree by hand, for the warning
// about a service a dead server left.
func endCommand(pid int) string {
	return "taskkill /T /F /PID " + strconv.Itoa(pid)
}

// workerHandlesVar names the two pipe handles a worker is started with on
// Windows, which passes no descriptor but the standard three.
const workerHandlesVar = "RUNE_WORKER_HANDLES"

// passPipes lets the worker inherit its job and result pipes, and tells it
// their handles.
func passPipes(cmd *exec.Cmd, job, result *os.File) error {
	handles := []syscall.Handle{syscall.Handle(job.Fd()), syscall.Handle(result.Fd())}
	for _, h := range handles {
		if err := windows.SetHandleInformation(windows.Handle(h), windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
			return err
		}
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.AdditionalInheritedHandles = handles
	cmd.Env = append(cmd.Env, fmt.Sprintf("%s=%d,%d", workerHandlesVar, handles[0], handles[1]))
	return nil
}

// workerPipes takes the two pipes a worker on Windows is started with.
func workerPipes() (job, result *os.File, err error) {
	var j, r uintptr
	if _, err := fmt.Sscanf(os.Getenv(workerHandlesVar), "%d,%d", &j, &r); err != nil {
		return nil, nil, errors.New("no worker pipes")
	}
	for _, h := range []uintptr{j, r} {
		if t, err := windows.GetFileType(windows.Handle(h)); err != nil || t != windows.FILE_TYPE_PIPE {
			return nil, nil, errors.New("no worker pipes")
		}
	}
	return os.NewFile(j, "job"), os.NewFile(r, "result"), nil
}

// stopBody has no graceful step on Windows: the server ends the job.
func stopBody(bool) {}

// holdTmp and tmpHeld have nothing to mark on this system, where no body has
// a temporary directory.
func holdTmp(string) (release func(), err error) { return func() {}, nil }

func tmpHeld(string) bool { return false }

// closeInheritedOnExec has nothing to do on Windows, where a program
// inherits only the handles it is given.
func closeInheritedOnExec() {}
