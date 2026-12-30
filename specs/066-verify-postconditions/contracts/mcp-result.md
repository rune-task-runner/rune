# Contract: MCP results

A call in which a `[verify]` task ran has a section after the `[exit N]` line, one line per run
in the order they ended:

```text
[exit 22]
[verification - from rune]
deploy: failed with exit 22 (body exit 0)
```

| Line | Outcome |
|---|---|
| `T: passed (body exit 0)` | `passed` |
| `T: failed with exit N (body exit 0)` | `failed` |
| `T: timed out after 30s (body exit 0)` | `timed-out` |
| `T: could not run (body exit 0)` | `error` |
| `T: not run (body exit N)` | `not-run` |

A cached or reused body reads `(body cached)`. The structured content has the same facts:

```json
"verifications": [
  {"task": "deploy", "bodyExitCode": 0, "outcome": "failed", "exitCode": 22}
]
```

`bodyCached: true` replaces `bodyExitCode` for a cached body. `timeout` is present for
`timed-out`. The field is absent when no such task ran. `isError` follows the exit code, as today.

With `[agent-summary]`, the summary has kind `verification`, `failedTask`, the command and the
reason. Its text line is `step: the task's check: COMMAND`.
