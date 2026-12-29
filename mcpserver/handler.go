package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rune-task-runner/rune/internal/suggest"
)

// The refusal for undeclared names goes into the calling agent's context, so
// these bound it however large the call is.
const (
	maxUnknownLines = 20
	maxUnknownRunes = 64
)

// handler builds the tool-call handler for a task: it enforces authorization,
// including for the destructive tasks t says a run can reach (spec 034),
// refuses argument names the task does not declare (spec 032), validates the
// arguments against the advertised schema (spec 023 FR-005: a violation never
// reaches the engine), runs the task through the shared engine, and returns
// its output and exit code as text and as structured content (spec 044). A
// call that runs no task returns an error with text only: there is no exit
// code to report.
//
// A call that can run a destructive task the operator has not granted is
// refused before its arguments are read, as it always was, unless the person
// at the client can be asked about it. Then the arguments are checked first,
// so nobody is asked about a call that could not run, and the engine runs
// the call only once the person approved it (spec 049).
//
// The handler belongs to a tool name, not to one load of the task: it takes
// the task and the engine from the snapshot current when the call starts, so
// a Replace changes what later calls run without registering the tool again
// (spec 043).
func (s *Server) handler(tool string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		// A recorded call runs against the snapshot its record names. Any
		// other call takes the current one.
		snap := snapshotFrom(ctx)
		if snap == nil {
			snap = s.state.Load()
		}
		t, ok := snap.tasks[tool]
		if !ok {
			// A Replace removed the task after the SDK found the tool. The
			// SDK's own answer for a name it does not know.
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("unknown tool %q", tool)}
		}
		taskName := t.Name
		g, refused := s.gate(ctx, req, snap, t)
		if refused != nil {
			return refused, nil
		}
		var res Result
		var runErr error
		if g.asking != nil {
			res, runErr = g.asking.CallApproved(ctx, taskName, g.args, g.lists, g.needs, s.approver(req.Session, snap, t, g.needs))
		} else if le, ok := snap.engine.(ListEngine); ok {
			res, runErr = le.CallLists(ctx, taskName, g.args, g.lists)
		} else {
			res, runErr = snap.engine.Call(ctx, taskName, g.args)
		}
		if runErr != nil {
			// The engine or the approver recorded why, where it knew.
			return auditFail(ctx, "", runErr.Error()), nil
		}
		AuditFromContext(ctx).ran(res.ExitCode, s.grantsOf(t))
		// Capped once, then rendered twice: the fields cannot hold more, or
		// other, output than the text.
		res = capResult(res, snap.outputLimit)
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: renderText(res)}},
			StructuredContent: structuredFrom(res),
			IsError:           res.ExitCode != 0,
		}, nil
	}
}

// gated is a call the server's checks let through: its arguments, and the
// approval the engine must ask for, if any.
type gated struct {
	args  map[string]string
	lists map[string][]string
	// asking is the engine that asks the person about the tasks in needs;
	// nil when no approval is needed.
	asking ApprovalEngine
	needs  []string
}

// gate applies the server's checks to a call of t: authorization, including
// for the destructive tasks t says a run can reach (spec 034), unknown
// argument names (spec 032), and the values against the advertised schema
// (spec 023 FR-005). A refusal is an error result with text only, recorded.
//
// A call that can run a destructive task the operator has not granted is
// refused before its arguments are read, unless the person at the client can
// be asked about it. Then the arguments are checked first, so nobody is asked
// about a call that could not run (spec 049).
func (s *Server) gate(ctx context.Context, req *mcp.CallToolRequest, snap *snapshot, t TaskInfo) (gated, *mcp.CallToolResult) {
	taskName := t.Name
	names := make([]string, len(t.Params))
	for i, p := range t.Params {
		names[i] = p.Name
	}
	var g gated
	g.needs = s.ungranted(t)
	switch {
	case t.AppliesPlan != "":
		// A task that applies a plan always goes to the engine with an
		// approval pending, granted or not. Whether the person can be
		// asked is decided when the engine asks, so that a call its own
		// checks refuse is refused for that reason first (spec 051).
		engine, ok := snap.engine.(ApprovalEngine)
		if !ok {
			return gated{}, auditFail(ctx, AuditKindPolicy, s.planNobody(taskName))
		}
		g.asking = engine
		g.needs = planNames(taskName, g.needs)
	case len(g.needs) > 0:
		engine, ok := snap.engine.(ApprovalEngine)
		switch {
		case !s.opts.AskApproval || !ok:
			return gated{}, auditFail(ctx, AuditKindPolicy, s.refusal(t))
		case !formSupport(req.Session):
			AuditFromContext(ctx).decided(false, AuditDecisionCannotAsk, g.needs)
			return gated{}, auditFail(ctx, AuditKindPolicy, s.refusal(t)+s.cannotAsk(taskName, reasonNoForm))
		}
		g.asking = engine
	}
	decoded, err := decodeArgs(req.Params.Arguments)
	if err != nil {
		return gated{}, auditFail(ctx, AuditKindValidation, "invalid arguments: "+err.Error())
	}
	if msg := unknownArgs(taskName, decoded, names); msg != "" {
		return gated{}, auditFail(ctx, AuditKindValidation, msg)
	}
	if g.args, g.lists, err = stringArgs(decoded, t.Params); err != nil {
		return gated{}, auditFail(ctx, AuditKindValidation, "invalid arguments: "+err.Error())
	}
	return g, nil
}

// decodeArgs parses a call's raw JSON arguments. Numbers are decoded with
// UseNumber so their source spelling survives verbatim (fmt.Sprint on a float64
// would render 1000000 as "1e+06"). Absent arguments and null give a nil map.
func decodeArgs(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil {
		return nil, err
	}
	return m, nil
}

// unknownArgs returns one line for each argument name the task does not declare,
// or "" when there is none. It reads only the names, so a value can never reach
// the text. Names are sorted because a Go map's order varies and the same call
// must get the same text.
func unknownArgs(task string, args map[string]any, names []string) string {
	var unknown []string
	for name := range args {
		if !slices.Contains(names, name) {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return ""
	}
	slices.Sort(unknown)

	// A tie goes to the first candidate, so listing the parameters the call left
	// out first keeps a hint from naming one already in use: following it would
	// overwrite that value.
	candidates := make([]string, 0, len(names))
	for _, inUse := range []bool{false, true} {
		for _, name := range names {
			if _, ok := args[name]; ok == inUse {
				candidates = append(candidates, name)
			}
		}
	}

	lines := make([]string, 0, maxUnknownLines+1)
	for _, name := range unknown[:min(len(unknown), maxUnknownLines)] {
		lines = append(lines, unknownLine(task, name, candidates))
	}
	if hidden := len(unknown) - maxUnknownLines; hidden > 0 {
		lines = append(lines, fmt.Sprintf("unknown arguments not shown for task %q: %d", task, hidden))
	}
	return strings.Join(lines, "\n")
}

func unknownLine(task, name string, candidates []string) string {
	// A name this long is not a typo of a parameter, so it gets no suggestion.
	if r := []rune(name); len(r) > maxUnknownRunes {
		return fmt.Sprintf("unknown argument %q for task %q", string(r[:maxUnknownRunes])+"...", task)
	}
	line := fmt.Sprintf("unknown argument %q for task %q", name, task)
	if s, ok := closestParam(name, candidates); ok {
		line += fmt.Sprintf(" (did you mean %q?)", s)
	}
	return line
}

// closestParam adds one rule to suggest.Nearest: a name that differs from a
// parameter only in case matches it, however many letters that is. ENV is three
// edits from env, so Nearest alone would call it close to nothing.
func closestParam(name string, candidates []string) (string, bool) {
	for _, c := range candidates {
		if strings.EqualFold(name, c) {
			return c, true
		}
	}
	return suggest.Nearest(name, candidates)
}

// stringArgs converts decoded arguments into the string parameters a task
// receives and validates each against its declared constraint (spec 023 FR-005:
// a violation never reaches the engine). It goes in declaration order, so the
// same call always reports the same invalid value. Array values are validated
// PER ELEMENT and then space-joined into args, as Engine.Call has always received
// them. For a variadic parameter the elements are also returned in lists, so a
// ListEngine keeps their boundaries (spec 030). A scalar supplied for a variadic
// parameter is validated as a single element, exactly as the CLI treats one
// quoted argument, so no value form bypasses the constraint; it is listed as one
// element, or as none when it is empty.
func stringArgs(decoded map[string]any, params []ParamInfo) (map[string]string, map[string][]string, error) {
	out := map[string]string{}
	lists := map[string][]string{}
	for _, p := range params {
		v, given := decoded[p.Name]
		if !given {
			continue
		}
		if arr, isArr := v.([]any); isArr {
			parts := make([]string, 0, len(arr))
			for _, e := range arr {
				s, err := scalarArg(p, e)
				if err != nil {
					return nil, nil, err
				}
				if err := p.check(s); err != nil {
					return nil, nil, err
				}
				parts = append(parts, s)
			}
			out[p.Name] = strings.Join(parts, " ")
			if p.Variadic {
				lists[p.Name] = parts
			}
			continue
		}
		s, err := scalarArg(p, v)
		if err != nil {
			return nil, nil, err
		}
		if err := p.check(s); err != nil {
			return nil, nil, err
		}
		out[p.Name] = s
		if p.Variadic {
			// An empty string carries no element, like [] and like the CLI
			// with no arguments; one empty element would reach quote_each as ''.
			lists[p.Name] = []string{}
			if s != "" {
				lists[p.Name] = []string{s}
			}
		}
	}
	return out, lists, nil
}

// scalarArg gives the text a task receives for one JSON value. Strings, numbers,
// and booleans have one. Null, objects, and nested arrays do not: fmt.Sprint would
// produce <nil> or map[k:v], and the task would run on that (spec 032 FR-015).
func scalarArg(p ParamInfo, v any) (string, error) {
	switch v := v.(type) {
	case string:
		return v, nil
	case json.Number, bool:
		return fmt.Sprint(v), nil
	case nil:
		return "", fmt.Errorf("parameter %q: null is not a valid value", p.Name)
	case map[string]any:
		return "", fmt.Errorf("parameter %q: an object is not a valid value", p.Name)
	default:
		return "", fmt.Errorf("parameter %q: a nested array is not a valid value", p.Name)
	}
}

// formatResult renders a result as the text an agent receives. Each of
// stdout and stderr is capped at limit first, whatever engine produced it, so
// the text up to the exit line is at most twice the limit plus the exit line
// and two line breaks (spec 042 FR-009).
func formatResult(r Result, limit int) string {
	return renderText(capResult(r, limit))
}

// renderText renders a result whose streams are already capped. It reads
// nothing else, so the text is made of exactly the strings the structured
// content carries (spec 044 FR-007).
func renderText(r Result) string {
	stdout, stderr := r.Stdout, r.Stderr
	var b strings.Builder
	if stdout != "" {
		b.WriteString(stdout)
	}
	if stderr != "" {
		if b.Len() > 0 && !strings.HasSuffix(stdout, "\n") {
			b.WriteByte('\n')
		}
		b.WriteString(stderr)
	}
	if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "[exit %d]", r.ExitCode)
	if len(r.Verifications) > 0 {
		b.WriteString("\n" + renderVerifications(r.Verifications))
	}
	if r.Failure != nil {
		b.WriteString("\n" + renderSummary(*r.Failure))
	}
	if r.Problems != nil {
		b.WriteString("\n" + renderProblems(r.Problems))
	}
	if r.FixSuggestion != "" {
		b.WriteString("\n[fix suggestion - from Runefile || failure hooks]\n")
		b.WriteString(r.FixSuggestion)
	}
	return b.String()
}

func errorResult(msg string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: msg}},
		IsError: true,
	}
}
