# Research: Verify a Task's Result Before Calling It a Success

## R1. Where the check runs

**Decision**: inside the engine's `Execute`, after the body and before the cache record.

**Rationale**: the scheduler runs prerequisites, `Execute`, then `&&` hooks, and fires `||` hooks
when `Execute` returns an error. `rune ci run` calls `Execute` too. A check there gets the order
right everywhere, and the engine is what knows about the cache, receipts and the sandbox.

**Alternatives**: a separate scheduler phase. It would add a method to the `Engine` interface and
split the cache decision over two calls.

## R2. No retry option

**Decision**: one run of the command within `timeout`. A check that has to wait loops or retries
in its own command.

**Rationale**: `curl --retry 10 --retry-delay 2 --retry-all-errors` and
`until test -f ready; do sleep 1; done` do it already, and the timeout bounds them. This keeps
retries explicit, bounded and out of the body, as the issue asks, with one argument.

**Alternatives**: `attempts` and `interval`. Two more arguments, two more limits and a result
with several exit codes, for what the command can do.

## R3. Which shell

**Decision**: the executor `runtime.Select` gives a plain task of the Runefile: the built-in
shell, or the `set shell` override. The task's own executor and `[script]` do not matter.

**Rationale**: a check is a shell line. Running it as Python because the body is Python would
surprise, and an agent prompt cannot be a check.

## R4. When the text is resolved

**Decision**: before the body starts and before the cache decision. A failure to resolve means the
body does not run, as for a refused task: exit 3, no `||` hooks, a `refused` receipt.

**Rationale**: body lines are all resolved before the first one runs. Resolving the check
afterwards would deploy and then find `env("HOST")` unset. `$(...)` in the command reads what the
body made.

## R5. Ending a check that does not end

**Decision**: in the sandbox, cancelling the context kills the sandbox and every process in it,
as for bodies. Outside it, each program the check starts runs in a process tree of its own
(`procTree`, spec 064), which is killed when the context ends. `Cmd.WaitDelay` of 5 seconds
bounds the wait for output pipes a surviving process holds.

Both executors get one option for it, `Run func(context.Context, *exec.Cmd) error`, in
`shell.Options` and `interp.Options`. Nil keeps today's behavior, so bodies do not change.

**Rationale**: today's executors end only the direct child. `bash probe.sh` waiting for `curl`
would leave `curl` holding the output pipe, and Rune would wait for it past the timeout.

**Alternatives**: running the check in Rune's worker process, as services do. It adds a process
and a way to fail for every check, to end the same trees. Changing bodies too: out of scope.

The programs are in a background process group, so one that reads the terminal is stopped until
the timeout. The check has no standard input, which the docs say.

A program that exits zero and leaves a process holding its output pipe succeeded: after the
delay, `exec.ErrWaitDelay` is not a failure. Programs left running in the background of the
check's shell are ended when the check returns, since its context ends.

## R6. The error of a failed check

**Decision**: `*verifyError` with the task, the outcome, the exit code, the timeout and whether
the body was cached. It unwraps to the executor's error only when that carries an exit status,
and to the context's error when the run was cancelled.

**Rationale**: `CodeFor` then returns the check's status with no change, and a cancelled run is
recognised as today. A sandbox that could not start unwraps to nothing: its error says "the body
did not run", which would suppress the hooks and mark the receipt `refused`, and here the body
did run.

The engine prints the message when the check fails and returns a silent `TaskFailure`, as it does
for a sandbox that could not start. The command line then prints no second banner, and an MCP
call, which never prints a run's error, has the message in its standard error. A cancelled run
and a hook's check are left to the callers that report them today.

`[no-exit-message]` does not silence it: the attribute says that the body prints its own message.

## R7. The cache

**Decision**: store after the check passed. When it did not, remove the task's record
(`cache.Forget`), except when the body was cached and the run was cancelled.

**Rationale**: a task has one record. If A passed, then B ran and failed its check, A's record
would make a return to A a cache hit, though B is what is deployed. After a failed check of a
cached body, keeping the record would leave the task failing with no way to run the body but
clearing the whole cache. One rule covers both: a failed check forgets.

## R8. Receipts

**Decision**: an optional `verification` object, `{"outcome", "exitCode"}`. The format version
stays 1, as for `service` (spec 064) and `selection` (spec 065). `receiptStatus` returns `failed`
for a cached body with a failed check; today a run that did not start is `refused`.

**Rationale**: `failed` with a body that worked needs its reason. The definition digest covers
`[verify]` through the AST dump, so a receipt made without the check, or with another, is not
reused. `rune verify` needs no change: `passed` now implies the check passed.

## R9. MCP results

**Decision**: `Result.Verifications`, one entry per run of a `[verify]` task whose body ran,
failed or was cached, rendered as a text section after `[exit N]` and as `verifications` in the
structured content. `[agent-summary]` gets the kind `verification`.

**Rationale**: the exit code alone cannot say which phase failed. Standard error can be cut by
the output limit, so the message there is not enough. The list is bounded by the tasks a call
runs, which the Runefile states, so it needs no cut.

## R10. Failure hooks

**Decision**: `scheduler.Failure` gains the error, and the engine derives `RUNE_FAILED_PHASE` from
it, `body` or `verification`. A hook task with its own `[verify]` runs its check with the hook's
environment and output. The scheduler never fires `||` hooks of a hook, so nothing loops.

**Alternatives**: rejecting `[verify]` on a hook's target. It would forbid `deploy: || rollback`
with a checked `rollback`.

## R11. Combinations

| With | Decision |
|---|---|
| `[service]` | Error: it has a readiness check, and nothing follows a run that does not end |
| `[plan]` | Error: the plan is stored with the body, before a check could fail |
| `[applies]` | Allowed. The check gets the plan's variables. A failed check records the apply as failed |
| `[cache]`, `[reuse]` | Allowed: only the body is skipped |
| `[problems]` | Allowed. The adapter reads the body's output, never the check's |
| `[affected]`, `[confirm]`, `[readonly]`, `[context]`, `agent` bodies | Allowed, nothing special |
