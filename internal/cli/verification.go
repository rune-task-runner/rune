package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/eval"
	"github.com/rune-task-runner/rune/internal/receipt"
	rt "github.com/rune-task-runner/rune/internal/runtime"
	"github.com/rune-task-runner/rune/internal/runtime/agent"
	"github.com/rune-task-runner/rune/internal/runtime/interp"
	"github.com/rune-task-runner/rune/internal/runtime/scheduler"
	"github.com/rune-task-runner/rune/internal/runtime/shell"
	"github.com/rune-task-runner/rune/mcpserver"
)

// The check of a [verify] task (spec 066): one shell command that must exit
// zero after the body did, for the task to succeed.

// taskCheck is the check of one run of a task, its command resolved.
type taskCheck struct {
	task    *ast.Task
	params  eval.Args
	line    shell.Line
	timeout time.Duration

	// Set for a task that runs as a || failure hook: its failure is the
	// hook's, which the scheduler reports.
	hook     bool
	stdout   io.Writer // nil means the run's
	extraEnv []string

	dirs    bodyDirs     // shared with the body, when the run has a sandbox
	secrets *taskSecrets // the body's credentials
}

// sandboxDirs are the directories c shares with its body, or nil when there
// is no check to keep them for.
func (c *taskCheck) sandboxDirs() *bodyDirs {
	if c == nil {
		return nil
	}
	return &c.dirs
}

// useSecrets gives c the credentials of its body.
func (c *taskCheck) useSecrets(s *taskSecrets) {
	if c != nil {
		c.secrets = s
	}
}

// prepareCheck resolves the task's check in the scope of its body, or
// returns nil when it has none. An error means that the body must not run.
func (e *engine) prepareCheck(task *ast.Task, params eval.Args) (*taskCheck, error) {
	spec := task.Verify()
	if spec == nil {
		return nil, nil
	}
	span := task.Attr(ast.AttrVerify).StrSp
	text, evErr := eval.New(e.scope.WithArgs(params)).Interpolate(spec.Command, span)
	if evErr == nil && strings.TrimSpace(text) == "" {
		// The shell would pass it without checking anything.
		evErr = &eval.Error{Span: span, Msg: fmt.Sprintf("the [verify] command of task %q is blank once it is resolved", task.Name)}
	}
	if evErr != nil {
		return nil, &bodyNotRunError{err: &ValidationError{Err: evErr}}
	}
	return &taskCheck{task: task, params: params, line: shell.Line{Text: text, Span: span}, timeout: spec.Timeout}, nil
}

// runCheck runs c once and records its outcome for the receipt and the
// result. cached says that the body was skipped. It returns nil when the
// check passed or c is nil; the body is never run again.
func (e *engine) runCheck(c *taskCheck, run *receiptRun, cached bool) error {
	if c == nil {
		return nil
	}
	fmt.Fprintf(e.opts.Stderr, "%s: %s\n", e.theme.Success.Render("verifying"), c.task.Name)
	ctx, cancel := context.WithTimeout(e.ctx, c.timeout)
	defer cancel()
	err := e.execCheck(ctx, c)

	v := &verifyError{task: c.task.Name, command: c.line.Text, timeout: c.timeout, cached: cached, code: bodyStatus(err), cause: err}
	switch {
	case err == nil:
		v.outcome = mcpserver.VerificationPassed
	case e.ctx.Err() != nil:
		v.cause = e.ctx.Err()
		return v
	case ctx.Err() != nil:
		v.outcome, v.code = mcpserver.VerificationTimedOut, 0
	case v.code > 0:
		v.outcome = mcpserver.VerificationFailed
	default:
		v.outcome = mcpserver.VerificationError
	}
	e.verifications.add(v.result())
	if run != nil {
		run.verification = &receipt.Verification{Outcome: v.outcome, ExitCode: v.exitCode()}
	}
	if err == nil {
		return nil
	}
	if e.sandbox != nil && v.outcome == mcpserver.VerificationFailed {
		fmt.Fprintln(e.opts.Stderr, hintLine(c.task.Name, c.task.Attr(ast.AttrNetwork) != nil, e.sandbox.workspace))
	}
	if c.hook {
		return v
	}
	// Printed here and not by the caller of the run, so that an agent's call,
	// which prints no run error, says it too.
	printErrorBanner(e.opts, e.theme, v.Error())
	return &TaskFailure{Err: v, Silent: true}
}

// execCheck runs the command of c where the body ran: in the task's
// sandbox when the run has one. It has no standard input.
func (e *engine) execCheck(ctx context.Context, c *taskCheck) error {
	sel := rt.SelectCheck(e.settings)
	lines := []shell.Line{c.line}
	dir, env := e.taskDir(c.task), e.bodyEnv(c.task, c.params, c.secrets, c.extraEnv)
	stdout := c.stdout
	if stdout == nil {
		stdout = e.opts.Stdout
	}
	switch {
	case e.sandbox != nil:
		return e.runConfined(ctx, c.task, sel, lines, dir, env, c.sandboxDirs(), stdout, e.opts.Stderr)
	case sel.Kind == rt.KindInterp:
		return interp.Run(ctx, c.task.Name, joinBody(lines), sel.Command, c.line.Span, interp.Options{
			Stdout: stdout, Stderr: e.opts.Stderr, Dir: dir, Env: env, Run: runTree,
		})
	}
	return runCheckShell(ctx, c.task.Name, lines, shell.Options{
		Stdout: stdout, Stderr: e.opts.Stderr, Dir: dir, Env: env,
		Quiet:     e.settings.Quiet || e.opts.Quiet,
		EchoStyle: func(s string) string { return e.theme.Muted.Render(s) },
	})
}

// abandonDelay is how long after the end of its context a check in the
// built-in shell, or a body with credentials, is waited for. It is longer than
// runTree takes.
const abandonDelay = workerWaitDelay + time.Second

// runCheckShell runs lines in the built-in shell and ends every program they
// started before it returns, those in the background too: Rune may exit right
// after. A shell that ctx cannot stop, such as one that opens a named pipe
// nobody writes to, is left behind after abandonDelay.
func runCheckShell(ctx context.Context, task string, lines []shell.Line, opts shell.Options) error {
	programs := &checkPrograms{}
	opts.Run = programs.run
	return abandonable(ctx, func() error {
		shellCtx, cancel := context.WithCancel(ctx)
		defer cancel()
		err := shell.Run(shellCtx, task, lines, opts)
		cancel()
		programs.end()
		return err
	})
}

// abandonable returns what run does, or the error of ctx when run has not
// returned abandonDelay after ctx ended. run then goes on by itself.
func abandonable(ctx context.Context, run func() error) error {
	done := make(chan error, 1)
	go func() { done <- run() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	select {
	case err := <-done:
		return err
	case <-time.After(abandonDelay):
		return ctx.Err()
	}
}

// checkPrograms counts the programs one check has running.
type checkPrograms struct {
	mu    sync.Mutex
	ended bool
	wg    sync.WaitGroup
}

// run is runTree for a program of the check. Once the check has ended it
// starts nothing.
func (p *checkPrograms) run(ctx context.Context, cmd *exec.Cmd) error {
	p.mu.Lock()
	if p.ended {
		p.mu.Unlock()
		return context.Canceled
	}
	p.wg.Add(1)
	p.mu.Unlock()
	defer p.wg.Done()
	return runTree(ctx, cmd)
}

// end lets no program start any more and waits for those that run, whose
// context has ended.
func (p *checkPrograms) end() {
	p.mu.Lock()
	p.ended = true
	p.mu.Unlock()
	p.wg.Wait()
}

// runTree runs cmd like (*exec.Cmd).Run, in a process tree of its own that
// is ended when ctx is. A process that leaves the tree and keeps an output
// pipe open is not waited for longer than workerWaitDelay.
func runTree(ctx context.Context, cmd *exec.Cmd) error {
	return runInTree(ctx, cmd, ownTree(cmd), workerWaitDelay, 0)
}

// runInTree is runTree in tree, which cmd is set up to start in, with
// waitDelay for the output pipes (0 is without a limit). With a grace the
// tree gets an interrupt and that long before it is ended, and what it leaves
// behind when it ends by itself goes on.
func runInTree(ctx context.Context, cmd *exec.Cmd, tree *procTree, waitDelay, grace time.Duration) error {
	cmd.WaitDelay = waitDelay
	if grace > 0 && cmd.Cancel != nil {
		// exec.CommandContext would kill the program when ctx ends, before it
		// could act on the interrupt.
		cmd.Cancel = func() error { return os.ErrProcessDone }
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer tree.release()
	// Without a tree only the program itself can be ended.
	_ = tree.adopt(cmd.Process)
	killed, ended := make(chan struct{}), make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(killed)
		if grace > 0 && tree.interrupt() {
			select {
			case <-ended:
			case <-time.After(grace):
			}
		}
		tree.kill()
		_ = cmd.Process.Kill()
	})
	err := cmd.Wait()
	close(ended)
	if !stop() {
		<-killed
	} else if grace > 0 {
		tree.keep()
	}
	// The program ended well and left a process with its output pipe.
	if errors.Is(err, exec.ErrWaitDelay) && ctx.Err() == nil {
		return nil
	}
	return err
}

// verifyError is a check that did not pass, after a body that did or was
// cached. An empty outcome is a run cancelled during the check.
type verifyError struct {
	task    string
	command string
	outcome string
	code    int // the exit status of the check, or 0
	timeout time.Duration
	cached  bool
	cause   error
}

func (v *verifyError) Error() string {
	rest := "the body had completed, and its effects remain"
	if v.cached {
		rest = "the body was cached and did not run"
	}
	what := v.reason()
	if v.outcome == mcpserver.VerificationFailed {
		what = "failed: " + what
	}
	return fmt.Sprintf("verification of task %q %s; %s", v.task, what, rest)
}

// reason is why the check did not pass, in a few words.
func (v *verifyError) reason() string {
	switch v.outcome {
	case "":
		return "was interrupted"
	case mcpserver.VerificationTimedOut:
		return "timed out after " + limitText(v.timeout)
	case mcpserver.VerificationFailed:
		return fmt.Sprintf("exit status %d", v.code)
	}
	cause := v.cause
	var (
		line    *shell.ExecError
		sandbox *sandboxStartError
	)
	switch {
	case errors.As(cause, &line) && line.Err != nil:
		cause = line.Err
	case errors.As(cause, &sandbox):
		// Its own text says that the body did not run, and here it did.
		return "could not run: the sandbox could not start (" + firstLine(sandbox.detail) + ")"
	}
	return "could not run: " + firstLine(cause.Error())
}

// Unwrap gives the exit code of the run and tells a cancelled one. Any other
// cause stays hidden: a sandbox that did not start says that the body did
// not run, and here the body did.
func (v *verifyError) Unwrap() error {
	if v.outcome == "" || v.outcome == mcpserver.VerificationFailed {
		return v.cause
	}
	return nil
}

// exitCode is the check's exit status, or nil when it has none.
func (v *verifyError) exitCode() *int {
	if v.outcome == mcpserver.VerificationPassed || v.outcome == mcpserver.VerificationFailed {
		return new(v.code)
	}
	return nil
}

// result is v as an agent's result lists it.
func (v *verifyError) result() mcpserver.Verification {
	r := mcpserver.Verification{Task: v.task, BodyCached: v.cached, Outcome: v.outcome, ExitCode: v.exitCode()}
	if !v.cached {
		r.BodyExitCode = new(0)
	}
	if v.outcome == mcpserver.VerificationTimedOut {
		r.Timeout = limitText(v.timeout)
	}
	return r
}

// limitText writes a timeout as a Runefile would: 30s, 1m, 1m30s.
func limitText(d time.Duration) string {
	if minutes, ok := strings.CutSuffix(d.String(), "m0s"); ok {
		return minutes + "m"
	}
	return d.String()
}

// failedPhase names the phase of a task that failed with err, for its ||
// failure hooks.
func failedPhase(err error) string {
	var v *verifyError
	if errors.As(err, &v) {
		return "verification"
	}
	return "body"
}

// bodyFailed records that the body of a task with a check failed with err,
// so that the check did not run. A body that never started, and a cancelled
// run, record nothing.
func (e *engine) bodyFailed(c *taskCheck, err error) {
	if c == nil || neverStarted(err) || e.ctx.Err() != nil {
		return
	}
	e.verifications.add(mcpserver.Verification{Task: c.task.Name, BodyExitCode: new(e.ExitCode(err)), Outcome: mcpserver.VerificationNotRun})
}

// neverStarted reports whether err stopped a body before anything of it ran:
// a refusal, text that could not be resolved, or a program that is missing.
func neverStarted(err error) bool {
	var (
		invalid       *ValidationError
		usage         *UsageError
		missing       *interp.MissingInterpreterError
		notConfigured *agent.NotConfiguredError
		notInstalled  *agent.NotInstalledError
	)
	return errors.Is(err, scheduler.ErrBodyNotRun) || errors.As(err, &invalid) || errors.As(err, &usage) ||
		errors.As(err, &missing) || errors.As(err, &notConfigured) || errors.As(err, &notInstalled)
}

// verificationLog collects the verifications of one agent's call, whose
// tasks may run in parallel. A nil log collects nothing.
type verificationLog struct {
	mu   sync.Mutex
	runs []mcpserver.Verification
}

func (l *verificationLog) add(v mcpserver.Verification) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.runs = append(l.runs, v)
}

// list returns what was collected, or nil.
func (l *verificationLog) list() []mcpserver.Verification {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.runs
}
