# Implementation Plan: Structured Problems from Task Output

**Branch**: `063-task-problems` | **Date**: 2026-11-30 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/063-task-problems/spec.md`

## Summary

Close issue #57. A task attribute, `[problems("ADAPTER")]`, names a parser for the task's
output. On an MCP call, every body of such a task has its stdout and stderr read, masked, by
that parser as the bytes are written, before any cut of the result's streams. The result gains
a list of problems (message, severity, adapter, task, and file, line, column, code, package,
test when printed) and one report per parsed run (format, parser version, counts, completeness,
warnings, fallback text). The text gets a short problems section after `[exit N]`. Exit status
and `isError` are never read from the parser.

Five adapters ship: `go` (text and `go test -json`), `tsc` (text, plain and pretty), `eslint`
(stylish and JSON), `pytest` (text and a JUnit XML report) and `tofu` (text and
`validate -json`). Their tests use outputs recorded from the real tools.

Parsing lives in a new `internal/problems` package (R5). The public `mcpserver` package gains
the result types, the bounds and the rendering. `internal/cli` wraps each parsed body's writers
(R2, R3) and hands the reports to the server. The command line is unchanged. Full decisions are
in [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27 (`go 1.27.0` in `go.mod`), pure Go, `CGO_ENABLED=0` builds

**Primary Dependencies**: no new module. Standard library: `encoding/json` (streaming
`Decoder`), `encoding/xml`, `regexp`, `os.Root` (Go 1.24+). Existing: `internal/ast`,
`internal/parser`, `internal/analyzer`, `internal/formatter`, `internal/language`,
`internal/diag`, `internal/mask` (through `maskWriter`), `mcpserver`.

**Storage**: none. Every value lives for one call.

**Testing**: `go test` in Docker only. `internal/problems`: table tests over recorded fixtures
with golden `.want.json` lists, derived edge cases, bounds, concurrency with `-race`.
Front end: parser, analyzer (every RUNE2023 case), formatter round trip, language registry,
corpus and fmt fixtures. `mcpserver`: bounding, flattening, text section, schema and
structured agreement. `internal/cli`: the taps through the real engine, masking, report
order, sandbox-free and parallel runs. `test/integration`: the real binary with a real
`go test` run and recorded outputs of the other tools. The docs harness.

**Target Platform**: Linux, macOS, Windows (amd64, arm64), single static binary

**Project Type**: CLI tool with an embeddable MCP server library (existing layout)

**Performance Goals**: a parsed write costs a copy into the line buffer and one or two regular
expression matches per line (Go's `regexp` is linear). An unparsed task pays nothing.

**Constraints**: memory per parsed run bounded (R18): 2 × 64 KiB of line, 4 MiB of document,
100 problems. Exit status and `isError` unchanged (FR-025). No secret in any field (FR-008).
Results of calls that parse nothing byte for byte unchanged (FR-029). The command line
unchanged (FR-009). New prose avoids the em dash (maintainer rule).

**Scale/Scope**: 1 new attribute and 1 diagnostic code; 1 new package (`internal/problems`,
about 8 source files); 1 new file in `mcpserver` and changes to `server.go`, `handler.go`,
`structured.go`; changes to `internal/cli/run.go`, `sandboxexec.go`, `mcp.go` and a new
`internal/cli/problems.go`; small additions to `internal/ast`, `internal/parser`,
`internal/analyzer`, `internal/formatter`, `internal/language`, `internal/diag`; the editor
grammar; corpus and fmt fixtures; recorded fixtures for 5 tools; 1 new integration test file;
docs: `runefile.md`, `GRAMMAR.md`, `diagnostics.md`, `mcp.md`.

## Constitution Check

*GATE: evaluated against `.specify/memory/constitution.md` v1.5.0. No amendment.*

| Principle | Verdict | Notes |
|---|---|---|
| I. Command runner, not a build system | PASS | Not touched. Nothing is skipped or rerun. |
| II. Errors are a feature | PASS | Every wrong attribute is a RUNE2023 error at its argument or value, with the accepted values in the message. Problems give agents `file:line:col`; nothing is invented. |
| III. Minimal, total DSL | PASS | One declarative attribute through the normal spec process. A positional string followed by named strings is a new attribute shape, total and statically checked; grammar docs and fixtures ship with it. The expression language is untouched. |
| IV. Hand-written front end, idiomatic Go | PASS | The parser gains one case. One new focused `internal/` package, recorded under Complexity Tracking. |
| V. Boringly portable | PASS | Pure Go. Windows paths are read on every host; path comparison ignores case on Windows. Published paths use forward slashes. |
| VI. Test-first, multi-layer verification | PASS | Failing tests first; recorded fixtures with golden expected lists, regenerated only with `-update` and reviewed; integration tests through the binary; docs harness. |
| VII. AI-native, secure by default | PASS | Agents get problems with the outcome intact. Output is masked before parsing; report-file text is masked; output is data and nothing in it is run or followed. A report file is read only inside the project, through `os.Root`, non-blocking. No attribute grants anything. |
| VIII. Go engineering discipline | PASS | No goroutine (R7). Each run locks itself. No global state, no `init()`. Errors wrapped with `%w`. |
| Constraint: Docker-only testing | PASS | All gates run in the test container. Fixture recording runs tools in containers through a reviewed script. |
| Constraint: locked package layout | PASS (tracked) | `internal/problems` is new; see Complexity Tracking. |
| Constraint: backward compatibility | PASS | Not breaking: `problems` was an unknown attribute; the schema gains two optional properties. |
| Constraint: surface changes carry their docs | PASS | `docs/GRAMMAR.md`, `docs/runefile.md`, corpus and fmt fixtures in the same PR. |

**Post-design re-check**: PASS. The contracts add one attribute, one diagnostic code, two
optional result fields, two exported types, and one internal package. No verdict changes.

## Project Structure

### Documentation (this feature)

```text
specs/063-task-problems/
├── plan.md              # This file
├── research.md          # Phase 0 decisions R1 to R22
├── data-model.md        # Phase 1: spec, run, problem, report, result
├── quickstart.md        # Phase 1: validation scenarios
├── contracts/
│   ├── runefile-attribute.md   # syntax, arguments, diagnostics, scope
│   ├── adapters.md             # the forms each adapter reads, warnings, what it does not
│   └── mcp-results.md          # text section, structured fields, schema, bounds
├── checklists/
│   └── requirements.md
└── tasks.md             # Phase 2 output (/speckit-tasks)
```

### Source Code (repository root)

```text
internal/ast/ast.go              # AttrProblems, KnownAttributes, ProblemAdapters,
                                 # ProblemsSpec, (*Task).Problems
internal/ast/dump.go             # problems printed with its adapter and arguments
internal/parser/attribute.go     # the problems case: STRING, then named strings
internal/analyzer/problems.go    # checkProblems (RUNE2023)
internal/analyzer/analyzer.go    # call it
internal/diag/codes.go           # CodeInvalidProblems
internal/formatter/formatter.go  # [problems("go", format="json")]
internal/language/builtin.go     # completion and hover entry
editors/vscode/syntaxes/runefile.tmLanguage.json   # the name
testdata/corpus/problems.{rune,ast}, testdata/fmt/problems.{rune,fmt}

internal/problems/doc.go         # package doc
internal/problems/run.go         # Run, Env, Report, Problem, Start, Finish, bounds, tail
internal/problems/lines.go       # line reader, ANSI stripping
internal/problems/paths.go       # path publication, Go module lookup
internal/problems/golang.go      # go text and -json
internal/problems/tsc.go
internal/problems/eslint.go      # stylish and JSON
internal/problems/pytest.go      # text and JUnit XML report
internal/problems/tofu.go        # text and validate -json
internal/problems/openflag_unix.go, openflag_other.go   # O_NONBLOCK for the report file
internal/problems/testdata/projects/   # the sample projects the recordings come from
internal/problems/testdata/recorded/   # raw stdout/stderr, VERSIONS, *.want.json

mcpserver/problems.go            # Problem, ProblemReport, bounds, flattening, text section
mcpserver/server.go              # Result.Problems
mcpserver/handler.go             # renderText adds the section
mcpserver/structured.go          # problems and problemReports, schema

internal/cli/problems.go         # problemRuns: taps per body run, report order, conversion
internal/cli/run.go              # runBodyTo wraps stdout and stderr; runExecutor takes stderr
internal/cli/sandboxexec.go      # runConfined takes stderr
internal/cli/mcp.go              # call(): problemRuns set, Result.Problems filled

test/integration/problems_mcp_test.go

.docs/scripts/2026-11-30-record-problem-fixtures.sh
docs/runefile.md, docs/GRAMMAR.md, docs/diagnostics.md, docs/mcp.md
```

**Structure Decision**: the existing layout plus `internal/problems`. The server's rules
(bounds, flattening, text, schema) live in the public `mcpserver` package so every engine gets
them; tool parsing is internal to Rune's engine.

## Complexity Tracking

| Item | Why needed | Simpler alternative rejected because |
|---|---|---|
| New package `internal/problems` | Five tool parsers with their fixtures are a separate concern from running tasks and from the MCP protocol. | In `mcpserver`: grows the public API with tool-specific code. In `internal/cli`: adds about 2,000 lines to the largest package and mixes parsing with execution. |
