# Quickstart: Validating Structured Problems

All Go commands run in the test container (`docker compose run --rm -e
GOFLAGS=-buildvcs=false test ...`), never on the host.

## 1. The adapters against the recordings

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./internal/problems/...
```

Expected: every recorded fixture under `internal/problems/testdata/recorded/` gives the problem
list in its `.want.json`; the derived cases (Windows paths, spaces, interleaving, flood, huge
line, malformed and unsupported documents, secrets) pass. See
[contracts/adapters.md](contracts/adapters.md).

## 2. The attribute

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./internal/parser/... ./internal/analyzer/... ./internal/formatter/... ./internal/language/... ./internal/ast/...
```

Expected: every RUNE2023 case of [contracts/runefile-attribute.md](contracts/runefile-attribute.md)
is reported at its span; `rune fmt` round-trips `testdata/fmt/problems.rune`; the corpus file
`testdata/corpus/problems.rune` dumps as committed.

## 3. The Go example through the real binary

A temporary module with one failing test and this Runefile:

```rune
[problems("go")]
test:
    go test ./...
```

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./test/integration/ -run TestProblemsMCP
```

Expected, over stdio and HTTP: the result is an error with the exit status of `go test`; the
structured `problems` holds one error with the test file relative to the project, the line of
`t.Errorf`, the message, the test and the package; the text has a `[problems - from rune]`
section with the same problem after `[exit 1]`; the result validates against the tool's output
schema; with `[agent-output(tail="2")]` added, the problem is still there although the stdout
field no longer holds its line.

## 4. Outcome and masking

The same test file checks:

- a failing task whose output no adapter recognises: `[exit N]`, `isError`, `problems: []`, a
  report with `fallback`;
- a succeeding ESLint fixture with warnings: success, two warnings;
- a secret set in the environment and printed in a problem message, a path and a report file:
  absent from the whole result;
- a task without `[problems]`: the result is byte for byte the one of spec 057.

## 5. Docs

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./test/docs/...
```

Expected: the new sections of `docs/mcp.md` and `docs/runefile.md` validate and their links
resolve. The example result in `docs/mcp.md` is the output of a real run, pasted unchanged.

## 6. The whole gate set

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./...
docker compose run --rm -e GOFLAGS=-buildvcs=false -e CGO_ENABLED=1 test go test -race ./...
docker run --rm -v "$PWD":/app -w /app -e GOFLAGS=-buildvcs=false golangci/golangci-lint:v2.14 golangci-lint run
```

Expected: all pass, 0 lint issues, and at least 90% statement coverage of the new code.
