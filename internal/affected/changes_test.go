package affected

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/receipt"
)

// git runs git in dir with a private configuration.
func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "HOME="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// newRepo makes a repository whose first commit holds files.
func newRepo(t *testing.T, files ...string) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "config", "user.name", "t")
	git(t, dir, "config", "user.email", "t@example.com")
	git(t, dir, "config", "commit.gpgsign", "false")
	for _, f := range files {
		write(t, filepath.Join(dir, filepath.FromSlash(f)), f+"\n")
	}
	if len(files) > 0 {
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-qm", "init")
	}
	return dir
}

func readIn(t *testing.T, dir, base string) ChangeSet {
	t.Helper()
	repo, prefix, fb := Open(context.Background(), dir)
	if fb != nil {
		return ChangeSet{Fallback: fb}
	}
	return Read(context.Background(), repo, prefix, base)
}

// change is a change as tests compare it.
type change struct {
	path, kind, origins string
	outside             bool
}

func changesOf(cs ChangeSet) []change {
	var out []change
	for _, c := range cs.Changes {
		out = append(out, change{c.Path, c.Kind, strings.Join(c.Origins, ","), c.Outside})
	}
	return out
}

// Spec 065 FR-004, FR-006: staged, unstaged and untracked changes, each
// path once with every place it changed, in path order.
func TestReadDefault(t *testing.T) {
	dir := newRepo(t, "a.txt", "b.txt", "c.txt", "d.txt", "e.txt")
	write(t, filepath.Join(dir, "a.txt"), "staged\n")
	git(t, dir, "add", "a.txt")
	write(t, filepath.Join(dir, "b.txt"), "unstaged\n")
	write(t, filepath.Join(dir, "c.txt"), "staged\n")
	git(t, dir, "add", "c.txt")
	write(t, filepath.Join(dir, "c.txt"), "and again\n")
	git(t, dir, "rm", "-q", "--cached", "d.txt")
	if err := os.Remove(filepath.Join(dir, "e.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "new.txt"), "untracked\n")
	write(t, filepath.Join(dir, "x.log"), "ignored\n")
	write(t, filepath.Join(dir, ".gitignore"), "*.log\n")
	git(t, dir, "add", ".gitignore")
	git(t, dir, "mv", "a.txt", "moved.txt")

	cs := readIn(t, dir, "")
	if cs.Fallback != nil {
		t.Fatalf("fallback %+v", cs.Fallback)
	}
	head := git(t, dir, "rev-parse", "HEAD")
	if cs.Baseline != (Baseline{Kind: BaselineHead, Commit: head, Head: head}) {
		t.Errorf("baseline %+v", cs.Baseline)
	}
	want := []change{
		{".gitignore", KindAdded, "index", false},
		{"a.txt", KindDeleted, "index", false},
		{"b.txt", KindModified, "worktree", false},
		{"c.txt", KindModified, "index,worktree", false},
		// Removed from the index and still on disk: a staged deletion and
		// an untracked file.
		{"d.txt", KindAdded, "index,untracked", false},
		{"e.txt", KindDeleted, "worktree", false},
		{"moved.txt", KindAdded, "index", false},
		{"new.txt", KindAdded, "untracked", false},
	}
	if got := changesOf(cs); !slices.Equal(got, want) {
		t.Errorf("changes\n got %v\nwant %v", got, want)
	}
}

// Rune's own state under a .rune directory is no task's input, as cache
// inputs leave it out, so it is not part of the change.
func TestReadLeavesOutRuneState(t *testing.T) {
	dir := newRepo(t, "a.txt")
	write(t, filepath.Join(dir, ".rune", "cache", "test.json"), "{}\n")
	write(t, filepath.Join(dir, "sub", ".rune", "receipts", "r.json"), "{}\n")
	write(t, filepath.Join(dir, ".runes", "kept.txt"), "x\n")
	write(t, filepath.Join(dir, "notes", ".rune"), "a file named .rune\n")
	want := []change{
		{".runes/kept.txt", KindAdded, "untracked", false},
		{"notes/.rune", KindAdded, "untracked", false},
	}
	if got := changesOf(readIn(t, dir, "")); !slices.Equal(got, want) {
		t.Errorf("changes\n got %v\nwant %v", got, want)
	}
}

// A file deleted from the working tree but still staged counts once.
func TestReadStagedThenDeleted(t *testing.T) {
	dir := newRepo(t, "a.txt")
	write(t, filepath.Join(dir, "a.txt"), "staged\n")
	git(t, dir, "add", "a.txt")
	if err := os.Remove(filepath.Join(dir, "a.txt")); err != nil {
		t.Fatal(err)
	}
	want := []change{{"a.txt", KindDeleted, "index,worktree", false}}
	if got := changesOf(readIn(t, dir, "")); !slices.Equal(got, want) {
		t.Errorf("changes %v, want %v", got, want)
	}
}

// FR-007: paths are read byte for byte.
func TestReadOddPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file names cannot hold these")
	}
	dir := newRepo(t, "a.txt")
	names := []string{"a b.txt", `q"uote.txt`, "new\nline.txt", "-dash.txt", "caf\xe9.txt", "ünï.txt"}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o644); err != nil {
			t.Skipf("the file system refuses %q: %v", n, err)
		}
	}
	cs := readIn(t, dir, "")
	var got []string
	for _, c := range cs.Changes {
		got = append(got, c.Path)
		if c.Path == "caf\xe9.txt" && !bytes.Equal(c.PathBytes, []byte("caf\xe9.txt")) {
			t.Errorf("pathBytes = %q", c.PathBytes)
		}
		if c.Path != "caf\xe9.txt" && c.PathBytes != nil {
			t.Errorf("%q has pathBytes", c.Path)
		}
	}
	want := slices.Sorted(slices.Values(names))
	if !slices.Equal(got, want) {
		t.Errorf("paths %q, want %q", got, want)
	}
}

// A type change and a submodule.
func TestReadTypeChangeAndSubmodule(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symbolic links need privileges on Windows")
	}
	sub := newRepo(t, "lib.c")
	dir := newRepo(t, "link.txt")
	git(t, dir, "-c", "protocol.file.allow=always", "submodule", "add", "-q", sub, "third_party/lib")
	git(t, dir, "commit", "-qm", "sub")
	if err := os.Remove(filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere", filepath.Join(dir, "link.txt")); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "third_party/lib/lib.c"), "dirty\n")
	got := changesOf(readIn(t, dir, ""))
	want := []change{
		{"link.txt", KindTypeChanged, "worktree", false},
		{"third_party/lib", KindSubmodule, "worktree", false},
	}
	if !slices.Equal(got, want) {
		t.Errorf("changes %v, want %v", got, want)
	}
}

// An untracked nested repository is a submodule change of its directory.
func TestReadNestedRepository(t *testing.T) {
	dir := newRepo(t, "a.txt")
	nested := filepath.Join(dir, "vendor", "x")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, nested, "init", "-q")
	write(t, filepath.Join(nested, "f.c"), "x\n")
	want := []change{{"vendor/x", KindSubmodule, "untracked", false}}
	if got := changesOf(readIn(t, dir, "")); !slices.Equal(got, want) {
		t.Errorf("changes %v, want %v", got, want)
	}
}

// A project in a subdirectory: paths relative to it, those outside marked.
func TestReadSubdirectoryProject(t *testing.T) {
	dir := newRepo(t, "app/web/a.js", "tools/x.sh", "app/b.txt")
	write(t, filepath.Join(dir, "app/web/a.js"), "y\n")
	write(t, filepath.Join(dir, "tools/x.sh"), "y\n")
	write(t, filepath.Join(dir, "app/b.txt"), "y\n")
	got := changesOf(readIn(t, filepath.Join(dir, "app", "web"), ""))
	want := []change{
		{"../b.txt", KindModified, "worktree", true},
		{"../../tools/x.sh", KindModified, "worktree", true},
		{"a.js", KindModified, "worktree", false},
	}
	slices.SortFunc(want, func(a, b change) int { return strings.Compare(a.path, b.path) })
	if !slices.Equal(got, want) {
		t.Errorf("changes %v, want %v", got, want)
	}
}

// FR-005: --base takes the commits since the merge base, and not what the
// base gained after the branch left it; the uncommitted changes still count.
func TestReadBase(t *testing.T) {
	dir := newRepo(t, "a.txt", "b.txt", "c.txt")
	fork := git(t, dir, "rev-parse", "HEAD")
	git(t, dir, "switch", "-qc", "feature")
	git(t, dir, "mv", "a.txt", "renamed.txt")
	git(t, dir, "commit", "-qm", "rename")
	git(t, dir, "switch", "-q", "main")
	write(t, filepath.Join(dir, "b.txt"), "main moves\n")
	git(t, dir, "commit", "-qam", "main")
	git(t, dir, "switch", "-q", "feature")
	write(t, filepath.Join(dir, "c.txt"), "work\n")

	cs := readIn(t, dir, "main")
	if cs.Fallback != nil {
		t.Fatalf("fallback %+v", cs.Fallback)
	}
	head := git(t, dir, "rev-parse", "HEAD")
	if cs.Baseline != (Baseline{Kind: BaselineMergeBase, Rev: "main", Commit: fork, Head: head}) {
		t.Errorf("baseline %+v, want the fork %s", cs.Baseline, fork)
	}
	want := []change{
		{"a.txt", KindDeleted, "commit", false},
		{"c.txt", KindModified, "worktree", false},
		{"renamed.txt", KindAdded, "commit", false},
	}
	if got := changesOf(cs); !slices.Equal(got, want) {
		t.Errorf("changes %v, want %v", got, want)
	}
}

// FR-014: every way the change cannot be read is a fallback with its reason.
func TestReadFallbacks(t *testing.T) {
	t.Run("no repository", func(t *testing.T) {
		if cs := readIn(t, t.TempDir(), ""); cs.Fallback == nil || cs.Fallback.Code != CodeNoRepository {
			t.Errorf("fallback %+v", cs.Fallback)
		}
	})
	t.Run("no git", func(t *testing.T) {
		t.Setenv("PATH", t.TempDir())
		if _, _, fb := Open(context.Background(), t.TempDir()); fb == nil || fb.Code != CodeNoGit {
			t.Errorf("fallback %+v", fb)
		}
	})
	t.Run("no commit", func(t *testing.T) {
		if cs := readIn(t, newRepo(t), ""); cs.Fallback == nil || cs.Fallback.Code != CodeNoCommit {
			t.Errorf("fallback %+v", cs.Fallback)
		}
	})
	t.Run("unknown base", func(t *testing.T) {
		cs := readIn(t, newRepo(t, "a"), "nope")
		if cs.Fallback == nil || cs.Fallback.Code != CodeBaseUnresolved || cs.Baseline.Rev != "nope" {
			t.Errorf("change set %+v", cs)
		}
	})
	t.Run("no merge base", func(t *testing.T) {
		dir := newRepo(t, "a")
		git(t, dir, "switch", "-q", "--orphan", "other")
		write(t, filepath.Join(dir, "b"), "b\n")
		git(t, dir, "add", "b")
		git(t, dir, "commit", "-qm", "other")
		if cs := readIn(t, dir, "main"); cs.Fallback == nil || cs.Fallback.Code != CodeNoMergeBase {
			t.Errorf("fallback %+v", cs.Fallback)
		}
	})
	t.Run("shallow", func(t *testing.T) {
		origin := newRepo(t, "a")
		git(t, origin, "switch", "-qc", "feature")
		write(t, filepath.Join(origin, "b"), "b\n")
		git(t, origin, "add", "b")
		git(t, origin, "commit", "-qm", "b")
		git(t, origin, "switch", "-q", "main")
		write(t, filepath.Join(origin, "c"), "c\n")
		git(t, origin, "add", "c")
		git(t, origin, "commit", "-qm", "c")
		clone := filepath.Join(t.TempDir(), "clone")
		git(t, t.TempDir(), "clone", "-q", "--depth", "1", "--no-single-branch", "file://"+origin, clone)
		git(t, clone, "switch", "-q", "feature")
		if cs := readIn(t, clone, "origin/main"); cs.Fallback == nil || cs.Fallback.Code != CodeShallow {
			t.Errorf("fallback %+v", cs.Fallback)
		}
	})
	t.Run("hidden changes", func(t *testing.T) {
		dir := newRepo(t, "a")
		git(t, dir, "update-index", "--assume-unchanged", "a")
		if cs := readIn(t, dir, ""); cs.Fallback == nil || cs.Fallback.Code != CodeHiddenChanges {
			t.Errorf("fallback %+v", cs.Fallback)
		}
	})
}

// FR-008: reading changes nothing in the repository.
func TestReadWritesNothing(t *testing.T) {
	dir := newRepo(t, "a.txt", "b.txt")
	write(t, filepath.Join(dir, "a.txt"), "changed\n")
	write(t, filepath.Join(dir, "new.txt"), "x\n")
	// git status refreshes the index itself, so it runs before the index is
	// read and after it is compared.
	status := git(t, dir, "status", "--porcelain=v1", "-z")
	index := filepath.Join(dir, ".git", "index")
	before, _ := os.ReadFile(index)
	info, _ := os.Stat(index)
	readIn(t, dir, "main")
	after, _ := os.ReadFile(index)
	info2, _ := os.Stat(index)
	if !bytes.Equal(before, after) || !info.ModTime().Equal(info2.ModTime()) {
		t.Error("the index changed")
	}
	if got := git(t, dir, "status", "--porcelain=v1", "-z"); got != status {
		t.Errorf("status %q, was %q", got, status)
	}
}

// fakeGit answers Read with canned output.
type fakeGit struct {
	head    string
	headErr error
	hidden  error
	out     map[string]string
	fail    map[string]error
}

func (f fakeGit) Head(context.Context) (string, string, error) { return f.head, "", f.headErr }
func (f fakeGit) Resolve(_ context.Context, rev string) (string, string, error) {
	return rev, "", nil
}
func (f fakeGit) HidesChanges(context.Context) (bool, error) { return false, f.hidden }
func (f fakeGit) Output(_ context.Context, args ...string) ([]byte, error) {
	key := strings.Join(args, " ")
	for k, err := range f.fail {
		if strings.Contains(key, k) {
			return nil, err
		}
	}
	for k, v := range f.out {
		if strings.Contains(key, k) {
			return []byte(v), nil
		}
	}
	return nil, nil
}

// A failed read and output git should never give are git-failed.
func TestReadGitFailures(t *testing.T) {
	boom := receipt.ErrNotRepository
	cases := map[string]fakeGit{
		"head":       {headErr: boom},
		"hidden":     {head: "h", hidden: boom},
		"diff":       {head: "h", fail: map[string]error{"--cached": boom}},
		"ls-files":   {head: "h", fail: map[string]error{"ls-files": boom}},
		"truncated":  {head: "h", out: map[string]string{"--cached": ":100644 100644 a b M\x00"[:20]}},
		"no path":    {head: "h", out: map[string]string{"--cached": ":100644 100644 a b M\x00"}},
		"bad status": {head: "h", out: map[string]string{"--cached": ":100644 100644 a b X\x00p\x00"}},
		"bad header": {head: "h", out: map[string]string{"--cached": "100644 100644 a b M\x00p\x00"}},
	}
	for name, g := range cases {
		t.Run(name, func(t *testing.T) {
			cs := Read(context.Background(), g, "", "")
			if cs.Fallback == nil || cs.Fallback.Code != CodeGitFailed {
				t.Errorf("fallback %+v", cs.Fallback)
			}
		})
	}
	ok := fakeGit{head: "h", out: map[string]string{"--cached": ":100644 100644 a b U\x00u.txt\x00:000000 160000 a b A\x00sub\x00"}}
	if got := changesOf(Read(context.Background(), ok, "", "")); !slices.Equal(got, []change{{"sub", KindSubmodule, "index", false}, {"u.txt", KindModified, "index", false}}) {
		t.Errorf("unmerged and gitlink: %v", got)
	}
}

func TestProjectPath(t *testing.T) {
	cases := []struct {
		prefix, path, want string
		outside            bool
	}{
		{"", "a/b", "a/b", false},
		{"app/", "app/x", "x", false},
		{"app/", "lib/x", "../lib/x", true},
		{"app/web/", "app/x", "../x", true},
		{"app/web/", "app", "../../app", true},
		{"app/", "appx/y", "../appx/y", true},
	}
	for _, c := range cases {
		if got, outside := projectPath(c.prefix, c.path); got != c.want || outside != c.outside {
			t.Errorf("projectPath(%q, %q) = %q, %v, want %q, %v", c.prefix, c.path, got, outside, c.want, c.outside)
		}
	}
}

func TestQuotePath(t *testing.T) {
	for in, want := range map[string]string{
		"a/b.go":     "a/b.go",
		"ünï.txt":    "ünï.txt",
		"a b":        `"a b"`,
		`q"`:         `"q\""`,
		"n\nl":       `"n\nl"`,
		"caf\xe9":    `"caf\xe9"`,
		"":           `""`,
		`back\slash`: `"back\\slash"`,
	} {
		if got := quotePath(in); got != want {
			t.Errorf("quotePath(%q) = %s, want %s", in, got, want)
		}
	}
}
