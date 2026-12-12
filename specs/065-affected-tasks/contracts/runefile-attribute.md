# Contract: the `[affected]` attribute

## Syntax

```text
Affected    = "[" "affected" [ "(" AffectedArgs ")" ] "]" .
AffectedArgs = string_lit "," "packages" "=" string_lit .
```

```rune
# Run the Go tests.
[cache(inputs = ["go.mod", "go.sum", "**/*.go", "**/testdata/**"])]
[affected("go", packages="pkgs")]
test pkgs="./...":
    go test -race {{pkgs}}

# Lint the web app.
[cache(inputs = ["web/**"])]
[affected]
lint:
    npm run lint
```

| Form | Meaning |
|---|---|
| `[affected]` | The task gets the MCP tool `T__affected`. Task-level selection only. |
| `[affected("go", packages="NAME")]` | As above, and the Go adapter selects packages through the parameter `NAME` ([go-adapter.md](go-adapter.md)). |

`rune affected` selects any task, with or without the attribute; the attribute adds the MCP
tool and the adapter. The formatter writes the attribute as shown, with `packages=` after
the adapter name and no spaces around `=`.

## RUNE2025 (`CodeInvalidAffected`)

Each is an error at the span given, before anything runs.

| Case | Span | Message |
|---|---|---|
| an adapter other than `go` | the adapter | `unknown [affected] adapter "rust"; the only adapter is "go"` |
| `go` without `packages` | the attribute | `[affected("go")] needs packages="NAME", the parameter that holds the package patterns` |
| `packages` without an adapter, or an argument other than `packages` | the argument | `[affected] takes an adapter, then packages="NAME"` / `unknown [affected] argument "x"` |
| `packages` given twice | the second | `[affected] argument "packages" given twice` |
| `NAME` not a parameter of the task | the value | `"pkgs" is not a parameter of task "test"` |
| `[affected]` twice | the second | `[affected] given twice` |
| with `[service]` | the attribute | `a [service] task cannot be [affected]: its tools are start, status, logs and stop` |
| a parameter named `base` or `dryRun` | the parameter | `task "test" has a parameter "base", which T__affected uses for itself; rename the parameter` |
| `T__affected` is another tool's name | the attribute | `the tool "test__affected" of task "test" is also the tool of task "test__affected"; rename one of them` |

The language registry (completion, hover) knows the attribute, its adapter and its argument.
The editor grammar highlights `affected` with the other attribute names.
