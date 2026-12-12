# Implementation Plan: Run What a Change Affects

**Branch**: `065-affected-tasks` | **Date**: 2026-12-04 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/065-affected-tasks/spec.md`

## Summary

Close issue #59. A new command, `rune affected [--base REV] [--dry-run] [--json] TASK...`,
reads the change from Git (staged, unstaged and untracked against HEAD, plus the branch's
commits since the merge base with `--base`), and runs only the named tasks whose run it can
reach: a changed path matches the declared `[cache]` inputs of the task or of a task its run
includes. A named task with no body and no hooks is a group whose dependencies are selected
in its place. Whatever Rune cannot judge runs, with the reason: no inputs, ignored inputs,
a changed Runefile, no repository, an unusable base.

For Go, `[affected("go", packages="P")]` names the parameter that holds the package
patterns. Rune reads package metadata with `go list`, offline, and passes in P only the
packages in the original scope that a change reaches, including through test imports; any
doubt runs the whole scope. The body is never rewritten.

The selection runs on the same path as a plain run: the selected invocations replace the
roots, and prerequisites, hooks, cache, reuse, policies, confirmations, receipts and exit
codes are unchanged. `--dry-run` runs nothing and prints the report, as text or JSON.

Over MCP, a task marked `[affected]` gets a companion tool `T__affected` with the task's
arguments plus `base` and `dryRun`. It passes the task tool's gate and returns the same
report as the command, with the task's result. Receipts, `rune verify`, reuse and the audit
log record the selection, and a run of some packages is never evidence for the task. Full
decisions are in [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27 (`go 1.27.0` in `go.mod`), pure Go, `CGO_ENABLED=0` builds

**Primary Dependencies**: no new module. The standard library (`os/exec`, `encoding/json`,
`go/parser`, `go/token`, `encoding/base64`). External programs at run time: `git` (as for
receipts) and, for the Go adapter only, the `go` toolchain on the PATH. Existing packages:
`internal/cache` (pattern rules), `internal/receipt` (Git runner, `CheckIgnore`, receipts,
verify), `internal/runtime/scheduler`, `internal/ast`, `internal/parser`,
`internal/analyzer`, `internal/formatter`, `internal/language`, `internal/diag`,
`internal/audit`, `internal/sandbox`, `mcpserver`.

**Storage**: nothing new on disk. The receipt format gains `selection`; the audit call record
gains `affected`.

**Testing**: `go test` in Docker only. `internal/affected`: table tests over a change set
and candidates described in plain values; real temporary Git repositories for the reader
(staged, unstaged, untracked, deletion, rename, type change, submodule, odd paths, shallow
clone, unborn HEAD); real Go modules for the adapter (package chain, test-only imports,
external tests, `testdata`, `embed`, build constraints, `go.mod`, a workspace, a nested
module, a broken package). `internal/cli`: selection on loaded Runefiles (groups, closures,
hooks, imports, modules, dotenv, ignored inputs), the run path (policies, failure, exit
codes), receipts and verify. `cmd/rune`: flags and usage errors. `mcpserver`: the companion
tool with a fake `AffectedEngine`. `test/integration`: the binary on fixture repositories,
CLI against MCP agreement, dry-run leaves the repository byte-identical. Sandbox case in
`test-sandbox`. Front end: parser, analyzer (every RUNE2025 case), formatter, language
registry, corpus and fmt fixtures. The docs harness with a new example. The timing benchmark
behind a build tag (R19).

**Target Platform**: Linux, macOS, Windows (amd64, arm64), single static binary.

**Project Type**: CLI tool with an embeddable MCP server library (existing layout)

**Performance Goals**: the selection costs four Git reads, one walk of the project when a
candidate's closure declares inputs, one `check-ignore`, and for a Go candidate two
`go list` queries plus one for each main module. The cost is reported with every selection and measured against the full
run in the published comparison; no speedup is promised.

**Constraints**: never writes to the repository, the index or the working tree, never
fetches, never downloads modules or toolchains (FR-008, FR-022). A plain run and every
existing tool are unchanged (FR-003). Uncertainty never skips work (FR-012 to FR-014,
FR-020). New prose avoids the em dash (maintainer rule).

**Scale/Scope**: 1 new command, 1 new attribute and 1 diagnostic code; 1 new package
(`internal/affected`, about 6 source files); `internal/cli/affected.go` and changes to
`run.go`, `mcp.go`, `receipts.go`, `reuse.go`, `verify.go`, `audit.go`, `log.go`;
`cmd/rune/affected.go` and `root.go`; `mcpserver/affected.go` and changes to `server.go`,
`reload.go`, `audit.go`; small additions to `internal/cache`, `internal/receipt`,
`internal/audit`, `internal/ast`, `internal/parser`, `internal/analyzer`,
`internal/formatter`, `internal/language`, `internal/diag`; the editor grammar; corpus and
fmt fixtures; 2 integration test files and the benchmark; 1 docs example; docs: a new
how-to `affected.md`, `cli.md`, `runefile.md`, `GRAMMAR.md`, `diagnostics.md`, `mcp.md`,
`how-to/receipts.md`.

## Constitution Check

*GATE: evaluated against `.specify/memory/constitution.md` v1.5.0. No amendment.*

| Principle | Verdict | Notes |
|---|---|---|
| I. Command runner, not a build system | PASS | Tasks still always run by default: `rune TASK` is unchanged. Skipping happens only when the person asks with `rune affected`, every skip is reported with its reason, and doubt runs the work. Selection is kept apart from the cache: a selected task still goes through its own cache decision, logged as today. |
| II. Errors are a feature | PASS | Every wrong use of `[affected]` is a RUNE2025 error at the attribute, argument or value, before any side effect. A Runefile that fails analysis fails `rune affected` as any run, with nothing selected. Every fallback names its cause. |
| III. Minimal, total DSL | PASS | One declarative attribute with an adapter name and one named string argument, statically checked; grammar docs and fixtures ship with it. The expression language is untouched. |
| IV. Hand-written front end, idiomatic Go | PASS | The parser gains one case. One new focused `internal/` package, recorded under Complexity Tracking. |
| V. Boringly portable | PASS | Pure Go. Git and Go are run as external programs, as receipts run Git; their absence falls back to the full run. Paths use forward slashes in reports and patterns; Windows paths from the walk are converted as the cache converts them. |
| VI. Test-first, multi-layer verification | PASS | Failing tests first at each layer; real Git repositories and Go modules in tests; the binary through both surfaces; the docs example and the benchmark reproducible. |
| VII. AI-native, secure by default | PASS | `T__affected` passes the task tool's gate: grants, approvals, agent value rules and the sandbox. The Go query runs inside the task's sandbox on the agent surface, offline, and its patterns are validated so none reads as a flag. A dry run runs no task code. Reports carry masked arguments. |
| VIII. Go engineering discipline | PASS | Every Git and Go call carries a context and a timeout. No goroutine outlives the selection. No global state. Errors wrapped with `%w`. |
| Constraint: Docker-only testing | PASS | All gates run in the `test` and `test-sandbox` containers. |
| Constraint: locked package layout | PASS (tracked) | `internal/affected` is new; see Complexity Tracking. |
| Constraint: backward compatibility | BREAKING (CLI only) | `affected` becomes a built-in command name: a task named `affected` is run with `rune -- affected`, as for `verify`, `receipt` and `ci`. Runefiles are unchanged; the receipt and audit formats gain optional fields that older readers ignore. Release notes call it out. |
| Constraint: surface changes carry their docs | PASS | `docs/GRAMMAR.md`, `docs/runefile.md`, corpus and fmt fixtures in the same PR. |

**Post-design re-check**: PASS. The contracts add one command, one attribute, one diagnostic
code, one companion tool per marked task, one optional engine interface, one receipt field,
one audit field and one verify reason. No verdict changes.

## Project Structure

### Documentation (this feature)

```text
specs/065-affected-tasks/
├── plan.md              # This file
├── research.md          # Phase 0 decisions R1 to R20
├── data-model.md        # Phase 1: change set, candidates, decisions, report, records
├── quickstart.md        # Phase 1: validation scenarios
├── contracts/
│   ├── cli.md                  # rune affected: synopsis, flags, output, exit status
│   ├── report.md               # the report: text and JSON schema, reason codes
│   ├── runefile-attribute.md   # [affected] syntax and RUNE2025 cases
│   ├── go-adapter.md           # scope, metadata, mapping, fallbacks, substitution
│   ├── mcp-tool.md             # T__affected: name, schema, gate, result, audit
│   └── records.md              # receipts, verify, reuse, audit, rune log
├── checklists/
│   └── requirements.md
└── tasks.md             # Phase 2 output (/speckit-tasks)
```

### Source Code (repository root)

```text
cmd/rune/
├── affected.go              # NEW: the cobra command, its flags, usage errors
└── root.go                  # register the command (opts.Commands picks it up)

internal/affected/           # NEW package (R1)
├── changes.go               # Baseline, Change, ChangeSet; read with Git (R3, R4, R5)
├── select.go                # candidates, closures, matching, propagation, decisions (R6 to R10)
├── reason.go                # reason codes and sentences (R10)
├── gopkg.go                 # Go graph from go list output, mapping, affected set (R12)
├── report.go                # Report; text, JSON and summary renderings (R15)
└── *_test.go

internal/cli/
├── affected.go              # NEW: glue: candidates from the load, inputs, ignored check,
│                            #      Go query (direct or confined), report output, roots
├── run.go                   # execute: replace roots by the selection
├── mcp.go                   # CallAffected on the adapter
├── receipts.go, reuse.go    # selection in receipts; reuse skips subset runs
├── verify.go                # the subset reason
├── audit.go, log.go         # the affected summary in call records and rune log
└── *_test.go

internal/cache/cache.go      # export Matcher and ListFiles (R6, R7)
internal/receipt/            # Repo.Output; Receipt.Selection; ReasonSubset
internal/audit/record.go     # Affected on the call record
internal/ast/, internal/parser/attribute.go, internal/analyzer/affected.go,
internal/formatter/, internal/language/builtin.go, internal/diag/codes.go   # [affected]

mcpserver/
├── affected.go              # NEW: AffectedInfo, AffectedEngine, the tool and its handler
├── server.go, reload.go     # register T__affected next to T
└── audit.go                 # AuditAffected on the call record

test/integration/
├── affected_test.go         # NEW: the binary on fixture repositories; CLI and MCP agree
└── affected_bench_test.go   # NEW: //go:build affectedbench, the timing table (R19)

docs/
├── how-to/affected.md       # NEW
├── examples/affected-go/    # NEW: a small Go module with [affected("go", ...)]
└── cli.md, runefile.md, GRAMMAR.md, diagnostics.md, mcp.md, how-to/receipts.md

editors/vscode/syntaxes/runefile.tmLanguage.json   # the attribute name
testdata/corpus/affected.{rune,ast}, testdata/fmt/affected.{rune,fmt}
```

**Structure Decision**: the existing layout, plus one engine-free package for the selection
(R1). The engine glue stays in `internal/cli`, the protocol surface in `mcpserver`.

## Complexity Tracking

| Item | Why needed | Simpler alternative rejected because |
|---|---|---|
| New package `internal/affected` | Git change parsing, pattern matching over a task graph, the Go package graph and the report are a separate concern from running tasks and from the MCP protocol, and are tested with plain values and real repositories. | In `internal/cli`: adds about 1,500 lines to the largest package and mixes selection with execution. In `mcpserver`: grows the public API with Git and Go code. |
| Breaking CLI name `affected` | The issue names the command `rune affected`. | A root flag (`--affected`): hides the name change but mixes with `--dry-run`, `--list` and `--summary`, and does not match the issue or the other built-in commands. |
