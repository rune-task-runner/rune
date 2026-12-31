package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"

	"github.com/rune-task-runner/rune/internal/affected"
	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/runtime/scheduler"
	"github.com/rune-task-runner/rune/mcpserver"
)

// CallAffected serves T__affected (spec 065): the task's call, with the
// change choosing what of it runs. A dry run checks the arguments and the
// agent's value rules, runs nothing and asks nobody.
func (a *mcpAdapter) CallAffected(ctx context.Context, req mcpserver.AffectedRequest) (mcpserver.AffectedResult, error) {
	if req.DryRun {
		report, err := a.previewAffected(ctx, req)
		if err != nil {
			return mcpserver.AffectedResult{}, err
		}
		return a.affectedResult(req, report, false, mcpserver.Result{})
	}
	var pending *pendingApproval
	if req.Approve != nil {
		pending = &pendingApproval{tasks: req.Needs, ask: req.Approve}
	}
	var report affected.Report
	res, ran, err := a.callWith(ctx, req.Name, req.Args, req.Lists, a.limit(), pending, func(eng *engine, inv scheduler.Invocation) ([]scheduler.Invocation, error) {
		eng.loaded, eng.missing = a.loaded, a.missing
		sel, err := eng.selectAffected([]scheduler.Invocation{inv}, req.Base, false, eng.loadedFiles())
		if err != nil {
			return nil, err
		}
		report, eng.selected = sel.report, sel.records
		return sel.invs, nil
	})
	if err != nil {
		return mcpserver.AffectedResult{}, err
	}
	return a.affectedResult(req, report, ran, res)
}

// previewAffected selects for a dry run. Where the server enforces a
// sandbox, the Go queries run in the task's, or nowhere: a sandbox that
// cannot start makes a Go candidate run its whole scope, never an
// unconfined query.
func (a *mcpAdapter) previewAffected(ctx context.Context, req mcpserver.AffectedRequest) (affected.Report, error) {
	rec := mcpserver.AuditFromContext(ctx)
	t, ok := a.tasks[req.Name]
	if !ok {
		return affected.Report{}, errorf("unknown task: %s", req.Name)
	}
	if !t.AvailableOn(a.goos) {
		rec.SetErrorKind(mcpserver.AuditKindPolicy)
		return affected.Report{}, availabilityErr(req.Name, t, a.goos)
	}
	eng := a.callEngine(ctx, t, Options{Stdout: io.Discard, Stderr: io.Discard, Cwd: a.workDir, Quiet: true, Version: a.version}, a.maskSet, nil)
	eng.loaded, eng.missing = a.loaded, a.missing
	params, err := bindNamedParams(t, req.Args, req.Lists, eng.scope)
	if err != nil {
		rec.SetErrorKind(mcpserver.AuditKindValidation)
		return affected.Report{}, err
	}
	rec.SetEffective(a.effectiveArgs(t, params))
	if d := eng.preflightPolicy(t, params); d != nil {
		rec.SetErrorKind(mcpserver.AuditKindPolicy)
		return affected.Report{}, errors.New(d.text(a.maskText))
	}
	if a.sandbox.enforcing() {
		confined, err := a.sandboxPreflight(ctx, eng, t)
		if err != nil {
			eng.goBlocked = err
		} else {
			eng.sandbox = confined
			eng.env = append(slices.Clip(eng.env), sandboxTmpEnv, "XDG_CACHE_HOME="+a.sandbox.cacheDir())
		}
	}
	sel, err := eng.selectAffected([]scheduler.Invocation{{Task: t, Params: params}}, req.Base, true, eng.loadedFiles())
	return sel.report, err
}

// affectedResult is what the server needs of a selection: the summary, the
// report, what the audit records, and the run's result when one ran.
func (a *mcpAdapter) affectedResult(req mcpserver.AffectedRequest, report affected.Report, ran bool, res mcpserver.Result) (mcpserver.AffectedResult, error) {
	doc, err := maskedJSON(report, a.maskText)
	if err != nil {
		return mcpserver.AffectedResult{}, err
	}
	fallback := ""
	if report.Fallback != nil {
		fallback = report.Fallback.Code
	} else {
		for _, d := range report.Decisions {
			if p := d.Packages; p != nil && p.Whole && p.WholeReason != nil {
				fallback = p.WholeReason.Code
				break
			}
		}
	}
	return mcpserver.AffectedResult{
		Ran:     ran,
		Result:  res,
		Summary: a.maskText(report.Summary(ast.ToolName(req.Name))),
		Report:  doc,
		Audit: mcpserver.AuditAffected{
			Base: report.Since(), DryRun: req.DryRun, Unit: report.Unit, Ran: report.Ran, Of: report.Of, Fallback: fallback,
		},
	}, nil
}

// maskedJSON encodes v with every string in it masked. Masking the encoded
// text could cut through its quoting; masking the decoded strings cannot.
func maskedJSON(v any, mask func(string) string) (json.RawMessage, error) {
	doc, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(doc))
	dec.UseNumber()
	var decoded any
	if err := dec.Decode(&decoded); err != nil {
		return nil, err
	}
	return json.Marshal(maskStrings(decoded, mask))
}

// maskStrings masks the strings of a decoded JSON value, in place.
func maskStrings(v any, mask func(string) string) any {
	switch v := v.(type) {
	case string:
		return mask(v)
	case []any:
		for i := range v {
			v[i] = maskStrings(v[i], mask)
		}
	case map[string]any:
		for k, x := range v {
			v[k] = maskStrings(x, mask)
		}
	}
	return v
}
