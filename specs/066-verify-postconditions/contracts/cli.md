# Contract: command line

On standard error, before the check: `verifying: TASK`, then the command as body lines are
echoed, unless `--quiet` or `set quiet`. The check's output goes where the body's does.

| Outcome | Error line, after `rune: ` | Exit |
|---|---|---|
| exit N | `verification of task "T" failed: exit status N; REST` | N |
| time limit | `verification of task "T" timed out after 30s; REST` | 1 |
| could not start | `verification of task "T" could not run: CAUSE; REST` | 1 |
| interrupted | `verification of task "T" was interrupted; REST` | 130 |

The line is printed when the check fails, before the `||` hooks run, and once. For an interrupted
run it is the final banner. For a hook task's own check it is the hook's warning.

`REST` is `the body had completed, and its effects remain`, or `the body was cached and did not
run`.

`--dry-run` adds `would verify: TASK` after the task's line. `--list`, `--summary`, `--dump`,
`--fmt`, `rune analyze` and `rune export` run nothing.

Failure hooks get `RUNE_FAILED_PHASE`: `body` or `verification`, for every failure of every task.
