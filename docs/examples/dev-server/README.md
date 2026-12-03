# Dev server

> **Use case:** let an AI agent start a development server, check it, read its logs and
> stop it, across several calls, without losing track of the process.

**Demonstrates:** service tasks (`[service]`), MCP  ·  **Guide:** [Service tasks](../../mcp.md#service-tasks)

**Prerequisites:** none to list the tasks; Go to run the server (`go run ./server.go`)

## Run it

```sh
rune --list
```

## Expected output

```text
Available tasks:
    dev  # Start the example server for development.
```

`rune dev` runs the server in the foreground, as any task runs, until you stop it with
Ctrl-C.

## How it works

`[service(ready="http://localhost:3000/health", timeout="30s")]` makes `dev` a service task.
Over MCP (`rune mcp`, or `rune serve --http`) it is four tools instead of one:

- `dev__start` runs the body and returns once `http://localhost:3000/health` answers with a
  status from 200 to 399, within 30 seconds. The server keeps running after the call.
- `dev__status` checks the address once and says whether the server is ready, unhealthy, or
  has exited.
- `dev__logs` returns the last lines the server wrote, with secrets masked.
- `dev__stop` ends the server and every process it started.

The server belongs to the session that started it. Another session sees no instance of it,
and the end of the session stops it. `server.go` answers `/health` with 503 for the first
`delay`, so the start waits for it, and logs every other request on standard output.

`[network]` lets the server share the host's network when the sandbox is on, so a browser
or a test on the host can reach it. Without `[network]` the server runs on the sandbox's own
loopback, where only Rune's readiness check reaches it.
