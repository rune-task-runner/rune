package mcpserver

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// services is the registry of a server's service instances (spec 064): at
// most one instance of each task in each session, and at most MaxServices
// live ones in all. Every field of every instance and session is guarded by
// mu.
type services struct {
	audit func(AuditServiceEvent) // nil records nothing
	lease time.Duration
	// now and afterFunc are the clock; tests replace them.
	now       func() time.Time
	afterFunc func(time.Duration, func()) (stop func() bool)

	mu       sync.Mutex
	sessions map[*mcp.ServerSession]*serviceSession
	// requests counts the requests of each session still being answered:
	// a session with one is not idle, however long it takes.
	requests map[*mcp.ServerSession]int
	live     int
	closed   bool
	// work counts the goroutines that stop an instance or wait for a
	// session to end, so that a shutdown returns after them.
	work sync.WaitGroup
}

// serviceSession is what one session holds. The nil session stands for
// calls that came without one.
type serviceSession struct {
	ss        *mcp.ServerSession
	http      bool // the session has a session id, and a lease
	last      time.Time
	instances map[string]*instance // by task
	stopLease func() bool          // the lease timer, while it runs
	watched   bool                 // a goroutine waits for the session's end
}

// instance is one service a session started.
type instance struct {
	id, task, ready, tool string
	identity              ServiceIdentity
	session               *serviceSession
	call, auditSession    string

	state                            string
	started, readyAt, ended, checked time.Time
	exit                             *int
	reason                           string
	check                            *CheckResult
	stdout, stderr                   *LineBuffer // nil once released
	proc                             ServiceProcess
	// detail is why a start failed; refusal is why a start that was
	// admitted ran nothing, for those that waited for it.
	detail, refusal string

	cancel  context.CancelCauseFunc // ends the wait of the start
	outcome chan struct{}           // closed when the start has its outcome
	gone    chan struct{}           // closed when the instance stops being live
}

func newServices(lease time.Duration, audit func(AuditServiceEvent)) *services {
	if lease <= 0 {
		lease = DefaultServiceLease
	}
	return &services{
		audit: audit,
		lease: lease,
		now:   time.Now,
		afterFunc: func(d time.Duration, f func()) func() bool {
			return time.AfterFunc(d, f).Stop
		},
		sessions: map[*mcp.ServerSession]*serviceSession{},
		requests: map[*mcp.ServerSession]int{},
	}
}

// live reports whether an instance in state counts against the limit and
// can be stopped.
func live(state string) bool {
	switch state {
	case StateStarting, StateReady, StateUnhealthy, StateStopping:
		return true
	}
	return false
}

// session returns the registry's entry for ss, made when needed. The caller
// holds mu.
func (r *services) session(ss *mcp.ServerSession) *serviceSession {
	sess, ok := r.sessions[ss]
	if !ok {
		sess = &serviceSession{ss: ss, http: ss != nil && ss.ID() != "", last: r.now(), instances: map[string]*instance{}}
		r.sessions[ss] = sess
	}
	return sess
}

// instance returns the session's instance of task; nil for a nil session.
func (sess *serviceSession) instance(task string) *instance {
	if sess == nil {
		return nil
	}
	return sess.instances[task]
}

// touch records a request of ss: it renews the session's lease.
func (r *services) touch(ss *mcp.ServerSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.renew(ss)
}

// renew sets the time of ss's last request to now. The caller holds mu.
func (r *services) renew(ss *mcp.ServerSession) {
	if sess, ok := r.sessions[ss]; ok {
		sess.last = r.now()
	}
}

// requestStarted records a request of ss that arrived: it renews the
// session's lease, and the lease does not end until requestEnded.
func (r *services) requestStarted(ss *mcp.ServerSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.requests[ss]++
	r.renew(ss)
}

// requestEnded records a request of ss that was answered, and renews the
// session's lease.
func (r *services) requestEnded(ss *mcp.ServerSession) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.requests[ss]--; r.requests[ss] <= 0 {
		delete(r.requests, ss)
	}
	r.renew(ss)
}

// find returns the instance of task in ss's session, or nil.
func (r *services) find(ss *mcp.ServerSession, task string) *instance {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessions[ss].instance(task)
}

// admitWait and admitAlready are the answers of admit that run nothing: an
// instance of the same identity is starting, or running.
type (
	admitWait    struct{ inst *instance }
	admitAlready struct{ inst *instance }
)

func (e *admitWait) Error() string    { return "the service is starting" }
func (e *admitAlready) Error() string { return "the service is running" }

// startInfo is what a start brings to its instance.
type startInfo struct {
	id             string // the instance's id; empty makes one
	task           TaskInfo
	identity       ServiceIdentity
	call, session  string
	cancel         context.CancelCauseFunc
	stdout, stderr *LineBuffer
	// current, when set, reports whether the task is still a service of
	// the server. It is asked under mu, so a reload that took the service
	// away either refuses the start or finds its instance to stop.
	current func() bool
}

// admit decides a start of the task in ss's session (spec 064 R10). It
// reserves a new instance, or answers with the instance to wait for or the
// one already running, or refuses.
func (r *services) admit(ss *mcp.ServerSession, in startInfo) (*instance, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, fmt.Errorf("%s: the server is shutting down", in.task.Name)
	}
	if in.current != nil && !in.current() {
		return nil, fmt.Errorf("%s: the Runefile was reloaded and the task is no longer a service of this server", in.task.Name)
	}
	tool := toolName(in.task.Name)
	if inst := r.sessions[ss].instance(in.task.Name); inst != nil && live(inst.state) {
		same := inst.identity.Equal(in.identity)
		switch {
		case inst.state == StateStopping:
			return nil, fmt.Errorf("%s is stopping (instance %s); start it again when %s__stop has returned", inst.task, inst.id, tool)
		case !same && inst.identity.Definition != in.identity.Definition:
			return nil, fmt.Errorf("%s is %s from an earlier definition of the task (instance %s); stop it with %s__stop to start the new one",
				inst.task, runningWord(inst.state), inst.id, tool)
		case !same:
			return nil, fmt.Errorf("%s is %s with %s (instance %s); stop it with %s__stop before starting it with other arguments",
				inst.task, runningWord(inst.state), formatArgs(inst.identity.Args), inst.id, tool)
		case inst.state == StateStarting:
			return nil, &admitWait{inst}
		default:
			return nil, &admitAlready{inst}
		}
	}
	if r.live >= MaxServices {
		return nil, fmt.Errorf("%d services are running on this server; stop one before starting another", MaxServices)
	}
	sess := r.session(ss)
	inst := &instance{
		id: cmp.Or(in.id, newAuditID()), task: in.task.Name, ready: in.task.Service.Ready, tool: tool,
		identity: in.identity, session: sess, call: in.call, auditSession: in.session,
		state: StateStarting, started: r.now(),
		stdout: in.stdout, stderr: in.stderr,
		cancel: in.cancel, outcome: make(chan struct{}), gone: make(chan struct{}),
	}
	sess.instances[in.task.Name] = inst
	r.live++
	r.watch(sess)
	return inst, nil
}

// runningWord says what a live instance is doing, for a refusal.
func runningWord(state string) string {
	if state == StateStarting {
		return "starting"
	}
	return "running"
}

// formatArgs writes the arguments of an identity as a refusal quotes them:
// port="3000" files="a" "b".
func formatArgs(args []AuditArg) string {
	parts := make([]string, 0, len(args))
	for _, a := range args {
		quoted := make([]string, len(a.Values))
		for i, v := range a.Values {
			quoted[i] = strconv.Quote(v)
		}
		parts = append(parts, a.Name+"="+strings.Join(quoted, " "))
	}
	if len(parts) == 0 {
		return "other arguments"
	}
	return strings.Join(parts, " ")
}

// watch starts what a session with a live instance needs: a goroutine that
// stops its instances when it ends, and the lease of an HTTP session. The
// caller holds mu.
func (r *services) watch(sess *serviceSession) {
	if sess.ss != nil && !sess.watched {
		sess.watched = true
		r.work.Go(func() {
			_ = sess.ss.Wait()
			r.endSession(sess)
		})
	}
	if sess.http && sess.stopLease == nil {
		sess.stopLease = r.afterFunc(r.lease, func() { r.leaseCheck(sess) })
	}
}

// ready records a start that reached ready, and watches the service for
// its end.
func (r *services) ready(inst *instance, proc ServiceProcess) {
	r.mu.Lock()
	inst.proc = proc
	inst.state = StateReady
	inst.readyAt = r.now()
	// Before the outcome is out: a shutdown that waits for it then waits
	// for this goroutine too.
	r.work.Go(func() {
		<-proc.Done()
		r.exited(inst)
	})
	close(inst.outcome)
	ev := r.event(inst, ServiceEventReady, "", nil)
	r.mu.Unlock()
	r.emit(ev)
}

// failed records a start that launched and did not reach ready.
func (r *services) failed(inst *instance, err *ServiceStartError) {
	r.mu.Lock()
	inst.state = StateFailed
	inst.reason = err.Cause
	inst.detail = err.Detail
	inst.exit = err.ExitCode
	inst.ended = r.now()
	r.end(inst)
	close(inst.outcome)
	ev := r.event(inst, ServiceEventFailed, err.Cause, err.ExitCode)
	r.mu.Unlock()
	r.emit(ev)
}

// refused takes back a start that was admitted and ran nothing: a check
// that came after admission refused it, or a dependency failed. No instance
// is kept.
func (r *services) refused(inst *instance, text string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	inst.refusal = text
	inst.state = StateFailed
	if inst.session.instances[inst.task] == inst {
		delete(inst.session.instances, inst.task)
	}
	r.end(inst)
	close(inst.outcome)
}

// exited records the end of a service that was not asked to stop.
func (r *services) exited(inst *instance) {
	r.mu.Lock()
	if inst.state != StateReady && inst.state != StateUnhealthy {
		r.mu.Unlock()
		return
	}
	inst.state = StateExited
	inst.reason = StateExited
	inst.exit = inst.proc.Exit()
	inst.ended = r.now()
	r.end(inst)
	ev := r.event(inst, ServiceEventExited, "", inst.exit)
	r.mu.Unlock()
	r.emit(ev)
}

// end takes a live instance out of the count. The caller holds mu.
func (r *services) end(inst *instance) {
	r.live--
	close(inst.gone)
}

// stop ends inst for reason and returns once it ended. A starting instance
// has its start cancelled first. The error says what could not be ended.
func (r *services) stop(inst *instance, reason string) error {
	r.mu.Lock()
	if inst.state == StateStarting {
		cancel := inst.cancel
		r.mu.Unlock()
		cancel(ErrStopRequested)
		<-inst.outcome
		r.mu.Lock()
	}
	switch inst.state {
	case StateStopping:
		r.mu.Unlock()
		<-inst.gone
		return nil
	case StateReady, StateUnhealthy:
	default:
		r.mu.Unlock()
		return nil
	}
	inst.state = StateStopping
	proc := inst.proc
	r.mu.Unlock()

	err := proc.Stop(reason)

	r.mu.Lock()
	inst.state = StateStopped
	inst.reason = reason
	inst.exit = proc.Exit()
	inst.ended = r.now()
	r.end(inst)
	ev := r.event(inst, ServiceEventStopped, reason, inst.exit)
	r.mu.Unlock()
	r.emit(ev)
	return err
}

// stopAll stops every instance given, in parallel, and returns when all
// ended.
func (r *services) stopAll(insts []*instance, reason string) {
	var wg sync.WaitGroup
	for _, inst := range insts {
		wg.Go(func() { _ = r.stop(inst, reason) })
	}
	wg.Wait()
}

// liveOf lists the live instances of sess. The caller holds mu.
func liveOf(sess *serviceSession) []*instance {
	var out []*instance
	for _, inst := range sess.instances {
		if live(inst.state) {
			out = append(out, inst)
		}
	}
	return out
}

// endSession stops the instances of a session that ended, and forgets it.
func (r *services) endSession(sess *serviceSession) {
	r.mu.Lock()
	insts := liveOf(sess)
	if sess.stopLease != nil {
		sess.stopLease()
		sess.stopLease = nil
	}
	if r.sessions[sess.ss] == sess {
		delete(r.sessions, sess.ss)
	}
	r.mu.Unlock()
	r.stopAll(insts, StopSessionEnded)
}

// leaseCheck stops the instances of an HTTP session that made no request
// for the lease, and releases their logs; the session stays. A session that
// made one is checked again when its lease would end.
func (r *services) leaseCheck(sess *serviceSession) {
	r.mu.Lock()
	if r.closed || r.sessions[sess.ss] != sess {
		r.mu.Unlock()
		return
	}
	idle := r.now().Sub(sess.last)
	if r.requests[sess.ss] > 0 || slices.ContainsFunc(liveOf(sess), func(inst *instance) bool { return inst.state == StateStarting }) {
		// A request still being answered, such as a long task call or a
		// start in progress, is a request the session is still making.
		idle = 0
	}
	if idle < r.lease {
		sess.stopLease = r.afterFunc(r.lease-idle, func() { r.leaseCheck(sess) })
		r.mu.Unlock()
		return
	}
	sess.stopLease = nil
	insts := liveOf(sess)
	r.work.Add(1)
	r.mu.Unlock()
	defer r.work.Done()

	r.stopAll(insts, StopLeaseExpired)
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, inst := range sess.instances {
		if !live(inst.state) {
			inst.stdout, inst.stderr = nil, nil
		}
	}
}

// remove stops, without waiting, the instances of the tasks keep does not
// name as services: a reload took the task or its [service] away.
func (r *services) remove(keep func(task string) bool) {
	r.mu.Lock()
	var insts []*instance
	for _, sess := range r.sessions {
		for _, inst := range liveOf(sess) {
			if !keep(inst.task) {
				insts = append(insts, inst)
			}
		}
	}
	for _, inst := range insts {
		r.work.Go(func() { _ = r.stop(inst, StopReload) })
	}
	r.mu.Unlock()
}

// shutdown stops every instance for reason, in parallel, and refuses every
// later start. It closes the sessions that started a service, so that their
// goroutines end, and returns once every goroutine of the registry ended.
func (r *services) shutdown(reason string) {
	r.mu.Lock()
	r.closed = true
	var (
		insts    []*instance
		sessions []*mcp.ServerSession
	)
	for _, sess := range r.sessions {
		insts = append(insts, liveOf(sess)...)
		if sess.stopLease != nil {
			sess.stopLease()
			sess.stopLease = nil
		}
		if sess.ss != nil {
			sessions = append(sessions, sess.ss)
		}
	}
	r.mu.Unlock()
	r.stopAll(insts, reason)
	for _, ss := range sessions {
		_ = ss.Close()
	}
	r.work.Wait()
}

// event builds the audit event of inst. The caller holds mu.
func (r *services) event(inst *instance, event, reason string, exit *int) *AuditServiceEvent {
	if r.audit == nil {
		return nil
	}
	ev := &AuditServiceEvent{
		Time: r.now().UTC(), Event: event, Instance: inst.id, Task: inst.task,
		Call: inst.call, Session: inst.auditSession, Reason: reason, ExitCode: exit,
	}
	if event == ServiceEventReady {
		ev.ReadyMs = inst.readyAt.Sub(inst.started).Milliseconds()
	}
	return ev
}

// emit reports an event outside the lock: an Auditor writes to disk.
func (r *services) emit(ev *AuditServiceEvent) {
	if ev != nil {
		r.audit(*ev)
	}
}
