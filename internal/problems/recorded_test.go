package problems

import (
	"encoding/json"
	"flag"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/ast"
)

var update = flag.Bool("update", false, "rewrite the expected problem lists of the recordings")

// recording is one run of a real tool under testdata/recorded/TOOL: its
// streams, its exit status, and the expected report beside them.
type recording struct {
	tool, name     string
	stdout, stderr string
	failed         bool
	junit          []byte // the JUnit report a pytest case wrote, if any
}

func loadRecording(t *testing.T, tool, name string) recording {
	t.Helper()
	dir := filepath.Join("testdata", "recorded", tool)
	read := func(suffix string) string {
		b, err := os.ReadFile(filepath.Join(dir, name+suffix))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	rec := recording{tool: tool, name: name, stdout: read(".stdout"), stderr: read(".stderr")}
	rec.failed = strings.TrimSpace(read(".exit")) != "0"
	if b, err := os.ReadFile(filepath.Join(dir, name+".junit.xml")); err == nil {
		rec.junit = b
	}
	return rec
}

// copyProject copies a sample project to a new directory, so that paths
// resolve and files exist as they did when the tool ran.
func copyProject(t *testing.T, tool string) string {
	t.Helper()
	dst := t.TempDir()
	src := filepath.Join("testdata", "projects", tool)
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, path)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// feed writes the two streams to a run in random-sized pieces, alternating
// between them at random, so the result cannot depend on the pieces.
func feed(r *Run, stdout, stderr string, seed uint64) {
	rng := rand.New(rand.NewPCG(seed, 7))
	streams := []struct {
		w    func(string)
		rest string
	}{{func(s string) { _, _ = r.Stdout().Write([]byte(s)) }, stdout}, {func(s string) { _, _ = r.Stderr().Write([]byte(s)) }, stderr}}
	for streams[0].rest != "" || streams[1].rest != "" {
		s := &streams[rng.IntN(2)]
		if s.rest == "" {
			continue
		}
		n := 1 + rng.IntN(min(len(s.rest), 200))
		s.w(s.rest[:n])
		s.rest = s.rest[n:]
	}
}

// replay runs a recording through an adapter with spec, in a copy of its
// project, with @ROOT@ replaced by that copy's path.
func replay(t *testing.T, rec recording, spec ast.ProblemsSpec, seed uint64) Report {
	t.Helper()
	root := copyProject(t, rec.tool)
	sub := func(s string) string { return strings.ReplaceAll(s, "@ROOT@", root) }
	r := Start(spec, Env{Dir: root, Root: root})
	if rec.junit != nil && spec.Report != "" {
		path := filepath.Join(root, filepath.FromSlash(spec.Report))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(sub(string(rec.junit))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stdout := sub(rec.stdout)
	// A tool that prints JSON escapes the path in it, as it does the
	// backslashes of a Windows one.
	esc, _ := json.Marshal(root)
	escaped := string(esc[1 : len(esc)-1])
	if spec.Format == "json" {
		stdout = strings.ReplaceAll(rec.stdout, "@ROOT@", escaped)
	}
	feed(r, stdout, sub(rec.stderr), seed)
	rep := r.Finish(rec.failed)
	// The fallback quotes the output, which holds the copy's path.
	rep.Fallback = strings.ReplaceAll(strings.ReplaceAll(rep.Fallback, escaped, "@ROOT@"), root, "@ROOT@")
	return rep
}

// expected is the stored form of a report.
type expected struct {
	Found    int
	Complete bool
	Warnings []string  `json:",omitempty"`
	Problems []Problem `json:",omitempty"`
	Fallback string    `json:",omitempty"`
}

// checkRecording compares a replayed recording with its .want.json, written
// with -update and then checked by hand against the raw output. Three seeds
// show the result does not depend on how the output was written.
func checkRecording(t *testing.T, tool, name string, spec ast.ProblemsSpec) Report {
	t.Helper()
	rec := loadRecording(t, tool, name)
	rep := replay(t, rec, spec, 1)
	got := expected{rep.Found, rep.Complete, rep.Warnings, rep.Problems, rep.Fallback}
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	path := filepath.Join("testdata", "recorded", tool, name+".want.json")
	if *update {
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to write it)", err)
	}
	if string(b) != string(want) {
		t.Errorf("%s/%s report =\n%s\nwant\n%s", tool, name, b, want)
	}
	for seed := uint64(2); seed <= 3; seed++ {
		again := replay(t, rec, spec, seed)
		if a, _ := json.Marshal(again); string(a) != mustJSON(t, rep) {
			t.Errorf("%s/%s seed %d gave another report: %s", tool, name, seed, a)
		}
	}
	return rep
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
