package mcpserver

import "testing"

// Spec 064 R6: an answer from 200 to 399 passes; a 1xx answer, which an
// HTTP client never returns as final, would not.
func TestCheckResultPassed(t *testing.T) {
	for _, c := range []struct {
		check CheckResult
		want  bool
	}{
		{CheckResult{Status: 199}, false},
		{CheckResult{Status: 200}, true},
		{CheckResult{Status: 399}, true},
		{CheckResult{Status: 400}, false},
		{CheckResult{Error: "refused"}, false},
		{CheckResult{Status: 200, Error: "x"}, false},
	} {
		if got := c.check.Passed(); got != c.want {
			t.Errorf("%+v.Passed() = %v", c.check, got)
		}
	}
}

func TestServiceIdentityEqual(t *testing.T) {
	base := ServiceIdentity{Definition: "d", Args: []AuditArg{{Name: "port", Values: []string{"3000"}}}}
	same := ServiceIdentity{Definition: "d", Args: []AuditArg{{Name: "port", Values: []string{"3000"}}}}
	if !base.Equal(same) {
		t.Error("equal identities differ")
	}
	for name, other := range map[string]ServiceIdentity{
		"definition": {Definition: "e", Args: same.Args},
		"value":      {Definition: "d", Args: []AuditArg{{Name: "port", Values: []string{"4000"}}}},
		"name":       {Definition: "d", Args: []AuditArg{{Name: "host", Values: []string{"3000"}}}},
		"variadic":   {Definition: "d", Args: []AuditArg{{Name: "port", Values: []string{"3000"}, Variadic: true}}},
		"count":      {Definition: "d"},
	} {
		if base.Equal(other) {
			t.Errorf("%s: identities are equal", name)
		}
	}
}

func TestServiceStartErrorText(t *testing.T) {
	if got := (&ServiceStartError{Cause: CauseDeadline, Detail: "no answer"}).Error(); got != "no answer" {
		t.Errorf("Error() = %q", got)
	}
}
