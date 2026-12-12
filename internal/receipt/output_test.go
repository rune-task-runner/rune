package receipt

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Spec 065 R3: Output runs a git read at the top of the working tree, and a
// failure carries git's message. A read writes nothing, not even the stat
// cache of the index.
func TestRepoOutput(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	repo, err := OpenRepo(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	index := filepath.Join(dir, ".git", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	info, _ := os.Stat(index)
	writeFile(t, filepath.Join(dir, "a.txt"), "changed\n")

	out, err := repo.Output(ctx, "diff", "--name-only", "-z")
	if err != nil || string(out) != "a.txt\x00" {
		t.Fatalf("Output = %q, %v", out, err)
	}
	after, _ := os.ReadFile(index)
	info2, _ := os.Stat(index)
	if !bytes.Equal(before, after) || !info.ModTime().Equal(info2.ModTime()) {
		t.Error("a read changed the index")
	}

	if _, err := repo.Output(ctx, "rev-parse", "--verify", "nope"); err == nil || !strings.Contains(err.Error(), "fatal") {
		t.Errorf("a failure = %v, want git's message", err)
	}
}

// HidesChanges reports an index entry git diff would not look at.
func TestRepoHidesChanges(t *testing.T) {
	ctx := context.Background()
	dir := newRepo(t)
	repo, err := OpenRepo(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if hidden, err := repo.HidesChanges(ctx); err != nil || hidden {
		t.Fatalf("plain index: %v, %v", hidden, err)
	}
	gitRun(t, dir, "update-index", "--assume-unchanged", "a.txt")
	if hidden, err := repo.HidesChanges(ctx); err != nil || !hidden {
		t.Fatalf("marked index: %v, %v", hidden, err)
	}
}
