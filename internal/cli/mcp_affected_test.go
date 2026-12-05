package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rune-task-runner/rune/internal/affected"
	"github.com/rune-task-runner/rune/internal/audit"
	"github.com/rune-task-runner/rune/internal/receipt"
	"github.com/rune-task-runner/rune/mcpserver"
)

const mcpAffectedRunefile = `[affected]
[cache(inputs=["web/**"])]
web-test:
    @touch web-test.done

[affected]
[cache(inputs=["api/**"])]
api-test:
    @touch api-test.done

[affected]
test: web-test api-test

[affected]
[agent-allow(env="staging")]
[cache(inputs=["deploy/**"])]
deploy env="staging":
    @touch deploy.done
`

func loadedAdapter(t *testing.T, dir string) *mcpAdapter {
	t.Helper()
	a, _, err := loadMCPAdapter(context.Background(), Options{Stderr: &bytes.Buffer{}, Version: "1.0.0"}, filepath.Join(dir, "Runefile"))
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func callAffected(t *testing.T, a *mcpAdapter, req mcpserver.AffectedRequest) (mcpserver.AffectedResult, affected.Report) {
	t.Helper()
	res, err := a.CallAffected(context.Background(), req)
	if err != nil {
		t.Fatalf("CallAffected: %v", err)
	}
	var r affected.Report
	if err := json.Unmarshal(res.Report, &r); err != nil {
		t.Fatalf("report: %v\n%s", err, res.Report)
	}
	return res, r
}

// Spec 065 FR-028, SC-005: the tool selects as the command does, and runs
// what it selects through the call's engine.
func TestCallAffected(t *testing.T) {
	dir := affectedProject(t, mcpAffectedRunefile, nil)
	change(t, dir, "web/x", "x\n")
	a := loadedAdapter(t, dir)

	res, r := callAffected(t, a, mcpserver.AffectedRequest{Name: "test", DryRun: true})
	if res.Ran || len(ran(t, dir)) != 0 {
		t.Fatalf("a dry run ran %v", ran(t, dir))
	}
	cli := preview(t, dir, "test")
	r.SelectionMs, cli.SelectionMs = 0, 0
	got, _ := json.Marshal(r)
	want, _ := json.Marshal(cli)
	if !bytes.Equal(got, want) {
		t.Errorf("the tool and the command disagree:\ntool    %s\ncommand %s", got, want)
	}
	if res.Summary != "test: would run 1 of 2 tasks (changes since HEAD)" {
		t.Errorf("summary %q", res.Summary)
	}
	if res.Audit != (mcpserver.AuditAffected{Base: "HEAD", DryRun: true, Unit: "tasks", Ran: 1, Of: 2}) {
		t.Errorf("audit %+v", res.Audit)
	}

	res, _ = callAffected(t, a, mcpserver.AffectedRequest{Name: "test"})
	if !res.Ran || res.Result.ExitCode != 0 || !slices.Equal(ran(t, dir), []string{"web-test"}) {
		t.Errorf("run: %+v, ran %v", res, ran(t, dir))
	}
	if res.Summary != "test: ran 1 of 2 tasks (changes since HEAD)" {
		t.Errorf("summary %q", res.Summary)
	}

	if err := os.RemoveAll(filepath.Join(dir, "web")); err != nil {
		t.Fatal(err)
	}
	res, _ = callAffected(t, a, mcpserver.AffectedRequest{Name: "api-test"})
	if res.Ran || res.Summary != "api-test: ran nothing: no file changed (changes since HEAD)" {
		t.Errorf("nothing: %+v", res)
	}
}

// A change to the Runefile runs every candidate on the tool too.
func TestCallAffectedFallback(t *testing.T) {
	dir := affectedProject(t, mcpAffectedRunefile, nil)
	a := loadedAdapter(t, dir)
	change(t, dir, "Runefile", mcpAffectedRunefile+"\n")
	res, r := callAffected(t, a, mcpserver.AffectedRequest{Name: "test", DryRun: true})
	if r.Fallback == nil || r.Fallback.Code != affected.CodeRunefile || res.Audit.Fallback != affected.CodeRunefile {
		t.Errorf("report %+v, audit %+v", r.Fallback, res.Audit)
	}
	if res.Summary != "test: would run every task: Runefile changed" {
		t.Errorf("summary %q", res.Summary)
	}
}

// FR-029: the agent's value rules refuse a value with or without dryRun.
func TestCallAffectedPolicy(t *testing.T) {
	dir := affectedProject(t, mcpAffectedRunefile, nil)
	a := loadedAdapter(t, dir)
	for _, dry := range []bool{true, false} {
		_, err := a.CallAffected(context.Background(), mcpserver.AffectedRequest{Name: "deploy", Args: map[string]string{"env": "prod"}, DryRun: dry})
		if err == nil || !strings.Contains(err.Error(), "prod") {
			t.Errorf("dry %v: %v", dry, err)
		}
	}
	for _, req := range []mcpserver.AffectedRequest{
		{Name: "nope", DryRun: true},
		{Name: "nope"},
	} {
		if _, err := a.CallAffected(context.Background(), req); err == nil {
			t.Errorf("%+v: no error", req)
		}
	}
}

// A narrowed value the agent's rules refuse runs the whole scope instead.
func TestCallAffectedGoPolicy(t *testing.T) {
	src := `[affected("go", packages="pkgs")]
[agent-allow(pkgs="./...")]
[cache(inputs=["**/*.go"])]
test pkgs="./...":
    @echo "{{pkgs}}" > test.done
`
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	dir := affectedProject(t, src, goModule())
	change(t, dir, "d/d.go", "package d\n\nfunc D() int { return 5 }\n")
	a := loadedAdapter(t, dir)
	res, r := callAffected(t, a, mcpserver.AffectedRequest{Name: "test"})
	d := r.Decisions[0]
	if d.Packages == nil || !d.Packages.Whole || d.Packages.WholeReason.Code != affected.CodeGoPolicy || res.Audit.Fallback != affected.CodeGoPolicy {
		t.Errorf("packages %+v", d.Packages)
	}
	if body, _ := os.ReadFile(filepath.Join(dir, "test.done")); string(body) != "./...\n" {
		t.Errorf("the body ran with %q", body)
	}
	// From the command line nothing narrows the agent's value: a person's
	// run is not held to [agent-allow].
	if d := goDecision(t, dir, "test"); d.Packages.Whole {
		t.Errorf("a person's run: %+v", d.Packages)
	}
}

// A selected run's receipt records the selection; its prerequisites' do not.
// setup declares no inputs, so it is a reason too.
func TestAffectedReceipts(t *testing.T) {
	src := "set receipts\n\nsetup:\n    @touch setup.done\n\n[cache(inputs=[\"web/**\"])]\nweb-test: setup\n    @touch web-test.done\n"
	dir := affectedProject(t, src, map[string]string{".gitignore": "*.done\n"})
	change(t, dir, "web/x", "x\n")
	if _, stderr, err := runAffected(t, dir, AffectedFlags{}, Options{}, "web-test"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	list := readReceipts(t, dir)
	web, setup := receiptOf(t, list, "web-test"), receiptOf(t, list, "setup")
	if web.Selection == nil || web.Selection.Base.Kind != affected.BaselineHead || web.Selection.Base.Commit != gitOut(t, dir, "rev-parse", "HEAD") || !slices.Equal(web.Selection.Reasons, []string{"input", "no-inputs"}) || web.Selection.Packages != nil {
		t.Errorf("selection %+v", web.Selection)
	}
	if setup.Selection != nil {
		t.Errorf("a prerequisite's receipt has a selection: %+v", setup.Selection)
	}
}

// A narrowed Go run's receipt names its packages, and verify says it is not
// evidence.
func TestAffectedSubsetReceipt(t *testing.T) {
	files := goModule()
	// Not .rune/: git add then refuses the snapshot's exclusion of it, and
	// every receipt is incomplete.
	files[".gitignore"] = "*.done\n"
	dir := goProject(t, files)
	change(t, dir, "Runefile", "set receipts\n\n"+goRunefile)
	gitIn(t, dir, "commit", "-qam", "receipts")
	change(t, dir, "d/d.go", "package d\n\nfunc D() int { return 5 }\n")
	gitIn(t, dir, "commit", "-qam", "d")
	if _, stderr, err := runAffected(t, dir, AffectedFlags{Base: "HEAD~1"}, Options{}, "test"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	rc := receiptOf(t, readReceipts(t, dir), "test")
	if rc.Selection == nil || !slices.Equal(rc.Selection.Packages, []string{"./d"}) || !slices.Equal(rc.Selection.Scope, []string{"./..."}) || rc.Selection.Base.Rev != "HEAD~1" {
		t.Fatalf("selection %+v", rc.Selection)
	}
	out, _, err := runVerify(t, dir, Options{}, VerifyFlags{JSON: true}, "HEAD", "test")
	if err == nil || !strings.Contains(out, `"reason": "`+receipt.ReasonSubset+`"`) {
		t.Errorf("verify: %v\n%s", err, out)
	}
}

// FR-034: the audit record and rune log.
func TestAffectedAudit(t *testing.T) {
	dir := affectedProject(t, mcpAffectedRunefile, nil)
	change(t, dir, "web/x", "x\n")
	a := loadedAdapter(t, dir)
	cs, logDir, _ := auditedServer(t, a, mcpserver.Options{}, nil)
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "test__affected", Arguments: map[string]any{"dryRun": true}})
	if err != nil || res.IsError {
		t.Fatalf("%v %+v", err, res)
	}
	call := lastCall(t, logDir)
	if call.Tool != "test__affected" || call.Task != "test" || call.Affected == nil || *call.Affected != (audit.Affected{Base: "HEAD", DryRun: true, Unit: "tasks", Ran: 1, Of: 2}) {
		t.Errorf("call %+v, affected %+v", call, call.Affected)
	}
	if got := affectedLogText(call.Affected); got != "affected: dry run, would run 1 of 2 tasks since HEAD" {
		t.Errorf("log line %q", got)
	}
	if got := affectedLogText(&audit.Affected{Base: "main", Unit: "packages", Ran: 3, Of: 41, Fallback: "go-module-file"}); got != "affected: ran 3 of 41 packages since main (go-module-file)" {
		t.Errorf("log line %q", got)
	}
}

func TestMaskedJSON(t *testing.T) {
	doc, err := maskedJSON(map[string]any{"a": `s"ecret`, "n": 3, "l": []string{"x secret", "y"}}, func(s string) string {
		return strings.ReplaceAll(s, "secret", "***")
	})
	if err != nil || string(doc) != `{"a":"s\"ecret","l":["x ***","y"],"n":3}` {
		t.Errorf("%s %v", doc, err)
	}
	if _, err := maskedJSON(func() {}, nil); err == nil {
		t.Error("a function encoded")
	}
}
