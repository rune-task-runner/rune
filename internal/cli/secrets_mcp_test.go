package cli

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rune-task-runner/rune/mcpserver"
)

// Spec 067 for an agent's call.

const secretGrant = "=vault:kv/app#password"

// allowSecrets is what the operator of the adapter's server allowed.
func allowSecrets(a *mcpAdapter, grants ...string) *mcpAdapter {
	a.secretsAllowed = &secretAllowance{refs: map[string]bool{}}
	for _, g := range grants {
		a.secretsAllowed.refs[g] = true
	}
	return a
}

// SC-002, FR-010: a reference nobody allowed stops the call before anything
// runs or is fetched, wherever the call would reach it.
func TestMCPSecretNeedsAnAllowance(t *testing.T) {
	p := fakeProviders(t)
	const src = secretAttr + "t:\n    @echo \"t ${#DB_PASSWORD} $DB_PASSWORD\"\n" +
		"first:\n    @echo x > ran.txt\n" +
		"dep: first t\n    @echo dep\n" +
		"hook: first && t\n    @echo hook\n" +
		"rescue: first || t\n    @echo rescue\n" +
		"plain:\n    @echo plain\n"
	const why = "uses the secret vault:kv/app#password, which the operator has not allowed; they can start the server with --allow-secret 't=vault:kv/app#password'"
	for _, grants := range [][]string{nil, {"dep" + secretGrant}, {"t=vault:kv/app#user"}} {
		a := allowSecrets(adapterFor(t, src), grants...)
		for task, want := range map[string]string{
			"t":      `task "t" was not run: it ` + why,
			"dep":    `task "dep" was not run: it runs "t", which ` + why,
			"hook":   `task "hook" was not run: it runs "t", which ` + why,
			"rescue": `task "rescue" was not run: it runs "t", which ` + why,
		} {
			if _, err := a.Call(t.Context(), task, nil); err == nil || err.Error() != want {
				t.Errorf("%v, %s: %v", grants, task, err)
			}
		}
		if ran, _ := filepath.Glob(filepath.Join(a.workDir, "*")); len(ran) != 0 {
			t.Errorf("something ran: %q", ran)
		}
		if res := callTask(t, a, "plain"); res.Stdout != "plain\n" {
			t.Errorf("plain: %+v", res)
		}
	}
	p.wantCalls(0)

	a := allowSecrets(adapterFor(t, src), "t"+secretGrant)
	if res := callTask(t, a, "dep"); res.Stdout != "t 14 ***\ndep\n" {
		t.Errorf("allowed: %+v", res)
	}
	p.wantCalls(1)
}

// SC-002: the checks of the call come before the fetch.
func TestMCPSecretComesAfterPolicyAndApproval(t *testing.T) {
	p := fakeProviders(t)
	a := allowSecrets(adapterFor(t, "[agent-allow(env=\"staging\")]\n[confirm]\n"+secretAttr+"t env:\n    @echo body\n"), "t"+secretGrant)
	if _, err := a.Call(t.Context(), "t", map[string]string{"env": "prod"}); err == nil || !strings.Contains(err.Error(), "agent policy requires") {
		t.Errorf("policy: %v", err)
	}
	// Nobody granted or approved the destructive task.
	if res, err := a.Call(t.Context(), "t", map[string]string{"env": "staging"}); err == nil && res.ExitCode == 0 {
		t.Errorf("unapproved: %+v", res)
	}
	p.wantCalls(0)
	a.grants = map[string]bool{"t": true}
	if res, err := a.Call(t.Context(), "t", map[string]string{"env": "staging"}); err != nil || res.Stdout != "body\n" {
		t.Errorf("granted: %+v, %v", res, err)
	}
	p.wantCalls(1)
}

// A failed fetch tells the agent why nothing ran.
func TestMCPSecretFetchFails(t *testing.T) {
	p := fakeProviders(t)
	p.answer("vault.err", "missing client token "+fetched)
	res := callTask(t, allowSecrets(adapterFor(t, secretAttr+"t:\n    @echo body\n"), "t"+secretGrant), "t")
	if want := "rune: task \"t\" was not run: secret DB_PASSWORD (vault:kv/app#password): the session has ended or was never started; sign in with \"vault login\"\n"; res.ExitCode != 1 || res.Stdout != "" || res.Stderr != want {
		t.Errorf("result %+v", res)
	}
}

// FR-011: what the operator allowed holds for the Runefile and settings they
// started the server with, and again once a change is undone.
func TestSecretAllowanceEndsWithAChange(t *testing.T) {
	p := fakeProviders(t)
	const src = "set dotenv := \".env\"\n" + secretAttr + "t:\n    @echo body\nplain:\n    @echo plain\n"
	fx := startReload(t, map[string]string{"Runefile": src, ".env": "A=1\n"}, func(r *reloader) {
		r.secrets = map[string]bool{"t" + secretGrant: true}
		r.approved = loadFor(t, r).ident
	})
	call := func(task string) string {
		t.Helper()
		res, err := fx.cs.CallTool(t.Context(), &mcp.CallToolParams{Name: task})
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].(*mcp.TextContent).Text
	}
	if got := call("t"); !strings.Contains(got, "body") {
		t.Fatalf("at start: %q", got)
	}
	// Reloads run in the background: ask until the answer is the expected one.
	eventually := func(what, want string) {
		t.Helper()
		got := ""
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			if got = call("t"); strings.Contains(got, want) {
				return
			}
		}
		t.Fatalf("%s: %q, want %q", what, got, want)
	}
	for _, c := range []struct{ name, changed, restored string }{
		{"Runefile", src + "added:\n    @echo $DB_PASSWORD\n", src},
		{".env", "A=2\n", "A=1\n"},
	} {
		fx.write(c.name, c.changed)
		eventually(c.name+" changed", "changed after the server started")
		if got := call("plain"); !strings.Contains(got, "plain") {
			t.Errorf("%s changed: plain gives %q", c.name, got)
		}
		fx.write(c.name, c.restored)
		eventually(c.name+" restored", "body")
	}
	if n := len(p.calls()); n < 3 {
		t.Errorf("%d fetches", n)
	}
}

func loadFor(t *testing.T, r *reloader) *mcpAdapter {
	t.Helper()
	a, _, err := newMCPAdapter(r.opts, r.runefile)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// FR-012: the endpoint of an (agent) task allows nothing.
func TestSecretIsRefusedOnTheAgentEndpoint(t *testing.T) {
	p := fakeProviders(t)
	a := adapterFor(t, secretAttr+"t:\n    @echo body\n")
	e := &engine{file: a.file, tasks: a.tasks, assigns: a.assigns, root: a.root, workDir: a.workDir, goos: a.goos, now: a.now, opts: Options{Stderr: &bytes.Buffer{}}}
	if _, err := e.newAgentAdapter().Call(t.Context(), "t", nil); err == nil || !strings.Contains(err.Error(), "only the operator of a server can allow one") {
		t.Errorf("err = %v", err)
	}
	p.wantCalls(0)
}

// What the run of an (agent) task fetched is masked in what its agent's calls
// return too: a dependency can have left the value in a file.
func TestSecretIsMaskedOnTheAgentEndpoint(t *testing.T) {
	a := adapterFor(t, "show:\n    @echo "+fetched+"\n")
	set := a.maskSet.Growing()
	set.Add(fetched)
	e := &engine{file: a.file, tasks: a.tasks, assigns: a.assigns, root: a.root, workDir: a.workDir, goos: a.goos, now: a.now, secrets: set, opts: Options{Stderr: &bytes.Buffer{}}}
	if res := callTask(t, e.newAgentAdapter(), "show"); res.Stdout != "***\n" {
		t.Errorf("result = %+v", res)
	}
}

// The [context] hook runs for an agent too: it needs the allowance and its
// text is masked.
func TestSecretInTheContextHook(t *testing.T) {
	p := fakeProviders(t)
	a := adapterFor(t, "[context]\n"+secretAttr+"ctx:\n    @echo \"ctx ${#DB_PASSWORD} $DB_PASSWORD\"\n")
	var stderr bytes.Buffer
	if got := a.gatherContext(t.Context(), &stderr); !strings.Contains(got, "failed") {
		t.Errorf("not allowed: %q, stderr %q", got, stderr.String())
	}
	p.wantCalls(0)
	if got := allowSecrets(a, "ctx"+secretGrant).gatherContext(t.Context(), &stderr); strings.TrimSpace(got) != "ctx 14 ***" {
		t.Errorf("allowed: %q, stderr %q", got, stderr.String())
	}
}

// SC-001: every part of a result, for a task that prints its credential
// everywhere it can.
func TestMCPSecretIsMaskedEverywhere(t *testing.T) {
	fakeProviders(t)
	a := allowSecrets(adapterFor(t, "set unmasked := [\"DB_PASSWORD\"]\n"+
		"[agent-summary]\n[problems(\"go\")]\n"+secretAttr+
		"t: || h\n"+
		"    @echo \"out $DB_PASSWORD\"\n    @echo \"err $DB_PASSWORD\" >&2\n"+
		"    @printf 'fetched-'; printf 's3cret\\n'\n"+
		"    @echo \"main.go:3:1: undefined: $DB_PASSWORD\"\n"+
		"    @echo \"$DB_PASSWORD\" > left.txt\n    @exit 3\n"+
		"h:\n    @read -r v < left.txt; echo \"fix $v\"\n"), "t"+secretGrant)
	res := callTask(t, a, "t")
	if res.ExitCode != 3 || res.Failure == nil || res.Problems == nil {
		t.Fatalf("result = %+v", res)
	}
	assertNoSecret(t, res)
	if !strings.Contains(res.Stdout, "out ***\n***\n") || !strings.Contains(res.Stderr, "err ***") || !strings.Contains(res.FixSuggestion, "fix ***") {
		t.Errorf("result = %+v", res)
	}
}

// A failing line and a check that quote the credential as text.
func TestMCPSecretInErrorsAndChecks(t *testing.T) {
	fakeProviders(t)
	a := allowSecrets(adapterFor(t, "[agent-summary]\n"+secretAttr+"t:\n    @false "+fetched+"\n"+
		"[agent-summary]\n[verify(\"echo $DB_PASSWORD; exit 4 # "+fetched+"\")]\n"+secretAttr+"v:\n    @echo body\n"), "t"+secretGrant, "v"+secretGrant)
	for task, code := range map[string]int{"t": 1, "v": 4} {
		res := callTask(t, a, task)
		if res.ExitCode != code || res.Failure == nil {
			t.Errorf("%s: %+v", task, res)
		}
		assertNoSecret(t, res)
	}
}

func assertNoSecret(t *testing.T, res mcpserver.Result) {
	t.Helper()
	doc, err := maskedJSON(res, func(s string) string { return s })
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(doc), fetched) {
		t.Errorf("the result has the credential: %s", doc)
	}
}

// FR-008, US3.3: calls that run at once have their own values, and the
// adapter keeps none.
func TestMCPSecretsOfConcurrentCalls(t *testing.T) {
	p := fakeProviders(t)
	p.answer("vault.out", `{"data":{"password":"value-%-end"}}`)
	a := allowSecrets(adapterFor(t, secretAttr+"t name:\n    @echo \"$DB_PASSWORD\" > {{name}}.txt\n    @echo \"$DB_PASSWORD\"\n"), "t"+secretGrant)
	names := []string{"a", "b", "c", "d"}
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Go(func() {
			if res, err := a.Call(context.Background(), "t", map[string]string{"name": name}); err != nil || res.Stdout != "***\n" {
				t.Errorf("%s: %+v, %v", name, res, err)
			}
		})
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, name := range names {
		got := strings.TrimSpace(readFile(t, filepath.Join(a.workDir, name+".txt")))
		if !strings.HasPrefix(got, "value-") || seen[got] {
			t.Errorf("%s had %q", name, got)
		}
		seen[got] = true
		if a.maskText(got) != got {
			t.Error("the adapter kept a call's value")
		}
	}
	p.wantCalls(4)
}

// A service has no secrets of its own, and what it depends on can.
func TestSecretOfAServiceDependency(t *testing.T) {
	fakeProviders(t)
	a := adapterFor(t, secretAttr+"prepare:\n    @echo \"$DB_PASSWORD\"\n    @exit 3\n[service(ready=\"http://127.0.0.1:1/\")]\nweb: prepare\n    @echo up\n")
	var out, errb bytes.Buffer
	start := func() error {
		_, err := a.StartService(t.Context(), mcpserver.ServiceRequest{
			Task: "web", Stdout: &out, Stderr: &errb,
			Admit: func(mcpserver.ServiceIdentity) error { return nil },
		})
		return err
	}
	if err := start(); err == nil || !strings.Contains(err.Error(), `it runs "prepare", which uses the secret`) {
		t.Errorf("not allowed: %v", err)
	}
	allowSecrets(a, "prepare"+secretGrant)
	if err := start(); err == nil || out.String() != "***\n" || strings.Contains(err.Error()+errb.String(), fetched) {
		t.Errorf("err %v, stdout %q, stderr %q", err, out.String(), errb.String())
	}
}

// The summary of a plan is shown by a later call, which does not know what
// the call that made the plan fetched.
func TestSecretInAPlanSummary(t *testing.T) {
	fakeProviders(t)
	a, _ := planAdapter(t, "[plan(file=\"tfplan\", summary=\"tfplan.txt\")]\n"+secretAttr+
		"plan:\n    @echo plan > tfplan\n    @echo \"password = $DB_PASSWORD\" > tfplan.txt\n"+
		"[applies(\"plan\")]\napply:\n    @echo applied\n")
	allowSecrets(a, "plan"+secretGrant)
	if res := callTask(t, a, "plan"); res.ExitCode != 0 {
		t.Fatalf("plan: %+v", res)
	}
	var shown string
	_, err := a.CallApproved(t.Context(), "apply", nil, nil, nil, func(_ context.Context, req mcpserver.ApprovalRequest) error {
		shown = req.Plan.Summary
		return nil
	})
	if err != nil || shown != "password = ***\n" {
		t.Errorf("summary %q, err %v", shown, err)
	}
}

// FR-018: a [context] task that succeeds drops what it printed on standard
// error, so the operator is told of a lease that was not given back.
func TestSecretLeaseWarningReachesTheOperator(t *testing.T) {
	p := fakeProviders(t)
	p.answer("vault.out", `{"lease_id":"kv/app/L1","lease_duration":3600,"data":{"password":"`+fetched+`"}}`)
	p.answer("vault-lease.err", "permission denied "+fetched)
	a := allowSecrets(adapterFor(t, "[context]\n"+secretAttr+"ctx:\n    @echo ready\n"), "ctx"+secretGrant)
	var operator, stderr bytes.Buffer
	a.stderr = &operator
	if got := a.gatherContext(t.Context(), &stderr); strings.TrimSpace(got) != "ready" {
		t.Errorf("context %q, stderr %q", got, stderr.String())
	}
	if want := "warning: could not revoke the lease of vault:kv/app; it ends by itself: access was denied\n"; operator.String() != want {
		t.Errorf("the operator read %q, want %q", operator.String(), want)
	}
}

// Only a Runefile with a [secret] has its dotenv file watched, and the file is
// not one of the Runefile's.
func TestDotenvIsWatchedForSecrets(t *testing.T) {
	for attr, want := range map[string]int{"": 1, secretAttr: 2} {
		dir := verifyProject(t, "set dotenv := \".env\"\n"+attr+"t:\n    @echo x\n", map[string]string{".env": "A=1\n"})
		a, rec, err := loadMCPAdapter(t.Context(), Options{Cwd: dir, Stderr: &bytes.Buffer{}}, filepath.Join(dir, "Runefile"))
		if err != nil {
			t.Fatal(err)
		}
		if len(rec.paths) != want || len(a.loaded) != 1 || len(a.missing) != 0 {
			t.Errorf("%q: watched %q, loaded %q, missing %q", attr, rec.paths, a.loaded, a.missing)
		}
		if want == 2 && rec.paths[1] != filepath.Join(dir, ".env") {
			t.Errorf("watched %q", rec.paths)
		}
	}
}
