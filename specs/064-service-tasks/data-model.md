# Data Model: Long-Running Service Tasks

## ServiceSpec (internal/ast)

What `[service(...)]` declares.

| Field | Type | Rule |
|---|---|---|
| `Ready` | string | `http` URL, loopback host, no user information, no fragment |
| `Timeout` | `time.Duration` | 1 s to 10 m; 60 s when absent |

`(*Task).Service() *ServiceSpec` returns nil for a task without the attribute.

## ServiceInfo (mcpserver)

What the engine tells the server about a service task, on `TaskInfo.Service`. Nil for every
other task.

| Field | Type | Meaning |
|---|---|---|
| `Ready` | string | the readiness URL, shown in results |
| `Timeout` | `time.Duration` | the startup deadline, shown in the start tool's description |

## ServiceRequest (mcpserver, to the engine)

| Field | Type | Meaning |
|---|---|---|
| `Task` | string | the task's display name |
| `Instance` | string | the id the instance gets when the registry admits it; it names the orphan record |
| `Args`, `Lists` | as `CallLists` | the call's arguments |
| `Approve` | `[]string` | the `[confirm]` tasks an approval would cover; nil when none is needed |
| `Approver` | func | as for `CallApproved`; nil when `Approve` is nil |
| `Admit` | `func(ServiceIdentity) error` | the registry's answer, called once the arguments are bound and before anything runs |
| `Stdout`, `Stderr` | `io.Writer` | the instance's log buffers; the engine masks before them |

`Admit` returns nil to proceed, a refusal (other identity, stopping, limit reached), or one
of two errors the server recognizes when the engine returns it unchanged: "already running"
with the existing instance, or "wait" for a start of the same identity in progress. The
engine runs nothing after an error. (As built: an error type in place of the planned
`ServiceAdmission` value; the server keeps the instance it answered with.)

## ServiceIdentity

| Field | Type | Meaning |
|---|---|---|
| `Args` | `[]AuditArg` | the effective arguments, masked, defaults included, in declaration order |
| `Definition` | string | hex SHA-256 of the task's definition and executor |

Two identities are equal when both fields are equal.

## ServiceProcess (engine, to the server)

A launched worker. Every method is safe for concurrent use.

| Method | Meaning |
|---|---|
| `Ready() time.Duration` | how long the start took |
| `Check(ctx) CheckResult` | one readiness check: the HTTP status, or the error text |
| `Done() <-chan struct{}` | closed when the worker has ended |
| `Exit() *int` | the body's exit status after `Done`, when the OS gave one |
| `Stop(reason string) error` | R8; returns when every process has ended; the error says what could not be ended |

The engine finishes the receipt and removes the orphan record when the process ends,
with the reason `Stop` received, or `exited`.

## ServiceStartError

A start that launched and failed returns it, after every process ended.

| Field | Type | Meaning |
|---|---|---|
| `Cause` | string | `deadline`, `in-use`, `exited`, `cancelled`, `stopped`, `worker` |
| `ExitCode` | `*int` | for `exited` |
| `Detail` | string | the sentence for the agent, masked |

A refusal before launch is a plain error, as a call's is.

## Instance (mcpserver registry)

| Field | Meaning |
|---|---|
| `ID` | 16 random hex digits |
| `Session` | the owning session's key |
| `Task` | the task's display name |
| `Identity` | `ServiceIdentity` |
| `State` | see below |
| `Ready` | the readiness URL |
| `Started`, `ReadyAt`, `Ended`, `Checked` | UTC times; zero when not reached |
| `Exit` | `*int` |
| `Reason` | why it ended: a start cause, `exited`, or a stop reason |
| `Check` | the last check's status or error |
| `Stdout`, `Stderr` | `*LineBuffer`, 256 KiB each; nil once a lease expiry released them |
| `Call` | the audit id of the start call |
| `proc` | the `ServiceProcess`, nil before launch and after a refused start |
| `outcome` | closed when a start has its outcome, for waiters |

## States

```text
          launch                check passes
(none) ----------> starting -----------------> ready <------+
                     |  |                      |   ^        | check passes
       deadline,     |  | stop                 |   |        |
       exit, cancel  |  v                      |   +--- unhealthy
                     | stopping --> stopped    |  check fails  |
                     v                ^        |               |
                   failed             | stop   v               |
                                      +---- (ready, unhealthy) |
                   exited <---- body ended while ready or unhealthy
```

| State | Live | Entered when |
|---|---|---|
| `starting` | yes | the instance is reserved |
| `ready` | yes | a check passed while the body ran |
| `unhealthy` | yes | a status check failed after ready |
| `stopping` | yes | a stop began |
| `failed` | no | the start did not reach ready |
| `exited` | no | the body ended by itself after ready |
| `stopped` | no | a stop ended it |
| `none` | no | the session has no instance of the task (reported, not stored) |

A new start replaces an instance that is not live; its logs go with it.

## Stop reasons

`requested`, `session-ended`, `lease-expired`, `server-shutdown`, `reload`.

## Session (mcpserver registry)

| Field | Meaning |
|---|---|
| key | the `*mcp.ServerSession`, or one shared key for calls without a session |
| `HTTP` | the session has a session id |
| `LastRequest` | time of the latest request, set by the middleware |
| `Instances` | by task name, at most one each |
| lease timer | running while the session is HTTP and has a live instance |

## AuditServiceEvent (mcpserver) and the `service` record (internal/audit)

| Field | Meaning |
|---|---|
| `Time` | UTC |
| `Event` | `ready`, `failed`, `exited`, `stopped` |
| `Instance` | the instance id |
| `Task` | the task |
| `Call` | the id of the start call |
| `Session` | the session id as audit records give it |
| `Reason` | the start cause or the stop reason; empty for `ready` |
| `ExitCode` | when there is one |
| `ReadyMs` | for `ready` |

## Receipt additions (internal/receipt)

| Field | Meaning |
|---|---|
| `status: "service"` | the run was a service |
| `service.readyAt` | when it became ready; absent when it never did |
| `service.end` | `failed`, `exited`, `stopped` |
| `service.reason` | the cause or stop reason |

## Orphan record (`.rune/services/<instance>.json`)

| Field | Meaning |
|---|---|
| `task` | the task |
| `instance` | the instance id |
| `serverPid` | the server that started it |
| `pid` | the worker; on Unix also its process group |
| `started` | UTC |
