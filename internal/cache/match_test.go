package cache

import (
	"path/filepath"
	"slices"
	"testing"
)

// Spec 065 R6: the selection matches changed paths with the cache's own
// pattern rules, so a path that cannot change a fingerprint cannot select a
// task, and the reverse.
func TestMatcher(t *testing.T) {
	cases := []struct {
		pattern string
		match   []string
		miss    []string
	}{
		{"*.go", []string{"a.go"}, []string{"dir/a.go", "a.gox"}},
		{"**/*.go", []string{"a.go", "x/y/a.go"}, []string{"a.txt"}},
		{"web/**", []string{"web/a", "web/x/y"}, []string{"webx/a", "api/web/a"}},
		{"src/**/main.c", []string{"src/main.c", "src/a/b/main.c"}, []string{"src/main.cc"}},
		{"a?.txt", []string{"ab.txt"}, []string{"a/.txt", "abc.txt"}},
		{"v1.0/[x]+(y)", []string{"v1.0/[x]+(y)"}, []string{"v1x0/x+y"}},
		{"go.mod", []string{"go.mod"}, []string{"go.modx", "sub/go.mod"}},
	}
	for _, c := range cases {
		m := NewMatcher([]string{"never", c.pattern})
		for _, p := range c.match {
			if got, ok := m.Match(p); !ok || got != c.pattern {
				t.Errorf("%q: Match(%q) = %q, %v, want a match", c.pattern, p, got, ok)
			}
		}
		for _, p := range c.miss {
			if got, ok := m.Match(p); ok {
				t.Errorf("%q: Match(%q) = %q, want none", c.pattern, p, got)
			}
		}
	}
	if _, ok := NewMatcher(nil).Match("a"); ok {
		t.Error("an empty matcher matched")
	}
	if got := NewMatcher([]string{"a", "b"}).Patterns(); !slices.Equal(got, []string{"a", "b"}) {
		t.Errorf("Patterns() = %v", got)
	}
}

// ListFiles is the walk the cache makes: every file under the root, sorted,
// with forward slashes, leaving out .git and .rune.
func TestListFiles(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"b.go", "a/x.go", "a/b/y.txt", ".git/HEAD", ".rune/cache/r.json", "sub/.rune/z", ".hidden"} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(f)), "x")
	}
	got, err := ListFiles(root)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{".hidden", "a/b/y.txt", "a/x.go", "b.go"}
	if !slices.Equal(got, want) {
		t.Errorf("ListFiles = %v, want %v", got, want)
	}
	if _, err := ListFiles(filepath.Join(root, "missing")); err != nil {
		t.Errorf("a missing root: %v", err)
	}
}

// expandGlobs keeps its behavior on top of the two.
func TestExpandGlobsUsesTheWalk(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"a.go", "x/b.go", "x/c.txt", ".rune/d.go"} {
		writeFile(t, filepath.Join(root, filepath.FromSlash(f)), "x")
	}
	got, err := expandGlobs(root, []string{"**/*.go"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.go", "x/b.go"}; !slices.Equal(got, want) {
		t.Errorf("expandGlobs = %v, want %v", got, want)
	}
}
