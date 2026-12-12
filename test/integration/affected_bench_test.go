//go:build affectedbench

package integration

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rune-task-runner/rune/internal/affected"
)

// The generated module: one core package, mids that import it, and leaves
// that each import one mid. Every package's test sleeps testSleep, so the
// cost of a run is the packages it runs.
const (
	benchMids   = 4
	benchLeaves = 12
	testSleep   = 300 * time.Millisecond
	benchRounds = 3
)

const benchRunefile = `[affected("go", packages="pkgs")]
[cache(inputs=["**/*.go", "go.mod", "go.sum"])]
test pkgs="./...":
    go test -count=1 {{pkgs}}
`

// benchModule writes the module and commits it.
func benchModule(t *testing.T) (dir string, env []string) {
	t.Helper()
	files := map[string]string{
		"go.mod":            "module example.com/bench\n\ngo 1.22\n",
		"core/core.go":      "package core\n\nfunc Core() int { return 1 }\n",
		"core/core_test.go": benchTest("core"),
	}
	for i := range benchMids {
		name := fmt.Sprintf("mid%d", i)
		files[name+"/"+name+".go"] = fmt.Sprintf("package %s\n\nimport \"example.com/bench/core\"\n\nfunc Mid() int { return core.Core() + %d }\n", name, i)
		files[name+"/"+name+"_test.go"] = benchTest(name)
	}
	for i := range benchLeaves {
		name, mid := fmt.Sprintf("leaf%d", i), fmt.Sprintf("mid%d", i%benchMids)
		files[name+"/"+name+".go"] = fmt.Sprintf("package %s\n\nimport \"example.com/bench/%s\"\n\nfunc Leaf() int { return %s.Mid() }\n", name, mid, mid)
		files[name+"/"+name+"_test.go"] = benchTest(name)
	}
	return rcptProject(t, benchRunefile, files)
}

func benchTest(pkg string) string {
	return fmt.Sprintf("package %s\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSleep(t *testing.T) { time.Sleep(%d * time.Millisecond) }\n", pkg, testSleep.Milliseconds())
}

// timed runs rune with args benchRounds times and returns the median time.
// The [cache] record of a round is removed first: every round runs the body.
func timed(t *testing.T, dir string, env []string, args ...string) time.Duration {
	t.Helper()
	var times []time.Duration
	for range benchRounds {
		if err := os.RemoveAll(filepath.Join(dir, ".rune", "cache")); err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		if res := run(t, dir, env, args...); res.code != 0 {
			t.Fatalf("rune %v: exit %d\n%s", args, res.code, res.stderr)
		}
		times = append(times, time.Since(start))
	}
	slices.Sort(times)
	return times[len(times)/2]
}

// TestAffectedTiming prints, for each kind of change, the selection time,
// the packages run, and the end-to-end times of rune affected test and
// rune test (spec 065 FR-036, SC-008).
func TestAffectedTiming(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	dir, env := benchModule(t)
	// Compiled once, so neither command pays for the first build.
	warm := exec.Command("go", "test", "-count=1", "-run", "^$", "./...")
	warm.Dir = dir
	if out, err := warm.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cases := []struct {
		name   string
		change func()
	}{
		{"a leaf package", func() { appendTo(t, filepath.Join(dir, "leaf0", "leaf0.go"), "// x\n") }},
		{"the core package", func() { appendTo(t, filepath.Join(dir, "core", "core.go"), "// x\n") }},
		{"go.mod", func() { appendTo(t, filepath.Join(dir, "go.mod"), "// x\n") }},
		{"nothing", func() {}},
	}
	var table strings.Builder
	fmt.Fprintf(&table, "| Change | Selection | Ran | `rune affected test` | `rune test` |\n|---|---|---|---|---|\n")
	for _, c := range cases {
		rcptGit(t, dir, "checkout", "-q", "--", ".")
		c.change()
		res := run(t, dir, env, "affected", "--dry-run", "--json", "test")
		var r affected.Report
		if err := json.Unmarshal([]byte(res.stdout), &r); err != nil {
			t.Fatalf("%v\n%s\n%s", err, res.stdout, res.stderr)
		}
		ran := fmt.Sprintf("%d of %d %s", r.Ran, r.Of, r.Unit)
		if r.Fallback != nil {
			ran += " (" + r.Fallback.Code + ")"
		} else if len(r.Decisions) == 1 && r.Decisions[0].Packages != nil && r.Decisions[0].Packages.Whole {
			ran += " (" + r.Decisions[0].Packages.WholeReason.Code + ")"
		}
		selection := time.Duration(r.SelectionMs) * time.Millisecond
		withAffected := timed(t, dir, env, "affected", "--quiet", "test")
		full := timed(t, dir, env, "--quiet", "test")
		fmt.Fprintf(&table, "| %s | %s | %s | %s | %s |\n", c.name, selection, ran, withAffected.Round(10*time.Millisecond), full.Round(10*time.Millisecond))
	}
	goVersion, _ := exec.Command("go", "env", "GOVERSION").Output()
	fmt.Printf("\n%d packages (1 core, %d mids, %d leaves), each test sleeping %s; median of %d runs; %s, %s/%s, %d CPUs\n\n%s",
		1+benchMids+benchLeaves, benchMids, benchLeaves, testSleep, benchRounds,
		strings.TrimSpace(string(goVersion)), runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), table.String())
}

func appendTo(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}
