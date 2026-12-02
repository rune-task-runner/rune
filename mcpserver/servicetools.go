package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The four tools of a service task (spec 064, contracts/mcp-tools.md).
const (
	serviceStart  = "start"
	serviceStatus = "status"
	serviceLogs   = "logs"
	serviceStop   = "stop"
)

// serviceTool is one tool of a service task.
type serviceTool struct {
	task TaskInfo
	kind string
}

// serviceToolsFor derives the four tools of a service task.
func serviceToolsFor(t TaskInfo) map[string]*mcp.Tool {
	name := toolName(t.Name)
	destructive := t.Destructive || len(t.DestructiveReach) > 0 || t.AppliesPlan != ""
	network := t.Network
	no, yes := false, true
	empty := func() map[string]any {
		return map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false}
	}
	withDoc := func(doc, sentence string) string {
		if doc == "" {
			return sentence
		}
		return doc + "\n\n" + sentence
	}
	start := fmt.Sprintf("Starts the service and returns once %s answers, within %s. The service keeps running for this session until %s__stop, the end of the session, or the server's shutdown.",
		t.Service.Ready, FormatServiceTimeout(t.Service.Timeout), name)
	return map[string]*mcp.Tool{
		name + "__start": {
			Name:         name + "__start",
			Description:  withDoc(describeTask(t), start),
			InputSchema:  inputSchema(t.Params),
			OutputSchema: serviceStateSchema(),
			Annotations:  &mcp.ToolAnnotations{DestructiveHint: &destructive, OpenWorldHint: &network},
		},
		name + "__status": {
			Name:         name + "__status",
			Description:  withDoc(t.Doc, "Reports whether this session's instance of the service is starting, ready, unhealthy, failed, exited, stopping or stopped, and checks it once when it is running."),
			InputSchema:  empty(),
			OutputSchema: serviceStateSchema(),
			Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: &no, OpenWorldHint: &no},
		},
		name + "__logs": {
			Name:        name + "__logs",
			Description: withDoc(t.Doc, "Returns the last lines of this session's instance of the service, each stream on its own."),
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{"lines": map[string]any{
					"type": "integer", "minimum": 1, "maximum": MaxLogLines, "default": DefaultLogLines,
					"description": "How many of the last lines of each stream to return.",
				}},
				"additionalProperties": false,
			},
			OutputSchema: serviceLogsSchema(),
			Annotations:  &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: &no, OpenWorldHint: &no},
		},
		name + "__stop": {
			Name:         name + "__stop",
			Description:  withDoc(t.Doc, "Stops this session's instance of the service and every process it started."),
			InputSchema:  empty(),
			OutputSchema: serviceStateSchema(),
			Annotations:  &mcp.ToolAnnotations{DestructiveHint: &no, IdempotentHint: yes, OpenWorldHint: &no},
		},
	}
}

// serviceHandler builds the handler of one tool of a service task. Like a
// task's handler, it takes the task from the snapshot current when the call
// starts.
func (s *Server) serviceHandler(tool string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		snap := snapshotFrom(ctx)
		if snap == nil {
			snap = s.state.Load()
		}
		st, ok := snap.services[tool]
		if !ok {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("unknown tool %q", tool)}
		}
		if st.kind == serviceStart {
			return s.startService(ctx, req, snap, st.task), nil
		}
		lines, err := serviceArgs(st.kind, req.Params.Arguments)
		if err != nil {
			return auditFail(ctx, AuditKindValidation, "invalid arguments: "+err.Error()), nil
		}
		AuditFromContext(ctx).answered()
		inst := s.services.find(req.Session, st.task.Name)
		switch st.kind {
		case serviceStatus:
			if inst != nil {
				s.services.checkNow(ctx, inst)
			}
			v := s.services.view(inst, st.task)
			return stateResult(v, v.text(phrasePlain), false), nil
		case serviceLogs:
			return s.services.logs(inst, st.task, lines, snap.outputLimit), nil
		}
		return s.stopService(inst, st.task), nil
	}
}

// serviceArgs checks the arguments of status, logs and stop: none, but
// lines for logs. It returns the lines asked for.
func serviceArgs(kind string, raw json.RawMessage) (int, error) {
	decoded, err := decodeArgs(raw)
	if err != nil {
		return 0, err
	}
	lines := DefaultLogLines
	for _, name := range slices.Sorted(maps.Keys(decoded)) {
		if kind != serviceLogs || name != "lines" {
			return 0, fmt.Errorf("unknown argument %q", name)
		}
		n, ok := decoded[name].(json.Number)
		v, err := n.Int64()
		if !ok || err != nil || v < 1 || v > MaxLogLines {
			return 0, fmt.Errorf("lines must be an integer from 1 to %d", MaxLogLines)
		}
		lines = int(v)
	}
	return lines, nil
}

// startService is the start tool: the gate of a call, then the engine's
// start, with the registry deciding whether it runs (spec 064 R10).
func (s *Server) startService(ctx context.Context, req *mcp.CallToolRequest, snap *snapshot, t TaskInfo) *mcp.CallToolResult {
	engine, ok := snap.engine.(ServiceEngine)
	if !ok {
		return auditFail(ctx, AuditKindPolicy, t.Name+": this server cannot start services")
	}
	g, refused := s.gate(ctx, req, snap, t)
	if refused != nil {
		return refused
	}
	rec := AuditFromContext(ctx)
	startCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	stdout := NewLineBuffer(ServiceLogLimit, 0, 1)
	stderr := NewLineBuffer(ServiceLogLimit, 0, 1)
	var inst *instance
	instanceID := newAuditID()
	sreq := ServiceRequest{
		Task: t.Name, Instance: instanceID, Args: g.args, Lists: g.lists, Stdout: stdout, Stderr: stderr,
		Admit: func(id ServiceIdentity) error {
			var err error
			inst, err = s.services.admit(req.Session, startInfo{
				id: instanceID, task: t, identity: id, call: rec.ID(), session: rec.Session().ID,
				cancel: cancel, stdout: stdout, stderr: stderr,
				current: func() bool {
					_, ok := s.state.Load().services[toolName(t.Name)+"__"+serviceStart]
					return ok
				},
			})
			var wait *admitWait
			var already *admitAlready
			if err != nil && !errors.As(err, &wait) && !errors.As(err, &already) {
				rec.SetErrorKind(AuditKindPolicy)
			}
			return err
		},
	}
	if g.asking != nil {
		sreq.Approve, sreq.Approver = g.needs, s.approver(req.Session, snap, t, g.needs)
	}
	proc, err := engine.StartService(startCtx, sreq)

	var (
		wait    *admitWait
		already *admitAlready
		failed  *ServiceStartError
	)
	switch {
	case errors.As(err, &already):
		rec.ran(0, s.grantsOf(t))
		v := s.services.view(already.inst, t)
		v.Already = true
		return stateResult(v, v.text(phraseAlready), false)
	case errors.As(err, &wait):
		select {
		case <-wait.inst.outcome:
		case <-ctx.Done():
			return auditFail(ctx, "", t.Name+": the start was cancelled while it waited for the start in progress")
		}
		return s.waitedResult(ctx, wait.inst, t)
	case inst == nil:
		// Refused before an instance was reserved; the engine or the
		// admission recorded why.
		return auditFail(ctx, "", err.Error())
	case err == nil:
		s.services.ready(inst, proc)
		rec.ran(0, s.grantsOf(t))
		v := s.services.view(inst, t)
		return stateResult(v, v.text(phraseFresh), false)
	case errors.As(err, &failed):
		s.services.failed(inst, failed)
		v := s.services.view(inst, t)
		v.Stdout, _ = stdout.Last(failedTailLines, snap.outputLimit)
		v.Stderr, _ = stderr.Last(failedTailLines, snap.outputLimit)
		text := v.text(phraseFresh)
		rec.startFailed(failed.ExitCode, text)
		return stateResult(v, withStreams(text, v.Stdout, v.Stderr), true)
	}
	// Refused after the instance was reserved, by the sandbox or an
	// approval, or a dependency failed: nothing of the service ran, and no
	// instance is kept.
	out, _ := stdout.Last(failedTailLines, snap.outputLimit)
	errOut, _ := stderr.Last(failedTailLines, snap.outputLimit)
	text := withStreams(err.Error(), out, errOut)
	s.services.refused(inst, text)
	rec.startNotLaunched(text)
	return errorResult(text)
}

// waitedResult is the result of a start that waited for the start of the
// same service in progress: that start's outcome.
func (s *Server) waitedResult(ctx context.Context, inst *instance, t TaskInfo) *mcp.CallToolResult {
	rec := AuditFromContext(ctx)
	v := s.services.view(inst, t)
	switch {
	case v.refusal != "":
		return auditFail(ctx, "", v.refusal)
	case v.State == StateFailed:
		text := v.text(phraseFresh)
		rec.startFailed(v.ExitCode, text)
		return stateResult(v, text, true)
	}
	rec.ran(0, s.grantsOf(t))
	v.Already = true
	return stateResult(v, v.text(phraseAlready), false)
}

// stopService is the stop tool.
func (s *Server) stopService(inst *instance, t TaskInfo) *mcp.CallToolResult {
	if inst == nil {
		v := s.services.view(nil, t)
		return stateResult(v, t.Name+": nothing to stop: no instance in this session", false)
	}
	before := s.services.view(inst, t)
	if !live(before.State) {
		return stateResult(before, t.Name+": nothing to stop: "+strings.TrimPrefix(before.text(phrasePlain), t.Name+": "), false)
	}
	err := s.services.stop(inst, StopRequested)
	v := s.services.view(inst, t)
	text := v.text(phrasePlain)
	if err != nil {
		text += "\n" + err.Error()
	}
	return stateResult(v, text, err != nil)
}

// checkNow makes one readiness check of a running instance and records its
// answer: ready when it passed, unhealthy when it did not.
func (r *services) checkNow(ctx context.Context, inst *instance) {
	r.mu.Lock()
	if inst.state != StateReady && inst.state != StateUnhealthy {
		r.mu.Unlock()
		return
	}
	proc := inst.proc
	r.mu.Unlock()
	res := proc.Check(ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	if inst.state != StateReady && inst.state != StateUnhealthy {
		return
	}
	inst.checked, inst.check = r.now(), &res
	inst.state = StateUnhealthy
	if res.Passed() {
		inst.state = StateReady
	}
}

// serviceState is a service as start, status and stop return it.
type serviceState struct {
	Task      string         `json:"task"`
	State     string         `json:"state"`
	Instance  string         `json:"instance,omitempty"`
	Arguments map[string]any `json:"arguments,omitempty"`
	Ready     string         `json:"ready"`
	Started   string         `json:"started,omitempty"`
	ReadyAt   string         `json:"readyAt,omitempty"`
	Ended     string         `json:"ended,omitempty"`
	Checked   string         `json:"checked,omitempty"`
	ExitCode  *int           `json:"exitCode,omitempty"`
	Reason    string         `json:"reason,omitempty"`
	Check     *CheckResult   `json:"check,omitempty"`
	Already   bool           `json:"already,omitempty"`
	Stdout    string         `json:"stdout,omitempty"`
	Stderr    string         `json:"stderr,omitempty"`

	// What the text needs that the fields do not carry.
	started, readyAt, ended, checked time.Time
	detail, refusal                  string
}

// view reads inst as a result shows it; a nil inst is the state none.
func (r *services) view(inst *instance, t TaskInfo) serviceState {
	v := serviceState{Task: t.Name, State: StateNone}
	if t.Service != nil {
		v.Ready = t.Service.Ready
	}
	if inst == nil {
		return v
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	v.State, v.Instance, v.Ready = inst.state, inst.id, inst.ready
	v.Arguments = map[string]any{}
	for _, a := range inst.identity.Args {
		if a.Variadic {
			v.Arguments[a.Name] = slices.Clone(a.Values)
		} else if len(a.Values) > 0 {
			v.Arguments[a.Name] = a.Values[0]
		}
	}
	v.started, v.readyAt, v.ended, v.checked = inst.started, inst.readyAt, inst.ended, inst.checked
	v.Started, v.ReadyAt, v.Ended, v.Checked = stamp(inst.started), stamp(inst.readyAt), stamp(inst.ended), stamp(inst.checked)
	v.ExitCode, v.Reason, v.detail, v.refusal = inst.exit, inst.reason, inst.detail, inst.refusal
	if inst.check != nil {
		c := *inst.check
		v.Check = &c
	}
	if v.State == StateStarting || v.State == StateReady || v.State == StateUnhealthy || v.State == StateStopping {
		v.Reason = ""
	}
	return v
}

// stamp writes a time as RFC 3339 in UTC with milliseconds; "" for none.
func stamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z07:00")
}

// clock writes the time of day of t, for the text: 10:04:11 UTC.
func clock(t time.Time) string { return t.UTC().Format("15:04:05") + " UTC" }

// How the text of a ready instance reads: just started, started before, or
// as status reports it.
const (
	phraseFresh = iota
	phraseAlready
	phrasePlain
)

// text is the one line that starts the text of a result.
func (v serviceState) text(phrase int) string {
	id := " (instance " + v.Instance + ")"
	var what string
	switch v.State {
	case StateNone:
		return v.Task + ": no instance in this session"
	case StateStarting:
		what = "starting since " + clock(v.started)
	case StateReady, StateUnhealthy:
		switch {
		case phrase == phraseFresh:
			what = fmt.Sprintf("ready at %s after %.1fs", v.Ready, v.readyAt.Sub(v.started).Seconds())
		case phrase == phraseAlready:
			what = "already running, ready since " + clock(v.readyAt)
		case v.Check != nil:
			what = v.State + ", checked " + clock(v.checked) + ": " + checkText(*v.Check)
		default:
			what = "ready since " + clock(v.readyAt)
		}
	case StateStopping:
		what = "stopping"
	case StateFailed:
		if v.Reason == CauseInUse {
			return v.Task + ": failed: " + v.detail
		}
		// A start refused after it was admitted has no detail, only the
		// refusal, whose first line says why.
		detail := v.detail
		if detail == "" {
			detail, _, _ = strings.Cut(v.refusal, "\n")
		}
		what = "failed: " + detail
	case StateExited:
		what = "exited at " + clock(v.ended)
		if v.ExitCode != nil {
			what = fmt.Sprintf("exited with status %d at %s", *v.ExitCode, clock(v.ended))
		}
	case StateStopped:
		what = "stopped at " + clock(v.ended) + ": " + v.Reason
	}
	return v.Task + ": " + what + id
}

// checkText is the answer of a check: the status, or the error.
func checkText(c CheckResult) string {
	if c.Error != "" {
		return c.Error
	}
	return fmt.Sprint(c.Status)
}

// withStreams adds the two streams to a line of text, stdout first, as a
// task's result shows them.
func withStreams(line, stdout, stderr string) string {
	var b strings.Builder
	b.WriteString(line)
	for _, s := range []string{stdout, stderr} {
		if s == "" {
			continue
		}
		b.WriteByte('\n')
		b.WriteString(strings.TrimSuffix(s, "\n"))
	}
	return b.String()
}

func stateResult(v serviceState, text string, isError bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: text}},
		StructuredContent: v,
		IsError:           isError,
	}
}

// serviceLogsResult is the logs tool's structured content.
type serviceLogsResult struct {
	Task     string `json:"task"`
	State    string `json:"state"`
	Instance string `json:"instance,omitempty"`
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr"`
	Streams  struct {
		Stdout LogReport `json:"stdout"`
		Stderr LogReport `json:"stderr"`
	} `json:"streams"`
}

// logs is the logs tool: the last lines of each stream of the session's
// instance of t.
func (r *services) logs(inst *instance, t TaskInfo, lines, limit int) *mcp.CallToolResult {
	res := serviceLogsResult{Task: t.Name, State: StateNone}
	if inst == nil {
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: t.Name + ": no instance in this session"}},
			StructuredContent: res,
		}
	}
	r.mu.Lock()
	res.State, res.Instance = inst.state, inst.id
	stdout, stderr := inst.stdout, inst.stderr
	r.mu.Unlock()
	head := fmt.Sprintf("%s: instance %s, %s", t.Name, res.Instance, res.State)
	if stdout == nil {
		head += "; its logs were released when the session's lease expired"
	} else {
		res.Stdout, res.Streams.Stdout = stdout.Last(lines, limit)
		res.Stderr, res.Streams.Stderr = stderr.Last(lines, limit)
		head += fmt.Sprintf("; last %d lines of stdout (%d written), of stderr (%d written)", lines, res.Streams.Stdout.Lines, res.Streams.Stderr.Lines)
	}
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: withStreams(head, res.Stdout, res.Stderr)}},
		StructuredContent: res,
	}
}

// serviceStateSchema is the output schema of start, status and stop.
func serviceStateSchema() map[string]any {
	stamp := func(what string) map[string]any {
		return map[string]any{"type": "string", "format": "date-time", "description": what + ", RFC 3339 in UTC; absent until then."}
	}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"task":     typed("string", "The task."),
			"state":    map[string]any{"type": "string", "enum": []string{StateNone, StateStarting, StateReady, StateUnhealthy, StateFailed, StateExited, StateStopping, StateStopped}, "description": "The state of this session's instance of the service."},
			"instance": typed("string", "The instance id; absent for the state none."),
			"arguments": map[string]any{
				"type":                 "object",
				"description":          "The arguments the instance runs with, defaults included, secrets masked.",
				"additionalProperties": map[string]any{"anyOf": []any{map[string]any{"type": "string"}, map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}},
			},
			"ready":    typed("string", "The readiness URL."),
			"started":  stamp("When the start began"),
			"readyAt":  stamp("When the service became ready"),
			"ended":    stamp("When it ended"),
			"checked":  stamp("When it was last checked"),
			"exitCode": typed("integer", "The exit status of the service, when it ended with one."),
			"reason":   typed("string", "Why it ended: the cause of a failed start, exited, or the reason it was stopped."),
			"check": closedObject("The answer of the last readiness check: the HTTP status, or the error.", map[string]any{
				"status": typed("integer", "The HTTP status."),
				"error":  typed("string", "Why there was no answer."),
			}),
			"already": typed("boolean", "Start only: true when an instance of the same arguments and definition was running."),
			"stdout":  typed("string", "A failed start only: the last lines of standard output, secrets masked."),
			"stderr":  typed("string", "A failed start only: the last lines of standard error, secrets masked."),
		},
		"required":             []string{"task", "state", "ready"},
		"additionalProperties": false,
	}
}

// serviceLogsSchema is the output schema of logs.
func serviceLogsSchema() map[string]any {
	report := func(stream string) map[string]any {
		return closedObject("What "+stream+" had and what the result holds of it.", map[string]any{
			"lines":     typed("integer", "Lines written."),
			"bytes":     typed("integer", "Bytes written."),
			"keptLines": typed("integer", "Lines in the result."),
			"keptBytes": typed("integer", "Bytes in the result."),
			"cut":       typed("boolean", "The result holds only the end of a line whose start is no longer held."),
		}, "lines", "bytes", "keptLines", "keptBytes", "cut")
	}
	return closedObject("The last lines of this session's instance of the service.", map[string]any{
		"task":     typed("string", "The task."),
		"state":    typed("string", "The state of this session's instance of the service."),
		"instance": typed("string", "The instance id; absent when the session has none."),
		"stdout":   typed("string", "The last lines of standard output, secrets masked."),
		"stderr":   typed("string", "The last lines of standard error, secrets masked."),
		"streams": closedObject("What each stream had and what the result holds.", map[string]any{
			"stdout": report("standard output"),
			"stderr": report("standard error"),
		}, "stdout", "stderr"),
	}, "task", "state", "stdout", "stderr", "streams")
}
