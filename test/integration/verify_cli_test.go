package integration

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/receipt"
)

// Spec 066: [verify] through the real binary. The bodies and checks use
// shell builtins, so they run on every OS.

const verifyRunefile = `# Deploy the service.
[verify("echo checking {{env}}; test {{env}} = staging || exit 22")]
deploy env:enum("staging", "production"): && announce || diagnose
    @echo deployed {{env}}

announce:
    @echo announced

diagnose:
    @echo "$RUNE_FAILED_TASK failed in $RUNE_FAILED_PHASE with $RUNE_FAILED_EXIT_CODE"

[verify("while true; do :; done", timeout="1s")]
slow:
    @echo body
`

func TestVerifyCLI(t *testing.T) {
	dir := writeRunefile(t, verifyRunefile)
	cases := []struct {
		args   []string
		code   int
		stdout string
		stderr string // a part of it
	}{
		{[]string{"deploy", "staging"}, 0, "deployed staging\nchecking staging\nannounced\n", "verifying: deploy\n"},
		{
			[]string{"deploy", "production"},
			22,
			"deployed production\nchecking production\ndeploy failed in verification with 22\n",
			"rune: verification of task \"deploy\" failed: exit status 22; the body had completed, and its effects remain\n",
		},
		{[]string{"slow"}, 1, "body\n", "rune: verification of task \"slow\" timed out after 1s; the body had completed, and its effects remain\n"},
		{[]string{"--dry-run", "deploy", "staging"}, 0, "", "would verify: deploy\n"},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			r := run(t, dir, nil, c.args...)
			if r.code != c.code || r.stdout != c.stdout || strings.Count(r.stderr, c.stderr) != 1 {
				t.Errorf("exit %d, stdout %q, stderr %q", r.code, r.stdout, r.stderr)
			}
			if c.code != 0 && strings.Count(r.stderr, "rune: ") != 1 {
				t.Errorf("the failure is said more than once: %q", r.stderr)
			}
		})
	}
}

// FR-005: nothing that only reads the Runefile runs a check.
func TestVerifyNotRunByReading(t *testing.T) {
	src := "# Build.\n[verify(\"echo x > checked\")]\nbuild:\n    @echo x > built\n"
	dir := writeRunefile(t, src)
	for _, args := range [][]string{{"--list"}, {"--summary", "build"}, {"--dump"}, {"--dry-run", "build"}, {"analyze"}, {"--fmt"}} {
		if r := run(t, dir, nil, args...); r.code != 0 {
			t.Errorf("%v: exit %d, %s", args, r.code, r.stderr)
		}
	}
	for _, name := range []string{"checked", "built"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
			t.Errorf("%s: a reading command ran it", name)
		}
	}
}

func TestVerifyInvalid(t *testing.T) {
	dir := writeRunefile(t, "[verify(\"true\", timeot=\"3s\")]\nbuild:\n    @echo x\n")
	r := run(t, dir, nil, "build")
	if r.code != 3 || !strings.Contains(r.stderr, `unknown [verify] argument "timeot" (expected timeout) (did you mean "timeout"?)`) {
		t.Errorf("exit %d, stderr %q", r.code, r.stderr)
	}
}

// US3 on the binary: a failed check leaves a failed receipt, no record, and
// `rune verify` does not accept the run.
func TestVerifyRecords(t *testing.T) {
	src := "set receipts\n\n[cache(inputs = [\"in.txt\"])]\n[verify(\"test -f ok.log\")]\nbuild:\n    @echo x >> ran.log\n"
	dir, env := rcptProject(t, src, map[string]string{".gitignore": "*.log\n", "in.txt": "a\n"})
	if r := run(t, dir, env, "build"); r.code != 1 {
		t.Fatalf("%+v", r)
	}
	rc := rcptRead(t, dir, env)[0]
	if rc.Status != receipt.StatusFailed || rc.Verification == nil || rc.Verification.Outcome != "failed" || *rc.Verification.ExitCode != 1 {
		t.Errorf("receipt = %+v, verification %+v", rc, rc.Verification)
	}
	if r := rcptVerify(t, dir, env, "HEAD", "build"); r.code != 1 {
		t.Errorf("rune verify accepted a run whose check failed: %+v", r)
	}
	if err := os.WriteFile(filepath.Join(dir, "ok.log"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if r := run(t, dir, env, "build"); r.code != 0 || strings.Contains(r.stderr, "cached: ") {
		t.Errorf("after the failed check: %+v", r)
	}
	if r := rcptVerify(t, dir, env, "HEAD", "build"); r.code != 0 {
		t.Errorf("rune verify: %+v", r)
	}
	if r := run(t, dir, env, "build"); r.code != 0 || !strings.Contains(r.stderr, "cached: build\nverifying: build\n") {
		t.Errorf("the cached run: %+v", r)
	}
}

// A CI job fails with its check.
func TestVerifyCIRun(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := writeRunefile(t, "[verify(\"exit 7\")]\nbuild:\n    @echo built\n")
	if r := run(t, dir, nil, "ci", "run", "build"); r.code != 7 || !strings.Contains(r.stderr, `verification of task "build" failed: exit status 7`) {
		t.Errorf("%+v", r)
	}
}
