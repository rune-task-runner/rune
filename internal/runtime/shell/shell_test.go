package shell

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"mvdan.cc/sh/v3/expand"
)

// helperVar makes the test binary print the value of the variable it names
// and exit 4, so that the tests start a program on every platform.
const helperVar = "RUNE_SHELL_TEST_PRINT"

func TestMain(m *testing.M) {
	if name, ok := os.LookupEnv(helperVar); ok {
		value, set := os.LookupEnv(name)
		fmt.Print(name + "=" + value)
		if !set {
			fmt.Print("(unset)")
		}
		os.Exit(4)
	}
	os.Exit(m.Run())
}

func runLine(t *testing.T, ctx context.Context, text string, run func(context.Context, *exec.Cmd) error) (stdout, stderr string, err error) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	err = Run(ctx, "t", []Line{{Text: strings.ReplaceAll(text, "HELPER", "'"+exe+"'"), NoEcho: true}}, Options{
		Stdout: &out, Stderr: &errb, Env: append(os.Environ(), "OUTER=1"), Run: run,
	})
	return out.String(), errb.String(), err
}

// Spec 066 research R5: with Options.Run a program sees what it sees without
// it: its arguments, its environment and its exit status.
func TestRunOption(t *testing.T) {
	cases := []struct {
		name, line, want string
	}{
		{"the environment", helperVar + "=OUTER HELPER", "OUTER=1"},
		{"exported", "export INNER=2; " + helperVar + "=INNER HELPER", "INNER=2"},
		{"not exported", "INNER=2; " + helperVar + "=INNER HELPER", "INNER=(unset)"},
		{"unset", "unset OUTER; " + helperVar + "=OUTER HELPER", "OUTER=(unset)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ran := 0
			run := func(_ context.Context, cmd *exec.Cmd) error {
				ran++
				return cmd.Run()
			}
			for name, f := range map[string]func(context.Context, *exec.Cmd) error{"default": nil, "run": run} {
				stdout, _, err := runLine(t, t.Context(), c.line, f)
				var ee *ExecError
				if stdout != c.want || !errors.As(err, &ee) || ee.Code != 4 {
					t.Errorf("%s: stdout %q, err %v; want %q and exit 4", name, stdout, err, c.want)
				}
			}
			if ran != 1 {
				t.Errorf("Run was called %d times", ran)
			}
		})
	}
}

func TestRunOptionErrors(t *testing.T) {
	never := func(context.Context, *exec.Cmd) error {
		t.Error("a program that is not there was started")
		return nil
	}
	_, stderr, err := runLine(t, t.Context(), "no-such-program-xyz", never)
	var ee *ExecError
	if !errors.As(err, &ee) || ee.Code != 127 || !strings.Contains(stderr, "no-such-program-xyz") {
		t.Errorf("not found: %v, stderr %q", err, stderr)
	}

	_, stderr, err = runLine(t, t.Context(), "HELPER", func(context.Context, *exec.Cmd) error {
		return &exec.Error{Name: "helper", Err: errors.New("no start")}
	})
	if !errors.As(err, &ee) || ee.Code != 127 || !strings.Contains(stderr, "no start") {
		t.Errorf("no start: %v, stderr %q", err, stderr)
	}

	broken := errors.New("broken pipe")
	if _, _, err = runLine(t, t.Context(), "HELPER", func(context.Context, *exec.Cmd) error { return broken }); !errors.Is(err, broken) {
		t.Errorf("another error = %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	_, _, err = runLine(t, ctx, "HELPER", func(context.Context, *exec.Cmd) error {
		cancel()
		return errors.New("killed")
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled = %v", err)
	}
}

func TestExported(t *testing.T) {
	env := expand.FuncEnviron(func(string) string { return "" })
	if got := exported(env); len(got) != 0 {
		t.Errorf("empty = %v", got)
	}
	got := exported(expand.ListEnviron("B=2", "A=1", "B=3"))
	slices.Sort(got)
	if !slices.Equal(got, []string{"A=1", "B=3"}) {
		t.Errorf("exported = %v", got)
	}
}
