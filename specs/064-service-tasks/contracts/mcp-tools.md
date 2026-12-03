# Contract: the four tools of a service task

For a service task whose tool name is `T` (`dev`, or `web__dev` for the task `dev` of module
`web`), the server registers `T__start`, `T__status`, `T__logs` and `T__stop`, and no tool
`T`. They exist exactly when the task would be a tool: public, available on the host OS, and
not hidden by `--allow` or `--deny`, which name the task (`dev`, `web::dev`).

## Descriptions

Each description starts with the task's doc comment, then one sentence of its own:

| Tool | Added sentence |
|---|---|
| start | `Starts the service and returns once http://localhost:3000/health answers, within 60s. The service keeps running for this session until T__stop, the end of the session, or the server's shutdown.` |
| status | `Reports whether this session's instance of the service is starting, ready, unhealthy, failed, exited, stopping or stopped, and checks it once when it is running.` |
| logs | `Returns the last lines of this session's instance of the service, each stream on its own.` |
| stop | `Stops this session's instance of the service and every process it started.` |

The start tool also carries the task's `Returns:` and agent-policy sentences, as a task tool
does.

## Input schemas

| Tool | Schema |
|---|---|
| start | the task's input schema, exactly as a task tool has it |
| status, stop | `{"type":"object","properties":{},"additionalProperties":false}` |
| logs | `{"type":"object","properties":{"lines":{"type":"integer","minimum":1,"maximum":1000,"default":100,"description":"How many of the last lines of each stream to return."}},"additionalProperties":false}` |

## Hints

| Tool | `readOnlyHint` | `destructiveHint` | `idempotentHint` | `openWorldHint` |
|---|---|---|---|---|
| start | absent | the task's | absent | the task's |
| status | true | false | absent | false |
| logs | true | false | absent | false |
| stop | absent | false | true | false |

## Authorization

- Start goes through the gate a task tool goes through: `[confirm]` grants and approvals,
  `[agent-allow]`, argument validation, unknown arguments, the sandbox's availability. A
  refusal is an error result with text only, as for a task tool.
- Status, logs and stop run no task code and need no grant or approval. They see only the
  calling session's instance.

## The service state (start, status, stop)

Structured content:

| Field | Type | Present | Meaning |
|---|---|---|---|
| `task` | string | always | the task |
| `state` | string | always | `none`, `starting`, `ready`, `unhealthy`, `failed`, `exited`, `stopping`, `stopped` |
| `instance` | string | not for `none` | the instance id |
| `arguments` | object | not for `none` | effective arguments, masked: name to string, or to array for a variadic |
| `ready` | string | always | the readiness URL |
| `started`, `readyAt`, `ended`, `checked` | string | when reached | RFC 3339, UTC, milliseconds |
| `exitCode` | integer | when known | the body's exit status |
| `reason` | string | for `failed`, `stopped`, and `exited` | the cause or stop reason |
| `check` | object | after a check | `{"status": N}` or `{"error": "text"}` |
| `already` | boolean | start only | true when an instance with the same identity was running |
| `stdout`, `stderr` | string | failed start only | the last 20 lines of each stream, within the output limit |

Text, one line, then for a failed start the two tails:

```text
dev: ready at http://localhost:3000/health after 2.4s (instance 3f2a9c1e07b5a448)
dev: already running, ready since 10:04:11 UTC (instance 3f2a9c1e07b5a448)
dev: failed: http://localhost:3000/health did not answer within 60s (instance 3f2a9c1e07b5a448)
dev: failed: the address localhost:3000 is already in use; nothing was started
dev: failed: the service exited with status 1 before it was ready (instance ...)
dev: failed: the start was cancelled; every process of the service has ended (instance ...)
dev: failed: stopped before it was ready (instance ...)
dev: ready, checked 10:09:30 UTC: 200 (instance ...)
dev: unhealthy, checked 10:09:30 UTC: 500 (instance ...)
dev: exited with status 3 at 10:08:02 UTC (instance ...)
dev: stopped at 10:12:40 UTC: requested (instance ...)
dev: no instance in this session
dev: nothing to stop: stopped at 10:12:40 UTC: requested (instance ...)
```

`isError`: true for a failed start, a refused start (text only), and a stop that could not
end every process. False otherwise, including status of an exited instance.

## Refused starts (text only, `isError`)

| Case | Text |
|---|---|
| running with other arguments | `dev is running with port="3000" (instance ...); stop it with dev__stop before starting it with other arguments` |
| running from an earlier definition | `dev is running from an earlier definition of the task (instance ...); stop it with dev__stop to start the new one` |
| stopping | `dev is stopping (instance ...); start it again when dev__stop has returned` |
| limit | `16 services are running on this server; stop one before starting another` |

## The logs result

Structured content:

| Field | Type | Meaning |
|---|---|---|
| `task`, `state`, `instance` | string | as above; `instance` absent for `none` |
| `stdout`, `stderr` | string | the last `lines` lines of each stream, within the output limit |
| `streams` | object | `{"stdout": report, "stderr": report}`; a report is `{lines, bytes, keptLines, keptBytes, cut}`: totals written, what the result holds, and whether a line was cut |

Text: `dev: instance ..., ready; last 100 lines of stdout (5000 written), of stderr (12 written)`
then the two streams as a task result shows them, `stdout` first. A session without an
instance gets `dev: no instance in this session` and empty streams. `isError` is false.

## Bounds

| Bound | Value |
|---|---|
| log buffer per stream per instance | 256 KiB |
| `lines` | 1 to 1,000; 100 by default |
| each stream in a result | the server's output limit |
| check interval, check time limit | 500 ms, 2 s |
| address check before launch | 1 s |
| startup deadline | `timeout`, 60 s by default |
| stop grace period | 10 s |
| live instances per server | 16 |
| lease of an HTTP session | 30 min; `rune serve --http --service-lease`, 1m to 24h; the flag without `--http` is a usage error |

## Sessions

| Session | Ends when | Its services |
|---|---|---|
| `rune mcp` (stdio) | input closes | stop, reason `session-ended`, before the server exits |
| `rune serve --http` | the client sends `DELETE` | stop, reason `session-ended` |
| `rune serve --http` | idle for the lease: no request arrived or was answered, none is being answered, and no start is in progress | stop, reason `lease-expired`; the session stays, and the stopped instances' logs are released |
| the endpoint of an `agent` task | the agent task ends | stop, reason `server-shutdown` |
| any | the server shuts down | stop, reason `server-shutdown` |

The end of one HTTP request, or a dropped event stream, ends nothing.
