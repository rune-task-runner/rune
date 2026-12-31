//go:build unix

package cli

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rune-task-runner/rune/internal/affected"
	"github.com/rune-task-runner/rune/internal/sandbox"
	"github.com/rune-task-runner/rune/mcpserver"
)

// confinedGoAdapter is the adapter of a Go project whose server enforces the
// stub sandbox: the queries run through the launcher and the worker.
func confinedGoAdapter(t *testing.T) (*mcpAdapter, *stubBackend, string) {
	t.Helper()
	dir := goProject(t, goModule())
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	change(t, resolved, "d/d.go", "package d\n\nfunc D() int { return 5 }\n")
	a := loadedAdapter(t, resolved)
	stub := &stubBackend{name: "bubblewrap", path: "/usr/bin/bwrap-stub"}
	base := filepath.Join(realTempDir(t), "base")
	a.sandbox = newSandboxState(sandbox.ModeEnforce, stub, os.Args[0], a.root, base, "", "", func(string) string { return "" }, time.Now)
	return a, stub, resolved
}

// A project reached through a symbolic link: the confined queries run in
// the resolved directory, and the packages they name still map.
func TestAffectedGoConfinedThroughLink(t *testing.T) {
	dir := goProject(t, goModule())
	change(t, dir, "d/d.go", "package d\n\nfunc D() int { return 5 }\n")
	link := filepath.Join(realTempDir(t), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Skipf("no symbolic links: %v", err)
	}
	a := loadedAdapter(t, link)
	stub := &stubBackend{name: "bubblewrap", path: "/usr/bin/bwrap-stub"}
	// As the server does: the workspace is the resolved project.
	a.sandbox = newSandboxState(sandbox.ModeEnforce, stub, os.Args[0], sandbox.Resolve(a.root), filepath.Join(realTempDir(t), "base"), "", "", func(string) string { return "" }, time.Now)
	_, r := callAffected(t, a, mcpserver.AffectedRequest{Name: "test", DryRun: true})
	if d := onlyDecision(t, r); d.Packages == nil || d.Packages.Whole || !slices.Equal(packageArgs(d), []string{"./d"}) {
		t.Errorf("packages %+v, why %+v", d.Packages, d.Packages.WholeReason)
	}
}

// onlyDecision is the one decision of a report about one candidate.
func onlyDecision(t *testing.T, r affected.Report) affected.Decision {
	t.Helper()
	if len(r.Decisions) != 1 {
		t.Fatalf("decisions %+v", r.Decisions)
	}
	return r.Decisions[0]
}

// Spec 065 R13: on a server that confines, the go list queries of a dry run
// and of a run go through the task's sandbox.
func TestAffectedGoConfined(t *testing.T) {
	a, stub, dir := confinedGoAdapter(t)
	_, r := callAffected(t, a, mcpserver.AffectedRequest{Name: "test", DryRun: true})
	d := onlyDecision(t, r)
	if d.Packages == nil || d.Packages.Whole || !slices.Equal(packageArgs(d), []string{"./d"}) {
		t.Fatalf("packages %+v", d.Packages)
	}
	queries := len(stub.specs)
	if queries < 3 {
		t.Fatalf("%d confined commands, want the three go list queries", queries)
	}
	for _, spec := range stub.specs {
		if spec.Network || spec.Workspace != a.root {
			t.Errorf("query spec %+v", spec)
		}
	}
	if len(ran(t, dir)) != 0 {
		t.Fatalf("a dry run ran %v", ran(t, dir))
	}

	res, _ := callAffected(t, a, mcpserver.AffectedRequest{Name: "test"})
	if !res.Ran || res.Result.ExitCode != 0 {
		t.Fatalf("run %+v", res)
	}
	if body, _ := os.ReadFile(filepath.Join(dir, "test.done")); string(body) != "go test -count=1 ./d\n" {
		t.Errorf("the body ran %q", body)
	}
	if len(stub.specs) < 2*queries+1 {
		t.Errorf("%d confined commands, want the queries and the body", len(stub.specs))
	}
}

// A sandbox that cannot start leaves no query to run unconfined: the Go
// candidate runs its whole scope, and the run itself is refused.
func TestAffectedGoSandboxUnavailable(t *testing.T) {
	a, stub, dir := confinedGoAdapter(t)
	stub.setProbe(sandbox.ErrNotFound)
	res, r := callAffected(t, a, mcpserver.AffectedRequest{Name: "test", DryRun: true})
	d := onlyDecision(t, r)
	if d.Packages == nil || !d.Packages.Whole || d.Packages.WholeReason.Code != affected.CodeGoMetadata || !strings.Contains(d.Packages.WholeReason.Detail, "the sandbox cannot run go list") {
		t.Errorf("packages %+v", d.Packages)
	}
	if res.Audit.Fallback != affected.CodeGoMetadata || len(stub.specs) != 0 {
		t.Errorf("audit %+v, %d confined commands", res.Audit, len(stub.specs))
	}
	if _, err := a.CallAffected(context.Background(), mcpserver.AffectedRequest{Name: "test"}); err == nil || !strings.Contains(err.Error(), "the sandbox is unavailable") {
		t.Errorf("run: %v", err)
	}
	if len(ran(t, dir)) != 0 {
		t.Errorf("ran %v", ran(t, dir))
	}
}

// A query's working directory outside the project is refused, never run.
func TestConfinedGoOutside(t *testing.T) {
	a, _, _ := confinedGoAdapter(t)
	eng := a.callEngine(context.Background(), a.tasks["test"], Options{}, a.maskSet, nil)
	confined, err := a.sandboxPreflight(context.Background(), eng, a.tasks["test"])
	if err != nil {
		t.Fatal(err)
	}
	eng.sandbox = confined
	err = eng.confinedGo(context.Background(), a.tasks["test"], t.TempDir(), nil, []string{"list", "-m"}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "is outside the project") {
		t.Errorf("err %v", err)
	}
}
