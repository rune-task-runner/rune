# Implementation Plan: Verify a Task's Result Before Calling It a Success

**Branch**: `066-verify-postconditions` | **Date**: 2026-12-29 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/066-verify-postconditions/spec.md`

## Summary

`[verify("COMMAND", timeout="30s")]` gives a task one shell command that must exit zero after
its body did. The engine's `Execute` runs it, between the body and the cache record, so the
scheduler's order (prerequisites, `Execute`, `&&` hooks, or `||` hooks on an error) already
places it. A failed check is an error like a failed body: the exit code, the hooks, the receipt
and the MCP error flag follow from that. What is new is the attribute, the bounded run of the
check, a typed error that names the phase, and a place for the outcome in results and receipts.

## Technical Context

**Language/Version**: Go 1.27, `CGO_ENABLED=0`

**Primary Dependencies**: none new. `mvdan.cc/sh/v3` (the shell), the MCP Go SDK

**Storage**: the cache record in `.rune/cache`, and one optional field in receipts

**Testing**: `go test` in Docker: unit, golden corpus, binary-level integration, docs tests

**Target Platform**: Linux, macOS, Windows

**Project Type**: CLI and MCP server

**Performance Goals**: none; a task without `[verify]` does no extra work

**Constraints**: the run ends within 10 seconds after the time limit of a check (SC-002)

**Scale/Scope**: one attribute, one new file in each of `ast`, `analyzer`, `cli`, `mcpserver`

## Constitution Check

| Principle | Assessment |
|---|---|
| I. Command runner | Pass. A cache hit skips the body only and is logged as before. The check always runs |
| II. Errors are a feature | Pass. `RUNE2026` covers the attribute, with spans. Undefined names in the command are `RUNE2004` |
| III. Minimal, total DSL | Pass. A declarative attribute, no new expression. Grammar, docs and fixtures ship with it |
| IV. Hand-written front end, locked layout | Pass. No new package |
| V. Boringly portable | Pass. The check runs in the built-in shell unless the Runefile sets another. Ending its processes reuses the process group (Unix) and job object (Windows) of spec 064 |
| VI. Test-first | Pass. Each story starts with failing tests. Corpus and formatter fixtures are added |
| VII. Secure by default | Pass. On an agent's call the check runs in the same sandbox as the body, with `[network]` from the task, through the same masked and bounded writers |
| VIII. Go discipline | Pass. The check has a context with a timeout and an owner. Errors wrap |

Re-checked after design: no change. No amendment and no complexity to track.

## Project Structure

### Documentation (this feature)

```text
specs/066-verify-postconditions/
├── spec.md, plan.md, research.md, data-model.md, quickstart.md, tasks.md
├── contracts/{runefile-attribute,cli,mcp-result,records}.md
└── checklists/requirements.md
```

### Source Code (repository root)

```text
internal/ast/          verify.go (new), ast.go, dump.go
internal/parser/       attribute.go
internal/diag/         codes.go (RUNE2026)
internal/analyzer/     verify.go (new), analyzer.go, quoting.go
internal/formatter/    formatter.go
internal/language/     builtin.go
internal/cache/        cache.go (Forget)
internal/runtime/      executor.go (SelectCheck), shell/shell.go, interp/interp.go, scheduler/scheduler.go
internal/cli/          verification.go (new), run.go, receipts.go, mcp.go, mcpoutput.go
internal/receipt/      receipt.go
mcpserver/             verification.go (new), server.go, handler.go, structured.go, summary.go
testdata/, test/integration/, docs/, editors/vscode/
```

`internal/cli/verify.go` is the `rune verify` command, so the new file is `verification.go`.

**Structure Decision**: the existing layout. The check is a phase of the engine, not a new
runner.

## Complexity Tracking

None.
