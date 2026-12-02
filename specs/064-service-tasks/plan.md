# Implementation Plan: Long-Running Service Tasks

**Branch**: `064-service-tasks` | **Date**: 2026-12-02 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/064-service-tasks/spec.md`

## Summary

Close issue #58. A task attribute, `[service(ready="URL", timeout="DURATION")]`, marks a task
whose body runs until it is stopped. Over MCP such a task is offered as four tools,
`T__start`, `T__status`, `T__logs` and `T__stop`, instead of one. Start runs the call's
gates and the task's dependencies, launches the body in a worker process, and returns when
an HTTP check of the loopback URL passes, or with the cause when it does not. The service
then belongs to the client session that started it until it is stopped, the session ends,
an HTTP session's lease runs out, a reload removes the task, or the server shuts down.

The public `mcpserver` package owns the lifecycle: sessions, the registry, identity and
single-flight, states, leases, log buffers, the tools and their schemas, and audit events.
The engine in `internal/cli` owns what runs: binding, policies, approvals, the sandbox,
dependencies through the scheduler, the worker, readiness, stop, receipts and orphan
records. They meet at a new optional `ServiceEngine` interface (R4).

Every service runs in a worker, `rune --sandbox-worker`, inside bubblewrap in mode
`enforce` and in a process group or job object with `--sandbox off` (R5). The worker makes
the readiness checks from where the body runs, so a service without `[network]` is checked
on its own loopback and gains no network (R6). The command line is unchanged. Full decisions
are in [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27 (`go 1.27.0` in `go.mod`), pure Go, `CGO_ENABLED=0` builds

**Primary Dependencies**: no new module. go-sdk v1.6.1 (`ServerSession.Wait`, tool
registration), `golang.org/x/sys/windows` (already required) for job objects, the standard
library's `net/http`, `net/url`, `os/exec`, `syscall`. Existing: `internal/ast`,
`internal/parser`, `internal/analyzer`, `internal/formatter`, `internal/language`,
`internal/diag`, `internal/sandbox`, `internal/runtime/scheduler`, `internal/audit`,
`internal/receipt`, `internal/mask`, `mcpserver`.

**Storage**: in memory: the registry of instances and their log buffers. On disk: one
orphan record per unsandboxed live instance under `.rune/services/`; `service` records in
the audit log; one receipt per service run with `set receipts`.

**Testing**: `go test` in Docker only. `mcpserver`: a fake `ServiceEngine` and a fake clock
for states, single-flight, sessions, leases, reload, shutdown, schemas, texts and bounds.
`internal/cli`: the test binary as the worker (as the sandbox tests do), real HTTP servers in
bodies, process-tree checks, orphan records; sandbox cases in `test-sandbox`. Front end:
parser, analyzer (every RUNE2024 case), formatter, language registry, corpus and fmt fixtures.
`internal/audit`, `internal/receipt`: the new record and status. `test/integration`: the real
binary over stdio and HTTP. The docs harness with a new example.

**Target Platform**: Linux, macOS, Windows (amd64, arm64), single static binary. The sandbox
remains Linux only.

**Project Type**: CLI tool with an embeddable MCP server library (existing layout)

**Performance Goals**: a ready start returns within one check interval (500 ms) of the
service's first answer. A service costs one worker process, two goroutines in the server
(output copy, watcher) and its log buffers.

**Constraints**: memory per instance bounded: 2 × 256 KiB of log, plus fixed state; at most
16 live instances per server (R17, R10). A ready service survives the end of its start call
(FR-018). No process of a failed start or a stopped service remains (FR-017, FR-024), within
the per-OS limits of R9. Results of Runefiles without `[service]` unchanged (FR-043). The
command line unchanged (FR-006). New prose avoids the em dash (maintainer rule).

**Scale/Scope**: 1 new attribute and 1 diagnostic code; 3 new files in `mcpserver` and
changes to `server.go`, `reload.go`, `transport.go`, `audit.go`, `linebuffer.go`; about 6 new
files in `internal/cli` and changes to `mcp.go`, `run.go`, `sandboxexec.go`, `serve.go`,
`agentexec.go`, `audit.go`, `log.go`, `receipts.go`; small additions to `internal/ast`,
`internal/parser`, `internal/analyzer`, `internal/formatter`, `internal/language`,
`internal/diag`, `internal/audit`, `internal/receipt`; the editor grammar; corpus and fmt
fixtures; 1 integration test file; 1 docs example; docs: `runefile.md`, `GRAMMAR.md`,
`diagnostics.md`, `mcp.md`, `cli.md`, `how-to/receipts.md`.

## Constitution Check

*GATE: evaluated against `.specify/memory/constitution.md` v1.5.0. No amendment.*

| Principle | Verdict | Notes |
|---|---|---|
| I. Command runner, not a build system | PASS | A service always runs when started; `[cache]` and `[reuse]` are rejected on it. Nothing is skipped. |
| II. Errors are a feature | PASS | Every wrong use is a RUNE2024 error at the attribute, argument or value, before any side effect, including a tool name clash and a service used as a dependency. A failed start names its cause. |
| III. Minimal, total DSL | PASS | One declarative attribute with named string arguments, statically checked; grammar docs and fixtures ship with it. The expression language is untouched. |
| IV. Hand-written front end, idiomatic Go | PASS | The parser gains one case. No new package: the lifecycle goes in `mcpserver`, the running in `internal/cli`, as for plans and problems. |
| V. Boringly portable | PASS | Pure Go. Process groups through `syscall` on Unix, job objects through `x/sys/windows`, already a dependency. Services work on all three systems; the sandbox stays Linux only, and its absence refuses a start as it refuses a call. The per-OS cleanup limits are documented (R9). |
| VI. Test-first, multi-layer verification | PASS | Failing tests first at each layer; real processes and real HTTP checks in `internal/cli`; the binary over both transports; the docs example validated by the harness. |
| VII. AI-native, secure by default | PASS | Start passes every gate a call passes (grants, approvals, agent values, sandbox). A service keeps its task's sandbox; the check reaches only a loopback URL from inside the service's own namespace and gives it nothing. Sessions cannot see each other's services. Logs are masked. No PID is ever accepted. The HTTP endpoint stays opt-in, loopback and token-gated. |
| VIII. Go engineering discipline | PASS | Every goroutine has an owner and an exit: the session watcher ends with its session, the instance watcher with its worker, the output copies with the worker's pipes, lease timers with their session or instance. Each check and stop has a deadline. No global state. Errors wrapped with `%w`. |
| Constraint: Docker-only testing | PASS | All gates run in the `test` and `test-sandbox` containers. |
| Constraint: locked package layout | PASS | No new package. |
| Constraint: backward compatibility | PASS | Not breaking: `service` was an unknown attribute; tools, schemas and records of other tasks are unchanged; the audit and receipt formats gain a record type and a status that older readers already treat as unknown. |
| Constraint: surface changes carry their docs | PASS | `docs/GRAMMAR.md`, `docs/runefile.md`, corpus and fmt fixtures in the same PR. |

**Post-design re-check**: PASS. The contracts add one attribute, one diagnostic code, four
tools per service task, one optional engine interface, one optional auditor interface, one
audit record type, one receipt status and one server flag. No verdict changes.

## Project Structure

### Documentation (this feature)

```text
specs/064-service-tasks/
├── plan.md              # This file
├── research.md          # Phase 0 decisions R1 to R25
├── data-model.md        # Phase 1: spec, instance, states, identity, records
├── quickstart.md        # Phase 1: validation scenarios
├── contracts/
│   ├── runefile-attribute.md   # syntax, RUNE2024 cases, scope
│   ├── mcp-tools.md            # the four tools: names, schemas, hints, texts, bounds, sessions
│   └── records.md              # audit records, receipts, orphan records
├── checklists/
│   └── requirements.md
└── tasks.md             # Phase 2 output (/speckit-tasks)
```

### Source Code (repository root)

```text
internal/ast/ast.go              # AttrService, ServiceSpec, (*Task).Service
internal/ast/dump.go             # service printed with its arguments
internal/parser/attribute.go     # the service case: named strings
internal/analyzer/service.go     # checkService (RUNE2024): arguments, combinations,
                                 # dependency and hook use, tool name clashes
internal/analyzer/analyzer.go    # call it
internal/diag/codes.go           # CodeInvalidService
internal/formatter/formatter.go  # [service(ready="...", timeout="...")]
internal/language/builtin.go     # completion and hover entry
editors/vscode/syntaxes/runefile.tmLanguage.json   # the name
testdata/corpus/service.{rune,ast}, testdata/fmt/service.{rune,fmt}

mcpserver/service.go             # ServiceInfo, ServiceEngine, ServiceRequest, ServiceIdentity,
                                 # ServiceProcess, ServiceStartError,
                                 # ServiceAuditor, AuditServiceEvent
mcpserver/services.go            # the registry: sessions, instances, admission, states,
                                 # watchers, leases, reload and shutdown stops
mcpserver/servicetools.go        # the four tools: registration, handlers, input and output
                                 # schemas, hints, descriptions, texts
mcpserver/server.go              # TaskInfo.Service, Options.ServiceLease, the registry
mcpserver/reload.go              # Replace registers service tools, stops removed services;
                                 # the middleware records each session's last request
mcpserver/transport.go           # ServeStdio, ServeHTTP and StartHTTP stop services on exit
mcpserver/linebuffer.go          # (*LineBuffer).Last

internal/cli/service.go          # StartService: the call path with Admit, the deferred
                                 # receipt, the ServiceProcess of a worker
internal/cli/serviceworker.go    # the worker side: address check, body, checks, control
internal/cli/servicecheck.go     # the HTTP readiness check
internal/cli/serviceproc_unix.go     # process group, SIGTERM and SIGKILL of the group
internal/cli/serviceproc_windows.go  # job object, TerminateJobObject
internal/cli/serviceorphans.go   # .rune/services records and the start-up warning
internal/cli/mcp.go              # Tasks() fills Service; the adapter is a ServiceEngine
internal/cli/run.go              # the body runner launches a service body
internal/cli/sandboxexec.go      # the job kind service, the event lines, a worker that
                                 # outlives its call
internal/cli/serve.go            # --service-lease, the orphan check at start
internal/cli/agentexec.go        # the endpoint's stop stops its services
internal/cli/audit.go, log.go    # the service record, written and printed
internal/cli/receipts.go         # the service receipt

internal/audit/record.go         # TypeService and its fields
internal/receipt/receipt.go      # StatusService, Service
internal/receipt/verify.go       # service is its own reason

test/integration/service_mcp_test.go
docs/examples/dev-server/        # Runefile, server.go, README.md
docs/runefile.md, docs/GRAMMAR.md, docs/diagnostics.md, docs/mcp.md, docs/cli.md,
docs/how-to/receipts.md
```

**Structure Decision**: the existing layout. The session rules live in the public
`mcpserver` package so every engine gets them; running and confining processes stays in
Rune's engine.

## Complexity Tracking

No violation to justify.
