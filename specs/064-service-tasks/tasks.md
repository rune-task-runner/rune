---

description: "Task list for spec 064: long-running service tasks"
---

# Tasks: Long-Running Service Tasks

**Input**: Design documents from `/specs/064-service-tasks/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Required. Constitution Principle VI and spec FR-047 ask for them. In every phase the
test tasks come first, and a test is written and seen to fail before the change that makes it
pass.

**Organization**: Tasks are grouped by user story. Paths are from the repository root.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (a different file from the tasks beside it, no dependency on an
  incomplete task)
- **[Story]**: The user story the task belongs to (US1 to US7)

## Conventions for every task

- Tests run in Docker only:
  `docker compose run --rm -e GOFLAGS=-buildvcs=false test go test <pkgs>`.
  Add `-e CGO_ENABLED=1` and `-race` for race runs. Sandbox cases run in the `test-sandbox`
  service. After a run that writes into the repo (`-update`), give the files back to the user
  (`chown`).
- Every function added or changed gets a unit test of its own, with a case for each branch.
  The target is 90% statement coverage of the new code.
- Keep it simple: no abstraction, option or helper that a task below does not name.
- A Runefile without `[service]` keeps today's tools, schemas, results and records byte for
  byte (FR-043).
- Every goroutine has an owner and an exit, and tests check for leaks with the package's
  `goleak` setup.
- Tests that wait for a process use deadlines, never a bare sleep; timings in tests come from
  fields the tests shrink (check interval, grace period, lease), not from package globals.
- Golden and fixture files are regenerated with `-update`, never edited by hand, and read
  before they are kept.
- New prose and comments avoid the em dash.

---

## Phase 1: Setup

**Purpose**: a known-good baseline.

- [X] T001 Run `go test ./mcpserver/... ./internal/cli/... ./internal/parser/... ./internal/analyzer/... ./internal/formatter/... ./internal/language/... ./internal/audit/... ./internal/receipt/... ./test/...` in Docker on branch `064-service-tasks` before any change, and the `internal/cli` sandbox tests in `test-sandbox`, and record that they pass

---

## Phase 2: Foundational (blocking prerequisites)

**Purpose**: the attribute exists in the language with every static rule; the server and the
engine share the service types; the worker can run a service job and own its process tree.
Every story needs this.

### Tests for the foundation

- [X] T002 [P] Parser tests in `internal/parser/service_test.go`: `[service(ready="http://localhost:3000/health")]` gives kind `service` with the pair `ready` and its span; `[service(ready="...", timeout="2m")]` keeps both pairs in source order; `[service]`, `[service()]`, `[service("http://x")]` (a positional value), `[service(ready=x)]` and `[service(ready="a" timeout="b")]` are each one parse error, or reach the analyzer as `contracts/runefile-attribute.md` says; `TestParserKnowsAllASTAttributes` passes with the new name
- [X] T003 [P] AST tests in `internal/ast/service_test.go`: `(*Task).Service()` returns `ServiceSpec{Ready: "...", Timeout: 60s}` without `timeout`, the parsed duration with it, and nil without the attribute
- [X] T004 [P] Analyzer tests in `internal/analyzer/service_test.go`, one case per row of the RUNE2024 table in `contracts/runefile-attribute.md`, each asserting the code, the exact message and the span: no `ready`; `ready` values `"::"` (no parse), `"https://localhost:3000"`, `"http://example.com/"`, `"http://10.0.0.1:3000/"`, `"http://user@localhost:3000/"`, `"http://localhost:3000/#x"`; `timeout` values `"soon"`, `"500ms"`, `"11m"`; unknown argument `readyy` suggesting `ready`; `ready` twice; a positional value; `[service]` twice; each of `[cache]`, `[reuse]`, `[plan]`, `[applies]`, `[context]`, `[agent-output]`, `[agent-summary]`, `[problems]` beside it; an `agent` body; an `&&` hook and an `||` hook on the service task; a service task named as a dependency, as an `&&` hook and as an `||` hook of another task; a service task depending on a service task; clashes: a module `dev` with a task `start` beside a service task `dev` (both `dev__start`), a task literally named `dev__stop` where task names allow it, two service tasks whose names collide (`a` and a module task giving `a__start`), and a clash with a task of another OS (still an error); and valid cases: `ready` with `localhost`, `127.0.0.2`, `[::1]`, no port, a path and a query; `timeout` `1s` and `10m`; with `[confirm]`, `[network]`, `[readonly]`, `[agent-allow]`, `[env]`, `[linux]`, `[working-directory]`, `[parallel]`, a `python` body and ordinary dependencies; a private service task
- [X] T005 [P] Formatter and dump fixtures: `testdata/fmt/service.rune` and `.fmt` (arguments in both orders kept as written, spacing normalised to `[service(ready="...", timeout="...")]`), `testdata/corpus/service.rune` and `.ast`; generate with `-update` and read them
- [X] T006 [P] Language registry tests in `internal/language/hover_test.go` and `internal/language/completion_test.go`: hover on `service` shows its signature and text; completion offers `service`; `TestRegistryMatchesASTAttributes` passes
- [X] T007 [P] `LineBuffer.Last` tests in `mcpserver/linebuffer_test.go`: last n lines of a held stream with and without a final line feed; n larger than the lines held; a stream past 256 KiB returns only lines whose start is held, and the report says how many lines are not shown; one line longer than the buffer returns its held end and reports `cut`; concurrent writes and reads under `-race`; `held()` never passes the limit after 100 MB written
- [X] T008 [P] Worker protocol tests in `internal/cli/serviceworker_test.go` with in-memory pipes: a `service` job round-trips through JSON with `ready` and `timeoutMs`; the worker writes `started`, then one event line per event, each at most 1 KiB; `readServiceEvents` decodes `in-use`, `ready`, `check` with a status and with an error, then the final result; a line past 1 KiB, an unknown event and a malformed line end the read as "worker ended without a result"; `check\n` and `stop\n` on the control pipe are read, and EOF on it is treated as stop
- [X] T009 [P] Readiness check tests in `internal/cli/servicecheck_test.go` against `httptest` servers: 200, 204, 302 and 399 pass; 199, 400 and 500 fail with the status; a redirect is not followed (the target server sees no request); `HTTP_PROXY` and `http_proxy` set to a server that records requests is never used; an answer slower than the check's limit fails with a timeout; a body of 10 MB is read at most 4 KiB; a closed port fails with the connection error; `addressInUse` reports true for a listening port and false for a closed one within its 1 s limit, for `localhost`, `127.0.0.1` and `[::1]` (skipped where IPv6 is absent)
- [X] T010 [P] Process tree tests in `internal/cli/serviceproc_unix_test.go` (build tag `unix`): a worker started in its own process group; `terminateGroup` delivers SIGTERM to a child and a grandchild of the worker; `killGroup` ends a grandchild that ignores SIGTERM; after both, no process of the group remains (checked with `kill(-pgid, 0)` returning `ESRCH` within a deadline)
- [X] T011 [P] Process tree tests in `internal/cli/serviceproc_windows_test.go` (build tag `windows`): a worker assigned to a job object before it reads its job; a child and a grandchild it starts are in the job; `TerminateJobObject` ends all of them; closing the job handle ends them too

### Implementation for the foundation

- [X] T012 Add `AttrService`, `ServiceSpec` and `(*Task).Service()` to `internal/ast/ast.go`, the name to `KnownAttributes`, and the dump form to `internal/ast/dump.go`
- [X] T013 Add the `service` case to `internal/parser/attribute.go`: named string arguments only, as `[plan(...)]` takes them
- [X] T014 Add `CodeInvalidService` (`RUNE2024`) to `internal/diag/codes.go`, and `internal/analyzer/service.go` with `checkService` for every case of T004, called from `internal/analyzer/analyzer.go`; the tool names repeat the mapping of `mcpserver.toolName` (`::` becomes `__`), and a test in `internal/analyzer/service_test.go` checks that both give the same names
- [X] T015 [P] Add the canonical form to `internal/formatter/formatter.go`, the entry to `internal/language/builtin.go`, and `service` to `editors/vscode/syntaxes/runefile.tmLanguage.json`
- [X] T016 [P] Add `(*LineBuffer).Last(n int) (string, StreamReport)` and the `Cut` field of the report to `mcpserver/linebuffer.go`
- [X] T017 Add `mcpserver/service.go` with the types of `data-model.md`: `ServiceInfo`, `ServiceEngine`, `ServiceRequest`, `ServiceIdentity` (with `Equal`), `ServiceAdmission`, `ServiceProcess`, `CheckResult`, `ServiceStartError`, `ServiceAuditor`, `AuditServiceEvent`, the stop reasons and the states as constants; and `TaskInfo.Service` and `Options.ServiceLease` in `mcpserver/server.go`
- [X] T018 Add `internal/cli/servicecheck.go`: `checkReady(ctx, url) CheckResult` and `addressInUse(ctx, url) bool` as research R6 says, with the interval, check limit and read limit as fields of a `checkConfig` the worker and tests set
- [X] T019 Add `internal/cli/serviceproc_unix.go` and `internal/cli/serviceproc_windows.go`: start a worker command in a new process group (Unix: `Setpgid`, and `Pdeathsig: SIGKILL` on Linux) or a job object with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` and `CREATE_NEW_PROCESS_GROUP` (Windows), assigned before the job is written; `terminateGroup` (Unix SIGTERM to the group; Windows nothing) and `killGroup` (Unix SIGKILL to the group; Windows `TerminateJobObject`)
- [X] T020 Extend `internal/cli/sandboxexec.go` and add `internal/cli/serviceworker.go`: the job kind `service` with `Service{Ready, TimeoutMs}`; on the worker side, the address check, the body started on its own goroutine, checks every interval until ready, exit, deadline or stop, the control pipe read for `check` and `stop`, SIGTERM to the body's processes on `stop` (`kill(-1)` when the worker runs in a PID namespace of its own, `kill(0)` with SIGTERM ignored by the worker otherwise), one event line per event, then the result as today; on the server side, `readServiceEvents`
- [X] T021 Run T002 to T011 and make them pass; run the front-end packages' whole tests

**Checkpoint**: a Runefile with `[service]` loads or fails with RUNE2024; the worker can run a
service job and the server can own its process tree.

---

## Phase 3: User Story 1 - Start a dev server and keep using it (Priority: P1) MVP

**Goal**: an agent starts a service, uses it across calls, starts it again harmlessly, and
stops it; four tools replace the task's tool.

**Independent Test**: the small HTTP server of `docs/examples/dev-server/` started over
stdio and HTTP, ten later requests answered, a repeated start without a second launch, a
stop leaving no process.

### Tests for User Story 1

- [X] T022 [P] [US1] Tool list tests in `mcpserver/servicetools_test.go` with a fake engine: a service task gives `T__start`, `T__status`, `T__logs`, `T__stop` and no tool `T`; a module task `web::dev` gives `web__dev__start` and so on; the input schemas, hints and descriptions match `contracts/mcp-tools.md`; the output schemas validate every result the later tests produce; a service tool whose name a task tool already has is not registered; `--allow dev` and `--deny dev` show or hide all four; a Runefile without services lists exactly today's tools: every existing tool-list test passes unchanged, and one golden file holds the `tools/list` JSON of a Runefile without services
- [X] T023 [P] [US1] Registry tests in `mcpserver/services_test.go` with a fake engine and clock: a start that reaches ready returns the state `ready`, an instance id of 16 hex digits, `readyAt` and the text `dev: ready at URL after Ns (instance ID)`; a second start with the same identity returns `already: true` with the same id and no second call to the engine's launch; stop moves to `stopping` then `stopped` with reason `requested`, calls the process's `Stop` once, and returns the text of the contract; status after it says `stopped`; the instance id does not depend on task, session or arguments (two starts give two unrelated ids)
- [X] T024 [P] [US1] Engine tests in `internal/cli/service_test.go` with the test binary as worker and `--sandbox off`: `StartService` on a task whose body runs a small HTTP server (a Go program built once for the tests in `internal/cli/testdata/servicehttp/`) that answers `/health` after 300 ms returns a ready process no sooner than 300 ms and no later than 300 ms plus one check interval plus 200 ms of slack (SC-001); the server answers 10 requests over 2 s after the start's context was cancelled; `Stop` returns after the worker and the server process ended; a body that ignores SIGTERM is ended after the grace period (shrunk to 300 ms in the test) and `Stop` returns then; `Admit` is called once with the effective arguments and the definition digest, before anything runs; `Tasks()` fills `Service` for a service task only
- [X] T025 [P] [US1] Integration test in `test/integration/service_mcp_test.go`: through the built binary, `rune mcp` (stdio) and `rune serve --http`, with `--sandbox off`, on a copy of `docs/examples/dev-server/`: list tools, call `dev__start`, make 10 HTTP requests to the server spread over at least 1 minute (SC-001; the test is skipped with `-short`), call `dev__start` again (already running), `dev__stop`, and check that no process of the service remains; `rune dev` on the command line runs in the foreground until interrupted, as without the attribute

### Implementation for User Story 1

- [X] T026 [US1] Add `mcpserver/services.go`: the registry keyed by session, with instances by task; `start` (admission through `ServiceRequest.Admit`, the launch through `ServiceEngine.StartService`, the outcome stored and broadcast to waiters), `status` without checks for now, `stop`; one watcher goroutine per launched instance that marks `exited` when `Done` closes
- [X] T027 [US1] Add `mcpserver/servicetools.go`: registration from `Replace` (four tools per `TaskInfo` with `Service`, none of its own name, task tools first), the four handlers, input and output schemas, hints, descriptions and texts of `contracts/mcp-tools.md`; the start handler goes through the same authorization as `handler` (refactor the shared part of `handler` into a function both use, with its own unit test)
- [X] T028 [US1] Add `internal/cli/service.go`: `(*mcpAdapter).StartService` takes the path of `call` (bind, `Admit`, policy, sandbox preflight, approval, `scheduler.Run`), with the engine told which task is the service; `Tasks()` in `internal/cli/mcp.go` fills `Service`; in `internal/cli/run.go` the body runner launches the service body in a worker (in the sandbox through `sandboxState.launch`'s command, outside it through T019), waits for `ready` or the end, and returns nil on ready; `workerProcess` implements `ServiceProcess` with `Ready`, `Check`, `Done`, `Exit` and `Stop` per research R8
- [X] T029 [US1] Write `docs/examples/dev-server/Runefile`, `server.go` (answers `/health` with 200 after `-delay`, logs each request on stdout) and `README.md` following the example contract the docs harness checks (`Use case:`, `Demonstrates:`, `Prerequisites:` naming Go, `Run it`, `Expected output`); the first `rune` command of its "Run it" block must exit by itself (`rune --list`), because `TestExamplesRun` runs it and waits; the MCP steps follow it
- [X] T030 [US1] Run T022 to T025 and make them pass; run `go test ./mcpserver/... ./internal/cli/...` with `-race`

**Checkpoint**: MVP. An agent can start, reuse and stop a dev server.

---

## Phase 4: User Story 2 - A start that fails says why and leaves nothing behind (Priority: P1)

**Goal**: deadline, address in use, exit before ready, and cancellation each fail with their
cause and the last lines of output, and no process remains.

**Independent Test**: four tasks, one per failure; check each result and the process table.

### Tests for User Story 2

- [X] T031 [P] [US2] Engine tests in `internal/cli/service_test.go`: a body that never answers fails at a 1 s deadline with cause `deadline`, the URL and the deadline in the detail, and the body's last lines in the logs; a port already listening (a listener the test holds) fails with cause `in-use` and the body never runs (it would create a file; the file is absent); a body that prints `boom` to stderr and exits 1 fails at once (well before the deadline) with cause `exited` and exit code 1; cancelling the start's context during the wait fails with cause `cancelled`; a stop during the wait fails the start with cause `stopped`; a body that starts a server in the background and exits 0 at once fails with cause `exited`, and the background process is gone afterwards; after each, no process of the group remains; after each, a new start launches with a new id
- [X] T032 [P] [US2] Registry tests in `mcpserver/services_test.go`: a failed start stores `failed` with its reason, `ended`, and the last 20 lines of each stream in the start result's `stdout` and `stderr`; the result has `isError: true` and the texts of `contracts/mcp-tools.md`; status afterwards says failed with the cause and the time; the in-use failure has no instance id in its text and says nothing was started
- [X] T033 [P] [US2] Integration cases in `test/integration/service_mcp_test.go`: the four failures over stdio, each checked for its text and for no remaining process

### Implementation for User Story 2

- [X] T034 [US2] Return `ServiceStartError` with each cause from `internal/cli/service.go` and `internal/cli/serviceworker.go`, after `Stop`-style cleanup of the group or sandbox; keep the start's wait on a context that a stop of the starting instance cancels (research R11)
- [X] T035 [US2] Render failed starts in `mcpserver/servicetools.go` with the stream tails from the instance's buffers
- [X] T036 [US2] Run T031 to T033 and make them pass

**Checkpoint**: a failed start is explained and clean.

---

## Phase 5: User Story 3 - See the state and logs of a running service (Priority: P1)

**Goal**: status reports what is true now; logs return bounded, masked lines.

**Independent Test**: kill a ready service, break its health URL, flood its output, print a
secret; check status and logs.

### Tests for User Story 3

- [X] T037 [P] [US3] Registry tests in `mcpserver/services_test.go`: status of a ready instance calls `Check` once and reports `ready` with `checked` and `check.status`; a failing check gives `unhealthy` with the status or error, and a passing one after it `ready` again; a process whose `Done` closes is `exited` with the exit code without a status call, also for exit code 0, never `stopped`; status of a session with no instance is `none` and not an error; logs with `lines=50` return the last 50 lines of each stream and the reports; `lines` 0, 1,001 and a string are rejected by the schema check; logs of an exited or stopped instance stay until the next start of the task in the session
- [X] T038 [P] [US3] Engine tests in `internal/cli/service_test.go`: a body that serves `/health` until a request to `/fail` makes it answer 500 gives `unhealthy`; a body killed from outside gives `exited` with its status; a body printing `$SECRET` (in the server's environment, masked) never shows it in logs or in a failed start's tails; a body writing 1 GB and one writing a 100 MB line keep both buffers within 256 KiB each and the logs result within the output limit, with `cut` true for the long line
- [X] T039 [P] [US3] Integration cases in `test/integration/service_mcp_test.go`: logs of the example server after 20 requests show its request lines; status after the server process is killed says exited

### Implementation for User Story 3

- [X] T040 [US3] Add the checks to status, the `unhealthy` state and the logs handler to `mcpserver/services.go` and `mcpserver/servicetools.go`
- [X] T041 [US3] Implement `workerProcess.Check` in `internal/cli/service.go` over the control pipe with a 2 s limit, and wire the masked writers in front of the log buffers
- [X] T042 [US3] Run T037 to T039 and make them pass

**Checkpoint**: the agent can observe its service.

---

## Phase 6: User Story 4 - A service ends with its session and stays inside it (Priority: P1)

**Goal**: per-session ownership; every way a session or server ends stops its services.

**Independent Test**: two HTTP sessions; end the owning session each way; count processes.

### Tests for User Story 4

- [X] T043 [P] [US4] Registry tests in `mcpserver/services_test.go` with two fake sessions: session B gets `none` from status, nothing from logs, "nothing to stop" from stop, while A's instance is untouched (its `Stop` never called); the end of A's session (the fake `Wait` returns) stops A's instances with reason `session-ended` and B's are untouched; a lease of 1 minute on a fake clock stops an HTTP session's instance after a minute without requests and not after 59 s, any request in between renews it, the expiry releases the instance's log buffers (logs then return empty streams with the state and reason), and a stdio session (no id) never expires; when a session ends, the registry holds nothing of it afterwards; a shutdown stops every instance in parallel with reason `server-shutdown` and returns when all `Stop` calls returned; the session goroutine exits when its session ends (goleak)
- [X] T044 [P] [US4] Transport tests in `mcpserver/transport_test.go`: `ServeStdio` returns only after the instances stopped when the input closes; `ServeHTTP` stops instances when its context ends; the stop function of `StartHTTP` stops them before it closes; a client `DELETE` of its HTTP session stops that session's instances; ending one request, or closing and reopening the client's GET stream, stops nothing
- [X] T045 [P] [US4] Integration cases in `test/integration/service_mcp_test.go`: over HTTP, session B cannot see or stop A's `dev`, and B's `dev__start` with `[network]` on the same port fails with "address in use" while A's server keeps answering; closing stdin of `rune mcp`, sending `DELETE` to the HTTP session, `--service-lease 1m` with no request, and SIGTERM to `rune serve` each leave no process of the service; an `agent` task whose stub agent starts the service through its endpoint leaves no process when the task ends

### Implementation for User Story 4

- [X] T046 [US4] Key the registry by `*mcp.ServerSession` in `mcpserver/services.go`, start one `Wait` goroutine per session with a live instance, remove a session's entries when it ends, add the lease timer (which also releases the stopped instances' log buffers) and `shutdown`
- [X] T047 [US4] Record each session's last request in the middleware in `mcpserver/reload.go`; stop services on exit in `mcpserver/transport.go`
- [X] T048 [US4] Add `--service-lease` to `rune serve` in `internal/cli/serve.go` (1m to 24h, usage error outside that range and without `--http`), passed as `Options.ServiceLease`; make the endpoint's stop in `internal/cli/agentexec.go` stop its services
- [X] T049 [US4] Run T043 to T045 and make them pass

**Checkpoint**: no service outlives its session.

---

## Phase 7: User Story 5 - Starting a service follows the same rules as calling the task (Priority: P2)

**Goal**: every gate of a call applies to a start; the sandbox keeps its rules.

**Independent Test**: confirm, agent-allow, deny, sandbox with and without `[network]`,
dependencies.

### Tests for User Story 5

- [X] T050 [P] [US5] Server tests in `mcpserver/servicetools_test.go`: a `[confirm]` service not granted is refused with the text a task tool gets; with `AskApproval` and a client that can show a form, the approval request is the one a call gets and a "no" launches nothing; a granted one starts
- [X] T051 [P] [US5] Engine tests in `internal/cli/service_test.go`: `[agent-allow(port="3000")]` refuses `port=4000` before `Admit`; a dependency runs to completion before the launch, and a failing dependency fails the start with nothing launched and no instance kept; the sandbox refusal text is the call's when the sandbox is unavailable
- [X] T052 [P] [US5] Sandbox tests in `internal/cli/service_sandbox_test.go` (run in `test-sandbox`): a service without `[network]` becomes ready on its own loopback while the test holds a listener on the same port of the host's loopback (FR-014: the address check runs where the service runs); from inside it a connection to a host loopback listener the test opens fails; a write outside the project fails; a second call running at the same time keeps its own sandbox; a service with `[network]` is reachable from the test on the host's loopback; stop ends every process of the namespace, a process that detached with `setsid` included; killing the server's stand-in process (the test's parent of bubblewrap) ends the service

### Implementation for User Story 5

- [X] T053 [US5] Fix what T050 to T052 show in `mcpserver/servicetools.go`, `internal/cli/service.go` or `internal/cli/run.go`
- [X] T054 [US5] Run T050 to T052 and make them pass

**Checkpoint**: a start is as authorized and confined as a call.

---

## Phase 8: User Story 6 - Concurrent and repeated calls behave predictably (Priority: P2)

**Goal**: single-flight, identity refusals, stop during start, start during stop, the limit,
and reloads.

**Independent Test**: concurrent starts, other arguments, a changed definition, a stop during a
start, a start during a stop, a reload.

### Tests for User Story 6

- [X] T055 [P] [US6] Registry tests in `mcpserver/services_test.go` with `-race`: 20 concurrent starts with one identity call the engine's launch once and all return the same id and outcome; a waiter on a start that fails gets the failure; other arguments, an earlier definition and `stopping` are refused with the texts of `contracts/mcp-tools.md` and leave the instance untouched; a stop during `starting` cancels the start, which fails with cause `stopped`; stop of `none`, `failed`, `exited` and `stopped` returns "nothing to stop" without an error; the 17th live instance across sessions is refused, and one more is admitted after a stop; a `Replace` that removes the task, or its `Service`, stops its instances with reason `reload` without waiting for them; a `Replace` that changes the definition leaves them running and status, logs and stop keep working
- [X] T056 [P] [US6] Integration case in `test/integration/service_mcp_test.go`: 20 parallel `dev__start` calls on one HTTP session start one server process

### Implementation for User Story 6

- [X] T057 [US6] Complete admission in `mcpserver/services.go` per research R10, the limit of 16, and the reload stops in `mcpserver/reload.go`
- [X] T058 [US6] Run T055 and T056 and make them pass

**Checkpoint**: no accidental second server, no reuse of an incompatible one.

---

## Phase 9: User Story 7 - Records say what happened to a service (Priority: P3)

**Goal**: audit events, service receipts, orphan detection.

**Independent Test**: start, observe and stop services each way, then `rune log`, the
receipts and `rune verify`; kill a server and start another.

### Tests for User Story 7

- [X] T059 [P] [US7] Audit tests in `internal/audit/record_test.go` and `internal/audit/read_test.go`: the `service` record writes and reads back with every field of `contracts/records.md`; older readers' filters ignore it where they ignore unknown types; `mcpserver/services_test.go`: a fake `ServiceAuditor` receives `ready`, `failed` (each cause), `exited` and `stopped` (each reason) with the start call's id and the session id; a plain `Auditor` without the method receives none and nothing fails; the start call's own end record has outcome `completed` with exit code 0 when ready, `failed` with the body's exit code when it exited before ready, `failed` without a code for a deadline or an address in use, and `cancelled` when the call was cancelled
- [X] T060 [P] [US7] `rune log` tests in `internal/cli/log_test.go`: events print under their start call as in `contracts/records.md`; an event whose start call is outside the listed range prints on its own line with the call id; `--json` carries the records
- [X] T061 [P] [US7] Receipt tests in `internal/receipt/receipt_test.go` and `internal/receipt/verify_test.go`: `StatusService` with `service.readyAt`, `end` and `reason` signs and verifies; `acceptance` returns `service`; reuse never matches it; `internal/cli/receipts_test.go`: a service run with `set receipts` writes one receipt when it ends, with status `service`, the exit code and the stop reason, and its dependencies write theirs as in a call
- [X] T062 [P] [US7] Orphan tests in `internal/cli/serviceorphans_test.go`: a record is written after an unsandboxed launch and removed at its end; at server start a record with a dead server PID and a live worker PID gives one warning with the command of `contracts/records.md` and is kept; one with both dead is removed silently; one with a live server PID is left alone; a sandboxed service writes no record; an unreadable or malformed record is reported once and skipped

### Implementation for User Story 7

- [X] T063 [US7] Add `TypeService` and its fields to `internal/audit/record.go`, the `ServiceAuditor` implementation to `internal/cli/audit.go`, the events from `mcpserver/services.go`, and their printing to `internal/cli/log.go`
- [X] T064 [US7] Add `StatusService` and `Service` to `internal/receipt/receipt.go`, the reason to `internal/receipt/verify.go`, and the deferred receipt of the service run to `internal/cli/receipts.go` and `internal/cli/service.go`
- [X] T065 [US7] Add `internal/cli/serviceorphans.go` and call its check from `rune mcp` and `rune serve` in `internal/cli/serve.go`
- [X] T066 [US7] Run T059 to T062 and make them pass

**Checkpoint**: the records tell what happened, and never claim health.

---

## Phase 10: Polish and cross-cutting concerns

- [X] T067 [P] Document `[service]` in `docs/runefile.md` (attribute table and a section with the issue's example), the grammar line in `docs/GRAMMAR.md`, `RUNE2024` with its cases in `docs/diagnostics.md`, `--service-lease` in `docs/cli.md` (1m to 24h, only with `--http`), the `service` status in `docs/how-to/receipts.md`
- [X] T068 Add a section "Service tasks" to `docs/mcp.md`: the four tool names and schemas, the states, the readiness rules and numbers, the lifecycle, session ownership and the lease, cleanup and its limits per OS (research R9), the audit records, the receipts, and the example `docs/examples/dev-server/` with a real result pasted from a run of the built binary; update "Processes end with their body" in the sandbox section and the audit section's tables
- [X] T069 Run `go test ./test/docs/...` in Docker; fix any example or link the harness rejects
- [X] T070 Run the whole suite, the race suite, the `internal/cli` sandbox tests in `test-sandbox`, and `golangci-lint run` (v2.14 image) in Docker; measure coverage of `mcpserver/service*.go`, `internal/cli/service*.go` and `internal/analyzer/service.go` (at least 90% of statements) and add tests for what is missing
- [X] T071 Run every scenario of `quickstart.md` and record the commands and results in the pull request description
- [X] T072 Check `git status --ignored` for fixtures under ignored paths, and `find . -user root` for files a container left, before committing

---

## Dependencies and execution order

- **Phase 1** (T001): first.
- **Phase 2** (T002 to T021): blocks every story. T012 to T015 need T002 to T006; T016 needs
  T007; T018 to T020 need T008 to T011; T017 before T020.
- **US1** (T022 to T030): needs Phase 2. The MVP.
- **US2** (T031 to T036), **US3** (T037 to T042): need US1; independent of each other.
- **US4** (T043 to T049): needs US1.
- **US5** (T050 to T054): needs US1; T052 needs the `test-sandbox` service.
- **US6** (T055 to T058): needs US1 and US4 (sessions).
- **US7** (T059 to T066): needs US1; T065 needs US2's cleanup paths.
- **Polish** (T067 to T072): after the stories.

## Parallel opportunities

- T002 to T011 are separate files: write them together.
- T015 and T016 beside T012 to T014.
- In US1, T022 to T025 together; then T026 and T028 (different packages) together.
- US2, US3 and US4 can proceed in parallel after US1, by different hands; each touches
  `mcpserver/services.go`, so merge them in order.
- T059 to T062 together.

```text
Example (Phase 2): write service_test.go in parser, ast and analyzer, the fmt and corpus
fixtures, the language tests, linebuffer_test.go, serviceworker_test.go, servicecheck_test.go
and the two serviceproc tests at once; then T012 to T020.
```

## Implementation strategy

1. Phases 1 and 2: the attribute with every static rule, the shared types, the worker job and
   the process-tree handles.
2. US1: start, reuse and stop of a real dev server through the binary. Stop and check: this is
   the MVP.
3. US2 and US3: failures and observation.
4. US4: sessions and every way they end.
5. US5 and US6: gates and concurrency.
6. US7: audit, receipts, orphans.
7. Polish: docs with a real result, the full gate set, coverage.

## As built

Where the implementation differs from the tasks above:

- T017: no `ServiceAdmission` type. `Admit` returns an error, and the server recognizes its
  own "already running" and "wait" errors (data-model.md). `ServiceRequest` gained
  `Instance`, the id the orphan record is named by. `ServiceProcess.Stop` and
  `ServiceAuditor.ServiceEvent` take no context: a stop and an event outlive any request.
- T008, T024: the job carries no `timeoutMs`; the engine enforces the startup deadline. The
  test HTTP server is the test binary run with `--service-test-server`, not a program under
  `testdata/servicehttp/`.
- T062, T065: on Linux a group that holds only zombies counts as gone, read from `/proc`: in
  a container without an init nothing reaps them, and the warning would never stop.
- `rune log` names the tool of a service tool's call (`dev__start`), since the four tools
  share one task.
