package mcpserver

import (
	"strconv"
	"strings"
)

// The outcomes of a task's [verify] check.
const (
	VerificationPassed   = "passed"
	VerificationFailed   = "failed"
	VerificationTimedOut = "timed-out"
	VerificationError    = "error"   // the check could not run
	VerificationNotRun   = "not-run" // the body failed first
)

// Verification is how one run of a task with [verify] went (spec 066).
type Verification struct {
	Task string `json:"task"`
	// BodyExitCode is nil when the body did not run because it was cached.
	BodyExitCode *int   `json:"bodyExitCode,omitempty"`
	BodyCached   bool   `json:"bodyCached,omitempty"`
	Outcome      string `json:"outcome"`
	ExitCode     *int   `json:"exitCode,omitempty"` // of the check, for passed and failed
	Timeout      string `json:"timeout,omitempty"`  // the limit that passed, for timed-out
}

// renderVerifications is the verification section of the text: one line for
// each run, with no final line feed.
func renderVerifications(list []Verification) string {
	var b strings.Builder
	b.WriteString("[verification - from rune]")
	for _, v := range list {
		b.WriteString("\n" + boundField(v.Task, maxNameBytes) + ": ")
		switch v.Outcome {
		case VerificationFailed:
			b.WriteString("failed")
			if v.ExitCode != nil {
				b.WriteString(" with exit " + strconv.Itoa(*v.ExitCode))
			}
		case VerificationTimedOut:
			b.WriteString("timed out after " + v.Timeout)
		case VerificationError:
			b.WriteString("could not run")
		case VerificationNotRun:
			b.WriteString("not run")
		default:
			b.WriteString(v.Outcome)
		}
		switch {
		case v.BodyCached:
			b.WriteString(" (body cached)")
		case v.BodyExitCode != nil:
			b.WriteString(" (body exit " + strconv.Itoa(*v.BodyExitCode) + ")")
		}
	}
	return b.String()
}

// verificationsSchema describes the list of Verification (spec 066).
func verificationsSchema() map[string]any {
	outcome := typed("string", "How the check ended: passed, failed with exitCode, timed-out, error when it could not run, or not-run because the body failed.")
	outcome["enum"] = []string{VerificationPassed, VerificationFailed, VerificationTimedOut, VerificationError, VerificationNotRun}
	return map[string]any{
		"type":        "array",
		"description": "Present when a task with [verify] ran in this call: how its body and the check after it ended. A check that did not pass fails the call although the body completed, and nothing the body did is undone.",
		"items": closedObject("One run of a task with a check.", map[string]any{
			"task":         typed("string", "The task."),
			"bodyExitCode": typed("integer", "Exit status of the body. Absent when the body was cached."),
			"bodyCached":   typed("boolean", "True when the body was skipped as cached and only the check ran."),
			"outcome":      outcome,
			"exitCode":     typed("integer", "Exit status of the check, when it has one."),
			"timeout":      typed("string", "The time limit that passed, for timed-out."),
		}, "task", "outcome"),
	}
}
