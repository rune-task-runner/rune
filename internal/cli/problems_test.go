package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/eval"
	"github.com/rune-task-runner/rune/internal/problems"
	"github.com/rune-task-runner/rune/internal/runtime/scheduler"
	"github.com/rune-task-runner/rune/mcpserver"
)

// Spec 063: [problems] through the real adapter, scheduler and masking. The
// bodies print what the tools would, with shell builtins, so they run on
// every OS.

// problemsAdapter is adapterFor with the task's directory inside the project,
// as it is in a real load.
func problemsAdapter(t *testing.T, src string) *mcpAdapter {
	t.Helper()
	a := adapterFor(t, src)
	a.workDir = a.root
	return a
}

func onlyReport(t *testing.T, res mcpserver.Result) mcpserver.ProblemReport {
	t.Helper()
	if res.Problems == nil || len(res.Problems.Reports) != 1 {
		t.Fatalf("problems = %+v, want one report", res.Problems)
	}
	return res.Problems.Reports[0]
}

// FR-006: a parsed task's report names it and holds what its body printed.
func TestProblemsReportOfACall(t *testing.T) {
	a := problemsAdapter(t, "[problems(\"go\")]\nbuild:\n    @echo 'main.go:3:5: undefined: x' >&2\n    @exit 1\n")
	res := callTask(t, a, "build")
	rep := onlyReport(t, res)
	want := mcpserver.Problem{Message: "undefined: x", Severity: "error", File: "main.go", Line: 3, Column: 5}
	if rep.Task != "build" || rep.Adapter != "go" || rep.Format != "text" || rep.Version != 1 || len(rep.Problems) != 1 || rep.Problems[0] != want {
		t.Errorf("report = %+v", rep)
	}
	if res.ExitCode != 1 || !strings.Contains(res.Stderr, "main.go:3:5: undefined: x") {
		t.Errorf("exit %d, stderr %q", res.ExitCode, res.Stderr)
	}
}

// FR-006: only the parsed task's own output is read, never another task's
// or Rune's.
func TestProblemsReadOnlyTheTasksOwnOutput(t *testing.T) {
	a := problemsAdapter(t, "[problems(\"go\")]\ncheck: noisy\n    @echo checked\nnoisy:\n    @echo 'main.go:1:1: from another task' >&2\n")
	rep := onlyReport(t, callTask(t, a, "check"))
	if rep.Task != "check" || len(rep.Problems) != 0 || rep.Found != 0 || !rep.Complete {
		t.Errorf("report = %+v", rep)
	}
}

// FR-029: a call that parses no task has no problems.
func TestProblemsAbsentWithoutTheAttribute(t *testing.T) {
	a := problemsAdapter(t, "build:\n    @echo 'main.go:3:5: undefined: x' >&2\n    @exit 1\n")
	if res := callTask(t, a, "build"); res.Problems != nil {
		t.Errorf("problems = %+v", res.Problems)
	}
}

// FR-008: the output is masked before it is read.
func TestProblemsMasked(t *testing.T) {
	const secret = "Zq7Lw9Xk2Vb5Nm8Rt4Yp6Hs3"
	a := problemsAdapter(t, "[problems(\"go\")]\nleak:\n    @echo \"$MY_API_TOKEN/main.go:3:5: token=$MY_API_TOKEN\" >&2\n    @exit 1\n")
	a.baseEnv = []string{"MY_API_TOKEN=" + secret}
	a.maskSet = deriveMaskSet(a.baseEnv, a.tasks, nil, nil)
	res := callTask(t, a, "leak")
	b, _ := json.Marshal(res.Problems)
	if strings.Contains(string(b), secret) {
		t.Errorf("the report holds the secret: %s", b)
	}
	rep := onlyReport(t, res)
	if len(rep.Problems) != 1 || rep.Problems[0].Message != "token=***" || rep.Problems[0].File != "***/main.go" {
		t.Errorf("problems = %+v", rep.Problems)
	}
}

// A cache hit runs no body and has no report.
func TestProblemsCacheHitHasNoReport(t *testing.T) {
	a := problemsAdapter(t, "[cache(inputs=[\"in.txt\"]), problems(\"go\")]\nbuild:\n    @echo 'main.go:1:1: m' >&2\n")
	if err := os.WriteFile(filepath.Join(a.root, "in.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if res := callTask(t, a, "build"); res.Problems == nil {
		t.Fatal("the first run has no report")
	}
	if res := callTask(t, a, "build"); res.Problems != nil {
		t.Errorf("a cache hit has a report: %+v", res.Problems)
	}
}

// A || failure hook with [problems] is parsed like any body of the call.
func TestProblemsOfAFailureHook(t *testing.T) {
	a := problemsAdapter(t, "test: || diagnose\n    @exit 1\n[problems(\"go\")]\ndiagnose:\n    @echo 'main.go:2:1: found by the hook'\n")
	res := callTask(t, a, "test")
	rep := onlyReport(t, res)
	if rep.Task != "diagnose" || len(rep.Problems) != 1 || rep.Problems[0].Message != "found by the hook" {
		t.Errorf("report = %+v", rep)
	}
	if !strings.Contains(res.FixSuggestion, "found by the hook") {
		t.Errorf("fix suggestion = %q", res.FixSuggestion)
	}
}

// FR-012: a relative path is read from the directory the body ran in.
func TestProblemsWorkingDirectory(t *testing.T) {
	a := problemsAdapter(t, "[working-directory(\"sub\"), problems(\"go\")]\nin-sub:\n    @echo 'x.go:3:1: m'\n[no-cd, problems(\"go\")]\nhere:\n    @echo 'y.go:4:1: m'\n")
	if err := os.MkdirAll(filepath.Join(a.root, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if rep := onlyReport(t, callTask(t, a, "in-sub")); len(rep.Problems) != 1 || rep.Problems[0].File != "sub/x.go" {
		t.Errorf("working-directory: %+v", rep.Problems)
	}
	if rep := onlyReport(t, callTask(t, a, "here")); len(rep.Problems) != 1 || rep.Problems[0].File != "y.go" {
		t.Errorf("no-cd: %+v", rep.Problems)
	}
}

// FR-025: the exit code, the streams and the error flag are those of the
// same task without the attribute.
func TestProblemsKeepTheOutcome(t *testing.T) {
	bodies := map[string]string{
		"fails, nothing recognised": "    @echo noise\n    @exit 2\n",
		"succeeds with an error":    "    @echo 'main.go:1:1: still fine' >&2\n",
		"fails with an error":       "    @echo 'main.go:1:1: bad' >&2\n    @exit 3\n",
	}
	for name, body := range bodies {
		t.Run(name, func(t *testing.T) {
			with := callTask(t, problemsAdapter(t, "[problems(\"go\")]\nt:\n"+body), "t")
			without := callTask(t, problemsAdapter(t, "t:\n"+body), "t")
			if with.ExitCode != without.ExitCode || with.Stdout != without.Stdout || with.Stderr != without.Stderr {
				t.Errorf("with: %d %q %q, without: %d %q %q", with.ExitCode, with.Stdout, with.Stderr, without.ExitCode, without.Stdout, without.Stderr)
			}
		})
	}
}

// US2 scenario 1: a failure the adapter does not recognise has an empty
// list and the fallback text.
func TestProblemsFallbackOnUnrecognisedFailure(t *testing.T) {
	res := callTask(t, problemsAdapter(t, "[problems(\"go\")]\nt:\n    @echo something went wrong\n    @exit 2\n"), "t")
	rep := onlyReport(t, res)
	if res.ExitCode != 2 || len(rep.Problems) != 0 || !rep.Complete || rep.Fallback != "something went wrong" {
		t.Errorf("exit %d, report %+v", res.ExitCode, rep)
	}
}

// FR-009: a person's run is never parsed and prints what it printed.
func TestProblemsNotOnTheCommandLine(t *testing.T) {
	dir := t.TempDir()
	src := "[problems(\"go\")]\nbuild:\n    @echo 'main.go:3:5: undefined: x' >&2\n"
	if err := os.WriteFile(filepath.Join(dir, "Runefile"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if err := Run(Options{Cwd: dir, Stdout: &stdout, Stderr: &stderr, Quiet: true}, []string{"build"}); err != nil {
		t.Fatal(err)
	}
	if stderr.String() != "main.go:3:5: undefined: x\n" || strings.Contains(stdout.String(), "problems") {
		t.Errorf("stdout %q, stderr %q", stdout.String(), stderr.String())
	}
}

// Reports come in the order a run of the called task first reaches their
// task, then in the order the bodies started; a body that never returned
// has none.
func TestProblemRunsOrder(t *testing.T) {
	reached := []*ast.Task{{Name: "check"}, {Name: "lint"}, {Name: "test"}}
	p := newProblemRuns(t.TempDir(), nil, reached)
	spec := ast.ProblemsSpec{Adapter: "go", Format: "text"}
	var discard bytes.Buffer
	start := func(task string) func(error) {
		_, stderr, finish := p.start(task, spec, ".", &discard, &discard)
		fmt.Fprintf(stderr, "%s.go:1:1: from %s\n", task, task)
		return finish
	}
	for _, never := range []error{
		&sandboxStartError{task: "test", detail: "no backend"},
		&bodyNotRunError{err: context.Canceled},
		&UsageError{Err: errors.New(`executor "x" is not supported yet`)},
	} {
		_, _, finishUnstarted := p.start("test", spec, ".", &discard, &discard)
		finishUnstarted(never)
	}
	finishTest := start("test")
	finishOther := start("other")
	finishLint := start("lint")
	finishCheck := start("check")
	_ = start("never")
	finishTwice := start("lint")
	for _, f := range []func(error){finishTest, finishOther, finishLint, finishCheck, finishTwice} {
		f(nil)
	}
	got := p.reports()
	var order []string
	for _, r := range got.Reports {
		order = append(order, r.Task+":"+r.Problems[0].Message)
	}
	want := "check:from check lint:from lint lint:from lint test:from test other:from other"
	if strings.Join(order, " ") != want {
		t.Errorf("order = %q, want %q", strings.Join(order, " "), want)
	}
	if newProblemRuns(t.TempDir(), nil, nil).reports() != nil {
		t.Error("no run gave a report")
	}
}

func TestReportFor(t *testing.T) {
	rep := problems.Report{
		Adapter: "eslint", Format: "json", Version: 1, Found: 3, Complete: false,
		Warnings: []string{"w"}, Fallback: "f",
		Problems: []problems.Problem{{Message: "m", Severity: "warning", File: "a.js", Line: 1, Column: 2, Code: "c", Package: "p", Test: "t"}},
	}
	got := reportFor("lint", rep)
	want := mcpserver.ProblemReport{
		Task: "lint", Adapter: "eslint", Format: "json", Version: 1, Found: 3, Complete: false,
		Warnings: []string{"w"}, Fallback: "f",
		Problems: []mcpserver.Problem{{Message: "m", Severity: "warning", File: "a.js", Line: 1, Column: 2, Code: "c", Package: "p", Test: "t"}},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("reportFor = %+v, want %+v", got, want)
	}
}

// A cancelled call keeps the cancelled outcome with or without the
// attribute.
func TestProblemsCancelledCall(t *testing.T) {
	outcome := func(src string) int {
		a := problemsAdapter(t, src)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		res, err := a.Call(ctx, "long", map[string]string{})
		if err != nil {
			t.Fatal(err)
		}
		return res.ExitCode
	}
	with := outcome("[problems(\"go\")]\nlong:\n    @echo 'x.go:1:1: m'\n")
	without := outcome("long:\n    @echo 'x.go:1:1: m'\n")
	if with != ExitInterrupt || with != without {
		t.Errorf("exit with %d, without %d, want %d", with, without, ExitInterrupt)
	}
}

// US4: parallel dependencies keep their own problems, in reach order, and
// equal to those of each task alone.
func TestProblemsParallelTasks(t *testing.T) {
	lint := "[problems(\"eslint\")]\nlint:\n    @echo src/a.js\n" + strings.Repeat("    @echo '  1:1  error  lint says  no-x'\n", 40)
	test := "[problems(\"go\")]\ntest:\n" + strings.Repeat("    @echo 'x.go:2:3: go says' >&2\n", 40)
	src := "[parallel]\ncheck: lint test\n    @echo checked\n" + lint + test
	alone := func(task string) string {
		return fmt.Sprint(onlyReport(t, callTask(t, problemsAdapter(t, src), task)).Problems)
	}
	wantLint, wantTest := alone("lint"), alone("test")
	for range 20 {
		res := callTask(t, problemsAdapter(t, src), "check")
		if res.Problems == nil || len(res.Problems.Reports) != 2 {
			t.Fatalf("problems = %+v", res.Problems)
		}
		l, g := res.Problems.Reports[0], res.Problems.Reports[1]
		if l.Task != "lint" || l.Adapter != "eslint" || g.Task != "test" || g.Adapter != "go" {
			t.Fatalf("reports = %s %s, %s %s", l.Task, l.Adapter, g.Task, g.Adapter)
		}
		if fmt.Sprint(l.Problems) != wantLint || fmt.Sprint(g.Problems) != wantTest {
			t.Fatalf("lint %v\ntest %v\nwant %s\n%s", l.Problems, g.Problems, wantLint, wantTest)
		}
	}
}

// A parsed task that an earlier failure stopped has no report.
func TestProblemsOfAStoppedTask(t *testing.T) {
	a := problemsAdapter(t, "check: first second\n    @echo c\nfirst:\n    @exit 1\n[problems(\"go\")]\nsecond:\n    @echo 'x.go:1:1: m'\n")
	if res := callTask(t, a, "check"); res.Problems != nil {
		t.Errorf("problems = %+v", res.Problems)
	}
}

// FR-032: the endpoint an agent task opens builds its adapter from the
// engine, and its calls are parsed too.
func TestProblemsOnTheAgentEndpoint(t *testing.T) {
	a := problemsAdapter(t, "[problems(\"go\")]\nbuild:\n    @echo 'main.go:3:5: undefined: x' >&2\n")
	eng := &engine{file: a.file, tasks: a.tasks, assigns: a.assigns, settings: a.settings, root: a.root, workDir: a.workDir, overrides: map[string]string{}, now: a.now, goos: a.goos}
	rep := onlyReport(t, callTask(t, eng.newAgentAdapter(), "build"))
	if len(rep.Problems) != 1 || rep.Problems[0].File != "main.go" {
		t.Errorf("report = %+v", rep)
	}
}

// FR-032: an agent task's output is read without a sandbox as it is in one:
// the agent's stderr and its final text both reach the parser.
func TestProblemsOfAnAgentTask(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in agent needs a POSIX shell")
	}
	agentCmd := `set agent_cmd := ["sh", "-c", "echo 'main.go:3:5: undefined: x' >&2; printf 'lib.go:4:1: from the answer'", "stub"]`
	a := problemsAdapter(t, agentCmd+"\n\n[problems(\"go\")]\nreview (agent):\n    Review.\n")
	res := callTask(t, a, "review")
	rep := onlyReport(t, res)
	files := []string{}
	for _, p := range rep.Problems {
		files = append(files, p.File)
	}
	slices.Sort(files)
	if !slices.Equal(files, []string{"lib.go", "main.go"}) || !rep.Complete {
		t.Errorf("report = %+v", rep)
	}
	if !strings.Contains(res.Stdout, "from the answer") || !strings.Contains(res.Stderr, "undefined: x") {
		t.Errorf("stdout %q, stderr %q", res.Stdout, res.Stderr)
	}
}

// FR-032: a body whose call was cancelled before it started has no report
// outside the sandbox, as in it, and keeps the cancelled error.
func TestProblemsBodyCancelledBeforeStart(t *testing.T) {
	a := problemsAdapter(t, "[problems(\"go\")]\nbuild:\n    @echo 'main.go:1:1: m'\n")
	run := func(cancelled bool) (*engine, error) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		if cancelled {
			cancel()
		}
		eng := &engine{
			tasks: a.tasks, settings: a.settings, workDir: a.root, root: a.root, ctx: ctx,
			scope:    eval.NewScope(a.assigns, a.overrides),
			opts:     Options{Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}},
			plan:     planRun,
			problems: newProblemRuns(a.root, nil, nil),
		}
		return eng, eng.runBody(a.tasks["build"], eval.Args{}, nil, nil)
	}
	eng, err := run(true)
	if !errors.Is(err, context.Canceled) || errors.Is(err, scheduler.ErrBodyNotRun) {
		t.Errorf("error = %v, want the cancellation as it was", err)
	}
	if got := eng.problems.reports(); got != nil {
		t.Errorf("a body that never started has reports %+v", got.Reports)
	}
	eng, err = run(false)
	if got := eng.problems.reports(); err != nil || got == nil || len(got.Reports[0].Problems) != 1 {
		t.Errorf("a body that ran: error %v, reports %+v", err, got)
	}
}
