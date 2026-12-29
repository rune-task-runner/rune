package mcpserver

import (
	"encoding/json"
	"strings"
	"testing"
)

// Spec 066 contracts/mcp-result.md: one line and one object for each run.
func TestRenderVerifications(t *testing.T) {
	cases := []struct {
		v          Verification
		line, json string
	}{
		{Verification{Task: "a", BodyExitCode: new(0), Outcome: VerificationPassed, ExitCode: new(0)}, "a: passed (body exit 0)", `{"task":"a","bodyExitCode":0,"outcome":"passed","exitCode":0}`},
		{Verification{Task: "a", BodyExitCode: new(0), Outcome: VerificationFailed, ExitCode: new(22)}, "a: failed with exit 22 (body exit 0)", `{"task":"a","bodyExitCode":0,"outcome":"failed","exitCode":22}`},
		{Verification{Task: "a", BodyExitCode: new(0), Outcome: VerificationTimedOut, Timeout: "30s"}, "a: timed out after 30s (body exit 0)", `{"task":"a","bodyExitCode":0,"outcome":"timed-out","timeout":"30s"}`},
		{Verification{Task: "a", BodyExitCode: new(0), Outcome: VerificationError}, "a: could not run (body exit 0)", `{"task":"a","bodyExitCode":0,"outcome":"error"}`},
		{Verification{Task: "a", BodyExitCode: new(3), Outcome: VerificationNotRun}, "a: not run (body exit 3)", `{"task":"a","bodyExitCode":3,"outcome":"not-run"}`},
		{Verification{Task: "a", BodyCached: true, Outcome: VerificationPassed, ExitCode: new(0)}, "a: passed (body cached)", `{"task":"a","bodyCached":true,"outcome":"passed","exitCode":0}`},
	}
	var all []Verification
	want := "[verification - from rune]"
	for _, c := range cases {
		all = append(all, c.v)
		want += "\n" + c.line
		if data, err := json.Marshal(c.v); err != nil || string(data) != c.json {
			t.Errorf("%s: %s, %v; want %s", c.line, data, err, c.json)
		}
	}
	if got := renderVerifications(all); got != want {
		t.Errorf("renderVerifications =\n%s\nwant\n%s", got, want)
	}
}

// The section follows the exit line, and both forms leave a result without
// a check as it was.
func TestResultWithVerifications(t *testing.T) {
	r := Result{Stdout: "deployed\n", ExitCode: 22, FixSuggestion: "look", Verifications: []Verification{
		{Task: "deploy", BodyExitCode: new(0), Outcome: VerificationFailed, ExitCode: new(22)},
	}}
	want := "deployed\n[exit 22]\n[verification - from rune]\ndeploy: failed with exit 22 (body exit 0)\n[fix suggestion - from Runefile || failure hooks]\nlook"
	if got := renderText(capResult(r, 0)); got != want {
		t.Errorf("renderText =\n%s\nwant\n%s", got, want)
	}
	data, err := json.Marshal(structuredFrom(r))
	if err != nil || !strings.Contains(string(data), `"verifications":[{"task":"deploy","bodyExitCode":0,"outcome":"failed","exitCode":22}]`) {
		t.Errorf("structured = %s, %v", data, err)
	}
	r.Verifications = nil
	data, _ = json.Marshal(structuredFrom(r))
	if strings.Contains(string(data), "verification") || strings.Contains(renderText(capResult(r, 0)), "verification") {
		t.Errorf("a result without a check mentions one: %s", data)
	}
}

func TestVerificationsSchema(t *testing.T) {
	s := verificationsSchema()
	items := s["items"].(map[string]any)
	props := items["properties"].(map[string]any)
	if s["type"] != "array" || len(props) != 6 || len(props["outcome"].(map[string]any)["enum"].([]string)) != 5 {
		t.Errorf("schema = %v", s)
	}
}
