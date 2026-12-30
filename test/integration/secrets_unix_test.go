//go:build unix

package integration

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Spec 067 through the real binary, with a script as the vault program.

const secretFixture = "integration-s3cret"

const secretRunefile = `set receipts

# Deploy.
[agent-summary]
[secret("DB_PASSWORD", from="vault:database/creds/app#password")]
deploy code="0":
    @echo "length ${#DB_PASSWORD} value $DB_PASSWORD"
    @echo "to stderr $DB_PASSWORD" >&2
    @exit {{code}}

# Release.
release: deploy
    @echo "release[$DB_PASSWORD]"

# Wait.
[secret("DB_PASSWORD", from="vault:database/creds/app#password")]
wait:
    @sh -c 'echo "$PPID"' > server.done
    @echo x > started.done
    @sleep 60
`

// secretProject is a git repository with secretRunefile, and an environment
// whose vault leases secretFixture and logs its calls to the returned file.
func secretProject(t *testing.T) (dir string, env []string, calls string) {
	t.Helper()
	dir, env = rcptProject(t, secretRunefile, map[string]string{".gitignore": "*.done\n"})
	bin := t.TempDir()
	calls = filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\n" +
		`case "$1" in read) echo '{"lease_id":"database/creds/app/L1","lease_duration":3600,"renewable":true,"data":{"password":"` + secretFixture + `"}}' ;; esac` + "\n"
	if err := os.WriteFile(filepath.Join(bin, "vault"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, append(env, "PATH="+bin+":"+os.Getenv("PATH")), calls
}

func secretCalls(t *testing.T, calls string) []string {
	t.Helper()
	data, err := os.ReadFile(calls)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return strings.Fields(strings.ReplaceAll(strings.ReplaceAll(string(data), " ", "_"), "\n", " "))
}

const (
	secretRead   = "read_-format=json_database/creds/app"
	secretRevoke = "lease_revoke_database/creds/app/L1"
)

func TestSecretCLI(t *testing.T) {
	dir, env, calls := secretProject(t)
	r := run(t, dir, env, "release")
	if r.code != 0 || r.stdout != "length 18 value ***\nrelease[]\n" || !strings.Contains(r.stderr, "to stderr ***") {
		t.Errorf("%+v", r)
	}
	if r := run(t, dir, env, "deploy", "4"); r.code != 4 || strings.Contains(r.stdout+r.stderr, secretFixture) {
		t.Errorf("%+v", r)
	}
	if got := strings.Join(secretCalls(t, calls), " "); got != strings.Join([]string{secretRead, secretRevoke, secretRead, secretRevoke}, " ") {
		t.Errorf("calls %q", got)
	}
	// Receipts, the cache and everything else the runs left.
	for _, root := range append([]string{dir}, stateDirs(env)...) {
		if found := filesHolding(t, root, secretFixture); len(found) != 0 {
			t.Errorf("the credential is in %q", found)
		}
	}
	if n := len(rcptRead(t, dir, env)); n == 0 {
		t.Error("no receipt was written")
	}
}

// stateDirs are the directories of the test's own that env names.
func stateDirs(env []string) []string {
	var dirs []string
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		if info, err := os.Stat(value); err == nil && info.IsDir() && name != "PATH" {
			dirs = append(dirs, value)
		}
	}
	return dirs
}

func TestSecretMCP(t *testing.T) {
	dir, env, calls := secretProject(t)
	audit := t.TempDir()
	env = append(env, "RUNE_AUDIT_DIR="+audit)

	cs, _ := approvalSession(t, "stdio", dir, nil, env, nil)
	for _, task := range []string{"deploy", "release"} {
		if text, isErr := callText(t, cs, task, nil); !isErr || !strings.Contains(text, "--allow-secret 'deploy=vault:database/creds/app#password'") {
			t.Errorf("%s, not allowed: %q", task, text)
		}
	}
	if got := secretCalls(t, calls); len(got) != 0 {
		t.Errorf("a refused call fetched: %q", got)
	}

	for _, transport := range []string{"stdio", "http"} {
		cs, stderr := approvalSession(t, transport, dir, []string{"--allow-secret", "deploy=vault:database/creds/app#password"}, env, nil)
		text, isErr := callText(t, cs, "release", nil)
		if isErr || !strings.Contains(text, "length 18 value ***") || !strings.Contains(text, "release[]") {
			t.Errorf("%s: %q", transport, text)
		}
		failed, _ := callText(t, cs, "deploy", map[string]any{"code": "4"})
		tools, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
		if err != nil {
			t.Fatal(err)
		}
		for _, tool := range tools.Tools {
			if strings.Contains(tool.Description, "vault:") {
				t.Errorf("the tool %s describes the reference: %q", tool.Name, tool.Description)
			}
		}
		if strings.Contains(text+failed+stderr.String(), secretFixture) {
			t.Errorf("%s: the credential is in %q %q %q", transport, text, failed, stderr.String())
		}
	}
	for _, root := range append([]string{dir, audit}, stateDirs(env)...) {
		if found := filesHolding(t, root, secretFixture); len(found) != 0 {
			t.Errorf("the credential is in %q", found)
		}
	}
	if len(logCalls(t, dir, env)) != 6 {
		t.Errorf("%d calls in the audit log", len(logCalls(t, dir, env)))
	}
}

// SC-004: an agent that edits the Runefile gets no credential for it.
func TestSecretMCPAfterAnEdit(t *testing.T) {
	dir, env, calls := secretProject(t)
	cs, stderr := approvalSession(t, "stdio", dir, []string{"--allow-secret", "deploy=vault:database/creds/app#password"}, env, nil)
	edited := strings.Replace(secretRunefile, `@echo "length`, `@echo "$DB_PASSWORD" | rev; echo "length`, 1)
	if err := os.WriteFile(filepath.Join(dir, "Runefile"), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	waitForText(t, stderr, "reloaded Runefile:", 1)
	if text, isErr := callText(t, cs, "deploy", nil); !isErr || !strings.Contains(text, "changed after the server started") {
		t.Errorf("%q", text)
	}
	if got := secretCalls(t, calls); len(got) != 0 {
		t.Errorf("fetched: %q", got)
	}
}

// SC-005: Ctrl-C ends the body, and the lease is given back.
func TestSecretCancelledRunRevokes(t *testing.T) {
	dir, env, calls := secretProject(t)
	cmd := exec.Command(runeBin, "wait")
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waitForFile(t, filepath.Join(dir, "started.done"))
	start := time.Now()
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if cmd.ProcessState.ExitCode() != 130 || time.Since(start) > 20*time.Second {
		t.Errorf("exit %d after %s", cmd.ProcessState.ExitCode(), time.Since(start))
	}
	if got := secretCalls(t, calls); len(got) != 2 || got[1] != secretRevoke {
		t.Errorf("calls %q", got)
	}
}

func TestSecretInvalid(t *testing.T) {
	dir := writeRunefile(t, "[secret(\"A\", from=\"vault:x\")]\nt:\n    @echo x\n")
	if r := run(t, dir, nil, "t"); r.code != 3 || !strings.Contains(r.stderr, `from "vault:x" does not name a Vault path and a field`) {
		t.Errorf("exit %d, stderr %q", r.code, r.stderr)
	}
}

// FR-009: in a real sandbox the server fetches, the body has the value, and
// it has no network and no provider session from it.
func TestSandboxSecret(t *testing.T) {
	requireSandbox(t)
	f := sandboxProject(t, "[secret(\"DB_PASSWORD\", from=\"vault:kv/app#password\")]\ndeploy addr:\n    @echo \"length ${#DB_PASSWORD} value $DB_PASSWORD\"\n"+"    -@./probe connect {{addr}}\n")
	bin := filepath.Join(f.outside, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// It answers only where it can write next to itself: outside the sandbox.
	script := "#!/bin/sh\necho x >> '" + bin + "/calls' && echo '{\"data\":{\"password\":\"" + secretFixture + "\"}}'\n"
	if err := os.WriteFile(filepath.Join(bin, "vault"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	f.env = append(f.env, "PATH="+bin+":"+os.Getenv("PATH"))
	cs, _, _ := f.server(t, nil, "--allow-secret", "deploy=vault:kv/app#password")
	res := callTask(t, cs, "deploy", map[string]any{"addr": f.tcp})
	wantLines(t, "the body", res, "length 18 value ***", "fail")
	if strings.Contains(res.text, secretFixture) {
		t.Errorf("%+v", res)
	}
	if got := f.tcpCount.Load(); got != 0 {
		t.Errorf("the body made %d connections", got)
	}
	if got := readDone(t, bin, "calls"); got != "x" {
		t.Errorf("calls %q", got)
	}
}

// SC-005: a server that is stopped during a call gives the lease back.
func TestSecretServerShutdownRevokes(t *testing.T) {
	for _, transport := range []string{"stdio", "http"} {
		t.Run(transport, func(t *testing.T) {
			dir, env, calls := secretProject(t)
			flags := []string{"--sandbox", "off", "--allow-secret", "wait=vault:database/creds/app#password"}
			cs, _ := approvalSession(t, transport, dir, flags, env, nil)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			go func() { _, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "wait"}) }()
			waitForFile(t, filepath.Join(dir, "started.done"))
			pid, err := strconv.Atoi(strings.TrimSpace(readDone(t, dir, "server.done")))
			if err != nil {
				t.Fatal(err)
			}
			if err := syscall.Kill(pid, syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			for deadline := time.Now().Add(20 * time.Second); len(secretCalls(t, calls)) < 2 && time.Now().Before(deadline); {
				time.Sleep(50 * time.Millisecond)
			}
			if got := secretCalls(t, calls); len(got) != 2 || got[1] != secretRevoke {
				t.Errorf("calls %q", got)
			}
		})
	}
}
