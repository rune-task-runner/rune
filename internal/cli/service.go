package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"time"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/audit"
	"github.com/rune-task-runner/rune/internal/receipt"
	rt "github.com/rune-task-runner/rune/internal/runtime"
	"github.com/rune-task-runner/rune/internal/runtime/scheduler"
	"github.com/rune-task-runner/rune/internal/runtime/shell"
	"github.com/rune-task-runner/rune/internal/sandbox"
	"github.com/rune-task-runner/rune/mcpserver"
)

// defaultServiceGrace is how long a service has to end after it was asked
// to, before every process of it is killed (spec 064 R8).
const defaultServiceGrace = 10 * time.Second

// gracefulStop says the worker can ask the body to end. Windows has no such
// step: a stop kills the job object.
var gracefulStop = runtime.GOOS != "windows"

// serviceLaunch is the service one start runs: the task whose body launches
// a worker and returns once the service is ready.
type serviceLaunch struct {
	task  *ast.Task
	spec  *ast.ServiceSpec
	grace time.Duration
	exe   string // the worker outside the sandbox
	// instance and records name the record a service outside the sandbox
	// leaves while it runs.
	instance string
	records  string
	// ended runs once every process of the service has ended.
	ended func()

	proc    *workerProcess // set when the service is ready
	readyAt time.Time
	err     error // set when a launched service did not become ready

	mu    sync.Mutex
	over  bool   // every process of the service has ended
	onEnd func() // runs when they have
}

// serviceEnd is how a service run ended, for its receipt.
type serviceEnd struct {
	receipt.Service
	exit *int
}

// launched reports whether the run got as far as launching the service.
func (l *serviceLaunch) launched() bool { return l.proc != nil || l.err != nil }

// end runs once every process of the service has ended, or once a launch
// that started none has failed.
func (l *serviceLaunch) end() {
	l.ended()
	l.mu.Lock()
	l.over = true
	f := l.onEnd
	l.mu.Unlock()
	if f != nil {
		f()
	}
}

// whenEnded runs f once every process of the service has ended: now, when
// they have.
func (l *serviceLaunch) whenEnded(f func()) {
	l.mu.Lock()
	if !l.over {
		l.onEnd = f
		l.mu.Unlock()
		return
	}
	l.mu.Unlock()
	f()
}

// receiptEnd is how the service ended: it failed to start, or it was ready
// and then exited or was stopped.
func (l *serviceLaunch) receiptEnd() serviceEnd {
	if l.proc == nil {
		var start *mcpserver.ServiceStartError
		if !errors.As(l.err, &start) {
			return serviceEnd{Service: receipt.Service{End: receipt.ServiceFailed, Reason: mcpserver.CauseWorker}}
		}
		return serviceEnd{Service: receipt.Service{End: receipt.ServiceFailed, Reason: start.Cause}, exit: start.ExitCode}
	}
	readyAt := l.readyAt.UTC()
	end := serviceEnd{Service: receipt.Service{ReadyAt: &readyAt, End: receipt.ServiceExited, Reason: mcpserver.CauseExited}, exit: l.proc.Exit()}
	if reason := l.proc.stopReason(); reason != "" {
		end.End, end.Reason = receipt.ServiceStopped, reason
	}
	return end
}

var _ mcpserver.ServiceEngine = (*mcpAdapter)(nil)

// StartService starts a service task for an agent (spec 064). The start
// takes the path of a call: bind, admit, policy, sandbox, approval, and the
// scheduler for the task's dependencies; the task's own body launches the
// service and returns once it is ready.
func (a *mcpAdapter) StartService(ctx context.Context, req mcpserver.ServiceRequest) (mcpserver.ServiceProcess, error) {
	rec := mcpserver.AuditFromContext(ctx)
	t, ok := a.tasks[req.Task]
	if !ok {
		return nil, errorf("unknown task: %s", req.Task)
	}
	if !t.AvailableOn(a.goos) {
		rec.SetErrorKind(mcpserver.AuditKindPolicy)
		return nil, availabilityErr(req.Task, t, a.goos)
	}
	spec := t.Service()
	if spec == nil {
		rec.SetErrorKind(mcpserver.AuditKindPolicy)
		return nil, errorf("task %q is not a service", t.Name)
	}
	// The service's output is masked on its way to the log buffers, as a
	// call's is on its way to the result. Dependencies and their || hooks
	// write there too.
	set := secretSet(a.maskSet, a.reachTasks(t))
	mopts, flushMask := maskOptions(
		Options{Stdout: req.Stdout, Stderr: req.Stderr, Cwd: a.workDir, Quiet: true, Version: a.version},
		set,
	)
	eng := a.callEngine(ctx, t, mopts, set, nil)
	launch := &serviceLaunch{
		task: t, spec: spec, grace: a.serviceGrace, exe: a.workerExe(), ended: flushMask,
		instance: cmp.Or(req.Instance, audit.NewID()), records: orphanDir(a.root),
	}
	if launch.grace <= 0 {
		launch.grace = defaultServiceGrace
	}
	eng.service = launch

	var pending *pendingApproval
	if req.Approver != nil {
		pending = &pendingApproval{tasks: req.Approve, ask: req.Approver}
	}
	admit := func(args []mcpserver.AuditArg) error {
		return req.Admit(mcpserver.ServiceIdentity{Args: args, Definition: definitionDigest(t, eng.executorID(t))})
	}
	params, err := a.authorize(ctx, eng, t, req.Args, req.Lists, pending, admit)
	if err != nil {
		return nil, err
	}
	runErr := scheduler.Run(eng, []scheduler.Invocation{{Task: t, Params: params}})
	if launch.proc != nil {
		return launch.proc, nil
	}
	if launch.err != nil {
		return nil, launch.err
	}
	// The service never launched: a dependency failed, or a gate of the
	// task itself declined.
	if runErr == nil {
		runErr = errorf("the service of task %q did not start", t.Name)
	}
	classified := eng.classifyRunErr(runErr)
	flushMask()
	return nil, errors.New(maskerFor(set)(classified.Error()))
}

// workerExe is the binary that runs as the worker of a service outside the
// sandbox: this one.
func (a *mcpAdapter) workerExe() string {
	if a.sandbox != nil && a.sandbox.exe != "" {
		return a.sandbox.exe
	}
	exe, err := os.Executable()
	if err != nil {
		return os.Args[0]
	}
	return exe
}

// launchService is the body of the service task: it launches the worker,
// waits until the service is ready, and leaves it running.
func (e *engine) launchService(task *ast.Task, sel rt.Selection, lines []shell.Line, dir string, env []string, stdout, stderr io.Writer) error {
	l := e.service
	job := sandboxJob{Kind: jobShell, Task: task.Name, Dir: dir, Env: env, Quiet: true, Service: &serviceJob{Ready: l.spec.Ready}}
	switch sel.Kind {
	case rt.KindShell:
		job.Lines = lines
	case rt.KindInterp:
		job.Kind, job.Script, job.Command = jobInterp, joinBody(lines), sel.Command
		if len(task.Body) > 0 {
			job.Span = task.Body[0].Sp
		}
	default:
		return &UsageError{Err: errorf("executor %q cannot run a service", sel.Display)}
	}
	proc, err := e.startServiceWorker(task, job, stdout, stderr)
	if err != nil {
		l.end()
		l.err = &mcpserver.ServiceStartError{Cause: mcpserver.CauseWorker, Detail: e.masked(err.Error())}
		return l.err
	}
	if err := proc.awaitReady(e.ctx, l.spec); err != nil {
		if e.sandbox != nil && !proc.workerStarted() {
			// As for a call: the next start asks the backend again instead
			// of trusting an answer that just proved wrong.
			e.sandbox.state.failed()
		}
		// The detail can quote the body's error, which carries its line.
		var start *mcpserver.ServiceStartError
		if errors.As(err, &start) {
			start.Detail = e.masked(start.Detail)
		}
		l.err = err
		return err
	}
	l.proc, l.readyAt = proc, time.Now()
	return nil
}

// startServiceWorker starts the worker of a service and hands it its job.
// The worker's lifetime is the service's, not the call's: the call's context
// ending kills nothing.
func (e *engine) startServiceWorker(task *ast.Task, job sandboxJob, stdout, stderr io.Writer) (*workerProcess, error) {
	l := e.service
	cleanup := func() {}
	var (
		cmd  *exec.Cmd
		tree *procTree
	)
	if sb := e.sandbox; sb != nil {
		resolved := sandbox.Resolve(job.Dir)
		if !sandbox.Within(sb.workspace, resolved) {
			return nil, &sandboxStartError{task: task.Name, detail: fmt.Sprintf("its working directory %s is outside the project %s", resolved, sb.workspace)}
		}
		job.Dir, job.Service.Namespace = resolved, true
		tmp, cache, release, err := sb.state.privateDirs()
		if err != nil {
			return nil, &sandboxStartError{task: task.Name, detail: err.Error()}
		}
		cleanup = release
		cmd, err = sb.state.command(context.WithoutCancel(e.ctx), sb.spec(task, tmp, cache), []string{sb.state.exe, SandboxWorkerArg})
		if err != nil {
			cleanup()
			return nil, &sandboxStartError{task: task.Name, detail: err.Error()}
		}
		cmd.Env = append(os.Environ(), sandboxTmpEnv)
	} else {
		// The worker outlives the call: the call's end kills nothing.
		cmd = exec.CommandContext(context.WithoutCancel(e.ctx), l.exe, SandboxWorkerArg)
		cmd.Env = os.Environ()
		tree = ownTree(cmd)
	}
	var record string
	started := func(pid int) {
		if tree != nil {
			record = e.recordService(task, pid)
		}
	}
	p, err := startWorker(cmd, tree, job, stdout, stderr, l.grace, started, func() {
		cleanup()
		if record != "" {
			_ = os.Remove(record)
		}
		l.end()
	})
	if err != nil {
		cleanup()
		if e.sandbox != nil {
			e.sandbox.state.failed()
		}
		return nil, err
	}
	return p, nil
}

// recordService writes the record of a service outside the sandbox, and
// returns its path, or "" when it could not be written.
func (e *engine) recordService(task *ast.Task, pid int) string {
	l := e.service
	path, err := writeOrphanRecord(l.records, orphanRecord{
		Task: task.Name, Instance: l.instance, ServerPid: os.Getpid(), Pid: pid, Started: time.Now().UTC().Truncate(time.Second),
	})
	if err != nil {
		e.Warnf("the record of service %s was not written: %v", task.Name, err)
		return ""
	}
	return path
}

// workerProcess is a running service: its worker, the tree of processes it
// owns, and the control channel to it. It implements
// mcpserver.ServiceProcess.
type workerProcess struct {
	cmd   *exec.Cmd
	tree  *procTree // nil in the sandbox, where bubblewrap owns the tree
	ready string    // the readiness URL
	grace time.Duration
	// killWait is how long a stop waits for the processes after it killed
	// them.
	killWait time.Duration
	// gone is closed once every process has ended; done once what the end
	// of the service runs, its receipt included, has run too.
	gone    chan struct{}
	done    chan struct{}
	isReady chan struct{}
	checks  chan mcpserver.CheckResult

	sendMu  sync.Mutex
	control io.WriteCloser
	checkMu sync.Mutex
	stop    sync.Once

	mu        sync.Mutex
	reason    string // the first reason a stop gave
	readyOnce bool
	inUse     bool
	started   bool
	reaped    bool // the worker was waited for and its tree released
	result    *sandboxResult
	waitErr   error
}

// startWorker starts cmd as the worker of job, with its job pipe kept open
// as the control channel. started runs once the worker has its job, and
// ended once after every process ended.
func startWorker(cmd *exec.Cmd, tree *procTree, job sandboxJob, stdout, stderr io.Writer, grace time.Duration, started func(pid int), ended func()) (*workerProcess, error) {
	payload, err := json.Marshal(job)
	if err != nil {
		return nil, err
	}
	jobR, jobW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	resultR, resultW, err := os.Pipe()
	if err != nil {
		_ = jobR.Close()
		_ = jobW.Close()
		return nil, err
	}
	closeAll := func() {
		for _, f := range []*os.File{jobR, jobW, resultR, resultW} {
			_ = f.Close()
		}
	}
	if err := passPipes(cmd, jobR, resultW); err != nil {
		closeAll()
		return nil, err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, stdout, stderr
	cmd.WaitDelay = workerWaitDelay
	if err := cmd.Start(); err != nil {
		closeAll()
		return nil, err
	}
	_ = jobR.Close()
	_ = resultW.Close()
	p := &workerProcess{
		cmd: cmd, tree: tree, ready: job.Service.Ready, grace: grace, control: jobW,
		killWait: max(grace, workerWaitDelay) + time.Second,
		gone:     make(chan struct{}), done: make(chan struct{}), isReady: make(chan struct{}), checks: make(chan mcpserver.CheckResult, 1),
	}
	if tree != nil {
		if err := tree.adopt(cmd.Process); err != nil {
			// The worker waits for its job and has started nothing.
			_ = cmd.Process.Kill()
			_ = jobW.Close()
			_ = resultR.Close()
			_ = cmd.Wait()
			tree.release()
			return nil, err
		}
	}
	// A worker that never reads ends with its tree, which closes the pipe
	// and ends the write.
	if _, err := jobW.Write(payload); err != nil {
		p.kill()
	}
	started(cmd.Process.Pid)
	go p.watch(resultR, ended)
	return p, nil
}

// watch reads the worker's events and result, then waits for it and frees
// what it held.
func (p *workerProcess) watch(results io.ReadCloser, ended func()) {
	defer close(p.done)
	started := readStartMark(results)
	var result sandboxResult
	var readErr error
	if started {
		result, readErr = readServiceEvents(results, p.event)
	}
	_ = results.Close()
	// What the body left behind in its group goes with it.
	if p.tree != nil {
		p.tree.kill()
	}
	waitErr := p.cmd.Wait()
	if p.tree != nil {
		// Under mu, so that a stop never kills a group id another process
		// may now have, or a job handle being closed.
		p.mu.Lock()
		p.reaped = true
		p.tree.release()
		p.mu.Unlock()
	}
	p.sendMu.Lock()
	_ = p.control.Close()
	p.sendMu.Unlock()
	p.mu.Lock()
	p.started = started
	if started && readErr == nil {
		p.result = &result
	}
	p.waitErr = waitErr
	p.mu.Unlock()
	close(p.gone)
	ended()
}

// workerStarted reports whether the worker wrote its start mark. It is
// known once every process of the service has ended.
func (p *workerProcess) workerStarted() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.started
}

// readStartMark reports whether the worker wrote its start mark: a worker
// that did not never ran the body.
func readStartMark(r io.Reader) bool {
	mark := make([]byte, len(workerStarted))
	_, err := io.ReadFull(r, mark)
	return err == nil && string(mark) == workerStarted
}

func (p *workerProcess) event(ev serviceEvent) {
	switch ev.Event {
	case eventInUse:
		p.mu.Lock()
		p.inUse = true
		p.mu.Unlock()
	case eventReady:
		p.mu.Lock()
		defer p.mu.Unlock()
		if !p.readyOnce {
			p.readyOnce = true
			close(p.isReady)
		}
	case eventCheck:
		select {
		case p.checks <- checkOf(ev):
		default:
		}
	}
}

// awaitReady waits until the service is ready. Any other end of the wait
// stops the service and returns why: the deadline, the end of ctx (a
// cancelled call, or a stop of the starting instance), or the end of the
// worker.
func (p *workerProcess) awaitReady(ctx context.Context, spec *ast.ServiceSpec) error {
	timer := time.NewTimer(spec.Timeout)
	defer timer.Stop()
	select {
	case <-p.isReady:
		return nil
	case <-p.done:
		return p.failure(ctx)
	case <-timer.C:
		_ = p.Stop("")
		return &mcpserver.ServiceStartError{
			Cause:  mcpserver.CauseDeadline,
			Detail: fmt.Sprintf("%s did not answer within %s", p.ready, mcpserver.FormatServiceTimeout(spec.Timeout)),
		}
	case <-ctx.Done():
		_ = p.Stop("")
		if errors.Is(context.Cause(ctx), mcpserver.ErrStopRequested) {
			return &mcpserver.ServiceStartError{Cause: mcpserver.CauseStopped, Detail: "stopped before it was ready"}
		}
		return &mcpserver.ServiceStartError{Cause: mcpserver.CauseCancelled, Detail: "the start was cancelled; every process of the service has ended"}
	}
}

// failure is why a worker that ended before the service was ready did not
// get there.
func (p *workerProcess) failure(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	switch {
	case !p.started:
		return &mcpserver.ServiceStartError{Cause: mcpserver.CauseWorker, Detail: "the worker of the service did not start (" + exitText(p.waitErr) + ")"}
	case p.inUse:
		return &mcpserver.ServiceStartError{Cause: mcpserver.CauseInUse, Detail: "the address " + hostPort(p.ready) + " is already in use; nothing was started"}
	case p.result == nil:
		return &mcpserver.ServiceStartError{Cause: mcpserver.CauseWorker, Detail: "the worker of the service ended without a result (" + exitText(p.waitErr) + ")"}
	}
	code := exitOf(*p.result)
	if code == nil {
		return &mcpserver.ServiceStartError{Cause: mcpserver.CauseExited, Detail: "the service ended before it was ready: " + errorOf(*p.result, context.WithoutCancel(ctx)).Error()}
	}
	return &mcpserver.ServiceStartError{Cause: mcpserver.CauseExited, ExitCode: code, Detail: fmt.Sprintf("the service exited with status %d before it was ready", *code)}
}

// exitOf is the exit status a result carries: 0 for a body that ended well,
// the status of a command that failed, and none otherwise.
func exitOf(r sandboxResult) *int {
	switch r.Kind {
	case "":
		return new(0)
	case resultExec, resultInterpExec:
		return new(r.Code)
	}
	return nil
}

// hostPort is the address of a readiness URL, with the port HTTP uses when
// it names none.
func hostPort(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return rawURL
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	return net.JoinHostPort(u.Hostname(), port)
}

func (p *workerProcess) Done() <-chan struct{} { return p.done }

// Exit is the body's exit status once the service ended, when it had one.
func (p *workerProcess) Exit() *int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.result == nil {
		return nil
	}
	return exitOf(*p.result)
}

// send writes one message on the control channel. It reports false when the
// worker has ended.
func (p *workerProcess) send(msg string) bool {
	p.sendMu.Lock()
	defer p.sendMu.Unlock()
	select {
	case <-p.done:
		return false
	default:
	}
	_, err := io.WriteString(p.control, msg)
	return err == nil
}

// Check asks the worker for one readiness check and waits for its answer,
// a little longer than the check may take.
func (p *workerProcess) Check(ctx context.Context) mcpserver.CheckResult {
	p.checkMu.Lock()
	defer p.checkMu.Unlock()
	// An answer that came after its check gave up is not this check's.
	select {
	case <-p.checks:
	default:
	}
	ended := mcpserver.CheckResult{Error: "the service has ended"}
	if !p.send(controlCheck) {
		return ended
	}
	timer := time.NewTimer(defaultChecks.limit + time.Second)
	defer timer.Stop()
	select {
	case res := <-p.checks:
		return res
	case <-p.done:
		return ended
	case <-ctx.Done():
		return mcpserver.CheckResult{Error: ctx.Err().Error()}
	case <-timer.C:
		return mcpserver.CheckResult{Error: "the worker did not answer the check"}
	}
}

// Stop asks the body to end, and kills every process of the service when it
// has not ended within the grace period. It returns once they ended.
func (p *workerProcess) Stop(reason string) error {
	p.mu.Lock()
	if p.reason == "" {
		p.reason = reason
	}
	p.mu.Unlock()
	// The deadlines bound the processes, not what their end runs: a slow
	// receipt is not a process that would not die.
	if gracefulStop {
		p.stop.Do(func() { p.send(controlStop) })
		timer := time.NewTimer(p.grace)
		select {
		case <-p.gone:
			timer.Stop()
			<-p.done
			return nil
		case <-timer.C:
		}
	}
	p.kill()
	timer := time.NewTimer(p.killWait)
	defer timer.Stop()
	select {
	case <-p.gone:
		<-p.done
		return nil
	case <-timer.C:
		return fmt.Errorf("the processes of the service did not end after they were killed")
	}
}

// stopReason is the reason the service was stopped for, or "" when no stop
// gave one.
func (p *workerProcess) stopReason() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reason
}

// kill ends every process of the service: the group or job outside the
// sandbox, bubblewrap and its PID namespace in it.
func (p *workerProcess) kill() {
	if p.tree != nil {
		p.mu.Lock()
		defer p.mu.Unlock()
		if !p.reaped {
			p.tree.kill()
		}
		return
	}
	_ = p.cmd.Process.Kill()
}
