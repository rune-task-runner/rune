package analyzer

import (
	"testing"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/diag"
	"github.com/rune-task-runner/rune/internal/parser"
)

func serviceDiags(diags diag.List) []diag.Diagnostic {
	var got []diag.Diagnostic
	for _, d := range diags {
		if d.Code == diag.CodeInvalidService {
			got = append(got, d)
		}
	}
	return got
}

const serviceBody = "\ndev:\n    @npm run dev\n"

// Spec 064 FR-001, FR-002: the forms of [service] a Runefile may use, and
// what it may be combined with.
func TestServiceAccepted(t *testing.T) {
	cases := map[string]string{
		"localhost":           `[service(ready="http://localhost:3000/health")]` + serviceBody,
		"upper case host":     `[service(ready="http://LOCALHOST:3000/")]` + serviceBody,
		"127.0.0.2":           `[service(ready="http://127.0.0.2:8080/")]` + serviceBody,
		"ipv6 loopback":       `[service(ready="http://[::1]:8080/health")]` + serviceBody,
		"no port":             `[service(ready="http://localhost/")]` + serviceBody,
		"path and query":      `[service(ready="http://localhost:3000/health?deep=1")]` + serviceBody,
		"timeout 1s":          `[service(ready="http://localhost:3000/", timeout="1s")]` + serviceBody,
		"timeout 10m":         `[service(timeout="10m", ready="http://localhost:3000/")]` + serviceBody,
		"with confirm":        "[confirm]\n" + `[service(ready="http://localhost:3000/")]` + serviceBody,
		"with network":        "[network, readonly]\n" + `[service(ready="http://localhost:3000/")]` + serviceBody,
		"with env and dir":    "[env(\"PORT\", \"3000\"), working-directory(\"web\")]\n" + `[service(ready="http://localhost:3000/")]` + serviceBody,
		"with an os":          "[linux]\n" + `[service(ready="http://localhost:3000/")]` + serviceBody,
		"private":             "[private]\n" + `[service(ready="http://localhost:3000/")]` + serviceBody,
		"agent-allow":         "[agent-allow(port=\"3000\")]\n" + `[service(ready="http://localhost:3000/")]` + "\ndev port=\"3000\":\n    @serve {{port}}\n",
		"parallel deps":       "[parallel]\n" + `[service(ready="http://localhost:3000/")]` + "\ndev: build gen\n    @serve\nbuild:\n    @b\ngen:\n    @g\n",
		"python body":         `[service(ready="http://localhost:8000/")]` + "\ndev (python):\n    import http.server\n",
		"task with a similar": `[service(ready="http://localhost:3000/")]` + serviceBody + "dev_start:\n    @x\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if got := analyzeDiags(t, src); got.HasErrors() {
				t.Errorf("unexpected diagnostics: %v", got)
			}
		})
	}
}

// Spec 064 FR-003: each wrong use is one RUNE2024 error, at the part that
// needs the fix.
func TestServiceRejected(t *testing.T) {
	const svc = `[service(ready="http://localhost:3000/")]`
	cases := []struct {
		name string
		src  string
		want []wantDiag
	}{
		{
			"no ready", `[service(timeout="2m")]` + serviceBody,
			[]wantDiag{{`[service] needs ready="URL", the address Rune checks to know the service is ready`, `service(timeout="2m")`, 1}},
		},
		{
			"not a URL", `[service(ready="::")]` + serviceBody,
			[]wantDiag{{`ready "::" is not a URL: missing protocol scheme`, `"::"`, 1}},
		},
		{
			"https", `[service(ready="https://localhost:3000")]` + serviceBody,
			[]wantDiag{{`ready "https://localhost:3000" must use http://; Rune checks readiness over plain HTTP`, `"https://localhost:3000"`, 1}},
		},
		{
			"remote host", `[service(ready="http://example.com/")]` + serviceBody,
			[]wantDiag{{`ready "http://example.com/" must name a loopback host (localhost, 127.0.0.1 or [::1]); Rune checks only the service's own address`, `"http://example.com/"`, 1}},
		},
		{
			"private address", `[service(ready="http://10.0.0.1:3000/")]` + serviceBody,
			[]wantDiag{{`ready "http://10.0.0.1:3000/" must name a loopback host (localhost, 127.0.0.1 or [::1]); Rune checks only the service's own address`, `"http://10.0.0.1:3000/"`, 1}},
		},
		{
			"user", `[service(ready="http://user@localhost:3000/")]` + serviceBody,
			[]wantDiag{{`ready "http://user@localhost:3000/" must not have user information or a fragment`, `"http://user@localhost:3000/"`, 1}},
		},
		{
			"fragment", `[service(ready="http://localhost:3000/#x")]` + serviceBody,
			[]wantDiag{{`ready "http://localhost:3000/#x" must not have user information or a fragment`, `"http://localhost:3000/#x"`, 1}},
		},
		{
			"port zero", `[service(ready="http://localhost:0/")]` + serviceBody,
			[]wantDiag{{`ready "http://localhost:0/" has a port outside 1 to 65535`, `"http://localhost:0/"`, 1}},
		},
		{
			"timeout word", `[service(ready="http://localhost:3000/", timeout="soon")]` + serviceBody,
			[]wantDiag{{`timeout "soon" is not a duration such as "90s" or "2m"`, `"soon"`, 1}},
		},
		{
			"timeout short", `[service(ready="http://localhost:3000/", timeout="500ms")]` + serviceBody,
			[]wantDiag{{`timeout "500ms" must be from 1s to 10m`, `"500ms"`, 1}},
		},
		{
			"timeout long", `[service(ready="http://localhost:3000/", timeout="11m")]` + serviceBody,
			[]wantDiag{{`timeout "11m" must be from 1s to 10m`, `"11m"`, 1}},
		},
		{
			"unknown argument", `[service(readyy="http://localhost:3000/", ready="http://localhost:3000/")]` + serviceBody,
			[]wantDiag{{`unknown [service] argument "readyy" (expected ready, timeout) (did you mean "ready"?)`, "readyy", 1}},
		},
		{
			"ready twice", `[service(ready="http://localhost:3000/", ready="http://localhost:4000/")]` + serviceBody,
			[]wantDiag{{`[service] argument "ready" given twice`, "ready", 1}},
		},
		{
			"cache", "[cache(inputs=[\"a\"])]\n" + svc + serviceBody,
			[]wantDiag{{`a [service] task cannot use [cache]: a service always runs when it is started`, `cache(inputs=["a"])`, 1}},
		},
		{
			"reuse", "[reuse]\n" + svc + serviceBody,
			[]wantDiag{{`a [service] task cannot use [reuse]: a service always runs when it is started`, "reuse", 1}},
		},
		{
			"plan", "[plan(file=\"p\")]\n" + svc + serviceBody,
			[]wantDiag{{`a [service] task cannot use [plan]: it stores the plan of a run that ends`, `plan(file="p")`, 1}},
		},
		{
			"context", "[context]\n" + svc + serviceBody,
			[]wantDiag{{`a [service] task cannot use [context]: it runs once and returns text`, "context", 1}},
		},
		{
			"agent-output", "[agent-output(tail=\"5\")]\n" + svc + serviceBody,
			[]wantDiag{{`a [service] task cannot use [agent-output]: ` + shapesResult, `agent-output(tail="5")`, 1}},
		},
		{
			"agent-summary", "[agent-summary]\n" + svc + serviceBody,
			[]wantDiag{{`a [service] task cannot use [agent-summary]: ` + shapesResult, "agent-summary", 1}},
		},
		{
			"problems", "[problems(\"go\")]\n" + svc + serviceBody,
			[]wantDiag{{`a [service] task cannot use [problems]: ` + shapesResult, `problems("go")`, 1}},
		},
		{
			"agent body", svc + "\ndev (agent):\n    summarize\n",
			[]wantDiag{{`a [service] task cannot have an agent body: it ends when the agent answers`, `service(ready="http://localhost:3000/")`, 1}},
		},
		{
			"post hook", svc + "\ndev: && note\n    @serve\nnote:\n    @n\n",
			[]wantDiag{{`a [service] task cannot have hooks: nothing runs after a service, which runs until it is stopped`, "note", 2}},
		},
		{
			"failure hook", svc + "\ndev: || note\n    @serve\nnote:\n    @n\n",
			[]wantDiag{{`a [service] task cannot have hooks: nothing runs after a service, which runs until it is stopped`, "note", 2}},
		},
		{
			"as a dependency", svc + serviceBody + "e2e: dev\n    @test\n",
			[]wantDiag{{`task "e2e" cannot run service task "dev" as a dependency or hook: a service runs until it is stopped. Start it with its dev__start tool`, "dev", 4}},
		},
		{
			"as a post hook", svc + serviceBody + "e2e: && dev\n    @test\n",
			[]wantDiag{{`task "e2e" cannot run service task "dev" as a dependency or hook: a service runs until it is stopped. Start it with its dev__start tool`, "dev", 4}},
		},
		{
			"as a failure hook", svc + serviceBody + "e2e: || dev\n    @test\n",
			[]wantDiag{{`task "e2e" cannot run service task "dev" as a dependency or hook: a service runs until it is stopped. Start it with its dev__start tool`, "dev", 4}},
		},
		{
			"service on service", svc + "\nweb: dev\n    @w\n" + `[service(ready="http://localhost:4000/")]` + serviceBody,
			[]wantDiag{{`service task "web" cannot depend on service task "dev"`, "dev", 2}},
		},
		{
			"task named like a tool", svc + serviceBody + "dev__stop:\n    @x\n",
			[]wantDiag{{`the tool "dev__stop" of service task "dev" is also the tool of task "dev__stop"; rename one of them`, `service(ready="http://localhost:3000/")`, 1}},
		},
		{
			"clash on another os", svc + serviceBody + "[windows]\ndev__logs:\n    @x\n",
			[]wantDiag{{`the tool "dev__logs" of service task "dev" is also the tool of task "dev__logs"; rename one of them`, `service(ready="http://localhost:3000/")`, 1}},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			checkServiceDiags(t, c.src, serviceDiags(analyzeDiags(t, c.src)), c.want)
		})
	}
}

func checkServiceDiags(t *testing.T, src string, got []diag.Diagnostic, want []wantDiag) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d RUNE2024 diagnostics, want %d: %v", len(got), len(want), got)
	}
	for i, d := range got {
		w := want[i]
		if d.Severity != diag.Error {
			t.Errorf("severity = %v, want error", d.Severity)
		}
		if d.Message != w.msg {
			t.Errorf("message = %q, want %q", d.Message, w.msg)
		}
		if span := src[d.Span.Start.Offset:d.Span.End.Offset]; span != w.span || d.Span.Start.Line != w.line {
			t.Errorf("span %q on line %d, want %q on line %d", span, d.Span.Start.Line, w.span, w.line)
		}
	}
}

// Spec 064 R3: a module task is its tool name with __ for ::, so the task
// start of a module dev is the tool dev__start. Two service tasks whose
// tools meet are reported at the second.
func TestServiceToolClashes(t *testing.T) {
	t.Run("module task", func(t *testing.T) {
		src := `[service(ready="http://localhost:3000/")]` + serviceBody + "start:\n    @x\n"
		f, pdiags := parser.Parse("Runefile", src)
		if pdiags.HasErrors() {
			t.Fatal(pdiags)
		}
		f.Tasks[1].Name = "dev::start"
		want := []wantDiag{{`the tool "dev__start" of service task "dev" is also the tool of task "dev::start"; rename one of them`, `service(ready="http://localhost:3000/")`, 1}}
		checkServiceDiags(t, src, serviceDiags(Analyze(f)), want)
	})
	t.Run("two services", func(t *testing.T) {
		src := `[service(ready="http://localhost:3000/")]` + "\na:\n    @x\n" + `[service(ready="http://localhost:4000/")]` + "\nb:\n    @y\n"
		f, pdiags := parser.Parse("Runefile", src)
		if pdiags.HasErrors() {
			t.Fatal(pdiags)
		}
		// a::b's tools would be a__b__start and so on; make a's tools meet
		// b's by naming b a module task of a with a namespaced tool name.
		f.Tasks[0].Name = "x::y"
		f.Tasks[1].Name = "x__y"
		want := []wantDiag{
			{`the tool "x__y__start" of service task "x__y" is also a tool of service task "x::y"; rename one of them`, `service(ready="http://localhost:4000/")`, 4},
			{`the tool "x__y__status" of service task "x__y" is also a tool of service task "x::y"; rename one of them`, `service(ready="http://localhost:4000/")`, 4},
			{`the tool "x__y__logs" of service task "x__y" is also a tool of service task "x::y"; rename one of them`, `service(ready="http://localhost:4000/")`, 4},
			{`the tool "x__y__stop" of service task "x__y" is also a tool of service task "x::y"; rename one of them`, `service(ready="http://localhost:4000/")`, 4},
		}
		checkServiceDiags(t, src, serviceDiags(Analyze(f)), want)
	})
}

// A second [service] is reported at the second one, pointing back at the
// first.
func TestServiceDuplicateAttribute(t *testing.T) {
	src := `[service(ready="http://localhost:3000/")]` + "\n" + `[service(ready="http://localhost:4000/")]` + serviceBody
	got := serviceDiags(analyzeDiags(t, src))
	if len(got) != 1 {
		t.Fatalf("got %d RUNE2024 diagnostics, want 1: %v", len(got), got)
	}
	if got[0].Message != `duplicate [service] on task "dev"` || len(got[0].Related) != 1 {
		t.Errorf("diagnostic = %+v", got[0])
	}
}

// The tool names the analyzer checks are the names ast.ToolName gives, which
// the MCP server uses too (its own test compares them).
func TestServiceToolNameMapping(t *testing.T) {
	for in, want := range map[string]string{"dev": "dev", "web::dev": "web__dev", "a::b::c": "a__b__c"} {
		if got := ast.ToolName(in); got != want {
			t.Errorf("ToolName(%q) = %q, want %q", in, got, want)
		}
	}
}
