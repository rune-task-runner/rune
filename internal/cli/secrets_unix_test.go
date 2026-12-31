//go:build unix

package cli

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

	"github.com/rune-task-runner/rune/internal/runtime/shell"
)

// waitForPid is the process number a body wrote to path.
func waitForPid(t *testing.T, path string) int {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		data, _ := os.ReadFile(path)
		if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && strings.HasSuffix(string(data), "\n") {
			return pid
		}
	}
	t.Fatalf("nothing in %s", path)
	return 0
}

// SC-005: a program that a body started and that keeps its output open does
// not keep the lease. An agent's call ends it too.
func TestSecretIsGivenBackWhenAChildHoldsTheOutput(t *testing.T) {
	const lines = "sleep 60 & echo $! > pid; wait"
	src := "set python := [\"sh\"]\n" + secretAttr + "script (python):\n    " + lines + "\n" +
		secretAttr + "lines:\n    @sh -c '" + lines + "'\n"
	for _, task := range []string{"script", "lines"} {
		for _, surface := range []string{surfaceMCP, surfaceCLI} {
			t.Run(task+"/"+surface, func(t *testing.T) {
				p := fakeProviders(t)
				p.answer("vault.out", `{"lease_id":"kv/app/L1","lease_duration":3600,"data":{"password":"`+fetched+`"}}`)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				dir := verifyProject(t, src, nil)
				done := make(chan struct{})
				go func() {
					defer close(done)
					if surface == surfaceCLI {
						_, _, _ = runVerified(t, dir, Options{Ctx: ctx}, task) //nolint:contextcheck // Options carries ctx
						return
					}
					a := allowSecrets(adapterFor(t, src), task+secretGrant)
					a.root, a.workDir = dir, dir
					_, _ = a.Call(ctx, task, nil)
				}()
				pid := waitForPid(t, filepath.Join(dir, "pid"))
				defer func() { _ = syscall.Kill(pid, syscall.SIGKILL) }()
				cancel()
				select {
				case <-done:
				case <-time.After(abandonDelay + 5*time.Second):
					t.Fatal("the run did not return")
				}
				if calls := p.calls(); len(calls) != 2 || calls[1] != "vault lease revoke kv/app/L1" {
					t.Errorf("calls %q", calls)
				}
				if surface == surfaceMCP {
					for deadline := time.Now().Add(2 * time.Second); running(pid); time.Sleep(20 * time.Millisecond) {
						if time.Now().After(deadline) {
							t.Fatal("the program is still running")
						}
					}
				}
			})
		}
	}
}

// A program and what it started are asked to end before their tree is ended,
// and what a program leaves behind when it ends well keeps its output.
func TestRunBodyTree(t *testing.T) {
	const asks = "trap 'echo asked > asked; exit 0' INT; echo $$ > pid; while :; do sleep 0.05; done"
	for name, command := range map[string]func(context.Context) *exec.Cmd{
		"program": func(context.Context) *exec.Cmd { return exec.Command("sh", "-c", asks) },
		// As the interpreter of a script body is started.
		"with a context": func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, "sh", "-c", asks) },
		"child":          func(context.Context) *exec.Cmd { return exec.Command("sh", "-c", `sh -c "$1"; true`, "sh", asks) },
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var out strings.Builder
			cmd := command(ctx)
			cmd.Dir, cmd.Stdout = t.TempDir(), &out
			ran := make(chan error, 1)
			go func() { ran <- runBodyTree(ctx, cmd) }()
			waitForPid(t, filepath.Join(cmd.Dir, "pid"))
			cancel()
			<-ran
			if got, _ := os.ReadFile(filepath.Join(cmd.Dir, "asked")); string(got) != "asked\n" {
				t.Errorf("the program was not asked: %q", got)
			}
		})
	}

	var out strings.Builder
	late := exec.Command("sh", "-c", "(sleep 0.3; echo late) & echo first")
	late.Stdout = &out
	if err := runBodyTree(t.Context(), late); err != nil || out.String() != "first\nlate\n" {
		t.Errorf("err %v, stdout %q", err, out.String())
	}
}

// FR-007: the prompt of an (agent) task has nothing the run fetched, and
// still has what its author put there.
func TestSecretIsNotInAnAgentPrompt(t *testing.T) {
	const src = "set agent_cmd := [\"sh\", \"-c\", \"printf %s \\\"$1\\\" > prompt\", \"stub\"]\n" +
		secretAttr + "report:\n    @echo \"$DB_PASSWORD\" > report.txt\n" +
		"review (agent): report\n    Review {{read(\"report.txt\")}} with {{env(\"API_TOKEN\")}}\n"
	fakeProviders(t)
	t.Setenv("API_TOKEN", "authors-own")
	t.Setenv("RUNE_SANDBOX", "off")
	check := func(t *testing.T, dir string) {
		t.Helper()
		got := readFile(t, filepath.Join(dir, "prompt"))
		if strings.Contains(got, fetched) || !strings.Contains(got, "***") || !strings.Contains(got, "authors-own") {
			t.Errorf("prompt %q", got)
		}
	}
	t.Run("command line", func(t *testing.T) {
		dir := verifyProject(t, src, nil)
		t.Chdir(dir)
		if _, stderr, err := runVerified(t, dir, Options{AuditDir: t.TempDir(), AuditRetention: "0", SandboxEnv: "off"}, "review"); err != nil {
			t.Fatalf("%v: %s", err, stderr)
		}
		check(t, dir)
	})
	t.Run("confined", func(t *testing.T) {
		a, _ := confinedAdapter(t, src)
		t.Chdir(a.root)
		if res := callTask(t, allowSecrets(a, "report"+secretGrant), "review"); res.ExitCode != 0 {
			t.Fatalf("%+v", res)
		}
		check(t, a.root)
	})
}

// A run without a mask set has a prompt all the same.
func TestAgentPromptWithoutSecrets(t *testing.T) {
	if got := (&engine{}).agentPrompt([]shell.Line{{Text: "Review."}}); got != "Review.\n" {
		t.Errorf("prompt %q", got)
	}
}
