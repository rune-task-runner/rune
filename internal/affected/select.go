package affected

import (
	"cmp"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rune-task-runner/rune/internal/cache"
)

// Node is a task invocation a candidate's run includes, with what it
// declares it reads.
type Node struct {
	Name   string // the task's user-visible name
	Inputs Inputs
}

// Inputs are a node's [cache] inputs, evaluated for its arguments.
type Inputs struct {
	Patterns []string
	// Unknown is set when Rune cannot judge the node: no-inputs,
	// inputs-error, outside-input or ignored-input.
	Unknown *Reason
}

// Candidate is a task invocation put up for selection.
type Candidate struct {
	Task  string         // the task's user-visible name
	Args  map[string]any // the effective arguments, masked: a string, or a []string for a variadic
	Group string         // the named group it came from
	// Closure lists the keys of the nodes its run includes, itself first.
	Closure []string
}

// Decision is whether a candidate runs, and why.
type Decision struct {
	Task     string            `json:"task"`
	Args     map[string]any    `json:"args"`
	Group    string            `json:"group,omitempty"`
	Run      bool              `json:"run"`
	Reasons  []Reason          `json:"reasons"`
	Packages *PackageSelection `json:"packages,omitempty"`
}

// OnlyOwnInputs reports whether every reason of a running decision is a
// change to the candidate's own inputs, and returns those paths: then a Go
// candidate may narrow its packages.
func (d Decision) OnlyOwnInputs() ([]string, bool) {
	var paths []string
	for _, r := range d.Reasons {
		if r.Code != CodeInput || r.Via != "" {
			return nil, false
		}
		paths = append(paths, r.Path)
	}
	return paths, d.Run && len(paths) > 0
}

// Select decides each candidate (spec 065 R8 to R10). runefiles are the files
// the load read, relative to the project root, as changed paths are: a
// change to one runs every candidate.
func Select(cs ChangeSet, runefiles []string, candidates []Candidate, nodes map[string]Node) []Decision {
	decisions := make([]Decision, len(candidates))
	all := allReasons(cs, runefiles)
	matchers := map[string]*cache.Matcher{}
	for i, c := range candidates {
		d := Decision{Task: c.Task, Args: c.Args, Group: c.Group}
		if len(all) > 0 {
			d.Run, d.Reasons = true, slices.Clone(all)
			decisions[i] = d
			continue
		}
		for _, key := range c.Closure {
			n := nodes[key]
			via := ""
			if key != c.Closure[0] {
				via = n.Name
			}
			if n.Inputs.Unknown != nil {
				r := *n.Inputs.Unknown
				r.Via = via
				d.Reasons = append(d.Reasons, r)
			}
			if len(n.Inputs.Patterns) == 0 {
				continue
			}
			m := matchers[key]
			if m == nil {
				m = cache.NewMatcher(n.Inputs.Patterns)
				matchers[key] = m
			}
			for _, ch := range cs.Changes {
				if pattern, ok := matchChange(m, ch); ok {
					d.Reasons = append(d.Reasons, Reason{Code: CodeInput, Path: ch.Path, Pattern: pattern, Via: via})
				}
			}
		}
		d.Run = len(d.Reasons) > 0
		if !d.Run {
			code := CodeNoInputChanged
			if len(cs.Changes) == 0 {
				code = CodeNoChange
			}
			d.Reasons = []Reason{{Code: code}}
		}
		SortReasons(d.Reasons)
		d.Reasons = slices.Compact(d.Reasons)
		decisions[i] = d
	}
	return decisions
}

// allReasons are the reasons every candidate runs for: the change could not
// be read, or a file of the load changed.
func allReasons(cs ChangeSet, runefiles []string) []Reason {
	if cs.Fallback != nil {
		return []Reason{*cs.Fallback}
	}
	var out []Reason
	for _, ch := range cs.Changes {
		if slices.Contains(runefiles, ch.Path) {
			out = append(out, Reason{Code: CodeRunefile, Path: ch.Path})
		}
	}
	return out
}

// matchChange matches one change against a node's patterns. A path outside
// the project, or under .rune, matches nothing, as the cache never reads
// either. A submodule stands for every path under it (R6).
func matchChange(m *cache.Matcher, ch Change) (string, bool) {
	if ch.Outside || ch.Path == ".rune" || strings.HasPrefix(ch.Path, ".rune/") {
		return "", false
	}
	if ch.Kind != KindSubmodule {
		return m.Match(ch.Path)
	}
	for _, p := range m.Patterns() {
		if onOneBranch(literalPrefix(p), ch.Path) {
			return p, true
		}
	}
	return "", false
}

// literalPrefix is the segments of a pattern before the first one with a
// wildcard.
func literalPrefix(pattern string) string {
	segs := strings.Split(pattern, "/")
	for i, s := range segs {
		if strings.ContainsAny(s, "*?") {
			return strings.Join(segs[:i], "/")
		}
	}
	return pattern
}

// onOneBranch reports whether one of two paths is the other or a directory
// above it.
func onOneBranch(a, b string) bool {
	under := func(x, dir string) bool { return dir == "" || x == dir || strings.HasPrefix(x, dir+"/") }
	return under(a, b) || under(b, a)
}

// OutsidePattern reports whether an input pattern cannot match a path under
// the project root: it is absolute, or it has a ".." segment.
func OutsidePattern(p string) bool {
	if path.IsAbs(p) || filepath.IsAbs(p) || filepath.VolumeName(p) != "" {
		return true
	}
	return slices.Contains(strings.Split(filepath.ToSlash(p), "/"), "..")
}

// SortReasons orders reasons by code, then path, pattern, via and package.
func SortReasons(rs []Reason) {
	slices.SortStableFunc(rs, func(a, b Reason) int {
		return cmp.Or(
			strings.Compare(a.Code, b.Code),
			strings.Compare(a.Path, b.Path),
			strings.Compare(a.Pattern, b.Pattern),
			strings.Compare(a.Via, b.Via),
			strings.Compare(a.Package, b.Package),
			strings.Compare(a.Detail, b.Detail),
		)
	})
}
