package ast

import (
	"strings"
	"time"
)

// DefaultVerifyTimeout is how long the check of [verify] may run when
// timeout is not given (spec 066).
const DefaultVerifyTimeout = time.Minute

// VerifySpec is the check that must pass after a task's body did (spec 066).
type VerifySpec struct {
	Command string        // as written, with its {{...}}
	Timeout time.Duration // bounds the whole check
}

// Verify returns the task's [verify], or nil when it has none, and when the
// attribute is one the analyzer rejects.
func (t *Task) Verify() *VerifySpec {
	a := t.Attr(AttrVerify)
	if a == nil || strings.TrimSpace(a.Str) == "" || len(a.Allow) > 1 {
		return nil
	}
	spec := &VerifySpec{Command: a.Str, Timeout: DefaultVerifyTimeout}
	for _, arg := range a.Allow {
		d, why := VerifyTimeout(arg.Value)
		if arg.Name != "timeout" || why != "" {
			return nil
		}
		spec.Timeout = d
	}
	return spec
}

// VerifyTimeout reads the timeout of [verify], which has the range of the
// timeout of [service]. The error completes `timeout "<value>" `.
func VerifyTimeout(value string) (time.Duration, string) { return ServiceTimeout(value) }
