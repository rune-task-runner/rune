package integration

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Spec 064: a service task over MCP, through the built binary, on a copy of
// the dev-server example.

// serviceTimeout bounds a wait for a service: its start compiles the
// example's server with go run.
const serviceTimeout = 60 * time.Second

// devServer copies the dev-server example into a new directory, with a free
// port in place of 3000.
func devServer(t *testing.T) (dir, port string) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the dev-server example runs its server with go run; go is not installed")
	}
	root, err := moduleRoot()
	if err != nil {
		t.Fatal(err)
	}
	port = freePort(t, "127.0.0.1")
	dir = t.TempDir()
	for _, name := range []string{"Runefile", "server.go"} {
		data, err := os.ReadFile(filepath.Join(root, "docs", "examples", "dev-server", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(strings.ReplaceAll(string(data), "3000", port)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, port
}

// stdioService starts `rune mcp` in dir and connects to it.
func stdioService(t *testing.T, dir string) *mcp.ClientSession {
	t.Helper()
	cmd := exec.Command(runeBin, "mcp", "--color=never")
	cmd.Dir = dir
	stderr := &syncBuffer{}
	cmd.Stderr = stderr
	client := mcp.NewClient(&mcp.Implementation{Name: "it", Version: "v1"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.CommandTransport{Command: cmd, TerminateDuration: serviceTimeout}, nil)
	if err != nil {
		t.Fatalf("connecting over stdio: %v\nstderr:\n%s", err, stderr.String())
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// serviceCall calls tool with a deadline long enough for a start.
func serviceCall(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), serviceTimeout)
	defer cancel()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("calling %s: %v", tool, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

func wantServiceText(t *testing.T, got string, isError bool, prefix string) {
	t.Helper()
	if isError || !strings.HasPrefix(got, prefix) {
		t.Fatalf("result = %q (isError %v), want the prefix %q", got, isError, prefix)
	}
}

// getPage asks the example server for a page.
func getPage(t *testing.T, port, path string) {
	t.Helper()
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + path)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d", path, resp.StatusCode)
	}
}

// waitPortClosed waits until nothing answers on port: every process of the
// service ended.
func waitPortClosed(t *testing.T, port string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		c, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 200*time.Millisecond)
		if err != nil {
			return
		}
		_ = c.Close()
		if time.Now().After(deadline) {
			t.Fatalf("the service still answers on port %s", port)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// Spec 064 US1, SC-001: over stdio, start returns once the server is ready,
// the server answers later requests, logs show them, and stop ends it.
func TestServiceMCP_Stdio(t *testing.T) {
	dir, port := devServer(t)
	cs := stdioService(t, dir)
	list, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range list.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if want := []string{"dev__logs", "dev__start", "dev__status", "dev__stop"}; !slices.Equal(names, want) {
		t.Fatalf("tools = %v, want %v", names, want)
	}

	got, isErr := serviceCall(t, cs, "dev__start", nil)
	wantServiceText(t, got, isErr, "dev: ready at http://localhost:"+port+"/health after ")
	for i := range 20 {
		getPage(t, port, fmt.Sprintf("/page%d", i))
	}
	got, isErr = serviceCall(t, cs, "dev__logs", map[string]any{"lines": 20})
	wantServiceText(t, got, isErr, "dev: instance ")
	if !strings.Contains(got, "GET /page0\n") || !strings.Contains(got, "GET /page19") {
		t.Errorf("logs = %q, want the request lines", got)
	}
	got, isErr = serviceCall(t, cs, "dev__status", nil)
	wantServiceText(t, got, isErr, "dev: ready, checked ")
	got, isErr = serviceCall(t, cs, "dev__stop", nil)
	wantServiceText(t, got, isErr, "dev: stopped at ")
	waitPortClosed(t, port)
	got, isErr = serviceCall(t, cs, "dev__stop", nil)
	wantServiceText(t, got, isErr, "dev: nothing to stop: stopped at ")
}

// Spec 064 R15: when the input of `rune mcp` closes, its services stop.
func TestServiceMCP_StdioEndStops(t *testing.T) {
	dir, port := devServer(t)
	cs := stdioService(t, dir)
	got, isErr := serviceCall(t, cs, "dev__start", nil)
	wantServiceText(t, got, isErr, "dev: ready at ")
	if err := cs.Close(); err != nil {
		t.Errorf("closing the session: %v", err)
	}
	waitPortClosed(t, port)
}

// httpService starts `rune serve --http` in dir. stop asks it to end as an
// interrupt does.
func httpService(t *testing.T, dir string) (addr string, stderr *syncBuffer, stop func()) {
	t.Helper()
	addr = net.JoinHostPort("127.0.0.1", freePort(t, "127.0.0.1"))
	cmd := exec.Command(runeBin, "serve", "--color=never", "--http", "--addr", addr, "--token-file", writeToken(t, t.TempDir()))
	cmd.Dir = dir
	stderr = &syncBuffer{}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	stop = func() {
		if runtime.GOOS == "windows" {
			_ = cmd.Process.Kill()
		} else {
			_ = cmd.Process.Signal(os.Interrupt)
		}
		select {
		case <-done:
		case <-time.After(serviceTimeout):
			_ = cmd.Process.Kill()
			t.Errorf("rune serve did not end\nstderr:\n%s", stderr.String())
		}
	}
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
			<-done
		}
		http.DefaultTransport.(*http.Transport).CloseIdleConnections()
	})
	waitForText(t, stderr, "rune MCP server on http://", 1)
	return addr, stderr, stop
}

// Spec 064 US4: over HTTP a session sees and stops only its own service,
// and the end of the session stops it.
func TestServiceMCP_HTTPSessions(t *testing.T) {
	dir, port := devServer(t)
	addr, stderr, _ := httpService(t, dir)
	a := connectHTTP(t, context.Background(), addr, stderr)
	b := connectHTTP(t, context.Background(), addr, stderr)
	defer func() { _ = b.Close() }()

	got, isErr := serviceCall(t, a, "dev__start", nil)
	wantServiceText(t, got, isErr, "dev: ready at ")
	if got, _ := serviceCall(t, b, "dev__status", nil); got != "dev: no instance in this session" {
		t.Errorf("other session status = %q", got)
	}
	if got, _ := serviceCall(t, b, "dev__stop", nil); got != "dev: nothing to stop: no instance in this session" {
		t.Errorf("other session stop = %q", got)
	}
	// B's own start finds A's server on the address, and starts nothing.
	got, isErr = serviceCall(t, b, "dev__start", nil)
	if want := "dev: failed: the address localhost:" + port + " is already in use; nothing was started"; !isErr || got != want {
		t.Errorf("other session start = %q, want %q", got, want)
	}
	getPage(t, port, "/still-here")
	got, isErr = serviceCall(t, a, "dev__status", nil)
	wantServiceText(t, got, isErr, "dev: ready, checked ")

	// Closing the session sends DELETE: its services stop.
	if err := a.Close(); err != nil {
		t.Errorf("closing the session: %v", err)
	}
	waitPortClosed(t, port)
}

// Spec 064 R15: the end of `rune serve` stops every service.
func TestServiceMCP_HTTPShutdownStops(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("an interrupt cannot be sent to another process on Windows")
	}
	dir, port := devServer(t)
	addr, stderr, stop := httpService(t, dir)
	cs := connectHTTP(t, context.Background(), addr, stderr)
	defer func() { _ = cs.Close() }()
	got, isErr := serviceCall(t, cs, "dev__start", nil)
	wantServiceText(t, got, isErr, "dev: ready at ")
	stop()
	waitPortClosed(t, port)
}

// failuresRunefile has a service of the example's server that is never
// ready within its deadline, one that exits at once, and one whose address
// the test holds.
const failuresRunefile = `[service(ready="http://localhost:PORT/health", timeout="15s")]
[network]
dev delay="1h":
    go run ./server.go -addr 127.0.0.1:PORT -delay {{quote(delay)}}

[service(ready="http://localhost:PORT/health")]
early:
    @echo boom >&2
    @exit 1

[service(ready="http://localhost:TAKEN/health")]
taken:
    @echo ran > ran.txt
`

// Spec 064 US2: each way a start fails is reported, and leaves no process.
func TestServiceMCP_Failures(t *testing.T) {
	dir, port := devServer(t)
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = held.Close() }()
	_, taken, _ := net.SplitHostPort(held.Addr().String())
	src := strings.NewReplacer("PORT", port, "TAKEN", taken).Replace(failuresRunefile)
	if err := os.WriteFile(filepath.Join(dir, "Runefile"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cs := stdioService(t, dir)

	got, isErr := serviceCall(t, cs, "early__start", nil)
	if !isErr || !instanceText(got, "early: failed: the service exited with status 1 before it was ready", "\nboom") {
		t.Errorf("early = %q (isError %v)", got, isErr)
	}
	got, isErr = serviceCall(t, cs, "taken__start", nil)
	if want := "taken: failed: the address localhost:" + taken + " is already in use; nothing was started"; !isErr || got != want {
		t.Errorf("taken = %q, want %q", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran.txt")); err == nil {
		t.Error("the body of taken ran")
	}
	got, isErr = serviceCall(t, cs, "dev__start", nil)
	if !isErr || !instanceText(got, "dev: failed: http://localhost:"+port+"/health did not answer within 15s", "\nlistening on 127.0.0.1:"+port) {
		t.Errorf("dev = %q (isError %v)", got, isErr)
	}
	waitPortClosed(t, port)

	// A cancelled start ends what it started.
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(3*time.Second, cancel)
	if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "dev__start"}); err == nil {
		t.Fatal("a cancelled start returned no error")
	}
	deadline := time.Now().Add(serviceTimeout)
	for {
		got, _ = serviceCall(t, cs, "dev__status", nil)
		if strings.HasPrefix(got, "dev: failed: the start was cancelled") || time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !instanceText(got, "dev: failed: the start was cancelled; every process of the service has ended", "") {
		t.Errorf("status after a cancelled start = %q", got)
	}
	waitPortClosed(t, port)
}

// instanceText reports whether text is prefix, an instance id in
// parentheses, then suffix.
func instanceText(text, prefix, suffix string) bool {
	rest, ok := strings.CutPrefix(text, prefix+" (instance ")
	if !ok || len(rest) < 17 || rest[16] != ')' {
		return false
	}
	return rest[17:] == suffix
}

// Spec 064 SC-006: twenty starts at once on one HTTP session launch one
// server, and all report it.
func TestServiceMCP_ParallelStarts(t *testing.T) {
	dir, _ := devServer(t)
	addr, stderr, _ := httpService(t, dir)
	cs := connectHTTP(t, context.Background(), addr, stderr)
	defer func() { _ = cs.Close() }()
	const n = 20
	texts := make(chan string, n)
	for range n {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), serviceTimeout)
			defer cancel()
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "dev__start"})
			if err != nil || res.IsError || len(res.Content) == 0 {
				texts <- fmt.Sprintf("error: %v %+v", err, res)
				return
			}
			texts <- res.Content[0].(*mcp.TextContent).Text
		}()
	}
	ids := map[string]bool{}
	for range n {
		text := <-texts
		_, rest, ok := strings.Cut(text, "(instance ")
		if !ok {
			t.Fatalf("start = %q", text)
		}
		ids[rest] = true
	}
	if len(ids) != 1 {
		t.Errorf("instances = %v, want one", ids)
	}
	logs, _ := serviceCall(t, cs, "dev__logs", nil)
	if c := strings.Count(logs, "listening on"); c != 1 {
		t.Errorf("the server started %d times:\n%s", c, logs)
	}
}
