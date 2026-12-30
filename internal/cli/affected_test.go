package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/affected"
)

// affectedProject is a committed project whose bodies leave NAME.done.
func affectedProject(t *testing.T, runefile string, files map[string]string) string {
	t.Helper()
	if files == nil {
		files = map[string]string{}
	}
	if _, ok := files[".gitignore"]; !ok {
		files[".gitignore"] = "*.done\n.rune/\n"
	}
	return receiptProject(t, runefile, files, true)
}

func runAffected(t *testing.T, dir string, flags AffectedFlags, opts Options, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errb bytes.Buffer
	opts.Cwd, opts.Stdout, opts.Stderr, opts.Quiet = dir, &out, &errb, true
	err = Affected(opts, flags, args)
	return out.String(), errb.String(), err
}

func change(t *testing.T, dir, name, content string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// ran lists the .done files of a project, sorted.
func ran(t *testing.T, dir string) []string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(dir, "*.done"))
	var names []string
	for _, m := range matches {
		names = append(names, strings.TrimSuffix(filepath.Base(m), ".done"))
	}
	return names
}

// preview selects as --dry-run --json does and decodes the report.
func preview(t *testing.T, dir string, args ...string) affected.Report {
	t.Helper()
	out, stderr, err := runAffected(t, dir, AffectedFlags{DryRun: true, JSON: true}, Options{}, args...)
	if err != nil {
		t.Fatalf("preview: %v\n%s", err, stderr)
	}
	var r affected.Report
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("not JSON: %v\n%s", err, out)
	}
	return r
}

// verdicts is each decision of a report as "run NAME" or "skip NAME".
func verdicts(r affected.Report) []string {
	var out []string
	for _, d := range r.Decisions {
		verb := "skip"
		if d.Run {
			verb = "run"
		}
		out = append(out, verb+" "+d.Task)
	}
	return out
}

func firstReason(t *testing.T, r affected.Report, task string) affected.Reason {
	t.Helper()
	for _, d := range r.Decisions {
		if d.Task == task && len(d.Reasons) > 0 {
			return d.Reasons[0]
		}
	}
	t.Fatalf("no decision for %s in %+v", task, r.Decisions)
	return affected.Reason{}
}

const groupsRunefile = `[cache(inputs=["web/**"])]
web-test:
    @touch web-test.done

[cache(inputs=["api/**"])]
api-test:
    @touch api-test.done

[cache(inputs=[dir + "/**"])]
dir-test dir:
    @touch dir-test-{{dir}}.done

test: web-test api-test

all: test (dir-test "web") (dir-test "api") web-test

[confirm]
gated: web-test

hooked: web-test && api-test

ci: test
    @touch ci.done

[verify("echo x > checked.done")]
checked: web-test
`

// Spec 065 US1, FR-009, FR-010: groups are expanded recursively with the
// arguments they pass, each invocation once, in order; a task with a body,
// a hook, [confirm] or [verify] is a candidate whole.
func TestAffectedCandidates(t *testing.T) {
	dir := affectedProject(t, groupsRunefile, map[string]string{"web/a.js": "a\n", "api/b.go": "b\n"})
	change(t, dir, "web/a.js", "changed\n")

	r := preview(t, dir, "all")
	want := []string{"run web-test", "skip api-test", "run dir-test", "skip dir-test"}
	if got := verdicts(r); !slices.Equal(got, want) {
		t.Errorf("all: %v, want %v", got, want)
	}
	for i, group := range []string{"all", "all", "all", "all"} {
		if r.Decisions[i].Group != group {
			t.Errorf("decision %d in group %q", i, r.Decisions[i].Group)
		}
	}
	if r.Decisions[2].Args["dir"] != "web" || r.Decisions[3].Args["dir"] != "api" {
		t.Errorf("arguments %v, %v", r.Decisions[2].Args, r.Decisions[3].Args)
	}

	for _, name := range []string{"gated", "hooked", "ci", "checked"} {
		r := preview(t, dir, name)
		if got := verdicts(r); !slices.Equal(got, []string{"run " + name}) {
			t.Errorf("%s: %v", name, got)
		}
		if r.Decisions[0].Group != "" {
			t.Errorf("%s is in group %q", name, r.Decisions[0].Group)
		}
	}
	if reason := firstReason(t, preview(t, dir, "ci"), "ci"); reason.Via != "web-test" {
		t.Errorf("ci runs through %+v", reason)
	}
	// The same invocation named twice, and through a group, is one candidate.
	if got := verdicts(preview(t, dir, "web-test", "test")); !slices.Equal(got, []string{"run web-test", "skip api-test"}) {
		t.Errorf("twice: %v", got)
	}
}

// FR-011: a change reaches a candidate through its dependencies and hooks,
// resolved with the arguments the run passes them.
func TestAffectedClosure(t *testing.T) {
	src := `[cache(inputs=["src/**"])]
build:
    @touch build.done

[cache(inputs=[what + "/**"])]
notify what:
    @touch notify.done

[cache(inputs=["diag/**"])]
diagnose:
    @touch diagnose.done

[cache(inputs=["test/**"])]
test: build && (notify "n") || diagnose
    @touch test.done
`
	dir := affectedProject(t, src, map[string]string{"src/a.c": "a\n", "n/x": "x\n", "m/x": "x\n", "diag/y": "y\n", "test/t.c": "t\n"})
	for path, via := range map[string]string{"src/a.c": "build", "n/x": "notify", "diag/y": "diagnose", "test/t.c": ""} {
		gitIn(t, dir, "checkout", "-q", "--", ".")
		change(t, dir, path, "changed\n")
		if reason := firstReason(t, preview(t, dir, "test"), "test"); reason.Code != affected.CodeInput || reason.Via != via || reason.Path != path {
			t.Errorf("%s: %+v, want through %q", path, reason, via)
		}
	}
	gitIn(t, dir, "checkout", "-q", "--", ".")
	change(t, dir, "m/x", "changed\n")
	if got := verdicts(preview(t, dir, "test")); !slices.Equal(got, []string{"skip test"}) {
		t.Errorf("a path the hook's arguments do not reach: %v", got)
	}
}

// FR-012, R10: a task that cannot be judged runs, and says why.
func TestAffectedUnknownInputs(t *testing.T) {
	t.Setenv("AFFECTED_UNSET_VARIABLE", "")
	if err := os.Unsetenv("AFFECTED_UNSET_VARIABLE"); err != nil {
		t.Fatal(err)
	}
	src := `bare:
    @touch bare.done

[cache(inputs=[env("AFFECTED_UNSET_VARIABLE")])]
broken:
    @true

[cache(inputs=["../elsewhere/**"])]
outside:
    @true

[cache(inputs=["gen/**", "src/**"])]
generated:
    @true

[cache(inputs=["kept/**"])]
kept:
    @true
`
	dir := affectedProject(t, src, map[string]string{
		".gitignore": "*.done\n.rune/\ngen/\nkept/*.log\n",
		"src/a":      "a\n",
		"kept/t.log": "tracked although ignored\n",
	})
	// A tracked file an ignore pattern matches is tracked, so not ignored.
	gitIn(t, dir, "add", "-f", "kept/t.log")
	gitIn(t, dir, "commit", "-qm", "kept")
	change(t, dir, "gen/one.txt", "1\n")
	change(t, dir, "gen/two.txt", "2\n")
	change(t, dir, "gen/three.txt", "3\n")
	change(t, dir, "gen/four.txt", "4\n")
	r := preview(t, dir, "bare", "broken", "outside", "generated", "kept")
	if got := verdicts(r); !slices.Equal(got, []string{"run bare", "run broken", "run outside", "run generated", "skip kept"}) {
		t.Fatalf("verdicts %v", got)
	}
	for task, code := range map[string]string{"bare": affected.CodeNoInputs, "broken": affected.CodeInputsError, "outside": affected.CodeOutsideInput, "generated": affected.CodeIgnoredInput} {
		if reason := firstReason(t, r, task); reason.Code != code {
			t.Errorf("%s: %+v, want %s", task, reason, code)
		}
	}
	if d := firstReason(t, r, "generated").Detail; d != "gen/four.txt, gen/one.txt, gen/three.txt and 1 more" {
		t.Errorf("ignored files named %q", d)
	}
	if d := firstReason(t, r, "broken").Detail; !strings.Contains(d, "AFFECTED_UNSET_VARIABLE") {
		t.Errorf("error detail %q", d)
	}
}

// The files of a submodule an input matches are not asked about: git
// check-ignore dies on a path inside a submodule, which would run every
// candidate.
func TestAffectedSubmoduleInputs(t *testing.T) {
	src := `[cache(inputs=["vendor/**"])]
vendored:
    @true

[cache(inputs=["src/**"])]
src:
    @true
`
	dir := affectedProject(t, src, map[string]string{"src/a.txt": "a\n"})
	sub := t.TempDir()
	gitIn(t, sub, "init", "-q")
	change(t, sub, "f.txt", "f\n")
	gitIn(t, sub, "add", "-A")
	gitIn(t, sub, "commit", "-qm", "sub")
	gitIn(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "vendor/sub")
	gitIn(t, dir, "commit", "-qm", "submodule")
	change(t, dir, "src/a.txt", "changed\n")
	r := preview(t, dir, "vendored", "src")
	if r.Fallback != nil {
		t.Fatalf("fallback %+v", r.Fallback)
	}
	if got := verdicts(r); !slices.Equal(got, []string{"skip vendored", "run src"}) {
		t.Errorf("verdicts %v", got)
	}
}

// FR-013, FR-014: a change to a file of the load, or a change that cannot be
// read, runs every candidate.
func TestAffectedEveryCandidate(t *testing.T) {
	src := `set dotenv := ".env"
import "common.rune"
mod tools "tools.rune"

[cache(inputs=["web/**"])]
web-test:
    @true

[cache(inputs=["api/**"])]
api-test:
    @true
`
	files := map[string]string{
		"common.rune": "[cache(inputs=[\"common/**\"])]\ncommon-test:\n    @true\n",
		"tools.rune":  "[cache(inputs=[\"tools/**\"])]\nbuild:\n    @true\n",
		".env":        "A=1\n",
	}
	for _, path := range []string{"Runefile", "common.rune", "tools.rune", ".env"} {
		t.Run(path, func(t *testing.T) {
			dir := affectedProject(t, src, maps.Clone(files))
			old, _ := os.ReadFile(filepath.Join(dir, path))
			change(t, dir, path, string(old)+"\n")
			r := preview(t, dir, "web-test", "api-test", "common-test", "tools::build")
			if r.Fallback == nil || r.Fallback.Code != affected.CodeRunefile || r.Fallback.Path != path {
				t.Errorf("fallback %+v", r.Fallback)
			}
			if got := verdicts(r); !slices.Equal(got, []string{"run web-test", "run api-test", "run common-test", "run tools::build"}) {
				t.Errorf("verdicts %v", got)
			}
		})
	}
	t.Run("imported and module tasks match from the project root", func(t *testing.T) {
		dir := affectedProject(t, src, maps.Clone(files))
		change(t, dir, "tools/x", "x\n")
		change(t, dir, "common/y", "y\n")
		r := preview(t, dir, "web-test", "common-test", "tools::build")
		if got := verdicts(r); !slices.Equal(got, []string{"skip web-test", "run common-test", "run tools::build"}) {
			t.Errorf("verdicts %v", got)
		}
	})
	t.Run("no repository", func(t *testing.T) {
		dir := t.TempDir()
		change(t, dir, "Runefile", "[cache(inputs=[\"web/**\"])]\nweb-test:\n    @touch web-test.done\n")
		stdout, stderr, err := runAffected(t, dir, AffectedFlags{}, Options{}, "web-test")
		if err != nil {
			t.Fatalf("%v\n%s", err, stderr)
		}
		if stdout != "" || !strings.Contains(stderr, "the project is not in a git repository: every task runs") {
			t.Errorf("stdout %q\nstderr %s", stdout, stderr)
		}
		if got := ran(t, dir); !slices.Equal(got, []string{"web-test"}) {
			t.Errorf("ran %v", got)
		}
	})
}

// FR-015, FR-016: what is selected runs as `rune TASK` runs it, after the
// report; what is not selected does not run.
func TestAffectedRun(t *testing.T) {
	src := `[cache(inputs=["shared/**"])]
setup:
    @touch setup.done

[cache(inputs=["web/**"])]
web-test: setup
    @touch web-test.done

[cache(inputs=["api/**"])]
api-test: setup
    @touch api-test.done

[cache(inputs=["docs/**"])]
docs:
    @touch docs.done

[cache(inputs=["bad/**"])]
bad: || cleanup
    @exit 7

cleanup:
    @touch cleanup.done

test: web-test api-test docs
`
	t.Run("selected tasks and their prerequisites run, shared ones once", func(t *testing.T) {
		dir := affectedProject(t, src, nil)
		change(t, dir, "shared/x", "x\n")
		_, stderr, err := runAffected(t, dir, AffectedFlags{}, Options{}, "test")
		if err != nil {
			t.Fatalf("%v\n%s", err, stderr)
		}
		if got := ran(t, dir); !slices.Equal(got, []string{"api-test", "setup", "web-test"}) {
			t.Errorf("ran %v", got)
		}
		if strings.Count(stderr, "running: setup") > 1 {
			t.Errorf("setup ran twice:\n%s", stderr)
		}
		if i, j := strings.Index(stderr, "affected: ran 2 of 3 tasks"), strings.Index(stderr, "running:"); i < 0 || (j >= 0 && j < i) {
			t.Errorf("the report is not before the run:\n%s", stderr)
		}
	})
	t.Run("nothing selected runs nothing", func(t *testing.T) {
		dir := affectedProject(t, src, nil)
		_, stderr, err := runAffected(t, dir, AffectedFlags{}, Options{}, "test")
		if err != nil || len(ran(t, dir)) != 0 {
			t.Errorf("err %v, ran %v\n%s", err, ran(t, dir), stderr)
		}
		if !strings.Contains(stderr, "affected: ran 0 of 3 tasks") {
			t.Errorf("stderr %s", stderr)
		}
	})
	t.Run("a failing task fails as a run does", func(t *testing.T) {
		dir := affectedProject(t, src, nil)
		change(t, dir, "bad/x", "x\n")
		_, stderr, err := runAffected(t, dir, AffectedFlags{}, Options{}, "bad")
		if CodeFor(err) != 7 {
			t.Errorf("exit %d (%v)\n%s", CodeFor(err), err, stderr)
		}
		if got := ran(t, dir); !slices.Equal(got, []string{"cleanup"}) {
			t.Errorf("ran %v", got)
		}
	})
	t.Run("an agent's run checks the selected tasks", func(t *testing.T) {
		policy := "[agent-allow(env=\"staging\")]\n[cache(inputs=[\"web/**\"])]\ndeploy env:\n    @touch deploy.done\n"
		dir := affectedProject(t, policy, nil)
		t.Setenv(agentRunVar, "1")
		if _, _, err := runAffected(t, dir, AffectedFlags{}, Options{}, "deploy", "prod"); err != nil {
			t.Errorf("an unselected task was checked: %v", err)
		}
		change(t, dir, "web/x", "x\n")
		_, stderr, err := runAffected(t, dir, AffectedFlags{}, Options{}, "deploy", "prod")
		if err == nil || len(ran(t, dir)) != 0 {
			t.Errorf("err %v, ran %v\n%s", err, ran(t, dir), stderr)
		}
	})
	t.Run("a selected [confirm] task still asks", func(t *testing.T) {
		dir := affectedProject(t, "[confirm]\n[cache(inputs=[\"web/**\"])]\nship:\n    @touch ship.done\n", nil)
		change(t, dir, "web/x", "x\n")
		opts := Options{Stdin: strings.NewReader("")}
		if _, _, err := runAffected(t, dir, AffectedFlags{}, opts, "ship"); err == nil || len(ran(t, dir)) != 0 {
			t.Errorf("unconfirmed: err %v, ran %v", err, ran(t, dir))
		}
		opts.Yes = true
		if _, _, err := runAffected(t, dir, AffectedFlags{}, opts, "ship"); err != nil || len(ran(t, dir)) != 1 {
			t.Errorf("confirmed: err %v, ran %v", err, ran(t, dir))
		}
	})
}

// US2, FR-023, FR-026: a preview prints the selection on standard output,
// runs nothing and writes nothing.
func TestAffectedDryRun(t *testing.T) {
	src := "set receipts\n\n[cache(inputs=[\"web/**\"])]\nweb-test: setup\n    @touch web-test.done\n\nsetup:\n    @touch setup.done\n"
	dir := affectedProject(t, src, map[string]string{".gitignore": "*.done\n"})
	change(t, dir, "web/x", "x\n")
	stdout, stderr, err := runAffected(t, dir, AffectedFlags{DryRun: true}, Options{}, "web-test")
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "affected: run  web-test  web/x matches web/**") || !strings.HasSuffix(stdout, "affected: would run 1 of 1 tasks\n") {
		t.Errorf("stdout %s", stdout)
	}
	if stderr != "" {
		t.Errorf("stderr %s", stderr)
	}
	if len(ran(t, dir)) != 0 {
		t.Errorf("ran %v", ran(t, dir))
	}
	if _, err := os.Stat(filepath.Join(dir, ".rune")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf(".rune exists: %v", err)
	}
	keys, _ := filepath.Glob(filepath.Join(os.Getenv("XDG_STATE_HOME"), "rune", "*"))
	if len(keys) != 0 {
		t.Errorf("a key was made: %v", keys)
	}

	if _, _, err := runAffected(t, dir, AffectedFlags{JSON: true}, Options{}, "web-test"); CodeFor(err) != ExitUsage {
		t.Errorf("--json without --dry-run: %v", err)
	}
	if _, _, err := runAffected(t, dir, AffectedFlags{}, Options{}); CodeFor(err) != ExitUsage || !errors.Is(err, errNoAffectedTask) {
		t.Errorf("no task: %v", err)
	}
	if _, _, err := runAffected(t, dir, AffectedFlags{}, Options{}, "nope"); CodeFor(err) != ExitUsage {
		t.Errorf("unknown task: %v", err)
	}
}

// FR-002: the command hides a task of its name, and says how to run it.
func TestAffectedTaskNote(t *testing.T) {
	dir := affectedProject(t, "affected:\n    @touch affected.done\n", nil)
	_, stderr, err := runAffected(t, dir, AffectedFlags{}, Options{})
	if CodeFor(err) != ExitUsage || !strings.Contains(stderr, `note: "affected" is also a task of this Runefile; run it with: rune -- affected`) {
		t.Errorf("err %v\n%s", err, stderr)
	}
	if err := Run(Options{Cwd: dir, Stdout: &bytes.Buffer{}, Stderr: &bytes.Buffer{}, Quiet: true}, []string{"affected"}); err != nil || len(ran(t, dir)) != 1 {
		t.Errorf("rune -- affected: %v, ran %v", err, ran(t, dir))
	}
}

// Spec 066: a task that only has dependencies and a check is not replaced by
// its dependencies, which would drop the check.
func TestAffectedRunsTheCheckOfABodylessTask(t *testing.T) {
	dir := affectedProject(t, groupsRunefile, map[string]string{"web/a.js": "a\n"})
	change(t, dir, "web/a.js", "changed\n")
	if _, stderr, err := runAffected(t, dir, AffectedFlags{}, Options{}, "checked"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if got := ran(t, dir); !slices.Contains(got, "checked") {
		t.Errorf("ran %v, without the check", got)
	}
}

func TestIsGroup(t *testing.T) {
	f := parseRunefile(t, groupsRunefile)
	tasks := map[string]bool{}
	for _, task := range f.Tasks {
		tasks[task.Name] = isGroup(task)
	}
	want := map[string]bool{"web-test": false, "api-test": false, "dir-test": false, "test": true, "all": true, "gated": false, "hooked": false, "ci": false, "checked": false}
	for name, group := range want {
		if tasks[name] != group {
			t.Errorf("isGroup(%s) = %v", name, tasks[name])
		}
	}
}
