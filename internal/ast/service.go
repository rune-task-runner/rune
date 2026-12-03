package ast

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The startup deadline of [service]: the default, and the range timeout may
// set (spec 064).
const (
	DefaultServiceTimeout = time.Minute
	MinServiceTimeout     = time.Second
	MaxServiceTimeout     = 10 * time.Minute
)

// ServiceArguments are the names [service(...)] takes, in the order a
// diagnostic lists them.
var ServiceArguments = []string{"ready", "timeout"}

// ServiceSpec is what [service(...)] says about a task that runs until it is
// stopped (spec 064).
type ServiceSpec struct {
	Ready   string        // the readiness URL, as written
	Timeout time.Duration // the startup deadline
}

// Service returns the task's [service], or nil when it has none, and when
// the attribute is one the analyzer rejects, so a service never starts with
// half a configuration.
func (t *Task) Service() *ServiceSpec {
	a := t.Attr(AttrService)
	if a == nil {
		return nil
	}
	spec := &ServiceSpec{Timeout: DefaultServiceTimeout}
	seen := map[string]bool{}
	for _, arg := range a.Allow {
		if seen[arg.Name] {
			return nil
		}
		seen[arg.Name] = true
		switch arg.Name {
		case "ready":
			if ServiceReadyError(arg.Value) != "" {
				return nil
			}
			spec.Ready = arg.Value
		case "timeout":
			d, err := ServiceTimeout(arg.Value)
			if err != "" {
				return nil
			}
			spec.Timeout = d
		default:
			return nil
		}
	}
	if spec.Ready == "" {
		return nil
	}
	return spec
}

// ServiceReadyError says why value cannot be the readiness URL of
// [service], or "" when it can: an http URL to a loopback host, with no user
// information and no fragment. The sentence completes `ready "<value>" `.
func ServiceReadyError(value string) string {
	u, err := url.Parse(value)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return "is not a URL: " + err.Error()
	}
	if u.Scheme != "http" {
		return "must use http://; Rune checks readiness over plain HTTP"
	}
	if u.User != nil || u.Fragment != "" || strings.Contains(value, "#") {
		return "must not have user information or a fragment"
	}
	if !loopbackHost(u.Hostname()) {
		return "must name a loopback host (localhost, 127.0.0.1 or [::1]); Rune checks only the service's own address"
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return "has a port outside 1 to 65535"
		}
	}
	return ""
}

// loopbackHost reports whether host names this machine's loopback interface:
// localhost, an address in 127.0.0.0/8, or ::1.
func loopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	addr, err := netip.ParseAddr(host)
	return err == nil && addr.Zone() == "" && addr.IsLoopback()
}

// ServiceTimeout reads the timeout of [service]: a duration from
// MinServiceTimeout to MaxServiceTimeout. The error completes
// `timeout "<value>" `.
func ServiceTimeout(value string) (time.Duration, string) {
	d, err := time.ParseDuration(value)
	if err != nil {
		return 0, `is not a duration such as "90s" or "2m"`
	}
	if d < MinServiceTimeout || d > MaxServiceTimeout {
		return 0, fmt.Sprintf("must be from %s to %s", formatServiceDuration(MinServiceTimeout), formatServiceDuration(MaxServiceTimeout))
	}
	return d, ""
}

// formatServiceDuration writes a bound as a Runefile would: 1s, 10m.
func formatServiceDuration(d time.Duration) string {
	if d%time.Minute == 0 {
		return strconv.Itoa(int(d/time.Minute)) + "m"
	}
	return strconv.Itoa(int(d/time.Second)) + "s"
}

// ServiceToolSuffixes are what a service task's tool name is followed by in
// the names of its four tools (spec 064).
var ServiceToolSuffixes = []string{"__start", "__status", "__logs", "__stop"}

// ToolName is the MCP tool name of a task: mod::task becomes mod__task. The
// MCP server maps names the same way; a test keeps the two equal.
func ToolName(task string) string {
	return strings.ReplaceAll(task, "::", "__")
}
