package problems

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/ast"
)

var (
	goText = ast.ProblemsSpec{Adapter: "go", Format: "text"}
	goJSON = ast.ProblemsSpec{Adapter: "go", Format: "json"}
)

// T031: every recording of go build, go vet and go test.
func TestGoRecordings(t *testing.T) {
	for _, name := range []string{"build", "vet", "test", "test-v"} {
		t.Run(name, func(t *testing.T) { checkRecording(t, "go", name, goText) })
	}
	t.Run("test-json", func(t *testing.T) { checkRecording(t, "go", "test-json", goJSON) })
}

// The issue's example: go test ./... gives the failing test's file, relative
// to the project, its line, message, test and package.
func TestGoExampleLocation(t *testing.T) {
	rep := replay(t, loadRecording(t, "go", "test"), goText, 1)
	want := Problem{
		Severity: SeverityError,
		Message:  `Words("a b") = 3, want 2`,
		File:     "internal/parse/parse_test.go",
		Line:     7,
		Package:  "example.com/app/internal/parse",
		Test:     "TestWords",
	}
	if !slices.Contains(rep.Problems, want) {
		t.Errorf("problems = %+v, want %+v among them", rep.Problems, want)
	}
}

// The default, verbose and JSON forms of one run give the same problems.
func TestGoFormsAgree(t *testing.T) {
	text := replay(t, loadRecording(t, "go", "test"), goText, 1).Problems
	verbose := replay(t, loadRecording(t, "go", "test-v"), goText, 1).Problems
	events := replay(t, loadRecording(t, "go", "test-json"), goJSON, 1).Problems
	sorted := func(ps []Problem) []string {
		var out []string
		for _, p := range ps {
			out = append(out, fmt.Sprintf("%+v", p))
		}
		slices.Sort(out)
		return out
	}
	if !slices.Equal(sorted(text), sorted(verbose)) {
		t.Errorf("default and verbose differ:\n%v\n%v", sorted(text), sorted(verbose))
	}
	if !slices.Equal(sorted(text), sorted(events)) {
		t.Errorf("default and JSON differ:\n%v\n%v", sorted(text), sorted(events))
	}
}

// runGo feeds lines to a go run in a project with a module, and returns its
// report.
func runGo(t *testing.T, spec ast.ProblemsSpec, stdout, stderr string, failed bool) Report {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), "module example.com/app\n")
	writeFile(t, filepath.Join(root, "internal", "parse", "parse_test.go"), "package parse\n")
	r := Start(spec, Env{Dir: root, Root: root})
	_, _ = r.Stdout().Write([]byte(stdout))
	_, _ = r.Stderr().Write([]byte(stderr))
	return r.Finish(failed)
}

func TestGoCompilerForms(t *testing.T) {
	stderr := "# example.com/app/internal/parse [example.com/app/internal/parse.test]\n" +
		"internal/parse/parse.go:8:2: undefined: tokenz\n" +
		"vet: internal/parse/vet.go:3:1: thing does not implement Namer\n\thave name()\n\twant Name()\n" +
		"internal/parse/nocol.go:9: no column here\n" +
		"C:\\work\\app\\main.go:12:5: undefined: x\n" +
		"my dir/x.go:3:4: a space in the path\n" +
		"# [example.com/app/internal/parse]\n" +
		"internal/parse/parse.go:8:2: undefined: tokenz\n"
	rep := runGo(t, goText, "", stderr, true)
	pkg := "example.com/app/internal/parse"
	want := []Problem{
		{Severity: "error", File: "internal/parse/parse.go", Line: 8, Column: 2, Message: "undefined: tokenz", Package: pkg},
		{Severity: "error", File: "internal/parse/vet.go", Line: 3, Column: 1, Message: "thing does not implement Namer\nhave name()\nwant Name()", Package: pkg},
		{Severity: "error", File: "internal/parse/nocol.go", Line: 9, Message: "no column here", Package: pkg},
		{Severity: "error", File: `C:\work\app\main.go`, Line: 12, Column: 5, Message: "undefined: x", Package: pkg},
		// Not in the package's directory: the header does not name its package.
		{Severity: "error", File: "my dir/x.go", Line: 3, Column: 4, Message: "a space in the path"},
	}
	if os.PathSeparator == '\\' {
		// Absolute on Windows and outside the package's directory, so the
		// header does not name its package; elsewhere Rune cannot tell.
		want[3].Package = ""
	}
	if fmt.Sprint(rep.Problems) != fmt.Sprint(want) {
		t.Errorf("problems =\n%+v\nwant\n%+v", rep.Problems, want)
	}
	if !rep.Complete || rep.Fallback != "" {
		t.Errorf("complete %v, fallback %q", rep.Complete, rep.Fallback)
	}
}

func TestGoTestForms(t *testing.T) {
	pkg := "example.com/app/internal/parse"
	cases := []struct {
		name   string
		stdout string
		want   []Problem
	}{
		{
			"default form with a subtest and a continuation",
			"--- FAIL: TestA (0.00s)\n    --- FAIL: TestA/sub (0.00s)\n        parse_test.go:3: bad\n            more\n" +
				"--- FAIL: TestB (0.00s)\nFAIL\nFAIL\t" + pkg + "\t0.01s\n",
			[]Problem{
				{Severity: "error", File: "internal/parse/parse_test.go", Line: 3, Message: "bad\nmore", Package: pkg, Test: "TestA/sub"},
				{Severity: "error", Message: "test failed", Package: pkg, Test: "TestB"},
			},
		},
		{
			"verbose form drops the locations of a passing test",
			"=== RUN   TestA\n    parse_test.go:3: only a log\n--- PASS: TestA (0.00s)\n" +
				"=== RUN   TestB\n    parse_test.go:5: bad\n        more\n--- FAIL: TestB (0.00s)\n" +
				"=== RUN   TestC\n=== PAUSE TestC\n=== CONT  TestC\n    parse_test.go:7: late\n--- SKIP: TestC (0.00s)\n" +
				"FAIL\nFAIL\t" + pkg + "\t0.01s\n",
			[]Problem{{Severity: "error", File: "internal/parse/parse_test.go", Line: 5, Message: "bad\nmore", Package: pkg, Test: "TestB"}},
		},
		{
			"a panic has no location",
			"--- FAIL: TestP (0.00s)\npanic: boom [recovered]\n\ngoroutine 7 [running]:\n\t/abs/x_test.go:6 +0x29\nFAIL\t" + pkg + "\t0.01s\n",
			[]Problem{{Severity: "error", Message: "panic: boom [recovered]", Package: pkg, Test: "TestP"}},
		},
		{
			"a file the module does not have keeps its printed name",
			"--- FAIL: TestM (0.00s)\n    missing_test.go:4: gone\nFAIL\t" + pkg + "\t0.01s\n",
			[]Problem{{Severity: "error", File: "missing_test.go", Line: 4, Message: "gone", Package: pkg, Test: "TestM"}},
		},
		{
			"a package outside the module",
			"--- FAIL: TestO (0.00s)\n    parse_test.go:4: other\nFAIL\texample.com/other/parse\t0.01s\n",
			[]Problem{{Severity: "error", File: "parse_test.go", Line: 4, Message: "other", Package: "example.com/other/parse", Test: "TestO"}},
		},
		{
			"a failed package with no problem of its own",
			"ok  \texample.com/app/ok\t0.01s\nFAIL\t" + pkg + " [setup failed]\nFAIL\texample.com/app/main\t0.02s\n",
			[]Problem{
				{Severity: "error", Message: "package failed [setup failed]", Package: pkg},
				{Severity: "error", Message: "package failed", Package: "example.com/app/main"},
			},
		},
		{
			"no package line",
			"--- FAIL: TestN (0.00s)\n    parse_test.go:4: alone\n",
			[]Problem{{Severity: "error", File: "parse_test.go", Line: 4, Message: "alone", Test: "TestN"}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rep := runGo(t, goText, c.stdout, "", true)
			if fmt.Sprint(rep.Problems) != fmt.Sprint(c.want) {
				t.Errorf("problems =\n%+v\nwant\n%+v", rep.Problems, c.want)
			}
		})
	}
}

// go vet prints no header before a package's findings: an error whose file
// is not in the last header's package does not get that package.
func TestGoHeaderPackageOnlyForItsFiles(t *testing.T) {
	stderr := "# example.com/app/internal/broken\nvet: internal/broken/b.go:1:1: in broken\n" +
		"internal/vetme/v.go:8:14: in vetme\n" +
		"# example.com/elsewhere\n../x/y.go:1:1: unknown module\n"
	rep := runGo(t, goText, "", stderr, true)
	got := map[string]string{}
	for _, p := range rep.Problems {
		got[p.Message] = p.Package
	}
	want := map[string]string{"in broken": "example.com/app/internal/broken", "in vetme": "", "unknown module": "example.com/elsewhere"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("packages = %v, want %v", got, want)
	}
}

// A package that failed to build in stderr has its compiler errors; its
// [build failed] line in stdout adds nothing.
func TestGoBuildFailedPackageAcrossStreams(t *testing.T) {
	rep := runGo(t, goText, "FAIL\texample.com/app/x [build failed]\n", "# example.com/app/x\nx/x.go:1:1: bad\n", true)
	if len(rep.Problems) != 1 || rep.Problems[0].Message != "bad" || rep.Problems[0].Package != "example.com/app/x" {
		t.Errorf("problems = %+v", rep.Problems)
	}
}

// A test that logged a location and never finished (a timeout, a crash)
// makes the list incomplete instead of dropping it unseen.
func TestGoUnfinishedTest(t *testing.T) {
	pkg := "example.com/app/internal/parse"
	verbose := "=== RUN   TestHang\n    parse_test.go:5: got 1\npanic: test timed out after 1s\nFAIL\t" + pkg + "\t1.0s\n"
	rep := runGo(t, goText, verbose, "", true)
	if rep.Complete || !slices.Contains(rep.Warnings, goUnfinished) {
		t.Errorf("verbose: %+v", rep)
	}
	events := event("output", pkg, "TestHang", "    parse_test.go:5: got 1\n") + event("fail", pkg, "", "")
	rep = runGo(t, goJSON, events, "", true)
	if rep.Complete || !slices.Contains(rep.Warnings, goUnfinished) {
		t.Errorf("json: %+v", rep)
	}
	done := "=== RUN   TestOK\n    parse_test.go:5: log\n--- PASS: TestOK (0.00s)\nok  \t" + pkg + "\t0.1s\n"
	if rep := runGo(t, goText, done, "", false); !rep.Complete {
		t.Errorf("a finished test: %+v", rep)
	}
}

func TestGoPendingBound(t *testing.T) {
	var b strings.Builder
	b.WriteString("=== RUN   TestMany\n")
	for i := range maxPending + 5 {
		fmt.Fprintf(&b, "    parse_test.go:%d: log\n", i+1)
	}
	b.WriteString("--- FAIL: TestMany (0.00s)\nFAIL\texample.com/app/internal/parse\t0.1s\n")
	rep := runGo(t, goText, b.String(), "", true)
	if len(rep.Problems) != maxPending || rep.Complete || !slices.Contains(rep.Warnings, goTooManyPending) {
		t.Errorf("%d problems, complete %v, warnings %q", len(rep.Problems), rep.Complete, rep.Warnings)
	}
	// A passing test that logged past the bound costs nothing.
	b.Reset()
	b.WriteString("=== RUN   TestQuiet\n")
	for range maxPending + 5 {
		b.WriteString("    parse_test.go:1: log\n")
	}
	b.WriteString("--- PASS: TestQuiet (0.00s)\nok  \texample.com/app/internal/parse\t0.1s\n")
	if rep := runGo(t, goText, b.String(), "", false); len(rep.Problems) != 0 || !rep.Complete {
		t.Errorf("a passing test gave %+v", rep)
	}
}

// A test that lost its locations to the bound and never ended makes the list
// incomplete, and its loss ends with its package.
func TestGoPendingLossEndsWithPackage(t *testing.T) {
	var b strings.Builder
	b.WriteString("=== RUN   TestMany\n")
	for i := range maxPending {
		fmt.Fprintf(&b, "    parse_test.go:%d: log\n", i+1)
	}
	b.WriteString("=== RUN   TestLost\n    parse_test.go:1: lost\n--- PASS: TestMany (0.00s)\nFAIL\texample.com/app/a\t1.0s\n")
	rep := runGo(t, goText, b.String(), "", true)
	if rep.Complete || !slices.Contains(rep.Warnings, goTooManyPending) {
		t.Errorf("unfinished lost test: %+v", rep)
	}
	r := Start(goText, Env{Dir: t.TempDir(), Root: t.TempDir()})
	s := r.ad.(*goAdapter).streams[stdoutStream]
	s.lost["TestLost"] = true
	s.endPackage("example.com/app/a")
	if len(s.lost) != 0 {
		t.Errorf("lost = %v after the package line", s.lost)
	}
}

// A flood of compiler errors keeps 100 and counts the rest.
func TestGoFlood(t *testing.T) {
	var b strings.Builder
	for i := range 100000 {
		fmt.Fprintf(&b, "x.go:%d:1: error %d\n", i+1, i)
	}
	rep := runGo(t, goText, "", b.String(), true)
	if len(rep.Problems) != maxProblems || rep.Found != 100000 || rep.Complete {
		t.Errorf("%d problems, found %d, complete %v", len(rep.Problems), rep.Found, rep.Complete)
	}
}

// A compiler error printed twice, once for the package and once for its
// test variant, counts once: 60 distinct errors in 120 lines fit the bound.
func TestGoRepeatsWithinTheBound(t *testing.T) {
	var b strings.Builder
	for _, header := range []string{"# example.com/app", "# example.com/app [example.com/app.test]"} {
		b.WriteString(header + "\n")
		for i := range 60 {
			fmt.Fprintf(&b, "x.go:%d:1: error %d\n", i+1, i)
		}
	}
	rep := runGo(t, goText, "", b.String(), true)
	if len(rep.Problems) != 60 || rep.Found != 60 || !rep.Complete || len(rep.Warnings) != 0 {
		t.Errorf("%d problems, found %d, complete %v, warnings %q", len(rep.Problems), rep.Found, rep.Complete, rep.Warnings)
	}
}

// Past the bound, a repeat of a held problem is not counted, and a new one
// is counted once however often it is printed.
func TestGoRepeatsPastTheBound(t *testing.T) {
	var b strings.Builder
	for i := range maxProblems {
		fmt.Fprintf(&b, "x.go:%d:1: error %d\n", i+1, i)
	}
	for i := range 50 {
		fmt.Fprintf(&b, "x.go:%d:1: error %d\n", i+1, i)
	}
	rep := runGo(t, goText, "", b.String(), true)
	if len(rep.Problems) != maxProblems || rep.Found != maxProblems || !rep.Complete {
		t.Errorf("repeats: %d problems, found %d, complete %v", len(rep.Problems), rep.Found, rep.Complete)
	}
	b.WriteString(strings.Repeat("y.go:1:1: one more\n", 3))
	rep = runGo(t, goText, "", b.String(), true)
	if len(rep.Problems) != maxProblems || rep.Found != maxProblems+1 || rep.Complete {
		t.Errorf("one more: %d problems, found %d, complete %v", len(rep.Problems), rep.Found, rep.Complete)
	}
}

// Two locations with the same first line and different continuation lines
// are two problems: a held location is compared only once it is complete.
func TestGoRepeatSettledWhenComplete(t *testing.T) {
	out := "--- FAIL: TestA (0.00s)\n" +
		"    a_test.go:10: mismatch\n        got 1\n" +
		"    a_test.go:10: mismatch\n        got 2\n" +
		"    a_test.go:10: mismatch\n        got 2\n" +
		"FAIL\nFAIL\texample.com/app\t0.01s\n"
	rep := runGo(t, goText, out, "", true)
	var msgs []string
	for _, p := range rep.Problems {
		msgs = append(msgs, p.Message)
	}
	if want := []string{"mismatch\ngot 1", "mismatch\ngot 2"}; !slices.Equal(msgs, want) || rep.Found != 2 || !rep.Complete {
		t.Errorf("messages %q, found %d, complete %v", msgs, rep.Found, rep.Complete)
	}
}

func event(action, pkg, test, output string) string {
	return fmt.Sprintf(`{"Action":%q,"Package":%q,"Test":%q,"Output":%q}`, action, pkg, test, output) + "\n"
}

// Events of two packages and two tests interleaved line by line keep their
// own package and test.
func TestGoJSONInterleaved(t *testing.T) {
	a, b := "example.com/app/internal/parse", "example.com/other/b"
	stdout := event("output", a, "TestA", "    parse_test.go:3: from a\n") +
		event("output", b, "TestB", "    b_test.go:5: from b\n") +
		event("output", a, "TestA", "        more a\n") +
		event("output", b, "TestB", "        more b\n") +
		event("fail", b, "TestB", "") +
		event("fail", a, "TestA", "") +
		event("fail", a, "", "") + event("fail", b, "", "")
	rep := runGo(t, goJSON, stdout, "", true)
	want := []Problem{
		{Severity: "error", File: "b_test.go", Line: 5, Message: "from b\nmore b", Package: b, Test: "TestB"},
		{Severity: "error", File: "internal/parse/parse_test.go", Line: 3, Message: "from a\nmore a", Package: a, Test: "TestA"},
	}
	if fmt.Sprint(rep.Problems) != fmt.Sprint(want) || !rep.Complete {
		t.Errorf("problems =\n%+v\nwant\n%+v (complete %v)", rep.Problems, want, rep.Complete)
	}
}

func TestGoJSONEvents(t *testing.T) {
	pkg := "example.com/app/internal/parse"
	stdout := `{"ImportPath":"example.com/app/x [example.com/app/x.test]","Action":"build-output","Output":"# example.com/app/x\n"}` + "\n" +
		`{"ImportPath":"example.com/app/x [example.com/app/x.test]","Action":"build-output","Output":"x/x.go:1:2: bad\n"}` + "\n" +
		`{"ImportPath":"example.com/app/x [example.com/app/x.test]","Action":"build-output","Output":"\t\tdetail\n"}` + "\n" +
		`{"ImportPath":"example.com/app/x [example.com/app/x.test]","Action":"build-fail"}` + "\n" +
		`{"ImportPath":"example.com/app/y","Action":"build-output","Output":"y/y.go:3:4: unfinished\n"}` + "\n" +
		event("output", pkg, "TestPass", "    parse_test.go:1: log only\n") + event("pass", pkg, "TestPass", "") +
		event("output", pkg, "TestSkip", "    parse_test.go:1: skipped\n") + event("skip", pkg, "TestSkip", "") +
		event("output", pkg, "TestP", "panic: boom\n") + event("fail", pkg, "TestP", "") +
		event("output", pkg, "TestNone", "=== RUN   TestNone\n") + event("fail", pkg, "TestNone", "") +
		event("fail", pkg, "TestT/sub", "") + event("fail", pkg, "TestT", "") +
		event("output", "example.com/app/init", "", "panic: in init\n") +
		`{"Action":"fail","Package":"example.com/app/z","FailedBuild":"example.com/app/z"}` + "\n" +
		"plain text line\n" +
		"{not json\n"
	rep := runGo(t, goJSON, stdout, "", true)
	want := []Problem{
		{Severity: "error", File: "x/x.go", Line: 1, Column: 2, Message: "bad\ndetail", Package: "example.com/app/x"},
		{Severity: "error", Message: "panic: boom", Package: pkg, Test: "TestP"},
		{Severity: "error", Message: "test failed", Package: pkg, Test: "TestNone"},
		{Severity: "error", Message: "test failed", Package: pkg, Test: "TestT/sub"},
		{Severity: "error", Message: "panic: in init", Package: "example.com/app/init"},
		{Severity: "error", File: "y/y.go", Line: 3, Column: 4, Message: "unfinished", Package: "example.com/app/y"},
		{Severity: "error", Message: "package failed [build failed]", Package: "example.com/app/z"},
	}
	if fmt.Sprint(rep.Problems) != fmt.Sprint(want) {
		t.Errorf("problems =\n%+v\nwant\n%+v", rep.Problems, want)
	}
	if rep.Complete || !slices.Contains(rep.Warnings, `1 line that starts with "{" is not a go test -json event`) {
		t.Errorf("warnings = %q", rep.Warnings)
	}
}

// Without events the warning names the flag; the text is still read.
func TestGoJSONWithoutEvents(t *testing.T) {
	rep := runGo(t, goJSON, "--- FAIL: TestX (0.00s)\n    parse_test.go:2: text\nFAIL\texample.com/app/internal/parse\t0.1s\n", "", true)
	if len(rep.Problems) != 1 || rep.Problems[0].File != "internal/parse/parse_test.go" {
		t.Errorf("problems = %+v", rep.Problems)
	}
	if rep.Complete || !slices.Contains(rep.Warnings, goNoEvents) || rep.Fallback == "" {
		t.Errorf("report = %+v", rep)
	}
	two := runGo(t, goJSON, "{x\n{y\n"+event("pass", "p", "", ""), "", false)
	if !slices.Contains(two.Warnings, `2 lines that start with "{" are not go test -json events`) {
		t.Errorf("warnings = %q", two.Warnings)
	}
}

func TestGoJSONPendingBound(t *testing.T) {
	pkg := "example.com/app/internal/parse"
	var b strings.Builder
	for i := range maxPending + 3 {
		b.WriteString(event("output", pkg, "TestMany", fmt.Sprintf("    parse_test.go:%d: log\n", i+1)))
	}
	b.WriteString(event("fail", pkg, "TestMany", ""))
	rep := runGo(t, goJSON, b.String(), "", true)
	if len(rep.Problems) != maxPending || !slices.Contains(rep.Warnings, goTooManyPending) {
		t.Errorf("%d problems, warnings %q", len(rep.Problems), rep.Warnings)
	}
}

func TestGoPackage(t *testing.T) {
	for in, want := range map[string]string{
		"example.com/a":                           "example.com/a",
		"[example.com/a]":                         "example.com/a",
		"example.com/a [example.com/a.test]":      "example.com/a",
		" example.com/a ":                         "example.com/a",
		"example.com/a_test [example.com/a.test]": "example.com/a_test",
	} {
		if got := goPackage(in); got != want {
			t.Errorf("goPackage(%q) = %q, want %q", in, got, want)
		}
	}
}

// Past maxPending failed tests before a package line, the rest are not
// listed, and the report says so instead of claiming to be complete.
func TestGoFailedTestsPastTheBound(t *testing.T) {
	failures := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "--- FAIL: Test%d (0.00s)\n", i)
		}
		return b.String() + "FAIL\texample.com/app/internal/parse\t0.1s\n"
	}
	rep := runGo(t, goText, failures(maxPending), "", true)
	if len(rep.Problems) != maxPending || !rep.Complete {
		t.Errorf("%d failed: %d problems, complete %v, warnings %q", maxPending, len(rep.Problems), rep.Complete, rep.Warnings)
	}
	rep = runGo(t, goText, failures(maxPending+50), "", true)
	if len(rep.Problems) != maxPending || rep.Complete || !slices.Contains(rep.Warnings, goTooManyFailed) {
		t.Errorf("%d failed: %d problems, complete %v, warnings %q", maxPending+50, len(rep.Problems), rep.Complete, rep.Warnings)
	}
}

// goRun starts a go run and returns it with its adapter.
func goRun(t *testing.T, spec ast.ProblemsSpec) (*Run, *goAdapter) {
	t.Helper()
	r := Start(spec, Env{Dir: t.TempDir(), Root: t.TempDir()})
	return r, r.ad.(*goAdapter)
}

// The state the adapter keeps for packages and tests stays within
// maxTracked however many the output names, and the report says when it
// was reached.
func TestGoTrackedBound(t *testing.T) {
	over := maxTracked + 10
	incomplete := func(t *testing.T, rep Report) {
		t.Helper()
		if rep.Complete || !slices.Contains(rep.Warnings, goTooManyTracked) {
			t.Errorf("complete %v, warnings %q", rep.Complete, rep.Warnings)
		}
	}
	t.Run("failed packages", func(t *testing.T) {
		r, a := goRun(t, goText)
		var b strings.Builder
		for i := range over {
			fmt.Fprintf(&b, "FAIL\texample.com/p%d [build failed]\nFAIL\texample.com/p%d [build failed]\n", i, i)
		}
		_, _ = r.Stdout().Write([]byte(b.String()))
		if len(a.failedPkgs) != maxTracked || len(a.failedSet) != maxTracked || a.failedPkgs[1].pkg != "example.com/p1" {
			t.Errorf("%d failed packages, %d in the set", len(a.failedPkgs), len(a.failedSet))
		}
		incomplete(t, r.Finish(true))
	})
	t.Run("packages with a problem", func(t *testing.T) {
		r, a := goRun(t, goJSON)
		var b strings.Builder
		for i := range over {
			b.WriteString(event("output", fmt.Sprintf("example.com/p%d", i), "", "panic: boom\n"))
		}
		_, _ = r.Stdout().Write([]byte(b.String()))
		if len(a.pkgHasProblem) != maxTracked || !a.pkgHasProblem["example.com/p0"] {
			t.Errorf("%d packages marked", len(a.pkgHasProblem))
		}
		if rep := r.Finish(true); len(rep.Problems) != maxProblems || rep.Found != over {
			t.Errorf("%d problems, found %d", len(rep.Problems), rep.Found)
		}
	})
	t.Run("tests", func(t *testing.T) {
		r, a := goRun(t, goJSON)
		var b strings.Builder
		for i := range over {
			b.WriteString(event("output", "example.com/p", fmt.Sprintf("Test%d", i), "    p_test.go:1: log\n"))
		}
		_, _ = r.Stdout().Write([]byte(b.String()))
		if len(a.tests) != maxTracked {
			t.Errorf("%d tests followed", len(a.tests))
		}
		incomplete(t, r.Finish(true))
	})
	t.Run("plain test output", func(t *testing.T) {
		r, a := goRun(t, goJSON)
		var b strings.Builder
		for i := range over {
			b.WriteString(event("output", "example.com/p", fmt.Sprintf("Test%d", i), "=== RUN   Test\nplain log\n"))
		}
		_, _ = r.Stdout().Write([]byte(b.String()))
		if len(a.tests) != 0 {
			t.Errorf("%d tests followed for plain output", len(a.tests))
		}
		if rep := r.Finish(false); !rep.Complete {
			t.Errorf("warnings %q", rep.Warnings)
		}
	})
	t.Run("builds", func(t *testing.T) {
		r, a := goRun(t, goJSON)
		var b strings.Builder
		for i := range over {
			fmt.Fprintf(&b, `{"Action":"build-output","ImportPath":"example.com/p%d","Output":"x.go:1:1: e\n"}`+"\n", i)
		}
		_, _ = r.Stdout().Write([]byte(b.String()))
		if len(a.builds) != maxTracked {
			t.Errorf("%d builds followed", len(a.builds))
		}
		incomplete(t, r.Finish(true))
	})
	t.Run("lost locations", func(t *testing.T) {
		r, a := goRun(t, goText)
		var b strings.Builder
		b.WriteString("=== RUN   TestMany\n")
		for i := range maxPending {
			fmt.Fprintf(&b, "    parse_test.go:%d: log\n", i+1)
		}
		for i := range over {
			fmt.Fprintf(&b, "=== RUN   TestLost%d\n    parse_test.go:1: lost\n    parse_test.go:2: lost\n", i)
		}
		_, _ = r.Stdout().Write([]byte(b.String()))
		if n := len(a.streams[stdoutStream].lost); n != maxTracked {
			t.Errorf("%d lost tests remembered", n)
		}
		incomplete(t, r.Finish(true))
	})
}

func TestGoRoom(t *testing.T) {
	r, a := goRun(t, goText)
	if !a.room(0) || !a.room(maxTracked-1) || len(r.warnings) != 0 {
		t.Errorf("below the bound: warnings %q", r.warnings)
	}
	if a.room(maxTracked) || a.room(maxTracked+1) || !slices.Equal(r.warnings, []string{goTooManyTracked}) || !a.overTracked {
		t.Errorf("at the bound: warnings %q", r.warnings)
	}
}

func TestGoTestState(t *testing.T) {
	_, a := goRun(t, goJSON)
	k := goTestKey{"example.com/p", "TestA"}
	first := a.test(k)
	if first == nil || a.test(k) != first || len(a.tests) != 1 {
		t.Fatalf("test(%v) = %p, then %p", k, first, a.test(k))
	}
	for i := range maxTracked - 1 {
		a.tests[goTestKey{"example.com/p", fmt.Sprint(i)}] = &goTest{}
	}
	if a.test(goTestKey{"example.com/p", "TestB"}) != nil || a.test(k) != first {
		t.Error("a test past the bound was followed, or a followed one lost")
	}
}

// Past the bound a panic is still listed, and a failed subtest's parent,
// which cannot be marked, adds its own "test failed".
func TestGoTestOutputPastTheBound(t *testing.T) {
	r, a := goRun(t, goJSON)
	for i := range maxTracked {
		a.tests[goTestKey{"example.com/p", fmt.Sprint(i)}] = &goTest{}
	}
	a.testOutput(goTestKey{"example.com/p", "TestP"}, "panic: boom")
	a.testFailed(goTestKey{"example.com/q", "TestQ/sub"})
	a.testFailed(goTestKey{"example.com/q", "TestQ"})
	var got []string
	for _, p := range r.problems {
		got = append(got, p.Test+": "+p.Message)
	}
	want := []string{"TestP: panic: boom", "TestQ/sub: test failed", "TestQ: test failed"}
	if !slices.Equal(got, want) || len(a.tests) != maxTracked {
		t.Errorf("problems %q, %d tests", got, len(a.tests))
	}
}
