# Contract: the `[service]` attribute

## Syntax

```rune
[service(ready="http://localhost:3000/health")]
[service(ready="http://127.0.0.1:8080/", timeout="2m")]
```

| Argument | Required | Value |
|---|---|---|
| `ready` | yes | an `http` URL; the host is `localhost`, an IPv4 address in `127.0.0.0/8`, or `[::1]`; a port is optional (80); a path and query are optional; no user information, no fragment |
| `timeout` | no | a duration in Go syntax (`45s`, `2m`, `1m30s`) from `1s` to `10m`; `60s` when absent |

`rune fmt` keeps the arguments in the order written, as it does for `[plan(...)]`, with
double quotes and no spaces inside the parentheses other than after commas.

## Diagnostics: RUNE2024

Every case is an error, reported before any task runs, at the span given.

| Case | Span | Message |
|---|---|---|
| no `ready` | attribute | `[service] needs ready="URL", the address Rune checks to know the service is ready` |
| `ready` does not parse as a URL | value | `ready "<v>" is not a URL: <reason>` |
| scheme not `http` | value | `ready "<v>" must use http://; Rune checks readiness over plain HTTP` |
| host not loopback | value | `ready "<v>" must name a loopback host (localhost, 127.0.0.1 or [::1]); Rune checks only the service's own address` |
| user information or fragment | value | `ready "<v>" must not have user information or a fragment` |
| `timeout` not a duration | value | `timeout "<v>" is not a duration such as "90s" or "2m"` |
| `timeout` out of range | value | `timeout "<v>" must be from 1s to 10m` |
| unknown argument | argument | `unknown [service] argument "<name>" (did you mean "<closest>"?)` |
| repeated argument | second argument | `[service] argument "<name>" given twice` |
| a positional value | value | `[service] takes named arguments: ready="URL", timeout="DURATION"` |
| second `[service]` | second attribute | `task "<t>" has [service] twice` |
| with `[cache]`, `[reuse]`, `[plan]`, `[applies]`, `[context]`, `[agent-output]`, `[agent-summary]`, `[problems]` | the other attribute | `a [service] task cannot use [<other>]: <why from research R23>` |
| `agent` body | the executor | `a [service] task cannot have an agent body: it ends when the agent answers` |
| `&&` or `||` hook on the service task | the hook | `a [service] task cannot have hooks: nothing runs after a service, which runs until it is stopped` |
| service task as a dependency or hook of task T | the reference in T | `task "<T>" cannot run service task "<s>" as a dependency or hook: a service runs until it is stopped. Start it with its <tool>__start tool` |
| service task depending on service task | the dependency | `service task "<s>" cannot depend on service task "<d>"` |
| tool name clash | the `[service]` attribute | `the tool "<name>" of service task "<s>" is also the tool of task "<t>"; rename one of them` |

## Scope

- Over MCP the task is offered as four tools; see [mcp-tools.md](mcp-tools.md).
- On the command line nothing changes: `rune dev` runs the body in the foreground, and the
  static rules above apply because they are Runefile rules.
- The attribute is known to the language server (completion of `service`, `ready`,
  `timeout`; hover text) and to the VS Code grammar.
- Corpus fixture `testdata/corpus/service.{rune,ast}` and fmt fixture
  `testdata/fmt/service.{rune,fmt}`.
