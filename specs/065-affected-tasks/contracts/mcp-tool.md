# Contract: the `T__affected` tool

For a task marked `[affected]` whose tool name is `T` (`test`, or `web__test` for the task
`test` of module `web`), when the task is exposed as a tool (public, available on the host
OS, not hidden by `--allow` or `--deny`), the server registers `T__affected` next to `T`.
A server whose engine does not implement `AffectedEngine` registers none.

## Description

The task's doc comment, then: `Runs this task only where the files changed since HEAD (or
since base) reach it, and says what it skipped and why. With dryRun, runs nothing.`

## Input schema

The task's input schema, with two more properties:

```json
{
  "base": {"type": "string", "description": "A branch or revision: also count what was committed since it and HEAD diverged."},
  "dryRun": {"type": "boolean", "default": false, "description": "Select and report, run nothing."}
}
```

## Annotations

The task tool's: `readOnlyHint`, `destructiveHint`, `idempotentHint`, `openWorldHint`.

## Gate

| Call | Checks |
|---|---|
| without `dryRun` | everything the task tool's call gets: grants and approvals for destructive tasks the run can reach, unknown arguments, schema values, agent value rules, the sandbox's availability |
| with `dryRun` | unknown arguments, schema values, agent value rules; no grant or approval |

`base` and `dryRun` are taken out before the task's own argument checks. A refusal is an
error result with text only, as for the task tool.

## Result

Text: the summary line, then, for a run, the task's result as the task tool renders it.

```text
test: ran 3 of 41 packages (changes since HEAD)
...the task's output
```

| Summary | When |
|---|---|
| `T: ran N of M packages (changes since BASE)` | one Go candidate, narrowed |
| `T: ran N of M tasks (changes since BASE)` | task-level selection |
| `T: ran nothing: no input changed (changes since BASE)` | nothing selected |
| `T: ran every task: REASON` | an `all` fallback |
| `T: would run ...` | the same, with `dryRun` |

Structured content: the task tool's fields (`exitCode`, `stdout`, `stderr`,
`fixSuggestion`, `problems` when present) for a run, plus `affected`: the report of
[report.md](report.md), unchanged. `isError` is true when the run's exit status is not 0;
false for a dry run and for a run of nothing.

## Audit

The call record (tool `T__affected`, task `T`) gains `affected` ([records.md](records.md)).
Refusals are recorded as for the task tool.

## Agreement

For the same repository state, task, arguments and base, `T__affected` with `dryRun` and
`rune affected --dry-run --json` give the same `decisions`, `changes`, `baseline` and
`fallback`.
