---

description: "Task list for spec 063: structured problems from task output"
---

# Tasks: Structured Problems from Task Output

**Input**: Design documents from `/specs/063-task-problems/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Required. Constitution Principle VI and spec FR-035 ask for them. In every phase the
test tasks come first, and a test is written and seen to fail before the change that makes it
pass.

**Organization**: Tasks are grouped by user story. Paths are from the repository root.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (a different file from the tasks beside it, no dependency on an
  incomplete task)
- **[Story]**: The user story the task belongs to (US1 to US5)

## Conventions for every task

- Tests run in Docker only:
  `docker compose run --rm -e GOFLAGS=-buildvcs=false test go test <pkgs>`.
  Add `-e CGO_ENABLED=1` and `-race` for race runs. After a run that writes into the repo
  (`-update`), give the files back to the user (`chown`) as the memory note says.
- Every function added or changed gets a unit test of its own, with a case for each branch.
  The target is 90% statement coverage of the new code.
- Keep it simple: no abstraction, option or helper that a task below does not name.
- A call in which no task with `[problems]` runs its body keeps today's path: no tap is
  installed, `Result.Problems` stays nil, and its text and structured content are byte for byte
  unchanged.
- Golden and fixture files are regenerated with `-update`, never edited by hand, and read
  before they are kept.
- New prose and comments avoid the em dash.

---

## Phase 1: Setup

**Purpose**: a known-good baseline, and the real tool outputs every adapter test needs.

- [X] T001 Create branch `063-task-problems` from `main`, then run `go test ./mcpserver/... ./internal/cli/... ./internal/parser/... ./internal/analyzer/... ./internal/formatter/... ./internal/language/... ./test/...` in Docker before any change and record that it passes
- [X] T002 [P] Write the sample projects the recordings come from under `internal/problems/testdata/projects/`: `go/` (a module `example.com/app` with a failing `t.Errorf` test in `internal/parse/parse_test.go`, a failing subtest, a panicking test, a test failing with `t.Fail()`, a package that does not compile with a multi-line type error, and a passing package), `ts/` (a `tsconfig.json` and files with a type error, a message chain, and a file whose name has a space), `eslint/` (a flat config and files with an error, a warning, a parse error), `pytest/` (a failing assertion, a failing test in a class, a parametrized failure, a module that fails to import), `tofu/` (a configuration with an unsupported argument, an undeclared variable, and a deprecation warning when the tool gives one)
- [X] T003 Write `.docs/scripts/2026-11-30-record-problem-fixtures.sh`: safe to rerun (skips a recording whose files exist unless `--force`), runs each tool in a container against its project from T002 (Go from `golang:1.27-bookworm`: `go build ./...`, `go vet ./...`, `go test ./...`, `go test -v ./...`, `go test -json ./...`; `node:22` with pinned `typescript` and `eslint` installed into a throwaway directory: `tsc --noEmit`, `tsc --noEmit --pretty`, `eslint .`, `eslint --color .`, `eslint --format json .`; `python:3.13` with pinned `pytest`: `pytest`, `pytest --junitxml=build/junit.xml`; `ghcr.io/opentofu/opentofu` pinned: `tofu validate`, `tofu validate -no-color`, `tofu validate -json`), writes each run's stdout, stderr and exit status to `internal/problems/testdata/recorded/<tool>/<case>.{stdout,stderr,exit}` (and the JUnit file as `<case>.junit.xml`), replaces the container's absolute project path in every recording with the placeholder `@ROOT@` (so tests substitute their own directory on any OS), records every tool and image version in `internal/problems/testdata/recorded/VERSIONS`, and chowns what it wrote to the caller; show the script to the maintainer and wait for approval
- [X] T004 Run the approved script, check every recording against what the tool prints (read each file), and commit nothing yet; if a tool cannot be run, stop and report which and why

---

## Phase 2: Foundational (blocking prerequisites)

**Purpose**: the attribute exists in the language; a parsed body's output reaches a per-run
parser; the server can carry, bound and render problems. Every story needs this.

### Tests for the foundation

- [X] T005 [P] Parser tests in `internal/parser/problems_test.go`: `[problems("go")]` gives kind `problems` with `Str` `go` and no `Allow`; `[problems("go", format="json")]` and `[problems("pytest", report="r.xml")]` keep the pairs in source order with their spans; `[problems]`, `[problems()]`, `[problems(go)]`, `[problems("go" format="json")]` and `[problems("go", format=json)]` are parse errors with one diagnostic each; `TestParserKnowsAllASTAttributes` passes with the new name
- [X] T006 [P] Analyzer tests in `internal/analyzer/problems_test.go`, one case per row of the diagnostics table in `contracts/runefile-attribute.md`, each asserting code `RUNE2023`, the exact message and the span: no adapter, unknown adapter `ruff`, a near miss (`golang` suggests `go` when the helper finds it close), unknown argument `style`, duplicate `format`, `format="json"` on `tsc`, `format="xml"` on `go`, `report` on `go`, `report` values `""`, `"/x.xml"`, `"C:\\x.xml"`, `"\\\\host\\x.xml"`, `"../x.xml"`, `"a/../../x.xml"`, a second `[problems]` with the related location; and valid cases for every adapter with each format it reads, `report="build/junit.xml"`, and `[problems]` on a private task (no diagnostic)
- [X] T007 [P] Unit tests in `internal/ast/problems_test.go`: `ProblemAdapters` lists exactly `go`, `tsc`, `eslint`, `pytest`, `tofu` with the formats of `data-model.md`; `(*Task).Problems()` returns `ProblemsSpec{Adapter: "go", Format: "text"}` for `[problems("go")]`, `Format: "json"` when given, `Report` for pytest, and `ok == false` without the attribute
- [X] T008 [P] Formatter and dump fixtures: `testdata/fmt/problems.rune` and `.fmt` (every adapter, arguments in both orders, kept as written, spacing normalised to `[problems("go", format="json")]`), `testdata/corpus/problems.rune` and `.ast`; generate with `-update` and read them
- [X] T009 [P] Language registry tests in `internal/language/hover_test.go` and `internal/language/completion_test.go`: hover on `problems` shows the signature and documentation of `contracts/runefile-attribute.md`; completion offers it; `TestRegistryMatchesASTAttributes` passes
- [X] T010 [P] Line reader tests in `internal/problems/lines_test.go`: lines split at line feed with a trailing carriage return removed; a last line without a line feed is delivered by `close`; the same bytes split into any writes (random splits, 1,000 cases) give the same lines; a line over 65,536 bytes delivers its first 65,536 bytes once and reports that it was cut; ANSI stripping removes CSI (`\x1b[1;31m`, `\x1b[0m`, `\x1b[2K`), OSC (`\x1b]8;;url\x07`, terminated by BEL and by `ESC \`), and two-byte escapes, and keeps all other bytes
- [X] T011 [P] Path tests in `internal/problems/paths_test.go`: a relative path is resolved from `Dir` and published relative to `Root` with forward slashes; an absolute path inside `Root` and one inside `Root` through a symbolic link of it (a temp dir and a link to it) are published relative; a path outside stays as printed; `C:\a\b.ts`, `C:/a/b.ts` and `\\host\share\b.ts` are absolute on every host and stay as printed off Windows; on Windows (build-tagged test) a path inside `Root` with a different drive-letter case is relative; the Go module lookup finds the nearest `go.mod` at or above `Dir`, reads a quoted and an unquoted `module` line, maps `example.com/app/internal/parse` to its directory, returns nothing for a package outside the module, for a package path with a `..` element (`example.com/app/../../etc`) and for one whose joined path leaves `Root`, and a missing file keeps the printed name
- [X] T012 [P] Run tests in `internal/problems/run_test.go` with a test adapter: problems keep their order and drop exact duplicates; the 101st problem is counted in `Found` and not kept, and the report is incomplete with one warning; at most 5 distinct warnings, a repeated one kept once; the tail keeps the last 2,048 bytes of both streams in write order and the fallback is its last 20 lines; the fallback is present when the report is incomplete, or when `Finish(true)` and no kept problem is an error, and absent otherwise; `Write` returns `len(p), nil` for every input; concurrent writes to stdout and stderr from two goroutines are race-free (run with `-race`); a document format captures at most 4 MiB and reports the cut; after 50 MB fed as one line and as 1,000,000 short lines, the line buffers, the capture, the problems, the pending Go locations and the tail are each within their bounds (SC-004)
- [X] T013 [P] Server tests in `mcpserver/problems_test.go`: bounding of every field to the sizes of `contracts/mcp-results.md` with the ` [cut N bytes]` marker; control characters other than tab become spaces, line feeds kept in message and fallback only; invalid UTF-8 becomes U+FFFD; a line or column below 1, a column without a line and a line without a file are removed; an unknown severity becomes `error`; flattening keeps report order and at most 100 problems, sets `Listed`, and marks each report that lost one incomplete; `Found` is raised to at least the problems a report gave; the text section matches the example and every line form of `contracts/mcp-results.md` (header with and without `listed` and `incomplete`, singular `1 problem`, warnings, locations with file only, file and line, all three, none, code, identity with test, package, both, continuation lines indented by 4 spaces, at most 20 problems then `[N more problems not shown]`), with no final line feed
- [X] T014 [P] Structured tests in `mcpserver/structured_test.go`: the output schema of every tool has `problems` and `problemReports` as in `contracts/mcp-results.md`, closed, with descriptions, identical for every tool; a result with reports has both keys (`problems` is `[]` when empty); a result without has neither, and its JSON is byte for byte today's; `renderText` places the section after the failure summary and before the fix suggestion; every existing assertion in this file passes unchanged
- [X] T015 [P] Engine tests in `internal/cli/problems_test.go` with a fake adapter spec (a task with `[problems("go")]` whose body echoes a compiler line): a parsed task's report is in `Result.Problems` with its task name; output Rune writes itself (`running:`, a banner) is not parsed; with a secret in the environment printed by the body, no field of the report holds it; a task without the attribute installs no tap (its writers are the call's own) and `Result.Problems` is nil; a cache hit gives no report; a `||` hook with `[problems]` gives a report; a task with `[working-directory("sub")]` that prints `x.go:3:1: msg` gives file `sub/x.go`, and one with `[no-cd]` resolves from the invocation directory; the exit code and `isError` are those of the same call without the attribute; the command line path (`rune test` through `execute`) parses nothing

### Implementation of the foundation

- [X] T016 Add `AttrProblems = "problems"` (comment naming spec 063) to `internal/ast/ast.go`, append it to `KnownAttributes`, add `ProblemsSpec{Adapter, Format, Report string}`, `ProblemAdapters` (adapter name to its formats and whether it takes `report`, per `data-model.md`: "`json` only for `go`, `eslint`, `tofu`"; "`report` only for `pytest`; relative, not empty, no `..` element"), `ProblemsReportPath(text string) error`, and `(*Task).Problems() (ProblemsSpec, bool)` (format defaults to `text`); print the attribute in `internal/ast/dump.go`
- [X] T017 Parse `problems` in `internal/parser/attribute.go`: `(`, a STRING into `a.Str` (error `problems(...) requires an adapter name` when missing), then, after each `,`, `parseNamedStrings` into `a.Allow`, then `)`; recovery like `parseNamedStringArgs`
- [X] T018 Add `CodeInvalidProblems = "RUNE2023"` with a comment listing its cases to `internal/diag/codes.go`; add `checkProblems` in `internal/analyzer/problems.go` with the messages of `contracts/runefile-attribute.md` and `firstOf` for the duplicate, and call it in `internal/analyzer/analyzer.go`
- [X] T019 [P] Print `[problems("ADAPTER", name="value", ...)]` in `internal/formatter/formatter.go`
- [X] T020 [P] Add the `problems` entry of `contracts/runefile-attribute.md` to `internal/language/builtin.go`
- [X] T021 [P] Add `problems` to the attribute pattern of `editors/vscode/syntaxes/runefile.tmLanguage.json`
- [X] T022 Create `internal/problems/doc.go` (package doc: what the package reads, that output is data, the bounds) and `internal/problems/lines.go`: the per-stream line reader (`write`, `close`, 65,536-byte line bound with a cut flag) and `stripANSI`
- [X] T023 Create `internal/problems/paths.go`: `isAbs` (host absolute, or Windows drive or UNC on any host), `publish(printed, base string) string` (research R11, both `Root` and its `filepath.EvalSymlinks` form, case-insensitive on Windows), and `goModule(dir string) (modDir, modPath string)` with `packageDir(pkg string) (string, bool)`, cached per run; `packageDir` refuses a package path that is absolute or has a `..` element, and the caller stats a joined path only when it is inside `Root` (FR-030)
- [X] T024 Create `internal/problems/run.go`: `Problem`, `Report`, `Env`, `Run`, `Start(spec ast.ProblemsSpec, env Env) *Run`, `(*Run).Stdout()`, `(*Run).Stderr()`, `(*Run).Finish(failed bool) Report`, the per-run mutex, problem collection with exact-duplicate removal and the bound of 100 (counted past it), warnings (at most 5, distinct), the incomplete flag, the 2,048-byte tail and the 20-line fallback, the 4 MiB document capture, and the `adapter` interface (`line(stream int, text string)`, `endStream(stream int)`, `finish()`) the adapters implement; adapters are built by a `newAdapter(spec)` switch in `run.go` that returns nil (read nothing) for an adapter not built yet; each adapter task below adds its case
- [X] T025 Create `mcpserver/problems.go`: `Problem` and `ProblemReport` with the JSON names of `data-model.md` (`omitempty` on optional fields, `Problems []Problem` tagged `json:"-"`), the severity constants, the bounds of `contracts/mcp-results.md` as constants, `boundProblems(reports []ProblemReport) ([]Problem, []ProblemReport)` reusing `boundField`, and `renderProblems(list []Problem, reports []ProblemReport) string`; add `Problems []ProblemReport` to `Result` in `mcpserver/server.go` with a doc comment on what the engine sets and what the server sets
- [X] T026 In `mcpserver/handler.go`, have `capResult` (in `mcpserver/structured.go`) bound the problems once and keep the flat list and the reports on the result it returns (unexported fields), and have `renderText` add the section after the failure summary; in `mcpserver/structured.go` add `Problems []Problem json:"problems,omitzero"` and `ProblemReports []ProblemReport json:"problemReports,omitzero"`, set from the bounded value, and the two schemas through `closedObject` and `typed`, with a severity `enum` and `minimum: 1` on line and column
- [X] T027 Give `runExecutor` in `internal/cli/run.go` and `runConfined` in `internal/cli/sandboxexec.go` a `stderr io.Writer` parameter used where they used `e.opts.Stderr` for the body; `runBodyTo` passes `e.opts.Stderr`; run the existing `internal/cli` tests unchanged
- [X] T028 Create `internal/cli/problems.go`: `problemRuns` (root, mask set, `reachTasks` order of the called task, a mutex, the runs in start order) with `start(task *ast.Task, dir string) (stdout, stderr io.Writer, finish func(failed bool))` that wraps each tap in `maskWriter` and flushes both before `Run.Finish`, and `reports() []mcpserver.ProblemReport` sorted by reach index then start order, converting `problems.Report` and adding `Task` and `Adapter` to each problem; add the `problems *problemRuns` field to `engine` in `internal/cli/run.go`; in `runBodyTo`, when `e.problems != nil` and the task has `[problems]`, wrap stdout and stderr with `io.MultiWriter` and call `finish(err != nil)` after the executor returns
- [X] T029 In `mcpAdapter.call` in `internal/cli/mcp.go`, set `eng.problems` for every call and fill `res.Problems` from `eng.problems.reports()` after the flush; leave it nil when no run was recorded
- [X] T030 Run T005 to T015 and the existing tests of every package touched; all pass, and no existing assertion was changed

**Checkpoint**: the attribute is checked; a parsed body's output reaches its run; the result
carries, bounds and renders reports. No adapter parses anything yet.

---

## Phase 3: User Story 1 - Go to the failing line of a Go test (Priority: P1) MVP

**Goal**: `[problems("go")]` and `[problems("go", format="json")]` give the file, line, message,
test and package of Go test failures and compiler errors.

**Independent Test**: the integration test of T036 against a temporary module with one failing
test, through the real binary, on stdio and HTTP.

### Tests for User Story 1

- [X] T031 [P] [US1] Golden fixture test in `internal/problems/golang_test.go`: for every recording under `testdata/recorded/go/`, copy the recorded project to a temp dir, replace `@ROOT@` in its stdout and stderr with that dir (OS separators), feed them in random-sized writes to a run with `Dir` and `Root` set to it, and compare the report with `<case>.want.json` (generated with `-update`, then checked by hand against the raw output: every location, message, test and package)
- [X] T032 [P] [US1] Rule tests in `internal/problems/golang_test.go`, one per row of the go table in `contracts/adapters.md`: `# PKG`, `# [PKG]` and ` [PKG.test]` headers; a compiler error with and without a column; a Windows path `C:\work\app\main.go:12:5: undefined: x` and a path with a space; tab continuation lines joined with a line feed; default and verbose test forms, subtests (a parent with a failed subtest gets no `test failed`), deeper-indented continuation lines, `--- PASS` dropping pending locations in the verbose form; `panic:` with no location; `test failed` with no location; package lines setting the package; `package failed` only when the package has no other problem in either stream; the same compiler error for a package and its test variant kept once; pending locations over 100 make the report incomplete
- [X] T033 [P] [US1] JSON tests in `internal/problems/golang_test.go`: the `-json` recording gives the same problems as the text recording of the same run; events of two packages and two tests interleaved line by line keep their own package and test; `build-output` and `build-fail` events; a non-event line read as text; a line starting with `{` that does not decode counted and warned once; no event at all gives the warning naming `go test -json`
- [X] T034 [P] [US1] Module tests in `internal/problems/golang_test.go`: a test log location is published as `internal/parse/parse_test.go` when the module maps the package and the file exists, and as `parse_test.go` with the package otherwise

### Implementation for User Story 1

- [X] T035 [US1] Create `internal/problems/golang.go`: the text rules of research R8 per stream (headers, compiler lines, continuation lines, verbose detection, test names from `=== RUN|CONT|NAME|PAUSE` and `--- FAIL|PASS|SKIP`, pending locations bounded at 100, `panic:`, package lines, `test failed` and `package failed` decided in `finish`), the event rules of research R9 for `format="json"`, and the package-directory lookup of research R10 through `paths.go`; add its case to `newAdapter` in `run.go`
- [X] T036 [US1] Integration test in `test/integration/problems_mcp_test.go`: a temporary module (written by the test) with one failing `t.Errorf` test and the Runefile `[problems("go")]\ntest:\n    go test ./...`; over stdio and HTTP the result is an error with `go test`'s exit status, `problems` holds exactly the failure with file `internal/parse/parse_test.go`, the line of `t.Errorf`, the message, test and package, the text section lists it after `[exit 1]`, the structured content validates against the tool's schema; with `[agent-output(tail="2")]` added the problem is still listed while the stdout field no longer holds its line (SC-001); start the server with `--sandbox off` like the other integration tests in the non-privileged container, and give the body the `HOME`, `GOCACHE`, `GOPATH` and `GOFLAGS` it needs to build (check what `agentRunEnv` passes, and set them through `[env]` in the test Runefile when it does not); skip with a message when `go` is not on `PATH`
- [X] T037 [US1] Run T031 to T036 in Docker, with `-race` for `internal/problems` and `internal/cli`

**Checkpoint**: the issue's Go example works end to end. MVP.

---

## Phase 4: User Story 2 - The outcome never depends on the parser (Priority: P1)

**Goal**: an empty list never makes a failure pass, warnings never make a success fail, and
output Rune does not understand gives a warning and fallback text, never a made-up problem.

**Independent Test**: the cases of T038 and T039 compared with the same tasks without the
attribute.

### Tests for User Story 2

- [X] T038 [P] [US2] Engine tests in `internal/cli/problems_test.go`: a task with `[problems("go")]` that prints nothing the adapter knows and exits 2 gives `[exit 2]`, `isError`, `problems: []`, and a report with `complete: true` and the fallback; a task that prints a Go compiler line and exits 0 gives a success with one error problem; a cancelled call gives a report and the cancelled outcome of spec 057; for each case the exit code, `isError` and the stdout and stderr fields equal those of the same task without the attribute (SC-003, FR-005)
- [X] T039 [P] [US2] Integration cases in `test/integration/problems_mcp_test.go` with tasks that `cat` recordings: `[problems("eslint", format="json")]` on a non-JSON output (incomplete, warning, fallback, exit status kept); `[problems("tofu", format="json")]` on a recording whose `format_version` the test rewrites to `2.0` (warning naming the version, no problem); `[problems("go", format="json")]` on plain `go test` output (the warning names `-json`, the text problems are still listed); a secret exported as `API_TOKEN` in the server's environment, as the spec 057 integration test does, that the task prints inside a problem message, a file path and the fallback, is absent from the whole result (SC-005)

### Implementation for User Story 2

- [X] T040 [US2] Fix whatever T038 and T039 show in `internal/problems/run.go`, `internal/cli/problems.go` or `mcpserver/problems.go`; no code that computes the exit code or `isError` may read a problem (research R21)

**Checkpoint**: parsing is advisory everywhere.

---

## Phase 5: User Story 3 - Lint, type and infrastructure errors from other tools (Priority: P1)

**Goal**: the `tsc`, `eslint`, `pytest` and `tofu` adapters read the forms of
`contracts/adapters.md`.

**Independent Test**: each adapter's golden fixture test over its recordings.

### Tests for User Story 3

- [X] T041 [P] [US3] Tests in `internal/problems/tsc_test.go` (each golden test of T041 to T044 uses the `@ROOT@` substitution of T031): golden over `testdata/recorded/tsc/` (plain and pretty recordings of the same run give the same problems); rules: the three line forms, `warning` and `message` severities, message-chain continuation lines, a code frame after an empty line not read, the `Found N errors` footer and its table not read, a path with a space, a Windows path `C:\work\app\src\a.ts(3,7): error TS1005: ';' expected.`
- [X] T042 [P] [US3] Tests in `internal/problems/eslint_test.go`: golden over `testdata/recorded/eslint/` (stylish and JSON of the same run give the same problems); rules: file header lines, the summary lines not read as files, a message without a rule, rule ids with `/` and `@`, `0:0` gives no location, absolute paths made relative, a Windows path header; JSON: leading `npm run` banner lines skipped, stylish output under `format="json"` gives the warning naming `--format json`, a malformed document keeps problems decoded before the error and warns, a document cut at 4 MiB keeps earlier problems and warns, severity 1 and 2
- [X] T043 [P] [US3] Tests in `internal/problems/pytest_test.go`: golden over `testdata/recorded/pytest/` for text and for the JUnit report; rules: a failure block's `E` lines as message and its last `FILE:LINE: NAME` as location and code, intermediate `FILE:LINE: in f` lines ignored, summary lines matched in order to blocks by name (two blocks with the same name), a class method and a parametrized test, a collection `ERROR PATH - MESSAGE` with the file, a summary line without a block; report: test `classname.name`, a report not written during the run (the warning names `--junitxml=PATH`), a report that is a symbolic link out of the project, a report that is a directory, a named pipe in its place (Unix, the call does not block), a report over 4 MiB, invalid XML, a secret inside the report masked in every field
- [X] T044 [P] [US3] Tests in `internal/problems/tofu_test.go`: golden over `testdata/recorded/tofu/` (boxed text, `-no-color` text and `-json` of the same configuration give the same problems); rules: `Error:` and `Warning:` blocks, the `on FILE line N` line, source and box lines not read, a block without `on` has no location, `SUMMARY: DETAIL`; JSON: a diagnostic without `range`, `format_version` `1.0` and `1.9` read, `2.0` warned with no problem, leading non-JSON lines skipped, text output under `format="json"` gives the warning naming `-json`, malformed JSON warned

### Implementation for User Story 3

- [X] T045 [P] [US3] Create `internal/problems/tsc.go` (research R12) and add its case to `newAdapter`
- [X] T046 [P] [US3] Create `internal/problems/eslint.go` (research R13, the JSON document decoded at `finish` with a streaming `json.Decoder`) and add its case to `newAdapter`
- [X] T047 [P] [US3] Create `internal/problems/pytest.go` (research R14) with the report read through `os.OpenRoot` of `Root`, the before and after state compared, and the open flags of `internal/problems/openflag_unix.go` (`syscall.O_NONBLOCK`) and `internal/problems/openflag_other.go` (0); add its case to `newAdapter`
- [X] T048 [P] [US3] Create `internal/problems/tofu.go` (research R15) and add its case to `newAdapter`
- [X] T049 [US3] Run T041 to T048 in Docker, with `-race` for `internal/problems`

**Checkpoint**: all five adapters read their recordings.

---

## Phase 6: User Story 4 - Problems of several tasks in one call (Priority: P2)

**Goal**: each problem names the task that printed it, under parallel runs, and reports come in
a fixed order.

**Independent Test**: T050 with two `[parallel]` dependencies writing in small alternating
pieces.

### Tests for User Story 4

- [X] T050 [P] [US4] Engine tests in `internal/cli/problems_test.go`: `check: lint test` with `[parallel]`, `lint` printing ESLint stylish lines and `test` printing Go lines in many small writes with sleeps between them; every problem names its own task and adapter; the problems equal those of each task called alone; the reports are in the order `check`, `lint`, `test` (reach order), in 20 repeated runs; `check` without `[problems]` still gets both reports; a task that runs twice (as a dependency and a `||` hook) has two reports in start order; a parsed task that an earlier failure stopped from running has no report

### Implementation for User Story 4

- [X] T051 [US4] Fix whatever T050 shows in `internal/cli/problems.go`

**Checkpoint**: task identity holds under parallel output.

---

## Phase 7: User Story 5 - Read problems as text or as fields (Priority: P2)

**Goal**: text clients get the section; structured clients get fields the schema declares; both
agree.

**Independent Test**: T052 through the real binary.

### Tests for User Story 5

- [X] T052 [P] [US5] Integration test in `test/integration/problems_mcp_test.go`: for every task of the test Runefile (each adapter on its recordings, a flood of 100,000 Go compiler lines, one 50 MB line, a task without `[problems]`), validate the structured content against the tool's output schema; check that the n-th problem of the text section is the n-th problem of `problems` (same location, severity, message first line, code and identity); check the whole result stays within the bounds of `contracts/mcp-results.md` (SC-004); check the task without the attribute gives the result of spec 057 byte for byte (SC-007); check that a passing parsed task's text has `<task>: go text, 0 problems`
- [X] T053 [P] [US5] Audit test in `test/integration/problems_mcp_test.go`: with an audit log, the record of a call with problems holds no problem or report text (FR-031)
- [X] T054 [P] [US5] Sandbox case in `test/integration/problems_mcp_test.go`, named so the `test-sandbox` service's `-run Sandbox` selects it: with the sandbox enforced, a task with `[problems("go")]` that prints a recorded compiler error gives the same problem as unsandboxed (FR-032); and a unit test in `internal/cli/problems_test.go` that a call through the adapter the endpoint of an `agent` task builds also fills `Result.Problems`

### Implementation for User Story 5

- [X] T055 [US5] Fix whatever T052 to T054 show in `mcpserver/problems.go`, `mcpserver/structured.go` or `mcpserver/handler.go`

**Checkpoint**: both forms agree and are bounded.

---

## Phase 8: Polish and cross-cutting concerns

- [X] T056 [P] Document `[problems]` in `docs/runefile.md` (attribute table and a section with the example of the issue), add the grammar line to `docs/GRAMMAR.md`, add `RUNE2023` with its cases to `docs/diagnostics.md`
- [X] T057 Add a section "Problems from task output" to `docs/mcp.md`: what an agent gets, the adapters table with the forms read, the flags each format needs, what is not read, the tool versions from `VERSIONS`, the coordinate conventions of research R16, the text section, the structured fields, the bounds, and that the outcome never depends on it; include one real result: run the integration test's Go module through the built binary and paste the text and the structured `problems` unchanged, with the sizes measured
- [X] T058 Run `go test ./test/docs/...` in Docker; fix any example or link the harness rejects
- [X] T059 Run the whole suite, the race suite and `golangci-lint run` (v2.14 image) in Docker; measure coverage of `internal/problems`, `mcpserver/problems.go` and `internal/cli/problems.go` (at least 90% of statements) and add tests for what is missing
- [X] T060 Run every scenario of `quickstart.md` and record the commands and results in the pull request description
- [X] T061 Check `git status --ignored` for fixtures under ignored paths, and `find . -user root` for files a container left, before committing

---

## Dependencies and execution order

- **Phase 1** (T001 to T004): T003 waits for T002; T004 waits for the maintainer's approval of
  T003. Every adapter's golden test needs T004.
- **Phase 2** (T005 to T030): needs Phase 1 only for T001. Blocks every story.
- **US1** (T031 to T037), **US3** (T041 to T049): need Phase 2 and T004; independent of each
  other; the four adapters of US3 are independent files.
- **US2** (T038 to T040): needs Phase 2; T039 needs the eslint and tofu adapters (US3) and the
  go adapter (US1) for its recordings.
- **US4** (T050, T051): needs Phase 2, the go adapter (US1) and the eslint adapter (US3).
- **US5** (T052 to T055): needs all adapters.
- **Polish** (T056 to T061): after the stories.

## Parallel opportunities

- T002 while T001 runs.
- T005 to T015 are separate files: write them together.
- T019, T020, T021 together; T022 and T023 together.
- In US3, T041 to T044 together, then T045 to T048 together.
- T056 while T052 and T053 run.

```text
Example (US3): write tsc_test.go, eslint_test.go, pytest_test.go, tofu_test.go at once;
then tsc.go, eslint.go, pytest.go, tofu.go at once; then run T049.
```

## Implementation strategy

1. Phases 1 and 2: the recordings, the attribute, the plumbing and the server side.
2. US1: the Go adapter and the issue's example through the binary. Stop and check: this is the
   MVP.
3. US3 then US2: the other adapters, then the outcome and fallback cases that use them.
4. US4 and US5: identity under parallel runs, and the text and schema agreement.
5. Polish: docs with a real result, the full gate set, coverage.
