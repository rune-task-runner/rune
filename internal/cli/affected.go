package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rune-task-runner/rune/internal/affected"
	"github.com/rune-task-runner/rune/internal/ast"
	"github.com/rune-task-runner/rune/internal/cache"
	"github.com/rune-task-runner/rune/internal/config"
	"github.com/rune-task-runner/rune/internal/eval"
	"github.com/rune-task-runner/rune/internal/receipt"
	"github.com/rune-task-runner/rune/internal/runtime/scheduler"
	"github.com/rune-task-runner/rune/internal/runtime/shell"
	"github.com/rune-task-runner/rune/internal/sandbox"
)

// AffectedFlags are the flags of `rune affected` (spec 065).
type AffectedFlags struct {
	Base   string // also count what was committed since Base and HEAD diverged
	DryRun bool   // select and report, run nothing
	JSON   bool   // with DryRun: the report as one JSON document
}

// maxIgnoredNamed is how many ignored input files a reason names.
const maxIgnoredNamed = 3

// Affected runs `rune affected`: the named tasks a change reaches, each as
// `rune TASK` runs it (spec 065).
func Affected(opts Options, flags AffectedFlags, args []string) error {
	// First, so that `rune affected` typed to run a task named affected
	// says how.
	commandTaskNote(opts, "affected")
	if flags.JSON && !flags.DryRun {
		return usagef("--json needs --dry-run: the run's own output goes to standard output")
	}
	runefile, err := config.Resolve(opts.File, opts.Cwd)
	if err != nil {
		return &UsageError{Err: err}
	}
	opts.affected = &flags
	return execute(opts, runefile, args)
}

// selection is what a selection made: the report, the invocations to run
// in order, and what each one's receipt records.
type selection struct {
	report affected.Report
	invs   []scheduler.Invocation
	// records holds, by memo key, the selection a run's receipt records.
	records map[string]*receipt.Selection
}

// runAffected selects among the named invocations and prints the report:
// to standard output for a preview, which is then done, else to standard
// error before the selected ones run. It returns what to run.
func (e *engine) runAffected(invs []scheduler.Invocation, flags AffectedFlags) ([]scheduler.Invocation, error) {
	sel, err := e.selectAffected(invs, flags.Base, flags.DryRun, e.loadedFiles())
	if err != nil {
		return nil, err
	}
	switch {
	case flags.JSON:
		b, err := sel.report.JSON()
		if err != nil {
			return nil, err
		}
		_, err = e.opts.Stdout.Write(b)
		return nil, err
	case flags.DryRun:
		sel.report.Text(e.opts.Stdout, e.opts.themeStdout())
		return nil, nil
	}
	sel.report.Text(e.opts.Stderr, e.theme)
	e.selected = sel.records
	return sel.invs, nil
}

// loadedFiles are the files of this load: the Runefile, its imports and
// modules, those it looked for and did not find, and the dotenv file.
func (e *engine) loadedFiles() []string {
	files := slices.Concat(e.loaded, e.missing)
	if e.settings.Dotenv != "" {
		path := e.settings.Dotenv
		if !filepath.IsAbs(path) {
			path = filepath.Join(e.root, path)
		}
		files = append(files, path)
	}
	return files
}

// selectAffected decides which of invs, or of the members of the groups
// among them, the change since HEAD, or since base, reaches (spec 065 R8 to
// R12). files are the files of the load.
func (e *engine) selectAffected(invs []scheduler.Invocation, base string, dryRun bool, files []string) (selection, error) {
	start := time.Now()
	ctx := e.ctx
	repo, prefix, fb := affected.Open(ctx, e.root)
	cs := affected.ChangeSet{Baseline: affected.Baseline{Kind: affected.BaselineHead}, Fallback: fb}
	if base != "" {
		cs.Baseline = affected.Baseline{Kind: affected.BaselineMergeBase, Rev: base}
	}
	if fb == nil {
		cs = affected.Read(ctx, repo, prefix, base)
	}

	cands, err := e.affectedCandidates(invs)
	if err != nil {
		return selection{}, err
	}
	nodes := map[string]affected.Node{}
	candidates := make([]affected.Candidate, len(cands))
	for i, c := range cands {
		closure, err := e.affectedClosure(c.inv, nodes)
		if err != nil {
			return selection{}, err
		}
		candidates[i] = affected.Candidate{Task: c.inv.Task.Name, Args: e.reportArgs(c.inv), Group: c.group, Closure: closure}
	}
	if cs.Fallback == nil {
		if err := e.markIgnoredInputs(ctx, repo, prefix, nodes); err != nil {
			cs.Fallback = &affected.Reason{Code: affected.CodeGitFailed, Detail: err.Error()}
		}
	}

	runefiles := make([]string, 0, len(files))
	for _, f := range files {
		if rel, err := filepath.Rel(e.root, f); err == nil {
			runefiles = append(runefiles, filepath.ToSlash(rel))
		}
	}
	decisions := affected.Select(cs, runefiles, candidates, nodes)
	e.narrowGo(ctx, cs, cands, decisions)

	sel := selection{records: map[string]*receipt.Selection{}}
	reportBase := receipt.SelectionBase{Kind: cs.Baseline.Kind, Rev: cs.Baseline.Rev, Commit: cs.Baseline.Commit}
	for i, d := range decisions {
		if !d.Run {
			continue
		}
		inv := cands[i].inv
		codes := make([]string, 0, len(d.Reasons))
		for _, r := range d.Reasons {
			if !slices.Contains(codes, r.Code) {
				codes = append(codes, r.Code)
			}
		}
		record := &receipt.Selection{Base: reportBase, Reasons: codes}
		if p := d.Packages; p != nil && !p.Whole {
			record.Scope = p.Scope
			for _, pkg := range p.Selected {
				record.Packages = append(record.Packages, pkg.Arg)
			}
		}
		sel.invs = append(sel.invs, inv)
		sel.records[receiptKey(inv.Task, inv.Params)] = record
	}
	sel.report = affected.NewReport(cs, runefiles, decisions, dryRun)
	sel.report.SelectionMs = time.Since(start).Milliseconds()
	return sel, nil
}

// candidate is an invocation put up for selection, and the named group it
// came from.
type candidate struct {
	inv   scheduler.Invocation
	group string
}

// affectedCandidates expands the named invocations: a group, a task with
// dependencies and no body, hook, [confirm] or [verify], gives way to its
// dependencies, recursively, with the arguments it passes them. Each
// invocation is a candidate once, at its first place (spec 065 R8).
func (e *engine) affectedCandidates(invs []scheduler.Invocation) ([]candidate, error) {
	var out []candidate
	seen := map[string]bool{}
	var expand func(inv scheduler.Invocation, group string) error
	expand = func(inv scheduler.Invocation, group string) error {
		key := receiptKey(inv.Task, inv.Params)
		if seen[key] {
			return nil
		}
		seen[key] = true
		if !isGroup(inv.Task) {
			out = append(out, candidate{inv: inv, group: group})
			return nil
		}
		if group == "" {
			group = inv.Task.Name
		}
		for _, dep := range inv.Task.Deps {
			target, params, err := e.ResolveDep(inv.Task, inv.Params, dep)
			if err != nil {
				return err
			}
			// The scheduler skips a dependency of another platform.
			if !e.Available(target) {
				continue
			}
			if err := expand(scheduler.Invocation{Task: target, Params: params}, group); err != nil {
				return err
			}
		}
		return nil
	}
	for _, inv := range invs {
		if err := expand(inv, ""); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// isGroup reports whether a task only names other tasks: it has
// dependencies and no body, hook, [confirm] or [verify] (a bodyless
// [confirm] task asks its question at its turn in a run, and a bodyless
// [verify] task checks what its dependencies did).
func isGroup(t *ast.Task) bool {
	return len(t.Deps) > 0 && len(t.Body) == 0 && len(t.PostHooks) == 0 && len(t.FailHooks) == 0 &&
		t.Attr(ast.AttrConfirm) == nil && t.Attr(ast.AttrVerify) == nil
}

// affectedClosure lists the keys of the invocations a run of inv includes,
// inv first: its dependencies and hooks, recursively, as the scheduler
// resolves them. It adds each to nodes, with what it declares it reads.
func (e *engine) affectedClosure(inv scheduler.Invocation, nodes map[string]affected.Node) ([]string, error) {
	var keys []string
	seen := map[string]bool{}
	var walk func(inv scheduler.Invocation) error
	walk = func(inv scheduler.Invocation) error {
		key := receiptKey(inv.Task, inv.Params)
		if seen[key] {
			return nil
		}
		seen[key] = true
		keys = append(keys, key)
		if _, ok := nodes[key]; !ok {
			nodes[key] = affected.Node{Name: inv.Task.Name, Inputs: e.affectedInputs(inv)}
		}
		for _, dep := range inv.Task.Edges() {
			target, params, err := e.ResolveDep(inv.Task, inv.Params, dep)
			if err != nil {
				return err
			}
			if !e.Available(target) {
				continue
			}
			if err := walk(scheduler.Invocation{Task: target, Params: params}); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(inv); err != nil {
		return nil, err
	}
	return keys, nil
}

// affectedInputs evaluates the [cache] inputs of an invocation as the cache
// does, keeping what the cache drops: an input that fails to evaluate, or
// one that cannot match under the project, means the task cannot be judged.
func (e *engine) affectedInputs(inv scheduler.Invocation) affected.Inputs {
	attr := inv.Task.Attr(ast.AttrCache)
	if attr == nil || len(attr.Inputs) == 0 {
		return affected.Inputs{Unknown: &affected.Reason{Code: affected.CodeNoInputs}}
	}
	ev := eval.New(e.scope.WithArgs(inv.Params))
	var in affected.Inputs
	for _, ex := range attr.Inputs {
		v, err := ev.Eval(ex)
		if err != nil {
			return affected.Inputs{Unknown: &affected.Reason{Code: affected.CodeInputsError, Detail: e.maskFunc()(err.Error())}}
		}
		if affected.OutsidePattern(v) && in.Unknown == nil {
			in.Unknown = &affected.Reason{Code: affected.CodeOutsideInput, Detail: e.maskFunc()(v)}
		}
		in.Patterns = append(in.Patterns, v)
	}
	return in
}

// markIgnoredInputs marks each node with an input that matches a file git
// ignores: its changes cannot be seen (spec 065 R7). The project is listed
// once, and git asked once.
func (e *engine) markIgnoredInputs(ctx context.Context, repo *receipt.Repo, prefix string, nodes map[string]affected.Node) error {
	declared := false
	for _, n := range nodes {
		declared = declared || len(n.Inputs.Patterns) > 0
	}
	if !declared {
		return nil
	}
	files, err := cache.ListFiles(e.root)
	if err != nil {
		return err
	}
	// git check-ignore dies on a path inside a submodule, and the outer
	// repository sees a nested one's changes only as the repository's own
	// entry, so their files are left out.
	nested := map[string]bool{}
	inNested := func(f string) bool {
		for dir := path.Dir(f); dir != "."; dir = path.Dir(dir) {
			is, ok := nested[dir]
			if !ok {
				_, err := os.Lstat(filepath.Join(e.root, filepath.FromSlash(dir), ".git"))
				is = err == nil
				nested[dir] = is
			}
			if is {
				return true
			}
		}
		return false
	}
	matched := map[string][]string{}
	var union []string
	inUnion := map[string]bool{}
	for key, n := range nodes {
		if len(n.Inputs.Patterns) == 0 {
			continue
		}
		m := cache.NewMatcher(n.Inputs.Patterns)
		for _, f := range files {
			if _, ok := m.Match(f); ok && !inNested(f) {
				matched[key] = append(matched[key], f)
				if !inUnion[f] {
					inUnion[f] = true
					union = append(union, prefix+f)
				}
			}
		}
	}
	ignored, err := repo.CheckIgnore(ctx, union)
	if err != nil {
		return err
	}
	isIgnored := map[string]bool{}
	for _, p := range ignored {
		isIgnored[strings.TrimPrefix(p, prefix)] = true
	}
	for key, files := range matched {
		var hit []string
		for _, f := range files {
			if isIgnored[f] {
				hit = append(hit, f)
			}
		}
		n := nodes[key]
		if len(hit) == 0 || n.Inputs.Unknown != nil {
			continue
		}
		detail := strings.Join(hit[:min(len(hit), maxIgnoredNamed)], ", ")
		if more := len(hit) - maxIgnoredNamed; more > 0 {
			detail += fmt.Sprintf(" and %d more", more)
		}
		n.Inputs.Unknown = &affected.Reason{Code: affected.CodeIgnoredInput, Detail: e.maskFunc()(detail)}
		nodes[key] = n
	}
	return nil
}

// reportArgs are an invocation's arguments as a report shows them: masked,
// a list for a variadic.
func (e *engine) reportArgs(inv scheduler.Invocation) map[string]any {
	mask := e.maskFunc()
	out := map[string]any{}
	for _, p := range inv.Task.Params {
		if list, ok := inv.Params.Lists[p.Name]; ok {
			masked := make([]string, len(list))
			for i, v := range list {
				masked[i] = mask(v)
			}
			out[p.Name] = masked
			continue
		}
		if v, ok := inv.Params.Values[p.Name]; ok {
			out[p.Name] = mask(v)
		}
	}
	return out
}

// goQueryTimeout bounds each go list query of the Go adapter.
const goQueryTimeout = 2 * time.Minute

// maxGoOutput bounds what one go list query may print.
const maxGoOutput = 64 << 20

// narrowGo narrows the package parameter of each [affected("go")] candidate
// that runs to the packages the change reaches, or says why it runs its
// whole scope (spec 065 R12). A candidate the change reaches no package of
// is skipped.
func (e *engine) narrowGo(ctx context.Context, cs affected.ChangeSet, cands []candidate, decisions []affected.Decision) {
	byPath := map[string]affected.Change{}
	for _, c := range cs.Changes {
		byPath[c.Path] = c
	}
	for i := range decisions {
		d, inv := &decisions[i], cands[i].inv
		spec := inv.Task.Affected()
		if !d.Run || spec == nil || spec.Adapter != ast.AffectedAdapterGo {
			continue
		}
		scope, variadic := packageScope(inv, spec.Packages)
		sel := affected.PackageSelection{Scope: scope}
		paths, own := d.OnlyOwnInputs()
		if !own {
			sel.Whole, sel.WholeReason = true, wholeReason(d.Reasons)
			d.Packages = &sel
			continue
		}
		var changes []affected.Change
		for _, p := range slices.Compact(slices.Sorted(slices.Values(paths))) {
			changes = append(changes, byPath[p])
		}
		run, readonly := e.goRunner(inv.Task)
		// Every query runs in the resolved directory, so the directories
		// go names are resolved too: a changed path is matched against them.
		root, dir := sandbox.Resolve(e.root), sandbox.Resolve(e.taskDir(inv.Task))
		sel = affected.SelectGo(ctx, run, affected.GoCandidate{
			Root: root, Dir: dir, Scope: scope, Changes: changes, Readonly: readonly,
		})
		if !sel.Whole && len(sel.Selected) == 0 {
			d.Run, d.Reasons = false, []affected.Reason{{Code: affected.CodeNoPackageInScope}}
			d.Packages = &sel
			continue
		}
		if !sel.Whole {
			narrowed := withPackages(inv, spec.Packages, variadic, sel.Selected)
			whole := func(r affected.Reason) affected.PackageSelection {
				return affected.PackageSelection{Scope: scope, ScopeSize: sel.ScopeSize, Whole: true, WholeReason: &r}
			}
			// The narrowed value is checked as the run will check it: one the
			// parameter's type or an agent's rules refuse runs the whole
			// scope, which already passed both.
			switch err := packagesAllowed(narrowed, spec.Packages); {
			case err != nil:
				sel = whole(affected.Reason{Code: affected.CodeGoScope, Detail: e.maskFunc()(err.Error())})
			case e.agent && e.preflightPolicy(narrowed.Task, narrowed.Params) != nil:
				sel = whole(affected.Reason{Code: affected.CodeGoPolicy})
			default:
				cands[i].inv = narrowed
			}
		}
		d.Packages = &sel
	}
}

// wholeReason is why a Go candidate that runs for more than its own inputs
// runs every package: a reason that is not a match, else the task of its
// run the change reached.
func wholeReason(reasons []affected.Reason) *affected.Reason {
	for _, r := range reasons {
		if r.Code != affected.CodeInput {
			return &r
		}
	}
	for _, r := range reasons {
		if r.Via != "" {
			return &affected.Reason{Code: affected.CodeGoPrerequisite, Via: r.Via}
		}
	}
	return &affected.Reason{Code: affected.CodeGoPrerequisite}
}

// packageScope is the value of the package parameter as patterns: a
// variadic's elements, or a scalar's words.
func packageScope(inv scheduler.Invocation, name string) (scope []string, variadic bool) {
	for _, p := range inv.Task.Params {
		if p.Name == name && (p.Kind == ast.ParamVariadicPlus || p.Kind == ast.ParamVariadicStar) {
			return slices.Clone(inv.Params.Lists[name]), true
		}
	}
	return strings.Fields(inv.Params.Values[name]), false
}

// packagesAllowed checks the package parameter's value against its type,
// as binding checks a value given: an enum may not hold the narrowed one.
func packagesAllowed(inv scheduler.Invocation, name string) error {
	for _, p := range inv.Task.Params {
		if p.Name != name {
			continue
		}
		values := []string{inv.Params.Values[name]}
		if p.Kind == ast.ParamVariadicPlus || p.Kind == ast.ParamVariadicStar {
			values = inv.Params.Lists[name]
		}
		for _, v := range values {
			if err := checkParamValue(inv.Task, p, v); err != nil {
				return err
			}
		}
	}
	return nil
}

// withPackages is inv with the package parameter holding pkgs.
func withPackages(inv scheduler.Invocation, name string, variadic bool, pkgs []affected.Package) scheduler.Invocation {
	args := make([]string, len(pkgs))
	for i, p := range pkgs {
		args[i] = p.Arg
	}
	params := eval.Args{Values: maps.Clone(inv.Params.Values), Lists: maps.Clone(inv.Params.Lists)}
	if params.Values == nil {
		params.Values = map[string]string{}
	}
	params.Values[name] = strings.Join(args, " ")
	if variadic {
		if params.Lists == nil {
			params.Lists = map[string][]string{}
		}
		params.Lists[name] = args
	}
	return scheduler.Invocation{Task: inv.Task, Params: params}
}

// goRunner runs the go command for a task's queries: from its working
// directory, with its environment, offline and with the local toolchain.
// readonly is set when the task's GOFLAGS let go list write go.mod.
func (e *engine) goRunner(task *ast.Task) (run affected.GoRunner, readonly bool) {
	env := e.taskEnv(task)
	if env == nil {
		env = os.Environ()
	}
	goflags := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "GOFLAGS="); ok {
			goflags = v
		}
	}
	// go takes its working directory from PWD when PWD names it, so a PWD
	// inherited from elsewhere, or a path through a symlink, would make it
	// name directories other than the resolved ones narrowGo matches.
	dir := sandbox.Resolve(e.taskDir(task))
	env = append(slices.Clip(env), "GOPROXY=off", "GOTOOLCHAIN=local", "PWD="+dir)
	return func(ctx context.Context, args ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(ctx, goQueryTimeout)
		defer cancel()
		stdout := &cappedBuffer{max: maxGoOutput + 1}
		stderr := &cappedBuffer{max: contextMaxBytes}
		var err error
		switch {
		case e.goBlocked != nil:
			// A confined call's query runs in its sandbox or not at all.
			return nil, fmt.Errorf("the sandbox cannot run go list: %w", e.goBlocked)
		case e.sandbox != nil:
			err = e.confinedGo(ctx, task, dir, env, args, stdout, stderr)
		default:
			cmd := exec.CommandContext(ctx, "go", args...)
			cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, stdout, stderr
			err = cmd.Run()
		}
		if err != nil {
			return nil, goError(args, err, stderr.String())
		}
		if stdout.buf.Len() > maxGoOutput {
			return nil, fmt.Errorf("go %s printed more than %d MiB", strings.Join(args[:2], " "), maxGoOutput>>20)
		}
		return stdout.buf.Bytes(), nil
	}, affected.GoReadonly(goflags)
}

// confinedGo runs one go command as a shell job in the task's sandbox
// (spec 065 R13).
func (e *engine) confinedGo(ctx context.Context, task *ast.Task, dir string, env, args []string, stdout, stderr io.Writer) error {
	resolved := sandbox.Resolve(dir)
	if !sandbox.Within(e.sandbox.workspace, resolved) {
		return &sandboxStartError{task: task.Name, detail: fmt.Sprintf("its working directory %s is outside the project %s", resolved, e.sandbox.workspace)}
	}
	words := make([]string, 0, len(args)+1)
	for _, w := range append([]string{"go"}, args...) {
		words = append(words, "'"+strings.ReplaceAll(w, "'", `'\''`)+"'")
	}
	job := sandboxJob{
		Kind: jobShell, Task: task.Name, Dir: resolved, Env: env, Quiet: true,
		Lines: []shell.Line{{Text: strings.Join(words, " "), NoEcho: true}},
	}
	return e.launchConfined(ctx, task, job, nil, stdout, stderr)
}

// goError is a failed query, with what go said.
func goError(args []string, err error, stderr string) error {
	if s := strings.TrimSpace(stderr); s != "" {
		return fmt.Errorf("go %s: %s", strings.Join(args[:2], " "), s)
	}
	return fmt.Errorf("go %s: %w", strings.Join(args[:2], " "), err)
}

// errNoAffectedTask is the usage error of `rune affected` with no task.
var errNoAffectedTask = errors.New("rune affected needs a task: rune affected [--base REV] [--dry-run] TASK [ARG...]")
