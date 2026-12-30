# Feature Specification: Verify a Task's Result Before Calling It a Success

**Feature Branch**: `066-verify-postconditions`

**Created**: 2026-12-29

**Status**: Draft

**Input**: GitHub issue [#60](https://github.com/rune-task-runner/rune/issues/60) (backlog
SMART-4): "Add [verify] postconditions so successful task bodies must pass explicit checks".
Builds on failure hooks (spec 022), structured results (#42, spec 044), plan and apply (#49,
spec 051), the sandbox (#51, spec 053), receipts (#56, spec 060), receipt reuse (spec 061) and
service tasks (#58, spec 064).

## Overview

A command that exits zero did not necessarily do its job. A deployment script can finish while
the deployed service answers nothing. Today a task can say what it should achieve with
`[returns]`, but Rune never checks it.

This feature lets a task name one command that must succeed after its body does:

```rune
[network]
[verify("curl -sf --max-time 5 https://{{env}}.example.com/health")]
deploy env:enum("staging","prod"):
    @./scripts/deploy.sh {{quote(env)}}
```

```text
$ rune deploy prod
verifying: deploy
curl -sf --max-time 5 https://prod.example.com/health
rune: verification of task "deploy" failed: exit status 22; the body had completed, and its effects remain
```

The task succeeds only when the body and the check both do. The check sees the same arguments,
variables, environment and directory as the body, so deploying to production checks production.

| Question | Today | After |
|---|---|---|
| Can a task that exits zero still fail? | No | Yes, when it has `[verify]` and the check fails or takes too long |
| When does the check run? | Not applicable | After the body succeeds, before the `&&` hooks |
| Is the body ever run again because of the check? | Not applicable | No |
| Does a cached body skip the check? | Not applicable | No. The body is skipped, the check runs |
| Is a failed deployment rolled back? | No | No. Rune says the body completed and the check failed |
| Does a task without `[verify]` change? | Not applicable | No, except that failure hooks also learn which phase failed |

It is not `rune verify <revision>` (spec 060). That command checks signed evidence of past runs.
This attribute checks the world once, right after a run, before Rune calls it a success.

### Out of scope

- A retry option. A check that has to wait does so in its own command, inside the timeout.
- More than one check per task. One command can combine several with `&&`.
- Undoing what the body did.
- Checking continuously, or after the run has ended.
- A check written in another language than the Runefile's shell.
- Comparing the task's output with its `[returns]` text.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A task fails when its check fails (Priority: P1)

A developer adds a health check to a deployment task. When the script exits zero but the
service does not answer, the run fails, the steps that follow a success do not run, and the
message says that the check failed and not the script.

**Why this priority**: This is the feature. Everything else keeps it honest on other surfaces.

**Independent Test**: Run a task whose body exits zero with a check that passes, one that fails
and one that never ends, and look at the exit code, the messages and whether the `&&` hook ran.

**Acceptance Scenarios**:

1. **Given** a body and a check that both succeed, **When** the task runs, **Then** the order is
   prerequisites, body, check, `&&` hooks, and the run succeeds.
2. **Given** a body that succeeds and a check that exits 22, **When** the task runs, **Then**
   the run exits 22, no `&&` hook runs, and the message names the verification and says that
   the body completed.
3. **Given** a check that runs past its timeout, **When** the task runs, **Then** the check is
   stopped, the run fails, and the message says that it timed out and after how long.
4. **Given** a body that fails, **When** the task runs, **Then** the check does not run, and the
   exit code and message are those of the body.
5. **Given** the task `deploy env`, **When** it runs with `prod`, **Then** the check runs
   against `prod`, and with `staging` against `staging`.
6. **Given** an interrupt during the body or the check, **When** the run stops, **Then** it ends
   as an interrupted run, no hook runs, and the check's processes end.

---

### User Story 2 - An agent can tell a failed check from a failed command (Priority: P1)

An agent calls a deployment tool over MCP. The body exits zero and the check fails. The result
is an error, and it says which phase failed, so the agent does not report a working deployment
and does not repeat a deployment that already happened.

**Why this priority**: Agents trust the result they get. A false success is the problem the
issue describes.

**Independent Test**: Call such a tool and read the error flag, the text and the structured
content of the result.

**Acceptance Scenarios**:

1. **Given** a body that succeeds and a check that fails, **When** an agent calls the tool,
   **Then** the result is an error whose text and structured content give the body's exit code
   0, the check's exit code and the outcome.
2. **Given** a check that passes, **When** an agent calls the tool, **Then** the result is a
   success that says the check passed.
3. **Given** a server that enforces the sandbox and a task without `[network]`, **When** its
   check opens a connection, **Then** the connection fails as it would for the body.
4. **Given** a check that prints a secret or endless output, **When** an agent reads the result,
   **Then** the secret is masked and the output is within the call's limit.

---

### User Story 3 - No success is recorded before the check passes (Priority: P2)

A team uses `[cache]` and signed receipts. A deployment whose check failed must not be skipped
next time as done, and must not leave a receipt that says it passed.

**Why this priority**: A false record outlives the run that made it.

**Independent Test**: Fail a check of a `[cache]` task with receipts on, run it again, and
inspect the record and the receipts.

**Acceptance Scenarios**:

1. **Given** a `[cache]` task whose body succeeded and whose check failed, **When** it runs
   again with unchanged inputs, **Then** the body runs again.
2. **Given** a `[cache]` task that passed, **When** it runs again with unchanged inputs,
   **Then** the body is skipped as cached and the check runs. If the check fails, the run fails.
3. **Given** receipts are on, **When** a check fails, **Then** the receipt says `failed` and
   names the verification, never `passed` or `cached`.
4. **Given** inputs A passed and inputs B then failed their check, **When** the task runs with
   A again, **Then** the body runs, because what B did replaced what A did.
5. **Given** a `[reuse]` task a trusted receipt stands in for, **When** it is reused, **Then**
   the check still runs.

---

### User Story 4 - Failure hooks learn that the check failed (Priority: P3)

A task has a `|| diagnose` hook. When the check fails, the hook runs once and can tell a failed
check from a failed body.

**Why this priority**: The hook would run anyway. This gives it the context it needs.

**Independent Test**: Fail the check of a task with a hook that prints its context.

**Acceptance Scenarios**:

1. **Given** a failed check, **When** the hook runs, **Then** it runs once, with the task's
   name, the exit code of the run and the phase `verification`.
2. **Given** a failed body, **When** the hook runs, **Then** the phase is `body`.
3. **Given** a hook that fails, **When** the run ends, **Then** its exit code and message are
   still those of the check.
4. **Given** a hook task that has its own `[verify]`, **When** it runs as a hook, **Then** its
   check runs once after its body, a failure of it is a warning, and no further hook runs.

### Edge Cases

- A check whose text cannot be resolved, such as one naming an environment variable that is not
  set, stops the task before its body starts.
- A check that leaves processes behind when it is stopped: they are ended with it, and the run
  does not wait for them.
- A task with prerequisites and no body: the check runs after the prerequisites.
- A task that several others depend on runs once per run, and so does its check.
- A `[verify]` task whose body is Python, Node or an agent prompt: its check is still a shell
  command.
- A `[no-exit-message]` task: a failed check is still reported, since only Rune knows of it.
- A sandbox that cannot start for the check: the body has run, so the task fails and says the
  check could not run.
- `rune ci run TASK` runs one task without its prerequisites and hooks: its check still runs.

## Requirements *(mandatory)*

### Functional Requirements

**Declaring a check**

- **FR-001**: A task MUST be able to declare one check with `[verify("COMMAND")]`, and set its
  time limit with `timeout="DURATION"`.
- **FR-002**: The time limit MUST be 1 minute by default and accepted from 1 second to 10
  minutes. It bounds the whole check.
- **FR-003**: The command MUST accept the same `{{...}}` interpolation as a body line, with the
  same rules: a value is inserted as it is, and `quote()` makes it one shell word.
- **FR-004**: Static analysis MUST report, with the position: a missing or blank command, an
  unknown or repeated argument, an invalid time limit, a name in `{{...}}` that is not defined,
  a second `[verify]` on one task, and `[verify]` with `[service]` or `[plan]`.
- **FR-005**: Parsing, formatting, listing, analysis, dumps, exports, editor support and
  `--dry-run` MUST NOT run a check. `--dry-run` MUST say that a check would run.

**Running it**

- **FR-006**: The check MUST run after the body succeeded and before the `&&` hooks. When the
  body fails, is refused or is cancelled, the check MUST NOT run and the original failure
  stands.
- **FR-007**: The task MUST succeed only when the check exits zero within its time limit.
- **FR-008**: The check MUST use the task's bound arguments, module variables, environment and
  working directory. Its text MUST be resolved together with the body's, before the body starts.
- **FR-009**: The check MUST run in the shell that the Runefile's shell tasks use, whatever runs
  the body. It gets no standard input.
- **FR-010**: Rune MUST run the check once per run of the task, and MUST NOT run the body again
  because of its result.
- **FR-011**: When the time limit passes or the run is cancelled, Rune MUST end the check and
  the processes it started, and MUST NOT wait for them without a bound.
- **FR-012**: On an agent's call the check MUST be confined exactly as the body is, `[network]`
  included, and its output MUST be masked and limited as the body's is.

**Reporting it**

- **FR-013**: Rune MUST say when it starts a check. A failure message MUST name the
  verification, give the exit status or the time limit that passed, and say that the body
  completed and that its effects remain.
- **FR-014**: The run MUST exit with the check's exit status, and with the general task-failure
  code when there is none, such as after a timeout.
- **FR-015**: The result of an agent's call MUST list, for each task with `[verify]` that the
  call ran, the body's exit code, whether the body was cached, the check's outcome (passed,
  failed, timed out, not run, or could not run) and its exit code, in the text and in the structured content. A
  failed check MUST make the result an error. A failure summary MUST name the check.
- **FR-016**: A failed check MUST fire the task's `||` hooks once. Hooks MUST receive the phase
  that failed, `body` or `verification`, next to what they receive today. A failing hook MUST
  NOT replace the check's failure, and a cancelled run fires none.
- **FR-017**: A `[verify]` task that runs as a failure hook MUST run its check too. Its failure
  is a hook failure: a warning, with no further hooks.

**Recording it**

- **FR-018**: Rune MUST NOT record a `[cache]` success before the check passed.
- **FR-019**: A cache hit or a reused receipt MUST skip only the body. The check MUST run.
- **FR-020**: When a check fails, or is cancelled after a body that ran, Rune MUST forget the
  task's earlier cache record, so that the next run runs the body.
- **FR-021**: A receipt MUST say `failed` when the check failed, also after a cache hit, and
  MUST record the check's outcome and exit code.
- **FR-022**: Tasks without `[verify]` MUST keep their behavior, output, results, cache records
  and receipts, with the one addition of the phase given to failure hooks.

**Documenting it**

- **FR-023**: The docs MUST cover the order of the phases, the time limit and how a check waits,
  the cache rules, how it differs from `rune verify`, and what a check does not prove: it
  attests one command at one moment.

### Key Entities

- **Check**: the command and time limit a task declares.
- **Verification outcome**: for one run of a task, how its body ended, whether the check ran, how
  it ended and with which exit code.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: In every tested combination of body and check outcome, on the command line and
  over MCP, the run succeeds only when both do.
- **SC-002**: A check that never ends, and whose child processes ignore being asked to stop, ends
  the run within 10 seconds after its time limit.
- **SC-003**: No run whose check failed leaves a cache record or a receipt that says it passed.
- **SC-004**: From a failed result alone, a reader can say whether the body or the check failed.
- **SC-005**: Every Runefile in the compatibility corpus behaves as before.
- **SC-006**: A developer adds a check to an existing task by adding one line.

## Assumptions

- Rune has no retry option in this version. The issue asks that any retry be explicit, bounded
  and limited to the check. A command that retries inside the time limit, such as
  `curl --retry 5`, meets that, and needs no new surface.
- One minute suits a health check, and the range is the one `[service]` uses for its startup.
- `[verify]` with `[service]` is an error: a service has its own readiness check and does not
  end. With `[plan]` it is an error: the plan is stored as part of the body, so a later failed
  check would leave a plan that can be applied.
- `[verify]` with `[applies]` is allowed. A failed check makes the apply run a failed one.
- Forgetting the cache record after a failed check means the next run repeats the body. That run
  is one a person or an agent starts, so recovery stays explicit.
- A check on the command line runs unconfined, as the body does.
