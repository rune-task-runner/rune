package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Spec 063: [problems] through the real binary, on stdio and on HTTP, with
// an audit log. The Go example runs the real go test; the other adapters
// read outputs recorded from their tools.

const problemsRunefile = `# The issue's example.
[problems("go")]
test:
    go test ./...

# The same, keeping only the last 2 lines for agents.
[problems("go")]
[agent-output(tail="2")]
test-short:
    go test ./...

# Passing tests.
[problems("go")]
pass:
    go test ./internal/ok/...

# Not ESLint JSON.
[problems("eslint", format="json")]
eslint-bad:
    @echo 'Oops! Something went wrong!'
    @exit 2

# A format version Rune does not read.
[problems("tofu", format="json")]
tofu-v2:
    @cat rec/tofu-v2.json
    @exit 1

# go test output without -json.
[problems("go", format="json")]
go-plain:
    @cat rec/go-test.stdout
    @exit 1

# ESLint warnings only.
[problems("eslint")]
eslint-warn:
    @cat rec/eslint-warn.stdout

# A secret in a problem.
[problems("go")]
leak:
    @echo "$API_TOKEN/x.go:1:1: token=$API_TOKEN" >&2
    @echo "last line $API_TOKEN"
    @exit 1

# A secret in the fallback text.
[problems("go")]
leak-tail:
    @echo "nothing known $API_TOKEN"
    @exit 1

# 100,000 compiler errors.
[problems("go")]
flood:
    @i=1; while [ $i -le 100000 ]; do echo "x.go:$i:1: error $i"; i=$((i+1)); done

# One line of 52 MB.
[problems("go")]
huge:
    @s=0123456789012345678901234567890123456789012345678901234567890123456789012345678901234567890123456789; i=0; while [ $i -lt 19 ]; do s=$s$s; i=$((i+1)); done; printf 'x.go:1:1: %s\n' "$s"

# Fail without the attribute.
plain:
    @echo plain-output
    @exit 1
`

// problemsProject writes the Runefile, a Go module with one failing and one
// passing package, and recordings from internal/problems/testdata.
func problemsProject(t *testing.T) (dir string, env []string, base string) {
	t.Helper()
	dir, env, base = auditProject(t, problemsRunefile)
	files := map[string]string{
		"go.mod":                       "module example.com/app\n\ngo 1.27\n",
		"internal/parse/parse.go":      "package parse\n\nfunc Words(s string) int { return len(s) }\n",
		"internal/parse/parse_test.go": "package parse\n\nimport \"testing\"\n\nfunc TestWords(t *testing.T) {\n\tif got := Words(\"ab\"); got != 1 {\n\t\tt.Errorf(\"Words = %d, want 1\", got)\n\t}\n}\n",
		"internal/ok/ok_test.go":       "package ok\n\nimport \"testing\"\n\nfunc TestOK(t *testing.T) {}\n",
		"rec/go-test.stdout":           recording(t, "go", "test.stdout"),
		"rec/eslint-warn.stdout":       "\n" + dir + "/src/a.js\n  1:1  warning  Unexpected console statement  no-console\n  2:1  warning  Unexpected console statement  no-console\n\n✖ 2 problems (0 errors, 2 warnings)\n",
		"rec/tofu-v2.json":             strings.Replace(recording(t, "tofu", "validate-json.stdout"), `"format_version": "1.0"`, `"format_version": "2.0"`, 1),
	}
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir, env, base
}

func recording(t *testing.T, tool, file string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "internal", "problems", "testdata", "recorded", tool, file))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func problemsOf(fields map[string]any) []map[string]any {
	var out []map[string]any
	list, _ := fields["problems"].([]any)
	for _, p := range list {
		out = append(out, p.(map[string]any))
	}
	return out
}

func reportsOf(fields map[string]any) []map[string]any {
	var out []map[string]any
	list, _ := fields["problemReports"].([]any)
	for _, r := range list {
		out = append(out, r.(map[string]any))
	}
	return out
}

func outputSchemaValidator(t *testing.T, cs *mcp.ClientSession) *jsonschema.Resolved {
	t.Helper()
	list, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(list.Tools[0].OutputSchema)
	var schema jsonschema.Schema
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for _, prop := range []string{"problems", "problemReports"} {
		if _, ok := schema.Properties[prop]; !ok {
			t.Errorf("the schema has no %s property", prop)
		}
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// textHolds checks that each problem of the list starts a line of the text
// with its location, severity and the first line of its message.
func textHolds(t *testing.T, tool, text string, list []map[string]any) {
	t.Helper()
	for i, p := range list[:min(len(list), 20)] {
		loc := ""
		if file, ok := p["file"].(string); ok {
			loc = file
			if line, ok := p["line"].(float64); ok {
				loc += fmt.Sprintf(":%d", int(line))
				if col, ok := p["column"].(float64); ok {
					loc += fmt.Sprintf(":%d", int(col))
				}
			}
			loc += ": "
		}
		first, _, _ := strings.Cut(p["message"].(string), "\n")
		if want := "\n" + loc + p["severity"].(string) + ": " + first; !strings.Contains(text, want) {
			t.Errorf("%s: problem %d %q is not in the text:\n%s", tool, i, want, text)
		}
	}
}

func TestProblemsMCP(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skipf("go is not on PATH: %v", err)
	}
	for _, transport := range []string{"stdio", "http"} {
		t.Run(transport, func(t *testing.T) {
			dir, env, base := problemsProject(t)
			cs, _ := approvalSession(t, transport, dir, nil, env, nil)
			validator := outputSchemaValidator(t, cs)
			call := func(tool string) (string, bool, map[string]any, string) {
				t.Helper()
				text, isErr, fields, whole := callStructured(t, cs, tool)
				if err := validator.Validate(fields); err != nil {
					t.Errorf("%s: structured content is not valid: %v", tool, err)
				}
				textHolds(t, tool, text, problemsOf(fields))
				return text, isErr, fields, whole
			}

			// US1, SC-001: the failing test's file, line, message, test and
			// package, from the real go test.
			text, isErr, fields, _ := call("test")
			want := map[string]any{
				"message": "Words = 2, want 1", "severity": "error", "adapter": "go", "task": "test",
				"file": "internal/parse/parse_test.go", "line": float64(7),
				"package": "example.com/app/internal/parse", "test": "TestWords",
			}
			if got := problemsOf(fields); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
				t.Errorf("test: problems = %v, want %v", got, want)
			}
			if !isErr || fields["exitCode"] != float64(1) || !strings.Contains(text, "[exit 1]\n[problems - from rune]\ntest: go text, 1 problem\n") {
				t.Errorf("test: isError %v, exit %v, text:\n%s", isErr, fields["exitCode"], text)
			}

			_, _, short, _ := call("test-short")
			if got := problemsOf(short); len(got) != 1 || got[0]["line"] != float64(7) || strings.Contains(short["stdout"].(string), "parse_test.go:7") {
				t.Errorf("test-short: problems %v, stdout %q", got, short["stdout"])
			}

			passText, passErr, pass, _ := call("pass")
			if passErr || len(problemsOf(pass)) != 0 || pass["problems"] == nil || !strings.HasSuffix(passText, "[exit 0]\n[problems - from rune]\npass: go text, 0 problems") {
				t.Errorf("pass: isError %v, fields %v, text %q", passErr, pass, passText)
			}

			// US2: the outcome never depends on the parser.
			_, isErr, bad, _ := call("eslint-bad")
			rep := reportsOf(bad)
			if !isErr || bad["exitCode"] != float64(2) || len(rep) != 1 || rep[0]["complete"] != false || rep[0]["fallback"] != "Oops! Something went wrong!" {
				t.Errorf("eslint-bad: isError %v, fields %v", isErr, bad)
			}
			_, _, v2, _ := call("tofu-v2")
			if rep := reportsOf(v2); len(problemsOf(v2)) != 0 || len(rep) != 1 || !strings.Contains(fmt.Sprint(rep[0]["warnings"]), `"2.0" is not supported`) {
				t.Errorf("tofu-v2: %v", v2)
			}
			_, _, plainGo, _ := call("go-plain")
			if rep := reportsOf(plainGo); len(problemsOf(plainGo)) == 0 || !strings.Contains(fmt.Sprint(rep[0]["warnings"]), "run go test with -json") {
				t.Errorf("go-plain: %v", plainGo)
			}
			_, isErr, warn, _ := call("eslint-warn")
			if isErr || len(problemsOf(warn)) != 2 || problemsOf(warn)[0]["severity"] != "warning" || problemsOf(warn)[0]["file"] != "src/a.js" {
				t.Errorf("eslint-warn: isError %v, %v", isErr, warn)
			}

			// SC-005: no part of a result holds the secret.
			_, _, leak, whole := call("leak")
			if strings.Contains(whole, auditFixture) || problemsOf(leak)[0]["message"] != "token=***" || problemsOf(leak)[0]["file"] != "***/x.go" {
				t.Errorf("leak: %s", whole)
			}
			_, _, tail, whole := call("leak-tail")
			if strings.Contains(whole, auditFixture) || reportsOf(tail)[0]["fallback"] != "nothing known ***" {
				t.Errorf("leak-tail: %s", whole)
			}

			// SC-004: a flood and a 52 MB line stay within the bounds.
			for _, tool := range []string{"flood", "huge"} {
				_, _, f, whole := call(tool)
				if len(problemsOf(f)) > 100 || reportsOf(f)[0]["complete"] != false || len(whole) > 600_000 {
					t.Errorf("%s: %d problems, complete %v, %d bytes", tool, len(problemsOf(f)), reportsOf(f)[0]["complete"], len(whole))
				}
			}

			// SC-007: a task without the attribute has the fields it had.
			plainText, plainErr, plain, _ := callStructured(t, cs, "plain")
			if !plainErr || plainText != "plain-output\n[exit 1]" {
				t.Errorf("plain: isError %v, text %q", plainErr, plainText)
			}
			for key := range plain {
				if key != "exitCode" && key != "stdout" && key != "stderr" {
					t.Errorf("plain: field %q", key)
				}
			}

			// FR-031: the audit log keeps metadata only.
			for _, needle := range []string{"Words = 2, want 1", "Unexpected console statement", "problems - from rune", auditFixture} {
				if found := filesHolding(t, base, needle); len(found) != 0 {
					t.Errorf("%q is in %v", needle, found)
				}
			}
		})
	}
}
