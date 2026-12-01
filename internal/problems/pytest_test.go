package problems

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rune-task-runner/rune/internal/ast"
)

var (
	pytestText       = ast.ProblemsSpec{Adapter: "pytest", Format: "text"}
	pytestWithReport = ast.ProblemsSpec{Adapter: "pytest", Format: "text", Report: "build/junit.xml"}
)

func TestPytestRecordings(t *testing.T) {
	for _, name := range []string{"text", "collect"} {
		t.Run(name, func(t *testing.T) { checkRecording(t, "pytest", name, pytestText) })
	}
	t.Run("junit", func(t *testing.T) { checkRecording(t, "pytest", "junit", pytestWithReport) })
	t.Run("collect-junit", func(t *testing.T) { checkRecording(t, "pytest", "collect-junit", pytestWithReport) })
}

// The text and the JUnit report of one run give the same messages and
// locations; the report names the test by class and name.
func TestPytestFormsAgree(t *testing.T) {
	text := replay(t, loadRecording(t, "pytest", "text"), pytestText, 1).Problems
	report := replay(t, loadRecording(t, "pytest", "junit"), pytestWithReport, 1).Problems
	if len(text) != 4 || len(report) != 4 {
		t.Fatalf("text %d problems, report %d", len(text), len(report))
	}
	for i := range text {
		a, b := text[i], report[i]
		if a.Message != b.Message || a.File != b.File || a.Line != b.Line || a.Code != b.Code {
			t.Errorf("problem %d: text %+v, report %+v", i, a, b)
		}
	}
	if report[1].Test != "tests.test_app.TestMath.test_div_zero" || text[1].Test != "tests/test_app.py::TestMath::test_div_zero" {
		t.Errorf("tests: %q, %q", text[1].Test, report[1].Test)
	}
}

func TestPytestTextForms(t *testing.T) {
	out := "=================== FAILURES ===================\n" +
		"___________________ test_x ___________________\n" +
		"E   first\n" +
		"E     indented more\n" +
		"helpers.py:3: in helper\n" +
		"C:\\work\\t\\test_x.py:9: ValueError\n" +
		"----------- Captured stdout call -----------\n" +
		"other.py:1: NotALocation\n" +
		"E   not the message\n" +
		"___________________ test_x ___________________\n" +
		"no E lines here\n" +
		"=================== ERRORS ===================\n" +
		"____________ ERROR at setup of test_y ____________\n" +
		"E       fixture 'db' not found\n" +
		"t/test_y.py:4\n" +
		"=========== short test summary info ===========\n" +
		"FAILED t/test_x.py::test_x - first\n" +
		"FAILED t/other.py::test_x\n" +
		"ERROR t/test_y.py::test_y - fixture 'db' not found\n" +
		"ERROR t/test_z.py - ImportError: x\n" +
		"FAILED t/test_w.py::test_w[a - b] - AssertionError: assert 1 - 2\n" +
		"=========== 2 failed, 1 error in 0.1s ===========\n" +
		"FAILED after the summary\n"
	rep := runLines(t, pytestText, out, "E   on stderr\n", true)
	want := []Problem{
		{Severity: "error", Message: "first\n  indented more", Code: "ValueError", File: `C:\work\t\test_x.py`, Line: 9, Test: "t/test_x.py::test_x"},
		{Severity: "error", Message: "test failed", Test: "t/other.py::test_x"},
		{Severity: "error", Message: "fixture 'db' not found", Test: "t/test_y.py::test_y"},
		{Severity: "error", Message: "ImportError: x", File: "t/test_z.py"},
		{Severity: "error", Message: "AssertionError: assert 1 - 2", Test: "t/test_w.py::test_w[a - b]"},
	}
	if fmt.Sprint(rep.Problems) != fmt.Sprint(want) {
		t.Errorf("problems =\n%+v\nwant\n%+v", rep.Problems, want)
	}
	// Without a summary, the block names the test as its header does.
	rep = runLines(t, pytestText, "=== FAILURES ===\n___ TestA.test_b ___\nE   m\nt.py:2: AssertionError\n=== 1 failed ===\n", "", true)
	if len(rep.Problems) != 1 || rep.Problems[0].Test != "TestA.test_b" || rep.Problems[0].File != "t.py" {
		t.Errorf("problems = %+v", rep.Problems)
	}
	// An ERROR line with no message names its kind.
	rep = runLines(t, pytestText, "=== short test summary info ===\nERROR t/test_q.py::test_q\n", "", true)
	if len(rep.Problems) != 1 || rep.Problems[0].Message != "error" {
		t.Errorf("problems = %+v", rep.Problems)
	}
}

func TestSplitSummary(t *testing.T) {
	cases := []struct{ in, nodeid, msg string }{
		{"a.py::t - m", "a.py::t", "m"},
		{"a.py::t", "a.py::t", ""},
		{"a.py::t[x - y] - m - n", "a.py::t[x - y]", "m - n"},
		{"a.py::t[[a - b]] - m", "a.py::t[[a - b]]", "m"},
		{"a.py::t] - m", "a.py::t]", "m"},
	}
	for _, c := range cases {
		if nodeid, msg := splitSummary(c.in); nodeid != c.nodeid || msg != c.msg {
			t.Errorf("splitSummary(%q) = %q, %q", c.in, nodeid, msg)
		}
	}
}

func TestPytestInvalidReportWarning(t *testing.T) {
	root := t.TempDir()
	rep := reportRun(t, root, func() { writeFile(t, filepath.Join(root, "build", "junit.xml"), "<a><b></a>") })
	if len(rep.Warnings) != 1 || !strings.HasPrefix(rep.Warnings[0], "the report build/junit.xml is not valid JUnit XML: ") {
		t.Errorf("warnings = %q", rep.Warnings)
	}
}

// The XML decoder's error quotes the element names it read from a file no
// stream masker saw: the warning is masked.
func TestPytestInvalidReportWarningMasked(t *testing.T) {
	root := t.TempDir()
	rep := reportRun(t, root, func() { writeFile(t, filepath.Join(root, "build", "junit.xml"), "<s3cr3t><b></s3cr3t>") })
	if len(rep.Warnings) != 1 || strings.Contains(rep.Warnings[0], "s3cr3t") || !strings.Contains(rep.Warnings[0], "***") {
		t.Errorf("warnings = %q", rep.Warnings)
	}
}

func TestPytestBlockFlood(t *testing.T) {
	var b strings.Builder
	b.WriteString("=== FAILURES ===\n")
	for i := range maxProblems + 3 {
		fmt.Fprintf(&b, "___ test_%d ___\nE   m\n", i)
	}
	b.WriteString("=== short test summary info ===\n")
	for i := range maxProblems + 3 {
		fmt.Fprintf(&b, "FAILED x.py::test_%d - m\n", i)
	}
	// The summary lines of the dropped blocks are not counted again.
	rep := runLines(t, pytestText, b.String(), "", true)
	if len(rep.Problems) != maxProblems || rep.Found != maxProblems+3 || rep.Complete {
		t.Errorf("%d problems, found %d", len(rep.Problems), rep.Found)
	}
}

// reportRun starts a run with a report, lets write change the project, and
// returns the report.
func reportRun(t *testing.T, root string, write func()) Report {
	t.Helper()
	r := Start(pytestWithReport, Env{Dir: root, Root: root, Mask: func(s string) string { return strings.ReplaceAll(s, "s3cr3t", "***") }})
	write()
	return r.Finish(true)
}

const junitDoc = `<?xml version="1.0"?><testsuites><testsuite><testcase classname="t.test_a" name="test_s3cr3t"><failure message="assert s3cr3t">E   assert s3cr3t
t/test_a.py:3: AssertionError</failure></testcase><testcase classname="t" name="test_ok"/></testsuite></testsuites>`

func TestPytestReportFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "build", "junit.xml")
	rep := reportRun(t, root, func() { writeFile(t, path, junitDoc) })
	want := []Problem{{Severity: "error", Message: "assert ***", Code: "AssertionError", File: "t/test_a.py", Line: 3, Test: "t.test_a.test_***"}}
	if fmt.Sprint(rep.Problems) != fmt.Sprint(want) || !rep.Complete {
		t.Errorf("report = %+v", rep)
	}

	// Left from an earlier run, untouched: not read.
	rep = reportRun(t, root, func() {})
	if len(rep.Problems) != 0 || !slices.ContainsFunc(rep.Warnings, func(w string) bool {
		return strings.Contains(w, "was not written during this run; run pytest with --junitxml=build/junit.xml")
	}) {
		t.Errorf("stale report = %+v", rep)
	}

	// Rewritten: read.
	rep = reportRun(t, root, func() {
		writeFile(t, path, strings.Replace(junitDoc, "t/test_a.py:3", "t/test_a.py:4", 1))
		later := time.Now().Add(2 * time.Second)
		_ = os.Chtimes(path, later, later)
	})
	if len(rep.Problems) != 1 || rep.Problems[0].Line != 4 {
		t.Errorf("rewritten report = %+v", rep)
	}

	// Rewritten with the same size within the same tick of a coarse clock:
	// read, as its content changed.
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	rep = reportRun(t, root, func() {
		writeFile(t, path, strings.Replace(junitDoc, "t/test_a.py:3", "t/test_a.py:5", 1))
		_ = os.Chtimes(path, before.ModTime(), before.ModTime())
	})
	if len(rep.Problems) != 1 || rep.Problems[0].Line != 5 {
		t.Errorf("report rewritten within the tick = %+v", rep)
	}
}

func TestPytestReportUnchanged(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "r.xml"), "old")
	fi, err := os.Stat(filepath.Join(root, "r.xml"))
	if err != nil {
		t.Fatal(err)
	}
	rep := newPytestReport(Env{Dir: root, Root: root}, "r.xml")
	if !rep.summed || !rep.unchanged(fi, []byte("old")) || rep.unchanged(fi, []byte("new")) {
		t.Errorf("summed %v, unchanged old %v, new %v", rep.summed, rep.unchanged(fi, []byte("old")), rep.unchanged(fi, []byte("new")))
	}
	// Not read before (it was not a regular file): time and size decide.
	rep.summed = false
	if !rep.unchanged(fi, []byte("new")) {
		t.Error("same time and size, not read before: changed")
	}
	if (&pytestReport{}).unchanged(fi, nil) {
		t.Error("a report that did not exist before is unchanged")
	}
}

func TestPytestReportRefused(t *testing.T) {
	cases := map[string]func(t *testing.T, root string){
		"missing": func(t *testing.T, root string) {},
		"a directory": func(t *testing.T, root string) {
			if err := os.MkdirAll(filepath.Join(root, "build", "junit.xml"), 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"a link out of the project": func(t *testing.T, root string) {
			outside := filepath.Join(t.TempDir(), "secret.xml")
			writeFile(t, outside, junitDoc)
			if err := os.MkdirAll(filepath.Join(root, "build"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(root, "build", "junit.xml")); err != nil {
				t.Skipf("no symbolic links: %v", err)
			}
		},
		"invalid XML": func(t *testing.T, root string) {
			writeFile(t, filepath.Join(root, "build", "junit.xml"), "<testsuites><testcase classname=")
		},
		"too large": func(t *testing.T, root string) {
			var big strings.Builder
			big.WriteString("<testsuites>")
			for i := range 60000 {
				fmt.Fprintf(&big, `<testcase classname="c" name="n%d"><failure message="m">x.py:1: E</failure></testcase>`, i)
			}
			big.WriteString("</testsuites>")
			writeFile(t, filepath.Join(root, "build", "junit.xml"), big.String())
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			rep := reportRun(t, root, func() { setup(t, root) })
			if rep.Complete || len(rep.Warnings) == 0 {
				t.Errorf("report = %+v", rep)
			}
			if name == "a link out of the project" && len(rep.Problems) != 0 {
				t.Errorf("read a file outside the project: %+v", rep.Problems)
			}
			if name == "too large" && (len(rep.Problems) != maxProblems || !slices.Contains(rep.Warnings, "the report build/junit.xml passed 4194304 bytes; problems after that point are not listed")) {
				t.Errorf("too large: %d problems, warnings %q", len(rep.Problems), rep.Warnings)
			}
		})
	}
}

// A task whose directory is outside the project reads no report.
func TestPytestReportOutsideProject(t *testing.T) {
	root := t.TempDir()
	dir := t.TempDir()
	r := Start(pytestWithReport, Env{Dir: dir, Root: root})
	writeFile(t, filepath.Join(dir, "build", "junit.xml"), junitDoc)
	rep := r.Finish(true)
	if len(rep.Problems) != 0 || len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "is not a regular file inside the project") {
		t.Errorf("report = %+v", rep)
	}
}

// A named pipe in the report's place cannot stall the call.
func TestPytestReportPipe(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no named pipes in the file system")
	}
	root := t.TempDir()
	rep := reportRun(t, root, func() {
		if err := os.MkdirAll(filepath.Join(root, "build"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := mkfifo(filepath.Join(root, "build", "junit.xml")); err != nil {
			t.Skipf("mkfifo: %v", err)
		}
	})
	if len(rep.Problems) != 0 || rep.Complete {
		t.Errorf("report = %+v", rep)
	}
}

// A project directory that is gone when the body ends reads no report.
// A named pipe in place of the report before the body neither stalls the
// start, which hashes what was there, nor counts as the report.
func TestPytestReportPipeBefore(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no named pipes in the file system")
	}
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := mkfifo(filepath.Join(root, "build", "junit.xml")); err != nil {
		t.Skipf("mkfifo: %v", err)
	}
	done := make(chan Report, 1)
	go func() { done <- reportRun(t, root, func() {}) }()
	select {
	case rep := <-done:
		if len(rep.Problems) != 0 || !slices.ContainsFunc(rep.Warnings, func(w string) bool { return strings.Contains(w, "is not a regular file") }) {
			t.Errorf("report = %+v", rep)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the run waited for a writer")
	}
}

func TestPytestReportProjectGone(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	rep := reportRun(t, root, func() {
		if err := os.RemoveAll(root); err != nil {
			t.Fatal(err)
		}
	})
	if len(rep.Warnings) != 1 || !strings.Contains(rep.Warnings[0], "is not a regular file inside the project") {
		t.Errorf("warnings = %q", rep.Warnings)
	}
}
