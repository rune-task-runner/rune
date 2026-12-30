package ast

import (
	"testing"
	"time"
)

// Spec 066 FR-001, FR-002: (*Task).Verify reads [verify] only as the
// analyzer accepts it.
func TestTaskVerify(t *testing.T) {
	verify := func(command string, args ...*AllowPredicate) *Task {
		return &Task{Name: "deploy", Attributes: []*Attribute{{Kind: AttrVerify, Str: command, Allow: args}}}
	}
	cases := []struct {
		name string
		task *Task
		want *VerifySpec
	}{
		{"none", &Task{Name: "deploy"}, nil},
		{"default timeout", verify("true"), &VerifySpec{Command: "true", Timeout: time.Minute}},
		{"timeout", verify("true", arg("timeout", "90s")), &VerifySpec{Command: "true", Timeout: 90 * time.Second}},
		{"blank command", verify("  "), nil},
		{"unknown argument", verify("true", arg("retries", "3")), nil},
		{"timeout twice", verify("true", arg("timeout", "2s"), arg("timeout", "3s")), nil},
		{"timeout out of range", verify("true", arg("timeout", "2h")), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := c.task.Verify()
			if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
				t.Errorf("Verify() = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestVerifyTimeout(t *testing.T) {
	if d, why := VerifyTimeout("10m"); d != 10*time.Minute || why != "" {
		t.Errorf("10m = %v, %q", d, why)
	}
	if _, why := VerifyTimeout("500ms"); why != "must be from 1s to 10m" {
		t.Errorf("500ms: %q", why)
	}
	if _, why := VerifyTimeout("soon"); why == "" {
		t.Error("soon was accepted")
	}
}
