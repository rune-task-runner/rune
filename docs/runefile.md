# Runefile Language Guide

A Runefile is a small, line-oriented file describing **tasks** (named blocks of commands)
plus a few settings and variables. If you know `make` or `just`, you'll recognize it at a
glance. This guide is a practical, example-driven tour; the formal grammar lives in
[`GRAMMAR.md`](GRAMMAR.md) (the parser is the source of truth).

New to Rune? Read [What is Rune?](overview.md) and [Getting started](getting-started.md) first.
For task-oriented deep dives on a single capability, see the [guides](how-to/README.md); for
runnable starting points, the [examples](examples/README.md).

> The Runefile expression language is intentionally **total** (no loops, no recursion).
> Real logic belongs in task bodies; the configuration stays readable and statically
> analyzable.

## Tasks

The core unit. A task has a name, an optional parameter list, an optional executor, an
optional dependency list, and an indented body:

```rune
# The comment directly above a task is its documentation (shown by `rune --list`).
build:
    go build ./...
    @echo "done"
```

Bodies use **significant indentation**. Each body line is a command. Two prefixes:

- `@` — do not echo the command before running it.
- `-` — continue even if this line fails (ignore its error).

```rune
clean:
    -rm -rf dist        # ignore failure if dist/ doesn't exist
    @echo "cleaned"     # don't print this echo line itself
```

### Parameters

```rune
# Defaulted parameter:
greet name="world":
    @echo "hello "{{quote(name)}}

# Required (no default):
deploy env:
    @echo "deploying to "{{quote(env)}}

# Variadic — one-or-more (+) and zero-or-more (*):
test +packages:
    go test {{quote_each(packages)}}

lint *paths:
    golangci-lint run {{quote_each(paths)}}
```

Run them: `rune greet Ada`, `rune deploy prod`, `rune test ./... ./cmd/...`.

#### Typed parameters

A parameter can carry an inline **type annotation** — `name:kind`, written with
no spaces around the colon (a spaced colon is always the task-header colon):

```rune
# Deploy the service.
deploy env:enum("staging","prod") replicas:number="2":
    ./deploy.sh {{env}} {{replicas}}

build target:path="./dist" verbose:boolean="false":
    go build -o {{quote(target)}} ./...

test +packages:path:
    go test {{quote_each(packages)}}

# Extra flags, split into words on purpose: rune vet "-v -race"
vet flags:raw="":
    go vet {{flags}} ./...
```

The kinds are `string` (the default, spelled out), `number` (integers and
decimals), `boolean` (exactly `true`/`false`), `path` (any non-empty string —
a role marker, never an existence check), `raw` (any value, split into shell
words on purpose; see [Quoting parameters](#quoting-parameters)), and
`enum("v1","v2")` (a closed,
case-sensitive set of static string values; variadic values are checked one by
one). Every invocation path enforces the constraint **before anything runs** —
CLI arguments, dependency arguments like `(deploy "staging")`, and MCP tool
calls — with an error naming the parameter, the rejected value, and the
accepted set. Agents see the constraints in the tool schema (see
[mcp.md](mcp.md#typed-tool-schemas)), so they compose valid calls on the first
attempt. Mistakes in the annotations themselves (unknown kind, empty or
duplicate enum values, a default that violates its own constraint) are static
errors with caret diagnostics (RUNE1006, RUNE2012–RUNE2015; see
[diagnostics](diagnostics.md)).

#### Quoting parameters

`{{p}}` pastes a value into the command as it is, so the shell reads any space,
quote, or `;` in it as shell syntax. Write `{{quote(p)}}`, or `{{quote_each(p)}}`
for a variadic, outside any shell quotes, so the value reaches the command as
exactly one argument, or one argument per element:

```rune
# Deploy to one environment.
deploy env:
    ./deploy.sh {{quote(env)}}

# Lint the given paths.
lint *paths:
    golangci-lint run {{quote_each(paths)}}
```

Shell quotes around an interpolation do not make it safe: in `"{{p}}"` or
`'{{p}}'`, a value that contains the same quote character ends the quoted
string early. `rune analyze` and the editor warn (`RUNE2017`, see
[diagnostics](diagnostics.md)) when a `string` or `path` parameter reaches a
shell body outside `quote()` and `quote_each()`. Shell bodies are the default
shell, a `set shell` or `[script]` that names a known shell, and an executor
named after one, such as `(bash)`; `python`, `node`, and `agent` bodies are not
checked. Declare the parameter `:raw` when you want its value split into words.
Quoting does not stop a value that starts with `-` from being read as an
option, so pass `--` before it where the command supports that.

### Dependencies and post-hooks

Dependencies run **before** the task; post-hooks (after `&&`) run **after** it succeeds;
failure hooks (after `||`) run **after** it fails — the place to run a diagnostic and
turn a raw exit code into a post-mortem. Each task runs at most once per invocation
(failure hooks are the one exception: they run once per failing task).

```rune
deploy: build test && notify
    @echo "deploying"

build:
    go build ./...

test: || diagnose
    go test ./...

notify:
    @echo "deployed ✓"

diagnose:
    @echo "post-mortem for $RUNE_FAILED_TASK (exit $RUNE_FAILED_EXIT_CODE)"
    go vet ./...
```

Clause order is fixed: dependencies, then `&&`, then `||`. Failure hooks fire only when
the task's **own body** or its [`[verify]`](how-to/verify.md) check fails (a failing dependency fires its own hooks instead), never
change the exit code, and never chain — a hook's own `||` hooks are ignored while it
runs as a hook. The hook body sees the failed task's name and exit code in
`RUNE_FAILED_TASK` and `RUNE_FAILED_EXIT_CODE`, and in `RUNE_FAILED_PHASE` whether the `body`
or the `verification` failed. On the CLI the hook's output streams
under a `diagnosing:` header; over MCP it reaches the agent as a *fix suggestion*
section in the same tool response as the failure (masked and size-capped) — see
[mcp.md](mcp.md). Cancelling with Ctrl-C aborts everything, hooks included.

Pass arguments to a dependency with the parenthesized form:

```rune
release: (build "release")
    @echo "releasing"

build target="debug":
    go build -tags {{quote(target)}} ./...
```

A variadic parameter passed on by its bare name keeps its elements. In
`ci *pkgs: (test pkgs)`, `test`'s variadic receives each of `ci`'s arguments as
its own element, so `{{quote_each(pkgs)}}` in `test` quotes them one by one. An
empty list expands to nothing there too, even when `test` declares `+pkgs`. Passed
to a scalar parameter, the variadic gives its space-joined text. Either way the
text `{{pkgs}}` produces is the same as before, and a call that passed the
target's checks before still passes. The same rule applies to `&&` post-hooks and
`||` failure hooks.

## Interpolation

`{{ expr }}` evaluates an expression and substitutes the result. Use `{{{{` for a literal
brace.

```rune
src := "src"
build:
    @echo "compiling from {{src}}/"
```

## Variables and settings

```rune
# Variable assignment:
out := "dist"
bin := out / "app"          # `/` joins paths (forward slash on every OS)

# Settings:
set export                  # export Runefile variables into task environments
set shell := ["bash", "-euo", "pipefail"]  # override the shell for (sh) bodies
set dotenv := ".env"        # load this file's KEY=VALUE lines into task environments
set secrets := ["DEPLOY_CFG"]   # mask these variables' values in all output
set unmasked := ["OAUTH_METHOD"]  # exempt from built-in secret-name patterns
set mcp_output_limit := "256KiB"  # bytes of stdout and of stderr an agent gets per call
set receipts                # write a signed receipt for every task run
```

A bare `set name` is shorthand for `set name := true`.

`mcp_output_limit` changes how much task output a tool result returns to an agent
(default `64KiB` for each of stdout and stderr). It does not affect tasks run from the
command line. See [Output limit](mcp.md#output-limit).

### Opt-in backward-compatibility pragma

The default interpretation never changes under you. Opt into versioned semantics per file:

```rune
set rune_version := "1"
```

### Minimum Rune version

Pin the minimum Rune **binary** release your project needs (distinct from
`rune_version`, which is the Runefile *language* version):

```rune
set minimum_version := "0.8.0"
```

The value must be a static semantic version and means "requires Rune ≥ this
version". Rune checks it before running anything and refuses an older binary with
a clear diagnostic (required vs installed + an upgrade link), executing nothing.
Only the root Runefile's requirement is effective — imported files cannot change
it. Pass `rune --ignore-version` to bypass the check (a warning is printed), and
`rune version --check` (add `--json` for machine-readable output) to report
whether the installed binary is compatible.

### Secret masking

Values of sensitive environment variables are masked as `***` in everything
Rune emits — task stdout/stderr, echoed command lines, Rune's own status
lines, and MCP tool results. Variables are detected by *name* (any name
containing `TOKEN`, `SECRET`, `PASSWORD`, `PASSWD`, `APIKEY`, `API_KEY`,
`PRIVATE_KEY`, `ACCESS_KEY`, `CREDENTIAL`, or `AUTH`, case-insensitive);
masking is always on and the task itself still receives the real value:

```rune
set secrets := ["DEPLOY_CFG"]     # also mask names the patterns miss
set unmasked := ["OAUTH_METHOD"]  # exempt a false positive
```

See the [secret masking guide](how-to/secret-masking.md) for the exact rules
and the guarantee's limits (verbatim occurrences only; values shorter than
4 bytes are not masked).

## Expressions

The expression sublanguage supports string literals, concatenation, path-join,
conditionals, comparisons, and function calls.

```rune
# Concatenation (+) and path-join (/):
greeting := "hello, " + name
path := "src" / "main.go"

# Conditional with comparisons (== != =~, where =~ is regex match):
mode := if os() == "linux" { "lin" } else if os() == "windows" { "win" } else { "other" }
```

String literals come in single (`'...'`), double (`"..."`), and triple-quoted
(`'''...'''`, `"""..."""`) forms; triple-quoted strings are de-dented.

### Built-in functions

Rune ships a set of pure, total helper functions (mirroring the `just` family):

| Category | Functions |
|----------|-----------|
| Host | `os()`, `arch()`, `os_family()`, `num_cpus()` |
| Environment | `env("NAME")`, `env("NAME", "default")` |
| Paths | `join(...)`, `clean(p)`, `extension(p)`, `file_name(p)`, `file_stem(p)`, `parent_dir(p)`, `absolute_path(p)` |
| Strings | `uppercase`, `lowercase`, `capitalize`, `trim`, `trim_start`, `trim_end`, `replace(s, from, to)`, `replace_regex(s, re, to)` |
| Filesystem | `path_exists(p)`, `read(p)` |
| Misc | `uuid()`, `datetime(fmt)`, `quote(s)`, `quote_each(list)`, `which(name)`, `require(name)`, `error(msg)` |

```rune
home := env("HOME", "/tmp")
name := capitalize(trim(raw_name))
build:
    @echo "on {{os()}}/{{arch()}} with {{num_cpus()}} CPUs"
```

`quote(s)` quotes its argument as one shell word. `quote_each(list)` quotes each
element of a variadic parameter as its own word, so every file name below reaches
`prettier` intact, spaces included. An empty list expands to nothing. Given
anything other than a variadic parameter, `quote_each` is the same as `quote`.

```rune
fmt *files:
    prettier --write {{quote_each(files)}}
```

## Executors

A task body runs under an executor named in parentheses after the signature. The default
is `sh` — a **pure-Go, cross-platform shell** (`mvdan.cc/sh`) that behaves the same on
Linux, macOS, and Windows without invoking the system shell.

```rune
# default (sh) — no parentheses needed
hello:
    echo "hi"

# Python body (shells out to the real python3 via a temp file):
analyze (python):
    print("analyzing")

# Node body:
bundle (node):
    console.log("bundling")

# Agent body — drives an installed AI-agent CLI (see docs/mcp.md):
summarize (agent):
    Summarize the latest git changes.
```

`python`/`node`/custom executors shell out to the real interpreter, so those runtimes must
be installed (see the [Docker guide](docker.md) for the container caveat).

### Shell override

`set shell := [...]` runs default (`sh`) bodies with a system shell instead of the built-in
one. Rune writes the interpolated body to a temporary script and runs the list with the
script's path appended:

- The whole body runs as one script in one shell process, so variables and the current
  directory set on one line are visible on later lines.
- A failing line stops the task only when the shell's exit-on-error flag (`-e`) is set.
  Without it, later lines still run, and the task's status is the last command's.
- Lines are not echoed, and the `@` and `-` prefixes have no effect. Under `-e`, a `-` line
  that fails still stops the task.
- A shell's `-c` with no code after it (a habit from `just`) is accepted and dropped, so
  `["bash", "-euo", "pipefail", "-c"]` runs the same as `["bash", "-euo", "pipefail"]`. The
  same holds for a `[script("...")]` command.
- A list that gives the shell its own code, such as `["bash", "-c", "exec bash -eu $0"]`,
  runs as written, with the script's path as `$0`. A `-c` that belongs to a wrapper or to a
  program that is not a shell (`nix develop -c`, `node -c`) is passed through unchanged.

Prefer the built-in shell for portability; see [Executors](how-to/executors.md).

## Attributes

Attributes sit on their own line(s) above a task in `[...]`:

```rune
[private]                       # hidden from --list and MCP; callable only as a dependency
[confirm("Really clean?")]      # prompt at a terminal before running (--yes approves otherwise)
[parallel]                      # run this task's dependencies concurrently
[group("build")]                # group label in listings
[linux]  [macos]  [windows]  [unix]   # restrict to an OS (see below)
[no-cd]                         # don't change into the Runefile's directory
[network]                       # gives the task the network when an agent calls it (and sets MCP openWorldHint)
[readonly]                      # claims the task changes nothing (MCP readOnlyHint)
[no-exit-message]               # suppress the trailing error banner on failure
[context]                       # project-health hook: output is injected into agent context
[working-directory("./sub")]    # run the body from a specific directory
[env("KEY", "value")]           # set an environment variable for the body
[doc("Custom one-line doc")]    # override the doc string
[returns("JSON array of IDs")]  # outcome description: shown to agents and in --list
[param-doc("env", "Target environment")]  # describe one parameter for the tool schema
[agent-allow(env="staging")]    # the only value an agent may run the task with
[agent-output(tail="50")]       # an agent's result keeps the last 50 lines of each stream
[agent-summary]                 # a failed call from an agent gets a failure summary
[problems("go")]                # an agent's result lists the problems the output reports
[service(ready="http://localhost:3000/health")]  # agents start, check, read and stop it as a service
[reuse]                         # with --reuse-key, a trusted receipt may stand in for the run
[affected("go", packages="pkgs")]  # rune affected runs only the Go packages a change reaches
[verify("test -x dist/app")]    # a command that must pass after the body did
[secret("DB_PASSWORD", from="vault:secret/data/app#password")]  # a variable fetched for this task's body only
[plan(file="tfplan", summary="tfplan.txt")]  # the task makes a plan, which Rune stores
[applies("plan")]               # runs only with the approved plan of the named task, once
[script("/usr/bin/env python3")]  # run the whole body as a script under this interpreter
[cache(inputs = ["go.mod", "src/**/*.go"], outputs = ["dist/app"])]  # content-hash caching
```

`[confirm]` asks before a destructive task runs, and only a person at a terminal can
answer. When stdin is a pipe or a file (a script, a CI job, or an AI agent with a shell),
the task is declined without reading stdin and the run fails with a message naming
`--yes`, the deliberate way to approve `[confirm]` tasks unattended. Over MCP,
`[confirm]` tasks are refused unless the operator names them with `--allow-destructive`
or the person approves the call in the client; see
[Using Rune with AI Agents](mcp.md#approving-a-destructive-call-in-the-client). A task that
runs a `[confirm]` or `[network]` task through a dependency or hook advertises the same MCP
hint, and over MCP a call that can run an ungranted `[confirm]` task runs nothing until it
is approved.

`[network]` matters when an agent calls the task. Over MCP a task runs in
[a sandbox](mcp.md#the-sandbox): without `[network]` it has no network at all, and with it
the task's own body has the host's network. A dependency or a hook needs its own
`[network]`. On the command line the attribute changes nothing.

`[readonly]` is the author's claim that a task changes nothing, and Rune does not check the
body. It changes nothing on the command line: the task runs and lists as it would without
it. Over MCP it sets the tool's `readOnlyHint`, and a task without it makes no read-only
claim. A `[readonly]` task cannot use `[confirm]`, and every task it runs as a dependency
or hook must be `[readonly]` too (`RUNE2018`). See [tool hints](mcp.md#tool-hints).

`[agent-allow(name="value", ...)]` limits the values an AI agent may run a task with. Each
predicate names a parameter of the task and the one value an agent run may have for it, and
all of them must hold: `[agent-allow(env="staging", region="eu-west-1")]`. The parameter's
type still says what the task accepts from anyone. On the command line the attribute changes
nothing, so a person can run `rune deploy prod`. A predicate can name an unannotated,
`string` or `enum` parameter, and not a variadic one. A name the task does not have, a name
used twice, a value the parameter's `enum` does not have, a value with a character that is
not printable, a parameter of another type, and a second `[agent-allow]` on one task are
each a static error (`RUNE2019`). Rune never drops a policy it cannot apply. See
[Restricting the values an agent may pass](mcp.md#restricting-the-values-an-agent-may-pass).

`[agent-output(tail="T")]` and `[agent-output(head="H", tail="T")]` decide what an AI
agent receives of a task's output over MCP: the first H lines (optional) and the last T
lines of each of stdout and stderr, with one line such as `[omitted 1950 lines, 98765 bytes]`
where lines were left out. Each value is a whole number of lines from 1 to 10000. The
output limit of the server still applies, so a stream never passes it, however long a line
is. `[agent-summary]` adds a short failure summary after the `[exit N]` line of a failed
call: the task and the step that failed, the reason, and the last lines of each stream. Only
the attributes of the task an agent calls count. On the command line both change nothing:
every line is printed. An unknown or repeated argument, a missing `tail`, a value out of
range, and a second attribute of either kind on one task are each a static error
(`RUNE2021`). See [Short results for noisy tasks](mcp.md#short-results-for-noisy-tasks).

`[problems("ADAPTER")]` names a parser for the task's output. When an AI agent calls a
task over MCP, every task of the call that declares it has its own output read as it is
written, before any cut, and the result lists the problems it reports: the message, the
severity and, when the tool printed them, the file, line, column, code, test and package.
The adapters are `go` (`go build`, `go vet`, `go test`), `tsc`, `eslint`, `pytest` and
`tofu` (`tofu validate`). `format="json"` reads the native JSON output of `go test -json`,
`eslint --format json` and `tofu validate -json`, and `report="build/junit.xml"` reads the
JUnit XML file `pytest --junitxml=build/junit.xml` writes; Rune never adds these flags to
the command. The exit status never depends on the parser. On the command line the attribute
changes nothing. An unknown adapter or argument, a format the adapter does not read, a
`report` on another adapter or outside the task's directory, and a second `[problems]` on
one task are each a static error (`RUNE2023`). See
[Problems from task output](mcp.md#problems-from-task-output).

```rune
# Run the tests.
[problems("go")]
test:
    go test ./...

# Lint for agents, in ESLint's JSON.
[problems("eslint", format="json")]
lint:
    npx eslint --format json .
```

`[service(ready="URL")]` makes a task a service: a process that keeps running after the
call that started it, such as a development server. Over MCP the task is four tools,
`T__start`, `T__status`, `T__logs` and `T__stop`, instead of one. The start returns once a
`GET` of `ready` answers with a status from 200 to 399, within `timeout` (a duration from
`1s` to `10m`, `60s` when absent). `ready` is an `http` URL to `localhost`, an address in
`127.0.0.0/8` or `[::1]`: Rune checks only the service's own address. On the command line
the attribute changes nothing: `rune dev` runs the body in the foreground until it ends.
A service runs until it is stopped, so it cannot be a dependency or a hook of another task,
depend on another service task, have `&&` or `||` hooks or an `agent` body, or be combined
with `[cache]`, `[reuse]`, `[plan]`, `[applies]`, `[context]`, `[agent-output]`,
`[agent-summary]` or `[problems]`; each is a static error (`RUNE2024`), as is a tool name of
the service that another tool already has. See [Service tasks](mcp.md#service-tasks).

```rune
# Start the example server for development.
[service(ready="http://localhost:3000/health", timeout="30s")]
[network]
dev:
    go run ./server.go -addr 127.0.0.1:3000
```

`[plan(file="...", summary="...")]` marks a task that makes a plan, and `[applies("<task>")]`
marks the task that applies the plan of the named plan task. The apply task runs only with
the plan Rune stored, only after a person approved that plan, and only once. See
[Plan and apply](#plan-and-apply).

`[reuse]` lets a trusted receipt stand in for a run of the task: with `--reuse-key FILE`
on the command line, Rune skips the body when a receipt signed by a key in FILE shows the
task passed, recently, on exactly the files it would run on now, with the same arguments,
Rune version, OS and architecture. Mark only a task whose result depends on nothing else:
not on the environment, the network or ignored files. Without `--reuse-key` it changes
nothing. It cannot be combined with `[confirm]`, `[plan]`, `[applies]` or `[network]`, or be
used on an `agent` task (`RUNE2022`). See
[Reuse evidence in CI](how-to/receipts.md#reuse-evidence-in-ci).

`[affected]` gives an AI agent the tool `T__affected` beside the task's own: it runs the task
only where the files changed since HEAD reach it, as [`rune affected`](how-to/affected.md)
does on the command line, which needs no attribute. `[affected("go", packages="NAME")]` also
says that the parameter `NAME` holds the Go packages the body tests: `rune affected` and the
tool then run only the packages the change reaches, through that parameter. `go` is the only
adapter; `NAME` must be a parameter of the task. The attribute cannot be on a `[service]`
or `[applies]` task or be given twice, no parameter may be named `base` or `dryRun`, and the tool's name
must not be another tool's; each is a static error (`RUNE2025`).

```rune
# Run the tests.
[affected("go", packages="pkgs")]
[cache(inputs=["**/*.go", "**/testdata/**", "go.mod", "go.sum"])]
test pkgs:raw="./...":
    go test {{pkgs}}
```

`[verify("COMMAND")]` is a shell command that must exit 0 after the body did, for the task to
succeed. It sees the task's parameters, environment and directory, runs once within `timeout`
(a duration from `1s` to `10m`, `1m` when absent), and runs when the body was cached too. When
it fails, the `&&` hooks do not run, the `||` hooks do, nothing is cached, and nothing the body
did is undone. A blank command, an unknown or repeated argument, a second `[verify]`, and
`[verify]` on a `[service]` or `[plan]` task are each a static error (`RUNE2026`). See
[Check a task's result](how-to/verify.md).

```rune
# Deploy the service.
[verify("curl -sf --max-time 5 https://{{env}}.example.com/health", timeout="30s")]
deploy env:enum("staging", "production"):
    ./scripts/deploy.sh {{env}}
```

`[secret("NAME", from="provider:reference")]` fetches a credential with your own session when the
task runs, and gives it to the task's body and its `[verify]` check as the variable `NAME`. The
providers are `aws-sso:` (bound to `AWS_PROFILE`), `vault:`, `op:` and `gcp-sm:`. Dependencies,
hooks and the agent do not get it, and every value is masked. When it cannot be fetched, the body
does not run. A wrong name or reference, a variable with two sources, and `[secret]` on a
`[service]` or `(agent)` task are each a static error (`RUNE2027`). See
[Give a task a credential](how-to/secrets.md).

```rune
# Migrate the database.
[network]
[secret("DB_PASSWORD", from="vault:database/creds/app#password")]
migrate:
    ./scripts/migrate.sh
```

`[context]` marks at most one task as the project's **context hook**: Rune runs it
when an agent session starts and injects its output into the agent's context — see
[Using Rune with AI Agents](mcp.md#project-context-for-agents). The hook must run
unattended, so it cannot carry `[confirm]`, take a parameter without a default, or
use the `agent` executor — and neither can any task in its dependency chain. It is
never exposed as an MCP tool, but stays runnable by name from the CLI.

### OS availability

The OS attributes make a task exist only on the platforms it names. Several
attributes combine as OR (`[linux, windows]` means either), and `[unix]`
matches every platform except Windows. On a non-matching host the task is:

- **hidden** from `--list`, the bare `rune` overview, the interactive picker,
  shell completion, and the MCP tool list — an AI agent never sees it;
- **not runnable**: invoking it by name fails before anything executes, with
  a diagnostic naming the required OS (exit 3);
- **skipped silently as a dependency or post-hook**, which turns per-OS tasks
  into a dispatch pattern — one cross-platform task can depend on a
  `[linux]`, a `[macos]`, and a `[windows]` variant, and only the matching
  one runs (a `||` failure hook is the exception: skipping it emits a
  one-line warning, because a silently missing diagnostic would hide why no
  post-mortem appeared):

```rune
# Install the toolchain for this platform.
setup: setup-nix setup-win
    @echo "toolchain ready"

[unix]
setup-nix:
    @echo "apt-get/brew install ..."

[windows]
setup-win:
    @echo "choco install ..."
```

`rune --dump --format json` reports the computed verdict per task in an
`available` field, alongside the raw attribute names.

### Caching (opt-in)

Rune never skips work based on timestamps. Caching is an explicit, per-task opt-in via
`[cache]`. A fingerprint is computed over the declared inputs, the task body, the resolved
variables, and the executor; a cache hit is **logged**, never silent.

```rune
[cache(inputs = ["go.mod", "go.sum", "**/*.go"], outputs = ["dist/app"])]
build:
    go build -o dist/app ./...
```

Clear the cache with `rune --clear-cache`.

### Plan and apply

`[plan(...)]` marks a task that makes a plan and names the file it writes.
`[applies("<task>")]` marks the task that applies the plan of the named plan task. The
relationship is only what these attributes state: Rune does not infer it from task names.

```rune
# Plan the infrastructure change.
[plan(file="tfplan", summary="tfplan.txt", tool="tofu", expires="30m")]
plan env:enum("staging","prod"):
    tofu plan -var env={{quote(env)}} -out=tfplan
    tofu show -no-color tfplan > tfplan.txt

# Apply the reviewed plan.
[applies("plan")]
apply env:enum("staging","prod"):
    tofu apply "$RUNE_PLAN_FILE"
```

When the body of `plan` ends, Rune moves `tfplan` and `tfplan.txt` into a store under
`.rune/plans/` and identifies the plan by its SHA-256 digest. `apply` runs only with that
stored plan, only after a person approved it, and only once. An agent's call is put to the
person at the client, and a person who runs `rune apply prod` is asked at the terminal. The
flow, the approval request, the refusals and the store are in
[Applying a reviewed plan](mcp.md#applying-a-reviewed-plan).

`plan` takes four arguments, each at most once, in any order. Each value is a string
literal.

| Argument | Required | Rule |
|---|---|---|
| `file` | Yes | The plan file the body writes. A relative path written with forward slashes, resolved against the task's working directory |
| `summary` | Yes | The text file the body writes for a person to read. The same rules as `file`, and a different file |
| `tool` | No | The name of an executable, looked up on the path. Not a path. Rune records which executable it is, and refuses the apply when it changed |
| `expires` | No | How long the plan can be applied: a duration from `1m` to `168h`, such as `"30m"`. The default is one hour |

A path is relative when it does not start with `/` or `\`, has no drive prefix such as `C:`,
holds no `\`, and has no `..` element. The rule reads the text only, so it is the same on
every host. A value cannot be empty or hold a character that is not printable.

The body of an apply task receives three variables:

| Variable | Value |
|---|---|
| `RUNE_PLAN_FILE` | Absolute path of the private copy of the approved plan |
| `RUNE_PLAN_ID` | The plan id |
| `RUNE_PLAN_DIGEST` | `sha256:<hex>` of the artifact |

Only the apply task's own body receives them, not its dependencies or hooks. Rune adds them
last, so they win over the process environment, a dotenv file and exported variables.

The rules for the pair:

- **`[applies]` names a plan task.** The named task must exist and have `[plan]`. One plan
  task can have several apply tasks. Inside a module the name is local, as a dependency name
  is: `[applies("plan")]` in module `infra` binds `infra::plan`.
- **The same parameters.** An apply task has the parameters of its plan task: the same
  number and, position by position, the same name, parameter kind (required, defaulted, `+`,
  `*`), constraint kind and enum values. Defaults may differ. The arguments are the target,
  so `apply` uses the plan made for equal arguments.
- **The body uses `RUNE_PLAN_FILE`.** An apply body that does not mention it would not apply
  the reviewed plan.
- **An apply task is called itself.** No task can name it as a dependency or hook, and on the
  command line it must be the only task named.
- **An apply task does not run its plan task.** It cannot reach it through a dependency or
  hook: the plan would be made again after it was approved.
- **Rune sets the plan variables.** An apply task cannot set `RUNE_PLAN_FILE`,
  `RUNE_PLAN_ID` or `RUNE_PLAN_DIGEST` with `[env]`.
- **What the attributes cannot be combined with.** Neither can be on a task twice, both
  cannot be on one task, and neither can be combined with `[cache]`, `[readonly]` or
  `[context]`, or used on an `agent` task.

A declaration that breaks one of these rules, or a wrong `plan` argument, is a static error
(`RUNE2020`) at the offending text, before anything runs, and `rune mcp` does not start on
such a Runefile. `[plan]` without arguments, `[plan()]`, an argument with no quoted value,
a trailing comma and `[applies]` without a name are syntax errors.

## Imports and modules

```rune
import "common.rune"        # inline another Runefile's tasks/vars
import? "optional.rune"     # ignore if the file is missing

mod tools "tools.rune"      # namespace: invoke as `rune tools::build`
```

The `import` statement reads another Runefile. To turn a justfile, a Makefile, a Taskfile or
npm scripts into a Runefile, use the `rune import` command: see
[Import from another runner](how-to/import-from-other-runners.md).

## Dotenv

`set dotenv := ".env"` loads the `KEY=VALUE` lines of that file into task environments
(parsed via the same pure-Go shell), so secrets and config come from the environment and are
never hard-coded in the Runefile. A relative path starts at the Runefile's directory, and a
file that does not exist is not an error. A `.env` file is read only when the Runefile names
it: without the setting, none is loaded.

## Formatting

Rune is its own formatter. Reformat a Runefile canonically in place:

```sh
rune --fmt
```

## See also

- [Guides](how-to/README.md) — task-oriented deep dives (dependencies, caching, executors, …)
- [Examples](examples/README.md) — runnable starting points by use case
- [CLI reference](cli.md) — flags, subcommands, exit codes
- [Troubleshooting](troubleshooting.md) — errors, diagnostics, and exit codes
- [GRAMMAR.md](GRAMMAR.md) — the formal grammar
- [MCP guide](mcp.md) — exposing tasks to AI agents
