package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// checkHelperArg runs the test binary as the program of a [verify] check, so
// that the tests start one on every platform: a number is its exit status,
// "hold" waits on a process of its own that has its output, and "leave"
// ends well before that process does.
const checkHelperArg = "--verify-check-helper"

func runCheckHelper(mode string) int {
	if code, err := strconv.Atoi(mode); err == nil {
		fmt.Println("checked")
		return code
	}
	if mode == "sleep" {
		// Longer than workerWaitDelay, and not much, so that it is gone soon.
		time.Sleep(workerWaitDelay + 3*time.Second)
		return 0
	}
	child := exec.Command(os.Args[0], checkHelperArg, "sleep")
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	if err := child.Start(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	fmt.Println("started")
	if mode == "hold" {
		_ = child.Wait()
	}
	return 0
}

// checkHelper is the command of a check that runs the helper.
func checkHelper(t *testing.T, mode string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Forward slashes: in the string of [verify] a backslash is an escape.
	return fmt.Sprintf("'%s' %s %s", filepath.ToSlash(exe), checkHelperArg, mode)
}

func helperCmd(t *testing.T, mode string) (*exec.Cmd, *bytes.Buffer) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	return &exec.Cmd{Path: exe, Args: []string{exe, checkHelperArg, mode}, Stdout: &out}, &out
}

func TestRunTreeExitStatus(t *testing.T) {
	cmd, out := helperCmd(t, "0")
	if err := runTree(t.Context(), cmd); err != nil || out.Len() == 0 {
		t.Errorf("exit 0: %v, stdout %q", err, out.String())
	}
	cmd, _ = helperCmd(t, "7")
	var exit *exec.ExitError
	if err := runTree(t.Context(), cmd); !errors.As(err, &exit) || exit.ExitCode() != 7 {
		t.Errorf("exit 7: %v", err)
	}
	if err := runTree(t.Context(), &exec.Cmd{Path: "/no/such/program", Args: []string{"x"}}); err == nil {
		t.Error("a program that is not there: no error")
	}
}

// Spec 066 SC-002: the time limit ends the program with what it started.
func TestRunTreeEndsTheTree(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
	defer cancel()
	cmd, _ := helperCmd(t, "hold")
	start := time.Now()
	err := runTree(ctx, cmd)
	if err == nil {
		t.Error("no error")
	}
	// The process of its own would hold the pipe for workerWaitDelay more.
	if took := time.Since(start); took > 1500*time.Millisecond+workerWaitDelay-time.Second {
		t.Errorf("took %v: the process it started was not ended", took)
	}
}

// A program that succeeds and leaves a process with its output succeeded.
func TestRunTreeLeftProcess(t *testing.T) {
	cmd, _ := helperCmd(t, "leave")
	start := time.Now()
	if err := runTree(t.Context(), cmd); err != nil {
		t.Errorf("err = %v", err)
	}
	if took := time.Since(start); took > 2*workerWaitDelay {
		t.Errorf("took %v", took)
	}
}

// Nothing starts once a check has ended, and end waits for what runs.
func TestCheckPrograms(t *testing.T) {
	p := &checkPrograms{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd, _ := helperCmd(t, "sleep")
	ran := make(chan error, 1)
	go func() { ran <- p.run(ctx, cmd) }()
	time.AfterFunc(500*time.Millisecond, cancel)
	time.Sleep(200 * time.Millisecond)
	p.end()
	select {
	case err := <-ran:
		if err == nil {
			t.Error("the program was not ended")
		}
	case <-time.After(time.Second):
		t.Error("end did not wait for the program")
	}
	late, out := helperCmd(t, "0")
	if err := p.run(t.Context(), late); !errors.Is(err, context.Canceled) || out.Len() != 0 {
		t.Errorf("after the end: %v, stdout %q", err, out.String())
	}
}
