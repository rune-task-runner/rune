package secrets

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rune-task-runner/rune/internal/mask"
	"github.com/rune-task-runner/rune/internal/sandbox"
)

const (
	fetchTimeout = 30 * time.Second
	leaseTimeout = 10 * time.Second
	// minLeft is how long a credential that cannot be renewed has to last.
	minLeft = time.Minute
	// maxValue is below what Linux takes for one variable, 128 KiB.
	maxValue = 64 << 10
	// maxOutput bounds what is kept of a program's output.
	maxOutput = 1 << 20
)

// Binding is one variable and the reference its value comes from.
type Binding struct {
	Name string
	Ref  Ref
}

// Fetcher runs the providers' programs.
type Fetcher struct {
	// Env is the environment Rune was started with, never one a Runefile or
	// a dotenv file had a part in: such a file could send the user's session
	// to another server.
	Env []string
	// Project is the directory no program may be taken from: a task or an
	// agent could have written it there.
	Project string
	// Warn reports a lease that could not be renewed or revoked, and a
	// credential that ended too early.
	Warn func(format string, args ...any)
	// Run runs one program. Nil means (*exec.Cmd).Run.
	Run func(context.Context, *exec.Cmd) error
}

// Credentials are the fetched secrets of one run of one task.
type Credentials struct {
	Env    []string // NAME=value, for the body
	Values []string // what has to be masked

	f      *Fetcher
	aws    bool // Env has an AWS identity, and the body gets no other
	leases []*lease
	stop   func() // ends the renewals
	used   bool   // Fetch gave the credentials to its caller
}

// Fetch gets every secret, or none: on an error it has given back the leases
// it took. References to one Vault path share one read, so that a generated
// user name and its password belong together. The caller masks Values before
// it uses anything, and calls Release when the task has ended.
func (f *Fetcher) Fetch(ctx context.Context, bindings []Binding) (*Credentials, error) {
	c := &Credentials{f: f}
	keep := c.keeper(ctx)
	answers := map[Ref]answer{}
	refuse := func(b Binding, err error) error {
		c.Release(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("secret %s (%s): %w", b.Name, b.Ref, err)
	}
	for _, b := range bindings {
		if err := c.add(ctx, b, answers, keep); err != nil {
			return nil, refuse(b, err)
		}
	}
	// Again: the later reads took their time.
	for _, b := range bindings {
		if err := answers[b.Ref.source()].lease.check(); err != nil {
			return nil, refuse(b, err)
		}
	}
	// The last read can have ended well just as the run was cancelled.
	if err := ctx.Err(); err != nil {
		c.Release(ctx)
		return nil, err
	}
	c.used = true
	return c, nil
}

func (c *Credentials) add(ctx context.Context, b Binding, answers map[Ref]answer, keep func(*lease)) error {
	source := b.Ref.source()
	a, ok := answers[source]
	if !ok {
		var err error
		if a, err = c.f.read(ctx, source); err != nil {
			return err
		}
		answers[source] = a
		if a.lease != nil {
			c.leases = append(c.leases, a.lease)
			if err := a.lease.check(); err != nil {
				return err
			}
			keep(a.lease)
		}
	}
	if b.Ref.Provider == ProviderAWS {
		values := []string{a.aws.AccessKeyID, a.aws.SecretAccessKey}
		if a.aws.SessionToken != "" {
			values = append(values, a.aws.SessionToken)
		}
		for _, v := range values {
			if err := checkValue(v); err != nil {
				return err
			}
		}
		c.Env = append(c.Env, a.aws.env()...)
		c.aws = true
		c.Values = append(c.Values, values...)
		return nil
	}
	value := a.value
	if b.Ref.Provider == ProviderVault {
		var err error
		if value, err = a.field(b.Ref.Field); err != nil {
			return err
		}
	}
	if err := checkValue(value); err != nil {
		return err
	}
	c.Env = append(c.Env, b.Name+"="+value)
	c.Values = append(c.Values, value)
	return nil
}

// checkValue refuses a value that a body could not get, or that could be
// printed without being masked.
func checkValue(v string) error {
	switch {
	case v == "":
		return errors.New("the value is empty")
	case strings.ContainsRune(v, 0):
		return errors.New("the value contains a zero byte")
	case len(v) > maxValue:
		return errors.New("the value is too long for a variable")
	case len(mask.Lines(v)) == 0:
		return errors.New("the value is too short to be masked")
	}
	return nil
}

// Environ returns env with the credentials in it. It does not change env.
func (c *Credentials) Environ(env []string) []string {
	if c == nil {
		return env
	}
	return append(without(env, func(name string) bool {
		return (c.aws && IsAWSVariable(name)) || slices.ContainsFunc(c.Env, func(pair string) bool {
			set, _, _ := strings.Cut(pair, "=")
			return SameName(set, name)
		})
	}), c.Env...)
}

// without is a copy of env that lacks the variables drop names.
func without(env []string, drop func(name string) bool) []string {
	return slices.DeleteFunc(slices.Clone(env), func(pair string) bool {
		name, _, _ := strings.Cut(pair, "=")
		return drop(name)
	})
}

// run runs the program of ref and returns what it printed. It has no input
// and no terminal, so it cannot start a sign-in, and runs outside the
// project, whose files could choose another version of it.
func (f *Fetcher) run(ctx context.Context, limit time.Duration, ref Ref, args ...string) ([]byte, error) {
	name, _ := ref.program()
	path, err := exec.LookPath(name)
	if err != nil {
		return nil, fmt.Errorf("the %s program was not found on the PATH", name)
	}
	if path, err = filepath.Abs(path); err != nil || f.inProject(path) || f.inProject(filepath.Dir(path)) {
		return nil, fmt.Errorf("%s was found inside the project, where a task could have put it", name)
	}
	limited, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	cmd := exec.CommandContext(limited, path, args...)
	cmd.Env = f.Env
	if ref.Provider == ProviderAWS {
		// For a profile without credentials aws would answer with the role of
		// the machine it runs on.
		const noMachineRole = "AWS_EC2_METADATA_DISABLED"
		cmd.Env = append(without(cmd.Env, func(name string) bool {
			return SameName(name, noMachineRole) || IsAWSVariable(name)
		}), noMachineRole+"=true")
	}
	cmd.Env = f.outsidePath(cmd.Env)
	// Without a home outside the project it is the program's own directory,
	// which was found to be. An empty Dir would be Rune's, often the project.
	cmd.Dir = filepath.Dir(path)
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) && !f.inProject(home) {
		cmd.Dir = home
	}
	var stdout, stderr capped
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if f.Run != nil {
		err = f.Run(limited, cmd)
	} else {
		err = cmd.Run()
	}
	switch {
	case err == nil:
		// Also when ctx has just ended: the answer can hold a lease, which
		// only the caller can give back.
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case limited.Err() != nil:
		return nil, fmt.Errorf("%s did not answer within %s", name, limit)
	default:
		var exit *exec.ExitError
		if !errors.As(err, &exit) {
			return nil, fmt.Errorf("%s could not be started", name)
		}
		return nil, explain(ref, stderr.buf.String(), exit.ExitCode())
	}
	return stdout.buf.Bytes(), nil
}

// codeVariables name where a provider's program finds its interpreter, its
// helpers and, as gcloud is written in Python, its modules.
var codeVariables = []string{"PATH", "PYTHONPATH", pythonVariable}

const pythonVariable = "CLOUDSDK_PYTHON"

// outsidePath is env whose codeVariables name nothing in the project, which
// a task could have written as well as the program. A relative directory is
// dropped too: it would mean another one where the program runs.
func (f *Fetcher) outsidePath(env []string) []string {
	env = slices.Clone(env)
	for i, pair := range env {
		name, value, _ := strings.Cut(pair, "=")
		if slices.ContainsFunc(codeVariables, func(n string) bool { return SameName(n, name) }) {
			dirs := slices.DeleteFunc(filepath.SplitList(value), func(dir string) bool {
				if SameName(name, pythonVariable) && dir == filepath.Base(dir) && dir != "." && dir != ".." {
					return false // a command, which is looked for on the PATH
				}
				return !filepath.IsAbs(dir) || f.inProject(dir)
			})
			env[i] = name + "=" + strings.Join(dirs, string(filepath.ListSeparator))
		}
	}
	return env
}

// inProject reports whether path, or anything a link there leads through or
// to, lies in the project, where a task could change it.
func (f *Fetcher) inProject(path string) bool {
	if f.Project == "" {
		return false
	}
	project := sandbox.Resolve(f.Project)
	if sandbox.Within(f.Project, path) || sandbox.Within(project, sandbox.Resolve(path)) {
		return true
	}
	// As many links as Linux follows.
	for range 40 {
		dir := sandbox.Resolve(filepath.Dir(path))
		if sandbox.Within(project, filepath.Join(dir, filepath.Base(path))) {
			return true
		}
		next, err := os.Readlink(path)
		if err != nil {
			return false
		}
		if !filepath.IsAbs(next) {
			next = filepath.Join(dir, next)
		}
		path = next
	}
	return true
}

// capped keeps the first maxOutput bytes written to it. The buffer is not
// embedded: io.Copy would find its ReadFrom, which has no cap.
type capped struct{ buf bytes.Buffer }

func (c *capped) Write(p []byte) (int, error) {
	c.buf.Write(p[:min(len(p), maxOutput-c.buf.Len())])
	return len(p), nil
}
