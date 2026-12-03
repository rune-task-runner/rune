# Research: Long-Running Service Tasks

Decisions for [spec.md](spec.md). Each has the decision, why, and what was rejected. Facts
about today's code were read from the tree at `50e8f9c`.

## What exists today

- A tool call runs `mcpAdapter.call` (`internal/cli/mcp.go`): bind the arguments, check the
  agent policy, check the sandbox, ask for approval, then `scheduler.Run` runs the task with
  its dependencies and hooks, and the call returns when the run ends.
- In mode `enforce` every body runs in a worker: this binary started as `rune
  --sandbox-worker` inside bubblewrap, with the job on fd 3 and the result on fd 4
  (`internal/cli/sandboxexec.go`). bubblewrap gets `--unshare-all --die-with-parent
  --new-session`, so a body has its own PID and network namespaces and dies with the server.
- Outside the sandbox a body runs in the server process: the built-in shell interprets it
  and starts programs as children. Nothing places them in a process group or job.
- Tool names: `toolName` maps `mod::task` to `mod__task` (`mcpserver/server.go`).
- The server keeps one `snapshot` per load and swaps it on reload (`mcpserver/reload.go`).
  Its middleware sees every request with its `*mcp.ServerSession`.
- go-sdk v1.6.1: `ServerSession.Wait()` returns when the session's connection closes (stdio
  end of input, HTTP `DELETE`, the server's close). A stdio session has no session id.
  `StreamableHTTPOptions.SessionTimeout` closes idle sessions; Rune does not set it.
- `mcpserver.LineBuffer` keeps the first and last lines of a stream within a byte limit.
- Receipts have six statuses; `rune verify` accepts only `passed` and treats any other known
  status as its own reason (`internal/receipt/verify.go`).
- The audit `Auditor` interface is public, with four methods.

## R1. The attribute

**Decision**: `[service(ready="URL")]` and `[service(ready="URL", timeout="DURATION")]`,
named string arguments only, like `[plan(...)]`. The AST gets `AttrService` and
`(*Task).Service() *ServiceSpec` with `Ready` (the URL as written) and `Timeout`
(`time.Duration`, 60 s when absent). `timeout` uses Go duration syntax (`90s`, `2m`), from
1 s to 10 m.

**Why**: the issue's syntax. Named arguments leave room for later checks without a
positional order.

**Rejected**: a positional URL (`[service("http://...")]`): a later TCP or log-line check
would need a second positional form.

## R2. One diagnostic code

**Decision**: `RUNE2024` (`CodeInvalidService`) for every wrong use: a missing or invalid
`ready`, a host that is not loopback, an unknown or repeated argument, a timeout out of
range, a second `[service]`, a combination FR-003 lists, and a tool name clash. Each case has
its own message and points at the attribute, the argument or the value. A clash points at
the `[service]` attribute and names the other task.

**Why**: one code per attribute is the convention (`RUNE2019`, `RUNE2021`, `RUNE2023`).

## R3. Tool names and clashes

**Decision**: the four names are `toolName(task) + "__start"`, `"__status"`, `"__logs"`,
`"__stop"`. The analyzer compares them with the tool name of every task and with the names
of every other service task, on every platform and whatever `[private]` says, and reports a
clash as `RUNE2024`. The server still defends itself for embedders: `Replace` registers a
service tool only when no task tool has its name.

**Why**: the issue asks for a collision-checked namespace. A module `dev` with a task
`start` is already `dev__start`. MCP tool names are limited to `[A-Za-z0-9_.-]`, and several
clients accept only `[A-Za-z0-9_-]{1,64}`, so a separator no task name can hold, such as
`.`, would break those clients. Checking on every platform keeps a Runefile valid
everywhere or nowhere.

**Rejected**: one generic set of four tools taking a task name: the start tool could not
have the task's typed input schema, and an agent would address a service by a name it
guessed.

## R4. Who owns what

**Decision**: the public `mcpserver` package owns the lifecycle: sessions, the registry of
instances, identity and single-flight, states, leases, the log buffers, the four tools, their
schemas and text, and the audit events. The engine owns everything that runs: binding,
policies, approvals, the sandbox, dependencies, the launch, readiness, stop, receipts and
orphan records. They meet at a new optional interface:

```go
type ServiceEngine interface {
    StartService(ctx context.Context, req ServiceRequest) (ServiceProcess, error)
}
```

`TaskInfo` gains `Service *ServiceInfo` (ready URL, timeout). See
[data-model.md](data-model.md) and [contracts/mcp-tools.md](contracts/mcp-tools.md).

**Why**: sessions and reloads are the server's. Instances must outlive the engine of the
load that started them, and the server already outlives every load. An embedder gets the
session rules for free, as it gets the bounds of problems (spec 063).

**Rejected**: the registry in `internal/cli`: it would need its own view of sessions, and
the server would have to expose every request to it.

## R5. Every service runs in a worker

**Decision**: a service always runs in a worker process, in the sandbox or not. In the
sandbox it is the worker bubblewrap starts today. With `--sandbox off` the server starts the
same binary, `rune --sandbox-worker`, directly, in a process group of its own on Unix and in
a job object on Windows. The job carries a new kind, `service`, with the readiness URL and
the deadline.

**Why**: one process tree to own. The built-in shell runs in the server outside the
sandbox, so its children have no common handle; a worker gives them one. The worker also
gives one place for the readiness check (R6).

**Rejected**: running an unsandboxed service in the server: stop could not reach the
grandchildren, and a crash of the shell would take the server down.

## R6. The readiness check runs in the worker

**Decision**: the worker checks readiness from where the body runs, and reports on its result
pipe. Before it starts the body it dials the URL's host and port once (1 s): a connection
means the address is in use, and it reports `in-use` and runs nothing. Then it starts the body
and makes a check every 500 ms, each limited to 2 s, until one passes, the body ends, the
deadline passes or the server says stop. A check is an HTTP GET with `Proxy: nil`, keep-alives
off and `CheckRedirect` returning `http.ErrUseLastResponse`. It reads at most 4 KiB of the
answer. A status from 200 to 399 passes. A check counts only while the body is still running.

**Why**: a service without `[network]` has a network namespace of its own, and its loopback
is reachable only from inside it. The worker is inside, so the check needs no route into the
sandbox and gives the service nothing. For a `[network]` service, or one outside the sandbox,
the worker is on the host's network and the same code reaches the host's loopback. The
address check runs where the readiness check runs, so a service in its own namespace is not
refused because of the host (FR-014).

**Rejected**: checking from the server and entering the namespace with `setns`: it needs a
thread locked to the namespace, and fails where user namespaces are restricted. Giving the
service a route to the host for the check: it would open the network the sandbox closes.

**Note**: a body runs in the worker's sandbox and can write to the worker's pipes through
`/proc`. A body could forge "ready". It could equally answer its own health URL, so it gains
nothing: readiness is what the service says about itself. The server reads the pipe with a
bound and a strict decoder, as it reads a result today.

## R7. The worker protocol

**Decision**: the job pipe stays open as the server's control channel; the result pipe
carries events.

| Direction | Message | Meaning |
|---|---|---|
| server to worker | the job, one JSON object | as today, with `service: {ready, namespace}`; the engine, not the worker, enforces the startup deadline (as built) |
| server to worker | `check\n` | make one readiness check now |
| server to worker | `stop\n` | end the body gracefully |
| worker to server | `started\n` | as today |
| worker to server | `{"event":"in-use"}` | the address answered before launch |
| worker to server | `{"event":"ready","ms":N}` | a check passed while the body ran |
| worker to server | `{"event":"check","status":N}` or `{"event":"check","error":"..."}` | the answer to `check` |
| worker to server | the result object | the body ended, as today |

Each event is one JSON line of at most 1 KiB. The server stops reading at the first line it
cannot decode and treats the worker as ended without a result.

**Why**: the two pipes exist; a line protocol on them needs no new descriptor.

## R8. Stop and cleanup

**Decision**: stop sends `stop\n`; the worker sends SIGTERM to every process of the body:
`kill(-1, SIGTERM)` inside the sandbox's PID namespace, which spares the namespace's init and
the worker, and `kill(0, SIGTERM)` to its own process group outside it, with SIGTERM ignored
by the worker itself. The server waits up to 10 s for the worker to end, then kills: the
bubblewrap process in the sandbox (its namespace's init dies with it and the kernel ends
every process in the namespace), `kill(-pgid, SIGKILL)` on Unix outside it, and
`TerminateJobObject` on Windows. On Windows there is no graceful step. When the body ends on
its own, the server kills what is left of the group or job the same way.

**Why**: SIGTERM is what dev servers handle. A PID namespace, a process group and a job
object are the process-tree handles each case has.

**Rejected**: sending SIGTERM to the bubblewrap process: bubblewrap does not forward it.
`GenerateConsoleCtrlEvent` on Windows: it needs a console the server started by an MCP
client usually does not have.

## R9. Cleanup limits per OS

| Where | Owned tree | Ends with the server, also when killed | Escapes |
|---|---|---|---|
| Linux, sandbox | the PID namespace | yes (`--die-with-parent`) | nothing |
| Linux, macOS, sandbox off | the process group | not always, see R16: a worker that outlives the server asks the group to end; on Linux it is killed with the server | a process that starts a new session or group |
| Windows, sandbox off | the job object (`KILL_ON_JOB_CLOSE`) | yes, the job closes with the server | a process created with breakaway allowed |

The job object is assigned before the job is written to the worker, and the worker starts
nothing before it reads the job, so no child is created outside the job. On Linux outside
the sandbox the worker also gets `Pdeathsig: SIGKILL`; its children do not.

## R10. Identity and single-flight

**Decision**: an instance's identity is the session, the task, the effective arguments
(masked, defaults included) and the task's definition digest (`definitionDigest`, as receipts
use). The engine calls `req.Admit(identity)` once the arguments are bound and before anything
runs; the server's registry answers under its lock:

| The session's instance of the task | Same identity | Other identity |
|---|---|---|
| none, `failed`, `exited`, `stopped` | reserve a new instance and proceed | same |
| `starting` | wait for its outcome and return it | refuse: other arguments or definition |
| `ready`, `unhealthy` | return it, "already running" | refuse, say to stop it first |
| `stopping` | refuse: stopping | refuse: stopping |

A wait returns the same instance id and outcome. The limit of 16 live instances per server is
checked when reserving.

**Why**: FR-019 and FR-020. `Admit` lets the engine bind with its own rules and the server
decide with its own state, without a second binding.

## R11. A start's contexts

**Decision**: the worker is started with a context that the call does not cancel
(`context.WithoutCancel`), owned by the instance. The start waits for readiness on a context
that ends when the call is cancelled or when a stop arrives for the starting instance.
When that context ends before ready, the engine stops the worker as in R8 and returns the
cause. A ready worker is left running.

**Why**: FR-017 and FR-018. The end of a request must not kill a ready service.

## R12. Dependencies through the scheduler

**Decision**: a start runs `scheduler.Run` on the service task as a call does. The engine's
body runner, on reaching the service task's own body, launches the worker and waits for
readiness instead of waiting for the body to end. It returns nil on ready and an error on a
failed start. The analyzer has rejected hooks on a service task, so nothing runs after it.
Dependencies, their receipts, their sandboxes, `[problems]` on them, the agent policy and
approvals all take the path a call takes.

**Why**: reuse. A separate dependency runner would drift from the scheduler.

## R13. Session ownership and its end

**Decision**: the registry keys sessions by the `*mcp.ServerSession` of the request. When a
session gets its first instance, the server starts one goroutine that waits on
`ss.Wait()`; when it returns, every instance of the session stops with reason
`session-ended`. A request without a session (a direct `Engine` caller in tests) gets one
shared key of its own.

**Why**: the session object cannot be presented by a client, unlike a session id. `Wait`
returns for stdio end of input and for HTTP `DELETE`, and does not return when one request
ends or an event stream drops.

## R14. The lease

**Decision**: the middleware records the time of every request of a session. A session that
has a live instance and a session id (HTTP) has a timer; when no request came for the lease,
its instances stop with reason `lease-expired`, their log buffers are released, and the
session stays open. When a session ends, the registry drops everything it held for it. `rune serve
--service-lease DURATION` sets it, from 1 minute to 24 hours; the default is 30 minutes.
`Options.ServiceLease` carries it; zero means the default.

**Why**: FR-032 and FR-029. An HTTP session a client abandons without `DELETE` never ends
(Rune sets no SDK timeout), so without the release each would keep 512 KiB per task. Rune's
own lease stops services without closing a session, so a client that
returns later keeps its session and only restarts its service.

**Rejected**: the SDK's `SessionTimeout`: it would close every idle HTTP session, a change
for Runefiles without services.

## R15. Server shutdown and reload

**Decision**: `ServeStdio` and `ServeHTTP` stop every instance before they return, in
parallel, each within the grace period; the stop function of `StartHTTP` does the same
before it closes the listener. Reason: `server-shutdown`, except a stdio session whose input
closed, which is `session-ended`. `Replace` stops, without waiting, every instance whose task
the new load no longer offers as a service; reason `reload`. A changed definition leaves
instances alone (R10).

## R16. Orphan records

**Decision**: for a worker outside the sandbox, the engine writes
`.rune/services/<instance>.json` beside the Runefile after launch: task, instance, server
PID, worker PID (the group id on Unix), and the start time. It removes the record when the
instance ends. When `rune mcp` or `rune serve` starts, it reads the directory: a record whose
server PID is not running and whose worker PID is running gives one warning on stderr with
the task, the process id and the command that ends it (`kill -TERM -PGID`, `taskkill /T /F /PID
PID`); a record whose two processes are gone is removed. Rune never ends a recorded process.

**Why**: FR-037. A recorded PID may belong to another program after a crash, so only the
operator should act. `.rune` is already Rune's directory in the project, and the sandbox
keeps tasks from changing it.

## R17. Logs

**Decision**: the server gives the engine two writers per instance, `LineBuffer`s of 256 KiB
each with no head, and the engine puts its mask writer in front of each. `LineBuffer` gains
`Last(n int) (string, StreamReport)`: the last n lines of what it holds. The logs tool returns
`Last(lines)` of each stream, cut to the output limit. A line longer than the buffer is held
as its last part, and the report says it was cut.

**Why**: a fixed bound per instance (FR-026). 16 instances hold at most 8 MiB. Masking at the
writer is how a call's output is masked today.

## R18. Status checks

**Decision**: status of a `ready` or `unhealthy` instance sends `check` and waits at most 2 s
for the answer. A passing answer gives `ready`, anything else `unhealthy` with the status or
the error. The instance's watcher goroutine marks `exited` as soon as the worker reports the
body's end, so an exit is visible without a status call.

## R19. Audit

**Decision**: a new optional interface `ServiceAuditor` with
`ServiceEvent(AuditServiceEvent)`, so the public `Auditor` keeps its four methods. (As
built, without a context: an event comes from the registry, not from a request.) The
CLI's auditor implements it, and `internal/audit` gains the record type `service` with the
event (`ready`, `failed`, `exited`, `stopped`), the reason, the instance id, the task, the id
of the start call, the session id, the exit code when there is one, and the time. `rune log`
prints each event under the call that started it, and `--json` gives the records.

**Why**: FR-041. The four tool calls are recorded as any call already is.

## R20. Receipts

**Decision**: a new status `service`, and a `service` object in the receipt:
`{readyAt, end, reason}`, `end` one of `failed`, `exited`, `stopped`. The receipt is written
once, when the instance ends. `rune verify` gives `service` as its own reason, so it is never
evidence; reuse never matches it. A receipt is not written for a server that was killed.

**Why**: FR-042. A new status is how the format already says "not evidence".

## R21. The tools' results

**Decision**: start, status and stop share one structured shape, the service state (see
[contracts/mcp-tools.md](contracts/mcp-tools.md)); logs has its own. Each tool advertises its
own output schema. `isError` is true for a failed or refused start and for a stop that could
not end every process, and false for status and logs.

## R22. Hints

**Decision**: start carries the task's `destructiveHint` and `openWorldHint` and never
`readOnlyHint`. Status and logs: `readOnlyHint: true`. Stop: `destructiveHint: false`,
`idempotentHint: true`.

## R23. Combinations the analyzer rejects

| With | Why |
|---|---|
| `[cache]`, `[reuse]` | a service is never skipped |
| `[plan]`, `[applies]` | they bind one finished run |
| `[context]` | it runs once and returns text |
| `[agent-output]`, `[agent-summary]`, `[problems]` | they shape a finished result; logs replace them |
| an `agent` body | it ends when the agent answers |
| `&&` and `||` hooks of the service task | nothing can follow a run that does not end |
| a service task as a dependency or hook | the one-shot scheduler would wait forever |
| a service task depending on a service task | out of scope |

`[confirm]`, `[network]`, `[readonly]`, `[agent-allow]`, `[env]`, OS attributes,
`[working-directory]`, `[no-cd]`, `[parallel]` and the interpreters are allowed.

## R24. The command line

**Decision**: nothing changes. `rune dev` runs the body in the foreground. `rune --list` and
`rune export` describe the task as a task.

## R25. Testing

**Decision**: `mcpserver` tests use a fake `ServiceEngine` and a fake clock: states,
single-flight, sessions, leases, reload, shutdown, logs bounds, schemas. `internal/cli` tests
use the test binary as the worker, as the sandbox tests do, with real HTTP servers in the
body (a small Go program or `python3 -m http.server` where present): readiness, each start
failure, stop of a tree, orphan records. The sandbox cases run in the `test-sandbox` service.
`test/integration` drives the real binary over stdio and HTTP. Windows job objects are covered
by the Windows CI job.
