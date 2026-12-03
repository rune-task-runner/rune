package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rune-task-runner/rune/internal/runtime/shell"
	"github.com/rune-task-runner/rune/mcpserver"
)

// A service job travels to the worker with its readiness URL.
func TestServiceJobJSON(t *testing.T) {
	job := sandboxJob{Kind: jobShell, Task: "dev", Lines: []shell.Line{{Text: "serve"}}, Service: &serviceJob{Ready: "http://localhost:3000/health", Namespace: true}}
	data, err := json.Marshal(job)
	if err != nil {
		t.Fatal(err)
	}
	var back sandboxJob
	if err := json.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Service, job.Service) {
		t.Errorf("service = %+v, want %+v", back.Service, job.Service)
	}
	plain, _ := json.Marshal(sandboxJob{Kind: jobShell})
	if bytes.Contains(plain, []byte("service")) {
		t.Errorf("a job of a call names a service: %s", plain)
	}
}

// workerRun is one run of runServiceJob on pipes: the test writes the
// control channel and reads the events and the result as the server does.
type serviceWorkerRun struct {
	control *io.PipeWriter
	events  chan serviceEvent
	result  chan sandboxResult
	readErr chan error
	done    chan error
	stdout  *syncBuffer
	stops   chan struct{}
	cancel  context.CancelFunc
}

// syncBuffer is a bytes.Buffer safe for a writer and a reader at once.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func runWorker(t *testing.T, ready string, lines ...string) *serviceWorkerRun {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	controlR, controlW := io.Pipe()
	outR, outW := io.Pipe()
	r := &serviceWorkerRun{
		control: controlW, events: make(chan serviceEvent, 16), result: make(chan sandboxResult, 1),
		readErr: make(chan error, 1), done: make(chan error, 1), stdout: &syncBuffer{}, stops: make(chan struct{}, 4),
		cancel: cancel,
	}
	job := sandboxJob{Kind: jobShell, Task: "dev", Quiet: true, Service: &serviceJob{Ready: ready}}
	for _, l := range lines {
		job.Lines = append(job.Lines, shell.Line{Text: l})
	}
	go func() {
		// The stop of a test asks the test server to end, where the worker
		// signals its process group.
		stop := func() {
			r.stops <- struct{}{}
			client := &http.Client{Timeout: 2 * time.Second}
			if resp, err := client.Get(strings.TrimSuffix(ready, "/health") + "/exit"); err == nil {
				_ = resp.Body.Close()
			}
		}
		r.done <- runServiceJob(ctx, testChecks, job, controlR, outW, stop, strings.NewReader(""), r.stdout, io.Discard)
		_ = outW.Close()
	}()
	go func() {
		res, err := readServiceEvents(outR, func(ev serviceEvent) { r.events <- ev })
		r.result <- res
		r.readErr <- err
	}()
	t.Cleanup(func() { _ = controlW.Close() })
	return r
}

func (r *serviceWorkerRun) event(t *testing.T) serviceEvent {
	t.Helper()
	select {
	case ev := <-r.events:
		return ev
	case <-time.After(10 * time.Second):
		t.Fatal("no event")
	}
	return serviceEvent{}
}

func (r *serviceWorkerRun) end(t *testing.T) sandboxResult {
	t.Helper()
	select {
	case err := <-r.done:
		if err != nil {
			t.Fatalf("runServiceJob: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the worker did not end")
	}
	if err := <-r.readErr; err != nil {
		t.Fatalf("readServiceEvents: %v", err)
	}
	return <-r.result
}

// Spec 064 FR-014: an address that answers before the launch is reported,
// and the body never runs.
func TestRunServiceJobInUse(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	r := runWorker(t, "http://"+l.Addr().String()+"/health", "echo ran")
	if ev := r.event(t); ev.Event != eventInUse {
		t.Errorf("event = %+v, want in-use", ev)
	}
	if res := r.end(t); res != (sandboxResult{}) {
		t.Errorf("result = %+v", res)
	}
	if got := r.stdout.String(); got != "" {
		t.Errorf("the body ran: %q", got)
	}
}

// Spec 064 R7: ready once a check passes while the body runs, then a check
// per command, and a stop ends the body.
func TestRunServiceJobReadyCheckStop(t *testing.T) {
	port := freePort(t)
	r := runWorker(t, "http://127.0.0.1:"+port+"/health", testServerCmd(t, port, "-delay", "100ms"))
	ev := r.event(t)
	if ev.Event != eventReady || ev.Ms < 100 {
		t.Errorf("event = %+v, want ready after the delay", ev)
	}
	if _, err := io.WriteString(r.control, controlCheck); err != nil {
		t.Fatal(err)
	}
	if ev := r.event(t); ev.Event != eventCheck || ev.Status != 200 || ev.Error != "" {
		t.Errorf("check = %+v", ev)
	}
	if _, err := io.WriteString(r.control, controlStop); err != nil {
		t.Fatal(err)
	}
	r.end(t)
	if len(r.stops) != 1 {
		t.Errorf("%d stops, want 1", len(r.stops))
	}
}

// The end of the worker's context leaves the body running: outside the
// sandbox the worker's own stop signal ends that context, and the body must
// keep its grace period.
func TestRunServiceJobBodyOutlivesContext(t *testing.T) {
	port := freePort(t)
	ready := "http://127.0.0.1:" + port + "/health"
	r := runWorker(t, ready, testServerCmd(t, port))
	if ev := r.event(t); ev.Event != eventReady {
		t.Fatalf("event = %+v", ev)
	}
	r.cancel()
	time.Sleep(300 * time.Millisecond)
	select {
	case err := <-r.done:
		t.Fatalf("the worker ended with its context: %v", err)
	default:
	}
	if res := checkReady(context.Background(), testChecks, ready); !res.Passed() {
		t.Errorf("check after the context ended = %+v, want the body still serving", res)
	}
	if _, err := io.WriteString(r.control, controlStop); err != nil {
		t.Fatal(err)
	}
	r.end(t)
}

// The end of the control channel is a stop.
func TestRunServiceJobControlEnds(t *testing.T) {
	port := freePort(t)
	r := runWorker(t, "http://127.0.0.1:"+port+"/health", testServerCmd(t, port))
	if ev := r.event(t); ev.Event != eventReady {
		t.Fatalf("event = %+v", ev)
	}
	_ = r.control.Close()
	r.end(t)
	if len(r.stops) != 1 {
		t.Errorf("%d stops, want 1", len(r.stops))
	}
}

// A body that ends before it is ready gives its result and no ready event.
func TestRunServiceJobBodyEnds(t *testing.T) {
	r := runWorker(t, "http://127.0.0.1:"+freePort(t)+"/health", "echo bye", "exit 3")
	res := r.end(t)
	if res.Code != 3 {
		t.Errorf("result = %+v, want code 3", res)
	}
	select {
	case ev := <-r.events:
		t.Errorf("event %+v from a body that never answered", ev)
	default:
	}
	if got := r.stdout.String(); got != "bye\n" {
		t.Errorf("stdout = %q", got)
	}
}

func TestReadServiceEvents(t *testing.T) {
	long := `{"event":"check","error":"` + strings.Repeat("x", maxEventLine) + `"}` + "\n"
	for _, tc := range []struct {
		name, input string
		events      int
		code        int
		err         bool
	}{
		{"events then a result", `{"event":"ready","ms":12}` + "\n" + `{"event":"check","status":500}` + "\n" + `{"event":"check","error":"refused"}` + "\n" + `{"span":{},"code":2}` + "\n", 3, 2, false},
		{"in use", `{"event":"in-use"}` + "\n" + `{"span":{}}` + "\n", 1, 0, false},
		{"an event past 1 KiB", long + `{"span":{}}` + "\n", 0, 0, true},
		{"an unknown event", `{"event":"dance"}` + "\n", 0, 0, true},
		{"an unknown field", `{"event":"ready","x":1}` + "\n", 0, 0, true},
		{"a malformed line", "{\"event\":\n", 0, 0, true},
		{"a malformed result", "nope\n", 0, 0, true},
		{"after the result", `{"span":{}}` + "\nmore", 0, 0, true},
		{"no result", `{"event":"ready","ms":1}` + "\n", 1, 0, true},
		{"nothing", "", 0, 0, true},
	} {
		var n int
		res, err := readServiceEvents(strings.NewReader(tc.input), func(serviceEvent) { n++ })
		if (err != nil) != tc.err || n != tc.events || res.Code != tc.code {
			t.Errorf("%s: %d events, result %+v, error %v", tc.name, n, res, err)
		}
		if err != nil && !errors.Is(err, errEvent) {
			t.Errorf("%s: error %v, want errEvent", tc.name, err)
		}
	}
}

// Every event fits the bound the server reads, whatever its error holds.
func TestWriteEventBound(t *testing.T) {
	for _, text := range []string{
		"",
		"connection refused",
		strings.Repeat(`\"`, 600),
		strings.Repeat("\x01", 900),
		strings.Repeat("é<>&", 300),
	} {
		var buf bytes.Buffer
		if err := writeEvent(&buf, serviceEvent{Event: eventCheck, Error: text}); err != nil {
			t.Fatal(err)
		}
		if buf.Len() > maxEventLine || !strings.HasSuffix(buf.String(), "\n") {
			t.Errorf("event of %d bytes for an error of %d", buf.Len(), len(text))
		}
		var n int
		if _, err := readServiceEvents(io.MultiReader(&buf, strings.NewReader(`{"span":{}}`+"\n")), func(serviceEvent) { n++ }); err != nil || n != 1 {
			t.Errorf("the event of an error of %d bytes did not read back: %v", len(text), err)
		}
	}
	if err := writeEvent(failingWriter{}, serviceEvent{Event: eventReady}); err == nil {
		t.Error("a write error was dropped")
	}
}

func TestReadControl(t *testing.T) {
	collect := func(input string) []string {
		commands := make(chan string)
		go readControl(strings.NewReader(input), commands, make(chan struct{}))
		var got []string
		for c := range commands {
			got = append(got, c)
		}
		return got
	}
	if got := collect("check\nstop\ncheck\n"); !reflect.DeepEqual(got, []string{controlCheck, controlStop, controlCheck}) {
		t.Errorf("commands = %q", got)
	}
	if got := collect("check\ndance\ncheck\n"); !reflect.DeepEqual(got, []string{controlCheck}) {
		t.Errorf("an unknown message did not end the channel: %q", got)
	}
	if got := collect("check"); got != nil {
		t.Errorf("a partial message was passed on: %q", got)
	}

	// quit ends a reader no one takes commands from.
	commands, quit := make(chan string), make(chan struct{})
	done := make(chan struct{})
	go func() {
		readControl(strings.NewReader("check\n"), commands, quit)
		close(done)
	}()
	close(quit)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("readControl did not return on quit")
	}
}

func TestStrictDecode(t *testing.T) {
	var ev serviceEvent
	if err := strictDecode([]byte(`{"event":"ready","ms":3}`), &ev); err != nil || ev.Ms != 3 {
		t.Errorf("decode = %+v, %v", ev, err)
	}
	for _, bad := range []string{`{"event":"ready","x":1}`, `{"event":"ready"} {}`, `{`} {
		if err := strictDecode([]byte(bad), &ev); err == nil {
			t.Errorf("strictDecode(%s) accepted it", bad)
		}
	}
}

func TestCheckOf(t *testing.T) {
	got := checkOf(serviceEvent{Event: eventCheck, Status: 503, Error: ""})
	if got != (mcpserver.CheckResult{Status: 503}) {
		t.Errorf("checkOf = %+v", got)
	}
}
