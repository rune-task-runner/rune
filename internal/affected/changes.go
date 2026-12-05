package affected

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rune-task-runner/rune/internal/receipt"
)

// The kinds of a baseline.
const (
	BaselineHead      = "head"
	BaselineMergeBase = "merge-base"
)

// The kinds of a change.
const (
	KindAdded       = "added"
	KindModified    = "modified"
	KindDeleted     = "deleted"
	KindTypeChanged = "type-changed"
	KindSubmodule   = "submodule"
)

// Where a change comes from, latest last.
const (
	OriginCommit    = "commit"
	OriginIndex     = "index"
	OriginWorktree  = "worktree"
	OriginUntracked = "untracked"
)

// Baseline is what the change is measured against.
type Baseline struct {
	Kind   string `json:"kind"`
	Rev    string `json:"rev"`
	Commit string `json:"commit"`
	Head   string `json:"head"`
}

// Change is one changed path.
type Change struct {
	// Path is relative to the project root, with forward slashes, and holds
	// git's exact bytes. A path outside the project starts with "../".
	Path string `json:"path"`
	// PathBytes is set when Path is not valid UTF-8, which JSON cannot
	// carry exactly.
	PathBytes []byte   `json:"pathBytes,omitempty"`
	Kind      string   `json:"kind"`
	Origins   []string `json:"origins"`
	Outside   bool     `json:"outside,omitempty"`
}

// ChangeSet is the change of a selection.
type ChangeSet struct {
	Baseline Baseline
	Changes  []Change // sorted by path
	// Fallback is set when the change could not be read: every candidate
	// runs.
	Fallback *Reason
}

// Open finds the repository dir lies in and the prefix of dir in it, with a
// trailing slash ("" at the top). A fallback says why there is none.
func Open(ctx context.Context, dir string) (*receipt.Repo, string, *Reason) {
	if _, err := exec.LookPath("git"); err != nil {
		return nil, "", &Reason{Code: CodeNoGit}
	}
	repo, err := receipt.OpenRepo(ctx, dir)
	switch {
	case errors.Is(err, receipt.ErrNotRepository):
		return nil, "", &Reason{Code: CodeNoRepository}
	case err != nil:
		return nil, "", &Reason{Code: CodeGitFailed, Detail: err.Error()}
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		real = dir
	}
	rel, err := filepath.Rel(repo.Top, real)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil, "", &Reason{Code: CodeNoRepository}
	}
	if rel == "." {
		return repo, "", nil
	}
	return repo, filepath.ToSlash(rel) + "/", nil
}

// Git is what Read needs of a repository.
type Git interface {
	Head(ctx context.Context) (commit, tree string, err error)
	Resolve(ctx context.Context, rev string) (commit, tree string, err error)
	Output(ctx context.Context, args ...string) ([]byte, error)
	HidesChanges(ctx context.Context) (bool, error)
}

// Read reads the change of the project at prefix in repo: staged, unstaged
// and untracked changes against HEAD, plus, with base, what was committed
// since base and HEAD diverged (spec 065 FR-004 to FR-008). It only reads.
func Read(ctx context.Context, repo Git, prefix, base string) ChangeSet {
	cs := ChangeSet{Baseline: Baseline{Kind: BaselineHead}}
	if base != "" {
		cs.Baseline = Baseline{Kind: BaselineMergeBase, Rev: base}
	}
	fail := func(r Reason) ChangeSet {
		cs.Fallback = &r
		return cs
	}
	head, _, err := repo.Head(ctx)
	switch {
	case err != nil:
		return fail(Reason{Code: CodeGitFailed, Detail: err.Error()})
	case head == "":
		return fail(Reason{Code: CodeNoCommit})
	}
	cs.Baseline.Head = head
	if base == "" {
		cs.Baseline.Commit = head
	}
	if hidden, err := repo.HidesChanges(ctx); err != nil {
		return fail(Reason{Code: CodeGitFailed, Detail: err.Error()})
	} else if hidden {
		return fail(Reason{Code: CodeHiddenChanges})
	}

	diff := []string{"diff", "--raw", "-z", "--no-renames", "--ignore-submodules=none", "--no-ext-diff"}
	type part struct {
		origin string
		args   []string
	}
	var parts []part
	if base != "" {
		commit, _, err := repo.Resolve(ctx, base)
		if err != nil {
			return fail(Reason{Code: CodeBaseUnresolved, Detail: err.Error()})
		}
		out, err := repo.Output(ctx, "merge-base", commit, head)
		if err != nil {
			shallow, serr := repo.Output(ctx, "rev-parse", "--is-shallow-repository")
			if serr == nil && strings.TrimSpace(string(shallow)) == "true" {
				return fail(Reason{Code: CodeShallow})
			}
			return fail(Reason{Code: CodeNoMergeBase, Detail: err.Error()})
		}
		cs.Baseline.Commit = strings.TrimSpace(string(out))
		parts = append(parts, part{OriginCommit, append(slices.Clone(diff), cs.Baseline.Commit, head)})
	}
	parts = append(parts,
		part{OriginIndex, append(slices.Clone(diff), "--cached", head)},
		part{OriginWorktree, diff},
	)

	byPath := map[string]*Change{}
	add := func(path, kind, origin string) {
		c := byPath[path]
		if c == nil {
			c = &Change{Path: path}
			byPath[path] = c
		}
		c.Kind = kind
		if !slices.Contains(c.Origins, origin) {
			c.Origins = append(c.Origins, origin)
		}
	}
	for _, p := range parts {
		out, err := repo.Output(ctx, p.args...)
		if err != nil {
			return fail(Reason{Code: CodeGitFailed, Detail: err.Error()})
		}
		entries, err := parseRaw(out)
		if err != nil {
			return fail(Reason{Code: CodeGitFailed, Detail: err.Error()})
		}
		for _, e := range entries {
			add(e.path, e.kind, p.origin)
		}
	}
	out, err := repo.Output(ctx, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return fail(Reason{Code: CodeGitFailed, Detail: err.Error()})
	}
	for path := range bytes.SplitSeq(out, []byte{0}) {
		if len(path) == 0 {
			continue
		}
		// A nested repository git does not descend into.
		if p, ok := bytes.CutSuffix(path, []byte("/")); ok {
			add(string(p), KindSubmodule, OriginUntracked)
			continue
		}
		add(string(path), KindAdded, OriginUntracked)
	}

	for _, c := range byPath {
		c.Path, c.Outside = projectPath(prefix, c.Path)
		if runeState(c.Path) {
			continue
		}
		if !utf8.ValidString(c.Path) {
			c.PathBytes = []byte(c.Path)
		}
		cs.Changes = append(cs.Changes, *c)
	}
	slices.SortFunc(cs.Changes, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	return cs
}

// runeState reports whether a path is under a .rune directory: Rune's own
// state, which no task's inputs hold, as cache.ListFiles leaves it out.
func runeState(p string) bool {
	dirs := strings.Split(p, "/")
	return slices.Contains(dirs[:len(dirs)-1], ".rune")
}

type rawEntry struct{ path, kind string }

// parseRaw reads the output of git diff --raw -z --no-renames: for each
// entry, ":MODE MODE SHA SHA STATUS" and the path, each ended by a NUL.
func parseRaw(out []byte) ([]rawEntry, error) {
	fields := bytes.Split(out, []byte{0})
	if n := len(fields); n > 0 && len(fields[n-1]) == 0 {
		fields = fields[:n-1]
	}
	if len(fields)%2 != 0 {
		return nil, errors.New("git diff --raw: an entry has no path")
	}
	entries := make([]rawEntry, 0, len(fields)/2)
	for i := 0; i < len(fields); i += 2 {
		head := string(fields[i])
		meta := strings.Fields(strings.TrimPrefix(head, ":"))
		if !strings.HasPrefix(head, ":") || len(meta) != 5 || len(fields[i+1]) == 0 {
			return nil, fmt.Errorf("git diff --raw: cannot read entry %q", head)
		}
		var kind string
		switch meta[4][:1] {
		case "A":
			kind = KindAdded
		case "D":
			kind = KindDeleted
		case "M", "U":
			kind = KindModified
		case "T":
			kind = KindTypeChanged
		default:
			return nil, fmt.Errorf("git diff --raw: unknown status %q", meta[4])
		}
		if meta[0] == "160000" || meta[1] == "160000" {
			kind = KindSubmodule
		}
		entries = append(entries, rawEntry{path: string(fields[i+1]), kind: kind})
	}
	return entries, nil
}

// projectPath turns a path relative to the top of the working tree into one
// relative to the project at prefix. A path outside the project gets "../"
// for each directory of the prefix it leaves.
func projectPath(prefix, path string) (string, bool) {
	if rest, ok := strings.CutPrefix(path, prefix); ok {
		return rest, false
	}
	dirs := strings.Split(strings.TrimSuffix(prefix, "/"), "/")
	segs := strings.Split(path, "/")
	common := 0
	for common < len(dirs) && common < len(segs)-1 && dirs[common] == segs[common] {
		common++
	}
	return strings.Repeat("../", len(dirs)-common) + strings.Join(segs[common:], "/"), true
}

// quotePath shows a path unambiguously: as it is when it is plain, else
// quoted as Go quotes a string.
func quotePath(p string) string {
	if p != "" && utf8.ValidString(p) && !strings.ContainsFunc(p, func(r rune) bool {
		return r == ' ' || r == '"' || r == '\\' || !unicode.IsPrint(r)
	}) {
		return p
	}
	return strconv.Quote(p)
}
