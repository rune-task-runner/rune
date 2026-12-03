package ast

import (
	"testing"
	"time"
)

func serviceTask(args ...*AllowPredicate) *Task {
	return &Task{Name: "dev", Attributes: []*Attribute{{Kind: AttrService, Allow: args}}}
}

// Spec 064: Service reads a valid attribute, and gives nil for none and for
// one the analyzer rejects.
func TestTaskService(t *testing.T) {
	cases := []struct {
		name string
		task *Task
		want *ServiceSpec
	}{
		{"none", &Task{Name: "dev"}, nil},
		{"ready", serviceTask(arg("ready", "http://localhost:3000/")), &ServiceSpec{Ready: "http://localhost:3000/", Timeout: time.Minute}},
		{"timeout", serviceTask(arg("timeout", "90s"), arg("ready", "http://localhost:3000/")), &ServiceSpec{Ready: "http://localhost:3000/", Timeout: 90 * time.Second}},
		{"no ready", serviceTask(arg("timeout", "90s")), nil},
		{"bad ready", serviceTask(arg("ready", "http://example.com/")), nil},
		{"bad timeout", serviceTask(arg("ready", "http://localhost:3000/"), arg("timeout", "1h")), nil},
		{"unknown", serviceTask(arg("ready", "http://localhost:3000/"), arg("port", "3000")), nil},
		{"twice", serviceTask(arg("ready", "http://localhost:3000/"), arg("ready", "http://localhost:3000/")), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.task.Service()
			if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
				t.Errorf("Service() = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestServiceReadyError(t *testing.T) {
	cases := map[string]string{
		"http://localhost:3000/health":  "",
		"http://LocalHost/":             "",
		"http://127.0.0.1:8080/":        "",
		"http://127.255.0.9/":           "",
		"http://[::1]:8080/x?y=1":       "",
		"::":                            "is not a URL: missing protocol scheme",
		"http://localhost:x/":           `is not a URL: invalid port ":x" after host`,
		"https://localhost/":            "must use http://; Rune checks readiness over plain HTTP",
		"localhost:3000":                "must use http://; Rune checks readiness over plain HTTP",
		"http://u:p@localhost/":         "must not have user information or a fragment",
		"http://localhost/#":            "must not have user information or a fragment",
		"http://example.com/":           "must name a loopback host (localhost, 127.0.0.1 or [::1]); Rune checks only the service's own address",
		"http://[fe80::1%25eth0]:8080/": "must name a loopback host (localhost, 127.0.0.1 or [::1]); Rune checks only the service's own address",
		"http:///health":                "must name a loopback host (localhost, 127.0.0.1 or [::1]); Rune checks only the service's own address",
		"http://localhost:70000/":       "has a port outside 1 to 65535",
	}
	for value, want := range cases {
		if got := ServiceReadyError(value); got != want {
			t.Errorf("ServiceReadyError(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestServiceTimeout(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
		why  string
	}{
		{"1s", time.Second, ""},
		{"1m30s", 90 * time.Second, ""},
		{"10m", 10 * time.Minute, ""},
		{"999ms", 0, "must be from 1s to 10m"},
		{"10m1s", 0, "must be from 1s to 10m"},
		{"60", 0, `is not a duration such as "90s" or "2m"`},
	}
	for _, c := range cases {
		got, why := ServiceTimeout(c.in)
		if got != c.want || why != c.why {
			t.Errorf("ServiceTimeout(%q) = %v, %q; want %v, %q", c.in, got, why, c.want, c.why)
		}
	}
}

func TestFormatServiceDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{time.Second: "1s", 10 * time.Minute: "10m", 90 * time.Second: "90s"} {
		if got := formatServiceDuration(d); got != want {
			t.Errorf("formatServiceDuration(%v) = %q, want %q", d, got, want)
		}
	}
}
