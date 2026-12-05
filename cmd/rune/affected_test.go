package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/rune-task-runner/rune/internal/cli"
)

// Spec 065 FR-001: `affected` is a built-in command with its flags.
func TestAffectedCommandIsRegistered(t *testing.T) {
	root, _ := commandTree(t, &cli.Options{})
	if !slices.Contains(subcommandNames(root), "affected") {
		t.Fatalf("subcommands: %v", subcommandNames(root))
	}
	cmd, _, err := root.Find([]string{"affected"})
	if err != nil || cmd.Name() != "affected" {
		t.Fatalf("no affected command: %v", err)
	}
	for _, name := range []string{"base", "dry-run", "json", "file", "yes", "quiet", "reuse-key", "reuse-max-age"} {
		if cmd.Flags().Lookup(name) == nil {
			t.Errorf("affected has no --%s", name)
		}
	}
	if !strings.Contains(cmd.Long, "'rune -- affected'") {
		t.Errorf("the help does not say how to run a task named affected:\n%s", cmd.Long)
	}
}

func TestAffectedUsageErrors(t *testing.T) {
	dir := ciDir(t, "x:\n    @true\n")
	var usage *cli.UsageError
	for name, args := range map[string][]string{
		"no task":                {"affected"},
		"an empty base":          {"affected", "--base=", "x"},
		"--json without dry run": {"affected", "--json", "x"},
		"an empty file":          {"affected", "--file=", "x"},
	} {
		if _, _, err := execCI(t, dir, args...); !errors.As(err, &usage) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, _, err := execCI(t, dir, "affected", "nope"); !errors.As(err, &usage) {
		t.Errorf("an unknown task: %v", err)
	}
}

// FR-002: the command hides a task of its name; rune -- affected runs it.
func TestAffectedTaskOfTheSameName(t *testing.T) {
	dir := ciDir(t, "affected:\n    @touch ran\n")
	_, stderr, err := execCI(t, dir, "affected")
	if !strings.Contains(stderr, `note: "affected" is also a task of this Runefile; run it with: rune -- affected`) || err == nil {
		t.Errorf("err %v\n%s", err, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Fatal("rune affected ran the task named affected")
	}
	if _, stderr, err := execCI(t, dir, "--", "affected"); err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err != nil {
		t.Errorf("rune -- affected did not run the task: %v", err)
	}
}

// Outside a repository the change cannot be read, so every task runs; a
// dry run says so on standard output and runs nothing.
func TestAffectedOutsideRepository(t *testing.T) {
	dir := ciDir(t, "x:\n    @touch ran\n")
	stdout, stderr, err := execCI(t, dir, "affected", "--dry-run", "x")
	if err != nil || !strings.Contains(stdout, "every task runs") || !strings.HasSuffix(stdout, "affected: would run 1 of 1 tasks\n") || stderr != "" {
		t.Fatalf("err %v\nstdout %s\nstderr %s", err, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Fatal("a dry run ran the task")
	}
	if _, stderr, err := execCI(t, dir, "affected", "--quiet", "x"); err != nil || !strings.Contains(stderr, "affected: ran 1 of 1 tasks") {
		t.Fatalf("err %v\n%s", err, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err != nil {
		t.Errorf("the task did not run: %v", err)
	}
}
