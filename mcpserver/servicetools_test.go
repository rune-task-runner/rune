package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// fakeProc is a service the fake engine launched.
type fakeProc struct {
	mu      sync.Mutex
	check   CheckResult
	stops   []string
	exit    *int
	stopErr error
	done    chan struct{}
	once    sync.Once
}

func newFakeProc() *fakeProc {
	return &fakeProc{check: CheckResult{Status: 200}, done: make(chan struct{})}
}

func (p *fakeProc) Check(context.Context) CheckResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.check
}

func (p *fakeProc) setCheck(c CheckResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.check = c
}

func (p *fakeProc) Done() <-chan struct{} { return p.done }

func (p *fakeProc) Exit() *int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exit
}

func (p *fakeProc) Stop(reason string) error {
	p.mu.Lock()
	p.stops = append(p.stops, reason)
	err := p.stopErr
	p.mu.Unlock()
	p.end(143)
	return err
}

// end ends the service with code, once.
func (p *fakeProc) end(code int) {
	p.once.Do(func() {
		p.mu.Lock()
		p.exit = &code
		p.mu.Unlock()
		close(p.done)
	})
}

func (p *fakeProc) stopReasons() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.stops)
}

// waitEnded waits for the service to end.
func (p *fakeProc) waitEnded(t *testing.T) {
	t.Helper()
	select {
	case <-p.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the service did not end")
	}
}

// svcEngine is an Engine that starts services: its identity is the
// arguments in name order and a definition the test can change.
type svcEngine struct {
	tasks []TaskInfo
	// launch, when set, replaces a launch that is ready at once.
	launch func(ctx context.Context, req ServiceRequest) (ServiceProcess, error)

	mu         sync.Mutex
	definition string
	admits     int
	launched   []*fakeProc
}

func (e *svcEngine) Tasks() []TaskInfo { return e.tasks }

func (e *svcEngine) Call(context.Context, string, map[string]string) (Result, error) {
	return Result{Stdout: "ran"}, nil
}

func (e *svcEngine) StartService(ctx context.Context, req ServiceRequest) (ServiceProcess, error) {
	var args []AuditArg
	for _, name := range slices.Sorted(maps.Keys(req.Args)) {
		args = append(args, AuditArg{Name: name, Values: []string{req.Args[name]}})
	}
	e.mu.Lock()
	def := e.definition
	e.mu.Unlock()
	err := req.Admit(ServiceIdentity{Args: args, Definition: def})
	e.mu.Lock()
	e.admits++
	e.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if e.launch != nil {
		return e.launch(ctx, req)
	}
	_, _ = fmt.Fprintln(req.Stdout, "listening on "+req.Args["port"])
	p := newFakeProc()
	e.mu.Lock()
	e.launched = append(e.launched, p)
	e.mu.Unlock()
	return p, nil
}

func (e *svcEngine) procs() []*fakeProc {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.launched)
}

func (e *svcEngine) admitted() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.admits
}

func (e *svcEngine) setDefinition(d string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.definition = d
}

const devReady = "http://localhost:3000/health"

func devTask() TaskInfo {
	return TaskInfo{
		Name:    "dev",
		Doc:     "Run the dev server.",
		Params:  []ParamInfo{{Name: "port"}},
		Service: &ServiceInfo{Ready: devReady, Timeout: time.Minute},
	}
}

func newSvcEngine() *svcEngine {
	return &svcEngine{tasks: []TaskInfo{{Name: "build", Doc: "Build it."}, devTask()}, definition: "d1"}
}

func textOf(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

var instanceRE = regexp.MustCompile(`\(instance ([0-9a-f]{16})\)`)

// instanceOf reads the instance id from a result's text.
func instanceOf(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	m := instanceRE.FindStringSubmatch(textOf(res))
	if m == nil {
		t.Fatalf("no instance in %q", textOf(res))
	}
	return m[1]
}

func wantPrefix(t *testing.T, res *mcp.CallToolResult, prefix string, isError bool) {
	t.Helper()
	if got := textOf(res); !strings.HasPrefix(got, prefix) {
		t.Errorf("text = %q, want prefix %q", got, prefix)
	}
	if res.IsError != isError {
		t.Errorf("isError = %v, want %v (%q)", res.IsError, isError, textOf(res))
	}
}

// Spec 064 contracts/mcp-tools.md: a service task is four tools with their
// schemas and hints, and no tool of its own name.
func TestServiceToolsListed(t *testing.T) {
	eng := newSvcEngine()
	web := devTask()
	web.Name, web.Destructive, web.Network = "web::dev", true, true
	eng.tasks = append(eng.tasks, web)
	cs := connect(t, New(eng, Options{}))
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*mcp.Tool{}
	for _, tl := range res.Tools {
		byName[tl.Name] = tl
	}
	for _, name := range []string{"build", "dev__start", "dev__status", "dev__logs", "dev__stop", "web__dev__start", "web__dev__stop"} {
		if byName[name] == nil {
			t.Errorf("no tool %s in %v", name, slices.Collect(maps.Keys(byName)))
		}
	}
	if byName["dev"] != nil || byName["web__dev"] != nil {
		t.Error("a service task must not have a tool of its own name")
	}
	start := byName["dev__start"]
	if !strings.HasPrefix(start.Description, "Run the dev server.\n\nStarts the service and returns once "+devReady+" answers, within 60s.") {
		t.Errorf("start description = %q", start.Description)
	}
	if *start.Annotations.DestructiveHint || *start.Annotations.OpenWorldHint || start.Annotations.ReadOnlyHint {
		t.Errorf("start hints = %+v, want the task's", start.Annotations)
	}
	if ws := byName["web__dev__start"].Annotations; !*ws.DestructiveHint || !*ws.OpenWorldHint {
		t.Errorf("web start hints = %+v, want destructive and open world", ws)
	}
	for _, name := range []string{"dev__status", "dev__logs"} {
		a := byName[name].Annotations
		if !a.ReadOnlyHint || *a.DestructiveHint || *a.OpenWorldHint || a.IdempotentHint {
			t.Errorf("%s hints = %+v", name, a)
		}
	}
	if a := byName["dev__stop"].Annotations; a.ReadOnlyHint || *a.DestructiveHint || *a.OpenWorldHint || !a.IdempotentHint {
		t.Errorf("stop hints = %+v", a)
	}
	schema := func(name string) string {
		raw, err := json.Marshal(byName[name].InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	want, _ := json.Marshal(inputSchema(devTask().Params))
	if schema("dev__start") != string(want) {
		t.Errorf("start schema = %s, want the task's %s", schema("dev__start"), want)
	}
	empty := `{"additionalProperties":false,"properties":{},"type":"object"}`
	if schema("dev__status") != empty || schema("dev__stop") != empty {
		t.Errorf("status/stop schemas = %s, %s", schema("dev__status"), schema("dev__stop"))
	}
	if !strings.Contains(schema("dev__logs"), `"lines":{"default":100,"description":"How many of the last lines of each stream to return.","maximum":1000,"minimum":1,"type":"integer"}`) {
		t.Errorf("logs schema = %s", schema("dev__logs"))
	}
}

// Spec 064 US1: start returns once the service is ready; status, logs and
// stop act on the session's instance.
func TestServiceLifecycle(t *testing.T) {
	eng := newSvcEngine()
	cs := connect(t, New(eng, Options{}))

	start := callTool(t, cs, "dev__start", map[string]any{"port": "3000"})
	wantPrefix(t, start, "dev: ready at "+devReady+" after ", false)
	id := instanceOf(t, start)
	got := structured(t, start)
	if got["state"] != StateReady || got["instance"] != id || got["ready"] != devReady || got["task"] != "dev" {
		t.Errorf("start structured = %v", got)
	}
	if args, _ := got["arguments"].(map[string]any); args["port"] != "3000" {
		t.Errorf("arguments = %v", got["arguments"])
	}
	for _, field := range []string{"started", "readyAt"} {
		if _, err := time.Parse(time.RFC3339Nano, fmt.Sprint(got[field])); err != nil {
			t.Errorf("%s = %v: %v", field, got[field], err)
		}
	}
	if got["already"] != nil || got["stdout"] != nil {
		t.Errorf("a fresh start has no already or tails: %v", got)
	}

	status := callTool(t, cs, "dev__status", nil)
	wantPrefix(t, status, "dev: ready, checked ", false)
	if !strings.HasSuffix(textOf(status), " UTC: 200 (instance "+id+")") {
		t.Errorf("status text = %q", textOf(status))
	}
	if c, _ := structured(t, status)["check"].(map[string]any); c["status"] != float64(200) {
		t.Errorf("check = %v", structured(t, status)["check"])
	}

	logs := callTool(t, cs, "dev__logs", map[string]any{"lines": 10})
	wantPrefix(t, logs, "dev: instance "+id+", ready; last 10 lines of stdout (1 written), of stderr (0 written)\nlistening on 3000", false)
	if got := structured(t, logs); got["stdout"] != "listening on 3000\n" || got["stderr"] != "" {
		t.Errorf("logs structured = %v", got)
	}

	stop := callTool(t, cs, "dev__stop", nil)
	wantPrefix(t, stop, "dev: stopped at ", false)
	if !strings.HasSuffix(textOf(stop), " UTC: requested (instance "+id+")") {
		t.Errorf("stop text = %q", textOf(stop))
	}
	if got := structured(t, stop); got["state"] != StateStopped || got["reason"] != StopRequested || got["exitCode"] != float64(143) {
		t.Errorf("stop structured = %v", got)
	}
	if reasons := eng.procs()[0].stopReasons(); !slices.Equal(reasons, []string{StopRequested}) {
		t.Errorf("stop reasons = %v", reasons)
	}

	wantPrefix(t, callTool(t, cs, "dev__status", nil), "dev: stopped at ", false)
	again := callTool(t, cs, "dev__stop", nil)
	wantPrefix(t, again, "dev: nothing to stop: stopped at ", false)
	if len(eng.procs()[0].stopReasons()) != 1 {
		t.Error("a second stop must not stop again")
	}
	// The logs of a stopped instance stay readable.
	wantPrefix(t, callTool(t, cs, "dev__logs", nil), "dev: instance "+id+", stopped; last 100 lines", false)
}

// Spec 064 R10: a start of the same identity reports the running instance;
// other arguments or another definition are refused.
func TestServiceStartAgain(t *testing.T) {
	eng := newSvcEngine()
	cs := connect(t, New(eng, Options{}))
	id := instanceOf(t, callTool(t, cs, "dev__start", map[string]any{"port": "3000"}))

	again := callTool(t, cs, "dev__start", map[string]any{"port": "3000"})
	wantPrefix(t, again, "dev: already running, ready since ", false)
	if got := structured(t, again); got["already"] != true || got["instance"] != id {
		t.Errorf("already structured = %v", got)
	}
	if n := len(eng.procs()); n != 1 {
		t.Errorf("%d launches, want 1", n)
	}

	other := callTool(t, cs, "dev__start", map[string]any{"port": "4000"})
	want := `dev is running with port="3000" (instance ` + id + `); stop it with dev__stop before starting it with other arguments`
	if textOf(other) != want || !other.IsError || other.StructuredContent != nil {
		t.Errorf("other arguments = %q (isError %v), want %q", textOf(other), other.IsError, want)
	}

	eng.setDefinition("d2")
	changed := callTool(t, cs, "dev__start", map[string]any{"port": "3000"})
	want = "dev is running from an earlier definition of the task (instance " + id + "); stop it with dev__stop to start the new one"
	if textOf(changed) != want || !changed.IsError {
		t.Errorf("new definition = %q, want %q", textOf(changed), want)
	}
	if n := len(eng.procs()); n != 1 {
		t.Errorf("%d launches, want 1", n)
	}

	callTool(t, cs, "dev__stop", nil)
	wantPrefix(t, callTool(t, cs, "dev__start", map[string]any{"port": "4000"}), "dev: ready at ", false)
	if n := len(eng.procs()); n != 2 {
		t.Errorf("%d launches after a stop, want 2", n)
	}
}

// Spec 064 R10, SC-006: twenty starts at once launch one service; every
// other start reports the outcome of the first, with the same instance.
func TestServiceConcurrentStarts(t *testing.T) {
	for _, fail := range []bool{false, true} {
		eng := newSvcEngine()
		launching, release := make(chan struct{}), make(chan struct{})
		eng.launch = func(_ context.Context, req ServiceRequest) (ServiceProcess, error) {
			close(launching)
			<-release
			if fail {
				_, _ = fmt.Fprintln(req.Stderr, "boom")
				return nil, &ServiceStartError{Cause: CauseExited, ExitCode: new(1), Detail: "the service exited with status 1 before it was ready"}
			}
			return newFakeProc(), nil
		}
		cs := connect(t, New(eng, Options{}))
		const n = 20
		results := make(chan *mcp.CallToolResult, n)
		go func() { results <- callTool(t, cs, "dev__start", nil) }()
		<-launching
		for range n - 1 {
			go func() { results <- callTool(t, cs, "dev__start", nil) }()
		}
		waitFor(t, func() bool { return eng.admitted() == n })
		close(release)

		ids := map[string]int{}
		var already, failed int
		for range n {
			res := <-results
			ids[instanceOf(t, res)]++
			if structured(t, res)["already"] == true {
				already++
			}
			if res.IsError {
				failed++
			}
		}
		if len(ids) != 1 {
			t.Errorf("fail=%v: instances %v, want one", fail, ids)
		}
		switch {
		case !fail && (already != n-1 || failed != 0):
			t.Errorf("%d starts said already, %d failed; want %d and 0", already, failed, n-1)
		case fail && (failed != n || already != 0):
			t.Errorf("a failing start: %d failed, %d already; want %d and 0", failed, already, n)
		}
	}
}

// waitFor polls cond for up to 5 seconds.
func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !cond(); {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Spec 064 R13: a session sees and controls only its own instance.
func TestServiceSessionsSeparate(t *testing.T) {
	eng := newSvcEngine()
	srv := New(eng, Options{})
	a, b := connect(t, srv), connect(t, srv)
	callTool(t, a, "dev__start", nil)

	status := callTool(t, b, "dev__status", nil)
	if textOf(status) != "dev: no instance in this session" || status.IsError {
		t.Errorf("other session status = %q", textOf(status))
	}
	if got := structured(t, status); got["state"] != StateNone || got["instance"] != nil || got["ready"] != devReady {
		t.Errorf("none structured = %v", got)
	}
	if got := textOf(callTool(t, b, "dev__stop", nil)); got != "dev: nothing to stop: no instance in this session" {
		t.Errorf("other session stop = %q", got)
	}
	logs := callTool(t, b, "dev__logs", nil)
	if got := structured(t, logs); textOf(logs) != "dev: no instance in this session" || got["stdout"] != "" || got["state"] != StateNone {
		t.Errorf("other session logs = %q, %v", textOf(logs), got)
	}
	if len(eng.procs()[0].stopReasons()) != 0 {
		t.Fatal("another session stopped the service")
	}
	wantPrefix(t, callTool(t, b, "dev__start", nil), "dev: ready at ", false)
	if n := len(eng.procs()); n != 2 {
		t.Errorf("%d launches, want one per session", n)
	}
}

// Spec 064 US2: a start that fails reports why, with the tails of the
// streams, and keeps nothing running.
func TestServiceFailedStart(t *testing.T) {
	eng := newSvcEngine()
	fail := true
	eng.launch = func(_ context.Context, req ServiceRequest) (ServiceProcess, error) {
		if !fail {
			return newFakeProc(), nil
		}
		_, _ = fmt.Fprintln(req.Stderr, "boom")
		return nil, &ServiceStartError{Cause: CauseExited, ExitCode: new(1), Detail: "the service exited with status 1 before it was ready"}
	}
	cs := connect(t, New(eng, Options{}))
	res := callTool(t, cs, "dev__start", nil)
	id := instanceOf(t, res)
	want := "dev: failed: the service exited with status 1 before it was ready (instance " + id + ")\nboom"
	if textOf(res) != want || !res.IsError {
		t.Errorf("failed start = %q, want %q", textOf(res), want)
	}
	got := structured(t, res)
	if got["state"] != StateFailed || got["reason"] != CauseExited || got["exitCode"] != float64(1) || got["stderr"] != "boom\n" || got["ended"] == nil {
		t.Errorf("failed structured = %v", got)
	}
	status := callTool(t, cs, "dev__status", nil)
	wantPrefix(t, status, "dev: failed: the service exited", false)
	wantPrefix(t, callTool(t, cs, "dev__logs", nil), "dev: instance "+id+", failed; last 100 lines of stdout (0 written), of stderr (1 written)\nboom", false)

	fail = false
	wantPrefix(t, callTool(t, cs, "dev__start", nil), "dev: ready at ", false)
}

// Spec 064 contracts: an address in use names no instance: nothing was
// started.
func TestServiceStartInUse(t *testing.T) {
	eng := newSvcEngine()
	eng.launch = func(context.Context, ServiceRequest) (ServiceProcess, error) {
		return nil, &ServiceStartError{Cause: CauseInUse, Detail: "the address localhost:3000 is already in use; nothing was started"}
	}
	cs := connect(t, New(eng, Options{}))
	res := callTool(t, cs, "dev__start", nil)
	if want := "dev: failed: the address localhost:3000 is already in use; nothing was started"; textOf(res) != want || !res.IsError {
		t.Errorf("in use = %q, want %q", textOf(res), want)
	}
}

// A check that refuses the start after admission runs nothing and keeps no
// instance.
func TestServiceRefusedAfterAdmit(t *testing.T) {
	eng := newSvcEngine()
	refuse := true
	eng.launch = func(_ context.Context, req ServiceRequest) (ServiceProcess, error) {
		if refuse {
			_, _ = fmt.Fprintln(req.Stdout, "dependency output")
			return nil, errors.New("dev: the sandbox is not available")
		}
		return newFakeProc(), nil
	}
	srv := New(eng, Options{})
	cs := connect(t, srv)
	res := callTool(t, cs, "dev__start", nil)
	if want := "dev: the sandbox is not available\ndependency output"; textOf(res) != want || !res.IsError || res.StructuredContent != nil {
		t.Errorf("refused = %q, want %q", textOf(res), want)
	}
	if got := textOf(callTool(t, cs, "dev__status", nil)); got != "dev: no instance in this session" {
		t.Errorf("status after a refusal = %q", got)
	}
	srv.services.mu.Lock()
	live := srv.services.live
	srv.services.mu.Unlock()
	if live != 0 {
		t.Errorf("%d live after a refusal, want 0", live)
	}
	refuse = false
	wantPrefix(t, callTool(t, cs, "dev__start", nil), "dev: ready at ", false)
}

// Spec 064 US3: status checks the service once, and an exit is reported.
func TestServiceStatusUnhealthyAndExited(t *testing.T) {
	eng := newSvcEngine()
	cs := connect(t, New(eng, Options{}))
	id := instanceOf(t, callTool(t, cs, "dev__start", nil))
	p := eng.procs()[0]

	p.setCheck(CheckResult{Status: 500})
	res := callTool(t, cs, "dev__status", nil)
	wantPrefix(t, res, "dev: unhealthy, checked ", false)
	if !strings.HasSuffix(textOf(res), "UTC: 500 (instance "+id+")") || structured(t, res)["state"] != StateUnhealthy {
		t.Errorf("unhealthy = %q", textOf(res))
	}
	p.setCheck(CheckResult{Error: "connection refused"})
	if got := textOf(callTool(t, cs, "dev__status", nil)); !strings.HasSuffix(got, "UTC: connection refused (instance "+id+")") {
		t.Errorf("check error = %q", got)
	}
	p.setCheck(CheckResult{Status: 204})
	wantPrefix(t, callTool(t, cs, "dev__status", nil), "dev: ready, checked ", false)

	p.end(3)
	var last *mcp.CallToolResult
	waitFor(t, func() bool {
		last = callTool(t, cs, "dev__status", nil)
		return structured(t, last)["state"] == StateExited
	})
	wantPrefix(t, last, "dev: exited with status 3 at ", false)
	if got := structured(t, last); got["exitCode"] != float64(3) || got["reason"] != StateExited {
		t.Errorf("exited structured = %v", got)
	}
	// An exited instance is not live: a start launches a new one.
	wantPrefix(t, callTool(t, cs, "dev__start", nil), "dev: ready at ", false)
}

// stoppableLaunch is a launch that waits for its context and reports how it
// ended, as the engine does.
func stoppableLaunch(launching chan struct{}) func(ctx context.Context, req ServiceRequest) (ServiceProcess, error) {
	return func(ctx context.Context, _ ServiceRequest) (ServiceProcess, error) {
		close(launching)
		<-ctx.Done()
		if errors.Is(context.Cause(ctx), ErrStopRequested) {
			return nil, &ServiceStartError{Cause: CauseStopped, Detail: ErrStopRequested.Error()}
		}
		return nil, &ServiceStartError{Cause: CauseCancelled, Detail: "the start was cancelled; every process of the service has ended"}
	}
}

// Spec 064 US2: a stop while the service starts cancels the start.
func TestServiceStopWhileStarting(t *testing.T) {
	eng := newSvcEngine()
	launching := make(chan struct{})
	eng.launch = stoppableLaunch(launching)
	cs := connect(t, New(eng, Options{}))
	started := make(chan *mcp.CallToolResult, 1)
	go func() { started <- callTool(t, cs, "dev__start", nil) }()
	<-launching
	if got := textOf(callTool(t, cs, "dev__status", nil)); !strings.HasPrefix(got, "dev: starting since ") {
		t.Errorf("status while starting = %q", got)
	}
	stop := callTool(t, cs, "dev__stop", nil)
	wantPrefix(t, stop, "dev: failed: stopped before it was ready (instance ", false)
	res := <-started
	wantPrefix(t, res, "dev: failed: stopped before it was ready (instance ", true)
	if got := structured(t, res); got["reason"] != CauseStopped {
		t.Errorf("reason = %v", got["reason"])
	}
}

// A stop during a start that then runs nothing, as when a dependency is
// interrupted, says why the start ended instead of an empty failure.
func TestServiceStopWhileStartingRefused(t *testing.T) {
	eng := newSvcEngine()
	launching := make(chan struct{})
	eng.launch = func(ctx context.Context, req ServiceRequest) (ServiceProcess, error) {
		close(launching)
		<-ctx.Done()
		_, _ = fmt.Fprintln(req.Stdout, "dependency output")
		return nil, errors.New("task \"deps\" was interrupted")
	}
	cs := connect(t, New(eng, Options{}))
	started := make(chan *mcp.CallToolResult, 1)
	go func() { started <- callTool(t, cs, "dev__start", nil) }()
	<-launching
	stop := callTool(t, cs, "dev__stop", nil)
	wantPrefix(t, stop, `dev: failed: task "deps" was interrupted (instance `, false)
	res := <-started
	if want := "task \"deps\" was interrupted\ndependency output"; textOf(res) != want || !res.IsError {
		t.Errorf("start = %q, want %q", textOf(res), want)
	}
}

// Spec 064 US2: a start whose request is cancelled ends what it started.
func TestServiceCancelledStart(t *testing.T) {
	eng := newSvcEngine()
	launching := make(chan struct{})
	eng.launch = stoppableLaunch(launching)
	cs := connect(t, New(eng, Options{}))
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() {
		_, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "dev__start"})
		errc <- err
	}()
	<-launching
	cancel()
	if err := <-errc; err == nil {
		t.Fatal("a cancelled call returned no error")
	}
	var last *mcp.CallToolResult
	waitFor(t, func() bool {
		last = callTool(t, cs, "dev__status", nil)
		return structured(t, last)["state"] == StateFailed
	})
	wantPrefix(t, last, "dev: failed: the start was cancelled; every process of the service has ended (instance ", false)
}

// Spec 064 R15: the end of a session stops its services.
func TestServiceSessionEnded(t *testing.T) {
	eng := newSvcEngine()
	cs := connect(t, New(eng, Options{}))
	callTool(t, cs, "dev__start", nil)
	_ = cs.Close()
	p := eng.procs()[0]
	p.waitEnded(t)
	if got := p.stopReasons(); !slices.Equal(got, []string{StopSessionEnded}) {
		t.Errorf("stop reasons = %v", got)
	}
}

// Spec 064 R17: a reload that takes the service away stops its instances;
// one that keeps it does not.
func TestServiceReload(t *testing.T) {
	eng := newSvcEngine()
	srv := New(eng, Options{})
	cs := connect(t, srv)
	callTool(t, cs, "dev__start", nil)
	p := eng.procs()[0]

	srv.Replace(eng, 0)
	if len(p.stopReasons()) != 0 {
		t.Fatal("a reload that keeps the service stopped it")
	}
	srv.Replace(&svcEngine{tasks: []TaskInfo{{Name: "build"}}}, 0)
	p.waitEnded(t)
	if got := p.stopReasons(); !slices.Equal(got, []string{StopReload}) {
		t.Errorf("stop reasons = %v", got)
	}
	if _, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "dev__status"}); err == nil {
		t.Error("the tools of a removed service still answer")
	}
}

// A start that passed the gate before a reload took its service away, and
// asks for admission after it, is refused: nothing would be left to stop it.
func TestServiceAdmitAfterReloadRefused(t *testing.T) {
	admit := make(chan struct{})
	reloaded := make(chan struct{})
	inner := newSvcEngine()
	srv := New(&gatedEngine{svcEngine: inner, before: func() {
		close(admit)
		<-reloaded
	}}, Options{})
	cs := connect(t, srv)
	res := make(chan *mcp.CallToolResult, 1)
	go func() {
		got, _ := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "dev__start"})
		res <- got
	}()
	<-admit
	srv.Replace(&svcEngine{tasks: []TaskInfo{{Name: "build"}}}, 0)
	close(reloaded)
	got := <-res
	if got == nil || !got.IsError || !strings.Contains(textOf(got), "no longer a service") {
		t.Errorf("start = %q, want refused", textOf(got))
	}
	if n := len(inner.procs()); n != 0 {
		t.Errorf("%d services launched after the reload", n)
	}
}

// gatedEngine runs before ahead of each start's admission.
type gatedEngine struct {
	*svcEngine
	before func()
}

func (e *gatedEngine) StartService(ctx context.Context, req ServiceRequest) (ServiceProcess, error) {
	admit := req.Admit
	req.Admit = func(id ServiceIdentity) error {
		e.before()
		return admit(id)
	}
	return e.svcEngine.StartService(ctx, req)
}

// An engine that cannot start services refuses every start.
func TestServiceEngineCannotStart(t *testing.T) {
	cs := connect(t, New(&fakeEngine{tasks: []TaskInfo{devTask()}}, Options{}))
	res := callTool(t, cs, "dev__start", nil)
	if textOf(res) != "dev: this server cannot start services" || !res.IsError {
		t.Errorf("start = %q", textOf(res))
	}
}

// Start goes through the gate of a task tool: an ungranted destructive
// service is refused before it is admitted.
func TestServiceStartGated(t *testing.T) {
	eng := newSvcEngine()
	eng.tasks[1].Destructive = true
	cs := connect(t, New(eng, Options{}))
	res := callTool(t, cs, "dev__start", nil)
	if !res.IsError || eng.admitted() != 0 {
		t.Errorf("ungranted start = %q, %d admits", textOf(res), eng.admitted())
	}
	bad := callTool(t, cs, "dev__start", map[string]any{"nope": "1"})
	if !bad.IsError {
		t.Errorf("an unknown argument was accepted: %q", textOf(bad))
	}

	granted := connect(t, New(eng, Options{AllowDestructive: []string{"dev"}}))
	wantPrefix(t, callTool(t, granted, "dev__start", nil), "dev: ready at ", false)
}

// Status, logs and stop accept only their own arguments.
func TestServiceToolArguments(t *testing.T) {
	cs := connect(t, New(newSvcEngine(), Options{}))
	for _, tc := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"dev__status", map[string]any{"x": 1}, `invalid arguments: unknown argument "x"`},
		{"dev__stop", map[string]any{"lines": 1}, `invalid arguments: unknown argument "lines"`},
		{"dev__logs", map[string]any{"lines": 0}, "invalid arguments: lines must be an integer from 1 to 1000"},
		{"dev__logs", map[string]any{"lines": 1001}, "invalid arguments: lines must be an integer from 1 to 1000"},
		{"dev__logs", map[string]any{"lines": 1.5}, "invalid arguments: lines must be an integer from 1 to 1000"},
		{"dev__logs", map[string]any{"lines": "5"}, "invalid arguments: lines must be an integer from 1 to 1000"},
	} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
		if err != nil {
			// The SDK's own validation of the input schema answers first.
			continue
		}
		if textOf(res) != tc.want || !res.IsError {
			t.Errorf("%s %v = %q, want %q", tc.tool, tc.args, textOf(res), tc.want)
		}
	}
}

func TestServiceArgs(t *testing.T) {
	for _, tc := range []struct {
		kind, raw string
		lines     int
		err       string
	}{
		{serviceStatus, ``, DefaultLogLines, ""},
		{serviceStatus, `{}`, DefaultLogLines, ""},
		{serviceStatus, `{"lines":5}`, 0, `unknown argument "lines"`},
		{serviceLogs, `{"lines":5}`, 5, ""},
		{serviceLogs, `{"lines":1000}`, 1000, ""},
		{serviceLogs, `{"lines":0}`, 0, "lines must be an integer from 1 to 1000"},
		{serviceLogs, `{"lines":2.5}`, 0, "lines must be an integer from 1 to 1000"},
		{serviceLogs, `{"lines":"5"}`, 0, "lines must be an integer from 1 to 1000"},
		{serviceLogs, `{"lines":5,"x":1}`, 0, `unknown argument "x"`},
		{serviceLogs, `[1]`, 0, "x"},
	} {
		lines, err := serviceArgs(tc.kind, json.RawMessage(tc.raw))
		switch {
		case tc.err == "" && (err != nil || lines != tc.lines):
			t.Errorf("serviceArgs(%s, %s) = %d, %v, want %d", tc.kind, tc.raw, lines, err, tc.lines)
		case tc.err != "" && err == nil:
			t.Errorf("serviceArgs(%s, %s) = %d, want an error", tc.kind, tc.raw, lines)
		case tc.err != "" && tc.err != "x" && err.Error() != tc.err:
			t.Errorf("serviceArgs(%s, %s) error = %q, want %q", tc.kind, tc.raw, err, tc.err)
		}
	}
}

// Every result of the four tools matches the output schema the tool
// declares.
func TestServiceResultsMatchSchemas(t *testing.T) {
	eng := newSvcEngine()
	cs := connect(t, New(eng, Options{}))
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	schemas := map[string]*jsonschema.Resolved{}
	for _, tl := range list.Tools {
		raw, err := json.Marshal(tl.OutputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var s jsonschema.Schema
		if err := json.Unmarshal(raw, &s); err != nil {
			t.Fatal(err)
		}
		if schemas[tl.Name], err = s.Resolve(nil); err != nil {
			t.Fatalf("%s: %v", tl.Name, err)
		}
	}
	check := func(tool string, res *mcp.CallToolResult) {
		t.Helper()
		if err := schemas[tool].Validate(asJSONValue(t, res.StructuredContent)); err != nil {
			t.Errorf("%s result %v does not match its schema: %v", tool, res.StructuredContent, err)
		}
	}
	check("dev__status", callTool(t, cs, "dev__status", nil))
	check("dev__logs", callTool(t, cs, "dev__logs", nil))
	check("dev__stop", callTool(t, cs, "dev__stop", nil))
	check("dev__start", callTool(t, cs, "dev__start", map[string]any{"port": "1"}))
	check("dev__start", callTool(t, cs, "dev__start", map[string]any{"port": "1"}))
	check("dev__status", callTool(t, cs, "dev__status", nil))
	check("dev__logs", callTool(t, cs, "dev__logs", nil))
	check("dev__stop", callTool(t, cs, "dev__stop", nil))
	eng.launch = func(_ context.Context, req ServiceRequest) (ServiceProcess, error) {
		_, _ = fmt.Fprintln(req.Stdout, "out")
		return nil, &ServiceStartError{Cause: CauseDeadline, Detail: devReady + " did not answer within 60s"}
	}
	check("dev__start", callTool(t, cs, "dev__start", nil))
}

// serviceRecorder is a recorder that is also told about services.
type serviceRecorder struct {
	*recorder
	evMu   sync.Mutex
	events []AuditServiceEvent
}

func (r *serviceRecorder) ServiceEvent(ev AuditServiceEvent) {
	r.evMu.Lock()
	defer r.evMu.Unlock()
	r.events = append(r.events, ev)
}

func (r *serviceRecorder) serviceEvents() []AuditServiceEvent {
	r.evMu.Lock()
	defer r.evMu.Unlock()
	return slices.Clone(r.events)
}

// endOf waits for the end of the call to tool and returns it.
func (r *serviceRecorder) endOf(t *testing.T, tool string) AuditEnd {
	t.Helper()
	var end AuditEnd
	waitFor(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		for i := len(r.starts) - 1; i >= 0; i-- {
			if r.starts[i].Tool == tool {
				var ok bool
				end, ok = r.ends[r.starts[i].ID]
				return ok
			}
		}
		return false
	})
	return end
}

// Spec 064 US6: the audit records what happened to each service, and the
// calls of its tools.
func TestServiceAudit(t *testing.T) {
	eng := newSvcEngine()
	rec := &serviceRecorder{recorder: newRecorder()}
	cs := connect(t, New(eng, Options{Audit: rec}))

	callTool(t, cs, "dev__start", map[string]any{"port": "3000"})
	if end := rec.endOf(t, "dev__start"); end.Outcome != AuditCompleted || end.ExitCode == nil || *end.ExitCode != 0 {
		t.Errorf("start end = %+v", end)
	}
	callTool(t, cs, "dev__status", nil)
	if end := rec.endOf(t, "dev__status"); end.Outcome != AuditCompleted || end.ExitCode != nil {
		t.Errorf("status end = %+v", end)
	}
	callTool(t, cs, "dev__start", map[string]any{"port": "4000"})
	if end := rec.endOf(t, "dev__start"); end.ErrorKind != AuditKindPolicy {
		t.Errorf("refused start end = %+v", end)
	}
	callTool(t, cs, "dev__stop", nil)
	rec.endOf(t, "dev__stop")

	eng.launch = func(context.Context, ServiceRequest) (ServiceProcess, error) {
		return nil, &ServiceStartError{Cause: CauseExited, ExitCode: new(2), Detail: "the service exited with status 2 before it was ready"}
	}
	callTool(t, cs, "dev__start", nil)
	waitFor(t, func() bool { return len(rec.serviceEvents()) == 3 })
	end := rec.endOf(t, "dev__start")
	if end.Outcome != AuditFailed || end.ExitCode == nil || *end.ExitCode != 2 || !strings.Contains(end.Error, "exited with status 2") {
		t.Errorf("failed start end = %+v", end)
	}

	events := rec.serviceEvents()
	kinds := []string{events[0].Event, events[1].Event, events[2].Event}
	if !slices.Equal(kinds, []string{ServiceEventReady, ServiceEventStopped, ServiceEventFailed}) {
		t.Fatalf("events = %v", kinds)
	}
	if events[0].Task != "dev" || events[0].Instance != events[1].Instance || events[0].Call == "" || events[0].Session == "" {
		t.Errorf("ready event = %+v", events[0])
	}
	if events[1].Reason != StopRequested || events[1].ExitCode == nil || events[2].Reason != CauseExited || *events[2].ExitCode != 2 {
		t.Errorf("stop and failed events = %+v, %+v", events[1], events[2])
	}
}

// Review finding: a start that a failed dependency ended before the launch
// is a failed call, as a task's call is, not an internal error; a refusal
// the engine recorded stays a refusal.
func TestServiceAuditNotLaunched(t *testing.T) {
	eng := newSvcEngine()
	rec := &serviceRecorder{recorder: newRecorder()}
	cs := connect(t, New(eng, Options{Audit: rec}))

	eng.launch = func(context.Context, ServiceRequest) (ServiceProcess, error) {
		return nil, errors.New(`task "deps" failed with exit code 1`)
	}
	callTool(t, cs, "dev__start", nil)
	if end := rec.endOf(t, "dev__start"); end.Outcome != AuditFailed || end.ErrorKind != "" || !strings.Contains(end.Error, `task "deps" failed`) {
		t.Errorf("start whose dependency failed: end = %+v", end)
	}

	eng.launch = func(ctx context.Context, _ ServiceRequest) (ServiceProcess, error) {
		AuditFromContext(ctx).SetErrorKind(AuditKindSandbox)
		return nil, errors.New("dev: the sandbox is not available")
	}
	callTool(t, cs, "dev__start", nil)
	if end := rec.endOf(t, "dev__start"); end.Outcome != AuditRefused || end.ErrorKind != AuditKindSandbox {
		t.Errorf("start the sandbox refused: end = %+v", end)
	}
}

// onlyProc waits for the engine's one launch and returns it.
func onlyProc(t *testing.T, eng *svcEngine) *fakeProc {
	t.Helper()
	waitFor(t, func() bool { return len(eng.procs()) == 1 })
	return eng.procs()[0]
}

func wantStopped(t *testing.T, p *fakeProc, reason string) {
	t.Helper()
	p.waitEnded(t)
	if got := p.stopReasons(); !slices.Equal(got, []string{reason}) {
		t.Errorf("stop reasons = %v, want [%s]", got, reason)
	}
}

// Spec 064 R15: over HTTP the end of a session, by DELETE, stops its
// services; a session that makes no request for the lease loses them but
// stays, and its later requests see why.
func TestServiceHTTPSessionEndAndLease(t *testing.T) {
	eng := newSvcEngine()
	addr, stop, err := New(eng, Options{ServiceLease: 300 * time.Millisecond}).StartHTTP(HTTPConfig{Addr: "127.0.0.1:0", Token: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)

	a := httpSession(t, addr, "secret")
	callTool(t, a, "dev__start", nil)
	// Requests renew the lease.
	for range 4 {
		time.Sleep(100 * time.Millisecond)
		callTool(t, a, "dev__status", nil)
	}
	p := onlyProc(t, eng)
	if len(p.stopReasons()) != 0 {
		t.Fatal("a session that made requests lost its service")
	}
	wantStopped(t, p, StopLeaseExpired)
	status := callTool(t, a, "dev__status", nil)
	if got := textOf(status); !strings.HasPrefix(got, "dev: stopped at ") || !strings.Contains(got, ": lease-expired (instance ") {
		t.Errorf("status after the lease = %q", got)
	}
	if got := textOf(callTool(t, a, "dev__logs", nil)); !strings.HasSuffix(got, "its logs were released when the session's lease expired") {
		t.Errorf("logs after the lease = %q", got)
	}

	b := httpSession(t, addr, "secret")
	callTool(t, b, "dev__start", nil)
	q := eng.procs()[1]
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	wantStopped(t, q, StopSessionEnded)
}

// Spec 064 R15: the stop of StartHTTP, as the endpoint of an agent task
// uses it, stops every service before it returns.
func TestServiceStartHTTPStopStopsServices(t *testing.T) {
	eng := newSvcEngine()
	addr, stop, err := New(eng, Options{}).StartHTTP(HTTPConfig{Addr: "127.0.0.1:0", Token: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	callTool(t, httpSession(t, addr, "secret"), "dev__start", nil)
	stop()
	p := onlyProc(t, eng)
	select {
	case <-p.done:
	default:
		t.Fatal("stop returned before the service ended")
	}
	wantStopped(t, p, StopServerShutdown)
}

// Spec 064 R15: ServeHTTP stops every service when its context ends.
func TestServiceServeHTTPStopsServices(t *testing.T) {
	eng := newSvcEngine()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addr := freeLoopbackAddr(t)
	done := make(chan error, 1)
	go func() { done <- New(eng, Options{}).ServeHTTP(ctx, HTTPConfig{Addr: addr, Token: "secret"}) }()
	waitUnauthorized(t, addr)
	callTool(t, httpSession(t, addr, "secret"), "dev__start", nil)
	cancel()
	<-done
	p := onlyProc(t, eng)
	select {
	case <-p.done:
	default:
		t.Fatal("ServeHTTP returned before the service ended")
	}
	wantStopped(t, p, StopServerShutdown)
}

// askingSvcEngine is a svcEngine that can ask for approval, as the engine
// of rune mcp can. A start asks through the request's approver once it is
// admitted, before anything launches.
type askingSvcEngine struct{ *svcEngine }

func (e askingSvcEngine) CallApproved(context.Context, string, map[string]string, map[string][]string, []string, func(context.Context, ApprovalRequest) error) (Result, error) {
	return Result{}, errors.New("a service start is not a call")
}

func (e askingSvcEngine) StartService(ctx context.Context, req ServiceRequest) (ServiceProcess, error) {
	admit := req.Admit
	req.Admit = func(id ServiceIdentity) error {
		if err := admit(id); err != nil {
			return err
		}
		if req.Approver != nil {
			return req.Approver(ctx, ApprovalRequest{Args: []ApprovalArg{{Name: "port", Values: []string{"3000"}}}})
		}
		return nil
	}
	return e.svcEngine.StartService(ctx, req)
}

// Spec 064 US5: a [confirm] service is refused as a task tool is, unless
// it is granted or the person approves the start.
func TestServiceStartConfirm(t *testing.T) {
	eng := newSvcEngine()
	eng.tasks[1].Destructive = true
	dev := eng.tasks[1]
	srv := New(eng, Options{})
	res := callTool(t, connect(t, srv), "dev__start", nil)
	if want := srv.refusal(dev); textOf(res) != want || !res.IsError {
		t.Errorf("ungranted start = %q, want the task tool's refusal %q", textOf(res), want)
	}

	asking := askingSvcEngine{eng}
	yes := approving()
	cs := connectClient(t, New(asking, askOptions(nil)), yes.options())
	wantPrefix(t, callTool(t, cs, "dev__start", map[string]any{"port": "3000"}), "dev: ready at ", false)
	if n := len(yes.asked()); n != 1 {
		t.Fatalf("%d approval requests, want 1", n)
	}
	if msg := yes.asked()[0].Message; !strings.Contains(msg, "dev") {
		t.Errorf("approval message = %q", msg)
	}
	// A running instance of the same identity is reported without asking
	// again: nothing new runs.
	wantPrefix(t, callTool(t, cs, "dev__start", map[string]any{"port": "3000"}), "dev: already running", false)

	no := declining()
	other := connectClient(t, New(asking, askOptions(nil)), no.options())
	launched := len(eng.procs())
	res = callTool(t, other, "dev__start", map[string]any{"port": "3000"})
	if !res.IsError || len(no.asked()) != 1 || len(eng.procs()) != launched {
		t.Errorf("declined start = %q, %d requests, %d launches", textOf(res), len(no.asked()), len(eng.procs())-launched)
	}
	if got := textOf(callTool(t, other, "dev__status", nil)); got != "dev: no instance in this session" {
		t.Errorf("status after a declined start = %q", got)
	}
}

// Spec 064 FR-041: a service that ends by itself is an exited event with
// its status; a start past its deadline is a failed call with no exit code;
// an auditor without ServiceEvent gets the calls and nothing fails.
func TestServiceAuditExitedAndDeadline(t *testing.T) {
	eng := newSvcEngine()
	rec := &serviceRecorder{recorder: newRecorder()}
	cs := connect(t, New(eng, Options{Audit: rec}))
	callTool(t, cs, "dev__start", nil)
	onlyProc(t, eng).end(9)
	waitFor(t, func() bool { return len(rec.serviceEvents()) == 2 })
	exited := rec.serviceEvents()[1]
	if exited.Event != ServiceEventExited || exited.ExitCode == nil || *exited.ExitCode != 9 {
		t.Errorf("exited event = %+v", exited)
	}

	eng.launch = func(context.Context, ServiceRequest) (ServiceProcess, error) {
		return nil, &ServiceStartError{Cause: CauseDeadline, Detail: "it did not answer within 1s"}
	}
	callTool(t, cs, "dev__start", nil)
	waitFor(t, func() bool { return len(rec.serviceEvents()) == 3 })
	if ev := rec.serviceEvents()[2]; ev.Event != ServiceEventFailed || ev.Reason != CauseDeadline || ev.ExitCode != nil {
		t.Errorf("deadline event = %+v", ev)
	}
	if end := rec.endOf(t, "dev__start"); end.Outcome != AuditFailed || end.ExitCode != nil {
		t.Errorf("deadline call end = %+v", end)
	}

	plain := newRecorder()
	pcs := connect(t, New(newSvcEngine(), Options{Audit: plain}))
	if res := callTool(t, pcs, "dev__start", nil); res.IsError {
		t.Fatalf("start with a plain auditor: %s", textOf(res))
	}
	callTool(t, pcs, "dev__stop", nil)
	plain.mu.Lock()
	defer plain.mu.Unlock()
	if len(plain.ends) != 2 {
		t.Errorf("%d call ends recorded, want 2", len(plain.ends))
	}
}
