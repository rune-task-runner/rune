# Research: Run What a Change Affects

Decisions for spec 065, each with its rationale and the alternatives rejected. The spec left
no `NEEDS CLARIFICATION`; two questions were settled with the maintainer before it was
written (R14, R8).

## R1. Where the code lives

**Decision**: a new package `internal/affected` holds what does not depend on the engine:
reading the change from Git, matching paths, deciding candidates from a graph the caller
describes, the Go package graph and its mapping, and the report. `internal/cli/affected.go`
is the glue: it builds candidates and their closures from the loaded Runefile, evaluates
inputs, runs the Go metadata query (directly, or in the sandbox), prints the report and hands
the selected invocations to the scheduler. `cmd/rune/affected.go` is the cobra command.
`mcpserver/affected.go` is the companion tool.

**Rationale**: the selection is a separate concern from running tasks and from the MCP
protocol, as problem parsing was (spec 063). Keeping it engine-free makes it testable with
plain values: a change set, a list of candidates with their closures and inputs, and package
metadata.

**Alternatives**: all in `internal/cli` (the largest package; mixes Git parsing and graph
logic with execution); in `mcpserver` (grows the public API with Git and Go code).

## R2. The command

**Decision**: `rune affected [flags] TASK [ARG...] [TASK [ARG...]]...`, a cobra subcommand.
Its arguments are those of a run: task names, positional arguments, `NAME=VALUE` variable
overrides. Flags: `--base REV`, `--dry-run`, `--json` (only with `--dry-run`), and the run
flags that matter to a run: `-f/--file`, `--yes`, `--quiet`, `--set`, `--color`, and the
reuse flags. The command calls the same `execute` path as `rune TASK`, with an option that
replaces the root invocations by the selection after `resolveRoots` and before policies,
plans and the scheduler.

The report goes to standard error before a run, like Rune's other status lines, and to
standard output for `--dry-run`, where it is the command's output. `--json` without
`--dry-run` is a usage error: the run's own output shares standard output.

`affected` joins the built-in names (`opts.Commands`), so a task named `affected` runs with
`rune -- affected`, as `verify`, `receipt` and `ci` do. The commit is marked breaking
(`feat(cli)!:`).

**Rationale**: one path for a plain run and a selected run means prerequisites, hooks, cache,
reuse, receipts, policies, confirmations, plans and exit codes cannot drift (FR-015).

**Alternatives**: a flag on the root command (`rune --affected test`): it would hide the
breaking name change, but mixes with `--dry-run`'s plan output and with `--list`, and the
issue names the subcommand. A JSON report interleaved with the run's output: unreadable.

## R3. Reading the change

**Decision**: Git through `internal/receipt`'s runner (`git -C TOP -c core.fsmonitor=false`,
`GIT_OPTIONAL_LOCKS=0`, `LC_ALL=C`, one-minute timeout), exposed by one new method,
`(*receipt.Repo).Output(ctx, args...)`. The change is the union of:

| Part | Command | Origin |
|---|---|---|
| Commits (with `--base`) | `git diff --raw -z --no-renames --ignore-submodules=none MB HEAD` | `commit` |
| Staged | `git diff --cached --raw -z --no-renames --ignore-submodules=none HEAD` | `index` |
| Unstaged | `git diff --raw -z --no-renames --ignore-submodules=none` | `worktree` |
| Untracked | `git ls-files --others --exclude-standard -z` | `untracked` |

An untracked entry that ends in `/` is a nested repository Git does not descend into; it is
a `submodule` change of that directory.

`--no-renames` reports a rename as a deletion and an addition, so both sides count without
rename detection, and a copy as an addition. `--raw` gives the modes: an entry with mode
`160000` on either side is a submodule, and every path under it counts as changed. `-z`
keeps paths byte-exact. The parser reads `:OLDMODE NEWMODE OLDSHA NEWSHA STATUS\0PATH\0`
records; anything else fails the read, which falls back (R10). A path changed in several
parts is one entry with every origin.

**Rationale**: four plain reads, none of which writes (optional locks off, so even the stat
refresh is not saved; fsmonitor off, so no program starts). No checkout, stash or fetch
(FR-008).

**Alternatives**: `git status --porcelain=v2 -z` (one call, but its rename and unmerged
records are harder to parse and it does not cover a base revision); rename detection
(`-M`): both sides are needed anyway, and detection costs time and has a threshold.

## R4. Baselines

**Decision**:

- Default: HEAD. The change is staged, unstaged and untracked.
- `--base REV`: `git rev-parse --verify REV^{commit}`, then `git merge-base REV HEAD`; the
  change adds the commits from the merge base to HEAD.
- HEAD does not resolve (no commit yet): every candidate runs, reason `no-commit`.
- `REV` does not resolve: every candidate runs, reason `base-unresolved`, with Git's message.
- No merge base: `git rev-parse --is-shallow-repository` decides between `shallow` (with a
  hint to fetch more history) and `no-merge-base`; every candidate runs.

The report names the kind, the revision given, and the commits it resolved to.

**Rationale**: the merge base is what a branch changed, which is what CI and review ask
(US5); comparing with REV itself would count the base branch's newer commits as changes of
this branch. Uncommitted changes are always included, so a local `--base main` sees the work
in progress too.

**Alternatives**: a separate `--merge-base` flag (two modes to explain; the exact comparison
has no use the issue names); `--head REV` (out of scope).

## R5. Paths and the project

**Decision**: Git paths are relative to the top of the working tree. The project root (the
Runefile's directory, the cache's root) has a prefix there (`git rev-parse --show-prefix`).
A changed path under the prefix is matched with the prefix removed; any other is reported as
outside the project and matches nothing. A Runefile whose directory is outside the working
tree is the `no-repository` fallback.

Paths stay byte strings. The text report quotes a path with Go's `strconv.Quote` when it is
not printable UTF-8 or holds a space or a quote; JSON gives `path` (text, invalid bytes
replaced) and `pathBytes` (base64 of the exact bytes) when the path is not valid UTF-8.

**Rationale**: the cache matches inputs relative to the project root, and FR-010 requires
the same root.

## R6. Matching inputs

**Decision**: `internal/cache` exports its pattern rules: `cache.Matcher` compiled from a
task's input patterns (the existing `globToRegexp`), and `cache.ListFiles(root)` (the walk
`expandGlobs` does, skipping `.git` and `.rune`). Inputs are evaluated as `cacheSpec`
evaluates them, with the run's arguments. A pattern that is absolute, or has a `..` segment,
cannot match anything under the root and makes the task unknown (`outside-input`). An input
expression that fails to evaluate makes it unknown (`inputs-error`); today `cacheSpec` drops
such a value silently, so the selection evaluates the expressions itself and keeps the error.

A changed path affects a task when the matcher matches the path's project-relative form, on
either side of a change (a deletion keeps its old path, a rename gives two entries). A
changed path under `.rune/` matches no input, as the cache never reads that directory.

A changed submodule stands for every path under it. It matches a pattern when the pattern's
literal prefix (its segments before the first one with `*`, `?` or `[`) and the submodule's
path lie on one branch: one is a path-prefix of the other. So `**/*.go` and `third_party/**`
match a change of `third_party/lib`, and `web/**` does not. This can select a task whose
pattern could not match any file in the submodule; it never misses one that could.

**Rationale**: the same function decides the cache and the selection, so a path that cannot
change a task's fingerprint cannot select it (spec assumption), and the reverse.

## R7. Ignored inputs

**Decision**: one walk of the project (`cache.ListFiles`) per selection. Each task's
patterns are matched against the listed files; the union of matched files goes to
`Repo.CheckIgnore` once. A task with a matched input Git ignores is unknown
(`ignored-input`, naming up to three files). The walk is skipped when no candidate's closure
declares inputs.

**Rationale**: Git does not report changes to ignored files, so their tasks cannot be judged
(FR-012). This is the check receipt reuse already makes (`uncoveredInputs`), done once for
all tasks.

**Alternatives**: `git ls-files --ignored --directory`: collapses directories, which a
pattern like `**/*.js` may still match inside.

## R8. Candidates and groups

**Decision**: each named invocation is a candidate unless it is a group: a task with no body
line, no `&&` hook, no `||` hook and no `[confirm]`. A bodyless `[confirm]` task asks for
confirmation at its turn in a normal run (`run.go`), so expanding it would drop the
question; it is selected whole instead. A group's dependencies, resolved with
`engine.ResolveDep` and the arguments the group passes, take its place, recursively. The
same task with the same arguments appears once, at its first place. Candidates run in that
order, one after another, through one `scheduler.Run`, so a shared prerequisite runs once.

A `[parallel]` group's selected members also run one after another; the docs say so. A group
that is a prerequisite of a candidate is not expanded: it runs whole, as a prerequisite.

**Rationale**: the maintainer chose group expansion. Sequential roots keep one scheduler
call and its memo; a filtered parallel group would need a synthetic task, whose receipt and
output would claim a run of the group that never happened.

## R9. Closures and propagation

**Decision**: a candidate's closure is the candidate and every task its run includes:
dependencies, `&&` hooks and `||` hooks, recursively, each with the arguments it is called
with (`ResolveDep`). The analyzer already rejects cycles. A candidate runs when any task in
its closure is directly affected (a changed path matches its inputs) or unknown (R10). Its
reasons name the path, the pattern and the task it came through.

**Rationale**: FR-011. A hook's change counts because the run that includes the hook changes.

## R10. Reasons and fallbacks

**Decision**: every reason has a stable code (for JSON and tests) and a sentence (for
people). Run reasons:

| Code | Scope | When |
|---|---|---|
| `input` | candidate | a changed path matched an input of a task in its closure |
| `no-inputs` | candidate | a task in its closure declares no inputs |
| `inputs-error` | candidate | an input expression failed to evaluate |
| `outside-input` | candidate | an input pattern reaches outside the project |
| `ignored-input` | candidate | an input matches a file Git ignores |
| `runefile` | all | the Runefile, an import, a module file or the dotenv file changed |
| `no-repository` | all | the project is not in a Git working tree |
| `no-git` | all | `git` is not on the PATH |
| `no-commit` | all | HEAD has no commit |
| `base-unresolved` | all | `--base` names no commit |
| `shallow` / `no-merge-base` | all | no common ancestor of the base and HEAD |
| `git-failed` | all | a Git read failed or gave output Rune cannot parse |

Skip reasons: `no-change` (no file changed at all) and `no-input-changed`. Go reasons are in
R12. When an `all` fallback applies, no candidate is skipped and the report says so first.

Precedence, per candidate: an `all` fallback; else every unknown reason of its closure
(`no-inputs`, `inputs-error`, `outside-input`, `ignored-input`), which runs it even when no
file changed; else its `input` matches; else a skip, with `no-change` when the change set is
empty and `no-input-changed` otherwise.

**Rationale**: FR-012 to FR-014; one table keeps the CLI, JSON, MCP and the docs in step.

## R11. Running the selection

**Decision**: the selected invocations replace the roots in `execute` (CLI) and in the MCP
adapter's call; everything after (agent preflight, `prepareApplyRoot`, receipts, reuse,
`scheduler.Run`, `classifyRunErr`, `finishApply`) is unchanged. When nothing is selected,
nothing runs and the exit status is 0. A Go candidate's invocation carries the selected
packages in its package parameter (R12). Receipts of candidates run under selection carry the
selection (R17).

**Rationale**: FR-015, FR-016.

## R12. Go packages

**Decision**: for a candidate with `[affected("go", packages="P")]` that runs:

1. The whole scope runs (P unchanged) with a Go reason when the candidate's reason is not
   only `input` matches of its own inputs: `go-prerequisite` (it runs through another task
   of its closure), or any unknown reason, or `runefile`.
2. The scope is P's value: the list's elements for a variadic, the words of the value for a
   scalar. Each must be a package pattern: not empty, no leading `-`, no whitespace or
   control character. Otherwise `go-scope`.
3. A changed path among the candidate's own matches named `go.mod`, `go.sum`, `go.work`,
   `go.work.sum` or `vendor/modules.txt`: `go-module-file`.
4. Metadata, from the task's working directory, with `GOPROXY=off`, `GOTOOLCHAIN=local`,
   `GOFLAGS` and the rest of the task's environment as they are, each query bounded to two
   minutes and 64 MiB of output. When `GOFLAGS` sets `-mod=mod`, each query also gets
   `-mod=readonly` on its command line (which overrides `GOFLAGS`), so `go list` cannot
   rewrite `go.mod` or `go.sum`. Tests check that `go.mod`, `go.sum`, `go.work` and
   `go.work.sum` are byte-identical after every query, a workspace included:
   - `go list -m -json`: the main modules (one, or the workspace's), with their directories.
   - `go list -e -json=ImportPath,Dir,Module,Error -- SCOPE...`: the scope's packages. A
     package of a module that is not a main module: `go-other-module`.
   - `go list -e -json=ImportPath,Dir,Imports,TestImports,XTestImports,IgnoredGoFiles,Error,DepsErrors,Incomplete -- MODDIR/...`
     for each main module: the graph.
   Any failure, an `Error` or `DepsErrors` on a package, or output that does not decode:
   `go-metadata`, naming the package or the error.
5. The imports of each `IgnoredGoFiles` file (excluded by a build constraint) are read with
   `go/parser` (imports only) and added: a `_test.go` file's to the test imports, another's
   to the imports.
6. Each matched path maps to the package of its directory, or of the nearest directory above
   it, within its main module, that holds a package. A directory with its own `go.mod` stops
   the walk. A `.go` file maps only to the package of its own directory, unless a directory
   on its path is `testdata` or starts with `_` or `.` (which Go ignores): a `.go` file in a
   directory `go list` reports no package for, such as one whose every file a build
   constraint excludes, would otherwise borrow a parent package and miss its own dependents.
   No package: `go-unmapped`. A deleted or renamed-away `.go` file whose directory holds no
   package now: `go-removed`.
7. The affected set: the changed packages, every package whose imports reach one of them
   (transitively, through imports only), and every package whose test imports or external
   test imports name a package of that set.
8. Selected: the affected set within the scope, in import path order, each with its reason
   (`changed: PATH`, or `imports PKG`, or `tests import PKG`). Empty: the candidate is
   skipped, reason `no-package-in-scope`.
9. P receives the selected packages as paths relative to the task's working directory
   (`./internal/lexer`), forward slashes: a variadic as one element each, a scalar as the
   words joined by spaces. A package outside the working directory gets its import path.
10. On the agent surface, the task's agent value rules (`[agent-allow]`) are checked against
   the narrowed arguments before they are used, as the run will check them. If they refuse
   the narrowed value (for example `[agent-allow(pkgs="./...")]`), the whole scope runs with
   `go-policy`: the agent's own arguments already passed the gate.

**Rationale**: the explicit contract the issue asks for, with no body parsing. `go list` is
the source of truth for packages, test variants and build constraints; reading imports of
excluded files keeps a tag-only edge (`//go:build integration`) from hiding a dependent.
`GOPROXY=off` and `GOTOOLCHAIN=local` make the query offline: a module or toolchain that
would be downloaded fails the query, which runs the whole scope (FR-022).

**Alternatives**: `go list -deps -test` over the scope (lists the standard library and every
external package; slow and large); `golang.org/x/tools/go/packages` (a new dependency for
what `go list` gives); parsing the body for `go test` (forbidden by the issue).

## R13. The Go query on the agent surface

**Decision**: when the call is confined, the metadata queries run as a shell job through
`runConfined` with the task's sandbox spec (its network flag, its working directory, private
temporary and cache directories), each argument quoted, standard output captured into a
buffer capped at 64 MiB, standard error kept for the reason. Outside the sandbox (the
command line, `--sandbox off`), they run with `exec.CommandContext`.

When the call is confined and the sandbox cannot run the query (no backend, a failed
start), the candidate runs its whole scope with `go-metadata`; the query never runs
unconfined.

**Rationale**: FR-022. The query reads the project and runs the toolchain, which on the
agent surface must not reach what the task could not; the scope comes from the agent's
arguments.

## R14. The MCP tool

**Decision**: the maintainer chose a companion tool. `TaskInfo` gains `Affected *AffectedInfo`
(`Adapter string`). For a task that has it and is exposed, the server registers `T__affected`
next to `T`:

- input schema: the task's schema plus `base` (string) and `dryRun` (boolean);
- description: the task's doc comment, then `Runs this task only where the files changed
  since HEAD (or since base) reach it, and says what it skipped and why. With dryRun, runs
  nothing.`;
- annotations: the task tool's.

The handler strips `base` and `dryRun`, then runs the gate of the task's tool on the rest.
With `dryRun` the gate's authorization part is skipped (no grant or approval needed), and
the arguments are still decoded, checked against the schema and, in the engine, against the
agent value policy. A new optional interface does the work:

```go
type AffectedEngine interface {
    CallAffected(ctx context.Context, req AffectedRequest) (AffectedResult, error)
}
```

`AffectedResult` holds the task `Result`, the report as `json.RawMessage`, its one-line
summary, and an `AuditAffected`. A server whose engine lacks the interface registers no
`T__affected`.

**Rationale**: typed arguments, a small tool list, the same shape as the service tools; the
report stays one JSON schema owned by `internal/affected`, embedded verbatim (FR-029).

## R15. The report

**Decision**: one `affected.Report` value, rendered three ways: text for the terminal, JSON
for `--json` and the MCP structured content (`affected` field), and a summary for receipts
and the audit log. Lists are sorted (changes by path bytes; candidates in run order; reasons
by code, then path; packages by import path). `selectionMs` is the only field that varies
between identical runs. The text report shows at most five paths per candidate, with a count
of the rest; JSON lists them all.

The MCP result's first text line: `test: ran 3 of 41 packages (changes since HEAD)`, or
`ran 2 of 5 tasks`, or `ran nothing: no input changed`, or `ran every task: the Runefile
changed`, followed by the task's result as a task tool renders it.

## R16. The attribute

**Decision**: `[affected]` and `[affected("go", packages="NAME")]`, following `[problems]`'s
shape (an adapter name, then named arguments). New diagnostic code `RUNE2025`
(`CodeInvalidAffected`). Errors: an adapter other than `go`; `packages` missing with `go`, or
given without an adapter; `NAME` not a parameter of the task; an unknown or repeated
argument; `[affected]` twice; `[affected]` with `[service]`; a parameter named `base` or
`dryRun`; `T__affected` equal to another tool's name (a task's, or a service tool's).

**Rationale**: FR-017, FR-027, FR-028.

## R17. Receipts, verify, reuse

**Decision**: a receipt gains `selection` (omitted otherwise): `{base: {kind, rev, commit},
reasons: [codes], packages: [...], scope: [...]}`, `packages` and `scope` only for a Go
candidate that ran a subset. `rune verify` gets a reason `subset` ("a run of some of the
task's packages, not evidence that the task passes") for a receipt whose `selection` has
`packages`; receipt reuse skips such receipts. A whole run under selection is evidence as
before.

**Rationale**: FR-032, FR-033. Older readers ignore the unknown field.

## R18. Audit and `rune log`

**Decision**: the call record of a `T__affected` call gains `affected`: `{base, dryRun,
unit ("tasks" or "packages"), ran, of, fallback}`. `rune log` adds a detail line with the
summary under the call.

**Rationale**: FR-034, kept small: the full report is in the result, not the log.

## R19. The timing comparison

**Decision**: a benchmark test behind a build tag, `test/integration/affected_bench_test.go`
(`//go:build affectedbench`), run in Docker with
`docker compose run --rm test go test -tags affectedbench -run TestAffectedTiming -v ./test/integration/`.
It generates a fixed Go module (layers of packages with known imports and tests that each
take a fixed time), commits it, and for each case (a leaf change, a core change, a `go.mod`
change, no change) runs `rune test` and `rune affected test`, printing the selection time,
the packages run and the end-to-end time as a Markdown table. The docs publish the table
from one run with the machine described, and the command that reproduces it.

**Rationale**: FR-036, SC-008; measured, not promised.

## R20. What the selection cannot see

**Decision**: the docs state: environment variables and variables set on the command line;
files Git ignores (detected for declared inputs, R7); files outside the repository or
outside the project; changes inside a submodule's own history beyond its recorded commit and
dirty state; inputs a task reads without declaring them.
