# Quickstart: validating service tasks

Every command runs in Docker, as the project requires.

## Prerequisites

- `docker compose` with the repository's `docker-compose.yml`: the `test` service, and
  `test-sandbox` for bubblewrap.
- The example project `docs/examples/dev-server/`: a `Runefile` and a small Go HTTP server,
  `server.go`, that answers `/health` with 200 after a delay given by `-delay`.

```rune
# Start the example server for development.
[service(ready="http://localhost:3000/health", timeout="30s")]
[network]
dev delay="1s":
    go run ./server.go -addr 127.0.0.1:3000 -delay {{quote(delay)}}
```

## 1. Static rules

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./internal/analyzer/ -run Service
```

Expect every `RUNE2024` case of [contracts/runefile-attribute.md](contracts/runefile-attribute.md)
to be reported at its span, and the valid fixtures to pass. `rune fmt` round-trips
`testdata/fmt/service.rune`.

## 2. The lifecycle in the server

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./mcpserver/ -run Service
docker compose run --rm -e GOFLAGS=-buildvcs=false -e CGO_ENABLED=1 test go test -race ./mcpserver/ -run Service
```

Expect, with a fake engine and clock: the four tools per service task and none of its own
name; states and texts as in [contracts/mcp-tools.md](contracts/mcp-tools.md); twenty
concurrent starts admitting one launch; refusals for other arguments, an earlier definition,
stopping and the limit; another session seeing `none`; a lease expiry, a session end, a
reload and a shutdown each stopping with their reason; logs within their bounds.

## 3. Real processes

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./internal/cli/ -run Service
docker compose run --rm test-sandbox go test ./internal/cli/ -run 'Service.*Sandbox'
```

Expect: a start that returns after the server's first answer; each failure (deadline, address
in use, exit before ready, cancellation) returning its cause with no process of the service
left (the test lists the process group, or the PID namespace's processes); a stop that ends a
child and a grandchild; a service without `[network]` ready on its own loopback and unable to
reach the host's; an orphan record written for an unsandboxed service and removed at its end.

## 4. The binary over stdio and HTTP

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./test/integration/ -run Service
```

Expect, through `rune mcp` and `rune serve --http`: `dev__start` ready, the server answering
ten later requests over a minute, `dev__logs` showing its lines with a secret masked,
`dev__stop` leaving no process; a second HTTP session seeing `none`; closing stdin, `DELETE`
on the session and a short `--service-lease` each stopping the service; the audit log holding
the `service` records; with `set receipts`, a `service` receipt that `rune verify` does not
accept.

## 5. By hand

```sh
docker compose run --rm --service-ports test sh -c 'cd docs/examples/dev-server && rune serve --http --addr 127.0.0.1:8765 --token-file token.txt --sandbox off'
```

From an MCP client with the token: call `dev__start`, open `http://127.0.0.1:3000/health`
inside the container, call `dev__logs`, `dev__status`, `dev__stop`, then `rune log`.

## 6. Everything else

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./...
docker compose run --rm -e GOFLAGS=-buildvcs=false -e CGO_ENABLED=1 test go test -race ./...
```

Expect every existing test to pass unchanged (SC-008), lint to report 0 issues, and the docs
harness to pass with the new example.
