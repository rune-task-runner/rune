package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// affEngine is an AffectedEngine that records what it is asked.
type affEngine struct {
	tasks []TaskInfo

	mu       sync.Mutex
	requests []AffectedRequest
	result   AffectedResult
	err      error
}

// CallApproved makes affEngine one that can ask; the affected tool asks
// through CallAffected.
func (e *affEngine) CallApproved(context.Context, string, map[string]string, map[string][]string, []string, func(context.Context, ApprovalRequest) error) (Result, error) {
	return Result{}, errors.New("not the affected tool's path")
}

func (e *affEngine) Tasks() []TaskInfo { return e.tasks }

func (e *affEngine) Call(context.Context, string, map[string]string) (Result, error) {
	return Result{Stdout: "the task tool"}, nil
}

func (e *affEngine) CallAffected(ctx context.Context, req AffectedRequest) (AffectedResult, error) {
	e.mu.Lock()
	e.requests = append(e.requests, req)
	e.mu.Unlock()
	if req.Approve != nil {
		if err := req.Approve(ctx, ApprovalRequest{}); err != nil {
			return AffectedResult{}, err
		}
	}
	return e.result, e.err
}

func (e *affEngine) last(t *testing.T) AffectedRequest {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.requests) == 0 {
		t.Fatal("the engine was not called")
	}
	return e.requests[len(e.requests)-1]
}

func testTask() TaskInfo {
	return TaskInfo{
		Name: "test", Doc: "Run the tests.", Affected: true,
		Params: []ParamInfo{{Name: "pkgs"}, {Name: "flags", Variadic: true}},
	}
}

func newAffEngine() *affEngine {
	return &affEngine{
		tasks: []TaskInfo{testTask(), {Name: "lint", Doc: "Lint."}},
		result: AffectedResult{
			Ran:     true,
			Result:  Result{Stdout: "ok ./a\n", ExitCode: 0},
			Summary: "test: ran 1 of 4 packages (changes since HEAD)",
			Report:  json.RawMessage(`{"ran":1,"of":4,"unit":"packages"}`),
			Audit:   AuditAffected{Base: "HEAD", Unit: "packages", Ran: 1, Of: 4},
		},
	}
}

func toolsByName(t *testing.T, cs *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]*mcp.Tool{}
	for _, tl := range res.Tools {
		out[tl.Name] = tl
	}
	return out
}

// Spec 065 FR-027, contracts/mcp-tool.md: the tool is next to the task's,
// with the task's schema, two more properties and the task's hints.
func TestAffectedToolListed(t *testing.T) {
	eng := newAffEngine()
	web := testTask()
	web.Name, web.Destructive, web.Network, web.Doc = "web::test", true, true, ""
	eng.tasks = append(eng.tasks, web)
	tools := toolsByName(t, connect(t, New(eng, Options{})))
	for _, name := range []string{"test", "test__affected", "lint", "web__test", "web__test__affected"} {
		if tools[name] == nil {
			t.Errorf("no tool %s in %v", name, slices.Sorted(maps.Keys(tools)))
		}
	}
	if tools["lint__affected"] != nil {
		t.Error("a task without [affected] has an affected tool")
	}
	tool := tools["test__affected"]
	if want := "Run the tests.\n\nRuns this task only where the files changed since HEAD (or since base) reach it, and says what it skipped and why. With dryRun, runs nothing."; tool.Description != want {
		t.Errorf("description %q", tool.Description)
	}
	if tools["web__test__affected"].Description != "Runs this task only where the files changed since HEAD (or since base) reach it, and says what it skipped and why. With dryRun, runs nothing." {
		t.Errorf("description without a doc %q", tools["web__test__affected"].Description)
	}
	schema, _ := json.Marshal(tool.InputSchema)
	for _, want := range []string{
		`"base":{"description":"A branch or revision: also count what was committed since it and HEAD diverged.","type":"string"}`,
		`"dryRun":{"default":false,"description":"Select and report, run nothing.","type":"boolean"}`,
		`"pkgs":{"type":"string"}`,
		`"additionalProperties":false`,
	} {
		if !strings.Contains(string(schema), want) {
			t.Errorf("schema lacks %s: %s", want, schema)
		}
	}
	if own, _ := json.Marshal(tools["test"].InputSchema); strings.Contains(string(own), "dryRun") {
		t.Errorf("the task's own schema changed: %s", own)
	}
	out, _ := json.Marshal(tool.OutputSchema)
	if !strings.Contains(string(out), `"affected":{`) || !strings.Contains(string(out), `"exitCode":{`) {
		t.Errorf("output schema %s", out)
	}
	if a := tools["web__test__affected"].Annotations; !*a.DestructiveHint || !*a.OpenWorldHint {
		t.Errorf("hints %+v, want the task's", a)
	}
}

// Not without an AffectedEngine, nor for a hidden task, a service, or a name
// another tool has.
func TestAffectedToolNotListed(t *testing.T) {
	plain := &fakeEngine{tasks: []TaskInfo{testTask()}}
	if tools := toolsByName(t, connect(t, New(plain, Options{}))); tools["test__affected"] != nil || tools["test"] == nil {
		t.Errorf("an engine that cannot select: %v", slices.Sorted(maps.Keys(tools)))
	}
	eng := newAffEngine()
	if tools := toolsByName(t, connect(t, New(eng, Options{DenyList: []string{"test"}}))); tools["test__affected"] != nil {
		t.Error("a hidden task has an affected tool")
	}
	taken := newAffEngine()
	taken.tasks = append(taken.tasks, TaskInfo{Name: "test__affected", Doc: "A task of that name."})
	tools := toolsByName(t, connect(t, New(taken, Options{})))
	if tools["test__affected"] == nil || tools["test__affected"].Description != "A task of that name." {
		t.Errorf("the task's own tool lost its name: %+v", tools["test__affected"])
	}
}

// base and dryRun go to the engine, the rest are the task's arguments.
func TestAffectedCall(t *testing.T) {
	eng := newAffEngine()
	rec := newRecorder()
	cs := connect(t, New(eng, Options{Audit: rec}))
	res := callTool(t, cs, "test__affected", map[string]any{"pkgs": "./...", "flags": []any{"-race", "-v"}, "base": "main"})
	if res.IsError {
		t.Fatalf("error %s", textOf(res))
	}
	req := eng.last(t)
	if req.Name != "test" || req.Base != "main" || req.DryRun || req.Args["pkgs"] != "./..." || !slices.Equal(req.Lists["flags"], []string{"-race", "-v"}) {
		t.Errorf("request %+v", req)
	}
	if _, ok := req.Args["base"]; ok {
		t.Error("base reached the task's arguments")
	}
	if got := textOf(res); got != "test: ran 1 of 4 packages (changes since HEAD)\nok ./a\n[exit 0]" {
		t.Errorf("text %q", got)
	}
	var structured map[string]any
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &structured); err != nil {
		t.Fatal(err)
	}
	if structured["stdout"] != "ok ./a\n" || structured["exitCode"] != float64(0) {
		t.Errorf("structured %s", raw)
	}
	if a, _ := structured["affected"].(map[string]any); a["unit"] != "packages" {
		t.Errorf("affected %s", raw)
	}
	call, end := rec.only(t)
	if call.Tool != "test__affected" || call.Task != "test" {
		t.Errorf("call %+v", call)
	}
	if end.Outcome != AuditCompleted || end.Affected == nil || *end.Affected != (AuditAffected{Base: "HEAD", Unit: "packages", Ran: 1, Of: 4}) {
		t.Errorf("end %+v, affected %+v", end, end.Affected)
	}
}

// A failed run is an error result; a dry run, or a run of nothing, is not.
func TestAffectedResults(t *testing.T) {
	eng := newAffEngine()
	eng.result.Result = Result{Stderr: "FAIL ./a\n", ExitCode: 1}
	cs := connect(t, New(eng, Options{}))
	if res := callTool(t, cs, "test__affected", nil); !res.IsError || !strings.HasSuffix(textOf(res), "FAIL ./a\n[exit 1]") {
		t.Errorf("failure: %v %q", res.IsError, textOf(res))
	}
	eng.result = AffectedResult{Summary: "test: would run 1 of 4 packages (changes since HEAD)", Report: json.RawMessage(`{}`)}
	res := callTool(t, cs, "test__affected", map[string]any{"dryRun": true})
	if res.IsError || textOf(res) != "test: would run 1 of 4 packages (changes since HEAD)" {
		t.Errorf("dry run: %v %q", res.IsError, textOf(res))
	}
	if !eng.last(t).DryRun {
		t.Error("dryRun did not reach the engine")
	}
	eng.err = errors.New("the change could not be read")
	if res := callTool(t, cs, "test__affected", nil); !res.IsError || textOf(res) != "the change could not be read" {
		t.Errorf("engine error: %q", textOf(res))
	}
}

// contracts/mcp-tool.md, Gate: without dryRun, the task tool's checks; with
// it, no grant or approval, the arguments still checked.
func TestAffectedGate(t *testing.T) {
	eng := newAffEngine()
	eng.tasks[0].Destructive = true
	eng.tasks[0].Params = []ParamInfo{{Name: "pkgs", Kind: "enum", Enum: []string{"./...", "./a"}}}
	rec := newRecorder()
	cs := connect(t, New(eng, Options{Audit: rec}))

	res := callTool(t, cs, "test__affected", nil)
	if !res.IsError || !strings.Contains(textOf(res), "destructive") || len(eng.requests) != 0 {
		t.Errorf("ungranted: %q, %d calls", textOf(res), len(eng.requests))
	}
	rec.waitEnd(t)
	res = callTool(t, cs, "test__affected", map[string]any{"dryRun": true})
	if res.IsError || len(eng.requests) != 1 {
		t.Errorf("dry run refused: %q", textOf(res))
	}
	rec.waitEnd(t)
	for name, args := range map[string]map[string]any{
		"an unknown argument":  {"dryRun": true, "pkg": "./a"},
		"a value off the enum": {"dryRun": true, "pkgs": "./b"},
		"base not a string":    {"base": 1},
		"dryRun not a boolean": {"dryRun": "yes"},
	} {
		res := callTool(t, cs, "test__affected", args)
		if !res.IsError || len(eng.requests) != 1 {
			t.Errorf("%s: %v %q", name, res.IsError, textOf(res))
		}
		rec.waitEnd(t)
	}

	granted := newAffEngine()
	granted.tasks[0].Destructive = true
	cs = connect(t, New(granted, Options{AllowDestructive: []string{"test"}}))
	if res := callTool(t, cs, "test__affected", nil); res.IsError {
		t.Errorf("granted: %q", textOf(res))
	}
}

// A call that needs a person's approval asks through the engine.
func TestAffectedApproval(t *testing.T) {
	eng := newAffEngine()
	eng.tasks[0].Destructive = true
	who := approving()
	cs := connectClient(t, New(eng, askOptions(nil)), who.options())
	res := callTool(t, cs, "test__affected", nil)
	req := eng.last(t)
	if res.IsError || !slices.Equal(req.Needs, []string{"test"}) || req.Approve == nil || len(who.asked()) != 1 {
		t.Errorf("result %q, request %+v, asked %d", textOf(res), req, len(who.asked()))
	}
	dry, nobody := newAffEngine(), declining()
	dry.tasks[0].Destructive = true
	cs = connectClient(t, New(dry, askOptions(nil)), nobody.options())
	if res := callTool(t, cs, "test__affected", map[string]any{"dryRun": true}); res.IsError || len(nobody.asked()) != 0 || dry.last(t).Approve != nil {
		t.Errorf("a dry run was put to the person: %q", textOf(res))
	}
}

// A reload adds and removes the tool with the attribute.
func TestAffectedToolReload(t *testing.T) {
	eng := newAffEngine()
	srv := New(eng, Options{})
	cs := connect(t, srv)
	next := newAffEngine()
	next.tasks[0].Affected = false
	if c := srv.Replace(next, 0); c.Removed != 1 {
		t.Errorf("change %+v", c)
	}
	if tools := toolsByName(t, cs); tools["test__affected"] != nil {
		t.Error("the tool outlived its attribute")
	}
	if c := srv.Replace(newAffEngine(), 0); c.Added != 1 {
		t.Errorf("change %+v", c)
	}
	// A call to a tool a reload removed is a call to an unknown tool.
	snap := srv.state.Load()
	delete(snap.affected, "test__affected")
	if _, err := srv.affectedHandler("test__affected")(context.Background(), &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "test__affected"}}); err == nil {
		t.Error("no error for a removed tool")
	}
}

func TestSplitAffectedArgs(t *testing.T) {
	base, dry, rest, err := splitAffectedArgs(json.RawMessage(`{"base":"main","dryRun":true,"n":1.50}`))
	if err != nil || base != "main" || !dry || string(rest) != `{"n":1.50}` {
		t.Errorf("%q %v %s %v", base, dry, rest, err)
	}
	if _, _, rest, err := splitAffectedArgs(nil); err != nil || rest != nil {
		t.Errorf("no arguments: %s %v", rest, err)
	}
	if _, _, _, err := splitAffectedArgs(json.RawMessage(`[1]`)); err == nil {
		t.Error("an array is not arguments")
	}
}
