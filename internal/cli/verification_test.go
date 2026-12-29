package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rune-task-runner/rune/internal/eval"
	"github.com/rune-task-runner/rune/internal/runtime/agent"
	"github.com/rune-task-runner/rune/internal/runtime/interp"
	"github.com/rune-task-runner/rune/internal/runtime/scheduler"
	"github.com/rune-task-runner/rune/internal/runtime/shell"
	"github.com/rune-task-runner/rune/mcpserver"
)

// Spec 066: the check of [verify] on the command line. The bodies and checks
// use shell builtins, so they run on every OS.

// verifyProject writes the Runefile and other files into a new directory.
func verifyProject(t *testing.T, runefile string, files map[string]string) string {
	t.Helper()
	t.Setenv(agentRunVar, "")
	dir := t.TempDir()
	all := map[string]string{"Runefile": runefile}
	for name, content := range files {
		all[name] = content
	}
	for name, content := range all {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runVerified(t *testing.T, dir string, opts Options, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errb bytes.Buffer
	opts.Cwd, opts.Stdout, opts.Stderr = dir, &out, &errb
	err = Run(opts, args)
	return out.String(), errb.String(), err
}

func TestVerifyErrorText(t *testing.T) {
	line := &shell.ExecError{Task: "t", Code: 22, Err: errors.New("exit status 22")}
	cases := []struct {
		name   string
		v      verifyError
		text   string
		code   int
		result mcpserver.Verification
	}{
		{
			"failed",
			verifyError{outcome: mcpserver.VerificationFailed, code: 22, cause: line},
			`verification of task "t" failed: exit status 22; the body had completed, and its effects remain`, 22,
			mcpserver.Verification{Task: "t", BodyExitCode: new(0), Outcome: "failed", ExitCode: new(22)},
		},
		{
			"failed after a cache hit",
			verifyError{outcome: mcpserver.VerificationFailed, code: 22, cause: line, cached: true},
			`verification of task "t" failed: exit status 22; the body was cached and did not run`, 22,
			mcpserver.Verification{Task: "t", BodyCached: true, Outcome: "failed", ExitCode: new(22)},
		},
		{
			"timed out",
			verifyError{outcome: mcpserver.VerificationTimedOut, timeout: 30 * time.Second, cause: context.DeadlineExceeded},
			`verification of task "t" timed out after 30s; the body had completed, and its effects remain`, 1,
			mcpserver.Verification{Task: "t", BodyExitCode: new(0), Outcome: "timed-out", Timeout: "30s"},
		},
		{
			"could not run",
			verifyError{outcome: mcpserver.VerificationError, cause: &bodyNotRunError{err: errors.New("no sandbox\nmore")}},
			`verification of task "t" could not run: no sandbox; the body had completed, and its effects remain`, 1,
			mcpserver.Verification{Task: "t", BodyExitCode: new(0), Outcome: "error"},
		},
		{
			// The sandbox's own message says that the body did not run.
			"sandbox did not start",
			verifyError{outcome: mcpserver.VerificationError, cause: &sandboxStartError{task: "t", detail: "exit status 1"}},
			`verification of task "t" could not run: the sandbox could not start (exit status 1); the body had completed, and its effects remain`, 1,
			mcpserver.Verification{Task: "t", BodyExitCode: new(0), Outcome: "error"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.v.task = "t"
			if got := c.v.Error(); got != c.text {
				t.Errorf("text = %q, want %q", got, c.text)
			}
			if got := CodeFor(&TaskFailure{Err: &c.v, Silent: true}); got != c.code {
				t.Errorf("exit code = %d, want %d", got, c.code)
			}
			// Else the || hooks would not run, and a receipt would say refused.
			if errors.Is(&c.v, scheduler.ErrBodyNotRun) {
				t.Error("the error says that the body did not run")
			}
			got := c.v.result()
			if got.Task != c.result.Task || got.Outcome != c.result.Outcome || got.BodyCached != c.result.BodyCached || got.Timeout != c.result.Timeout ||
				!sameInt(got.ExitCode, c.result.ExitCode) || !sameInt(got.BodyExitCode, c.result.BodyExitCode) {
				t.Errorf("result = %+v, want %+v", got, c.result)
			}
		})
	}
	v := &verifyError{task: "t", cause: context.Canceled}
	if v.Error() != `verification of task "t" was interrupted; the body had completed, and its effects remain` || !errors.Is(v, context.Canceled) {
		t.Errorf("interrupted = %q", v.Error())
	}
	inner := &verifyError{task: "t", outcome: mcpserver.VerificationError, cause: &shell.ExecError{Task: "t", Err: errors.New("bad syntax")}}
	if got := inner.reason(); got != "could not run: bad syntax" {
		t.Errorf("reason of a line's error = %q", got)
	}
}

func sameInt(a, b *int) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }

func TestLimitText(t *testing.T) {
	for d, want := range map[time.Duration]string{time.Second: "1s", 30 * time.Second: "30s", time.Minute: "1m", 90 * time.Second: "1m30s", 10 * time.Minute: "10m"} {
		if got := limitText(d); got != want {
			t.Errorf("limitText(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestFailedPhase(t *testing.T) {
	if got := failedPhase(errors.New("x")); got != "body" {
		t.Errorf("body = %q", got)
	}
	if got := failedPhase(&TaskFailure{Err: &verifyError{}, Silent: true}); got != "verification" {
		t.Errorf("check = %q", got)
	}
}

func TestNeverStarted(t *testing.T) {
	for name, err := range map[string]error{
		"refused":        &bodyNotRunError{err: errors.New("x")},
		"validation":     &ValidationError{Err: errors.New("x")},
		"usage":          &UsageError{Err: errors.New("x")},
		"interpreter":    &TaskFailure{Err: &interp.MissingInterpreterError{Task: "t", Name: "x", Err: exec.ErrNotFound}, Silent: true},
		"not configured": &agent.NotConfiguredError{},
		"not installed":  &agent.NotInstalledError{Name: "x"},
	} {
		if !neverStarted(err) {
			t.Errorf("%s: the body counts as started", name)
		}
	}
	for _, err := range []error{nil, &shell.ExecError{Task: "t", Code: 3}, &interp.ExecError{Task: "t", Code: 3}} {
		if neverStarted(err) {
			t.Errorf("%v: the body counts as never started", err)
		}
	}
}

func TestVerificationLog(t *testing.T) {
	var none *verificationLog
	none.add(mcpserver.Verification{})
	if none.list() != nil {
		t.Error("a nil log lists something")
	}
	l := &verificationLog{}
	if l.list() != nil {
		t.Error("an empty log lists something")
	}
	l.add(mcpserver.Verification{Task: "a"})
	l.add(mcpserver.Verification{Task: "b"})
	if got := l.list(); len(got) != 2 || got[0].Task != "a" || got[1].Task != "b" {
		t.Errorf("list = %+v", got)
	}
}

// US1 scenarios 1 and 2: dependencies, body, check, && hooks, in that order;
// a failed check stops there.
func TestVerifyOrder(t *testing.T) {
	const src = "dep:\n    @echo dep\n" +
		"[verify(\"echo check; exit {{code}}\")]\ndeploy code: dep && after\n    @echo body\n" +
		"after:\n    @echo after\n"
	dir := verifyProject(t, src, nil)
	stdout, stderr, err := runVerified(t, dir, Options{Quiet: true}, "deploy", "0")
	if err != nil || stdout != "dep\nbody\ncheck\nafter\n" {
		t.Errorf("passing: %v, stdout %q", err, stdout)
	}
	if strings.Count(stderr, "verifying: deploy\n") != 1 {
		t.Errorf("stderr = %q", stderr)
	}

	stdout, stderr, err = runVerified(t, dir, Options{Quiet: true}, "deploy", "3")
	if CodeFor(err) != 3 || stdout != "dep\nbody\ncheck\n" {
		t.Errorf("failing: exit %d, stdout %q", CodeFor(err), stdout)
	}
	const banner = "rune: verification of task \"deploy\" failed: exit status 3; the body had completed, and its effects remain\n"
	if strings.Count(stderr, banner) != 1 || BannerMessage(err) != "" {
		t.Errorf("the failure is not said exactly once: stderr %q, banner %q", stderr, BannerMessage(err))
	}
}

// US1 scenario 3: a failed body keeps its failure and its check does not run.
func TestVerifySkippedAfterAFailedBody(t *testing.T) {
	dir := verifyProject(t, "[verify(\"echo check\")]\nt:\n    @exit 5\n", nil)
	stdout, stderr, err := runVerified(t, dir, Options{}, "t")
	if CodeFor(err) != 5 || stdout != "" || strings.Contains(stderr, "verif") {
		t.Errorf("exit %d, stdout %q, stderr %q", CodeFor(err), stdout, stderr)
	}
}

// US1 scenario 4, SC-002: the check ends at its time limit with what it
// started.
func TestVerifyTimeout(t *testing.T) {
	dir := verifyProject(t, "[verify(\""+checkHelper(t, "hold")+"\", timeout=\"2s\")]\nt: && after\n    @echo body\nafter:\n    @echo after\n", nil)
	start := time.Now()
	stdout, stderr, err := runVerified(t, dir, Options{Quiet: true}, "t")
	if CodeFor(err) != 1 || strings.Contains(stdout, "after") {
		t.Errorf("exit %d, stdout %q", CodeFor(err), stdout)
	}
	if !strings.Contains(stderr, `verification of task "t" timed out after 2s; the body had completed`) {
		t.Errorf("stderr = %q", stderr)
	}
	if took := time.Since(start); took > 12*time.Second {
		t.Errorf("took %v", took)
	}
}

// FR-010: the check has the body's parameters, environment and directory.
func TestVerifyScope(t *testing.T) {
	const show = "echo $PWD $STAGE {{env}} {{v}}"
	src := "set export\nv := \"var\"\nmod sub \"sub/tasks.rune\"\n[env(\"STAGE\", \"attr\")]\n[working-directory(\"work\")]\n[verify(\"" + show + "\")]\nt env:\n    @" + show + "\n"
	sub := "v := \"subvar\"\n[verify(\"echo $PWD {{v}} {{env}}\")]\nt env=\"dflt\":\n    @echo $PWD {{v}} {{env}}\n"
	dir := verifyProject(t, src, map[string]string{"work/x": "", "sub/tasks.rune": sub})
	for _, args := range [][]string{{"t", "prod"}, {"sub::t"}} {
		stdout, stderr, err := runVerified(t, dir, Options{Quiet: true}, args...)
		lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
		if err != nil || len(lines) != 2 || lines[0] != lines[1] {
			t.Errorf("%v: %v, the body and the check differ: %q, stderr %q", args, err, lines, stderr)
		}
	}
}

// The command is resolved before the body runs: one that cannot be leaves
// nothing behind and fires no hook.
func TestVerifyResolvedBeforeTheBody(t *testing.T) {
	dir := verifyProject(t, "[verify(\"test {{env(\\\"NO_SUCH_VAR_066\\\")}}\")]\nt: || h\n    @echo body\nh:\n    @echo hook\n", nil)
	stdout, stderr, err := runVerified(t, dir, Options{Quiet: true}, "t")
	if CodeFor(err) != 3 || stdout != "" || !strings.Contains(stderr, "environment variable not set: NO_SUCH_VAR_066") {
		t.Errorf("exit %d, %v, stdout %q, stderr %q", CodeFor(err), err, stdout, stderr)
	}
}

// FR-005: a dry run says that there is a check and runs nothing.
func TestVerifyDryRun(t *testing.T) {
	dir := verifyProject(t, "[verify(\"echo check > ran\")]\nt:\n    @echo body > ran\n", nil)
	stdout, stderr, err := runVerified(t, dir, Options{DryRun: true}, "t")
	if err != nil || !strings.Contains(stdout+stderr, "would run: t\n") || !strings.Contains(stderr, "would verify: t\n") {
		t.Errorf("%v, stdout %q, stderr %q", err, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Error("something ran")
	}
}

// [no-exit-message] is about the body's failure: a failed check is still
// said.
func TestVerifyNoExitMessage(t *testing.T) {
	dir := verifyProject(t, "[no-exit-message]\n[verify(\"exit 2\")]\nt:\n    @echo body\n", nil)
	_, stderr, err := runVerified(t, dir, Options{Quiet: true}, "t")
	if CodeFor(err) != 2 || !strings.Contains(stderr, "verification of task") {
		t.Errorf("exit %d, stderr %q", CodeFor(err), stderr)
	}
}

// A task with no body and one that two others depend on are checked once.
func TestVerifyRunsOnce(t *testing.T) {
	src := "[verify(\"echo check\")]\ndep:\na: dep\n    @echo a\nb: dep\n    @echo b\nall: a b\n"
	stdout, _, err := runVerified(t, verifyProject(t, src, nil), Options{Quiet: true}, "all")
	if err != nil || strings.Count(stdout, "check\n") != 1 || !strings.HasPrefix(stdout, "check\n") {
		t.Errorf("%v, stdout %q", err, stdout)
	}
}

// The command is echoed as a body line is, and not in a quiet run.
func TestVerifyEcho(t *testing.T) {
	dir := verifyProject(t, "[verify(\"echo check\")]\nt:\n    @echo body\n", nil)
	if _, stderr, _ := runVerified(t, dir, Options{}, "t"); !strings.Contains(stderr, "verifying: t\necho check\n") {
		t.Errorf("stderr = %q", stderr)
	}
	if _, stderr, _ := runVerified(t, dir, Options{Quiet: true}, "t"); strings.Contains(stderr, "echo check") {
		t.Errorf("quiet stderr = %q", stderr)
	}
}

// research R3: the shell of the file runs the check, not the body's program.
func TestVerifyShell(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("sh not available")
	}
	src := "set shell := [\"sh\", \"-eu\", \"-c\"]\n[script(\"sh\")]\n[verify(\"case $- in *u*) echo strict;; esac; exit 6\")]\nt:\n    echo body\n"
	stdout, _, err := runVerified(t, verifyProject(t, src, nil), Options{Quiet: true}, "t")
	if CodeFor(err) != 6 || stdout != "body\nstrict\n" {
		t.Errorf("exit %d, stdout %q", CodeFor(err), stdout)
	}
}

// A command the shell cannot parse could not run; the body had completed.
func TestVerifyCannotRun(t *testing.T) {
	dir := verifyProject(t, "[verify(\"if then\")]\nt:\n    @echo body\n", nil)
	_, stderr, err := runVerified(t, dir, Options{Quiet: true}, "t")
	if CodeFor(err) != 1 || !strings.Contains(stderr, `verification of task "t" could not run: `) {
		t.Errorf("exit %d, stderr %q", CodeFor(err), stderr)
	}
}

// An interrupt during the check ends the run as one during a body does.
func TestVerifyCancelled(t *testing.T) {
	a := adapterFor(t, "[verify(\""+checkHelper(t, "hold")+"\")]\nt: || h\n    @echo body\nh:\n    @echo hook\n")
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(2*time.Second, cancel)
	start := time.Now()
	res, err := a.Call(ctx, "t", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode == 0 || res.FixSuggestion != "" || res.Verifications != nil {
		t.Errorf("result = %+v", res)
	}
	if took := time.Since(start); took > 12*time.Second {
		t.Errorf("took %v", took)
	}
}

// A blank command would pass without checking anything, so one that is blank
// only once it is resolved stops the task as a static one does.
func TestVerifyBlankOnceResolved(t *testing.T) {
	dir := verifyProject(t, "probe := \" \"\n[verify(\"{{probe}}\")]\nt: || h\n    @echo body\nh:\n    @echo hook\n", nil)
	stdout, stderr, err := runVerified(t, dir, Options{Quiet: true}, "t")
	if CodeFor(err) != 3 || stdout != "" || !strings.Contains(stderr, `the [verify] command of task "t" is blank once it is resolved`) {
		t.Errorf("exit %d, %v, stdout %q, stderr %q", CodeFor(err), err, stdout, stderr)
	}
}

func TestPrepareCheck(t *testing.T) {
	eng, _, _ := confirmEngine(t, "plain:\n    @echo x\n[verify(\"test {{a}}\", timeout=\"5s\")]\nt a=\"1\":\n    @echo x\n", nil, false, false)
	if c, err := eng.prepareCheck(eng.tasks["plain"], eval.Args{}); c != nil || err != nil {
		t.Errorf("without [verify]: %+v, %v", c, err)
	}
	args := eval.Args{}
	if c, err := eng.prepareCheck(eng.tasks["t"], args); err == nil {
		t.Errorf("an unbound parameter: %+v", c)
	} else if !errors.Is(err, scheduler.ErrBodyNotRun) {
		t.Errorf("err = %v", err)
	}
	if err := eng.runCheck(nil, nil, false); err != nil {
		t.Errorf("no check: %v", err)
	}
}

// FR-016, FR-017: the hooks of a failed check run once, with the phase, and
// change nothing of its failure.
func TestVerifyFailHooks(t *testing.T) {
	src := "[verify(\"exit {{code}}\")]\nt body code: || h bad\n    @exit {{body}}\n" +
		"h:\n    @echo \"$RUNE_FAILED_TASK $RUNE_FAILED_EXIT_CODE $RUNE_FAILED_PHASE\"\n" +
		"bad:\n    @exit 9\n"
	dir := verifyProject(t, src, nil)
	for _, c := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"t", "0", "4"}, 4, "t 4 verification\n"},
		{[]string{"t", "5", "4"}, 5, "t 5 body\n"},
		{[]string{"t", "0", "0"}, 0, ""},
	} {
		stdout, _, err := runVerified(t, dir, Options{Quiet: true}, c.args...)
		if CodeFor(err) != c.code || stdout != c.want {
			t.Errorf("%v: exit %d, stdout %q; want %d, %q", c.args, CodeFor(err), stdout, c.code, c.want)
		}
	}
}

// A hook with a check of its own runs it with the failure's context; its
// failure is the hook's, which is a warning.
func TestVerifyOfAFailHook(t *testing.T) {
	src := "t code: || h\n    @exit 5\n[verify(\"echo $RUNE_FAILED_TASK $RUNE_FAILED_PHASE; exit 3\")]\nh:\n    @echo hook\n"
	src = strings.Replace(src, "t code:", "t:", 1)
	stdout, stderr, err := runVerified(t, verifyProject(t, src, nil), Options{Quiet: true}, "t")
	if CodeFor(err) != 5 || stdout != "hook\nt body\n" {
		t.Errorf("exit %d, stdout %q", CodeFor(err), stdout)
	}
	if strings.Count(stderr, `verification of task "h" failed: exit status 3`) != 1 {
		t.Errorf("stderr = %q", stderr)
	}
}

// Two runs of the same task differ only by their arguments: each is checked.
func TestVerifyEachTarget(t *testing.T) {
	src := "[verify(\"echo check {{env}}; test {{env}} = staging\")]\ndeploy env:\n    @echo {{env}} > {{env}}.done\n"
	dir := verifyProject(t, src, nil)
	if _, _, err := runVerified(t, dir, Options{Quiet: true}, "deploy", "staging"); err != nil {
		t.Errorf("staging: %v", err)
	}
	stdout, _, err := runVerified(t, dir, Options{Quiet: true}, "deploy", "production")
	if CodeFor(err) != 1 || stdout != "check production\n" {
		t.Errorf("production: exit %d, stdout %q", CodeFor(err), stdout)
	}
	done, _ := filepath.Glob(filepath.Join(dir, "*.done"))
	if len(done) != 2 || !slices.IsSorted(done) {
		t.Errorf("bodies that ran: %v", done)
	}
}
