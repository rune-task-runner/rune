# Feature Specification: Structured Problems from Task Output

**Feature Branch**: `063-task-problems`

**Created**: 2026-11-30

**Status**: Draft

**Input**: GitHub issue [#57](https://github.com/rune-task-runner/rune/issues/57) (backlog
SMART-1): "Return structured diagnostics from task output with [problems]". Builds on the
output limit (#40, spec 042), structured results (#42, spec 044) and per-task output tails
and failure summaries (#55, spec 057). Related: accurate exit codes (#33).

## Overview

A failing test or compiler task can write hundreds of lines when the next step is to edit one
line of one file. An agent today gets those lines, cut to the output limit, and has to find the
failure in them. With `[agent-output]` (spec 057) it gets fewer lines, but still text. When the
failure sits in the middle of a long output, the cut can remove it before the agent sees it.

This feature adds one task attribute that names a parser for the task's output:

```rune
[problems("go")]
test:
    go test ./...
```

An agent that calls `test` over MCP receives, next to the output it receives today, a list of
problems: each with a message and, when the tool printed them, the file, line, column, severity,
rule or diagnostic code, the test and the package. Rune reads the task's output as it is
written, so a problem in the middle of a long output is found even when the result keeps only
the end.

| Adapter | Tool | Formats Rune reads |
|---|---|---|
| `go` | `go build`, `go vet`, `go test` | the plain text the tools print; with `format="json"`, the events of `go test -json` |
| `tsc` | TypeScript compiler | the plain text, with or without `--pretty` |
| `eslint` | ESLint | the default `stylish` text; with `format="json"`, the output of `eslint --format json` |
| `pytest` | pytest | the plain text; with `report="PATH"`, the JUnit XML file that `pytest --junitxml=PATH` writes |
| `tofu` | `tofu validate` | the plain text; with `format="json"`, the output of `tofu validate -json` |

| Question | Today | After |
|---|---|---|
| Where is the failure? | In the text, if the cut kept it | In a list with file, line and column when the tool printed them |
| Can a long output hide the failure? | Yes, the output limit keeps the start and the end | No, Rune reads every line as it is written, before any cut |
| Can parsing change the outcome? | Not applicable | No. Exit status, `[exit N]` and the error flag never depend on the parser |
| Does Rune invent a location? | Not applicable | No. A problem without a printed location has no location |
| Does Rune change the command? | Not applicable | No. The author writes the flags a format needs; the docs show them |
| Can a secret reach the agent through a problem? | Not applicable | No. Every field is masked |
| Does a task without the attribute change? | Not applicable | No. Its result is byte for byte as today |

### Out of scope

- Showing problems on the command line. A person who runs `rune test` sees what they see today.
- Other tools or other output formats than the ones listed above, and a way to define a parser
  in the Runefile (a pattern language). Unknown names are errors.
- Running a tool again, adding flags, or rewriting a command so that it prints a format Rune
  reads.
- Problems of a task that did not run its body in the call (a cache hit, a reused receipt).
- Fixing problems, ranking them, or explaining them. Rune reports what the tool printed.
- Keeping problems after the call. The audit log keeps recording metadata only (spec 052).

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Go to the failing line of a Go test (Priority: P1)

A maintainer adds `[problems("go")]` to the `test` task of a Go project. An agent calls `test`
over MCP, and one test fails. The result holds a problem whose file is the test file, relative
to the project, whose line is the line `go test` printed, whose message is the failure message,
and which names the test and the package. The agent opens that line without reading the rest of
the output.

**Why this priority**: It is the example of the issue and the first acceptance criterion. Go is
the language of this project, so it is also the first adapter its own Runefile can use.

**Independent Test**: A Go module with one failing test, a task with `[problems("go")]` that
runs `go test ./...`; call it over MCP and check the problem's file, line, message, test and
package against what `go test` printed, and check that the exit status is that of `go test`.

**Acceptance Scenarios**:

1. **Given** a task with `[problems("go")]` that runs `go test ./...` and a test that fails
   with `t.Errorf` in `internal/parse/parse_test.go` at line 12, **When** an agent calls it,
   **Then** the result has a problem with file `internal/parse/parse_test.go`, line 12, the
   message of `t.Errorf`, the test name and the package's import path.
2. **Given** a package that does not compile, **When** the task runs, **Then** each compiler
   error is a problem with the file relative to the project, the line, the column and the
   message, and the package that failed to build.
3. **Given** a test that fails without printing a location (a panic, or `t.Fail()`), **When**
   the task runs, **Then** the problem names the test and the package and has no file, line or
   column.
4. **Given** every test passes, **When** the task runs, **Then** the problem list is empty and
   the result is a success, as without the attribute.
5. **Given** the same task, **When** a person runs `rune test`, **Then** what is printed is
   what is printed today.

---

### User Story 2 - The outcome never depends on the parser (Priority: P1)

A maintainer relies on the exit status to know whether a task passed. A task with
`[problems]` that fails still fails when the parser finds nothing; a task that succeeds still
succeeds when the parser finds warnings; and output the parser does not understand gives a
warning and the last lines of the output, never a made-up problem.

**Why this priority**: The issue makes this a hard rule. A parser that could turn a failure
into a success, or invent a location, would make every result less trustworthy than plain text.

**Independent Test**: Run a failing task whose output the adapter does not recognise, a
succeeding task that prints lint warnings, and a task whose JSON report is malformed; check the
exit status and error flag against the same tasks without the attribute, and check that the
unparsed cases carry a warning and the last lines of output.

**Acceptance Scenarios**:

1. **Given** a task with `[problems("go")]` that exits with status 2 and prints nothing the
   adapter recognises, **When** an agent calls it, **Then** the result has `[exit 2]`, is
   marked as an error, has an empty problem list, and carries the last lines of the task's
   output as fallback text.
2. **Given** a task with `[problems("eslint")]` that prints two warnings and exits with 0,
   **When** an agent calls it, **Then** the result is a success with two problems of severity
   warning.
3. **Given** a task with `[problems("eslint", format="json")]` whose output is not valid JSON,
   **When** an agent calls it, **Then** the result says the output could not be parsed, says
   that the list may be missing problems, carries the fallback text, and has the exit status the
   task returned.
4. **Given** a task with `[problems("tofu", format="json")]` whose report states a format
   version Rune does not support, **When** an agent calls it, **Then** the result names the
   unsupported version, lists no problem from that report, and carries the fallback text.
5. **Given** a task with `[problems("go", format="json")]` whose command forgot `-json`,
   **When** an agent calls it, **Then** a warning says that no JSON events were found and names
   the flag to add, and the plain text lines are still read.

---

### User Story 3 - Lint, type and infrastructure errors from other tools (Priority: P1)

A project runs TypeScript, ESLint, pytest and OpenTofu. Each task names its adapter. An agent
that calls any of them receives problems with the locations, severities and codes those tools
printed, with paths relative to the project, also when the tool prints absolute paths, paths
with spaces, or Windows paths.

**Why this priority**: The issue names these four adapters for the first release. Each is a
separate slice: one adapter can ship and be tested without the others.

**Independent Test**: For each adapter, feed a recorded output of the real tool to the task
and compare the problem list with an expected list kept beside the recording.

**Acceptance Scenarios**:

1. **Given** `[problems("tsc")]` and `tsc` output `src/app.ts(3,7): error TS2322: Type
   'string' is not assignable to type 'number'.`, **When** the task runs, **Then** the problem
   has file `src/app.ts`, line 3, column 7, severity error, code `TS2322` and that message.
2. **Given** `tsc --pretty` output with a code frame under each error, **When** the task runs,
   **Then** each error is one problem, and the code frame is not part of its message.
3. **Given** `[problems("eslint")]` and the stylish output, which prints absolute paths,
   **When** the task runs, **Then** each message is a problem with the file relative to the
   project, the line, the column, the severity and the rule id.
4. **Given** `[problems("eslint", format="json")]` and `eslint --format json` output, **When**
   the task runs, **Then** the problems are the same as from the stylish output of the same
   run.
5. **Given** `[problems("pytest")]` and a failing test, **When** the task runs, **Then** the
   problem has the file and line of the failing assertion, the message, and the test id
   (`tests/test_app.py::test_add`).
6. **Given** `[problems("pytest", report="build/junit.xml")]` and a command that writes that
   report, **When** the task runs, **Then** the problems come from the report, with the same
   messages and locations as the text, and each test named by the class name and name the
   report gives (`tests.test_app.test_add`).
7. **Given** `[problems("tofu")]` and `tofu validate` text output, **When** the task runs,
   **Then** each `Error:` or `Warning:` block is one problem, with the file and line of its
   `on FILE line N` line when it has one.
8. **Given** `[problems("tofu", format="json")]` and `tofu validate -json` output, **When** the
   task runs, **Then** each diagnostic is a problem with its severity, summary, detail, file,
   line and column, and a diagnostic without a range has no location.

---

### User Story 4 - Problems of several tasks in one call (Priority: P2)

A `check` task depends on `lint` and `test`, which run in parallel. `lint` has
`[problems("eslint")]` and `test` has `[problems("go")]`. An agent calls `check`. Each problem
names the task that printed it, and no problem of one task is mixed with output of the other,
however their lines interleaved in the result.

**Why this priority**: Real check tasks combine tools. It extends Stories 1 and 3 with task
identity and adds no adapter.

**Independent Test**: Two `[parallel]` dependencies that each print problems in many small
writes; call the parent and check that every problem names its own task and has the location
and message its own output gave.

**Acceptance Scenarios**:

1. **Given** the `check` task above, **When** an agent calls it, **Then** the problems of
   `lint` name task `lint` and adapter `eslint`, and those of `test` name task `test` and
   adapter `go`.
2. **Given** the two dependencies write their output in alternating small pieces, **When** the
   call ends, **Then** the problems are the same as when each runs alone.
3. **Given** `check` itself has no `[problems]`, **When** an agent calls it, **Then** the
   result still has the problems of its dependencies.
4. **Given** `go test -json` output where the events of several packages interleave, **When**
   the task runs, **Then** each problem names the package and test of its own events.

---

### User Story 5 - Read problems as text or as fields (Priority: P2)

A client that reads only text sees a short problems section after the exit line: one entry per
problem, starting with the `file:line:column` form editors and agents recognise, and a count of
what was not shown. A client that reads structured content (spec 044) finds the same problems as
fields, and every tool's output schema declares them.

**Why this priority**: The issue asks for both forms. It adds no new parsing.

**Independent Test**: Call a failing task with problems; validate the structured content
against the tool's output schema and check that each line of the text section matches a
problem in the structured list.

**Acceptance Scenarios**:

1. **Given** a call that found three problems, **When** a client reads the text, **Then** a
   problems section after `[exit N]` lists the three, each starting on its own line with the
   location when there is one.
2. **Given** a call whose parsed task found no problem, **When** a client reads the text,
   **Then** the problems section has one line for the task that says it found 0 problems.
3. **Given** the call with three problems, **When** a client reads the structured content,
   **Then** it has a list with the three problems and a report for each task that was parsed: the adapter, the
   format, the parser version, whether the list is complete, warnings, and fallback text when
   there is any.
4. **Given** any tool, **When** a client lists tools, **Then** the output schema declares the
   problems list and the reports as optional, and every result validates against it.
5. **Given** a call of a task with no `[problems]` that reaches none, **When** a client reads
   the result, **Then** text and structured content are byte for byte what they are today.

---

### Edge Cases

- **A huge line.** A single line of many megabytes is read up to a fixed length for parsing.
  The rest of the line is not kept, the report says a line was cut, and memory stays bounded.
- **A flood of diagnostics.** Ten thousand problems give at most the fixed number of problems
  in the list; the report counts those left out and says the list is incomplete. The result
  stays within its byte bounds.
- **ANSI colour.** Terminal styling (colour, bold, cursor codes) is removed before parsing. No
  published field contains an escape sequence.
- **Multiline diagnostics.** A tool's continuation lines (indented lines under a Go compiler
  error, a TypeScript message chain, a pytest `E` block, an OpenTofu detail block) join the
  message of the problem they belong to, up to the message's fixed size.
- **Windows paths.** `C:\work\app\src\a.ts(3,7): error TS1005` and
  `C:\work\app\main.go:12:5: undefined: x` are parsed with the drive letter as part of the
  file. A colon is never taken as a separator only because it is a colon.
- **Spaces in paths.** `src/my file.ts(3,7): error ...` keeps `src/my file.ts` whole.
- **Absolute paths.** A path inside the project is made relative to the directory of the
  Runefile, also when the tool printed it through a symbolic link of that directory (macOS
  `/tmp` is `/private/tmp`). A path outside the project stays absolute.
- **Paths relative to a package.** `go test` prints only the file name of a test failure. Rune
  places it in the package's directory when the package belongs to the module the task runs in
  and the file exists there; otherwise the file stays as printed and the package names where it
  is.
- **A task's working directory.** A tool's relative paths are read from the directory the task
  ran in (`[working-directory]`, `[no-cd]`), then published relative to the Runefile directory.
- **No location.** An initialisation error, a package that fails to build without a file, a
  test that fails without a message, and a global compiler error have no file, line or column.
  Rune never writes line 1 or column 1 that the tool did not print.
- **Equivalent problems.** The same error printed twice (a Go package and its test variant, a
  pytest failure in its traceback and in its summary line) is one problem. Two failures of
  different tests at the same line stay two problems.
- **A stale report file.** A pytest report not written during the run (left from an earlier
  run) is not read. A warning says so.
- **A report outside the project.** A report path that leaves the project, or a report that is
  a symbolic link to a file outside it, is not read. A warning says so.
- **A report that is too large.** Rune reads it up to a fixed size, keeps the problems found
  before that point, and says the list is incomplete.
- **A secret in the output.** Masked before parsing, so no problem, path, code, test name,
  warning or fallback text holds it. Text read from a report file is masked the same way.
- **Instructions in the output.** A message that reads like an instruction is data. Rune never
  runs or follows anything it parses; it only reports it.
- **A dependency that failed first.** The tasks a failure stopped never ran; they have no
  report.
- **A cache hit or a reused task.** Its body did not run; it has no report.
- **A body that never started.** A body whose sandbox could not start, whose call was
  cancelled before its sandbox started, or whose executor is not supported has no report.
- **Failure hooks.** A `||` hook task that declares `[problems]` is parsed like any task whose
  body ran in the call.
- **Same task twice.** A task whose body runs twice in one call (as a dependency and as a
  failure hook) has one report per run.
- **Reload.** A changed attribute applies to calls that start after the reload (spec 043). The
  tool list does not change: the output schema is the same for every tool.
- **A call that runs no task.** A refusal or an invalid argument returns what it returns today.
- **Output limit and `[agent-output]`.** They change only the stdout and stderr fields. The
  parser reads the whole output before either is applied.

## Requirements *(mandatory)*

### Functional Requirements

**The attribute**

- **FR-001**: A task MUST be able to declare `[problems("ADAPTER")]`, where ADAPTER is one of
  `go`, `tsc`, `eslint`, `pytest`, `tofu`, optionally followed by named arguments.
- **FR-002**: The adapters `go`, `eslint` and `tofu` MUST accept `format="json"` to read their
  native JSON output; `format="text"` MUST be accepted for every adapter and mean the default.
  `pytest` MUST accept `report="PATH"`, a relative path inside the project, to read a JUnit XML
  report the task writes.
- **FR-003**: An unknown adapter, an unknown argument, a repeated argument, a format the adapter
  does not have, a `report` on an adapter other than `pytest`, a `report` path that is empty,
  absolute or leaves the project, and a second `[problems]` on one task MUST each be a Runefile
  error with its own diagnostic code, pointing at the attribute or the value, reported before
  any task runs.
- **FR-004**: The attribute MUST be accepted by `rune fmt` in canonical form, known to the
  language server (completion and hover), and documented in the grammar.
- **FR-005**: Rune MUST NOT change a task's command, add flags, or run anything else because of
  the attribute. The documentation MUST show, for each adapter and format, the command flags the
  tool needs.

**Which output is read**

- **FR-006**: On a call over MCP, every task whose body runs in the call and that declares
  `[problems]` MUST have its own output read by its adapter: the body's stdout and stderr, each
  on its own, and nothing that another task or Rune itself wrote.
- **FR-007**: The output MUST be read as it is written, before the output limit, `[agent-output]`
  or any other cut is applied to the result's streams.
- **FR-008**: The output MUST be masked before it is read, so every field taken from it is
  masked. Text read from a report file MUST be masked with the same secrets.
- **FR-009**: A command run by a person on the command line MUST NOT be parsed, and what it
  prints MUST NOT change.

**A problem**

- **FR-010**: Each problem MUST have a message, a severity (`error`, `warning` or `info`), the
  adapter and the task. It MUST have a file, a line, a column, a code, a package and a test only
  when the tool's output or report states them. A column MUST NOT be given without a line, nor a
  line without a file.
- **FR-011**: Lines and columns MUST be the numbers the tool printed, 1-based. The documentation
  MUST state each adapter's convention (what a column counts).
- **FR-012**: A file inside the project MUST be published relative to the directory of the
  Runefile with forward slashes. A relative path the tool printed MUST be resolved from the
  directory the task ran in, and from the package's directory where the adapter knows it. A path
  printed through a symbolic link of the project directory MUST be recognised as inside it. Any
  other path MUST be published as the tool printed it.
- **FR-013**: Drive letters, UNC prefixes, spaces and colons inside a path MUST NOT break it. A
  location MUST be recognised by the adapter's documented form, never by splitting on colons.
- **FR-014**: Terminal escape sequences MUST be removed before parsing, and no published field
  MUST contain one, or any control character other than tab.
- **FR-015**: Continuation lines of a diagnostic MUST join its message. Lines that only show
  source code under a diagnostic (a code frame or a caret line) MUST NOT be part of a message.
- **FR-016**: Two problems MUST be merged only when they are equivalent: the same task,
  adapter, file, line, column, severity, code, package, test and message. Problems of different
  tests MUST stay separate.

**Bounds**

- **FR-017**: Rune MUST read at most a fixed number of bytes of each line for parsing, keep at
  most a fixed number of problems per task run, and cut each field to a fixed size with a
  marker. Memory held per parsed task MUST stay bounded however large its output is.
- **FR-018**: A JSON or XML report MUST be read up to a fixed size. Problems found before that
  size MUST be kept, and the report MUST say the list is incomplete.
- **FR-019**: The problems of a whole result, in its text and in its structured content, MUST
  stay within fixed byte bounds stated in the documentation, so that the result keeps the bounds
  of specs 042, 044 and 057 plus a fixed amount.

**Reports and fallback**

- **FR-020**: For each parsed task run, the result MUST carry a report with the task, the
  adapter, the format, the parser version, how many problems were found and how many are in the
  list, whether the list is complete, and the warnings.
- **FR-021**: A report MUST say the list is incomplete when problems were left out by a bound,
  a line was cut, the output or report was malformed, the format version is not supported, the
  configured format was not found, or the report file could not be read.
- **FR-022**: Each warning MUST say what was not understood, and, when a format the author
  configured was not found, name the flag the tool needs.
- **FR-023**: A report MUST carry fallback text, the last lines of the task's own output up to
  a fixed size, when its list is incomplete, or when the task's body failed and the list holds
  no problem of severity error.
- **FR-024**: Malformed data, an unsupported format version, or output the adapter does not
  recognise MUST give a warning and the fallback text, never a problem Rune made up.

**Outcome**

- **FR-025**: The exit status, the `[exit N]` line and the error flag of a result MUST be what
  they are without the attribute. An empty list MUST NOT make a failure a success, and a warning
  or an error in the list MUST NOT make a success a failure.

**Text and structured content**

- **FR-026**: When a result has at least one problem report, its text MUST have a problems
  section after the `[exit N]` line and any failure summary, and before any fix suggestion. It
  MUST give one line per report (task, adapter, format, count, and whether the list is
  incomplete) and its warnings, and list at most a fixed number of problems, each starting on
  its own line with its location when it has one, in the order of the structured list, and say
  how many were not shown. The fallback text is not repeated in the text: the text already
  holds the streams.
- **FR-027**: Every tool's output schema MUST declare two more optional properties: the problems
  list and the reports, each with a description and a closed set of fields. The schema MUST stay
  the same for every tool.
- **FR-028**: Both properties MUST be present exactly when at least one task run in the call was
  parsed, the list possibly empty. The text section and the structured content MUST be built
  from the same bounded value.

**Compatibility and security**

- **FR-029**: A call that parses no task MUST return text and structured content byte for byte
  as today. A call that runs no task MUST return what it returns today.
- **FR-030**: Output and report text MUST be treated as data: Rune MUST NOT run, open or follow
  anything a problem names. The one exception is checking whether a file exists, to place a Go
  test location in its package directory, and only for a path inside the project built from a
  package path without `..`. A report file MUST be read only when it is a regular file inside
  the project, reached without leaving it through a symbolic link, and written during the run.
- **FR-031**: The audit log MUST stay metadata: no problem or report text is written to it.
- **FR-032**: The behaviour MUST be the same on stdio, on HTTP (`rune serve`) and on the
  endpoint an `agent` task opens, and in the sandbox (spec 053).
- **FR-033**: The embeddable server library MUST bound and render the problems from what an
  engine returns, whatever engine it is, within the bounds of FR-019.

**Documentation and tests**

- **FR-034**: The Runefile reference MUST document the attribute. The MCP documentation MUST
  document each adapter: the tool versions the recordings came from, the forms it reads, the
  flags each format needs, its coordinate convention, what it does not read, and the text and
  structured forms of the result. It MUST NOT promise to parse any other output.
- **FR-035**: Tests MUST use outputs recorded from the real tools for every adapter and format,
  each with its expected problem list, and cover: multiline and ANSI output, Windows paths,
  spaces, absolute paths, interleaved packages and parallel tasks, problems without a location,
  malformed reports, unsupported format versions, a missing configured format, a huge line, a
  flood of diagnostics, secrets in output and in a report, and unchanged results for tasks
  without the attribute.

### Key Entities

- **Adapter**: A named parser for one tool (`go`, `tsc`, `eslint`, `pytest`, `tofu`) with its
  formats and a version that changes when what it reads changes.
- **Problem**: One diagnostic: message, severity, adapter and task, and optionally file, line,
  column, code, package and test.
- **Problem report**: One per parsed task run: task, adapter, format, parser version, counts,
  completeness, warnings and fallback text.
- **Tool result**: Text, error flag and structured content (specs 044 and 057), now with the
  optional problems list and reports.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: For the Go example of the issue with one failing test among a thousand passing
  ones, an agent learns the failing file, line and test from the result alone, with no other
  call, also when the output limit removed that test's lines from the stdout field.
- **SC-002**: For every recorded fixture, the problem list equals its expected list, on Linux,
  macOS and Windows.
- **SC-003**: Across every test of a failing or succeeding task with and without `[problems]`,
  the exit status and the error flag are the same.
- **SC-004**: A task that prints 50 MB, or one 50 MB line, or 100,000 diagnostics, gives a
  result within the documented bounds, and the memory held by its parser stays within a fixed
  bound.
- **SC-005**: Across tests that place a secret in output and in a report file, no part of any
  result contains the secret.
- **SC-006**: Every result of a call that runs a task validates against the tool's output
  schema, and every problem in the text section matches one in the structured content.
- **SC-007**: Every existing test of result text and structured content passes with no change
  to its assertions.

## Assumptions

- **One attribute, positional adapter.** `[problems("go")]` is the syntax of the issue. Named
  arguments follow `[agent-allow]` and `[plan]`. The positional string followed by named
  arguments is a new attribute shape; it is declarative, total and statically checked, which
  Principle III allows.
- **Every parsed task counts, not only the called one.** Unlike `[agent-output]`, which shapes
  one result, a problem belongs to the task that printed it. Each task's output is read on its
  own, so parallel tasks keep their identity.
- **Agents only.** Like spec 057, the feature changes what an agent receives over MCP. Showing
  problems to a person, or as CI annotations, is a later issue.
- **pytest's native artifact is JUnit XML.** It is built into pytest (`--junitxml`). Plugins
  that write other formats are not read.
- **Severity is always set.** Every adapter knows the severity of what it reads, either because
  the tool prints it or because the form only exists for errors (a failing test, a compiler
  error). The documentation states which.
- **Paths are published relative to the Runefile directory.** Tools print paths relative to
  where they ran; Rune resolves them there and publishes them like the failure summary of spec
  057 does, so an agent opens them from the project.
- **Not a breaking change.** `problems` was an unknown attribute before, the schema change is
  additive, and nothing changes for a task without the attribute.
- **Fixtures are recorded from real tools.** The issue says nothing was run while filing; the
  recordings are made with the tools in containers and committed with the versions used.
