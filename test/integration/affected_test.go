package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/rune-task-runner/rune/internal/affected"
)

// The Runefile of quickstart scenario 1 (spec 065).
const affectedRunefile = `[cache(inputs = ["web/**"])]
web-test:
    @echo web

[cache(inputs = ["api/**"])]
api-test:
    @echo api

[cache(inputs = ["**/*.js"])]
lint:
    @echo lint

[affected]
test: web-test api-test
`

func affectedRepo(t *testing.T) (dir string, env []string) {
	t.Helper()
	return rcptProject(t, affectedRunefile, map[string]string{
		"web/app.js": "console.log(1)\n",
		"api/api.go": "package api\n",
	})
}

// affectedPreview is the JSON preview of a run of args.
func affectedPreview(t *testing.T, dir string, env []string, args ...string) (affected.Report, []byte) {
	t.Helper()
	res := run(t, dir, env, append([]string{"affected", "--dry-run", "--json"}, args...)...)
	if res.code != 0 {
		t.Fatalf("exit %d\n%s", res.code, res.stderr)
	}
	var r affected.Report
	if err := json.Unmarshal([]byte(res.stdout), &r); err != nil {
		t.Fatalf("%v\n%s", err, res.stdout)
	}
	return r, []byte(res.stdout)
}

func affectedVerdicts(r affected.Report) []string {
	var out []string
	for _, d := range r.Decisions {
		verb := "skip "
		if d.Run {
			verb = "run "
		}
		out = append(out, verb+d.Task+" "+d.Reasons[0].Code)
	}
	return out
}

// Quickstart scenario 1: task-level selection, the group, the exit status.
func TestAffectedSelectsTasks(t *testing.T) {
	dir, env := affectedRepo(t)
	writeFile(t, filepath.Join(dir, "web/app.js"), "console.log(2)\n")

	res := run(t, dir, env, "affected", "--dry-run", "web-test", "api-test", "lint")
	for _, want := range []string{
		"  M  web/app.js  (unstaged)",
		"affected: run  web-test  web/app.js matches web/**",
		"affected: skip api-test  no input changed",
		"affected: run  lint      web/app.js matches **/*.js",
		"affected: would run 2 of 3 tasks",
	} {
		if !strings.Contains(res.stdout, want) {
			t.Errorf("preview lacks %q:\n%s", want, res.stdout)
		}
	}
	if res.code != 0 || res.stderr != "" {
		t.Errorf("exit %d, stderr %s", res.code, res.stderr)
	}

	res = run(t, dir, env, "affected", "--quiet", "test")
	if res.code != 0 || res.stdout != "web\n" || !strings.Contains(res.stderr, "affected: ran 1 of 2 tasks") {
		t.Errorf("exit %d\nstdout %q\nstderr %s", res.code, res.stdout, res.stderr)
	}

	writeFile(t, filepath.Join(dir, "Runefile"), affectedRunefile+"\n[cache(inputs = [\"bad/**\"])]\nbad:\n    @exit 7\n")
	rcptGit(t, dir, "commit", "-qam", "bad")
	writeFile(t, filepath.Join(dir, "bad/x"), "x\n")
	if res := run(t, dir, env, "affected", "bad", "api-test"); res.code != 7 || strings.Contains(res.stdout, "api") {
		t.Errorf("a failing task: exit %d\n%s", res.code, res.stdout)
	}
}

// Quickstart scenario 2, SC-003, SC-004: a preview is the same each time and
// changes nothing in the repository.
func TestAffectedPreviewChangesNothing(t *testing.T) {
	dir, env := affectedRepo(t)
	writeFile(t, filepath.Join(dir, "web/app.js"), "console.log(2)\n")
	rcptGit(t, dir, "add", "web/app.js")
	writeFile(t, filepath.Join(dir, "api/new.go"), "package api\n")
	state := func() string {
		index, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
		if err != nil {
			t.Fatal(err)
		}
		status := rcptGit(t, dir, "status", "--porcelain=v1", "--ignored")
		sum := sha256.Sum256(index)
		return status + "\n" + string(sum[:])
	}
	before := state()
	first, _ := affectedPreview(t, dir, env, "test")
	for range 9 {
		next, _ := affectedPreview(t, dir, env, "test")
		next.SelectionMs = first.SelectionMs
		a, _ := json.Marshal(first)
		b, _ := json.Marshal(next)
		if !bytes.Equal(a, b) {
			t.Fatalf("previews differ:\n%s\n%s", a, b)
		}
	}
	if after := state(); after != before {
		t.Errorf("the repository changed:\nbefore %q\nafter  %q", before, after)
	}
	if _, err := os.Stat(filepath.Join(dir, ".rune")); err == nil {
		t.Error("a preview wrote .rune")
	}
}

// Quickstart scenario 3: what cannot be judged runs, and says why.
func TestAffectedUncertainty(t *testing.T) {
	t.Run("no inputs", func(t *testing.T) {
		dir, env := affectedRepo(t)
		writeFile(t, filepath.Join(dir, "Runefile"), strings.Replace(affectedRunefile, "[cache(inputs = [\"api/**\"])]\n", "", 1))
		rcptGit(t, dir, "commit", "-qam", "no inputs")
		r, _ := affectedPreview(t, dir, env, "api-test")
		if got := affectedVerdicts(r); !slices.Equal(got, []string{"run api-test no-inputs"}) {
			t.Errorf("%v", got)
		}
	})
	t.Run("the Runefile changed", func(t *testing.T) {
		dir, env := affectedRepo(t)
		writeFile(t, filepath.Join(dir, "Runefile"), affectedRunefile+"# note\n")
		r, _ := affectedPreview(t, dir, env, "test")
		if r.Fallback == nil || r.Fallback.Code != affected.CodeRunefile || r.Ran != 2 {
			t.Errorf("fallback %+v, ran %d", r.Fallback, r.Ran)
		}
	})
	t.Run("an unknown base", func(t *testing.T) {
		dir, env := affectedRepo(t)
		r, _ := affectedPreview(t, dir, env, "--base", "nope", "test")
		if r.Fallback == nil || r.Fallback.Code != affected.CodeBaseUnresolved || r.Ran != 2 {
			t.Errorf("fallback %+v, ran %d", r.Fallback, r.Ran)
		}
	})
	t.Run("no repository", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "Runefile"), affectedRunefile)
		r, _ := affectedPreview(t, dir, nil, "test")
		if r.Fallback == nil || r.Fallback.Code != affected.CodeNoRepository || r.Ran != 2 {
			t.Errorf("fallback %+v, ran %d", r.Fallback, r.Ran)
		}
	})
	t.Run("an ignored input", func(t *testing.T) {
		dir, env := affectedRepo(t)
		writeFile(t, filepath.Join(dir, ".gitignore"), "web/gen.js\n")
		rcptGit(t, dir, "add", ".gitignore")
		rcptGit(t, dir, "commit", "-qm", "ignore")
		writeFile(t, filepath.Join(dir, "web/gen.js"), "x\n")
		r, _ := affectedPreview(t, dir, env, "web-test")
		if got := affectedVerdicts(r); !slices.Equal(got, []string{"run web-test ignored-input"}) || r.Decisions[0].Reasons[0].Detail != "web/gen.js" {
			t.Errorf("%v %+v", got, r.Decisions)
		}
	})
	t.Run("a shallow clone", func(t *testing.T) {
		// Both tips are fetched, the commit they share is not.
		dir, _ := affectedRepo(t)
		rcptGit(t, dir, "branch", "-M", "main")
		rcptGit(t, dir, "switch", "-qc", "feature")
		rcptGit(t, dir, "commit", "-q", "--allow-empty", "-m", "feature")
		rcptGit(t, dir, "switch", "-q", "main")
		rcptGit(t, dir, "commit", "-q", "--allow-empty", "-m", "main")
		clone := filepath.Join(t.TempDir(), "clone")
		out, err := exec.Command("git", "clone", "-q", "--depth=1", "--no-single-branch", "--branch", "feature", "file://"+dir, clone).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		env := []string{"XDG_STATE_HOME=" + t.TempDir()}
		r, _ := affectedPreview(t, clone, env, "--base", "origin/main", "test")
		if r.Fallback == nil || r.Fallback.Code != affected.CodeShallow || r.Ran != 2 {
			t.Errorf("fallback %+v, ran %d", r.Fallback, r.Ran)
		}
		r, _ = affectedPreview(t, clone, env, "--base", "HEAD~1", "test")
		if r.Fallback == nil || r.Fallback.Code != affected.CodeBaseUnresolved || r.Ran != 2 {
			t.Errorf("a base beyond the history: %+v, ran %d", r.Fallback, r.Ran)
		}
	})
}

// Quickstart scenario 4: a branch's own commits, both sides of a rename, an
// odd path, and not what the base did after the branch left it.
func TestAffectedBranch(t *testing.T) {
	dir, env := affectedRepo(t)
	rcptGit(t, dir, "branch", "-M", "main")
	rcptGit(t, dir, "switch", "-qc", "feature")
	rcptGit(t, dir, "mv", "web/app.js", "web/main.js")
	writeFile(t, filepath.Join(dir, "api", "a b.go"), "x")
	rcptGit(t, dir, "add", "-A")
	rcptGit(t, dir, "commit", "-qm", "rename")
	rcptGit(t, dir, "switch", "-q", "main")
	writeFile(t, filepath.Join(dir, "api", "api.go"), "y\n")
	rcptGit(t, dir, "commit", "-qam", "main moves")
	rcptGit(t, dir, "switch", "-q", "feature")

	r, _ := affectedPreview(t, dir, env, "--base", "main", "web-test", "api-test")
	changes := map[string]string{}
	for _, c := range r.Changes {
		changes[c.Path] = c.Kind + " " + strings.Join(c.Origins, ",")
	}
	want := map[string]string{
		"web/app.js":  "deleted commit",
		"web/main.js": "added commit",
		"api/a b.go":  "added commit",
	}
	for path, kind := range want {
		if changes[path] != kind {
			t.Errorf("%s: %q, want %q (changes %v)", path, changes[path], kind, changes)
		}
	}
	if _, ok := changes["api/api.go"]; ok {
		t.Error("a change the base made after the branch left it was counted")
	}
	if r.Baseline.Kind != affected.BaselineMergeBase || r.Baseline.Rev != "main" {
		t.Errorf("baseline %+v", r.Baseline)
	}
	res := run(t, dir, env, "affected", "--dry-run", "--base", "main", "web-test", "api-test")
	if !strings.Contains(res.stdout, `"api/a b.go"`) {
		t.Errorf("the odd path is not quoted:\n%s", res.stdout)
	}
}

// goExampleFiles reads docs/examples/affected-go: its Runefile and the
// other files.
func goExampleFiles(t *testing.T) (runefile string, files map[string]string) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	root, err := moduleRoot()
	if err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "docs", "examples", "affected-go")
	files = map[string]string{}
	err = filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		rel, _ := filepath.Rel(src, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	runefile = files["Runefile"]
	delete(files, "Runefile")
	return runefile, files
}

// goExample is a repository holding docs/examples/affected-go, committed.
func goExample(t *testing.T) (dir string, env []string) {
	t.Helper()
	runefile, files := goExampleFiles(t)
	return rcptProject(t, runefile, files)
}

// Quickstart scenarios 5 and 6, SC-005: T__affected with dryRun gives the
// report the command gives, on a task-level selection, a fallback and Go
// packages; then a call runs what it selected.
func TestAffectedMCPAgrees(t *testing.T) {
	cases := []struct {
		name    string
		project func(t *testing.T) (string, []string)
		change  func(t *testing.T, dir string)
		check   func(t *testing.T, r affected.Report)
		output  string
	}{
		{
			name:    "tasks",
			project: affectedRepo,
			change:  func(t *testing.T, dir string) { writeFile(t, filepath.Join(dir, "web/app.js"), "console.log(2)\n") },
			check: func(t *testing.T, r affected.Report) {
				if r.Ran != 1 || r.Of != 2 || r.Unit != "tasks" {
					t.Errorf("ran %d of %d %s", r.Ran, r.Of, r.Unit)
				}
			},
			output: "test: ran 1 of 2 tasks (changes since HEAD)\nweb\n",
		},
		{
			name:    "a changed Runefile",
			project: affectedRepo,
			change: func(t *testing.T, dir string) {
				writeFile(t, filepath.Join(dir, "Runefile"), affectedRunefile+"# note\n")
			},
			check: func(t *testing.T, r affected.Report) {
				if r.Fallback == nil || r.Fallback.Code != affected.CodeRunefile || r.Ran != 2 {
					t.Errorf("fallback %+v, ran %d", r.Fallback, r.Ran)
				}
			},
			output: "test: ran every task: Runefile changed\nweb\napi\n",
		},
		{
			name:    "Go packages",
			project: goExample,
			change: func(t *testing.T, dir string) {
				data, err := os.ReadFile(filepath.Join(dir, "a", "a.go"))
				if err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(dir, "a", "a.go"), string(data)+"// x\n")
			},
			check: func(t *testing.T, r affected.Report) {
				var args []string
				for _, p := range r.Decisions[0].Packages.Selected {
					args = append(args, p.Arg)
				}
				if r.Ran != 3 || r.Of != 4 || r.Unit != "packages" || !slices.Equal(args, []string{"./a", "./b", "./c"}) {
					t.Errorf("ran %d of %d %s: %v", r.Ran, r.Of, r.Unit, args)
				}
			},
			output: "test: ran 3 of 4 packages (changes since HEAD)\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, env := c.project(t)
			c.change(t, dir)
			cli, _ := affectedPreview(t, dir, env, "test")
			c.check(t, cli)

			cs, stderr := approvalSession(t, "stdio", dir, nil, env, nil)
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "test__affected", Arguments: map[string]any{"dryRun": true}})
			if err != nil || res.IsError {
				t.Fatalf("%v %+v\n%s", err, res, stderr.String())
			}
			var structured struct {
				Affected affected.Report `json:"affected"`
			}
			raw, _ := json.Marshal(res.StructuredContent)
			if err := json.Unmarshal(raw, &structured); err != nil {
				t.Fatal(err)
			}
			tool := structured.Affected
			tool.SelectionMs = cli.SelectionMs
			a, _ := json.Marshal(cli)
			b, _ := json.Marshal(tool)
			if !bytes.Equal(a, b) {
				t.Errorf("the tool and the command disagree:\ncommand %s\ntool    %s", a, b)
			}

			text, isError := callText(t, cs, "test__affected", nil)
			if isError || !strings.HasPrefix(text, c.output) {
				t.Errorf("run: %v %q, want it to start %q", isError, text, c.output)
			}
		})
	}
}
