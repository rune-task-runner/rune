package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeClock is the registry's clock in a test: time moves when the test says,
// and timers fire when the test fires them.
type fakeClock struct {
	mu     sync.Mutex
	t      time.Time
	timers []fakeTimer
}

type fakeTimer struct {
	after time.Duration
	f     func()
	stop  *bool
}

func newFakeClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func (c *fakeClock) afterFunc(d time.Duration, f func()) func() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	stopped := new(false)
	c.timers = append(c.timers, fakeTimer{after: d, f: f, stop: stopped})
	return func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		*stopped = true
		return true
	}
}

// fire runs the last timer set and returns its duration; it fails the test
// when there is none or it was stopped.
func (c *fakeClock) fire(t *testing.T) time.Duration {
	t.Helper()
	c.mu.Lock()
	if len(c.timers) == 0 {
		c.mu.Unlock()
		t.Fatal("no timer was set")
	}
	tm := c.timers[len(c.timers)-1]
	c.timers = c.timers[:len(c.timers)-1]
	stopped := *tm.stop
	c.mu.Unlock()
	if stopped {
		t.Fatal("the timer was stopped")
	}
	tm.f()
	return tm.after
}

func (c *fakeClock) pending() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.timers)
}

// testRegistry is a registry on a fake clock that records its events.
func testRegistry(lease time.Duration) (*services, *fakeClock, *[]AuditServiceEvent) {
	clock := newFakeClock()
	var mu sync.Mutex
	events := &[]AuditServiceEvent{}
	r := newServices(lease, func(ev AuditServiceEvent) {
		mu.Lock()
		defer mu.Unlock()
		*events = append(*events, ev)
	})
	r.now, r.afterFunc = clock.now, clock.afterFunc
	return r, clock, events
}

// start admits a start of task in the nil session and makes it ready.
func start(t *testing.T, r *services, task string) (*instance, *fakeProc) {
	t.Helper()
	info := devTask()
	info.Name = task
	inst, err := r.admit(nil, startInfo{
		task: info, identity: ServiceIdentity{Definition: "d"},
		cancel: func(error) {}, stdout: NewLineBuffer(ServiceLogLimit, 0, 1), stderr: NewLineBuffer(ServiceLogLimit, 0, 1),
	})
	if err != nil {
		t.Fatalf("admit %s: %v", task, err)
	}
	p := newFakeProc()
	r.ready(inst, p)
	return inst, p
}

// Spec 064 R11: at most MaxServices live instances on one server.
func TestServicesLimit(t *testing.T) {
	r, _, _ := testRegistry(0)
	var procs []*fakeProc
	for i := range MaxServices {
		_, p := start(t, r, fmt.Sprintf("s%d", i))
		procs = append(procs, p)
	}
	_, err := r.admit(nil, startInfo{task: devTask(), cancel: func(error) {}})
	want := "16 services are running on this server; stop one before starting another"
	if err == nil || err.Error() != want {
		t.Fatalf("admit over the limit = %v, want %q", err, want)
	}
	procs[0].end(0)
	waitFor(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.live == MaxServices-1
	})
	start(t, r, "dev")
	r.shutdown(StopServerShutdown)
}

// Spec 064 R10: a session that is stopping its instance refuses a start.
func TestServicesStoppingRefuses(t *testing.T) {
	r, _, _ := testRegistry(0)
	inst, p := start(t, r, "dev")
	r.mu.Lock()
	inst.state = StateStopping
	r.mu.Unlock()
	_, err := r.admit(nil, startInfo{task: devTask(), identity: ServiceIdentity{Definition: "d"}, cancel: func(error) {}})
	want := "dev is stopping (instance " + inst.id + "); start it again when dev__stop has returned"
	if err == nil || err.Error() != want {
		t.Errorf("admit while stopping = %v, want %q", err, want)
	}
	// A stop of an instance already stopping waits for its end.
	done := make(chan struct{})
	go func() {
		_ = r.stop(inst, StopRequested)
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("the second stop returned before the instance ended")
	case <-time.After(20 * time.Millisecond):
	}
	r.mu.Lock()
	inst.state = StateStopped
	r.end(inst)
	r.mu.Unlock()
	<-done
	p.end(0)
}

// Spec 064 R15: an HTTP session's services stop when it made no request for
// the lease; a request renews it. The session's logs are released.
func TestServicesLease(t *testing.T) {
	r, clock, events := testRegistry(30 * time.Minute)
	r.sessions[nil] = &serviceSession{http: true, last: clock.now(), instances: map[string]*instance{}}
	inst, p := start(t, r, "dev")
	if clock.pending() != 1 {
		t.Fatalf("%d timers, want the lease", clock.pending())
	}

	clock.advance(10 * time.Minute)
	r.touch(nil)
	clock.advance(20 * time.Minute)
	if d := clock.fire(t); d != 30*time.Minute {
		t.Errorf("lease timer = %v", d)
	}
	if len(p.stopReasons()) != 0 {
		t.Fatal("a session with a recent request lost its service")
	}
	// The lease is checked again when it would end.
	clock.advance(10 * time.Minute)
	if d := clock.fire(t); d != 10*time.Minute {
		t.Errorf("renewed lease timer = %v, want the 10m left", d)
	}
	if got := p.stopReasons(); !slices.Equal(got, []string{StopLeaseExpired}) {
		t.Fatalf("stop reasons = %v", got)
	}
	r.mu.Lock()
	released := inst.stdout == nil && inst.stderr == nil && inst.state == StateStopped
	r.mu.Unlock()
	if !released {
		t.Error("the logs of an expired session were kept")
	}
	res := r.logs(inst, devTask(), 10, DefaultOutputLimit)
	if got := textOf(res); got != "dev: instance "+inst.id+", stopped; its logs were released when the session's lease expired" {
		t.Errorf("logs after expiry = %q", got)
	}
	if last := (*events)[len(*events)-1]; last.Event != ServiceEventStopped || last.Reason != StopLeaseExpired {
		t.Errorf("last event = %+v", last)
	}
	// The session stays: a new start arms a new lease.
	start(t, r, "dev")
	if clock.pending() != 1 {
		t.Errorf("%d timers after a new start, want 1", clock.pending())
	}
	r.shutdown(StopServerShutdown)
}

// A start still in progress keeps its session's lease: a slow start, or one
// waiting for approval, is not idle.
func TestServicesLeaseKeptWhileStarting(t *testing.T) {
	r, clock, _ := testRegistry(time.Minute)
	r.sessions[nil] = &serviceSession{http: true, last: clock.now(), instances: map[string]*instance{}}
	cancelled := false
	inst, err := r.admit(nil, startInfo{
		task: devTask(), identity: ServiceIdentity{Definition: "d"},
		cancel: func(error) { cancelled = true },
	})
	if err != nil {
		t.Fatal(err)
	}
	clock.advance(5 * time.Minute)
	if d := clock.fire(t); d != time.Minute {
		t.Errorf("lease timer = %v", d)
	}
	r.mu.Lock()
	state := inst.state
	r.mu.Unlock()
	if cancelled || state != StateStarting {
		t.Fatalf("the lease ended a start in progress: state %s, cancelled %v", state, cancelled)
	}
	if clock.pending() != 1 {
		t.Errorf("%d timers, want the lease armed again", clock.pending())
	}
	r.ready(inst, newFakeProc())
	r.shutdown(StopServerShutdown)
}

// A request still being answered keeps its session's lease: a task call
// that runs longer than the lease does not lose the session's services.
func TestServicesLeaseKeptWhileRequestRuns(t *testing.T) {
	r, clock, _ := testRegistry(time.Minute)
	r.sessions[nil] = &serviceSession{http: true, last: clock.now(), instances: map[string]*instance{}}
	_, p := start(t, r, "dev")
	r.requestStarted(nil)
	clock.advance(5 * time.Minute)
	if d := clock.fire(t); d != time.Minute {
		t.Errorf("lease timer = %v", d)
	}
	if got := p.stopReasons(); len(got) != 0 {
		t.Fatalf("a session with a request in progress lost its service: %v", got)
	}
	r.requestEnded(nil)
	r.mu.Lock()
	left := len(r.requests)
	r.mu.Unlock()
	if left != 0 {
		t.Errorf("%d sessions still counted with requests after the answer", left)
	}
	clock.advance(time.Minute)
	clock.fire(t)
	if got := p.stopReasons(); !slices.Equal(got, []string{StopLeaseExpired}) {
		t.Fatalf("stop reasons after the lease = %v", got)
	}
	r.shutdown(StopServerShutdown)
}

// A request renews its session's lease when it is answered too, so a start
// that took long does not leave the session idle since it was sent.
func TestServeTouchesWhenAnswered(t *testing.T) {
	r, clock, _ := testRegistry(time.Minute)
	ss := &mcp.ServerSession{}
	sess := &serviceSession{ss: ss, http: true, last: clock.now(), instances: map[string]*instance{}}
	r.sessions[ss] = sess
	s := &Server{services: r}
	next := func(context.Context, string, mcp.Request) (mcp.Result, error) {
		clock.advance(5 * time.Minute)
		return &mcp.CallToolResult{}, nil
	}
	if _, err := s.serve(next)(context.Background(), "tools/call", &mcp.CallToolRequest{Session: ss}); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	last := sess.last
	r.mu.Unlock()
	if !last.Equal(clock.now()) {
		t.Errorf("last request = %v, want the time of the answer %v", last, clock.now())
	}
}

// A session without a session id, stdio's, has no lease.
func TestServicesNoLeaseWithoutSessionID(t *testing.T) {
	r, clock, _ := testRegistry(0)
	start(t, r, "dev")
	if clock.pending() != 0 {
		t.Errorf("%d timers for a stdio session, want none", clock.pending())
	}
	r.shutdown(StopSessionEnded)
}

// Spec 064 R15: shutdown stops every instance for its reason and refuses
// every later start.
func TestServicesShutdown(t *testing.T) {
	r, _, events := testRegistry(0)
	_, a := start(t, r, "a")
	_, b := start(t, r, "b")
	r.shutdown(StopServerShutdown)
	for _, p := range []*fakeProc{a, b} {
		if got := p.stopReasons(); !slices.Equal(got, []string{StopServerShutdown}) {
			t.Errorf("stop reasons = %v", got)
		}
	}
	_, err := r.admit(nil, startInfo{task: devTask(), cancel: func(error) {}})
	if err == nil || err.Error() != "dev: the server is shutting down" {
		t.Errorf("admit after shutdown = %v", err)
	}
	if n := len(*events); n != 4 {
		t.Errorf("%d events, want ready and stopped for each", n)
	}
	r.leaseCheck(r.sessions[nil])
}

// A stop that could not end every process says so, and the instance is
// still reported stopped.
func TestServicesStopError(t *testing.T) {
	r, _, _ := testRegistry(0)
	inst, p := start(t, r, "dev")
	p.stopErr = fmt.Errorf("process 42 did not end")
	if err := r.stop(inst, StopRequested); err == nil || err.Error() != "process 42 did not end" {
		t.Errorf("stop = %v", err)
	}
	s := &Server{services: r}
	inst2, p2 := start(t, r, "dev")
	p2.stopErr = fmt.Errorf("process 43 did not end")
	res := s.stopService(inst2, devTask())
	if !res.IsError || !strings.HasSuffix(textOf(res), "\nprocess 43 did not end") {
		t.Errorf("stop result = %q (isError %v)", textOf(res), res.IsError)
	}
	_ = inst
}

// An instance that ends after a stop began is reported stopped, not
// exited.
func TestServicesExitDuringStop(t *testing.T) {
	r, _, _ := testRegistry(0)
	inst, p := start(t, r, "dev")
	_ = r.stop(inst, StopRequested)
	r.exited(inst)
	r.mu.Lock()
	defer r.mu.Unlock()
	if inst.state != StateStopped || inst.reason != StopRequested {
		t.Errorf("state = %s, reason %s", inst.state, inst.reason)
	}
	_ = p
}

func TestFormatArgs(t *testing.T) {
	for _, tc := range []struct {
		args []AuditArg
		want string
	}{
		{nil, "other arguments"},
		{[]AuditArg{{Name: "port", Values: []string{"3000"}}}, `port="3000"`},
		{[]AuditArg{{Name: "port", Values: []string{"3000"}}, {Name: "files", Values: []string{"a", `b"c`}, Variadic: true}}, `port="3000" files="a" "b\"c"`},
	} {
		if got := formatArgs(tc.args); got != tc.want {
			t.Errorf("formatArgs(%v) = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestServiceStateText(t *testing.T) {
	at := time.Date(2026, 12, 2, 10, 4, 11, 0, time.UTC)
	base := serviceState{Task: "dev", Instance: "abc", Ready: devReady, started: at.Add(-2400 * time.Millisecond), readyAt: at, ended: at, checked: at}
	with := func(change func(*serviceState)) serviceState {
		v := base
		change(&v)
		return v
	}
	for _, tc := range []struct {
		v      serviceState
		phrase int
		want   string
	}{
		{with(func(v *serviceState) { v.State = StateNone }), phrasePlain, "dev: no instance in this session"},
		{with(func(v *serviceState) { v.State = StateStarting }), phrasePlain, "dev: starting since 10:04:08 UTC (instance abc)"},
		{with(func(v *serviceState) { v.State = StateReady }), phraseFresh, "dev: ready at " + devReady + " after 2.4s (instance abc)"},
		{with(func(v *serviceState) { v.State = StateReady }), phraseAlready, "dev: already running, ready since 10:04:11 UTC (instance abc)"},
		{with(func(v *serviceState) { v.State = StateReady }), phrasePlain, "dev: ready since 10:04:11 UTC (instance abc)"},
		{with(func(v *serviceState) { v.State, v.Check = StateUnhealthy, &CheckResult{Status: 500} }), phrasePlain, "dev: unhealthy, checked 10:04:11 UTC: 500 (instance abc)"},
		{with(func(v *serviceState) { v.State = StateStopping }), phrasePlain, "dev: stopping (instance abc)"},
		{with(func(v *serviceState) { v.State, v.detail = StateFailed, "boom" }), phrasePlain, "dev: failed: boom (instance abc)"},
		{with(func(v *serviceState) { v.State, v.Reason, v.detail = StateFailed, CauseInUse, "in use" }), phrasePlain, "dev: failed: in use"},
		{with(func(v *serviceState) { v.State = StateExited }), phrasePlain, "dev: exited at 10:04:11 UTC (instance abc)"},
		{with(func(v *serviceState) { v.State, v.ExitCode = StateExited, new(3) }), phrasePlain, "dev: exited with status 3 at 10:04:11 UTC (instance abc)"},
		{with(func(v *serviceState) { v.State, v.Reason = StateStopped, StopRequested }), phrasePlain, "dev: stopped at 10:04:11 UTC: requested (instance abc)"},
	} {
		if got := tc.v.text(tc.phrase); got != tc.want {
			t.Errorf("text(%s, %d) = %q, want %q", tc.v.State, tc.phrase, got, tc.want)
		}
	}
}

func TestStamp(t *testing.T) {
	if got := stamp(time.Time{}); got != "" {
		t.Errorf("stamp(zero) = %q", got)
	}
	at := time.Date(2026, 12, 2, 10, 4, 11, 5_000_000, time.FixedZone("x", 3600))
	if got := stamp(at); got != "2026-12-02T09:04:11.005Z" {
		t.Errorf("stamp = %q", got)
	}
}

func TestWithStreams(t *testing.T) {
	if got := withStreams("line", "", ""); got != "line" {
		t.Errorf("no streams = %q", got)
	}
	if got := withStreams("line", "out\n", "err"); got != "line\nout\nerr" {
		t.Errorf("streams = %q", got)
	}
}

func TestLiveStates(t *testing.T) {
	for state, want := range map[string]bool{
		StateStarting: true, StateReady: true, StateUnhealthy: true, StateStopping: true,
		StateFailed: false, StateExited: false, StateStopped: false, StateNone: false,
	} {
		if live(state) != want {
			t.Errorf("live(%s) = %v", state, !want)
		}
	}
}

// The registry's default clock and lease are real ones.
func TestNewServicesDefaults(t *testing.T) {
	r := newServices(0, nil)
	if r.lease != DefaultServiceLease {
		t.Errorf("lease = %v", r.lease)
	}
	fired := make(chan struct{})
	stop := r.afterFunc(time.Millisecond, func() { close(fired) })
	<-fired
	_ = stop()
	if r.now().IsZero() {
		t.Error("no clock")
	}
	// No auditor: events are dropped.
	r.emit(r.event(&instance{}, ServiceEventReady, "", nil))
	_ = context.Background()
}

func TestServiceSmallHelpers(t *testing.T) {
	for d, want := range map[time.Duration]string{
		2 * time.Minute:         "2m",
		10 * time.Minute:        "10m",
		60 * time.Second:        "60s",
		90 * time.Second:        "90s",
		1500 * time.Millisecond: "1.5s",
	} {
		if got := FormatServiceTimeout(d); got != want {
			t.Errorf("FormatServiceTimeout(%v) = %q, want %q", d, got, want)
		}
	}
	if runningWord(StateStarting) != "starting" || runningWord(StateReady) != "running" || runningWord(StateUnhealthy) != "running" {
		t.Error("runningWord")
	}
	if (&admitWait{}).Error() == "" || (&admitAlready{}).Error() == "" {
		t.Error("an admission error has no text")
	}
}

// Review finding: the watcher of a ready instance is counted before the
// start's outcome is out, so a shutdown that waits for the start also waits
// for the watcher, however slow the audit write after it is.
func TestServicesReadyWatcherCounted(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var enter, free sync.Once
	t.Cleanup(func() { free.Do(func() { close(release) }) })
	r := newServices(0, func(ev AuditServiceEvent) {
		if ev.Event == ServiceEventReady {
			enter.Do(func() { close(entered) })
			<-release
		}
	})
	inst, err := r.admit(nil, startInfo{
		task: devTask(), identity: ServiceIdentity{Definition: "d"}, cancel: func(error) {},
		stdout: NewLineBuffer(ServiceLogLimit, 0, 1), stderr: NewLineBuffer(ServiceLogLimit, 0, 1),
	})
	if err != nil {
		t.Fatal(err)
	}
	p := newFakeProc()
	readied := make(chan struct{})
	go func() {
		r.ready(inst, p)
		close(readied)
	}()
	<-entered
	select {
	case <-inst.outcome:
	default:
		t.Fatal("the outcome was not out while the ready event was written")
	}
	waited := make(chan struct{})
	go func() {
		r.work.Wait()
		close(waited)
	}()
	select {
	case <-waited:
		t.Fatal("the watcher of a ready instance was not counted before its outcome was out")
	case <-time.After(100 * time.Millisecond):
	}
	p.end(0)
	free.Do(func() { close(release) })
	<-readied
	select {
	case <-waited:
	case <-time.After(5 * time.Second):
		t.Fatal("the watcher did not end with the service")
	}
}
