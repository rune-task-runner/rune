package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rune-task-runner/rune/internal/ast"
	rt "github.com/rune-task-runner/rune/internal/runtime"
	"github.com/rune-task-runner/rune/mcpserver"
)

// freePort returns a loopback port nothing listens on now.
func freePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	_ = l.Close()
	return port
}

// testServerCmd is the body line that runs this test binary as the test
// HTTP server on port.
func testServerCmd(t *testing.T, port string, flags ...string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return fmt.Sprintf("'%s' %s -addr 127.0.0.1:%s %s", exe, serviceTestServerArg, port, strings.Join(flags, " "))
}

type serviceStart struct {
	proc     *workerProcess
	stdout   *mcpserver.LineBuffer
	stderr   *mcpserver.LineBuffer
	admitted []mcpserver.ServiceIdentity
	took     time.Duration
	err      error
}

// startService starts task on a and stops what it started when the test
// ends.
func startService(t *testing.T, ctx context.Context, a *mcpAdapter, task string, args map[string]string) *serviceStart {
	t.Helper()
	s := &serviceStart{
		stdout: mcpserver.NewLineBuffer(mcpserver.ServiceLogLimit, 0, 1),
		stderr: mcpserver.NewLineBuffer(mcpserver.ServiceLogLimit, 0, 1),
	}
	req := mcpserver.ServiceRequest{
		Task: task, Args: args, Stdout: s.stdout, Stderr: s.stderr,
		Admit: func(id mcpserver.ServiceIdentity) error {
			s.admitted = append(s.admitted, id)
			return nil
		},
	}
	begin := time.Now()
	proc, err := a.StartService(ctx, req)
	s.took, s.err = time.Since(begin), err
	if proc != nil {
		s.proc = proc.(*workerProcess)
		t.Cleanup(func() { _ = s.proc.Stop(mcpserver.StopRequested) })
	}
	return s
}

func serviceAdapterFor(t *testing.T, src string) *mcpAdapter {
	t.Helper()
	a := adapterFor(t, src)
	a.serviceGrace = 300 * time.Millisecond
	return a
}

func get(t *testing.T, url string) int {
	t.Helper()
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// Spec 064 US1, SC-001: a start returns once the service answers, the
// service outlives the start's context, and a stop ends it.
func TestStartServiceReadyAndStop(t *testing.T) {
	port := freePort(t)
	a := serviceAdapterFor(t, fmt.Sprintf("[service(ready=\"http://127.0.0.1:%s/health\", timeout=\"10s\")]\ndev:\n    @%s\n", port, testServerCmd(t, port, "-delay 300ms")))
	ctx, cancel := context.WithCancel(context.Background())
	s := startService(t, ctx, a, "dev", nil)
	if s.err != nil {
		t.Fatalf("start: %v\nstderr: %s", s.err, s.stderr.String())
	}
	if s.took < 300*time.Millisecond || s.took > 300*time.Millisecond+defaultChecks.interval+time.Second {
		t.Errorf("the start took %v", s.took)
	}
	if len(s.admitted) != 1 || s.admitted[0].Definition == "" {
		t.Errorf("admitted %+v", s.admitted)
	}
	cancel()
	for i := range 10 {
		if code := get(t, fmt.Sprintf("http://127.0.0.1:%s/page%d", port, i)); code != http.StatusOK {
			t.Fatalf("request %d: status %d", i, code)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if got, _ := s.stdout.Last(100, mcpserver.DefaultOutputLimit); !strings.Contains(got, "request /page9") {
		t.Errorf("stdout = %q", got)
	}
	select {
	case <-s.proc.Done():
		t.Fatal("the service ended")
	default:
	}
	if err := s.proc.Stop(mcpserver.StopRequested); err != nil {
		t.Fatalf("stop: %v", err)
	}
	select {
	case <-s.proc.Done():
	default:
		t.Fatal("Stop returned before the service ended")
	}
	if _, err := net.DialTimeout("tcp", "127.0.0.1:"+port, time.Second); err == nil {
		t.Error("the server still answers")
	}
	assertTreeGone(t, s.proc)
}

// A body that ignores SIGTERM is killed after the grace period.
func TestStopServiceKillsAfterGrace(t *testing.T) {
	port := freePort(t)
	a := serviceAdapterFor(t, fmt.Sprintf("[service(ready=\"http://127.0.0.1:%s/health\")]\ndev:\n    @%s\n", port, testServerCmd(t, port, "-ignore-term")))
	s := startService(t, context.Background(), a, "dev", nil)
	if s.err != nil {
		t.Fatalf("start: %v", s.err)
	}
	begin := time.Now()
	if err := s.proc.Stop(mcpserver.StopRequested); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if took := time.Since(begin); gracefulStop && took < a.serviceGrace {
		t.Errorf("killed after %v, before the grace period", took)
	}
	assertTreeGone(t, s.proc)
}

// Spec 064 R10: Admit is called once, with the effective arguments, before
// anything runs, and its error is the start's.
func TestStartServiceAdmitRefuses(t *testing.T) {
	dir := t.TempDir()
	a := serviceAdapterFor(t, fmt.Sprintf("[service(ready=\"http://127.0.0.1:1/health\")]\ndev port=\"3000\": mark\n    @echo run\nmark:\n    @touch %s/ran\n", dir))
	refusal := errors.New("refused by the registry")
	var got []mcpserver.ServiceIdentity
	_, err := a.StartService(context.Background(), mcpserver.ServiceRequest{
		Task: "dev", Args: map[string]string{"port": "4000"},
		Stdout: &strings.Builder{}, Stderr: &strings.Builder{},
		Admit: func(id mcpserver.ServiceIdentity) error {
			got = append(got, id)
			return refusal
		},
	})
	if !errors.Is(err, refusal) {
		t.Fatalf("err = %v", err)
	}
	if len(got) != 1 || len(got[0].Args) != 1 || got[0].Args[0].Name != "port" || got[0].Args[0].Values[0] != "4000" {
		t.Errorf("identity = %+v", got)
	}
	if _, err := os.Stat(dir + "/ran"); err == nil {
		t.Error("a dependency ran")
	}
}

// Tasks fills Service for a service task only.
func TestTasksServiceInfo(t *testing.T) {
	a := adapterFor(t, "[service(ready=\"http://localhost:3000/\", timeout=\"90s\")]\ndev:\n    @x\nbuild:\n    @y\n")
	for _, info := range a.Tasks() {
		switch info.Name {
		case "dev":
			if info.Service == nil || info.Service.Ready != "http://localhost:3000/" || info.Service.Timeout != 90*time.Second {
				t.Errorf("dev: %+v", info.Service)
			}
		case "build":
			if info.Service != nil {
				t.Errorf("build: %+v", info.Service)
			}
		}
	}
}

func TestStartServiceNotAService(t *testing.T) {
	a := adapterFor(t, "build:\n    @y\n")
	if _, err := a.StartService(context.Background(), mcpserver.ServiceRequest{Task: "build"}); err == nil || !strings.Contains(err.Error(), "not a service") {
		t.Errorf("err = %v", err)
	}
	if _, err := a.StartService(context.Background(), mcpserver.ServiceRequest{Task: "nope"}); err == nil {
		t.Error("an unknown task started")
	}
}

// serviceFile is a Runefile with one service task dev, ready at /health of
// port, with the body lines given.
func serviceFile(port, timeout string, lines ...string) string {
	attr := fmt.Sprintf("[service(ready=\"http://127.0.0.1:%s/health\"", port)
	if timeout != "" {
		attr += fmt.Sprintf(", timeout=%q", timeout)
	}
	body := ""
	for _, l := range lines {
		body += "    @" + l + "\n"
	}
	return attr + ")]\ndev:\n" + body
}

// startErr is the ServiceStartError of a start that failed.
func startErr(t *testing.T, s *serviceStart) *mcpserver.ServiceStartError {
	t.Helper()
	var se *mcpserver.ServiceStartError
	if !errors.As(s.err, &se) {
		t.Fatalf("start = %v, want a ServiceStartError\nstdout: %s\nstderr: %s", s.err, s.stdout.String(), s.stderr.String())
	}
	if s.proc != nil {
		t.Error("a failed start returned its process")
	}
	return se
}

// waitClosed waits until nothing answers on port.
func waitClosed(t *testing.T, port string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 200*time.Millisecond)
		if err != nil {
			return
		}
		_ = c.Close()
		if time.Now().After(deadline) {
			t.Fatalf("something still answers on port %s", port)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Spec 064 US2: a service that never answers fails at its deadline, and
// nothing of it is left.
func TestStartServiceDeadline(t *testing.T) {
	port := freePort(t)
	a := serviceAdapterFor(t, serviceFile(port, "1s", "echo waiting", testServerCmd(t, port, "-delay 1h")))
	s := startService(t, context.Background(), a, "dev", nil)
	se := startErr(t, s)
	want := "http://127.0.0.1:" + port + "/health did not answer within 1s"
	if se.Cause != mcpserver.CauseDeadline || se.Detail != want {
		t.Errorf("error = %+v, want cause deadline and %q", se, want)
	}
	if s.took < time.Second || s.took > time.Second+a.serviceGrace+3*time.Second {
		t.Errorf("the start took %v", s.took)
	}
	if got := s.stdout.String(); got != "waiting\n" {
		t.Errorf("stdout = %q", got)
	}
	waitClosed(t, port)
}

// Spec 064 FR-014: an address in use fails the start, and the body never
// runs.
func TestStartServiceInUse(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	_, port, _ := net.SplitHostPort(l.Addr().String())
	dir := t.TempDir()
	a := serviceAdapterFor(t, serviceFile(port, "", "touch "+dir+"/ran", testServerCmd(t, port)))
	se := startErr(t, startService(t, context.Background(), a, "dev", nil))
	want := "the address 127.0.0.1:" + port + " is already in use; nothing was started"
	if se.Cause != mcpserver.CauseInUse || se.Detail != want || se.ExitCode != nil {
		t.Errorf("error = %+v, want %q", se, want)
	}
	if _, err := os.Stat(dir + "/ran"); err == nil {
		t.Error("the body ran")
	}
}

// Spec 064 US2: a body that exits before it is ready fails at once with its
// status and its output.
func TestStartServiceExitsEarly(t *testing.T) {
	port := freePort(t)
	a := serviceAdapterFor(t, serviceFile(port, "30s", "echo boom >&2", "exit 1"))
	s := startService(t, context.Background(), a, "dev", nil)
	se := startErr(t, s)
	if se.Cause != mcpserver.CauseExited || se.ExitCode == nil || *se.ExitCode != 1 || se.Detail != "the service exited with status 1 before it was ready" {
		t.Errorf("error = %+v", se)
	}
	if s.took > 5*time.Second {
		t.Errorf("the start took %v, not at once", s.took)
	}
	if got := s.stderr.String(); got != "boom\n" {
		t.Errorf("stderr = %q", got)
	}
}

// A body that leaves a server in the background and ends is not a service
// that started: the start fails and the server is ended with it.
func TestStartServiceBackgroundExit(t *testing.T) {
	port := freePort(t)
	a := serviceAdapterFor(t, serviceFile(port, "10s", testServerCmd(t, port, "-delay 500ms")+" &"))
	se := startErr(t, startService(t, context.Background(), a, "dev", nil))
	if se.Cause != mcpserver.CauseExited || se.ExitCode == nil || *se.ExitCode != 0 {
		t.Errorf("error = %+v", se)
	}
	waitClosed(t, port)
}

// Spec 064 US2: a cancelled start, or one a stop ended, ends what it
// started.
func TestStartServiceCancelled(t *testing.T) {
	for _, tc := range []struct {
		cause  error
		want   string
		detail string
	}{
		{context.Canceled, mcpserver.CauseCancelled, "the start was cancelled; every process of the service has ended"},
		{mcpserver.ErrStopRequested, mcpserver.CauseStopped, "stopped before it was ready"},
	} {
		port := freePort(t)
		a := serviceAdapterFor(t, serviceFile(port, "30s", testServerCmd(t, port, "-delay 1h")))
		ctx, cancel := context.WithCancelCause(context.Background())
		time.AfterFunc(500*time.Millisecond, func() { cancel(tc.cause) })
		s := startService(t, ctx, a, "dev", nil)
		se := startErr(t, s)
		if se.Cause != tc.want || se.Detail != tc.detail {
			t.Errorf("%v: error = %+v", tc.cause, se)
		}
		if s.took > 5*time.Second {
			t.Errorf("%v: the start took %v", tc.cause, s.took)
		}
		waitClosed(t, port)

		// The next start launches anew.
		a = serviceAdapterFor(t, serviceFile(port, "10s", testServerCmd(t, port)))
		if s := startService(t, context.Background(), a, "dev", nil); s.err != nil {
			t.Errorf("%v: a start after it failed: %v", tc.cause, s.err)
		}
	}
}

// Spec 064 US3: a check reports a service that answers with an error, and
// the end of a service is seen with its status.
func TestServiceCheckAndExit(t *testing.T) {
	port := freePort(t)
	a := serviceAdapterFor(t, serviceFile(port, "10s", testServerCmd(t, port)+"; exit 7"))
	s := startService(t, context.Background(), a, "dev", nil)
	if s.err != nil {
		t.Fatalf("start: %v", s.err)
	}
	if got := s.proc.Check(context.Background()); got != (mcpserver.CheckResult{Status: 200}) {
		t.Errorf("check = %+v", got)
	}
	get(t, "http://127.0.0.1:"+port+"/fail")
	if got := s.proc.Check(context.Background()); got.Status != 500 || got.Passed() {
		t.Errorf("check after /fail = %+v", got)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	if resp, err := client.Get("http://127.0.0.1:" + port + "/exit"); err == nil {
		_ = resp.Body.Close()
	}
	select {
	case <-s.proc.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the end of the service was not seen")
	}
	if code := s.proc.Exit(); code == nil || *code != 7 {
		t.Errorf("exit = %v, want 7", code)
	}
	if got := s.proc.Check(context.Background()); got.Error == "" {
		t.Errorf("check of an ended service = %+v", got)
	}
	if err := s.proc.Stop(mcpserver.StopRequested); err != nil {
		t.Errorf("stop of an ended service: %v", err)
	}
}

// maskedAdapter is serviceAdapterFor with the mask set rune mcp derives.
func maskedAdapter(t *testing.T, src string) *mcpAdapter {
	t.Helper()
	a := serviceAdapterFor(t, src)
	a.maskSet = deriveMaskSet(nil, a.tasks, a.settings.Secrets, a.settings.Unmasked)
	return a
}

// Spec 064 FR-018: what a service writes is masked before it is kept, in
// its logs and in the tails of a failed start.
func TestServiceOutputMasked(t *testing.T) {
	const secret = "tok-1234567890abcdef"
	port := freePort(t)
	src := "[env(\"DEMO_API_TOKEN\", \"" + secret + "\")]\n" + serviceFile(port, "10s", "echo token $DEMO_API_TOKEN", testServerCmd(t, port, "-say $DEMO_API_TOKEN"))
	a := maskedAdapter(t, src)
	s := startService(t, context.Background(), a, "dev", nil)
	if s.err != nil {
		t.Fatalf("start: %v", s.err)
	}
	out, err := s.stdout.String(), s.stderr.String()
	if strings.Contains(out+err, secret) || out != "token ***\n" || err != "***\n" {
		t.Errorf("stdout = %q, stderr = %q", out, err)
	}

	failing := maskedAdapter(t, "[env(\"DEMO_API_TOKEN\", \""+secret+"\")]\n"+serviceFile(freePort(t), "10s", "echo $DEMO_API_TOKEN >&2", "exit 3"))
	f := startService(t, context.Background(), failing, "dev", nil)
	_ = startErr(t, f)
	if got := f.stderr.String(); got != "***\n" {
		t.Errorf("failed start stderr = %q", got)
	}
}

// Spec 064 FR-017: the buffers of a service hold at most their limit,
// whatever it writes, and a line cut at its start says so.
func TestServiceLogsBounded(t *testing.T) {
	port := freePort(t)
	const spew, long = 64 << 20, 16 << 20
	a := serviceAdapterFor(t, serviceFile(port, "30s", testServerCmd(t, port, fmt.Sprintf("-spew %d -long %d", spew, long))))
	s := startService(t, context.Background(), a, "dev", nil)
	if s.err != nil {
		t.Fatalf("start: %v", s.err)
	}
	text, report := s.stdout.Last(mcpserver.MaxLogLines, 1<<30)
	if report.Bytes != spew+long+1 {
		t.Errorf("bytes written = %d, want %d", report.Bytes, spew+long+1)
	}
	if len(text) > mcpserver.ServiceLogLimit || !report.Cut || strings.Contains(text, "x") {
		t.Errorf("held %d bytes, cut %v, report %+v", len(text), report.Cut, report)
	}
	limited, report := s.stdout.Last(mcpserver.MaxLogLines, mcpserver.DefaultOutputLimit)
	if len(limited) > mcpserver.DefaultOutputLimit || report.KeptBytes != int64(len(limited)) {
		t.Errorf("a result of %d bytes over the output limit, report %+v", len(limited), report)
	}
}

// Spec 064 US5: [agent-allow] refuses a value before anything is admitted
// or run, as it refuses a call.
func TestStartServiceAgentAllow(t *testing.T) {
	port := freePort(t)
	a := serviceAdapterFor(t, "[agent-allow(port=\"3000\")]\n"+strings.Replace(serviceFile(port, "", testServerCmd(t, port)), "dev:", "dev port=\"3000\":", 1))
	s := startService(t, context.Background(), a, "dev", map[string]string{"port": "4000"})
	if s.err == nil || !strings.Contains(s.err.Error(), "4000") || len(s.admitted) != 0 {
		t.Errorf("start = %v, %d admissions", s.err, len(s.admitted))
	}
	if _, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 200*time.Millisecond); err == nil {
		t.Error("the service was launched")
	}
}

// Spec 064 FR-010: the dependencies of a service run to completion before
// it launches; one that fails launches nothing.
func TestStartServiceDependencies(t *testing.T) {
	dir := t.TempDir()
	port := freePort(t)
	src := strings.Replace(serviceFile(port, "10s", testServerCmd(t, port)), "dev:", "dev: prepare", 1) +
		"prepare:\n    @echo prepared > " + dir + "/prepared\n"
	s := startService(t, context.Background(), serviceAdapterFor(t, src), "dev", nil)
	if s.err != nil {
		t.Fatalf("start: %v", s.err)
	}
	if _, err := os.Stat(dir + "/prepared"); err != nil {
		t.Errorf("the dependency did not run: %v", err)
	}

	other := freePort(t)
	failing := strings.Replace(serviceFile(other, "10s", testServerCmd(t, other)), "dev:", "dev: prepare", 1) +
		"prepare:\n    @echo broken >&2\n    @exit 4\n"
	f := startService(t, context.Background(), serviceAdapterFor(t, failing), "dev", nil)
	var se *mcpserver.ServiceStartError
	if f.err == nil || errors.As(f.err, &se) || f.proc != nil {
		t.Fatalf("start with a failing dependency = %v, want a plain error", f.err)
	}
	if !strings.Contains(f.err.Error(), "prepare") || f.stderr.String() != "broken\n" {
		t.Errorf("error = %v, stderr = %q", f.err, f.stderr.String())
	}
	if _, err := net.DialTimeout("tcp", "127.0.0.1:"+other, 200*time.Millisecond); err == nil {
		t.Error("the service was launched")
	}
}

// Each way a worker can end before the service was ready has its cause.
func TestWorkerFailure(t *testing.T) {
	missing := sandboxResult{Kind: resultMissingInterpreter, Name: "python3", Message: "not found"}
	for _, tc := range []struct {
		name string
		p    *workerProcess
		want string
		exit *int
	}{
		{"never started", &workerProcess{}, mcpserver.CauseWorker, nil},
		{"no result", &workerProcess{started: true}, mcpserver.CauseWorker, nil},
		{"no exit status", &workerProcess{started: true, result: &missing}, mcpserver.CauseExited, nil},
		{"exit status", &workerProcess{started: true, result: &sandboxResult{Kind: resultExec, Code: 4}}, mcpserver.CauseExited, new(4)},
	} {
		var se *mcpserver.ServiceStartError
		if !errors.As(tc.p.failure(context.Background()), &se) || se.Cause != tc.want || (se.ExitCode == nil) != (tc.exit == nil) || tc.exit != nil && *se.ExitCode != *tc.exit {
			t.Errorf("%s: failure = %+v", tc.name, se)
		}
	}
	if got := (&workerProcess{}).Exit(); got != nil {
		t.Errorf("Exit of a worker without a result = %v", *got)
	}
}

func TestHostPort(t *testing.T) {
	for in, want := range map[string]string{
		"http://localhost:3000/health": "localhost:3000",
		"http://127.0.0.1/":            "127.0.0.1:80",
		"http://[::1]:8080/x":          "[::1]:8080",
		"::not a url":                  "::not a url",
	} {
		if got := hostPort(in); got != want {
			t.Errorf("hostPort(%q) = %q, want %q", in, got, want)
		}
	}
}

// nopCloser takes every write, as a worker's control channel does.
type nopCloser struct{ io.Writer }

func (nopCloser) Close() error { return nil }

// A check gives up when its context ends, drops an answer that came after
// an earlier check gave up, and sees the end of the worker.
func TestWorkerCheckEnds(t *testing.T) {
	p := &workerProcess{control: nopCloser{io.Discard}, done: make(chan struct{}), checks: make(chan mcpserver.CheckResult, 1)}
	p.checks <- mcpserver.CheckResult{Status: 500}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got := p.Check(ctx); got.Error != context.Canceled.Error() {
		t.Errorf("check with an ended context = %+v", got)
	}
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(p.done)
	}()
	if got := p.Check(context.Background()); got.Error != "the service has ended" {
		t.Errorf("check while the worker ends = %+v", got)
	}
}

// Without a tree of its own, a stop kills the worker's process: in the
// sandbox, bubblewrap, whose end ends the namespace.
func TestWorkerKillWithoutTree(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, serviceTestServerArg, "-addr", "127.0.0.1:0")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	(&workerProcess{cmd: cmd}).kill()
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the worker was not killed")
	}
}

// A service task that the host's OS does not have is refused before it is
// bound, as its call would be.
func TestStartServiceUnavailable(t *testing.T) {
	a := serviceAdapterFor(t, "[windows]\n"+serviceFile(freePort(t), "10s", "exit 0"))
	a.goos = "plan9"
	s := startService(t, context.Background(), a, "dev", nil)
	if s.err == nil || s.proc != nil || len(s.admitted) != 0 {
		t.Fatalf("start = %v, admitted %v", s.err, s.admitted)
	}
	if _, err := a.StartService(context.Background(), mcpserver.ServiceRequest{Task: "nope"}); err == nil {
		t.Error("an unknown task started")
	}
}

// A start that failed says why in words masked like its output: the error
// of the body can quote what the Runefile holds.
func TestServiceStartErrorMasked(t *testing.T) {
	const secret = "nosuchinterp-tok-1234567890abcdef"
	src := "[env(\"DEMO_API_TOKEN\", \"" + secret + "\")]\n[script(\"" + secret + "\")]\n" + serviceFile(freePort(t), "10s", "x")
	s := startService(t, context.Background(), maskedAdapter(t, src), "dev", nil)
	se := startErr(t, s)
	if se.Cause != mcpserver.CauseExited || strings.Contains(se.Detail, secret) || !strings.Contains(se.Detail, "***") {
		t.Errorf("start error = %+v, want the cause exited and the secret masked", se)
	}
}

// Review finding: a worker that cannot start is a failed start, also on an
// engine with no mask, which masks nothing instead of panicking.
func TestLaunchServiceWorkerNotStarted(t *testing.T) {
	ended := false
	task := &ast.Task{Name: "dev"}
	e := &engine{ctx: context.Background(), service: &serviceLaunch{
		task: task, spec: &ast.ServiceSpec{Ready: "http://127.0.0.1:1/", Timeout: time.Second},
		grace: time.Second, exe: filepath.Join(t.TempDir(), "no-such-worker"), ended: func() { ended = true },
	}}
	err := e.launchService(task, rt.Selection{Kind: rt.KindShell}, nil, t.TempDir(), nil, io.Discard, io.Discard)
	var se *mcpserver.ServiceStartError
	if !errors.As(err, &se) || se.Cause != mcpserver.CauseWorker || se.Detail == "" {
		t.Fatalf("launch = %v, want a worker start error", err)
	}
	if !ended || !e.service.launched() {
		t.Errorf("ended %v, launched %v: the failed launch was not reported", ended, e.service.launched())
	}
}

// Review finding: a stop judges the processes, not the receipt their end
// writes. Processes that ended while that still runs are not a stop that
// failed, and the stop returns once it has run.
func TestWorkerStopWaitsForTheEnd(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	p := &workerProcess{
		cmd: cmd, control: nopCloser{io.Discard}, grace: 10 * time.Millisecond, killWait: 20 * time.Millisecond,
		gone: make(chan struct{}), done: make(chan struct{}),
	}
	close(p.gone)
	go func() {
		time.Sleep(200 * time.Millisecond)
		close(p.done)
	}()
	begin := time.Now()
	if err := p.Stop(mcpserver.StopRequested); err != nil {
		t.Fatalf("stop = %v", err)
	}
	if took := time.Since(begin); took < 150*time.Millisecond {
		t.Errorf("the stop returned after %v, before the end of the service had run", took)
	}

	stuck := &workerProcess{cmd: cmd, control: nopCloser{io.Discard}, grace: 10 * time.Millisecond, killWait: 20 * time.Millisecond, gone: make(chan struct{}), done: make(chan struct{})}
	if err := stuck.Stop(mcpserver.StopRequested); err == nil {
		t.Error("a stop of processes that never ended succeeded")
	}
}
