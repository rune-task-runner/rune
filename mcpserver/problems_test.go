package mcpserver

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// Spec 063 (contracts/mcp-results.md): the server bounds the problems an
// engine reports, lists them, and renders the same value as text and as
// structured content.

func TestBoundProblemFields(t *testing.T) {
	long := strings.Repeat("x", 1000)
	got := boundProblem(Problem{
		Message:  "first\nsecond\x1b[0m\r\x00 \xff",
		Severity: "fatal",
		Adapter:  "ignored",
		Task:     "ignored",
		File:     long,
		Line:     3,
		Column:   4,
		Code:     long,
		Package:  long,
		Test:     "a\nb",
	}, "test", "go")
	if got.Task != "test" || got.Adapter != "go" {
		t.Errorf("task and adapter = %q, %q, want the report's", got.Task, got.Adapter)
	}
	if got.Message != "first\nsecond [0m   \ufffd" {
		t.Errorf("message = %q", got.Message)
	}
	if got.Severity != ProblemError {
		t.Errorf("an unknown severity became %q, want error", got.Severity)
	}
	if len(got.File) > maxFileBytes || len(got.File) < maxFileBytes-2 || !strings.HasSuffix(got.File, "bytes]") {
		t.Errorf("file is %d bytes: %q", len(got.File), got.File[len(got.File)-20:])
	}
	if len(got.Code) > maxCodeBytes || len(got.Package) > maxIdentityBytes || !strings.HasSuffix(got.Code, "bytes]") {
		t.Errorf("code %d bytes, package %d bytes", len(got.Code), len(got.Package))
	}
	if got.Test != "a b" {
		t.Errorf("test = %q, want the line feed made a space", got.Test)
	}
	long512 := boundProblem(Problem{Message: strings.Repeat("m\n", 600), Severity: ProblemInfo}, "t", "go")
	if len(long512.Message) > maxMessageBytes || !strings.HasSuffix(long512.Message, "bytes]") || !strings.Contains(long512.Message, "\n") || long512.Severity != ProblemInfo {
		t.Errorf("a long message is %d bytes", len(long512.Message))
	}
}

// A location never states a column without a line, a line without a file,
// or a number below 1.
func TestBoundProblemLocation(t *testing.T) {
	cases := []struct {
		in           Problem
		line, column int
		file         string
	}{
		{Problem{File: "a.go", Line: 3, Column: 4}, 3, 4, "a.go"},
		{Problem{File: "a.go", Line: 3}, 3, 0, "a.go"},
		{Problem{File: "a.go", Line: 0, Column: 4}, 0, 0, "a.go"},
		{Problem{File: "a.go", Line: -1, Column: 4}, 0, 0, "a.go"},
		{Problem{File: "a.go", Line: 3, Column: -2}, 3, 0, "a.go"},
		{Problem{Line: 3, Column: 4}, 0, 0, ""},
	}
	for _, c := range cases {
		got := boundProblem(c.in, "t", "go")
		if got.File != c.file || got.Line != c.line || got.Column != c.column {
			t.Errorf("%+v gave %s:%d:%d, want %s:%d:%d", c.in, got.File, got.Line, got.Column, c.file, c.line, c.column)
		}
	}
	for _, sev := range []string{ProblemError, ProblemWarning, ProblemInfo} {
		if got := boundProblem(Problem{Severity: sev}, "t", "go"); got.Severity != sev {
			t.Errorf("severity %q became %q", sev, got.Severity)
		}
	}
}

func problemsOf(n int) []Problem {
	ps := make([]Problem, n)
	for i := range ps {
		ps[i] = Problem{Message: fmt.Sprint("p", i), Severity: ProblemError}
	}
	return ps
}

// The list keeps the first 100 problems in report order; a report that lost
// one is incomplete, and Found is never below what the engine gave.
func TestBoundProblemsList(t *testing.T) {
	in := &Problems{Reports: []ProblemReport{
		{Task: "a", Adapter: "go", Format: "text", Version: 1, Found: 0, Complete: true, Problems: problemsOf(60)},
		{Task: "b", Adapter: "eslint", Format: "json", Version: 1, Found: 70, Complete: true, Problems: problemsOf(70)},
		{Task: "c", Adapter: "tsc", Format: "text", Version: 1, Found: 0, Complete: true},
	}}
	out := boundProblems(in)
	a, b, c := out.Reports[0], out.Reports[1], out.Reports[2]
	if a.Found != 60 || a.Listed != 60 || !a.Complete {
		t.Errorf("report a = %+v", a)
	}
	if b.Found != 70 || b.Listed != 40 || b.Complete {
		t.Errorf("report b = %+v", b)
	}
	if c.Found != 0 || c.Listed != 0 || !c.Complete || c.Problems != nil {
		t.Errorf("report c = %+v", c)
	}
	list := problemList(out)
	if len(list) != maxResultProblems || list[0].Task != "a" || list[60].Task != "b" || list[60].Message != "p0" {
		t.Errorf("list of %d starts %+v", len(list), list[0])
	}
	if len(in.Reports[1].Problems) != 70 || in.Reports[0].Found != 0 {
		t.Error("boundProblems changed the engine's value")
	}
	if got := problemList(&Problems{Reports: []ProblemReport{{Task: "x"}}}); got == nil || len(got) != 0 {
		t.Errorf("an empty list = %#v, want []", got)
	}
}

// Past maxResultReports the reports are left out and counted, in the text
// and in the structured content.
func TestBoundProblemsReportCount(t *testing.T) {
	in := &Problems{}
	for i := range maxResultReports + 3 {
		in.Reports = append(in.Reports, ProblemReport{
			Task: "t" + strconv.Itoa(i), Adapter: "go", Format: "text", Version: 1, Found: 1, Complete: true,
			Fallback: strings.Repeat("x", maxFallbackBytes), Problems: problemsOf(1),
		})
	}
	out := boundProblems(in)
	if len(out.Reports) != maxResultReports || out.Omitted != 3 || out.Reports[maxResultReports-1].Task != "t19" {
		t.Errorf("%d reports, %d omitted", len(out.Reports), out.Omitted)
	}
	if got := renderProblems(out); !strings.HasSuffix(got, "\n[3 more reports left out, with their problems]") {
		t.Errorf("the text ends %q", got[len(got)-60:])
	}
	raw, err := json.Marshal(structuredFrom(Result{Problems: out}))
	if err != nil || !strings.HasSuffix(string(raw), `,"problemReportsOmitted":3}`) {
		t.Errorf("structured ends %q, %v", raw[len(raw)-60:], err)
	}
	if few := boundProblems(&Problems{Reports: in.Reports[:2]}); few.Omitted != 0 || strings.Contains(renderProblems(few), "left out") {
		t.Errorf("two reports: %d omitted", few.Omitted)
	}
}

func TestBoundProblemsReportFields(t *testing.T) {
	long := strings.Repeat("w", 600)
	fallback := strings.Repeat("line\n", 1000) + "end\x1b[0m"
	out := boundProblems(&Problems{Reports: []ProblemReport{{
		Task:     strings.Repeat("t", 300),
		Adapter:  strings.Repeat("a", 50),
		Format:   "text",
		Warnings: []string{long, "2", "3", "4", "5", "6"},
		Fallback: fallback,
	}}})
	r := out.Reports[0]
	if len(r.Task) > maxNameBytes || len(r.Adapter) > maxLabelBytes || !strings.HasSuffix(r.Task, "bytes]") || r.Format != "text" {
		t.Errorf("task %d bytes, adapter %d bytes", len(r.Task), len(r.Adapter))
	}
	if len(r.Warnings) != maxReportWarnings || len(r.Warnings[0]) != maxWarningBytes || r.Warnings[4] != "5" {
		t.Errorf("warnings = %d, first %d bytes", len(r.Warnings), len(r.Warnings[0]))
	}
	if len(r.Fallback) > maxFallbackBytes || !strings.HasPrefix(r.Fallback, "[cut ") || !strings.HasSuffix(r.Fallback, "end [0m") || !strings.Contains(r.Fallback, "line\nline") {
		t.Errorf("fallback of %d bytes: %q", len(r.Fallback), r.Fallback[:30])
	}
}

func TestRenderProblem(t *testing.T) {
	cases := []struct {
		p    Problem
		want string
	}{
		{Problem{Message: "m", Severity: "error"}, "error: m"},
		{Problem{Message: "m", Severity: "warning", File: "a.go"}, "a.go: warning: m"},
		{Problem{Message: "m", Severity: "error", File: "a.go", Line: 3}, "a.go:3: error: m"},
		{Problem{Message: "m", Severity: "info", File: "a.ts", Line: 3, Column: 7, Code: "TS1"}, "a.ts:3:7: info: m [TS1]"},
		{Problem{Message: "m", Severity: "error", Test: "TestX"}, "error: m (test TestX)"},
		{Problem{Message: "m", Severity: "error", Package: "p"}, "error: m (package p)"},
		{
			Problem{Message: "want 2\nsecond\nthird", Severity: "error", File: "x_test.go", Line: 7, Test: "TestX", Package: "p"},
			"x_test.go:7: error: want 2 (test TestX, package p)\n    second\n    third",
		},
	}
	for _, c := range cases {
		if got := renderProblem(c.p); got != c.want {
			t.Errorf("renderProblem(%+v) =\n%s\nwant\n%s", c.p, got, c.want)
		}
	}
}

func TestRenderProblems(t *testing.T) {
	p := boundProblems(&Problems{Reports: []ProblemReport{
		{Task: "test", Adapter: "go", Format: "text", Version: 1, Found: 2, Complete: true, Problems: []Problem{
			{Message: "want 2, got 3", Severity: "error", File: "internal/parse/parse_test.go", Line: 12, Test: "TestParse", Package: "example.com/app/internal/parse"},
			{Message: "undefined: tokenz", Severity: "error", File: "internal/parse/parse.go", Line: 8, Column: 2, Package: "example.com/app/internal/parse"},
		}},
		{Task: "lint", Adapter: "eslint", Format: "json", Version: 1, Warnings: []string{"the output is not ESLint JSON: invalid character 'O' looking for beginning of value"}},
		{Task: "one", Adapter: "tsc", Format: "text", Version: 1, Found: 1, Complete: true, Problems: []Problem{{Message: "x", Severity: "error"}}},
	}})
	want := `[problems - from rune]
test: go text, 2 problems
internal/parse/parse_test.go:12: error: want 2, got 3 (test TestParse, package example.com/app/internal/parse)
internal/parse/parse.go:8:2: error: undefined: tokenz (package example.com/app/internal/parse)
lint: eslint json, 0 problems, incomplete
warning: the output is not ESLint JSON: invalid character 'O' looking for beginning of value
one: tsc text, 1 problem
error: x`
	if got := renderProblems(p); got != want {
		t.Errorf("renderProblems =\n%s\nwant\n%s", got, want)
	}
}

// At most 20 problems are shown; the rest are counted, and a report whose
// list lost problems says how many are listed.
func TestRenderProblemsBounds(t *testing.T) {
	p := boundProblems(&Problems{Reports: []ProblemReport{
		{Task: "a", Adapter: "go", Format: "text", Found: 15, Complete: true, Problems: problemsOf(15)},
		{Task: "b", Adapter: "go", Format: "json", Found: 120, Complete: false, Problems: problemsOf(100)},
	}})
	got := renderProblems(p)
	lines := strings.Split(got, "\n")
	if n := strings.Count(got, ": error: p") + strings.Count(got, "\nerror: p"); n != maxTextProblems {
		t.Errorf("%d problems shown, want %d:\n%s", n, maxTextProblems, got)
	}
	if lines[len(lines)-1] != "[80 more problems not shown]" {
		t.Errorf("last line = %q", lines[len(lines)-1])
	}
	if !strings.Contains(got, "\nb: go json, 120 problems, 85 listed, incomplete\n") {
		t.Errorf("report b header missing:\n%s", got)
	}
	one := boundProblems(&Problems{Reports: []ProblemReport{{Task: "a", Adapter: "go", Format: "text", Found: 21, Problems: problemsOf(21)}}})
	if got := renderProblems(one); !strings.HasSuffix(got, "\n[1 more problem not shown]") {
		t.Errorf("singular count: %q", got[len(got)-40:])
	}
}

// capResult drops an empty set and bounds the rest; the text places the
// section after the failure summary and before the fix suggestion.
func TestCapResultProblems(t *testing.T) {
	if got := capResult(Result{Problems: &Problems{}}, 1024); got.Problems != nil {
		t.Errorf("an empty set stayed: %+v", got.Problems)
	}
	r := capResult(Result{
		Stdout:        "out\n",
		ExitCode:      1,
		FixSuggestion: "fix",
		Failure:       &FailureSummary{Kind: FailureUnknown, Task: "test"},
		Problems:      &Problems{Reports: []ProblemReport{{Task: "test", Adapter: "go", Format: "text", Complete: true, Problems: []Problem{{Message: "m", Severity: "error", Line: 4}}}}},
	}, 1024)
	text := renderText(r)
	summary := strings.Index(text, "[failure summary - from rune]")
	problems := strings.Index(text, "\n[problems - from rune]\ntest: go text, 1 problem\nerror: m\n")
	fix := strings.Index(text, "[fix suggestion - from Runefile || failure hooks]")
	if summary < 0 || problems < summary || fix < problems {
		t.Errorf("section order: summary %d, problems %d, fix %d:\n%s", summary, problems, fix, text)
	}
	if r.Problems.Reports[0].Problems[0].Line != 0 {
		t.Error("the text was not built from the bounded problems")
	}
}

// The structured content carries the same bounded value; a result without
// problems has neither key, and a parsed task with none has an empty list.
func TestStructuredProblems(t *testing.T) {
	r := capResult(Result{ExitCode: 2, Problems: &Problems{Reports: []ProblemReport{
		{Task: "test", Adapter: "go", Format: "text", Version: 1, Found: 1, Complete: true, Problems: []Problem{{Message: "m", Severity: "error", File: "a.go", Line: 1}}},
	}}}, 1024)
	raw, err := json.Marshal(structuredFrom(r))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"exitCode":2,"stdout":"","stderr":"","problems":[{"message":"m","severity":"error","adapter":"go","task":"test","file":"a.go","line":1}],"problemReports":[{"task":"test","adapter":"go","format":"text","version":1,"found":1,"listed":1,"complete":true}]}`
	if string(raw) != want {
		t.Errorf("structured = %s\nwant %s", raw, want)
	}
	empty := capResult(Result{ExitCode: 1, Problems: &Problems{Reports: []ProblemReport{{Task: "t", Adapter: "go", Format: "text", Version: 1, Fallback: "last"}}}}, 1024)
	raw, _ = json.Marshal(structuredFrom(empty))
	if !strings.Contains(string(raw), `"problems":[],"problemReports":[{"task":"t","adapter":"go","format":"text","version":1,"found":0,"listed":0,"complete":false,"fallback":"last"}]`) {
		t.Errorf("empty list = %s", raw)
	}
	raw, _ = json.Marshal(structuredFrom(capResult(Result{Stdout: "ok\n"}, 1024)))
	if string(raw) != `{"exitCode":0,"stdout":"ok\n","stderr":""}` {
		t.Errorf("a result without problems = %s", raw)
	}
}

// Through the server, the structured problems validate against the declared
// schema, and the n-th problem of the text is the n-th of the list.
func TestProblemsThroughServer(t *testing.T) {
	eng := sampleEngine()
	eng.result = Result{ExitCode: 1, Problems: &Problems{Reports: []ProblemReport{
		{Task: "logs", Adapter: "go", Format: "text", Version: 1, Found: 2, Complete: true, Problems: []Problem{
			{Message: "a\nb", Severity: "error", File: "x.go", Line: 2, Column: 3, Code: "C", Package: "p", Test: "T"},
			{Message: "c", Severity: "warning"},
		}},
	}}}
	cs := connect(t, New(eng, Options{}))
	res := callTool(t, cs, "logs", nil)
	got := structured(t, res)
	if err := outputValidator(t, cs).Validate(got); err != nil {
		t.Fatalf("structured content %v is not valid: %v", got, err)
	}
	if !res.IsError {
		t.Error("exit 1 is not an error")
	}
	list := got["problems"].([]any)
	text := contentText(res)
	for i, item := range list {
		p := item.(map[string]any)
		var prob Problem
		b, _ := json.Marshal(p)
		_ = json.Unmarshal(b, &prob)
		if !strings.Contains(text, "\n"+renderProblem(prob)) {
			t.Errorf("problem %d (%v) is not in the text:\n%s", i, p, text)
		}
	}
	if !reflect.DeepEqual(len(list), 2) {
		t.Errorf("list = %v", list)
	}
}

// The strict schema rejects problems with fields the contract does not have.
func TestProblemsSchemaIsStrict(t *testing.T) {
	cs := connect(t, New(sampleEngine(), Options{}))
	validator := outputValidator(t, cs)
	base := func(extra map[string]any) map[string]any {
		m := map[string]any{"exitCode": 1, "stdout": "", "stderr": "", "problemReports": []any{}}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	invalid := map[string]map[string]any{
		"extra problem key": base(map[string]any{"problems": []any{map[string]any{"message": "m", "severity": "error", "adapter": "go", "task": "t", "x": 1}}}),
		"bad severity":      base(map[string]any{"problems": []any{map[string]any{"message": "m", "severity": "fatal", "adapter": "go", "task": "t"}}}),
		"line zero":         base(map[string]any{"problems": []any{map[string]any{"message": "m", "severity": "error", "adapter": "go", "task": "t", "line": 0}}}),
		"no message":        base(map[string]any{"problems": []any{map[string]any{"severity": "error", "adapter": "go", "task": "t"}}}),
		"report without listed": {
			"exitCode": 1, "stdout": "", "stderr": "", "problems": []any{},
			"problemReports": []any{map[string]any{"task": "t", "adapter": "go", "format": "text", "version": 1, "found": 0, "complete": true}},
		},
	}
	for name, obj := range invalid {
		if err := validator.Validate(asJSONValue(t, obj)); err == nil {
			t.Errorf("%s: the declared schema accepts %v", name, obj)
		}
	}
}

// A report that loses problems to the result's bound says why in a warning,
// in place of its last one when it has maxReportWarnings already.
func TestBoundProblemsResultBoundWarning(t *testing.T) {
	want := "a result lists at most 100 problems; 30 of this report's are left out"
	out := boundProblems(&Problems{Reports: []ProblemReport{
		{Task: "a", Found: 90, Complete: true, Warnings: []string{"w"}, Problems: problemsOf(90)},
		{Task: "b", Found: 40, Complete: true, Warnings: []string{"1", "2", "3", "4", "5"}, Problems: problemsOf(40)},
		{Task: "c", Found: 500, Warnings: []string{"engine"}, Problems: problemsOf(100)},
	}})
	a, b, c := out.Reports[0], out.Reports[1], out.Reports[2]
	if !slices.Equal(a.Warnings, []string{"w"}) || !a.Complete {
		t.Errorf("a report within the bound: %+v", a.Warnings)
	}
	if !slices.Equal(b.Warnings, []string{"1", "2", "3", "4", want}) || b.Complete {
		t.Errorf("a report cut by the bound: %q", b.Warnings)
	}
	if len(c.Warnings) != 2 || c.Warnings[0] != "engine" || !strings.HasSuffix(c.Warnings[1], "; 100 of this report's are left out") {
		t.Errorf("a report left out whole: %q", c.Warnings)
	}
	if !strings.Contains(renderProblems(out), "\nwarning: "+want+"\n") {
		t.Error("the text does not give the warning")
	}
}

func TestWithResultBound(t *testing.T) {
	if got := withResultBound(nil, 1); !slices.Equal(got, []string{"a result lists at most 100 problems; 1 of this report's are left out"}) {
		t.Errorf("no warnings: %q", got)
	}
	full := []string{"1", "2", "3", "4", "5"}
	if got := withResultBound(full[:4:4], 2); len(got) != maxReportWarnings || got[3] != "4" {
		t.Errorf("four warnings: %q", got)
	}
	if got := withResultBound(full, 2); len(got) != maxReportWarnings || got[3] != "4" || !strings.HasPrefix(got[4], "a result") {
		t.Errorf("five warnings: %q", got)
	}
}
