# Diagnostics & the `RUNE####` codes

Rune analyzes a Runefile — parsing, resolving imports, and running the semantic
analyzer — **before it runs anything**. Every statically detectable problem is
reported with a `file:line:col` location, a caret-underlined span, and a stable
`RUNE####` code. The same analysis powers three surfaces:

- **execution** — `rune <task>` refuses to run a Runefile with error diagnostics;
- **[`rune analyze`](cli.md)** — reports diagnostics on demand, for CI or scripts;
- **the [language server](../editors/README.md)** (`rune lsp`) — publishes them live as you type.

Because all three share one analysis service, they report identical diagnostics.

## `rune analyze`

```sh
rune analyze                 # analyze the discovered Runefile
rune analyze path/to/Runefile
rune analyze --json          # machine-readable output
```

Human output is one line per diagnostic plus a summary:

```text
Runefile:8:13: error[RUNE2001]: unknown task: missing
1 error, 0 warnings
```

Exit codes: `0` (no error diagnostics), `3` (error diagnostics present), `2`
(no Runefile found or it could not be read). Warnings never change the exit
code on their own.

## The codes

The codes are a **stable contract**: each condition maps to exactly one code,
and a code's meaning never changes once shipped. You can rely on them in output
filtering and CI.

### Parser (RUNE1xxx) — errors

| Code | Condition |
|------|-----------|
| `RUNE1001` | Unexpected token |
| `RUNE1002` | Invalid indentation |
| `RUNE1003` | Unterminated string |
| `RUNE1004` | Incomplete expression |
| `RUNE1005` | Malformed task declaration |
| `RUNE1006` | Malformed parameter constraint (`enum` without a value list, empty `enum()`, a non-string enum value, or a value list on a non-`enum` kind) |

### Semantic (RUNE2xxx): errors, except `RUNE2010`, `RUNE2016`, and `RUNE2017` (warnings)

| Code | Condition |
|------|-----------|
| `RUNE2001` | Unknown dependency |
| `RUNE2002` | Duplicate task |
| `RUNE2003` | Dependency cycle (lists every task in the cycle) |
| `RUNE2004` | Undefined variable |
| `RUNE2005` | Wrong argument count |
| `RUNE2006` | Duplicate parameter |
| `RUNE2007` | Invalid attribute |
| `RUNE2008` | Invalid setting |
| `RUNE2009` | Invalid executor *(reserved; executors are open-ended custom interpreters)* |
| `RUNE2010` | Public task lacks documentation — **warning**, never gates execution or exit code |
| `RUNE2011` | Invalid failure hook (a `\|\|` hook targets — or reaches through its dependencies — an `agent`-executor task) |
| `RUNE2012` | Unknown parameter type (supported kinds: `string`, `number`, `boolean`, `path`, `raw`, `enum`) |
| `RUNE2013` | Invalid enum values (duplicate value in a parameter's `enum(...)` list) |
| `RUNE2014` | A parameter's literal default violates its own type constraint |
| `RUNE2015` | Invalid annotation attribute (`[param-doc]` names an unknown parameter, duplicate `[param-doc]` for one parameter, or more than one `[returns]` on a task) |
| `RUNE2016` | Annotated kind name shadows a task name — **warning**: an unspaced legacy header may have re-parsed as a type annotation; write `name: task` for a dependency |
| `RUNE2017` | A string or path parameter reaches a shell command unquoted: **warning**, never gates execution or exit code. Write `{{quote(p)}}` (or `{{quote_each(p)}}` for a variadic) outside any shell quotes, or declare `p:raw` when word splitting is intended |
| `RUNE2018` | Invalid `[readonly]`: the task also uses `[confirm]`, or runs a dependency or hook that is not `[readonly]` |
| `RUNE2019` | Invalid `[agent-allow]`: an unknown, repeated, variadic or non-string parameter, a value its enum does not have or that is not printable, or a second `[agent-allow]` on the task |
| `RUNE2020` | Invalid `[plan]` or `[applies]`: a wrong plan argument or path, a plan task that does not exist or has other parameters, an apply body that does not use `RUNE_PLAN_FILE`, an apply task that another task runs or that runs its plan task, or a combination the attributes do not allow |
| `RUNE2021` | Invalid `[agent-output]` or `[agent-summary]`: an unknown or repeated argument, no `tail`, a number of lines that is not a whole number from 1 to 10000, or a second attribute of either kind on the task |
| `RUNE2022` | Invalid `[reuse]`: the task also uses `[confirm]`, `[plan]`, `[applies]` or `[network]`, is an `agent` task, or has a second `[reuse]` |
| `RUNE2023` | Invalid `[problems]`: an adapter other than `go`, `tsc`, `eslint`, `pytest` or `tofu`, an argument other than `format` or `report` or one given twice, a format the adapter does not read, a `report` on an adapter other than `pytest`, a `report` path that is not a relative path with forward slashes inside the task's directory, or a second `[problems]` on the task |
| `RUNE2024` | Invalid `[service]`: no `ready`, a `ready` that is not an `http` URL to `localhost`, an address in `127.0.0.0/8` or `[::1]`, or that has user information, a fragment or a port outside 1 to 65535, a `timeout` that is not a duration from `1s` to `10m`, an unknown or repeated argument, a second `[service]`, `[service]` with `[cache]`, `[reuse]`, `[plan]`, `[applies]`, `[context]`, `[agent-output]`, `[agent-summary]` or `[problems]`, an `agent` body, a `&&` or `||` hook on the service task, a task that runs a service task as a dependency or hook, a service task that depends on another, or a tool name of the service that another tool has |
| `RUNE2025` | Invalid `[affected]`: an adapter other than `go`, an argument other than `packages` or one given twice, `go` without `packages`, a `packages` that names no parameter of the task, `[affected]` on a `[service]` or `[applies]` task, a parameter named `base` or `dryRun`, a second `[affected]`, or an affected tool name that another tool has |
| `RUNE2026` | Invalid `[verify]`: a blank command, an argument other than `timeout` or one given twice, a `timeout` that is not a duration from `1s` to `10m`, `[verify]` on a `[service]` or `[plan]` task, or a second `[verify]` |
| `RUNE2027` | Invalid `[secret]`: a name that is not a variable name, no `from`, an argument other than `from` or one given twice, a `from` that is not a reference of `aws-sso:`, `vault:`, `op:` or `gcp-sm:` or that has `{{...}}` in it, `aws-sso:` under a name other than `AWS_PROFILE` or `AWS_PROFILE` from another provider, a variable that another `[secret]` or `[env]` sets, `RUNE_AGENT_RUN`, or `[secret]` on a `[service]` or `(agent)` task |

### Project (RUNE3xxx) — errors

| Code | Condition |
|------|-----------|
| `RUNE3001` | Unresolved import |
| `RUNE3002` | Import cycle |
| `RUNE3003` | Duplicate imported namespace |
| `RUNE3004` | Incompatible Rune version |

## Notes

- `RUNE2008` (invalid setting), `RUNE2010` (undocumented public task), and
  `RUNE2017` (unquoted parameter) are surfaced by `rune analyze` and the
  language server. They are **not** raised on
  the execution path, so an existing Runefile keeps running — the editor still
  flags them.
- Dependency- and import-cycle diagnostics attach every participating task/file
  as a related location, which editors show as clickable jumps.

## See also

- [CLI reference](cli.md) — `rune analyze` and `rune lsp` flags and exit codes.
- [Editor setup](../editors/README.md) — using `rune lsp` in VS Code, Neovim, Helix, and Zed.
- [Troubleshooting](troubleshooting.md) — resolving common errors.
