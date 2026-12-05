# Feature Specification: Run What a Change Affects

**Feature Branch**: `065-affected-tasks`

**Created**: 2026-12-04

**Status**: Draft

**Input**: GitHub issue [#59](https://github.com/rune-task-runner/rune/issues/59) (backlog
SMART-3): "Add `rune affected test` to run tasks and packages impacted by changes". Builds on
content-hash caching (`[cache]`), structured results (#42, spec 044), the agent value policy
(#48, spec 050), the audit log (#50, spec 052), the sandbox (#51, spec 053), receipts (#56,
spec 060), receipt reuse (spec 061) and service tasks (#58, spec 064).

## Overview

An agent that changes one file in a project usually runs the whole test suite to check it,
because nothing tells it which tests the change can reach. In a project with many tasks or
many Go packages, most of that run tests code the change cannot touch.

This feature adds a command that runs only the work a change can affect, and says why:

```sh
rune affected test                          # changes since HEAD: staged, unstaged, untracked
rune affected test --base main              # everything this branch changed since main
rune affected test --base main --dry-run    # say what would run, run nothing
```

Rune reads the change from Git and compares it with what each task declares it reads: the
`inputs` of its `[cache]` attribute. A task whose inputs did not change, and whose
prerequisites' inputs did not change, is skipped, and the output says so. A task Rune
cannot judge runs, and the output says why.

For Go, a task can go further and name the parameter that holds its package patterns. Rune
then passes only the packages the change reaches, and the packages that import them:

```rune
# Run the Go tests.
[cache(inputs = ["go.mod", "go.sum", "**/*.go", "**/testdata/**"])]
[affected("go", packages="pkgs")]
test pkgs="./...":
    go test -race {{pkgs}}
```

```text
$ rune affected test
affected: changes since HEAD (2 files: 1 staged, 1 untracked) in 120ms
  M  internal/lexer/lexer.go     (staged)
  A  internal/lexer/token.go     (untracked)
affected: run test           3 of 41 packages
  ./internal/lexer        changed: internal/lexer/lexer.go
  ./internal/parser       imports ./internal/lexer
  ./internal/formatter    imports ./internal/parser
...the output of go test -race ./internal/lexer ./internal/parser ./internal/formatter
```

The task's body is never rewritten. Rune passes the packages through the parameter the task
names, as a person could on the command line, so the task's flags and the rest of its body
stay as written.

An agent reaches the same selection over MCP. A task marked `[affected]` gets one more tool,
`test__affected`, which takes the task's arguments, an optional baseline and a dry-run
switch, and returns what it selected, what it skipped and why, with the result of the run.

| Question | Today | After |
|---|---|---|
| Can a run be limited to what a change affects? | No | Yes, with `rune affected`, or the `T__affected` tool |
| Does `rune test` change? | Not applicable | No. Only `rune affected` selects |
| What does Rune compare against? | Not applicable | HEAD by default, with staged, unstaged and untracked changes; `--base` names a branch or revision |
| Can a skipped task hide a broken change? | Not applicable | Only if its declared inputs are wrong. When Rune cannot judge, the task runs |
| Can a Go task run fewer packages? | No | Yes, when it names its package parameter with `[affected("go", ...)]` |
| Does a selected task run differently? | Not applicable | No. Prerequisites, hooks, cache, policies and failures behave as in a normal run |
| Is a passing subset recorded as a passing task? | Not applicable | No. Receipts and results say which subset ran |
| Is the selection free? | Not applicable | No. Rune reports how long it took, and the docs publish when a full run is faster |

### Out of scope

- Package-level selection for languages other than Go. Their tasks are selected as whole
  tasks.
- Rewriting a task's body or parsing the commands it runs.
- Fetching from a remote, checking out, stashing or changing the index or working tree.
- Changes Git cannot see: environment variables, files Git ignores, and anything outside the
  repository. Their limits are stated in the docs.
- Comparing two arbitrary revisions without the working tree (`--head`).
- Making `rune ci github` workflows run affected work.
- Selecting by test function within a package.
- Remembering a previous selection, or a last-green revision, between runs.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Run only the tasks a change affects (Priority: P1)

A maintainer's Runefile has tasks for several parts of a project, each declaring its inputs
with `[cache(inputs=...)]`. After a change to one part, they run `rune affected` with the
tasks they care about. Rune runs the tasks whose inputs the change touched, or whose
prerequisites' inputs it touched, and skips the rest. Before running, it prints the baseline,
the changed files, and for each task whether it runs and why.

**Why this priority**: It is the core of the issue: work that a change cannot reach is not
run, and the person can see why. It works for every language, because it relies only on the
inputs tasks already declare.

**Independent Test**: A project in a Git repository with tasks `web-test` (inputs `web/**`),
`api-test` (inputs `api/**`) and `lint` (inputs `**/*.js`); change `web/app.js`; run
`rune affected web-test api-test lint` and check that `web-test` and `lint` run, `api-test`
is skipped, and the output names `web/app.js` and the pattern each matched.

**Acceptance Scenarios**:

1. **Given** a staged change to a file one task declares as input, **When** the person runs
   `rune affected` with that task and an unrelated one, **Then** the first runs, the second
   is reported as skipped with the reason "no input changed", and the exit status is that of
   the first task's run.
2. **Given** `build` declares `src/**` and `test: build` declares `test/**`, **When** only
   `src/main.c` changed and the person runs `rune affected test`, **Then** `test` runs, the
   reason says its prerequisite `build` is affected by `src/main.c`, and `build` runs before
   it as in a normal run.
3. **Given** `test` declares `test/**` and depends on `build`, which declares `src/**`,
   **When** only `test/a_test.c` changed, **Then** `test` runs and `build` runs before it as
   its prerequisite, as in a normal run, with its own cache.
4. **Given** a group task `test: web::test api::test` with no body and no hooks, **When**
   only files under `web/` changed and the person runs `rune affected test`, **Then**
   `web::test` runs, `api::test` is skipped, and the output shows both as members of `test`.
5. **Given** no change at all, and tasks that declare their inputs, **When** the person
   runs `rune affected test`, **Then** nothing runs, the output says the baseline and that
   no file changed, and the exit status is 0. A task Rune cannot judge (FR-012) still runs.
6. **Given** a selected task fails, **When** the run ends, **Then** the exit status, the
   failure hooks and the tasks that do not run after the failure are those of
   `rune` running the selected tasks in the same order.

---

### User Story 2 - Preview the selection without running anything (Priority: P1)

Before a long run, an agent or a person wants to know what `rune affected` would do. With
`--dry-run`, Rune prints the same selection and runs no task. With `--json`, it prints one
JSON document that a script or an agent can read.

**Why this priority**: A selection that cannot be inspected cannot be trusted. The preview is
also the cheapest way to check a Runefile's inputs.

**Independent Test**: On the fixture of US1, run `rune affected --dry-run --json web-test
api-test lint` twice; check that no task body ran, that `git status`, the index and `.rune/`
are unchanged, and that the two documents are identical apart from the timing field.

**Acceptance Scenarios**:

1. **Given** any change, **When** the person runs `rune affected --dry-run TASK...`, **Then**
   no task body, prerequisite or hook runs, nothing is written to the project or the
   repository, and the output lists the baseline, the changed files, each task with
   `run` or `skip` and its reasons, and any fallback.
2. **Given** the same repository state, baseline and arguments, **When** the preview runs
   twice, **Then** both outputs are identical apart from the time the selection took.
3. **Given** a Go task with the adapter, **When** the preview runs, **Then** it lists the
   packages that would run, each with its reason, and the size of the original scope.

---

### User Story 3 - Uncertainty runs more, never less (Priority: P1)

When Rune cannot tell what a change affects, it runs the broader scope and says why: the
task, or the whole set of named tasks, or the task's full package scope. It never reports
"nothing affected" because it could not look.

**Why this priority**: A selection that silently skips a test a change broke is worse than no
selection. The issue states this as a hard rule.

**Independent Test**: Run `rune affected` on fixtures for each uncertain case below and
check that each runs the broader scope and names the reason.

**Acceptance Scenarios**:

1. **Given** a task that declares no inputs, **When** it is named, **Then** it runs, with the
   reason "declares no inputs".
2. **Given** a directory that is not in a Git repository, or a machine without Git, **When**
   the person runs `rune affected test`, **Then** every named task runs, with that reason.
3. **Given** `--base` names a revision that does not exist, or a shallow clone without the
   common ancestor of the base and HEAD, **When** the person runs `rune affected`, **Then**
   every named task runs, and the output says the base could not be used and why.
4. **Given** a change to the Runefile or a file it imports, **When** the person runs
   `rune affected`, **Then** every named task runs, with the reason naming the changed file.
5. **Given** a task whose declared input matches a file Git ignores, **When** it is named,
   **Then** it runs, with the reason that changes to that file cannot be seen.
6. **Given** a task whose inputs cannot be evaluated, or reach outside the project, **When**
   it is named, **Then** it runs, with the reason.

---

### User Story 4 - Run only the Go packages a change reaches (Priority: P2)

A Go project's `test` task runs `go test` over `./...`. The maintainer adds
`[affected("go", packages="pkgs")]`, naming the parameter that holds the package patterns.
After a change to one package, `rune affected test` runs the tests of that package and of
every package in the scope that imports it, directly or through others, including packages
whose tests import it.

**Why this priority**: Task-level selection cannot narrow an opaque `go test ./...`, which is
where most test time goes in a Go project. It builds on US1 to US3.

**Independent Test**: A Go module with packages `a`, `b` (imports `a`), `c` (its tests import
`b`) and `d` (independent); change `a/a.go`; run `rune affected test` and check that the
body received `a`, `b` and `c` and not `d`, and that a flag in the body, such as `-race`, is
still there.

**Acceptance Scenarios**:

1. **Given** a change to a `.go` file of package `a`, **When** `rune affected test` runs,
   **Then** the task's package parameter holds `a` and every package in the original scope
   that depends on `a`, counting the imports of test files and external test packages.
2. **Given** a change to a file under `a/testdata/`, or to a file `a` embeds, **When** the
   selection runs, **Then** `a` and its dependents are selected.
3. **Given** a change to a `.go` file a build constraint excludes, such as
   `//go:build integration` or `_windows.go`, **When** the selection runs, **Then** its
   package is selected, and the packages its imports name count as dependencies.
4. **Given** a change to `go.mod`, `go.sum`, `go.work` or `go.work.sum`, **When** the
   selection runs, **Then** the task runs its full original scope, with that reason.
5. **Given** the person ran `rune affected test ./internal/...`, **When** the selection
   runs, **Then** only packages within `./internal/...` can be selected; a change that
   reaches none of them skips the task, with that reason.
6. **Given** package metadata that cannot be read completely (a Go toolchain that is missing,
   a module that would need a download, a package that fails to load), a changed input that
   maps to no package, a removed package, or a prerequisite that is affected, **When** the
   selection runs, **Then** the task runs its full original scope, with the reason.

---

### User Story 5 - Compare against a branch in CI (Priority: P2)

In CI, or on a feature branch, the person wants everything the branch changed, not only
what is uncommitted. `--base main` compares against the common ancestor of `main` and HEAD,
and adds the uncommitted changes on top.

**Why this priority**: The default baseline serves local work; CI and review need the
branch's whole change. It reuses the selection of US1 to US4.

**Independent Test**: In a repository with commits on a branch after `main`, run
`rune affected --dry-run --base main test` and check that the files changed by those commits,
and only those plus the uncommitted ones, are listed.

**Acceptance Scenarios**:

1. **Given** a branch with commits after it left `main`, and new commits on `main` since,
   **When** the person runs `rune affected --base main test`, **Then** only the branch's
   changes count, not those on `main` since the branch left it.
2. **Given** a rename in the branch, **When** the selection runs, **Then** both the old and
   the new path count as changed.
3. **Given** a deletion, **When** the selection runs, **Then** a task whose input pattern
   matched the deleted path is affected, although the file no longer exists.
4. **Given** a changed submodule, **When** the selection runs, **Then** every path under the
   submodule counts as changed.
5. **Given** paths with spaces, quotes, newlines, a leading dash, or bytes that are not valid
   UTF-8, **When** the selection runs, **Then** each path is matched exactly and shown
   unambiguously.

---

### User Story 6 - An agent selects over MCP (Priority: P2)

A maintainer marks `test` with `[affected]`. An agent connected over MCP sees a tool
`test__affected` next to `test`. It calls it after editing a file, with the same arguments
it would give `test`, and receives what ran, what was skipped and why, and the task's
result. The selection is the one `rune affected test` makes on the same repository state.

**Why this priority**: Agents are the users the issue names; without an MCP entry point they
keep running the full suite.

**Independent Test**: Over stdio, call `test__affected` with `dryRun` on a fixture and compare
its structured selection with `rune affected --dry-run --json test`; then call it without
`dryRun` and check the run and its result.

**Acceptance Scenarios**:

1. **Given** a task marked `[affected]` that is exposed as a tool, **When** a client lists
   tools, **Then** it sees `T__affected` with the task's parameters plus `base` and `dryRun`.
2. **Given** a call of `T__affected`, **When** it runs, **Then** it passes every gate the
   task's own tool passes (confirmation grants and approvals, agent value rules, the
   sandbox), and the selected work runs as a call of that task would.
3. **Given** a call with `dryRun`, **When** it runs, **Then** no task code runs and the result
   holds the selection only.
4. **Given** the same repository state, baseline and arguments, **When** the agent calls
   `T__affected` and a person runs `rune affected` with the same task, **Then** both select
   the same tasks and packages, with the same reasons.
5. **Given** a task that declares a parameter named `base` or `dryRun`, **When** it is marked
   `[affected]`, **Then** the Runefile is rejected before anything runs, with a diagnostic
   that names the parameter.

---

### User Story 7 - Records never pass a subset off as the whole (Priority: P3)

A receipt, an audit record or an MCP result of a run under selection says that it was a
selection: the baseline, why each task ran, and for a Go task the packages it ran out of
which scope. `rune verify` never counts a narrowed run as evidence that the task passes,
and receipt reuse never matches one.

**Why this priority**: The issue requires that a passing subset is not described as a passing
suite. It matters once US1 to US6 produce such runs.

**Independent Test**: With receipts on, run `rune affected test` on a Go fixture that narrows
the packages; check the receipt's selection fields, and that `rune verify HEAD test` does
not count it, with a reason.

**Acceptance Scenarios**:

1. **Given** a Go task that ran a subset of its packages, **When** its receipt is written,
   **Then** it records the selection, the packages that ran and the original scope, and
   `rune verify` reports it as a subset run, never as evidence.
2. **Given** a task selected as a whole, which ran exactly as `rune TASK` runs it, **When** its
   receipt is written, **Then** it records why it was selected and is evidence like any run.
3. **Given** a call of `T__affected`, **When** the result returns, **Then** its first line and
   its structured content say how many named tasks or packages ran out of how many, and the
   audit record of the call carries the same selection.

---

### User Story 8 - Know when the selection pays (Priority: P3)

A maintainer deciding whether to use `rune affected` in CI reads a published comparison: on
a fixed fixture and revision, how long the selection took, how many tasks and packages ran,
and the end-to-end time against the full run, including cases where the full run is faster.

**Why this priority**: The issue forbids promising a speedup without measuring the cost of the
analysis.

**Independent Test**: Run the documented benchmark script on the fixture and check that it
reproduces the published table's tasks and packages exactly; its times depend on the machine,
which the docs name.

**Acceptance Scenarios**:

1. **Given** the published fixture and revision, **When** the maintainer runs the documented
   script, **Then** it prints the selection time, the work run and the end-to-end time for
   each case, and the full run's time.
2. **Given** a change that reaches everything, such as `go.mod`, **When** the comparison
   runs, **Then** the docs show it as a case where the full run is as fast or faster.

### Edge Cases

- The repository has no commit yet: every named task runs, with that reason.
- The project is a subdirectory of the repository: paths are matched relative to the
  project's root, as the cache matches them; changed paths outside the project match no
  input and are listed as outside the project.
- Two named tasks share a prerequisite: it runs once, as in a normal run.
- A group task is a prerequisite of another named task: it runs whole, as a prerequisite.
- A group task that has hooks or `[confirm]` is not a group: it is selected as a whole task,
  so its confirmation is asked as in a normal run.
- A named task is unknown, takes arguments it does not accept, or is private: the command
  fails as `rune TASK` would, before any selection.
- The Runefile does not pass analysis: the command fails as any run would, with the
  diagnostics, and runs nothing.
- A file is staged, then changed again in the working tree: it counts once.
- A file is deleted in the working tree but still staged: it counts as changed.
- A changed path matches a task's input only through the old side of a rename.
- A task's inputs use a parameter (`inputs = [dir + "/**"]`): they are evaluated with the
  arguments of this run.
- A task is marked `[affected("go", ...)]` but its package parameter is empty or holds
  something that is not a package pattern: it runs its original scope, with the reason.
- `rune affected` is given no task: a usage error.
- A Runefile has a task named `affected`: `rune affected` is the command, and
  `rune -- affected` runs the task.
- The Go selection finds packages, but the scope names a module other than the one the
  task's working directory is in: it runs its original scope, with the reason.
- An agent calls `T__affected` for a `[confirm]` task without `dryRun`: the same grant or
  approval as for the task's own tool is needed; with `dryRun`, none is.

## Requirements *(mandatory)*

### Functional Requirements

**The command**

- **FR-001**: Rune MUST provide `rune affected [--base REV] [--dry-run] [--json] TASK [ARGS]...`
  with the task and argument syntax of a normal run, including several tasks and variable
  overrides.
- **FR-002**: `affected` MUST become a built-in command name; a task named `affected` MUST
  stay reachable with `rune -- affected`, as for the other built-in commands, and the change
  MUST be called out as breaking in the release notes.
- **FR-003**: A plain run (`rune TASK`, a task's own MCP tool) MUST NOT change: selection
  happens only through `rune affected` and `T__affected`.

**The change**

- **FR-004**: By default, the change MUST be the difference between HEAD and the working
  tree: staged changes, unstaged changes, and untracked files Git does not ignore.
- **FR-005**: With `--base REV`, the change MUST be the difference between the common
  ancestor of REV and HEAD and the working tree, so it includes the branch's commits and the
  uncommitted changes, and excludes commits made on REV after the branch left it.
- **FR-006**: The change MUST count additions, modifications, deletions, type changes, both
  the old and the new path of a rename, and the new path of a copy. A changed submodule MUST count as a
  change to every path under it.
- **FR-007**: Rune MUST read paths exactly as Git stores them, including spaces, quotes,
  newlines, leading dashes and bytes that are not valid UTF-8, and MUST show each one
  unambiguously.
- **FR-008**: Reading the change MUST NOT fetch, check out, stash, or write to the
  repository, its index or the working tree.

**Selecting tasks**

- **FR-009**: Each named task is a candidate, except a group: a named task with no body of its
  own and no hooks, whose dependencies (with the arguments it passes them) are candidates in
  its place, recursively. A task with `[confirm]` is never a group. Candidates MUST run one
  after another, in the order a normal run of the named tasks reaches them; the members of a
  `[parallel]` group run one after another too.
- **FR-010**: A candidate MUST be affected when a changed path, on either side of the
  change, matches one of its declared input patterns, using the same root and the same
  pattern rules as the cache, with the patterns evaluated for the arguments of this run.
- **FR-011**: A candidate MUST be affected when any task its run includes is affected: its
  dependencies, their dependencies, and its post-hooks and failure hooks, recursively.
- **FR-012**: A candidate MUST be affected, with the reason, when it or a task its run
  includes declares no inputs, has inputs that cannot be evaluated, has an input pattern
  that reaches outside the project, or has an input pattern that matches a file Git ignores.
- **FR-013**: Every candidate MUST be affected, with the reason, when the Runefile, a file it
  imports or loads as a module, or the dotenv file it names is among the changed paths.
- **FR-014**: Every candidate MUST be affected, with the reason, when the change cannot be
  read: no repository, no Git, a base that cannot be resolved, history too shallow to find
  the common ancestor, or a Git command that fails.
- **FR-015**: A candidate that is not affected MUST be skipped and reported with the reason.
  An affected candidate MUST run exactly as a normal run of it does: its prerequisites, hooks,
  cache, reuse, value policies, confirmations and failure behavior are unchanged.
- **FR-016**: When no candidate is affected, nothing MUST run and the exit status MUST be 0.
  Otherwise the exit status MUST be that of running the affected candidates.

**Go packages**

- **FR-017**: A task MUST be able to declare a Go adapter that names one of its parameters as
  the package patterns of the run, with `[affected("go", packages="NAME")]`. The analyzer
  MUST reject a name that is not a parameter of the task.
- **FR-018**: When such a task is affected and Rune can map the change to packages, the
  parameter MUST receive, in place of its value, the packages within its value (the scope)
  that contain a changed file or depend on such a package, directly or transitively,
  counting the imports of test files and of external test packages. The body MUST NOT be
  rewritten.
- **FR-019**: A changed file MUST map to the package of its directory, or of the nearest
  directory above it within the module that holds a package. Files under `testdata`,
  embedded files and files a build constraint excludes MUST map this way. The imports of
  files a build constraint excludes MUST count as dependencies.
- **FR-020**: The task MUST run its original scope, with the reason, when: a module or
  workspace file (`go.mod`, `go.sum`, `go.work`, `go.work.sum`) changed; a prerequisite or
  hook of the task is affected; the Runefile changed; package metadata cannot be read
  completely; a changed input maps to no package; a package was removed; the parameter's
  value is not a list of package patterns; or, on the agent surface, the task's agent value
  rules would refuse the narrowed value.
- **FR-021**: When the change reaches no package within the scope, the task MUST be skipped,
  with the reason.
- **FR-022**: Reading package metadata MUST NOT download anything, MUST NOT run task code,
  and on the agent surface MUST run inside the task's sandbox.

**Preview and output**

- **FR-023**: With `--dry-run`, Rune MUST run no task body, prerequisite or hook, and MUST
  write nothing to the project or the repository.
- **FR-024**: Before running, and in a preview, Rune MUST report: the baseline (its kind and
  the revisions it resolved to), the changed files with their kind, each candidate with run
  or skip and every reason (the changed path and the pattern it matched, the task it came
  through, or the fallback), and for a Go task the packages that run, with their reasons, out
  of the size of the scope.
- **FR-025**: The report MUST state how long the selection took.
- **FR-026**: With `--json`, the report MUST be one JSON document whose content depends only
  on the repository state, the baseline and the arguments, apart from the time the selection
  took, with every list in a stable order.

**MCP**

- **FR-027**: A task MAY be marked `[affected]` (with or without an adapter). Such a task,
  when it is exposed as a tool, MUST also be exposed as `T__affected`, whose input is the
  task's parameters plus an optional `base` (string) and `dryRun` (boolean).
- **FR-028**: The analyzer MUST reject `[affected]` on a task with a parameter named `base` or
  `dryRun`, on a service task, and when `T__affected` collides with another tool's name.
- **FR-029**: A call of `T__affected` MUST make the same selection as `rune affected` with the
  same task, arguments and baseline on the same repository state.
- **FR-030**: A call without `dryRun` MUST pass every gate the task's own tool passes, and the
  selected work MUST run as a call of that task runs. A call with `dryRun` MUST check its
  arguments as the task's tool does, MUST run no task code, and MUST need no confirmation
  grant or approval.
- **FR-031**: The result of `T__affected` MUST carry the selection report of FR-024 as
  structured content, and its text MUST start with a line that says how much of the named
  work ran, such as `test: ran 3 of 41 packages`, never only that the task passed.

**Records**

- **FR-032**: A receipt of a task run under selection MUST record the selection: the baseline,
  why the task ran, and for a Go task the packages that ran and the original scope.
- **FR-033**: `rune verify` MUST NOT count a run that ran a subset of the task's packages as
  evidence that the task passes, and MUST say so; receipt reuse MUST never match such a run.
  A task that ran whole under selection MUST count as any run of it does.
- **FR-034**: The audit record of a `T__affected` call MUST carry the selection, and
  `rune log` MUST show it.

**Documentation and evidence**

- **FR-035**: The docs MUST describe the command, the baseline modes, the matching rules, the
  fallbacks, the Go adapter and what it needs installed, that it never uses the network, the
  MCP tool and its schema, the records, and what the selection cannot see.
- **FR-036**: The docs MUST publish a timing comparison on a fixed fixture and revision with a
  script that reproduces it: selection time, tasks and packages run, and end-to-end time
  against the full run, including at least one case where the full run is as fast or faster.

### Key Entities

- **Baseline**: what the change is measured against. Its kind (HEAD, or the common ancestor
  with a named base) and the revisions it resolved to, or why it could not be used.
- **Changed path**: a path relative to the project root (marked when it is outside the
  project), its kind (added, modified, deleted, type change, submodule; a rename is a deletion
  of the old path and an addition of the new), and where it came from (a commit, the index,
  the working tree, untracked).
- **Candidate**: a task invocation, with its arguments, that the named tasks or their groups
  put up for selection.
- **Decision**: for one candidate, run or skip, and its reasons.
- **Reason**: why a candidate runs or is skipped: a changed path and the pattern it matched,
  the task the impact came through, or a fallback with its cause.
- **Package selection**: for a Go task, the scope, the packages that run with their reasons,
  or the cause of running the whole scope.
- **Selection report**: the baseline, the changed paths, the decisions, the package
  selections, the fallbacks and the time the selection took. The same report serves the
  terminal, `--json`, the MCP result, receipts and the audit log.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: On the reference fixtures, a change to one file runs exactly the expected tasks
  and packages, and 0 of the unrelated ones.
- **SC-002**: In every fixture case of uncertainty (no inputs, no repository, missing base,
  shallow history, Runefile change, ignored input, unreadable package metadata, unmapped
  path, module change), the broader scope runs; 0 cases end with work skipped because Rune
  could not judge it.
- **SC-003**: Ten previews on the same repository state, baseline and arguments give the same
  JSON apart from the timing field.
- **SC-004**: After a preview, `git status`, the index file, the working tree and `.rune/`
  are byte-identical to before, and 0 task bodies ran.
- **SC-005**: On every fixture, `rune affected --dry-run --json` and `T__affected` with
  `dryRun` give the same decisions, reasons and packages.
- **SC-006**: Every fixture case for staged, unstaged and untracked changes, deletion, rename,
  submodule, odd paths, imported modules and shared configuration gives the expected
  decisions.
- **SC-007**: Every receipt and result of a narrowed run states the packages that ran out of
  the scope, and `rune verify` counts 0 of them as evidence.
- **SC-008**: The published comparison shows, for each case, the selection time and the
  end-to-end time of the affected run and of the full run, and a maintainer reproduces it
  with the documented script.

## Assumptions

- Git is the only version control system supported; it is found on the PATH, as for
  receipts.
- Declared inputs are the contract. A task whose inputs leave out a file it reads can be
  skipped wrongly; the docs say so, and the same is true of its cache.
- Pattern matching follows the cache exactly, including case sensitivity, so a path that
  would not change a task's cache fingerprint does not affect the task either.
- The Go adapter uses the Go toolchain installed on the machine to read package metadata.
  It reads only what is already downloaded; a project whose modules are not downloaded runs
  its full scope.
- The default baseline (HEAD plus uncommitted changes) serves local work and agents; CI
  names `--base`.
- Selected tasks run one after another in the order of a normal run; no parallelism is
  added.
- The MCP companion tool follows the naming of service tools (`T__start` and so on), and its
  collisions are checked the same way.
