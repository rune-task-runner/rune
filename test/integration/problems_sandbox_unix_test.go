//go:build unix

package integration

import (
	"strings"
	"testing"
)

// Spec 063 FR-032: a confined body is parsed as an unconfined one is; the
// parser reads what the sandbox worker passes back.
func TestSandboxProblems(t *testing.T) {
	requireSandbox(t)
	f := sandboxProject(t, "[problems(\"go\")]\nbuild:\n    @echo 'internal/x/x.go:3:5: undefined: y' >&2\n    @exit 1\n")
	cs, _, _ := f.server(t, nil)
	_, isErr, fields, _ := callStructured(t, cs, "build")
	list := problemsOf(fields)
	if !isErr || len(list) != 1 || list[0]["file"] != "internal/x/x.go" || list[0]["line"] != float64(3) || !strings.Contains(list[0]["message"].(string), "undefined: y") {
		t.Errorf("isError %v, problems %v", isErr, list)
	}
}
