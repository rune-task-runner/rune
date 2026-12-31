package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/cache"
)

// Spec 067 on the command line. The bodies use shell builtins and the
// providers are stand-ins, so the tests run on every OS.

const secretAttr = "[secret(\"DB_PASSWORD\", from=\"vault:kv/app#password\")]\n"

// SC-003, FR-007: of a task, its dependency and its hooks, one has the value.
func TestSecretReachesOnlyItsTask(t *testing.T) {
	p := fakeProviders(t)
	const src = "dep:\n    @echo \"dep[$DB_PASSWORD]\"\n" +
		"after:\n    @echo \"after[$DB_PASSWORD]\"\n" +
		"rescue:\n    @echo \"rescue[$DB_PASSWORD]\"\n" +
		secretAttr + "t code: dep && after || rescue\n    @echo \"$DB_PASSWORD\" > got.txt\n    @echo \"t[$DB_PASSWORD]\"\n    @exit {{code}}\n"
	for code, want := range map[string]string{"0": "dep[]\nt[***]\nafter[]\n", "3": "dep[]\nt[***]\nrescue[]\n"} {
		dir := verifyProject(t, src, nil)
		stdout, stderr, err := runVerified(t, dir, Options{}, "t", code)
		if stdout != want || (err == nil) != (code == "0") {
			t.Errorf("exit %s: stdout %q, stderr %q, err %v", code, stdout, stderr, err)
		}
		if got := strings.TrimSpace(readFile(t, filepath.Join(dir, "got.txt"))); got != fetched {
			t.Errorf("the body had %q", got)
		}
	}
	p.wantCalls(2)
	if v, ok := os.LookupEnv("DB_PASSWORD"); ok {
		t.Errorf("this process has the variable: %q", v)
	}
}

// Every provider through the real path, with AWS as its bundle.
func TestSecretProviders(t *testing.T) {
	p := fakeProviders(t)
	p.answer("aws.out", `{"Version":1,"AccessKeyId":"AKIAEXAMPLE","SecretAccessKey":"aws-secret-key","SessionToken":"aws-session"}`)
	p.answer("op.out", "op-value")
	p.answer("gcloud.out", `{"payload":{"data":"Z2NwLXZhbHVl"}}`)
	t.Setenv("AWS_PROFILE", "ambient")
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "ambient")
	dir := verifyProject(t, "[secret(\"AWS_PROFILE\", from=\"aws-sso:prod\")]\n"+
		"[secret(\"OP\", from=\"op://Prod/db/password\")]\n[secret(\"GCP\", from=\"gcp-sm:projects/p/secrets/s/versions/1\")]\n"+
		"t:\n    @echo \"[$AWS_PROFILE$AWS_BEARER_TOKEN_BEDROCK] $AWS_ACCESS_KEY_ID $AWS_SECRET_ACCESS_KEY $AWS_SESSION_TOKEN $OP $GCP\" > got.txt\n", nil)
	if _, stderr, err := runVerified(t, dir, Options{}, "t"); err != nil {
		t.Fatalf("%v: %s", err, stderr)
	}
	if got := strings.TrimSpace(readFile(t, filepath.Join(dir, "got.txt"))); got != "[] AKIAEXAMPLE aws-secret-key aws-session op-value gcp-value" {
		t.Errorf("the body had %q", got)
	}
	p.wantCalls(3)
}

// FR-006: a cached body needs nothing, and its check does.
func TestSecretAndCache(t *testing.T) {
	p := fakeProviders(t)
	const cached = "[cache(inputs=[\"in\"], outputs=[\"out\"])]\n"
	files := map[string]string{"in": "1"}

	dir := verifyProject(t, cached+secretAttr+"t:\n    @echo x > out\n", files)
	for range 2 {
		if _, stderr, err := runVerified(t, dir, Options{}, "t"); err != nil {
			t.Fatalf("%v: %s", err, stderr)
		}
	}
	p.wantCalls(1)

	dir = verifyProject(t, cached+secretAttr+"[verify(\"test ${#DB_PASSWORD} = 14\")]\nt:\n    @echo x > out\n", files)
	for range 2 {
		if _, stderr, err := runVerified(t, dir, Options{}, "t"); err != nil {
			t.Fatalf("%v: %s", err, stderr)
		}
	}
	p.wantCalls(3) // one for each run, shared by the body and the check

	// The check could not run: that says nothing about what the body left.
	p.answer("vault.err", "permission denied")
	_, stderr, err := runVerified(t, dir, Options{}, "t")
	if err == nil || !strings.Contains(stderr, "access was denied") || strings.Contains(stderr, "verifying") {
		t.Errorf("err %v, stderr %q", err, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, ".rune", "cache")); err != nil {
		t.Error(err)
	}
	if err := os.Remove(filepath.Join(p.dir, "vault.err")); err != nil {
		t.Fatal(err)
	}
	if _, stderr, err := runVerified(t, dir, Options{}, "t"); err != nil || !strings.Contains(stderr, "cached: t") {
		t.Errorf("the record is gone: %v, %q", err, stderr)
	}
	if err := cache.Clear(dir); err != nil {
		t.Fatal(err)
	}
}

// Plan modes and listings fetch nothing.
func TestSecretIsNotFetchedWithoutARun(t *testing.T) {
	p := fakeProviders(t)
	dir := verifyProject(t, secretAttr+"[verify(\"true\")]\nt:\n    @echo body\n", nil)
	for _, opts := range []Options{{DryRun: true}, {Summary: true}, {List: true}, {Dump: true}} {
		if _, stderr, err := runVerified(t, dir, opts, "t"); err != nil {
			t.Errorf("%+v: %v: %s", opts, err, stderr)
		}
	}
	p.wantCalls(0)
}

// A failed fetch is a body that never ran: nothing of the task starts, no
// || hook fires, and the message has none of the provider's text.
func TestSecretFetchFails(t *testing.T) {
	p := fakeProviders(t)
	p.answer("vault.err", "Code: 403. Errors:\n* permission denied "+fetched)
	dir := verifyProject(t, "rescue:\n    @echo rescue\n"+secretAttr+"t: || rescue\n    @echo body\n", nil)
	stdout, stderr, err := runVerified(t, dir, Options{}, "t")
	if want := "rune: task \"t\" was not run: secret DB_PASSWORD (vault:kv/app#password): access was denied\n"; stdout != "" || stderr != want {
		t.Errorf("stdout %q, stderr %q, want %q", stdout, stderr, want)
	}
	if CodeFor(err) != ExitTaskFail {
		t.Errorf("exit code %d", CodeFor(err))
	}
}

// A task that runs as a || hook gets its own credential, and its failure to
// get one is the hook's.
func TestSecretInAFailureHook(t *testing.T) {
	p := fakeProviders(t)
	dir := verifyProject(t, secretAttr+"[verify(\"test ${#DB_PASSWORD} = 14\")]\nh:\n    @echo \"h ${#DB_PASSWORD} $DB_PASSWORD\"\nt: || h\n    @exit 3\n", nil)
	stdout, stderr, err := runVerified(t, dir, Options{}, "t")
	if stdout != "h 14 ***\n" || CodeFor(err) != 3 {
		t.Errorf("stdout %q, stderr %q, err %v", stdout, stderr, err)
	}
	p.answer("vault.err", "permission denied")
	stdout, stderr, err = runVerified(t, dir, Options{}, "t")
	if stdout != "" || CodeFor(err) != 3 || strings.Count(stderr, "access was denied") != 1 {
		t.Errorf("stdout %q, stderr %q, err %v", stdout, stderr, err)
	}
	p.wantCalls(2)
}

// SC-005: the lease of a task that passes or fails is revoked, before the
// && hooks run.
func TestSecretLeaseIsRevoked(t *testing.T) {
	p := fakeProviders(t)
	p.answer("vault.out", `{"lease_id":"kv/app/L1","lease_duration":3600,"renewable":true,"data":{"password":"`+fetched+`"}}`)
	dir := verifyProject(t, "after:\n    @echo after\n"+secretAttr+"t code: && after\n    @exit {{code}}\n", nil)
	for _, code := range []string{"0", "3"} {
		_, _, _ = runVerified(t, dir, Options{}, "t", code)
	}
	calls := p.calls()
	if len(calls) != 4 || calls[1] != "vault lease revoke kv/app/L1" || calls[3] != calls[1] {
		t.Errorf("calls %q", calls)
	}
}

// FR-012: a rune that a body of an agent's call started has no operator.
func TestSecretInAnAgentsNestedRun(t *testing.T) {
	p := fakeProviders(t)
	dir := verifyProject(t, secretAttr+"t:\n    @echo body\nouter: t\n    @echo outer\nplain:\n    @echo plain\n", nil)
	t.Setenv(agentRunVar, "1")
	for task, want := range map[string]string{
		"t":     `task "t" was not run: it uses the secret vault:kv/app#password, and only the operator of a server can allow one`,
		"outer": `task "outer" was not run: it runs "t", which uses the secret vault:kv/app#password, and only the operator of a server can allow one`,
	} {
		stdout, _, err := runVerified(t, dir, Options{}, task)
		if err == nil || err.Error() != want || stdout != "" {
			t.Errorf("%s: stdout %q, err %v", task, stdout, err)
		}
	}
	if stdout, _, err := runVerified(t, dir, Options{}, "plain"); err != nil || stdout != "plain\n" {
		t.Errorf("plain: %q, %v", stdout, err)
	}
	p.wantCalls(0)
}

// Without a set to mask with, a value is not fetched at all.
func TestSecretNeedsAMaskSet(t *testing.T) {
	p := fakeProviders(t)
	a := adapterFor(t, secretAttr+"t:\n    @echo body\n")
	e := &engine{tasks: a.tasks, root: a.root, ctx: t.Context()}
	s := e.secretsOf(a.tasks["t"])
	if err := s.fetch(); err == nil || !strings.Contains(err.Error(), "cannot mask") {
		t.Errorf("err = %v", err)
	}
	p.wantCalls(0)
}

func TestParseSecretAllowances(t *testing.T) {
	tasks := adapterFor(t, secretAttr+"[secret(\"X\", from=\"op://Prod/db main/password\")]\ndeploy:\n    @x\nplain:\n    @x\n").tasks
	refs, err := parseSecretAllowances([]string{"deploy=vault:kv/app#password", "deploy=op://Prod/db main/password"}, tasks)
	if err != nil || len(refs) != 2 || !refs["deploy=op://Prod/db main/password"] {
		t.Errorf("refs %v, err %v", refs, err)
	}
	for v, want := range map[string]string{
		"deploy":                       `--allow-secret: "deploy" is not TASK=REFERENCE, such as deploy=aws-sso:prod-deployer`,
		"deplyo=vault:kv/app#password": `unknown task in --allow-secret: deplyo (did you mean "deploy"?)`,
		"deploy=vault:kv/app":          `--allow-secret: "vault:kv/app" does not name a Vault path and a field: vault:PATH#FIELD`,
		"deploy=vault:kv/app#user":     `--allow-secret: task "deploy" has no [secret] from "vault:kv/app#user"`,
		"plain=vault:kv/app#password":  `--allow-secret: task "plain" has no [secret] from "vault:kv/app#password"`,
	} {
		_, err := parseSecretAllowances([]string{v}, tasks)
		var usage *UsageError
		if err == nil || err.Error() != want || !errors.As(err, &usage) {
			t.Errorf("%q: %v, want %s", v, err, want)
		}
	}
}
