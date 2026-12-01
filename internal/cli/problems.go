package cli

import (
	"cmp"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"sync"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/mask"
	"github.com/rune-task-runner/rune/internal/problems"
	"github.com/rune-task-runner/rune/internal/runtime/scheduler"
	"github.com/rune-task-runner/rune/mcpserver"
)

// problemRuns reads the output of every body of an agent's call whose task
// declares [problems] (spec 063): one problems.Run per body, each fed only
// that body's bytes, masked.
type problemRuns struct {
	root string
	set  *mask.Set
	mask func(string) string
	// rank orders the reports: a task's place in the walk of what a run of
	// the called task reaches, the called task first (research R19).
	rank map[string]int

	mu   sync.Mutex
	runs []problemRun
}

// problemRun is one parsed body: its task and, once it returned, its report.
type problemRun struct {
	task string
	rep  *problems.Report
}

func newProblemRuns(root string, set *mask.Set, reached []*ast.Task) *problemRuns {
	rank := make(map[string]int, len(reached))
	for i, t := range reached {
		rank[t.Name] = i
	}
	return &problemRuns{root: root, set: set, mask: maskerFor(set), rank: rank}
}

// start begins reading a body of task that runs in dir. It returns the
// body's writers, which also feed the run, and the function to call with the
// body's error once it returned.
func (p *problemRuns) start(task string, spec ast.ProblemsSpec, dir string, stdout, stderr io.Writer) (io.Writer, io.Writer, func(error)) {
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	run := problems.Start(spec, problems.Env{Dir: dir, Root: p.root, Mask: p.mask})
	out, flushOut := maskWriter(run.Stdout(), p.set)
	errOut, flushErr := maskWriter(run.Stderr(), p.set)
	p.mu.Lock()
	i := len(p.runs)
	p.runs = append(p.runs, problemRun{task: task})
	p.mu.Unlock()
	finish := func(err error) {
		flushOut()
		flushErr()
		// A body that never ran has no report, rather than one that found
		// nothing: its sandbox did not start, the call was cancelled before
		// it did, or its executor is not supported.
		var usage *UsageError
		if errors.Is(err, scheduler.ErrBodyNotRun) || errors.As(err, &usage) {
			return
		}
		rep := run.Finish(err != nil)
		p.mu.Lock()
		p.runs[i].rep = &rep
		p.mu.Unlock()
	}
	return io.MultiWriter(stdout, out), io.MultiWriter(stderr, errOut), finish
}

// reports returns the reports of the bodies that returned, ordered by rank
// and then by the order they started, or nil when no body was parsed.
func (p *problemRuns) reports() *mcpserver.Problems {
	p.mu.Lock()
	defer p.mu.Unlock()
	runs := slices.Clone(p.runs)
	slices.SortStableFunc(runs, func(a, b problemRun) int { return cmp.Compare(p.rankOf(a.task), p.rankOf(b.task)) })
	var out *mcpserver.Problems
	for _, r := range runs {
		if r.rep == nil {
			continue
		}
		if out == nil {
			out = &mcpserver.Problems{}
		}
		out.Reports = append(out.Reports, reportFor(r.task, *r.rep))
	}
	return out
}

func (p *problemRuns) rankOf(task string) int {
	if i, ok := p.rank[task]; ok {
		return i
	}
	return len(p.rank)
}

// reportFor converts a run's report for the server, which sets each
// problem's task and adapter from it.
func reportFor(task string, rep problems.Report) mcpserver.ProblemReport {
	out := mcpserver.ProblemReport{
		Task:     task,
		Adapter:  rep.Adapter,
		Format:   rep.Format,
		Version:  rep.Version,
		Found:    rep.Found,
		Complete: rep.Complete,
		Warnings: rep.Warnings,
		Fallback: rep.Fallback,
	}
	for _, pr := range rep.Problems {
		out.Problems = append(out.Problems, mcpserver.Problem{
			Message:  pr.Message,
			Severity: pr.Severity,
			File:     pr.File,
			Line:     pr.Line,
			Column:   pr.Column,
			Code:     pr.Code,
			Package:  pr.Package,
			Test:     pr.Test,
		})
	}
	return out
}
