package problems

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/ast"
)

var (
	eslintText = ast.ProblemsSpec{Adapter: "eslint", Format: "text"}
	eslintJSON = ast.ProblemsSpec{Adapter: "eslint", Format: "json"}
)

func TestESLintRecordings(t *testing.T) {
	for _, name := range []string{"stylish", "color"} {
		t.Run(name, func(t *testing.T) { checkRecording(t, "eslint", name, eslintText) })
	}
	t.Run("json", func(t *testing.T) { checkRecording(t, "eslint", "json", eslintJSON) })
}

// The stylish, coloured and JSON recordings of one run give the same
// problems; stylish drops the final period JSON keeps.
func TestESLintFormsAgree(t *testing.T) {
	norm := func(ps []Problem) string {
		for i := range ps {
			ps[i].Message = strings.TrimSuffix(ps[i].Message, ".")
		}
		return fmt.Sprint(ps)
	}
	stylish := norm(replay(t, loadRecording(t, "eslint", "stylish"), eslintText, 1).Problems)
	color := norm(replay(t, loadRecording(t, "eslint", "color"), eslintText, 1).Problems)
	json := norm(replay(t, loadRecording(t, "eslint", "json"), eslintJSON, 1).Problems)
	if stylish != color || stylish != json {
		t.Errorf("forms differ:\n%s\n%s\n%s", stylish, color, json)
	}
}

func TestESLintStylishForms(t *testing.T) {
	root := t.TempDir()
	out := "\n" + filepath.Join(root, "src", "a.js") + "\n" +
		"  1:7   error    'x' is unused  no-unused-vars\n" +
		"  2:3   warning  Prefer const   @typescript-eslint/prefer-const\n" +
		"  3:1   error    Parsing error: Unexpected token\n" +
		"\n" +
		filepath.Join(root, "ignored.js") + "\n" +
		"  0:0  warning  File ignored because of a matching ignore pattern\n" +
		"\n" +
		"C:\\work\\b.js\n" +
		"  4:2  error  bad  eqeqeq\n" +
		"\n" +
		"✖ 5 problems (3 errors, 2 warnings)\n" +
		"  0 errors and 1 warning potentially fixable with the `--fix` option.\n"
	r := Start(eslintText, Env{Dir: root, Root: root})
	_, _ = r.Stdout().Write([]byte("  9:9  error  before any file  rule\n" + out))
	rep := r.Finish(true)
	want := []Problem{
		{Severity: "error", Message: "'x' is unused", Code: "no-unused-vars", File: "src/a.js", Line: 1, Column: 7},
		{Severity: "warning", Message: "Prefer const", Code: "@typescript-eslint/prefer-const", File: "src/a.js", Line: 2, Column: 3},
		{Severity: "error", Message: "Parsing error: Unexpected token", File: "src/a.js", Line: 3, Column: 1},
		{Severity: "warning", Message: "File ignored because of a matching ignore pattern", File: "ignored.js"},
		{Severity: "error", Message: "bad", Code: "eqeqeq", File: `C:\work\b.js`, Line: 4, Column: 2},
	}
	if fmt.Sprint(rep.Problems) != fmt.Sprint(want) {
		t.Errorf("problems =\n%+v\nwant\n%+v", rep.Problems, want)
	}
}

func TestESLintJSONForms(t *testing.T) {
	doc := `[{"filePath":"a.js","messages":[{"ruleId":"r","severity":2,"message":"m.","line":1,"column":2},{"ruleId":null,"severity":1,"message":"w","line":0,"column":0}]}]`
	cases := []struct {
		name     string
		stdout   string
		problems int
		warning  string
	}{
		{"npm banner first", "\n> app@1.0.0 lint\n> eslint -f json .\n\n" + doc + "\n", 2, ""},
		{"stylish under format json", "\n/x/a.js\n  1:1  error  m  r\n", 0, eslintNoJSON},
		{"malformed", "[{\"filePath\":\"a.js\",\"messages\":[]},{\"filePath\":", 0, "the output is not ESLint JSON: "},
		{"an object", "[\n1]", 0, "the output is not ESLint JSON: "},
		{"not an array", "[{} ", 0, "the output is not ESLint JSON: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rep := runLines(t, eslintJSON, c.stdout, "", true)
			if len(rep.Problems) != c.problems {
				t.Errorf("problems = %+v", rep.Problems)
			}
			if c.warning == "" && len(rep.Warnings) != 0 || c.warning != "" && (len(rep.Warnings) != 1 || !strings.HasPrefix(rep.Warnings[0], c.warning)) {
				t.Errorf("warnings = %q", rep.Warnings)
			}
		})
	}
	rep := runLines(t, eslintJSON, doc, "", true)
	want := []Problem{
		{Severity: "error", Message: "m.", Code: "r", File: "a.js", Line: 1, Column: 2},
		{Severity: "warning", Message: "w", File: "a.js"},
	}
	if fmt.Sprint(rep.Problems) != fmt.Sprint(want) {
		t.Errorf("problems = %+v", rep.Problems)
	}
}

// A document cut at the bound keeps the problems before the cut.
func TestESLintJSONCut(t *testing.T) {
	var b strings.Builder
	b.WriteString("[")
	for i := 0; b.Len() < maxDocumentBytes+1000; i++ {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"filePath":"f%d.js","source":"%s","messages":[{"ruleId":"r","severity":2,"message":"m","line":1,"column":1}]}`, i, strings.Repeat("s", 1000))
	}
	b.WriteString("]")
	rep := runLines(t, eslintJSON, b.String(), "", true)
	if len(rep.Problems) != maxProblems || rep.Complete || !slices.ContainsFunc(rep.Warnings, func(w string) bool {
		return strings.HasPrefix(w, "the ESLint JSON passed 4194304 bytes")
	}) {
		t.Errorf("%d problems, warnings %q", len(rep.Problems), rep.Warnings)
	}
}

func TestDocumentStart(t *testing.T) {
	cases := []struct {
		doc  string
		at   int
		open bool
	}{
		{"[1]", 0, true},
		{"> npm\n  [1]", 8, true},
		{"x\n", 0, false},
		{"", 0, false},
		{"a\r\n\t{", 4, true},
	}
	for _, c := range cases {
		open := byte('[')
		if strings.Contains(c.doc, "{") {
			open = '{'
		}
		at, ok := documentStart([]byte(c.doc), open)
		if at != c.at || ok != c.open {
			t.Errorf("documentStart(%q) = %d, %v", c.doc, at, ok)
		}
	}
}

func TestWalkArray(t *testing.T) {
	for doc, want := range map[string]string{
		"":    "EOF",
		"{}":  "found { where an array starts",
		"[1,": "unexpected end",
		"[]":  "",
	} {
		dec := json.NewDecoder(strings.NewReader(doc))
		err := walkArray(dec, func() error {
			var v any
			return dec.Decode(&v)
		})
		if got := fmt.Sprint(err); want == "" && err != nil || want != "" && !strings.Contains(got, want) {
			t.Errorf("walkArray(%q) = %v, want %q", doc, err, want)
		}
	}
}
