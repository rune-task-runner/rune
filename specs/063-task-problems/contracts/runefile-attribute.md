# Contract: `[problems]`

## Grammar

Added to `Attribute` in `docs/GRAMMAR.md`:

```text
| "problems" "(" STRING { "," ProblemsArg } ")"   (* parse the task's output for agents *)

ProblemsArg = ( "format" | "report" ) "=" STRING
```

## Examples

```rune
[problems("go")]
test:
    go test ./...

[problems("go", format="json")]
test-json:
    go test -json ./...

[problems("tsc")]
typecheck:
    npx tsc --noEmit

[problems("eslint", format="json")]
lint:
    npx eslint --format json .

[problems("pytest", report="build/junit.xml")]
pytest:
    pytest --junitxml=build/junit.xml

[problems("tofu", format="json")]
validate:
    tofu validate -json
```

`rune fmt` prints the attribute as `[problems("go", format="json")]`: the adapter, then the
named arguments in the order written, each `name="value"`, separated by `, `.

## Adapters and arguments

| Adapter | `format` | `report` |
|---|---|---|
| `go` | `text` (default), `json` | no |
| `tsc` | `text` | no |
| `eslint` | `text` (default), `json` | no |
| `pytest` | `text` | yes: the JUnit XML path; the streams are then not parsed |
| `tofu` | `text` (default), `json` | no |

`report` is relative to the directory the task runs in, and follows the rule of `[plan]`
paths: not empty, relative with forward slashes, no drive prefix, no `..` element. At run
time it must also be inside the project (research R14).

## Diagnostics (RUNE2023, error)

| Case | Span | Message |
|---|---|---|
| unknown adapter | the string | `unknown problems adapter "ruff" (expected go, tsc, eslint, pytest or tofu)` |
| unknown argument | the name | `unknown problems argument "style" (expected format, report)` |
| repeated argument | the second name | `duplicate problems argument "format"` |
| format not offered | the value | `the tsc adapter reads format "text" only` / `the go adapter reads format "text" or "json", not "xml"` |
| `report` on another adapter | the name | `only the pytest adapter reads a report file` |
| bad `report` path | the value | `problems report "../x.xml" leaves the task's directory`, or `is empty`, `is not a relative path with forward slashes`, `has a drive prefix` |
| second `[problems]` | the second attribute | `duplicate [problems] on task "test"`, related: `first [problems] declared here` |

The suggestion of the closest adapter name follows the analyzer's existing `did you mean`
helper when one is close: `unknown problems adapter "tcs" (expected go, tsc, eslint, pytest
or tofu) (did you mean "tsc"?)`.

A `[problems]` without an adapter string (`[problems()]`, `[problems(go)]`) is a parse error
(`RUNE2007`): `problems(...) requires an adapter name: go, tsc, eslint, pytest or tofu`.

## Scope

- Only results an agent receives over MCP change: `rune mcp`, `rune serve`, and the endpoint an
  `agent` task opens. A person's run ignores the attribute.
- Every task whose body runs in the call is parsed when it declares the attribute, not only the
  called task.
- Allowed on any task. On a task an agent never reaches, it has no effect.

## Language server

Completion and hover from `internal/language/builtin.go`:

| Name | Signature | Documentation |
|---|---|---|
| `problems` | `[problems("go")]` | An agent's result lists the problems this task's output reports: file, line, column, severity, code, test and package, when the tool printed them. Adapters: go, tsc, eslint, pytest, tofu. The command line is unchanged. |
