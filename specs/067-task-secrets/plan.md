# Implementation Plan: Give a Task Its Credentials at Run Time, Not the Agent

**Branch**: `067-task-secrets` | **Date**: 2026-12-30 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/067-task-secrets/spec.md`

## Summary

`[secret("NAME", from="provider:reference")]` binds a variable of one task to a value a provider's
command-line tool returns. The engine fetches it right before the body or its check starts, adds
every value to the mask set of that run, puts it in the environment of those two processes only, and
drops it, revoking any lease, when the task ends. An agent's call needs an allowance the operator
gave with `--allow-secret TASK=REFERENCE`, checked with the value policies before anything runs.

What is new: the attribute, one package that talks to the four tools, a mask set that can grow, and
the allowance. Everything else goes through the paths that exist: the body's environment, the masked
writers, the policy walk and the sandbox worker.

## Technical Context

**Language/Version**: Go 1.27, `CGO_ENABLED=0`

**Primary Dependencies**: none new. The `aws`, `vault`, `op` and `gcloud` programs, only where a task
refers to them

**Storage**: none

**Testing**: `go test` in Docker: unit with a stand-in runner, binary-level integration with stand-in
programs on `PATH`, the real sandbox suite, golden corpus, docs tests. No real provider

**Target Platform**: Linux, macOS, Windows

**Project Type**: CLI and MCP server

**Performance Goals**: none; a run that reaches no `[secret]` does no extra work (SC-006)

**Constraints**: 30 s for each fetch, 10 s for each renewal and revocation

**Scale/Scope**: one attribute, one server option, one new package, one new file in `ast`,
`analyzer` and `cli`

## Constitution Check

| Principle | Assessment |
|---|---|
| I. Command runner | Pass. A cache hit without a check fetches nothing |
| II. Errors are a feature | Pass. `RUNE2027` covers names, references and combinations, with spans |
| III. Minimal, total DSL | Pass. A declarative attribute of two literals. Grammar, docs and fixtures ship with it |
| IV. Hand-written front end, locked layout | **Needs justification**: one new package, `internal/secrets`. See Complexity Tracking |
| V. Boringly portable | Pass. No SDK, no cgo. The tools are optional programs, as `git` and `bwrap` are |
| VI. Test-first | Pass. Each story starts with failing tests |
| VII. Secure by default | **Amendment**: "Secrets come only from the environment or the agent CLI's own session" gains a third source. The default is closed: no allowance, no secret |
| VIII. Go discipline | Pass. Every external call has a context and a timeout. The renewal goroutine belongs to the run that fetched and ends before it returns |

Re-checked after design: no change. The amendment (MINOR; the same pull request also ends the Windows releases, so the version is 2.0.0) ships in the same pull
request, whose merge is the approval, as spec 053 did.

## Project Structure

### Documentation (this feature)

```text
specs/067-task-secrets/
├── spec.md, plan.md, research.md, data-model.md, quickstart.md, tasks.md
├── contracts/{runefile-attribute,providers,cli-and-mcp}.md
└── checklists/requirements.md
```

### Source Code (repository root)

```text
internal/secrets/      ref.go, provider.go, fetch.go, lease.go (new package)
internal/mask/         set.go (Growing, Add)
internal/ast/          secret.go (new), ast.go, dump.go
internal/parser/       attribute.go
internal/diag/         codes.go (RUNE2027)
internal/analyzer/     secret.go (new), analyzer.go
internal/formatter/    formatter.go
internal/language/     builtin.go
internal/cli/          secrets.go (new), run.go, verification.go, mcp.go, service.go, serve.go,
                       mcpreload.go, dispatch.go
cmd/rune/              serve.go (--allow-secret)
.specify/memory/       constitution.md
testdata/, test/integration/, docs/, editors/vscode/
```

**Structure Decision**: the existing layout, plus one package. The `mcpserver` package does not
change: a refusal is an error like a policy's, and no credential comes near it.

## Complexity Tracking

| Deviation | Why needed | Simpler alternative rejected because |
|---|---|---|
| New package `internal/secrets` | The reference grammar is needed by the analyzer and by the engine, and the analyzer cannot import `cli`. The provider code has its own tests | Putting it in `cli` duplicates the grammar; in `ast` it would put process execution in the syntax tree |
| Constitution amendment | The issue asks for a source of secrets the constitution does not name | Keeping the text would make the feature a violation |
