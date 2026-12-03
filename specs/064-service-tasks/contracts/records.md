# Contract: records of a service

## Audit log

The four tools are tool calls: each is recorded at its start and its end as today. A start
that became ready ends `completed` with exit code 0 in its record; a failed start ends
`failed` with the body's exit code when it exited, else `failed` with no code; a cancelled
start ends `cancelled`.

A new record type, `service`, one per event of an instance:

```json
{"v":1,"type":"service","time":"2026-12-02T10:04:13.412Z","event":"ready","instance":"3f2a9c1e07b5a448","task":"dev","call":"b81e04f7a2c9d310","session":"9c2e...","readyMs":2412}
{"v":1,"type":"service","time":"2026-12-02T10:12:40.003Z","event":"stopped","instance":"3f2a9c1e07b5a448","task":"dev","call":"b81e04f7a2c9d310","session":"9c2e...","reason":"requested","exitCode":143}
```

| `event` | `reason` |
|---|---|
| `ready` | none |
| `failed` | `deadline`, `in-use`, `exited`, `cancelled`, `stopped`, `worker` |
| `exited` | `exited` |
| `stopped` | `requested`, `session-ended`, `lease-expired`, `server-shutdown`, `reload` |

`rune log` prints the events under the call that started the instance:

```text
10:04:11  completed   dev__start port="3000"   exit 0  2.4s  claude-code 2.1.0  b81e04f7a2c9d310
          service dev 3f2a9c1e07b5a448 ready after 2.4s
          service dev 3f2a9c1e07b5a448 stopped at 10:12:40: requested
```

A service record never holds output, an argument value or a URL beyond the task's own.

## Receipts

With `set receipts`, the service run writes one receipt when its instance ends:

```json
{
  "status": "service",
  "exitCode": 143,
  "service": {"readyAt": "2026-12-02T10:04:13.412Z", "end": "stopped", "reason": "requested"}
}
```

- `status` is `service` whatever the end. `exitCode` is present when the body's status is
  known.
- `rune verify` reports `service` as the reason a receipt is not evidence, as it reports
  `failed` or `cached`.
- Receipt reuse never matches it.
- The dependencies of a start write their receipts as they do in any call.
- A server that is killed writes none for its live services.

## Orphan records

Only for services outside the sandbox: `.rune/services/<instance>.json`.

```json
{"task":"dev","instance":"3f2a9c1e07b5a448","serverPid":4100,"pid":4127,"started":"2026-12-02T10:04:11Z"}
```

When `rune mcp` or `rune serve` starts:

| Server PID | Worker PID | Action |
|---|---|---|
| running | any | nothing: another server may own it |
| gone | running | one warning per record, record kept |
| gone | gone | record removed |

```text
warning: service "dev" (instance 3f2a9c1e07b5a448) of an earlier server may still be running as process group 4127; end it with: kill -TERM -4127
warning: service "dev" (instance 3f2a9c1e07b5a448) of an earlier server may still be running as process 4127; end it with: taskkill /T /F /PID 4127
```
