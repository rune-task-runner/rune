package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"

	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/mask"
	"github.com/rune-task-runner/rune/internal/secrets"
)

// The [secret] attributes of a task (spec 067): who may use them, and the
// credentials of one run.

// secretAllowance is what the operator of a server allows agents' calls to
// use. A nil one allows nothing.
type secretAllowance struct {
	refs map[string]bool // TASK=REFERENCE
	// changed says that this load is not the one the operator started the
	// server with, so refs no longer hold.
	changed bool
}

// usesSecrets reports whether one of the tasks has a [secret].
func usesSecrets(tasks []*ast.Task) bool {
	return slices.ContainsFunc(tasks, func(t *ast.Task) bool { return len(t.Secrets()) > 0 })
}

// secretSet is the mask set of a run that can reach the given tasks: set,
// or a copy that takes the values the run fetches. No two runs share a copy.
func secretSet(set *mask.Set, reached []*ast.Task) *mask.Set {
	if usesSecrets(reached) {
		return set.Growing()
	}
	return set
}

// preflightSecrets refuses an agent's run of root that can reach a [secret]
// the operator did not allow. It fetches nothing and runs nothing.
func (e *engine) preflightSecrets(root *ast.Task) error {
	if !e.agent {
		return nil
	}
	for _, t := range reachTasks(e.tasks, root, e.Available) {
		if err := e.secretDenial(root, t); err != nil {
			return err
		}
	}
	return nil
}

// secretDenial is why an agent's run of called may not run t, or nil.
func (e *engine) secretDenial(called, t *ast.Task) error {
	if !e.agent {
		return nil
	}
	for _, s := range t.Secrets() {
		uses := "it uses the secret " + s.From
		if called != t {
			uses = fmt.Sprintf("it runs %q, which uses the secret %s", t.Name, s.From)
		}
		grant := t.Name + "=" + s.From
		switch a := e.secretsAllowed; {
		case a == nil:
			return errorf("task %q was not run: %s, and only the operator of a server can allow one", called.Name, uses)
		case a.changed:
			return errorf("task %q was not run: %s, and the Runefile or its settings changed after the server started, so its secrets are not allowed any more; the operator can check the change and restart the server", called.Name, uses)
		case !a.refs[grant]:
			return errorf("task %q was not run: %s, which the operator has not allowed; they can start the server with --allow-secret %s", called.Name, uses, shellWord(grant, runtime.GOOS))
		}
	}
	return nil
}

// taskSecrets are the credentials of one run of one task. A nil one is a
// task without [secret].
type taskSecrets struct {
	e     *engine
	specs []ast.SecretSpec
	creds *secrets.Credentials
}

// secretsOf prepares the credentials of a run of task. Nothing is fetched
// until fetch.
func (e *engine) secretsOf(task *ast.Task) *taskSecrets {
	specs := task.Secrets()
	if len(specs) == 0 {
		return nil
	}
	return &taskSecrets{e: e, specs: specs}
}

// fetch gets the credentials, once, and has every value masked before it
// returns. An error means that nothing of the task may run.
func (s *taskSecrets) fetch() error {
	if s == nil || s.creds != nil {
		return nil
	}
	e := s.e
	if e.secrets == nil {
		// Every way to run a task makes this set when it can reach a
		// [secret]. Without it a value could be printed.
		return &bodyNotRunError{err: errors.New("this run cannot mask the values of [secret]")}
	}
	bindings := make([]secrets.Binding, len(s.specs))
	for i, spec := range s.specs {
		ref, err := secrets.Parse(spec.From)
		if err != nil {
			return &bodyNotRunError{err: fmt.Errorf("from %q %w", spec.From, err)}
		}
		bindings[i] = secrets.Binding{Name: spec.Name, Ref: ref}
	}
	f := &secrets.Fetcher{Env: os.Environ(), Project: e.root, Warn: e.Warnf, Run: runProvider}
	creds, err := f.Fetch(e.ctx, bindings)
	if err != nil {
		return &bodyNotRunError{err: err}
	}
	e.secrets.Add(creds.Values...)
	s.creds = creds
	return nil
}

// runProvider is runTree for a provider's program, which gets no terminal.
func runProvider(ctx context.Context, cmd *exec.Cmd) error {
	return runInTree(ctx, cmd, ownSession(cmd))
}

// fetchSecrets is fetch for the run of task, reporting a failure the way
// the task's other gates do.
func (e *engine) fetchSecrets(task *ast.Task, s *taskSecrets) error {
	err := s.fetch()
	if err == nil || e.ctx.Err() != nil {
		return err
	}
	// Printed here, so that an agent's call, which prints no run error,
	// says it too.
	printErrorBanner(e.opts, e.theme, fmt.Sprintf("task %q was not run: %v", task.Name, err))
	return &TaskFailure{Err: err, Silent: true}
}

// environ is env with the credentials in it. A nil env is the process
// environment, as it is to the executors.
func (s *taskSecrets) environ(env []string) []string {
	if s == nil {
		return env
	}
	if env == nil {
		env = os.Environ()
	}
	return s.creds.Environ(env)
}

// release gives the credentials back.
func (s *taskSecrets) release() {
	if s != nil {
		s.creds.Release(s.e.ctx)
	}
}

// parseSecretAllowances reads the --allow-secret values. Each has to be a
// reference that its task declares, so that a mistake in one is not found
// out by a refused call.
func parseSecretAllowances(values []string, tasks map[string]*ast.Task) (map[string]bool, error) {
	refs := make(map[string]bool, len(values))
	for _, v := range values {
		name, from, found := strings.Cut(v, "=")
		if !found {
			return nil, usagef("--allow-secret: %q is not TASK=REFERENCE, such as deploy=aws-sso:prod-deployer", v)
		}
		if err := checkTaskNames("--allow-secret", []string{name}, tasks); err != nil {
			return nil, err
		}
		if _, err := secrets.Parse(from); err != nil {
			return nil, usagef("--allow-secret: %q %v", from, err)
		}
		if !slices.ContainsFunc(tasks[name].Secrets(), func(s ast.SecretSpec) bool { return s.From == from }) {
			return nil, usagef("--allow-secret: task %q has no [secret] from %q", name, from)
		}
		refs[v] = true
	}
	return refs, nil
}
