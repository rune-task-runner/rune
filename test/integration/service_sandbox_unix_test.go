//go:build unix

package integration

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Spec 064 US5: a service runs in the sandbox as a call's body does. These
// tests need bubblewrap, and run in the test-sandbox service.

// serviceSandboxRunefile has a service without the network, one with it,
// and a plain task.
const serviceSandboxRunefile = `[service(ready="http://127.0.0.1:%[1]s/health")]
offline:
    -@./probe connect %[3]s
    -@./probe write %[4]s/escaped
    @./probe daemon heartbeat.txt
    @./probe serve 127.0.0.1:%[1]s

[service(ready="http://127.0.0.1:%[2]s/health")]
[network]
online:
    @./probe serve 127.0.0.1:%[2]s

plain:
    -@./probe write %[4]s/plain
    @./probe write inside.txt
`

// serviceSandbox makes the project. heldPort is a port the test listens on
// in the host's loopback; offline serves on the same port in its own.
func serviceSandbox(t *testing.T) (f *sandboxFixture, heldPort, onlinePort string) {
	t.Helper()
	requireSandbox(t)
	held, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = held.Close() })
	_, heldPort, _ = net.SplitHostPort(held.Addr().String())
	onlinePort = freePort(t, "127.0.0.1")
	f = sandboxProject(t, "")
	f.write(t, "Runefile", fmt.Sprintf(serviceSandboxRunefile, heldPort, onlinePort, f.tcp, f.outside))
	return f, heldPort, onlinePort
}

// heartbeatStopped reports whether the daemon's file stopped changing.
func heartbeatStopped(path string) bool {
	before, _ := os.ReadFile(path)
	time.Sleep(400 * time.Millisecond)
	after, _ := os.ReadFile(path)
	return string(before) == string(after)
}

func waitHeartbeat(t *testing.T, path string, stopped bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for heartbeatStopped(path) != stopped {
		if time.Now().After(deadline) {
			t.Fatalf("heartbeat stopped = %v, want %v", !stopped, stopped)
		}
	}
}

// A service without [network] is ready on its own loopback, even with the
// host's port taken, reaches nothing of the host, writes only in the
// project, and leaves nothing behind when it stops, a detached daemon
// included. A call at the same time keeps its own sandbox.
func TestServiceSandbox_Offline(t *testing.T) {
	f, held, _ := serviceSandbox(t)
	cs, stderr, _ := f.server(t, nil)
	got, isErr := serviceCall(t, cs, "offline__start", nil)
	if isErr || !strings.HasPrefix(got, "offline: ready at http://127.0.0.1:"+held+"/health") {
		t.Fatalf("start = %q (isError %v)\nstderr:\n%s", got, isErr, stderr.String())
	}
	heartbeat := filepath.Join(f.dir, "heartbeat.txt")
	waitHeartbeat(t, heartbeat, false)
	if _, err := os.Stat(filepath.Join(f.dir, ".rune", "services")); err == nil {
		t.Error("a service in the sandbox left a record")
	}

	logs, _ := serviceCall(t, cs, "offline__logs", nil)
	if !strings.Contains(logs, "serving 127.0.0.1:"+held) {
		t.Errorf("logs = %q", logs)
	}
	if f.tcpCount.Load() != 0 {
		t.Error("the service reached a listener on the host's loopback")
	}
	if _, err := os.Stat(filepath.Join(f.outside, "escaped")); err == nil {
		t.Error("the service wrote outside the project")
	}
	status, _ := serviceCall(t, cs, "offline__status", nil)
	if !strings.HasPrefix(status, "offline: ready, checked ") {
		t.Errorf("status = %q", status)
	}

	res := callTask(t, cs, "plain", nil)
	if _, err := os.Stat(filepath.Join(f.dir, "inside.txt")); err != nil || res.exit != 0 {
		t.Errorf("the plain call: %+v, %v", res, err)
	}
	if _, err := os.Stat(filepath.Join(f.outside, "plain")); err == nil {
		t.Error("the plain call wrote outside the project")
	}

	stop, _ := serviceCall(t, cs, "offline__stop", nil)
	if !strings.HasPrefix(stop, "offline: stopped at ") {
		t.Errorf("stop = %q", stop)
	}
	waitHeartbeat(t, heartbeat, true)
}

// A service with [network] is reachable from the host, and ends with the
// server even when the server is killed.
func TestServiceSandbox_OnlineAndKilledServer(t *testing.T) {
	f, _, port := serviceSandbox(t)
	cs, stderr, cmd := f.server(t, nil)
	got, isErr := serviceCall(t, cs, "online__start", nil)
	if isErr || !strings.HasPrefix(got, "online: ready at ") {
		t.Fatalf("start = %q (isError %v)\nstderr:\n%s", got, isErr, stderr.String())
	}
	getPage(t, port, "/from-the-host")
	if _, isErr := serviceCall(t, cs, "offline__start", nil); isErr {
		t.Fatal("the offline service did not start")
	}
	waitHeartbeat(t, filepath.Join(f.dir, "heartbeat.txt"), false)

	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_, _ = cmd.Process.Wait()
	waitPortClosed(t, port)
	waitHeartbeat(t, filepath.Join(f.dir, "heartbeat.txt"), true)
}
