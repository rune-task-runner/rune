---

description: "Task list for spec 065: run what a change affects"
---

# Tasks: Run What a Change Affects

**Input**: Design documents from `/specs/065-affected-tasks/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Required. Constitution Principle VI asks for them, and the issue's acceptance
criteria are fixtures. In every phase the test tasks come first, and a test is written and
seen to fail before the change that makes it pass.

**Organization**: Tasks are grouped by user story. Paths are from the repository root.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (a different file from the tasks beside it, no dependency on an
  incomplete task)
- **[Story]**: The user story the task belongs to (US1 to US8)

## Conventions for every task

- Tests run in Docker only:
  `docker compose run --rm -e GOFLAGS=-buildvcs=false test go test <pkgs>`.
  Add `-e CGO_ENABLED=1` and `-race` for race runs. Sandbox cases run in the `test-sandbox`
  service. After a run that writes into the repo (`-update`), give the files back to the user
  (`chown`).
- Every function added or changed gets a unit test of its own, with a case for each branch.
  The target is 90% statement coverage of the new code.
- Keep it simple: no abstraction, option or helper that a task below does not name.
- `rune TASK`, every existing tool, schema, result and record stay byte for byte as they are
  (FR-003).
- Uncertainty never skips work: every new branch that cannot decide runs the broader scope
  and has a test that says so (FR-012 to FR-014, FR-020).
- Tests that need Git or Go make real repositories and modules in `t.TempDir()`, with
  `user.name`, `user.email` and `commit.gpgsign=false` set in the repository, never globally.
- Golden and fixture files are regenerated with `-update`, never edited by hand, and read
  before they are kept.
- New prose and comments avoid the em dash.

---

## Phase 1: Setup

**Purpose**: a known-good baseline.

- [X] T001 Run `go test ./internal/cache/... ./internal/receipt/... ./internal/cli/... ./internal/parser/... ./internal/analyzer/... ./internal/formatter/... ./internal/language/... ./internal/audit/... ./mcpserver/... ./cmd/rune/... ./test/...` in Docker on branch `065-affected-tasks` before any change, and record that they pass

---

## Phase 2: Foundational (blocking prerequisites)

**Purpose**: the change can be read from Git, decisions can be made on plain values and
rendered, and the `[affected]` attribute exists in the language with every static rule.
Every story needs this.

**CRITICAL**: no user story work can begin until this phase is complete.

### Tests for the foundation

- [X] T002 [P] Test `cache.Matcher` and `cache.ListFiles` in `internal/cache/cache_test.go`: the same matches as `expandGlobs` for `*`, `**/`, `**`, `?` and literal dots and brackets; an absolute pattern and one with a `..` segment reported as outside; `ListFiles` skips `.git` and `.rune` and returns sorted forward-slash paths (research R6)
- [X] T003 [P] Test `(*receipt.Repo).Output` in `internal/receipt/git_test.go`: output of a read, Git's message in the error of a failure, `GIT_OPTIONAL_LOCKS=0` in effect (the index file's bytes and time are unchanged after `git diff`)
- [X] T004 [P] Test the change reader in `internal/affected/changes_test.go` on real repositories: staged, unstaged and untracked changes with their origins; one entry for a path staged and changed again; a staged file deleted in the working tree; deletion; a rename as a deletion and an addition; a type change (file to symlink, skipped on Windows); a submodule (gitlink) change; an untracked nested repository (`dir/`) read as a submodule change; paths with a space, a quote, a newline, a leading dash and bytes that are not UTF-8 (skipped where the file system refuses); a project in a subdirectory, with changed paths outside it marked `Outside`; `--base` taking the merge base, so commits made on the base after the branch left it are not counted; and the fallbacks `no-repository`, `no-git` (empty `PATH`), `no-commit`, `base-unresolved`, `shallow` (a `--depth 1` clone), `git-failed` (a parser case with a truncated record); and that `.git/index` and `git status` are byte-identical after a read (research R3 to R5, FR-004 to FR-008)
- [X] T005 [P] Test decisions in `internal/affected/select_test.go` on plain values (a change set and candidates with closures and inputs): a direct match; a match on a deleted path; propagation through a dependency, an `&&` hook and an `||` hook with `via`; each unknown reason (`no-inputs`, `inputs-error`, `outside-input`, `ignored-input`) running the candidate; a `runefile` change and each change-set fallback running every candidate with no skip; `no-change` and `no-input-changed` skips; a candidate that declares no inputs running even when no file changed (precedence of research R10); outside paths and paths under `.rune/` matching nothing; a submodule change matching `**/*.go` and `third_party/**` but not `web/**` (research R6); reasons sorted; the same input giving the same decisions (research R8 to R10, FR-009 to FR-016)
- [X] T006 [P] Test the report in `internal/affected/report_test.go`: the text of `contracts/cli.md` for runs, skips, fallbacks and Go selections, five paths then `(and N more)`, quoting of odd paths; the JSON of `contracts/report.md` with `pathBytes` for a path that is not UTF-8, every list in order, two reports of the same input equal apart from `selectionMs`; the summary lines of `contracts/mcp-tool.md` (research R15, FR-024 to FR-026)
- [X] T007 [P] Test `[affected]` in the front end: `internal/parser/affected_test.go` (both forms, spans); `internal/analyzer/affected_test.go` (every RUNE2025 case of `contracts/runefile-attribute.md`, including `base` and `dryRun` parameters, `[service]`, and the `T__affected` name clash with a task and with a service tool); `internal/formatter` round trip; `internal/language/builtin_test.go` and `completion_test.go` (the attribute, its adapter and argument); new corpus and fmt fixtures `testdata/corpus/affected.{rune,ast}` and `testdata/fmt/affected.{rune,fmt}` (research R16, FR-017, FR-028)

### Implementation for the foundation

- [X] T008 [P] Export `Matcher` (compiled from patterns, with `Match(rel string) bool` and an outside check) and `ListFiles(root string) ([]string, error)` in `internal/cache/cache.go`, built from `globToRegexp` and the walk of `expandGlobs`, which then use them
- [X] T009 [P] Add `(*Repo).Output(ctx, args ...string) ([]byte, error)` to `internal/receipt/git.go` over `runGit`
- [X] T010 Implement `internal/affected/changes.go`: `Baseline`, `Change`, `ChangeSet` of `data-model.md`; `Read(ctx, repo, projectDir, base string) ChangeSet` with the four reads of research R3, the merge base and fallbacks of R4, the prefix and quoting of R5, and a `-z --raw` record parser
- [X] T011 [P] Implement `internal/affected/reason.go`: the reason codes of `contracts/report.md` with their sentences
- [X] T012 Implement `internal/affected/select.go`: `Candidate`, `Node`, `Inputs`, `Decision`; `Select(changes ChangeSet, runefiles []string, candidates []Candidate, nodes map[string]Node) []Decision` with matching through `cache.Matcher`, propagation and fallbacks (research R9, R10)
- [X] T013 Implement `internal/affected/report.go`: `Report`; `Text(w, theme)`, `JSON()`, `Summary(task string)` (research R15)
- [X] T014 Add `[affected]` to the language: `ast.AttrAffected` and its accessors in `internal/ast/affected.go` and `ast.go`; the parser case in `internal/parser/attribute.go`; `CodeInvalidAffected = "RUNE2025"` in `internal/diag/codes.go`; checks in `internal/analyzer/affected.go`, wired in `analyzer.go`; the formatter case; the language registry entry in `internal/language/builtin.go`; `affected` in `editors/vscode/syntaxes/runefile.tmLanguage.json`; regenerate the corpus and fmt fixtures

**Checkpoint**: T002 to T007 pass; `rune analyze` reports every RUNE2025 case.

---

## Phase 3: User Story 1 - Run only the tasks a change affects (Priority: P1) MVP

**Goal**: `rune affected TASK...` runs the named tasks a change reaches, expands groups,
skips the rest with reasons, and runs what it runs exactly as `rune TASK` does.

**Independent Test**: quickstart scenario 1.

### Tests for User Story 1

- [X] T015 [P] [US1] Test the glue in `internal/cli/affected_test.go` on loaded Runefiles in real repositories: candidates from named tasks; a group (no body, no hooks, no `[confirm]`) expanded recursively with the arguments it passes; a task with hooks, a body or `[confirm]` selected whole, and a bodyless `[confirm]` task still asking for confirmation; a group that is a prerequisite not expanded; the same invocation once; closures through dependencies and hooks with their arguments; inputs evaluated with the run's arguments; an input expression that fails giving `inputs-error`; a module's tasks (`mod`) and an imported file's tasks matched from the project root (FR-009 to FR-011)
- [X] T016 [P] [US1] Test the run path in `internal/cli/affected_run_test.go`: only selected candidates run; their prerequisites run before them, a shared one once; a failing candidate gives the exit status, `||` hooks and stop of `rune` running the same tasks; nothing selected runs nothing and exits 0; the report goes to standard error before the run; agent preflight checks the selected candidates (FR-015, FR-016)
- [X] T017 [P] [US1] Test the command in `cmd/rune/affected_test.go`: flags; no task is a usage error (exit 2); an unknown task fails as a run does; `affected` is in `opts.Commands`, and `rune -- affected` runs a task named `affected`; help text (FR-001, FR-002)
- [X] T018 [P] [US1] Test the binary in `test/integration/affected_test.go` on quickstart scenario 1: run and skip of named tasks, the group `test` running `web-test` only, the exit status of a failing selected task

### Implementation for User Story 1

- [X] T019 [US1] Implement `internal/cli/affected.go`: `AffectedFlags`; `(e *engine) affectedSelect(invs []scheduler.Invocation) (affected.Report, []scheduler.Invocation, error)` that opens the repository, reads the change, builds candidates (groups expanded with `ResolveDep`), nodes and closures (`Deps`, `PostHooks`, `FailHooks`), evaluates inputs (keeping evaluation errors), calls `affected.Select`, and returns the selected invocations in order
- [X] T020 [US1] In `internal/cli/run.go`, add `Options.affected`; after `resolveRoots`, when it is set, print the report to standard error and replace the roots by the selection; return 0 when it is empty
- [X] T021 [US1] Add `cmd/rune/affected.go` (`newAffectedCmd`, flags of `contracts/cli.md`, `cli.Affected(opts, flags, args)`) and register it in `cmd/rune/root.go`; `cli.Affected` in `internal/cli/affected.go` resolves the Runefile and calls `execute`

**Checkpoint**: quickstart scenario 1 passes; `rune TASK` is unchanged (the existing suites pass).

---

## Phase 4: User Story 2 - Preview the selection without running anything (Priority: P1)

**Goal**: `--dry-run` prints the report and runs and writes nothing; `--json` prints the
JSON document.

**Independent Test**: quickstart scenario 2.

### Tests for User Story 2

- [X] T022 [P] [US2] Test in `internal/cli/affected_test.go`: with `--dry-run` no body, prerequisite or hook runs, no receipt signer or key is made, no cache record, receipt or `.rune/` file is written, the report goes to standard output; `--json` prints `contracts/report.md`; `--json` without `--dry-run` is a usage error (FR-023, FR-026)
- [X] T023 [P] [US2] Test in `test/integration/affected_test.go`: ten previews give the same JSON apart from `selectionMs`; `git status`, `.git/index`, the working tree and `.rune/` are byte-identical after them (SC-003, SC-004)

### Implementation for User Story 2

- [X] T024 [US2] Implement the dry run in `internal/cli/affected.go` and `run.go`: select, print (text or JSON) to standard output, return before receipts, reuse, plans and the scheduler are prepared; the `--json` check in `cmd/rune/affected.go`

**Checkpoint**: quickstart scenario 2 passes.

---

## Phase 5: User Story 3 - Uncertainty runs more, never less (Priority: P1)

**Goal**: every case Rune cannot judge runs the broader scope with its reason.

**Independent Test**: quickstart scenario 3.

### Tests for User Story 3

- [X] T025 [P] [US3] Test in `internal/cli/affected_test.go`: an input that matches a file Git ignores gives `ignored-input` naming up to three files, with one walk and one `check-ignore` per selection and no walk when no closure declares inputs; a tracked file that an ignore pattern matches is not an ignored input; a change to the Runefile, an imported file, a module file and the dotenv file each run every candidate; no repository and no Git run every candidate (FR-012 to FR-014)
- [X] T026 [P] [US3] Test in `test/integration/affected_test.go` each row of quickstart scenario 3 through the binary

### Implementation for User Story 3

- [X] T027 [US3] In `internal/cli/affected.go`, list the project once with `cache.ListFiles`, match each node's patterns, and check the union with `Repo.CheckIgnore`, setting `ignored-input` (research R7)
- [X] T028 [US3] In `internal/cli/affected.go`, pass `affected.Select` the loaded files (`rec.found()`) and the dotenv path, relative to the project root

**Checkpoint**: quickstart scenario 3 passes.

---

## Phase 6: User Story 4 - Run only the Go packages a change reaches (Priority: P2)

**Goal**: `[affected("go", packages="P")]` narrows P to the packages the change reaches.

**Independent Test**: quickstart scenario 5.

### Tests for User Story 4

- [X] T029 [P] [US4] Test `internal/affected/gopkg_test.go` on recorded `go list` output under `internal/affected/testdata/golist/` (regenerated with `-update` from real modules): decoding and errors; mapping by directory and walk-up, `testdata`, a nested `go.mod` stopping the walk, a `.go` file in a directory with no package being `go-unmapped` rather than borrowing its parent's package, `go-removed`; the affected set through imports, test imports and external test imports, one hop for tests; imports of files a build constraint excludes, read with `go/parser`; scope validation (`go-scope` for an empty pattern, a leading `-`, whitespace); manifests giving `go-module-file`; an empty selection giving `no-package-in-scope`; substitution for a variadic, a scalar, and a package outside the working directory (`contracts/go-adapter.md`, FR-017 to FR-021)
- [X] T030 [P] [US4] Test the adapter end to end in `internal/cli/affected_go_test.go` on real modules: packages `a`, `b` (imports `a`), `c` (tests import `b`), `d`; a change in `a/testdata/`; an embedded file; a `//go:build integration` file whose import is the only edge; `go.mod` changed; a workspace with two modules; a nested module; a package that fails to load; a module that is not downloaded (`GOPROXY=off`); a prerequisite that is affected; a user scope `./internal/...`; the body's flags preserved and the parameter holding the packages; `GOFLAGS=-mod=mod` in the task's environment; and in every case `go.mod`, `go.sum`, `go.work` and `go.work.sum` byte-identical after the selection (FR-008, FR-018 to FR-022)

### Implementation for User Story 4

- [X] T031 [US4] Implement `internal/affected/gopkg.go`: the graph from `go list` JSON, ignored-file imports, mapping, the affected set, scope parsing and substitution (research R12)
- [X] T032 [US4] In `internal/cli/affected.go`, run the three `go list` queries for a Go candidate from the task's working directory with its environment plus `GOPROXY=off` and `GOTOOLCHAIN=local`, two-minute timeout and 64 MiB cap, and replace the package parameter of the selected invocation (research R12)
- [X] T033 [US4] Add `docs/examples/affected-go/` (`go.mod`, packages `a` to `d` with tests, `Runefile` with `[affected("go", packages="pkgs")]`, `README.md` with the example contract's sections and a `rune affected --dry-run test` "Run it" block)

**Checkpoint**: quickstart scenario 5 passes.

---

## Phase 7: User Story 5 - Compare against a branch in CI (Priority: P2)

**Goal**: `--base REV` adds the branch's commits since the merge base.

**Independent Test**: quickstart scenario 4.

### Tests for User Story 5

- [X] T034 [P] [US5] Test in `test/integration/affected_test.go`: quickstart scenario 4 (rename, a path with a space, the base moving after the branch left it); a shallow clone and an unknown base running every task with their reasons (FR-005 to FR-007)

### Implementation for User Story 5

- [X] T035 [US5] Wire `--base` from `cmd/rune/affected.go` through `AffectedFlags` to `affected.Read`, and show the base in the report header

**Checkpoint**: quickstart scenario 4 passes.

---

## Phase 8: User Story 6 - An agent selects over MCP (Priority: P2)

**Goal**: `T__affected` for tasks marked `[affected]`, with the task tool's gate and the
command's selection.

**Independent Test**: quickstart scenario 6.

### Tests for User Story 6

- [X] T036 [P] [US6] Test `mcpserver/affected_test.go` with a fake `AffectedEngine`: the tool only for a task with `Affected` on an engine that implements the interface, and not when the task is hidden; name, description, schema (`base`, `dryRun`), annotations; `base` and `dryRun` taken out before the task's argument checks; without `dryRun` an ungranted destructive task is refused or asked about as for the task tool; with `dryRun` no grant or approval is needed and argument errors still refuse; the summary line and `structuredContent.affected`; `isError`; the audit record's `affected`; a reload adds and removes the tool (`contracts/mcp-tool.md`, FR-027 to FR-031)
- [X] T037 [P] [US6] Test `CallAffected` in `internal/cli/mcp_affected_test.go`: the same report as the command for the same arguments and base; a value the agent value policy refuses refused with and without `dryRun`; a task with `[agent-allow(pkgs="./...")]` running its whole scope with `go-policy` instead of a narrowed value the policy would refuse; the selected run going through the call's engine (approvals, sandbox); with the stub sandbox backend, the Go queries run as a confined job with the task's spec, and a sandbox that cannot start gives the whole scope with `go-metadata`, never an unconfined query; in `test-sandbox`, a Go selection inside bubblewrap without `[network]` (FR-022, FR-029, FR-030)
- [X] T038 [P] [US6] Test agreement in `test/integration/affected_test.go`: `rune mcp` on the task-level fixture, on the Go fixture and on a fallback case (a changed Runefile), `T__affected` with `dryRun` against `rune affected --dry-run --json` for the same task (equal apart from `selectionMs`), then a run (SC-005)

### Implementation for User Story 6

- [X] T039 [US6] Implement `mcpserver/affected.go`: `AffectedInfo`, `AffectedEngine`, `AffectedRequest`, `AffectedResult`, `AuditAffected`; the tool and schema built from the task's; the handler (strip, gate or argument checks, call, render)
- [X] T040 [US6] Register `T__affected` in `mcpserver/reload.go` and `server.go` next to `T`
- [X] T041 [US6] In `internal/cli/mcp.go`, set `TaskInfo.Affected` from the attribute and implement `CallAffected` on the adapter: the call's engine, `authorize`, `affectedSelect`, then `scheduler.Run` on the selection, or the report only for `dryRun`
- [X] T042 [US6] Run the Go queries through `runConfined` when the call is confined: a shell job with quoted arguments, standard output captured with the 64 MiB cap (research R13)

**Checkpoint**: quickstart scenario 6 passes.

---

## Phase 9: User Story 7 - Records never pass a subset off as the whole (Priority: P3)

**Goal**: receipts, verify, reuse, the audit log and `rune log` record the selection.

**Independent Test**: quickstart scenario 7.

### Tests for User Story 7

- [X] T043 [P] [US7] Test `internal/receipt`: `Selection` in `receipt_test.go` (round trip, omitted when nil); the `subset` reason in `verify_test.go` (FR-032, FR-033)
- [X] T044 [P] [US7] Test in `internal/cli`: a selected candidate's receipt has `selection`, its prerequisites' receipts do not (`affected_test.go`); reuse skips a subset receipt (`reuse_test.go`); after a narrowed run of a `[cache]` Go task, `rune test` with the full scope is not a cache hit (`affected_go_test.go`); `rune verify` reports `subset` (`verify_test.go`) (FR-032, FR-033)
- [X] T045 [P] [US7] Test the audit: `internal/audit` record and read of `affected`; `internal/cli/audit_test.go` writing it; `internal/cli/log_test.go` detail lines of `contracts/records.md` (FR-034)

### Implementation for User Story 7

- [X] T046 [US7] Add `Selection` to `internal/receipt/receipt.go` and `ReasonSubset` to `internal/receipt/verify.go`
- [X] T047 [US7] Record the selection on candidates' receipts in `internal/cli/receipts.go`; skip subset receipts in `internal/cli/reuse.go`; the reason's text in `internal/cli/verify.go`
- [X] T048 [US7] Add `Affected` to `internal/audit/record.go` and `read.go`, `AuditAffected` recording in `mcpserver/audit.go`, writing in `internal/cli/audit.go`, and the detail line in `internal/cli/log.go`

**Checkpoint**: quickstart scenario 7 passes.

---

## Phase 10: User Story 8 - Know when the selection pays (Priority: P3)

**Goal**: a reproducible, published timing comparison.

**Independent Test**: quickstart scenario 8.

- [X] T049 [US8] Write `test/integration/affected_bench_test.go` (`//go:build affectedbench`): generate a Go module of layered packages whose tests take a fixed time, commit it, and for a leaf change, a core change, a `go.mod` change and no change, run `rune affected test` and `rune test`, printing selection time, packages run and end-to-end times as a Markdown table (research R19)
- [X] T050 [US8] Run it in Docker, and publish the table, the machine it ran on and the command in `docs/how-to/affected.md`, with the case where the full run is as fast or faster (FR-036, SC-008)

---

## Phase 11: Polish and cross-cutting concerns

- [X] T051 [P] Write `docs/how-to/affected.md` (command, baselines, matching, groups and `[parallel]` groups running one after another, fallbacks, the Go adapter and what it needs installed, offline queries, the MCP tool, records, what the selection cannot see), and add it to `docs/how-to/README.md` and `docs/nav.yaml` (FR-035)
- [X] T052 [P] Update `docs/cli.md` (the command row; `rune -- affected` with the other built-in names), `docs/runefile.md` (the attribute), `docs/GRAMMAR.md` (the grammar line and an `Affected attribute` section), `docs/diagnostics.md` (RUNE2025), `docs/mcp.md` (`T__affected`), `docs/how-to/receipts.md` (`selection`, the `subset` reason)
- [X] T053 Measure statement coverage of the new and changed code in `test` and `test-sandbox`, and add unit tests until it is at least 90%
- [X] T054 Run lint (golangci-lint v2.14 on Go 1.27), the full suite, the race suite, the sandbox suites, `GOOS=windows` and `GOOS=darwin` vet, and the docs harness, all in Docker; fix what fails
- [X] T055 Run every quickstart scenario and record the commands and results
- [X] T056 Check `git status --ignored` for fixtures under ignored paths and `find . -user root` before committing; add an "As built" section to this file for what changed from the plan; commit as `feat(cli)!:` with a `BREAKING CHANGE:` footer that says a task named `affected` now runs with `rune -- affected`, so the release notes call it out (FR-002)

---

## Dependencies and execution order

- **Setup (Phase 1)**: no dependency.
- **Foundational (Phase 2)**: after Setup; blocks every story.
- **US1 (Phase 3)**: after Phase 2. The MVP.
- **US2 (Phase 4)** and **US3 (Phase 5)**: after US1 (they extend its glue and command).
- **US4 (Phase 6)**: after US1 (the glue); independent of US2, US3.
- **US5 (Phase 7)**: after US1; the reader already supports the base (T010).
- **US6 (Phase 8)**: after US1 and US2 (the dry run); uses US4's queries for T042.
- **US7 (Phase 9)**: after US1 and US6 (records of both surfaces); its subset cases need US4.
- **US8 (Phase 10)**: after US4.
- **Polish (Phase 11)**: after the stories.

Within a phase, tests first and failing, then the implementation in task order.

## Parallel opportunities

- Phase 2: T002 to T007 together; then T008, T009, T011 together, T014 alongside T010 to T013.
- US1: T015 to T018 together.
- US4 and US5 can proceed side by side after US1; so can US6's `mcpserver` work (T036, T039,
  T040) once Phase 2 is done.
- US7: T043 to T045 together.
- Polish: T051 and T052 together.

```text
Phase 2 tests:  T002 cache | T003 receipt | T004 changes | T005 select | T006 report | T007 front end
US1 tests:      T015 glue | T016 run path | T017 command | T018 binary
```

## Implementation strategy

1. **MVP**: Phases 1 to 3. `rune affected` runs and skips whole tasks with reasons.
2. Add US2 (preview) and US3 (fallbacks): the selection can be inspected and is safe.
3. Add US4 (Go packages) and US5 (`--base`): the narrowing the issue is about, and CI use.
4. Add US6 (MCP) and US7 (records): agents use it, and nothing passes a subset off as the
   whole.
5. Add US8 (timing), then the polish phase and the two review rounds.

## As built

What changed from the plan and the contracts while building it:

- T016's run-path tests are in `internal/cli/affected_test.go` (`TestAffectedRun`), not a file
  of their own. T029 tests `internal/affected/gopkg.go` with a fake `go` runner whose output is
  inline in the test, not recorded under `testdata/golist/`; real modules are covered by
  `internal/cli/affected_go_test.go`.
- The text report shows each candidate's first reason and `(and N more)`, not up to five
  paths. A fallback is the line `affected: REASON: every task runs`. A package's reason names
  the import path (`imports example.com/affected/a`). The contracts' examples are updated.
- The log detail line is `affected: ran N of M UNIT since BASE`, with ` (CODE)` when there was
  a fallback or a whole-scope Go reason, and `dry run, would run` for a dry run.
- A skipped Go candidate (`no-package-in-scope`) keeps its `packages` in the report.
- Paths under a `.rune` directory are left out of the change: cache inputs never hold them,
  and the receipt snapshot leaves `.rune` out too.
- A change that `git diff` cannot show, a file marked assume-unchanged or skip-worktree,
  runs every candidate (`hidden-changes`).
- A second `[affected]` on a task gives the analyzer's usual "given twice" message under
  RUNE2025. `[affected(packages="x")]` without an adapter is a parse error, as for
  `[problems]`.
- `[affected]` cannot be on an `[applies]` task (RUNE2025): an agent's call claims the plan
  before the selection, so a selection of nothing would leave the claim unfinished, and the
  plan, not the change, decides what such a task does. `rune affected` on the command line
  selects before it claims, so it needs no such rule.
- `rune affected` prints the same note as `rune verify` when the Runefile has a task named
  `affected`.
- A confined Go query runs in the resolved project directory, so `narrowGo` resolves the
  root and the working directory it maps paths against; without that a project reached
  through a symbolic link mapped nothing and ran its whole scope.
- A changed submodule is `go-unmapped`: the packages inside it are not in the graph a
  directory walk can find.
- The narrowed value is checked against the parameter's type, as binding checks it: an
  `enum` that does not list it runs the whole scope (`go-scope`).
- On the agent surface the engine does not re-check undeclared arguments: the server's gate
  refuses them before `CallAffected`, as for every tool.
- `--set` is not listed: the root command never reads it (true before this change).
- The Go example's parameter is `pkgs:raw`: it holds several packages for the shell to split,
  which the docs harness's quoting check requires to be declared.
- Not tested directly: that `markIgnoredInputs` lists the project once and calls
  `check-ignore` once per selection (T025); it is one call in the code.

