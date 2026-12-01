# Research: Structured Problems from Task Output

Decisions R1 to R22. Each has the decision, why, and what else was considered.

## R1. Syntax: one attribute, a positional adapter, then named arguments

**Decision**: `[problems("ADAPTER")]`, optionally followed by `format="text"|"json"` and, for
`pytest`, `report="PATH"`:

```rune
[problems("go")]
[problems("go", format="json")]
[problems("eslint", format="json")]
[problems("pytest", report="build/junit.xml")]
[problems("tofu", format="json")]
```

The parser reads the string into `Attribute.Str` and the named arguments into
`Attribute.Allow`, with the same `parseNamedStrings` that `[agent-allow]`, `[plan]` and
`[agent-output]` use. `rune fmt` prints `[problems("go", format="json")]`, arguments in the
order written.

**Why**: The issue writes `[problems("go")]`. A positional name is the common case; named
arguments keep the rare options readable and reuse the existing parse and span code.

**Alternatives**: One name per format (`"go-json"`): more names to learn, and `report` still
needs a value. All named (`adapter="go"`): longer than the issue's syntax for no gain.

## R2. Which output is read: every body of a task with `[problems]` in an MCP call

**Decision**: On the MCP path, `runBodyTo` checks the task's `[problems]`. When present, the
body's stdout and stderr writers are wrapped so that every byte also reaches a per-run
parser. Every body run counts: the called task, a dependency, a `&&` hook and a `||` failure
hook. A cache hit or a reused receipt runs no body and has no report.

**Why**: A problem belongs to the task that printed it. Wrapping at the body keeps the two
parallel tasks' bytes apart before they are mixed in the call's shared buffers, which is what
"keep task identity under parallel output" needs. Rune's own lines (`running:`, banners, the
sandbox hint) are written to `e.opts.Stderr` outside the body and never reach a parser.

**Alternatives**: Parse the call's combined streams: loses task identity as soon as two tasks
interleave. Only the called task (as `[agent-output]` does): a `check` task that depends on
`lint` and `test` would report nothing.

## R3. The stderr writer becomes a parameter of the executors

**Decision**: `runExecutor` and `runConfined` take a `stderr io.Writer` beside `stdout`;
`runBodyTo` passes `e.opts.Stderr`, or the wrapped writer when the task is parsed. Nothing else
changes for an unparsed task: the same writer objects are passed.

**Why**: Both executors use `e.opts.Stderr` directly today. A parameter is the smallest change
that lets one body's stderr reach its own parser.

## R4. Masking before parsing

**Decision**: Each tap is a `mask.Writer` over the parser's stream when the load has secrets
(the existing `maskWriter` helper), flushed when the body returns, before the run is finished.
Text read from a pytest report file is masked with the adapter's `maskText` field by field,
before any field is cut.

**Why**: FR-008. Parsing masked bytes makes every field derived from output masked by
construction, and a line cut at 64 KiB cannot split a secret because the masked text is cut.

## R5. A new package, `internal/problems`

**Decision**: The adapters, the line reader, the ANSI stripper, path publication and the
per-run state live in `internal/problems`. It depends on `internal/ast` only (for the spec
type). `internal/cli` converts its reports to `mcpserver.ProblemReport`. `mcpserver` gains the
public result types, the bounds and the rendering, and knows no tool.

**Why**: Tool output parsing is a separate concern with its own fixtures and fuzz-free unit
tests. `mcpserver` is the public embeddable package and should not carry five tool parsers;
`internal/cli` is already the largest package. Principle IV allows small, focused `internal/`
packages; the plan records the addition.

**Alternatives**: In `mcpserver`: makes the public API larger and ties embedders to Rune's
adapters. In `internal/cli`: a 2,000-line addition to a package that is already large.

## R6. Reading lines

**Decision**: Each stream of a run has a line reader: bytes up to a line feed make a line; a
trailing carriage return is removed; a last line without a line feed is read at the end. Of
each line, at most 64 KiB is kept for parsing; the rest is dropped, counted, and makes the
report incomplete with one warning. ANSI escape sequences (CSI, OSC, and two-byte escapes) are
removed before the adapter sees the line.

**Why**: Line forms are what the text formats are made of. 64 KiB is large enough for one
`go test -json` event with a long output line, and bounds memory per stream.

## R7. Document formats are captured up to 4 MiB and decoded at the end

**Decision**: `eslint --format json` and `tofu validate -json` print one JSON document on
stdout. With `format="json"`, stdout is captured, up to 4 MiB, and decoded when the body ends
with `encoding/json`'s streaming `Decoder` (`Token` to walk the outer array or object,
`Decode` for each element). Problems decoded before an error or before the cut are kept.
Lines before the first line that starts with the document's opening character (`[` for ESLint,
`{` for OpenTofu) are skipped, so the banner `npm run` prints does not break the document.
stderr is read with the adapter's text form. The pytest JUnit report is read the same way,
with `encoding/xml`'s `Decoder`, up to 4 MiB.

**Why**: The document is not line-shaped (ESLint prints it on one line), and the standard
decoder needs a reader. A bounded capture with a streaming decode keeps the problems that come
first, holds at most 4 MiB per parsed run while it runs, and needs no goroutine. The problem
list holds at most 100 problems, which come long before 4 MiB in any realistic report.

**Alternatives**: A goroutine with `io.Pipe` decoding while the task writes: same result for
the first 100 problems, with a goroutine and back-pressure on the task's writes. A hand-written
incremental JSON scanner: much more code for no visible gain.

## R8. Go text forms

**Decision**: The `go` adapter reads, per stream:

- `# PKG` and `# [PKG]` headers: the package of the compiler or vet errors that follow. A
  ` [PKG.test]` suffix is removed, so a package and its test variant are one package. The
  recordings show `go vet` printing no header before a second package's findings, so a
  header names an error's package only when the module maps the package to a directory
  and the file is in it, or when the module cannot tell.
- `vet: ` before a compiler line, which `go vet` prints before a type error, is removed.
- Compiler and vet errors: a line that starts in column 1 and matches
  `FILE.go:LINE:COL: MESSAGE` or `FILE.go:LINE: MESSAGE`, `FILE` ending at the first `.go:`
  followed by digits. Severity error. Tab-indented lines that follow join the message.
- Test results: `--- FAIL: NAME (DURATION)` at any indent. `=== RUN`, `=== CONT`, `=== NAME`
  and `=== PAUSE` lines mark the verbose form (`go test -v`) and name the test whose output
  follows.
- Test log locations: an indented line `FILE.go:LINE: MESSAGE` names the current test.
  Lines indented deeper join the message. In the default form, the location lines come after
  their `--- FAIL` line and belong to that test. In the verbose form they come before, are kept
  pending under the test that is running, and become problems when its `--- FAIL` line comes;
  `--- PASS` and `--- SKIP` drop them.
- `panic: MESSAGE` in column 1: a problem with that message, for the current test, with no
  location.
- A failed test with no location line and no failed subtest: a problem `test failed` with the
  test and package and no location.
- Package lines: `FAIL\tPKG\t...`, `FAIL\tPKG [build failed]`, `FAIL\tPKG [setup failed]`,
  `ok  \tPKG\t...`. They set the package of the problems found since the previous package line.
  A failed package with no problem of its own, in either stream, gets one problem
  `package failed` (with `[build failed]` or `[setup failed]` when printed) and no location.

**Why**: These are the forms `go build`, `go vet` and `go test` print in Go 1.27, in the
default and the verbose form. The location of a test failure is the one `testing` prints; Rune
does not read stack traces, so a panic has no location (the issue: do not assume every failure
has a source span).

**Alternatives**: Read the first stack frame of a panic inside the project: a guess about which
frame matters, which the spec rules out.

## R9. Go `-json` events

**Decision**: With `format="json"`, each stdout line that starts with `{` is decoded as a
`test2json` event (`Action`, `Package`, `Test`, `Output`, `ImportPath`):

- `output` with a `Test`: the text is read by the test-log rules of R8 under that package and
  test, always in the verbose form (locations pending until the test's `fail`).
- `fail` with a `Test`: its pending locations become problems, or `test failed`.
  `pass` and `skip` drop them.
- `build-output` with `ImportPath`: read by the compiler rules of R8 for that package.
- `fail` without a `Test`: the package failed (the `package failed` rule of R8).
- `output` without a `Test` that holds `panic: `: a problem for the package.

A stdout line that is not an event is read by the text rules. A line that starts with `{` and
does not decode is counted, and the first one gives a warning. When the run ends with no event
at all, a warning says so and names the flag: `go test -json`.

**Why**: Events carry the package and test of each line, so interleaved packages keep their
identity (US4 scenario 4). Build errors printed as text on stderr (older Go) or as
`build-output` events (Go 1.24 and later) are both read.

## R10. The directory of a Go package

**Decision**: `go test` prints only the file name of a test log location. Rune finds the
module of the task's working directory (the nearest `go.mod` at or above it, its `module`
line), and when the package path is the module path or below it, joins the rest to the module
directory. A package path that is absolute or has a `..` element is not joined. The joined
path must be inside the directory of the Runefile; only then is it checked with `os.Stat`,
which opens nothing. When that file exists, it is the problem's file; otherwise the file stays
as printed and the package says where it is. A `go.work` workspace is not read.

**Why**: The issue's first criterion: the Go example yields the correct source location. This
is deterministic, reads one small file, and never guesses: the file must exist.

## R11. Publishing a path

**Decision**: A path the tool printed is made absolute from the directory the task ran in (or
the package directory, R10), unless it is absolute already. A Windows absolute path (`C:\`,
`C:/`, `\\server\`) is absolute on every host. When the absolute path is inside the directory of
the Runefile, or inside that directory with its symbolic links resolved, the problem's file is
the relative path with forward slashes. Otherwise it is the path as printed. On Windows the
comparison ignores case.

**Why**: FR-012. Tools print paths from where they ran; ESLint prints them absolute and through
resolved links (macOS `/tmp` is `/private/tmp`). An agent works from the project, as the
failure summary of spec 057 assumes.

## R12. TypeScript

**Decision**: Three line forms, in column 1:

- `FILE(LINE,COL): SEVERITY TSCODE: MESSAGE` (the default without a terminal).
- `FILE:LINE:COL - SEVERITY TSCODE: MESSAGE` (`--pretty`, colours removed).
- `SEVERITY TSCODE: MESSAGE` (a diagnostic without a file, such as an unknown option).

`SEVERITY` is `error`, `warning` or `message` (published as `info`). Lines indented by two or
more spaces that follow, up to the first empty line, join the message (a message chain). After
an empty line, lines until the next diagnostic are a code frame or related information and are
not read. `Found N errors` and its file table are not read.

## R13. ESLint

**Decision**: Text: the default `stylish` formatter. A line in column 1 that is not a summary
(`✖ N problems`, `N problems`) names the file. An indented line
`LINE:COL  SEVERITY  MESSAGE  RULE` is a problem; columns are separated by two or more spaces;
the rule is absent for a parse error. JSON: `eslint --format json`, an array of
`{filePath, messages: [{ruleId, severity, message, line, column}]}`; severity 2 is error and 1
is warning. In both forms a line or column of 0 is no location (ESLint prints `0:0` for a file
it ignored).

## R14. pytest

**Decision**: Text: the default traceback (`--tb=auto`, `long` or `short`) and the short test
summary (on by default for failures and errors). A `___ NAME ___` header in the `FAILURES` or
`ERRORS` section starts a failure. `E   ` lines are its message. The last line of its block of
the form `FILE:LINE: NAME`, where `NAME` does not start with `in `, is its location and `NAME`
its code (the exception type). Summary lines `FAILED NODEID - MESSAGE` and
`ERROR NODEID - MESSAGE` give the test id: each is matched, in order, to the first failure whose
header equals the node id's test part with `::` written as `.`, and sets its test to the node id.
A summary line with no matching block is a problem of its own; for `ERROR PATH - MESSAGE`
without `::` (a collection error) the file is that path.

Report: `report="PATH"` reads the JUnit XML that `pytest --junitxml=PATH` writes. Each
`testcase` with a `failure` or `error` child is a problem: the message is the `E` lines of
the child's text, as in the text form, or its `message` attribute when it has none; the location and code come from the last `FILE:LINE: NAME` line of its
text as above, and the test is `classname.name`. With a report configured, the streams are not
parsed.

The report is read only when it is a regular file inside the project, opened through an
`os.Root` of the Runefile directory (so neither `..` nor a symbolic link can leave it), and its
size, modification time or content differs from what it was when the body started, or it did
not exist then. The content is compared by a hash taken before the body, because a file system
with coarse times can show a rewrite with the same time and size. On Unix it is opened with `O_NONBLOCK`, so a named pipe put in its place cannot stall the
call. Each problem's text is masked before it is cut.

**Why**: JUnit XML is pytest's built-in report. Comparing the file before and after the body
needs no clock and refuses a report left over from an earlier run.

## R15. OpenTofu

**Decision**: Text: a block starts at `Error: SUMMARY` or `Warning: SUMMARY`, after the box
characters (`╷`, `│`, `╵`) and colours are removed. `on FILE line N, in ...:` gives the file
and line. The source lines under it (a line number and a colon, or box-drawing lines) are not
read. The other non-empty lines up to the end of the block (`╵`, or the next `Error:` or
`Warning:`) are the detail, joined to the message as `SUMMARY: DETAIL`. JSON:
`tofu validate -json`, an object with `format_version` and `diagnostics`; each diagnostic has
`severity`, `summary`, `detail` and an optional `range` (`filename`, `start.line`,
`start.column`). A `format_version` whose major version is not `1` gives a warning and no
problem.

## R16. A problem

**Decision**: Message (required), severity (`error`, `warning`, `info`; required), adapter and
task (required); file, line, column, code, package, test (optional). The message keeps the
line feeds between the lines it joined; no other control character but tab. Lines and columns
are 1-based as printed; a value below 1 is no value. A column is dropped without a line, a line
without a file.

| Adapter | Column counts | Severity comes from |
|---|---|---|
| go | bytes (Go's `token.Position.Column`) | every form Rune reads is an error |
| tsc | UTF-16 code units | the printed `error`, `warning`, `message` |
| eslint | UTF-16 code units (JavaScript string index plus 1) | the printed word, or 2 and 1 in JSON |
| pytest | no column | every failure and error is an error |
| tofu | characters (HCL `Pos.Column`) | the printed `Error`/`Warning`, or `severity` in JSON |

## R17. Equivalent problems

**Decision**: Two problems of one report are equivalent when every field is equal. The second
is dropped. A Go error printed once for a package and once for its test variant is equal after
R8 removes the `[PKG.test]` suffix. A pytest failure and its summary line are merged by R14,
not by equality.

## R18. Bounds

**Decision**:

| Bound | Value |
|---|---|
| bytes of a line read for parsing | 65,536 |
| bytes of a JSON or XML document read | 4,194,304 |
| problems kept per run (engine) | 100 |
| problems in one result (server) | 100 |
| message | 512 bytes in a result; the engine keeps at most 4 KiB of the tool's text |
| file | 256 bytes |
| code | 64 bytes |
| package, test | 256 bytes each |
| task | 128 bytes |
| adapter, format | 32 bytes each |
| warnings per report | 5, each 256 bytes |
| fallback text | last 20 lines, 2,048 bytes |
| problems shown in the text section | 20 |
| go: test log locations waiting for a test result, failed tests waiting for a package line | 100 each |
| go: packages and tests followed at once | 1,000 |

A field longer than its bound keeps its start and ends with ` [cut N bytes]` (the existing
`boundField`). The engine keeps the first 100 problems of a run and counts the rest. The
server keeps the first 100 problems of the result, in report order, and marks every report
that lost one as incomplete, with a warning that says so. Past a bound of the go adapter
the report is incomplete too.

**Why**: SC-004. A message of 512 bytes holds any compiler or assertion message we recorded;
100 problems is more than an agent acts on in one step. The structured problems of a result
stay under 160 KiB, and the text section under 34 KiB plus 1.6 KiB per report.

## R19. Reports and the fallback

**Decision**: One report per parsed body run: task, adapter, format, parser version (1 for
every adapter in this release), found, listed, complete, warnings, fallback. `found` counts
every problem the parser recognised, each distinct one once (past 1,000 over the engine's
bound, repeats may count again); `listed` is how many are in the result's list. `complete` is false when a bound left a problem
out, a line was cut, a document was cut or malformed, a format version is not supported, the
configured format was not found, or a report file was not read. The fallback is the last 20
lines, at most 2 KiB, of the run's own masked output, both streams in the order they arrived;
it is present when the report is incomplete, or when the body failed and no listed problem is
an error. Reports are ordered by the order in which a run of the called task first reaches
their task (the walk of `reachTasks`, the called task first), then by the order the bodies
started.

**Why**: The order of reports must not depend on timing (SC-002). The walk is already used for
reach and gives the called task's problems first.

## R20. The result: two optional fields and a text section

**Decision**: `mcpserver.Result.Problems []ProblemReport`, each report with its `Problems`.
`capResult` bounds and flattens them once; the structured content gets `problems` (the flat
list) and `problemReports` (the reports without their problems), both with `omitzero` so an
empty list is `[]` and a call that parsed nothing has neither key. The text gets a section
after the failure summary and before the fix suggestion:

```text
[problems - from rune]
test: go text, 1 problem
internal/parse/parse_test.go:12: error: want 2, got 3 (test TestParse, package example.com/app/internal/parse)
```

**Why**: FR-026 to FR-028. One bounded value renders both forms, as spec 057 does.

## R21. Exit status

**Decision**: The parser runs beside the body and is read only after the scheduler returned
and the exit code was computed. No code that decides the exit code or `isError` reads a
problem.

## R22. Fixtures recorded from the real tools

**Decision**: A script, `.docs/scripts/2026-11-30-record-problem-fixtures.sh`, runs each tool in
a container (Go 1.27 from the test image, Node 22 with TypeScript and ESLint, Python 3.13 with
pytest, OpenTofu) on small sample projects under `internal/problems/testdata/projects/` and
writes the raw stdout and stderr to `internal/problems/testdata/recorded/`, with the tool
versions in `testdata/recorded/VERSIONS`. The expected problem lists (`*.want.json`) are
written by the test with `-update` and then checked by hand against the raw output. Edge cases
the tools cannot produce on Linux (Windows paths, a flood, a huge line, a secret, malformed
documents) are built by tests from the recordings, in code, and named as derived.

**Why**: The issue asks for recorded fixtures and states nothing was run while filing. A script
makes the recording repeatable and reviewable, and follows the maintainer's rule for state
changes (pulling images and installing packages in containers).
