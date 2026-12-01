package problems

import (
	"fmt"
	"slices"
	"testing"

	"github.com/rune-task-runner/rune/internal/ast"
)

var tscText = ast.ProblemsSpec{Adapter: "tsc", Format: "text"}

func TestTscRecordings(t *testing.T) {
	for _, name := range []string{"plain", "pretty", "bad-option"} {
		t.Run(name, func(t *testing.T) { checkRecording(t, "tsc", name, tscText) })
	}
}

// The plain and pretty recordings of one run give the same problems.
func TestTscFormsAgree(t *testing.T) {
	plain := replay(t, loadRecording(t, "tsc", "plain"), tscText, 1).Problems
	pretty := replay(t, loadRecording(t, "tsc", "pretty"), tscText, 1).Problems
	if fmt.Sprint(plain) != fmt.Sprint(pretty) || len(plain) != 4 {
		t.Errorf("plain and pretty differ:\n%+v\n%+v", plain, pretty)
	}
}

func runLines(t *testing.T, spec ast.ProblemsSpec, stdout, stderr string, failed bool) Report {
	t.Helper()
	root := t.TempDir()
	r := Start(spec, Env{Dir: root, Root: root})
	_, _ = r.Stdout().Write([]byte(stdout))
	_, _ = r.Stderr().Write([]byte(stderr))
	return r.Finish(failed)
}

func TestTscForms(t *testing.T) {
	out := "src/a.ts(3,7): error TS2322: Type 'string' is not assignable.\n" +
		"  The types of 'x' are incompatible.\n" +
		"    Type 'number' is not 'string'.\n" +
		"src/b.ts:4:1 - warning TS6133: 'x' is declared but never used.\n" +
		"\n" +
		"4 const x = 1;\n" +
		"  ~\n" +
		"\n" +
		"  src/b.ts:1:1\n" +
		"    related information\n" +
		"message TS6194: Found 0 errors. Watching for file changes.\n" +
		"src/my file.ts(1,2): error TS1005: ';' expected.\n" +
		"C:\\work\\app\\src\\a.ts(3,7): error TS1005: ';' expected.\n" +
		"Found 3 errors in 3 files.\n" +
		"\n" +
		"Errors  Files\n" +
		"     1  src/a.ts:3\n"
	rep := runLines(t, tscText, out, "", true)
	want := []Problem{
		{Severity: "error", Code: "TS2322", File: "src/a.ts", Line: 3, Column: 7, Message: "Type 'string' is not assignable.\nThe types of 'x' are incompatible.\nType 'number' is not 'string'."},
		{Severity: "warning", Code: "TS6133", File: "src/b.ts", Line: 4, Column: 1, Message: "'x' is declared but never used."},
		{Severity: "info", Code: "TS6194", Message: "Found 0 errors. Watching for file changes."},
		{Severity: "error", Code: "TS1005", File: "src/my file.ts", Line: 1, Column: 2, Message: "';' expected."},
		{Severity: "error", Code: "TS1005", File: `C:\work\app\src\a.ts`, Line: 3, Column: 7, Message: "';' expected."},
	}
	if fmt.Sprint(rep.Problems) != fmt.Sprint(want) || !rep.Complete {
		t.Errorf("problems =\n%+v\nwant\n%+v", rep.Problems, want)
	}
	if !slices.Contains(rep.Problems, want[0]) {
		t.Error("the message chain was not joined")
	}
}
