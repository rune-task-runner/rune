package cli

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"
	"unicode/utf8"

	"github.com/rune-task-runner/rune/mcpserver"
)

// checkConfig is the timing of a service's readiness checks (spec 064 R6).
// The worker uses defaultChecks; tests set their own.
type checkConfig struct {
	interval  time.Duration // between two checks before the service is ready
	limit     time.Duration // one check
	readLimit int64         // the bytes of an answer read
	inUse     time.Duration // the address check before launch
}

var defaultChecks = checkConfig{
	interval:  500 * time.Millisecond,
	limit:     2 * time.Second,
	readLimit: 4 << 10,
	inUse:     time.Second,
}

// maxCheckError bounds the error of a check, so that an event that carries
// it stays within maxEventLine.
const maxCheckError = 512

// checkReady makes one readiness check: a GET of url that follows no
// redirect and uses no proxy. Any answer is a status; a status from 200 to
// 399 passes.
func checkReady(ctx context.Context, cfg checkConfig, rawURL string) mcpserver.CheckResult {
	client := &http.Client{
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		// The address is the service's own: a redirect elsewhere says
		// nothing about it, and following one would reach another host.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       cfg.limit,
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return mcpserver.CheckResult{Error: clipCheck(err.Error())}
	}
	resp, err := client.Do(req)
	if err != nil {
		var urlErr *url.Error
		switch {
		case errors.As(err, &urlErr) && urlErr.Timeout():
			return mcpserver.CheckResult{Error: "no answer within " + cfg.limit.String()}
		case errors.As(err, &urlErr):
			err = urlErr.Err
		}
		return mcpserver.CheckResult{Error: clipCheck(err.Error())}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, cfg.readLimit))
	_ = resp.Body.Close()
	return mcpserver.CheckResult{Status: resp.StatusCode}
}

// clipCheck cuts the error of a check to maxCheckError, between two
// characters.
func clipCheck(text string) string {
	if len(text) <= maxCheckError {
		return text
	}
	cut := maxCheckError
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut] + "..."
}

// addressInUse reports whether something already answers at the host and
// port of rawURL, before the service is started: a process there would
// answer the checks in the service's place.
func addressInUse(ctx context.Context, cfg checkConfig, rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	port := u.Port()
	if port == "" {
		port = "80"
	}
	d := net.Dialer{Timeout: cfg.inUse}
	conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(u.Hostname(), port))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}
