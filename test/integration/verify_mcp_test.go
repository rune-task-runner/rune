package integration

import (
	"strings"
	"testing"
)

// Spec 066 US2: an agent tells a failed check from a failed command, in the
// text and in the structured content.
func TestVerifyMCP(t *testing.T) {
	dir := writeRunefile(t, verifyRunefile+"\n# Fail.\n[verify(\"true\")]\nbroken:\n    @exit 3\n\n# No check.\nplain:\n    @exit 3\n")
	p := startMCP(t, dir)
	cases := []struct {
		tool, args       string
		isError          bool
		text, structured string
	}{
		{"deploy", `{"env":"staging"}`, false, "[exit 0]\n[verification - from rune]\ndeploy: passed (body exit 0)", `"verifications":[{"task":"deploy","bodyExitCode":0,"outcome":"passed","exitCode":0}]`},
		{"deploy", `{"env":"production"}`, true, "[exit 22]\n[verification - from rune]\ndeploy: failed with exit 22 (body exit 0)\n[fix suggestion", `"verifications":[{"task":"deploy","bodyExitCode":0,"outcome":"failed","exitCode":22}]`},
		{"slow", `{}`, true, "[exit 1]\n[verification - from rune]\nslow: timed out after 1s (body exit 0)", `"verifications":[{"task":"slow","bodyExitCode":0,"outcome":"timed-out","timeout":"1s"}]`},
		{"broken", `{}`, true, "[exit 3]\n[verification - from rune]\nbroken: not run (body exit 3)", `"verifications":[{"task":"broken","bodyExitCode":3,"outcome":"not-run"}]`},
	}
	for _, c := range cases {
		res := p.callRaw(c.tool, c.args)
		if res.IsError != c.isError || !strings.Contains(res.Content[0].Text, c.text) || !strings.Contains(string(res.StructuredContent), c.structured) {
			t.Errorf("%s %s: isError %v\n%s\n%s", c.tool, c.args, res.IsError, res.Content[0].Text, res.StructuredContent)
		}
	}
	if res := p.callRaw("plain", `{}`); strings.Contains(res.Content[0].Text+string(res.StructuredContent), "verification") {
		t.Errorf("without [verify]: %s", res.StructuredContent)
	}
}
