package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// affectedSuffix ends the name of a task's affected tool (spec 065).
const affectedSuffix = "__affected"

// The arguments the affected tool adds to the task's.
const (
	affectedBase   = "base"
	affectedDryRun = "dryRun"
)

// AffectedEngine is an optional Engine extension: an engine that implements
// it serves T__affected for each task with TaskInfo.Affected (spec 065).
type AffectedEngine interface {
	// CallAffected selects what of the task the change reaches and runs it,
	// or only reports it with DryRun. It checks what CallLists checks, and,
	// with Approve set, asks it as CallApproved does.
	CallAffected(ctx context.Context, req AffectedRequest) (AffectedResult, error)
}

// AffectedRequest is a call of T__affected the server's checks let through.
type AffectedRequest struct {
	Name   string
	Args   map[string]string
	Lists  map[string][]string
	Base   string
	DryRun bool
	// Needs and Approve are as CallApproved's tasks and approve: the
	// destructive tasks the person must approve, and how to ask. Nil when
	// nobody needs to be asked.
	Needs   []string
	Approve func(context.Context, ApprovalRequest) error
}

// AffectedResult is what a call selected and, unless it was a dry run or
// nothing was selected, what the run gave.
type AffectedResult struct {
	// Ran is set when a run happened; Result is then its result.
	Ran    bool
	Result Result
	// Summary is the first line of the text, already masked.
	Summary string
	// Report is the selection's report document, already masked.
	Report json.RawMessage
	Audit  AuditAffected
}

// AuditAffected is what the record of a T__affected call holds of its
// selection.
type AuditAffected struct {
	Base     string
	DryRun   bool
	Unit     string
	Ran, Of  int
	Fallback string // the code of a fallback or a whole-scope Go reason
}

// affectedTool derives the affected tool of a task from its tool.
func affectedTool(t TaskInfo) *mcp.Tool {
	tool := toolFor(t)
	tool.Name += affectedSuffix
	sentence := "Runs this task only where the files changed since HEAD (or since base) reach it, and says what it skipped and why. With dryRun, runs nothing."
	if tool.Description != "" {
		sentence = tool.Description + "\n\n" + sentence
	}
	tool.Description = sentence
	props := maps.Clone(tool.InputSchema.(map[string]any)["properties"].(map[string]any))
	props[affectedBase] = map[string]any{"type": "string", "description": "A branch or revision: also count what was committed since it and HEAD diverged."}
	props[affectedDryRun] = map[string]any{"type": "boolean", "default": false, "description": "Select and report, run nothing."}
	schema := maps.Clone(tool.InputSchema.(map[string]any))
	schema["properties"] = props
	tool.InputSchema = schema
	out := outputSchema()
	outProps := out["properties"].(map[string]any)
	outProps["affected"] = map[string]any{"type": "object", "description": "The selection: the baseline, the changed files, each candidate with whether it runs and why, and what ran of how many."}
	tool.OutputSchema = out
	return tool
}

// affectedStructured is the structured content of an affected tool's
// result: the task tool's fields and the selection.
type affectedStructured struct {
	structuredResult
	Affected json.RawMessage `json:"affected"`
}

// affectedHandler builds the handler of a task's affected tool: the task
// tool's checks, the dry run's without grants or approvals, then the
// engine's selection.
func (s *Server) affectedHandler(tool string) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		snap := snapshotFrom(ctx)
		if snap == nil {
			snap = s.state.Load()
		}
		t, ok := snap.affected[tool]
		engine, can := snap.engine.(AffectedEngine)
		if !ok || !can {
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: fmt.Sprintf("unknown tool %q", tool)}
		}
		base, dryRun, rest, err := splitAffectedArgs(req.Params.Arguments)
		if err != nil {
			return auditFail(ctx, AuditKindValidation, "invalid arguments: "+err.Error()), nil
		}
		params := *req.Params
		params.Arguments = rest
		inner := *req
		inner.Params = &params
		gateTask := t
		if dryRun {
			// A dry run runs nothing, so nothing needs a grant or an
			// approval; its arguments are still checked.
			gateTask.Destructive, gateTask.DestructiveReach, gateTask.AppliesPlan = false, nil, ""
		}
		g, refused := s.gate(ctx, &inner, snap, gateTask)
		if refused != nil {
			return refused, nil
		}
		call := AffectedRequest{Name: t.Name, Args: g.args, Lists: g.lists, Base: base, DryRun: dryRun}
		if g.asking != nil {
			call.Needs, call.Approve = g.needs, s.approver(req.Session, snap, t, g.needs)
		}
		res, err := engine.CallAffected(ctx, call)
		if err != nil {
			return auditFail(ctx, "", err.Error()), nil
		}
		rec := AuditFromContext(ctx)
		rec.setAffected(res.Audit)
		text := res.Summary
		run := Result{}
		if res.Ran {
			rec.ran(res.Result.ExitCode, s.grantsOf(t))
			run = capResult(res.Result, snap.outputLimit)
			text += "\n" + renderText(run)
		} else {
			rec.answered()
		}
		return &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: text}},
			StructuredContent: affectedStructured{structuredResult: structuredFrom(run), Affected: res.Report},
			IsError:           run.ExitCode != 0,
		}, nil
	}
}

// splitAffectedArgs takes base and dryRun out of a call's arguments, and
// returns the rest as the task's.
func splitAffectedArgs(raw json.RawMessage) (base string, dryRun bool, rest json.RawMessage, err error) {
	decoded, err := decodeArgs(raw)
	if err != nil || decoded == nil {
		return "", false, raw, err
	}
	if v, ok := decoded[affectedBase]; ok {
		if base, ok = v.(string); !ok {
			return "", false, nil, fmt.Errorf("%s must be a string", affectedBase)
		}
		delete(decoded, affectedBase)
	}
	if v, ok := decoded[affectedDryRun]; ok {
		if dryRun, ok = v.(bool); !ok {
			return "", false, nil, fmt.Errorf("%s must be a boolean", affectedDryRun)
		}
		delete(decoded, affectedDryRun)
	}
	rest, err = json.Marshal(decoded)
	return base, dryRun, rest, err
}
