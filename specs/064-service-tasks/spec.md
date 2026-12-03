# Feature Specification: Long-Running Service Tasks

**Feature Branch**: `064-service-tasks`

**Created**: 2026-12-02

**Status**: Draft

**Input**: GitHub issue [#58](https://github.com/rune-task-runner/rune/issues/58) (backlog
SMART-2): "Manage long-running service tasks with start, status, logs and stop tools". Builds
on the output limit (#40, spec 042), structured results (#42, spec 044), destructive approval
(#47, spec 049), agent value policy (#48, spec 050), the audit log (#50, spec 052), the
sandbox (#51, spec 053) and receipts (#56, spec 060).

## Overview

An agent that calls a task which starts a dev server gets no result: the call waits for a
process that is meant never to end, until the client gives up. When the call ends, the
server is gone with it, and so are its logs. Today the sandbox even ends every process a
body starts when the body ends, so a task cannot leave a service running for later calls.

This feature adds one task attribute that marks a task as a service and names how to tell
that it is ready:

```rune
# Start the web app for development.
[service(ready="http://localhost:3000/health")]
[network]
dev:
    npm run dev
```

Over MCP the task `dev` is no longer one tool. It is four:

| Tool | What it does |
|---|---|
| `dev__start` | Starts the service and returns when it is ready, or when it failed to become ready |
| `dev__status` | Says whether the service is starting, ready, unhealthy, exited, failed or stopped, and since when |
| `dev__logs` | Returns the last lines of the service's output, masked and bounded |
| `dev__stop` | Stops the service and every process it started |

The service belongs to the client session that started it. Another session cannot see it,
read its logs or stop it. When the session ends, its services stop.

| Question | Today | After |
|---|---|---|
| Does a call that starts a server return? | No, it waits until the client times out | Yes, when the server answers its readiness check |
| Does the server keep running after the call? | No, or out of Rune's control | Yes, supervised until it is stopped or its session ends |
| Can the agent read the server's output later? | No | Yes, the last lines, masked and bounded |
| Is a running process proof of a working server? | Not applicable | No. Only a passing readiness check is |
| Can another client stop or read my server? | Not applicable | No. Each session sees only its own services |
| What stops a forgotten server? | Nothing | Stop, the end of its session, an idle session's lease, or the server's shutdown |
| Does the sandbox still apply? | Yes | Yes. A service keeps the network and filesystem rules of its task |
| Does the command line change? | Not applicable | No. `rune dev` runs in the foreground as before |

### Out of scope

- Readiness checks other than an HTTP request to a loopback address: a TCP connect, a line of
  output, a command, HTTPS.
- Sharing a service between sessions, or handing it to another session.
- Several instances of one service task in one session, for example on two ports.
- Restarting a service on its own after it exits.
- A readiness address built from a task parameter.
- A service that depends on another service.
- Seeing or stopping an agent's services from the command line.
- Limits on CPU, memory or disk.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - Start a dev server and keep using it (Priority: P1)

A maintainer marks the `dev` task with `[service(ready=...)]`. An agent calls `dev__start`.
The call returns once the server answers its health URL, and says that the service is ready,
with its instance id and how long it took. The agent then runs other tasks, edits files and
reads the server's logs over many calls, and the server keeps running between them.

**Why this priority**: It is the problem of the issue: today the call never returns, or the
server dies with it.

**Independent Test**: A project whose `dev` task starts a small HTTP server that answers
`/health` after a short delay; call `dev__start` over stdio and over HTTP, check the result
says ready only after the delay, then make ten more calls and check the server answers each
time.

**Acceptance Scenarios**:

1. **Given** a `[service]` task whose server answers its health URL after 2 seconds, **When**
   an agent calls its start tool, **Then** the call returns after the server first answers,
   not before, and the result says the service is ready, with an instance id and the time it
   took.
2. **Given** the service is ready, **When** the start call has returned and the agent makes
   other calls for several minutes, **Then** the server keeps running and keeps answering.
3. **Given** the service is ready, **When** the agent calls the start tool again with the same
   arguments, **Then** no second server is launched, and the result says the service was
   already running and gives the same instance id.
4. **Given** the server is running, **When** the agent calls the stop tool, **Then** the call
   returns after the server and every process it started have ended, and a following status
   call says stopped.
5. **Given** the same Runefile, **When** a person runs `rune dev` on the command line,
   **Then** it runs in the foreground as it does today.
6. **Given** a client lists the tools, **When** the Runefile has the service task `dev`,
   **Then** the list has `dev__start`, `dev__status`, `dev__logs` and `dev__stop`, and no tool
   named `dev`.

---

### User Story 2 - A start that fails says why and leaves nothing behind (Priority: P1)

A service can fail to start in four ways: it never answers in time, its port is already
taken by another process, it exits before it is ready, or the agent cancels the call. Each
gives a failure that names the cause and the last lines of the service's output, and none
leaves a process running.

**Why this priority**: The issue makes "a process that exists but never becomes ready is not
a successful start" a hard rule, and a failed start that leaves a server half running is
worse than no feature.

**Independent Test**: Four tasks: one whose server never answers, one whose port is taken
before it starts, one that exits with status 1 after printing an error, and one that the
test cancels while it starts. Check each failure's cause and output lines, and check that no
process of the task remains.

**Acceptance Scenarios**:

1. **Given** a service that never answers its health URL, **When** the startup deadline
   passes, **Then** the start fails with a message naming the deadline and the URL, carries
   the last lines of the service's output, and every process of the service has ended.
2. **Given** another process already answers at the health URL's address, **When** an agent
   calls the start tool, **Then** the start fails, says the address is already in use, and
   launches nothing.
3. **Given** a service that exits with status 1 before it is ready, **When** an agent calls
   the start tool, **Then** the start fails at once, not at the deadline, with the exit status
   and the last lines of output.
4. **Given** a start in progress, **When** the client cancels the call, **Then** the launch is
   stopped, every process of the service has ended, and status says failed and cancelled.
5. **Given** any of the failures above, **When** the agent calls the start tool again, **Then**
   a new instance is launched with a new instance id.
6. **Given** a start that failed, **When** the agent calls the status tool, **Then** it says
   failed, with the cause and the time.

---

### User Story 3 - See the state and logs of a running service (Priority: P1)

The agent calls the status tool to learn whether the server still works, and the logs tool
to read its last lines after a change. A server that crashed or stopped answering is never
reported as ready. The logs never carry a secret and never exceed their bounds.

**Why this priority**: A service the agent cannot observe is a service it cannot use.
Reporting a dead server as ready would mislead the agent.

**Independent Test**: A ready service that the test then kills, and one whose health URL
starts returning 500; check status after each. A service that prints a secret, a flood of
lines, and one enormous line; check the logs results.

**Acceptance Scenarios**:

1. **Given** a ready service, **When** the agent calls status, **Then** the result says ready,
   with the time it started, the time it became ready, and the time of the check.
2. **Given** a ready service whose process then exits with status 3, **When** the agent calls
   status, **Then** the result says exited, with status 3 and the time it exited.
3. **Given** a ready service whose health URL then answers 500, **When** the agent calls
   status, **Then** the result says unhealthy, with the status code the check got; when the
   URL answers again, status says ready.
4. **Given** a service that wrote 5,000 lines, **When** the agent calls logs with
   `lines=50`, **Then** it gets the last 50 lines of each stream, and the result says how many
   earlier lines are not shown.
5. **Given** a service that wrote one line of 100 MB, **When** the agent calls logs, **Then**
   the result stays within its fixed bounds and says the line was cut.
6. **Given** a service that printed a secret from its environment, **When** the agent calls
   logs or reads a failed start, **Then** the secret is masked.
7. **Given** a service that exited or was stopped, **When** the agent calls logs, **Then** it
   gets the last lines the service wrote, until the next start of that task in the session.

---

### User Story 4 - A service ends with its session and stays inside it (Priority: P1)

A service belongs to the session that started it. Another client on the same server cannot
see it, read its logs or stop it, even by calling the tools of the same task. When the
owning session ends, by closing stdio, by terminating the HTTP session, by staying idle past
its lease, or by the server shutting down, every process of its services ends. A short
network drop or the end of one HTTP request does not end a session.

**Why this priority**: Without ownership one agent could read another's logs or stop its
server through a guessed task name, and without cleanup a forgotten server runs forever.

**Independent Test**: Two HTTP sessions on one server; session A starts `dev`, session B
calls status, logs and stop of `dev`. Then end session A each way and count the remaining
processes.

**Acceptance Scenarios**:

1. **Given** session A started `dev`, **When** session B calls `dev__status`, **Then** B is
   told it has no instance of `dev`, and nothing of A's instance is revealed.
2. **Given** session A started `dev`, **When** session B calls `dev__stop` or `dev__logs`,
   **Then** A's service is untouched, and B gets no output of it.
3. **Given** session B calls `dev__start` while A's `dev` runs on port 3000 with
   `[network]`, **When** the start checks the address, **Then** B's start fails because the
   address is in use, and A's service is untouched.
4. **Given** a stdio server with a ready service, **When** the client closes stdin, **Then**
   the service and every process it started have ended before the server exits.
5. **Given** an HTTP session with a ready service, **When** the client terminates the session,
   **Then** the service stops.
6. **Given** an HTTP session with a ready service, **When** the session makes no request for
   longer than its lease, **Then** the service stops, and the audit log says the lease
   expired.
7. **Given** an HTTP session with a ready service, **When** one request ends, or the client's
   event stream drops and reconnects, **Then** the service keeps running.
8. **Given** a server with ready services in several sessions, **When** the server shuts down,
   **Then** every service stops before the server exits, within a bounded time.
9. **Given** an `(agent)` task whose agent started a service through the endpoint Rune opened
   for it, **When** the agent task ends, **Then** the service stops.

---

### User Story 5 - Starting a service follows the same rules as calling the task (Priority: P2)

A service task keeps everything that decides whether an agent may run it: the operator's
`--allow` and `--deny`, `[confirm]` grants and approvals, `[agent-allow]` values, parameter
types, and the sandbox. Its body runs in the sandbox with its own task's network and
filesystem rules, and a readiness check does not give the service any network it did not
have.

**Why this priority**: A service that bypassed a policy would make the feature a hole in the
security model of the agent surface.

**Independent Test**: A `[confirm]` service task, one with `[agent-allow]`, one hidden with
`--deny`, one without `[network]`, and one with it; call each start tool and check refusals,
approvals and what the service can reach.

**Acceptance Scenarios**:

1. **Given** a `[confirm]` service task that the operator did not grant, **When** an agent
   calls its start tool, **Then** the start is refused, or put to the person at the client,
   exactly as a call of a `[confirm]` task is.
2. **Given** a service task with `[agent-allow(port="3000")]`, **When** an agent calls start
   with `port=4000`, **Then** the start is refused before anything runs.
3. **Given** `--deny dev`, **When** a client lists tools, **Then** none of the four tools of
   `dev` is listed, and a call to any of them fails as a call to an unknown tool does.
4. **Given** a service without `[network]`, **When** it starts in the sandbox, **Then** its
   readiness check reaches it on its own loopback address, it still cannot reach the network
   or the host's loopback services, and no other call's sandbox changes.
5. **Given** a service with `[network]`, **When** it is ready, **Then** a browser or a
   `[network]` task can reach it at its address on the host.
6. **Given** a service in the sandbox, **When** it writes outside the project, **Then** the
   write fails as it does for any task.
7. **Given** a service task with dependencies, **When** an agent calls start, **Then** the
   dependencies run to completion first, each in its own sandbox, and a failed dependency
   fails the start without launching the service.

---

### User Story 6 - Concurrent and repeated calls behave predictably (Priority: P2)

An agent, or two of its parallel tool calls, may start the same service twice at once, start
it with other arguments while it runs, or stop it while it starts. Each case has one
documented outcome, and no case launches two servers by accident or hands back a server that
was started with other arguments.

**Why this priority**: Agents issue parallel tool calls. An accidental second server fights
the first for its port and its files.

**Independent Test**: Twenty concurrent start calls with the same arguments; a start with
other arguments while one runs; a stop during a start; a start during a stop. Count launches
and check each result.

**Acceptance Scenarios**:

1. **Given** no instance of `dev`, **When** twenty start calls with the same arguments arrive
   at once in one session, **Then** exactly one service is launched, and every call returns the
   outcome of that one launch with its instance id.
2. **Given** `dev` runs with `port=3000`, **When** the session calls start with `port=4000`,
   **Then** the start is refused, names the running instance's arguments, and says to stop it
   first; the running instance is untouched.
3. **Given** `dev` runs and the Runefile changed the task's definition since it started,
   **When** the session calls start, **Then** the start is refused, says the running instance
   was started from an earlier definition, and says to stop it first.
4. **Given** a start in progress, **When** the same session calls stop, **Then** the launch is
   stopped and the start returns a failure that says it was stopped before it was ready.
5. **Given** a stop in progress, **When** the same session calls start, **Then** the start is
   refused and says the service is stopping.
6. **Given** a stopped, exited or failed instance, or none, **When** the session calls stop,
   **Then** the call succeeds and says there was nothing to stop.

---

### User Story 7 - Records say what happened to a service (Priority: P3)

An operator reads `rune log` and the receipts after a session. The audit log shows when each
service was started, became ready, failed, exited by itself, or was stopped and why. A
receipt of a service run records whether it became ready and how it ended, and never claims
that the task passed. After a server crash, the next server start of the project reports any
service process that may have survived.

**Why this priority**: The audit trail of spec 052 and the receipts of spec 060 must not
misrepresent a service: "it started once" is not "it works".

**Independent Test**: Start, observe and stop services in each way, then read `rune log` and
the receipts. Kill a server with services running, start it again and read its warning.

**Acceptance Scenarios**:

1. **Given** a service that became ready and was stopped, **When** the operator reads
   `rune log`, **Then** there are distinct records for the start call, the service becoming
   ready, and its stop with the reason (requested, session ended, lease expired, server
   shutdown, task removed by a reload).
2. **Given** a service that exited by itself, **When** the operator reads `rune log`, **Then**
   a record says it exited, with its status and time.
3. **Given** a project with `set receipts`, **When** a service run ends, **Then** its receipt
   says it was a service, whether and when it became ready, and how it ended, and
   `rune verify` does not count it as evidence that the task passes.
4. **Given** a server that was killed with an unsandboxed service still running, **When** a
   server for the same project starts, **Then** it warns that a service of the earlier server
   may still be running, with the task and process ids, and the operator can stop it.
5. **Given** a server that was killed with a sandboxed service running, **When** it is killed,
   **Then** the service's processes end with it.

---

### Edge Cases

- **The port is taken after the check.** Another process binds the address between the
  check and the launch, and the service exits with "address in use". The start fails at once,
  as a service that exited before it was ready, with that output.
- **The service picks another port.** A dev server that finds its port taken and moves to the
  next one never answers at the health URL. The start fails at the deadline; the address check
  before launch makes this rare.
- **A redirect.** A health URL that answers with a redirect counts as an answer. Rune never
  follows the redirect, so it never sends a request anywhere but the address the author wrote.
- **A slow or hanging health endpoint.** Each check gives up after a fixed time; the next
  check is made after a fixed interval, until the startup deadline.
- **A proxy in the environment.** The readiness check never goes through a proxy named in the
  environment.
- **A process that daemonizes.** A process that detaches into a new session or group leaves
  Rune's reach outside the sandbox. In the sandbox it stays in the service's sandbox and ends
  with it. The documentation states the limit.
- **The service ignores the graceful signal.** Rune ends it, and everything it started, after
  a fixed grace period.
- **The service exits with status 0 while ready.** It is exited, not stopped: only a stop or
  the end of its session makes a service stopped.
- **A reload removes the task, or removes its `[service]`.** Its running instances are
  stopped, since no tool could control them any more, and the stop record says why.
- **A reload changes the task.** Running instances keep the definition they started with.
  Status, logs and stop keep working. A new start is refused until the old instance is stopped.
- **Tool name clashes.** A module `dev` with a task `start` is already the tool `dev__start`.
  A service tool name equal to another tool name is a Runefile error, reported before any task
  runs, naming both tasks.
- **Too many services.** A start beyond the fixed number of live services per server is
  refused and says how many are running.
- **A service task as a dependency or hook.** A one-shot task that depends on a service, or
  runs it as a hook, would never finish. It is a Runefile error.
- **The sandbox is unavailable.** A start is refused with the same reason and remedy as any
  call, and nothing runs.
- **The client never reads the result.** The start call's own deadline and cancellation apply;
  a service that became ready stays running and is owned by the session.
- **The start call ends after the service is ready.** The service keeps running: the end of
  the request is not the end of the service.
- **A secret in the readiness URL.** The URL is part of the Runefile, never a secret, and is
  shown in results and records as written.
- **Output after the service exits.** The logs keep what was written until the process
  ended, and nothing after.
- **A body that is not a long-running process.** A body that starts a server in the
  background and exits at once is a service that exited before it was ready.

## Requirements *(mandatory)*

### Functional Requirements

**The attribute**

- **FR-001**: A task MUST be able to declare `[service(ready="URL")]`, optionally with
  `timeout="DURATION"`, the startup deadline.
- **FR-002**: `ready` MUST be an `http` URL whose host is a loopback name or address
  (`localhost`, an address in `127.0.0.0/8`, or `[::1]`), with no user information and no
  fragment. `timeout` MUST be a duration from 1 second to 10 minutes; without it the
  deadline is 60 seconds.
- **FR-003**: A missing `ready`, an invalid URL, a host that is not loopback, an unknown or
  repeated argument, a timeout out of range, a second `[service]` on one task, and
  `[service]` combined with an attribute or form it cannot work with MUST each be a Runefile
  error with its own diagnostic code, pointing at the attribute or the value, reported before
  any task runs. The forms are: `[cache]`, `[reuse]`, `[plan]`, `[applies]`, `[context]`,
  `[agent-output]`, `[agent-summary]`, `[problems]`, an `agent` body, `&&` or `||` hooks of
  the service task, a service task named as a dependency or hook of another task, and a
  service task that depends on a service task.
- **FR-004**: The four tool names of a service task MUST be its tool name followed by
  `__start`, `__status`, `__logs` and `__stop`. A name equal to the tool name of another
  task, or to a tool name of another service task, MUST be a Runefile error naming both tasks.
- **FR-005**: The attribute MUST be accepted by `rune fmt` in canonical form, known to the
  language server (completion and hover), and documented in the grammar.
- **FR-006**: On the command line the attribute MUST change nothing: `rune dev` runs the body
  in the foreground until it exits or is interrupted, as today.

**The tools**

- **FR-007**: Over MCP a service task MUST be offered as its four tools and not as a tool of
  its own name. The tools MUST exist exactly when the task would be exposed as a tool:
  public, available on the host OS, and not hidden by `--allow` or `--deny`, which name the
  task.
- **FR-008**: The start tool's input schema MUST be the task's input schema, with its types,
  defaults and agent values. Its hints MUST be the task's destructive and open-world hints;
  it MUST NOT claim to be read-only.
- **FR-009**: The status and stop tools MUST take no argument. The logs tool MUST take one
  optional argument, the number of lines, from 1 to 1,000, 100 by default.
- **FR-010**: The status and logs tools MUST be advertised as read-only. The stop tool MUST be
  advertised as not destructive and idempotent.
- **FR-011**: Each tool MUST declare an output schema, and its result MUST carry structured
  content that validates against it and text that says the same. A refused start, like a
  refused call of a task, carries text only. The documentation MUST state the four schemas.

**Lifecycle**

- **FR-012**: A start MUST apply everything a call of the task applies before anything runs:
  argument validation, agent values, `[confirm]` grants and approvals, and the sandbox's
  availability. A refused start MUST launch nothing.
- **FR-013**: A start MUST run the task's dependencies to completion first, as a call does,
  and MUST fail without launching the service when one fails.
- **FR-014**: Before launching, a start MUST check the readiness address, and MUST fail
  without launching when something already answers there. This check MUST be made where the
  readiness check will be made, so a service in a network of its own is not refused because
  of the host.
- **FR-015**: A start MUST return success only after a readiness check passed while the
  service's process was running. A check passes when the URL answers an HTTP GET with a status
  from 200 to 399. Redirects MUST NOT be followed, and a proxy MUST NOT be used.
- **FR-016**: Checks MUST be made at a fixed interval, each with a fixed time limit, until one
  passes, the service exits, the deadline passes, or the start is cancelled or stopped. The
  documentation MUST state the interval, the time limit and the accepted statuses.
- **FR-017**: A start that fails, by deadline, by exit before ready, by cancellation, or by a
  concurrent stop, MUST end every process of the service before it returns, and MUST say the
  cause and carry the last lines of the service's output.
- **FR-018**: A service that became ready MUST keep running after the start call ends. The
  end, cancellation or timeout of the request MUST NOT stop a ready service.
- **FR-019**: Each instance MUST have a random id that does not derive from the task, the
  session or the arguments. Its identity MUST be the session, the task, the effective
  arguments (defaults included) and the task's definition.
- **FR-020**: A session MUST have at most one live instance of a service task. A start whose
  identity equals the live instance's MUST return that instance without a launch, waiting for
  its outcome when it is starting. A start whose identity differs MUST be refused, name the
  difference, and say to stop the instance first. A start while the instance is stopping MUST
  be refused.
- **FR-021**: A server MUST run at most a fixed number of live services across all sessions,
  and MUST refuse a start beyond it.
- **FR-022**: Status MUST report the instance id, the state, the task, the effective
  arguments, the readiness URL, and the times it started, became ready and ended. The states
  are `starting`, `ready`, `unhealthy`, `failed`, `exited`, `stopping` and `stopped`. A
  session with no instance of the task MUST get the state `none`.
- **FR-023**: Status of a running instance that was ready MUST make one readiness check, and
  MUST report `unhealthy` with what the check got when it fails, and `ready` when it passes.
  A service whose process exited MUST be reported `exited`, with its exit status when the OS
  gives one, as soon as Rune observes the exit and no later than the next status call.
- **FR-024**: Stop MUST ask the service to end gracefully where the OS has a way to, end
  every remaining process of the service after a fixed grace period, and return only when
  every process of the service has ended. It MUST NOT accept a process id or any way to name
  a process.
- **FR-025**: The tools of one session MUST act only on that session's instances. A session
  MUST NOT be able to see, read, stop or reuse another session's instance by any argument or
  name.

**Logs**

- **FR-026**: Each instance MUST keep the last lines of its stdout and of its stderr in
  buffers of its own, bounded in lines and bytes, with each line cut to a fixed length.
  Memory held per instance MUST stay bounded whatever the service writes.
- **FR-027**: The output MUST be masked before it is kept, with the secrets a call of the
  task masks.
- **FR-028**: Logs MUST return the last N lines of each stream, the instance id, the task,
  the state, how many earlier lines are not shown, and whether a line was cut, within the
  server's output limit.
- **FR-029**: The logs of an instance that ended MUST stay readable until the session starts
  the task again, the session ends, or its lease expires. When a session ends, everything the
  server kept for it MUST be released.

**Session ownership and cleanup**

- **FR-030**: A stdio server's session MUST end when its input closes, and its services MUST
  stop before the server exits.
- **FR-031**: An HTTP session MUST end when the client terminates it, and its services MUST
  stop then. The end of a request, or a dropped and resumed event stream, MUST NOT end it.
- **FR-032**: An HTTP session that owns a live service and makes no request for its lease
  MUST have its services stopped. The lease MUST be 30 minutes unless the operator sets
  another with a flag of `rune serve`. Any request of the session renews it.
- **FR-033**: The end of an `(agent)` task's run MUST stop every service its agent started
  through the endpoint Rune opened for it.
- **FR-034**: A server that shuts down MUST stop every service it supervises, each within the
  stop grace period, before it exits.
- **FR-035**: A reload that removes a service task, or its `[service]`, MUST stop its live
  instances. A reload that changes it MUST leave them running with the definition they
  started with.
- **FR-036**: A sandboxed service's processes MUST end when the server process ends, also
  when it is killed.
- **FR-037**: For a service outside the sandbox, Rune MUST record each live instance where a
  later server for the same project finds it, and a server that starts MUST warn about every
  recorded instance whose server is gone and whose processes may still run, naming the task
  and process ids. It MUST NOT end those processes itself.

**Isolation**

- **FR-038**: A service MUST run in the sandbox under the rules of its task: no network
  without `[network]`, writes only inside the project, its own temporary directory, and every
  process it starts inside its sandbox. Its sandbox MUST NOT change any other call's.
- **FR-039**: The readiness check of a service without `[network]` MUST reach the service's
  own loopback address, and MUST NOT give the service any network access. The check of a
  service with `[network]`, or outside the sandbox, MUST reach the host's loopback address.
- **FR-040**: The readiness check MUST send only GET requests to the readiness URL and read
  at most a fixed number of bytes of each answer.

**Records**

- **FR-041**: The audit log MUST record the start, status, logs and stop calls like any tool
  call, and MUST record, as events of the instance tied to its start call and session: ready,
  failed to start (with the cause), exited (with its status) and stopped (with the reason:
  requested, session ended, lease expired, server shutdown, removed by a reload).
- **FR-042**: With `set receipts`, a service run MUST leave one receipt when it ends while its
  server runs (a killed server writes none), which
  says it was a service, whether and when it became ready, and how it ended. Its status MUST
  NOT be `passed`, and `rune verify` and receipt reuse MUST NOT count it as evidence that the
  task passes.

**Compatibility**

- **FR-043**: A Runefile without `[service]` MUST give the same tools, schemas, results and
  records as today.
- **FR-044**: The behavior MUST be the same on stdio, on HTTP and on the endpoint an `agent`
  task opens, apart from what FR-030 to FR-033 say about how each kind of session ends.
- **FR-045**: Services MUST work on Linux, macOS and Windows. Where the sandbox is required
  and unavailable, a start is refused as any call is. Outside the sandbox, stop MUST end the
  service's whole process tree by the means each OS gives, and the documentation MUST state
  what each OS cannot catch.

**Documentation and tests**

- **FR-046**: The Runefile reference MUST document the attribute. The MCP documentation MUST
  document the four tool names and schemas, the states, the readiness rules, the lifecycle,
  session ownership and lease, cleanup and its limits on each OS, the audit and receipt
  records, and a runnable dev-server example.
- **FR-047**: Tests MUST cover, over stdio and HTTP: a ready start used across calls, each
  failure of User Story 2 with no process left, status after an exit and after a failing
  health URL, bounded and masked logs, concurrent and repeated starts and stops, each way a
  session ends, two sessions that cannot reach each other's service, services with and without
  `[network]` in the sandbox, and the records.

### Key Entities

- **Service task**: A task with `[service]`: its readiness URL and startup deadline, offered
  over MCP as four tools.
- **Service instance**: One launch of a service task in one session: a random id, the
  session, the task, the effective arguments and definition, the state, the times, the exit
  status, and its log buffers.
- **Session**: The client connection that owns instances: one stdio connection, one HTTP
  session, or the endpoint of one `agent` task run. HTTP sessions have a lease.
- **Service event**: A record of an instance becoming ready, failing to start, exiting or
  being stopped, with the reason.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: Over stdio and over HTTP, a start of the documented dev-server example returns
  within one check interval of the server's first answer, and the server answers each of ten
  later calls made over at least one minute.
- **SC-002**: For each of the four start failures (deadline, address in use, exit before
  ready, cancellation), the start returns a failure naming the cause, and no process of the
  service remains when it returns.
- **SC-003**: After a ready service's process exits, or its health URL starts failing, the
  next status call never reports it ready.
- **SC-004**: A service that writes 1 GB of output, or one line of 100 MB, keeps its
  instance's memory for logs within a fixed bound, and each logs result stays within the
  server's output limit. A secret it prints never appears in any result.
- **SC-005**: Twenty concurrent starts with the same arguments launch exactly one service.
- **SC-006**: For each way a session ends (stdio input closed, HTTP session terminated, lease
  expired, server shutdown, `agent` task ended), no process of its services remains once the
  stop grace period has passed.
- **SC-007**: In every test with two sessions, no call of one session reveals or changes
  anything of the other session's service.
- **SC-008**: Every existing test of tools, schemas, results and records passes with no
  change to its assertions.

## Assumptions

- **HTTP readiness only.** The issue gives an HTTP health URL; it covers dev servers, the
  case the issue names. TCP, log-line and command checks are follow-ups.
- **One instance per task per session.** Status, logs and stop then need no instance
  argument, and an agent cannot address the wrong instance. Two instances of one task (two
  ports) is a follow-up.
- **No sharing.** The issue allows per-session ownership without a sharing policy. A service
  is visible only to its session.
- **A literal readiness URL.** Attribute values are static today. A port taken from a
  parameter is a follow-up; two sessions that start the same `[network]` service get a clear
  "address in use" for the second.
- **The checks' numbers.** A check every half second, each limited to 2 seconds; a stop grace
  period of 10 seconds; at most 16 live services per server; logs buffers of a fixed size per
  stream. The plan fixes the exact buffer bounds; the documentation states every number.
- **A lease of 30 minutes.** Long enough for an agent's pause, short enough that an abandoned
  HTTP session does not keep a server for a day. Only HTTP sessions have one: a stdio session
  ends with its process.
- **Orphans are reported, not killed.** After a crash a recorded process id may belong to
  another program by then. Rune names what it recorded, and the operator decides. In the
  sandbox no orphan is possible.
- **A service without `[network]` is reachable only from inside its sandbox.** That keeps the
  sandbox's rule. Such a service suits a watcher whose logs the agent reads. A service the
  host must reach is marked `[network]`, which gives it the host's network, as for any task.
- **Not a breaking change.** `service` was an unknown attribute before, so no valid Runefile
  has it, and nothing changes for a task without it.
