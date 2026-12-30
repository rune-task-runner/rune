# Data Model: Verify a Task's Result Before Calling It a Success

## VerifySpec (internal/ast)

| Field | Type | Rule |
|---|---|---|
| `Command` | string | not blank; may hold `{{...}}` |
| `Timeout` | duration | 1s to 10m, default 1m |

`Task.Verify()` returns it, or nil without the attribute or with one the analyzer rejects. In the
AST the command is `Attribute.Str` with its span in `StrSp`, and the arguments are in `Allow`.

## Outcome of one run

| Body | Check | Outcome | Task | Cache record | Receipt status |
|---|---|---|---|---|---|
| failed | not run | `not-run` | fails with the body's code | unchanged | `failed` |
| refused | not run | no entry | as today | unchanged | `refused` |
| not started: the check's text cannot be resolved | not run | no entry | fails with 3 | unchanged | `refused` |
| succeeded | exit 0 | `passed` | succeeds | stored | `passed` |
| succeeded | exit N | `failed` | fails with N | forgotten | `failed` |
| succeeded | time limit | `timed-out` | fails with 1 | forgotten | `failed` |
| succeeded | could not start | `error` | fails with 1 | forgotten | `failed` |
| succeeded | run cancelled | no entry | interrupted | forgotten | `interrupted` |
| cached or reused | exit 0 | `passed` | succeeds | kept | `cached` |
| cached or reused | any failure | as above | fails | forgotten | `failed` |
| cached or reused | run cancelled | no entry | interrupted | kept | `interrupted` |

## mcpserver.Verification

`Task` string, `BodyExitCode` *int (nil when cached), `BodyCached` bool, `Outcome` string,
`ExitCode` *int (set for `passed` and `failed`), `Timeout` string (set for `timed-out`).

## receipt.Verification

`Outcome` string: `passed`, `failed`, `timed-out` or `error`. `ExitCode` *int. Absent when the
check did not run or was cancelled.
