package cli

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

var testChecks = checkConfig{interval: 20 * time.Millisecond, limit: 300 * time.Millisecond, readLimit: 4 << 10, inUse: time.Second}

func statusServer(t *testing.T, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }))
	t.Cleanup(srv.Close)
	return srv
}

// Spec 064 R6: statuses from 200 to 399 pass; others fail with the status.
func TestCheckReadyStatus(t *testing.T) {
	for _, c := range []struct {
		status int
		passed bool
	}{{200, true}, {204, true}, {302, true}, {399, true}, {400, false}, {500, false}} {
		srv := statusServer(t, c.status)
		got := checkReady(context.Background(), testChecks, srv.URL+"/health")
		if got.Status != c.status || got.Error != "" || got.Passed() != c.passed {
			t.Errorf("status %d: check = %+v, passed %v", c.status, got, got.Passed())
		}
	}
}

// A redirect is the answer: the target is never asked.
func TestCheckReadyFollowsNoRedirect(t *testing.T) {
	var asked atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { asked.Add(1) }))
	t.Cleanup(target.Close)
	srv := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	t.Cleanup(srv.Close)
	if got := checkReady(context.Background(), testChecks, srv.URL); got.Status != http.StatusFound {
		t.Errorf("check = %+v", got)
	}
	if asked.Load() != 0 {
		t.Error("the redirect was followed")
	}
}

// No proxy of the environment is used.
func TestCheckReadyUsesNoProxy(t *testing.T) {
	var proxied atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		proxied.Add(1)
		w.WriteHeader(http.StatusTeapot)
	}))
	t.Cleanup(proxy.Close)
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("http_proxy", proxy.URL)
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	srv := statusServer(t, http.StatusOK)
	if got := checkReady(context.Background(), testChecks, srv.URL); got.Status != http.StatusOK || proxied.Load() != 0 {
		t.Errorf("check = %+v, proxied %d", got, proxied.Load())
	}
}

// A slow answer fails with the limit; a closed port with the dial error; a
// large body is read only in part.
func TestCheckReadyFailures(t *testing.T) {
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-release }))
	t.Cleanup(slow.Close)
	t.Cleanup(func() { close(release) })
	if got := checkReady(context.Background(), testChecks, slow.URL); got.Error != "no answer within 300ms" || got.Passed() {
		t.Errorf("slow: check = %+v", got)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	if got := checkReady(context.Background(), testChecks, "http://"+addr+"/"); !strings.Contains(got.Error, "refused") || got.Status != 0 {
		t.Errorf("closed: check = %+v", got)
	}

	var written atomic.Int64
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		chunk := []byte(strings.Repeat("x", 64<<10))
		for range 160 {
			n, err := w.Write(chunk)
			written.Add(int64(n))
			if err != nil {
				return
			}
		}
	}))
	t.Cleanup(big.Close)
	if got := checkReady(context.Background(), testChecks, big.URL); got.Status != http.StatusOK {
		t.Errorf("big: check = %+v", got)
	}
	if n := written.Load(); n >= 10<<20 {
		t.Errorf("the whole body was read: %d bytes", n)
	}

	if got := checkReady(context.Background(), testChecks, "http://[::1"); got.Error == "" {
		t.Errorf("bad URL: check = %+v", got)
	}
}

func TestClipCheck(t *testing.T) {
	if got := clipCheck("short"); got != "short" {
		t.Errorf("clipCheck = %q", got)
	}
	got := clipCheck(strings.Repeat("é", maxCheckError))
	if len(got) > maxCheckError+3 || !strings.HasSuffix(got, "...") || !strings.HasPrefix(got, "é") {
		t.Errorf("clipCheck = %d bytes", len(got))
	}
}

// Spec 064 FR-014: a listening address is in use; a closed one is not.
func TestAddressInUse(t *testing.T) {
	for _, host := range []string{"127.0.0.1", "[::1]"} {
		l, err := net.Listen("tcp", net.JoinHostPort(strings.Trim(host, "[]"), "0"))
		if err != nil {
			t.Logf("%s: %v", host, err)
			continue
		}
		_, port, _ := net.SplitHostPort(l.Addr().String())
		for _, name := range []string{host, "localhost"} {
			if name == "localhost" && host != "127.0.0.1" {
				continue
			}
			if !addressInUse(context.Background(), testChecks, "http://"+name+":"+port+"/health") {
				t.Errorf("%s:%s listening, not in use", name, port)
			}
		}
		_ = l.Close()
		start := time.Now()
		if addressInUse(context.Background(), testChecks, "http://"+host+":"+port+"/") {
			t.Errorf("%s:%s closed, in use", host, port)
		}
		if d := time.Since(start); d > 1500*time.Millisecond {
			t.Errorf("the check took %v", d)
		}
	}
	if addressInUse(context.Background(), testChecks, "http://[::1") {
		t.Error("a bad URL is in use")
	}
}
