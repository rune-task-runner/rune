package affected

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/rune-task-runner/rune/internal/style"
)

// The units a report counts.
const (
	UnitTasks    = "tasks"
	UnitPackages = "packages"
)

// maxChangeLines is how many changed paths the terminal report lists; JSON
// lists them all.
const maxChangeLines = 20

// PackageSelection is what a Go candidate runs of its scope.
type PackageSelection struct {
	Scope       []string  `json:"scope"`
	ScopeSize   int       `json:"scopeSize,omitempty"`
	Whole       bool      `json:"whole"`
	WholeReason *Reason   `json:"wholeReason,omitempty"`
	Selected    []Package `json:"selected,omitempty"`
}

// Package is a Go package a candidate runs, with why.
type Package struct {
	ImportPath string   `json:"importPath"`
	Arg        string   `json:"arg"`
	Reasons    []Reason `json:"reasons"`
}

// Report is a selection, as every surface shows it (contracts/report.md).
type Report struct {
	Baseline    Baseline   `json:"baseline"`
	Fallback    *Reason    `json:"fallback"`
	Changes     []Change   `json:"changes"`
	Decisions   []Decision `json:"decisions"`
	Ran         int        `json:"ran"`
	Of          int        `json:"of"`
	Unit        string     `json:"unit"`
	DryRun      bool       `json:"dryRun"`
	SelectionMs int64      `json:"selectionMs"`
}

// NewReport builds the report of decisions made on cs, and counts what runs.
func NewReport(cs ChangeSet, runefiles []string, decisions []Decision, dryRun bool) Report {
	r := Report{Baseline: cs.Baseline, Changes: cs.Changes, Decisions: decisions, DryRun: dryRun, Unit: UnitTasks}
	if r.Changes == nil {
		r.Changes = []Change{}
	}
	if r.Decisions == nil {
		r.Decisions = []Decision{}
	}
	if all := allReasons(cs, runefiles); len(all) > 0 {
		r.Fallback = &all[0]
	}
	if len(decisions) == 1 && decisions[0].Packages != nil && !decisions[0].Packages.Whole {
		p := decisions[0].Packages
		r.Unit, r.Ran, r.Of = UnitPackages, len(p.Selected), p.ScopeSize
		return r
	}
	r.Of = len(decisions)
	for _, d := range decisions {
		if d.Run {
			r.Ran++
		}
	}
	return r
}

// JSON is the report as one document, ending with a newline.
func (r Report) JSON() ([]byte, error) {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// Since names the baseline in words: "HEAD", or the base given.
func (r Report) Since() string {
	if r.Baseline.Kind == BaselineMergeBase {
		return r.Baseline.Rev
	}
	return "HEAD"
}

// Summary is the first line of an MCP result (contracts/mcp-tool.md).
func (r Report) Summary(tool string) string {
	verb := "ran"
	if r.DryRun {
		verb = "would run"
	}
	switch {
	case r.Fallback != nil:
		return fmt.Sprintf("%s: %s every task: %s", tool, verb, r.Fallback.Text())
	case r.Ran == 0:
		return fmt.Sprintf("%s: %s nothing: %s (changes since %s)", tool, verb, r.nothingReason(), r.Since())
	}
	return fmt.Sprintf("%s: %s %d of %d %s (changes since %s)", tool, verb, r.Ran, r.Of, r.Unit, r.Since())
}

func (r Report) nothingReason() string {
	if len(r.Changes) == 0 {
		return "no file changed"
	}
	if r.Unit == UnitPackages {
		return "the change reaches no package in the scope"
	}
	return "no input changed"
}

// Text writes the report as the terminal shows it (contracts/cli.md).
func (r Report) Text(w io.Writer, theme style.Theme) {
	label := theme.Muted.Render("affected:")
	since := "HEAD"
	if r.Baseline.Kind == BaselineMergeBase {
		since = r.Baseline.Rev
		if r.Baseline.Commit != "" {
			since += " (merge base " + short(r.Baseline.Commit) + ")"
		}
	}
	took := fmt.Sprintf(" in %dms", r.SelectionMs)
	switch {
	case r.Fallback != nil && r.Fallback.Code != CodeRunefile:
		fmt.Fprintf(w, "%s changes since %s could not be read%s\n", label, since, took)
	case len(r.Changes) == 0:
		fmt.Fprintf(w, "%s no file changed since %s%s\n", label, since, took)
	default:
		fmt.Fprintf(w, "%s changes since %s (%s)%s\n", label, since, r.countChanges(), took)
	}
	for i, c := range r.Changes {
		if i == maxChangeLines {
			fmt.Fprintf(w, "  ... and %d more\n", len(r.Changes)-maxChangeLines)
			break
		}
		fmt.Fprintf(w, "  %s  %s  (%s)\n", kindLetter(c.Kind), quotePath(c.Path), origins(c))
	}
	if r.Fallback != nil {
		fmt.Fprintf(w, "%s %s: every task runs\n", label, r.Fallback.Text())
	}

	width := 0
	for _, d := range r.Decisions {
		width = max(width, len(decisionName(d)))
	}
	for _, d := range r.Decisions {
		verb := "skip"
		if d.Run {
			verb = "run "
		}
		fmt.Fprintf(w, "%s %s %-*s  %s\n", label, verb, width, decisionName(d), decisionText(d))
		if p := d.Packages; p != nil && d.Run && !p.Whole {
			for _, pkg := range p.Selected {
				why := ""
				if len(pkg.Reasons) > 0 {
					why = pkg.Reasons[0].Text()
				}
				fmt.Fprintf(w, "    %-30s  %s\n", pkg.Arg, why)
			}
		}
	}
	verb := "ran"
	if r.DryRun {
		verb = "would run"
	}
	fmt.Fprintf(w, "%s %s %d of %d %s\n", label, verb, r.Ran, r.Of, r.Unit)
}

func (r Report) countChanges() string {
	counts := map[string]int{}
	for _, c := range r.Changes {
		for _, o := range c.Origins {
			counts[o]++
		}
	}
	noun := "files"
	if len(r.Changes) == 1 {
		noun = "file"
	}
	var parts []string
	for _, o := range []string{OriginCommit, OriginIndex, OriginWorktree, OriginUntracked} {
		if n := counts[o]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, originWord(o)))
		}
	}
	return fmt.Sprintf("%d %s: %s", len(r.Changes), noun, strings.Join(parts, ", "))
}

func decisionName(d Decision) string {
	if d.Group != "" {
		return d.Task + " (in " + d.Group + ")"
	}
	return d.Task
}

// decisionText is the first reason of a decision, and how many more there
// are; for a Go candidate, what it runs of its scope.
func decisionText(d Decision) string {
	if p := d.Packages; p != nil && d.Run {
		if p.Whole {
			return "every package of " + strings.Join(p.Scope, " ") + ": " + p.WholeReason.Text()
		}
		return fmt.Sprintf("%d of %d packages", len(p.Selected), p.ScopeSize)
	}
	if len(d.Reasons) == 0 {
		return ""
	}
	s := d.Reasons[0].Text()
	if n := len(d.Reasons) - 1; n > 0 {
		s += fmt.Sprintf(" (and %d more)", n)
	}
	return s
}

func kindLetter(kind string) string {
	switch kind {
	case KindAdded:
		return "A"
	case KindDeleted:
		return "D"
	case KindTypeChanged:
		return "T"
	case KindSubmodule:
		return "S"
	}
	return "M"
}

func origins(c Change) string {
	words := make([]string, len(c.Origins))
	for i, o := range c.Origins {
		words[i] = originWord(o)
	}
	s := strings.Join(words, ", ")
	if c.Outside {
		s += ", outside the project"
	}
	return s
}

func originWord(o string) string {
	switch o {
	case OriginCommit:
		return "committed"
	case OriginIndex:
		return "staged"
	case OriginWorktree:
		return "unstaged"
	}
	return o
}

func short(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}
