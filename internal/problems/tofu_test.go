package problems

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/ast"
)

var (
	tofuText = ast.ProblemsSpec{Adapter: "tofu", Format: "text"}
	tofuJSON = ast.ProblemsSpec{Adapter: "tofu", Format: "json"}
)

func TestTofuRecordings(t *testing.T) {
	for _, name := range []string{"validate", "validate-no-color"} {
		t.Run(name, func(t *testing.T) { checkRecording(t, "tofu", name, tofuText) })
	}
	t.Run("validate-json", func(t *testing.T) { checkRecording(t, "tofu", "validate-json", tofuJSON) })
}

// The boxed, plain and JSON recordings of one configuration give the same
// problems; only JSON has columns, and it lists them in another order.
func TestTofuFormsAgree(t *testing.T) {
	sorted := func(ps []Problem) []string {
		var out []string
		for _, p := range ps {
			p.Column = 0
			out = append(out, fmt.Sprintf("%+v", p))
		}
		slices.Sort(out)
		return out
	}
	boxed := sorted(replay(t, loadRecording(t, "tofu", "validate"), tofuText, 1).Problems)
	plain := sorted(replay(t, loadRecording(t, "tofu", "validate-no-color"), tofuText, 1).Problems)
	json := sorted(replay(t, loadRecording(t, "tofu", "validate-json"), tofuJSON, 1).Problems)
	if !slices.Equal(boxed, plain) || !slices.Equal(boxed, json) || len(boxed) != 2 {
		t.Errorf("forms differ:\n%v\n%v\n%v", boxed, plain, json)
	}
}

func TestTofuTextForms(t *testing.T) {
	stderr := "Warning: Deprecated attribute\n\n  on my dir/main.tf line 4, in resource \"x\" \"y\":\n   4:   old = 1\n    ├────────────────\n    │ var.x is \"a\"\n\nThe attribute is deprecated.\n\nUse new instead.\n" +
		"Error: No location\n\nSomething is wrong\nwith the setup.\n" +
		"Success! The configuration is valid, but there were some validation warnings as shown above.\n" +
		"stray line\n"
	rep := runLines(t, tofuText, "", stderr, true)
	want := []Problem{
		{Severity: "warning", Message: "Deprecated attribute: The attribute is deprecated.\nUse new instead.", File: "my dir/main.tf", Line: 4},
		{Severity: "error", Message: "No location: Something is wrong with the setup."},
	}
	if fmt.Sprint(rep.Problems) != fmt.Sprint(want) {
		t.Errorf("problems =\n%+v\nwant\n%+v", rep.Problems, want)
	}
}

func TestTofuJSONForms(t *testing.T) {
	doc := func(version string) string {
		return `{"format_version":"` + version + `","valid":false,"diagnostics":[{"severity":"warning","summary":"S","detail":"","range":null},{"severity":"error","summary":"E","detail":"D","range":{"filename":"main.tf","start":{"line":3,"column":4}}}]}`
	}
	cases := []struct {
		name     string
		stdout   string
		problems int
		warning  string
	}{
		{"1.0", doc("1.0"), 2, ""},
		{"1.9", "> wrapper\n" + doc("1.9"), 2, ""},
		{"2.0", doc("2.0"), 0, `tofu validate -json format_version "2.0" is not supported (Rune reads 1.x)`},
		{"no version", `{"diagnostics":[]}`, 0, `tofu validate -json format_version "" is not supported (Rune reads 1.x)`},
		{"text under format json", "Error: x\n", 0, tofuNoJSON},
		{"malformed", `{"format_version":"1.0","diagnostics":[{"severity":"error","summary":"kept"},{`, 1, "the output is not tofu validate -json output: "},
		{"not an object", "{\n]", 0, "the output is not tofu validate -json output: "},
		{"broken before its version", "{\nnot json", 0, "the output is not tofu validate -json output: "},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rep := runLines(t, tofuJSON, c.stdout, "", true)
			if len(rep.Problems) != c.problems {
				t.Errorf("problems = %+v", rep.Problems)
			}
			if c.warning == "" && len(rep.Warnings) != 0 || c.warning != "" && !slices.ContainsFunc(rep.Warnings, func(w string) bool { return strings.HasPrefix(w, c.warning) }) {
				t.Errorf("warnings = %q", rep.Warnings)
			}
		})
	}
	rep := runLines(t, tofuJSON, doc("1.0"), "", true)
	want := []Problem{
		{Severity: "warning", Message: "S"},
		{Severity: "error", Message: "E: D", File: "main.tf", Line: 3, Column: 4},
	}
	if fmt.Sprint(rep.Problems) != fmt.Sprint(want) {
		t.Errorf("problems = %+v", rep.Problems)
	}
}

// Diagnostics past the bound are counted.
func TestTofuJSONFlood(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"format_version":"1.0","diagnostics":[`)
	for i := range maxProblems + 7 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"severity":"error","summary":"s%d","detail":""}`, i)
	}
	b.WriteString(`],"valid":false}`)
	rep := runLines(t, tofuJSON, b.String(), "", true)
	if len(rep.Problems) != maxProblems || rep.Found != maxProblems+7 || rep.Complete {
		t.Errorf("%d problems, found %d", len(rep.Problems), rep.Found)
	}
}

// A detail past the bound stops growing, separators included.
func TestTofuDetailBound(t *testing.T) {
	dir := t.TempDir()
	r := Start(ast.ProblemsSpec{Adapter: "tofu", Format: "text"}, Env{Dir: dir, Root: dir})
	fmt.Fprint(r.Stdout(), "Error: big\n"+strings.Repeat("x\n", 100000))
	if n := r.ad.(*tofuAdapter).streams[stdoutStream].detail.Len(); n > maxMessageBytes+2 {
		t.Errorf("the detail holds %d bytes", n)
	}
	if rep := r.Finish(true); len(rep.Problems) != 1 || len(rep.Problems[0].Message) > maxMessageBytes {
		t.Errorf("%d problems, message of %d bytes", len(rep.Problems), len(rep.Problems[0].Message))
	}
}

func TestUnbox(t *testing.T) {
	cases := []struct {
		in          string
		line        string
		open, close bool
	}{
		{"╷", "", true, false},
		{"╵", "", false, true},
		{"│ Error: x", "Error: x", false, false},
		{"│", "", false, false},
		{"plain", "plain", false, false},
	}
	for _, c := range cases {
		line, open, closed := unbox(c.in)
		if line != c.line || open != c.open || closed != c.close {
			t.Errorf("unbox(%q) = %q, %v, %v", c.in, line, open, closed)
		}
	}
}

func TestReadTofuJSONErrors(t *testing.T) {
	for doc, want := range map[string]string{
		"":                               "EOF",
		"[]":                             "found [ where an object starts",
		`{"format_version": 1}`:          "cannot unmarshal",
		`{"diagnostics": {}}`:            "where an array starts",
		`{"diagnostics": [1]}`:           "cannot unmarshal",
		`{"valid": tru}`:                 "invalid character",
		`{"format_version":"1.0"`:        "unexpected end",
		`{"format_version":"1.0", 7: 1}`: "must be a string",
	} {
		_, _, _, err := readTofuJSON([]byte(doc))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("readTofuJSON(%q) = %v, want %q", doc, err, want)
		}
	}
}
