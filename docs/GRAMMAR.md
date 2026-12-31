# Runefile Grammar

> **Non-normative.** The hand-written parser (`internal/parser`) is the source of
> truth. This document is generated/maintained from
> [`specs/001-rune-task-runner/contracts/grammar.md`](../specs/001-rune-task-runner/contracts/grammar.md).
>
> **Sync discipline (Constitution Principle VI):** any PR that changes DSL
> surface MUST update this file *and* the golden/integration fixtures
> (`testdata/lexer`, `testdata/parser`, `testdata/fmt`, `testdata/corpus`) in the
> same PR. The compatibility-corpus test (`test/corpus`) guards against silent
> grammar drift.

Bodies use **significant indentation**. `NEWLINE`, `INDENT`, `DEDENT` are
produced by the lexer.

```ebnf
File        = { Item } ;
Item        = Comment | Setting | Assignment | Import | Mod | Task ;

Comment     = "#" { any-char } NEWLINE ;          (* run of comments above a Task = its doc *)

Setting     = "set" Name [ ":=" Value ] NEWLINE ; (* bare form ≡ ":= true" *)
Value       = Expr | List ;
List        = "[" [ Expr { "," Expr } ] "]" ;

Assignment  = Name ":=" Expr NEWLINE ;

Import      = "import" [ "?" ] StringLit NEWLINE ;
Mod         = "mod" Name [ StringLit ] NEWLINE ;

Task        = { Attribute } Signature ":" [ Deps ] [ "&&" PostHooks ]
              [ "||" FailHooks ] NEWLINE INDENT Body DEDENT ;
Signature   = Name { Param } [ "(" Executor ")" ] ;
Param       = Name [ TypeAnno ] [ "=" Expr ]   (* required or defaulted *)
            | "+" Name [ TypeAnno ]            (* variadic, one-or-more *)
            | "*" Name [ TypeAnno ] ;          (* variadic, zero-or-more *)
TypeAnno    = ":" KindName [ EnumValues ] ;    (* spec 023: tokens must be offset-adjacent *)
KindName    = "string" | "number" | "boolean" | "path" | "raw" | "enum" ;
EnumValues  = "(" StringLit { "," StringLit } ")" ;   (* enum only; >=1 value *)
Executor    = "sh" | "python" | "node" | "agent" | Name ;
Deps        = DepCall { DepCall } ;
PostHooks   = DepCall { DepCall } ;               (* run after, on success *)
FailHooks   = DepCall { DepCall } ;               (* run after, on failure *)
DepCall     = Name | "(" Name { Expr } ")" ;     (* parenthesized form passes args *)

Body        = { BodyLine } ;
BodyLine    = [ "@" ] [ "-" ] Text NEWLINE ;     (* @=no-echo, -=continue-on-error *)
Text        = { TextChar | Interpolation } ;
Interpolation = "{{" Expr "}}" ;                 (* "{{{{" escapes a literal brace *)

Attribute   = "[" AttrItem { "," AttrItem } "]" NEWLINE ;
AttrItem    = "private"
            | "confirm" [ "(" StringLit ")" ]
            | "group" "(" StringLit ")"
            | "parallel"
            | "linux" | "macos" | "windows" | "unix"
            | "no-cd"
            | "network"                  (* gives an agent's call the network; sets MCP openWorldHint *)
            | "readonly"                 (* claims read-only: sets MCP readOnlyHint *)
            | "no-exit-message"          (* suppress the trailing error banner *)
            | "context"                  (* project-health hook injected into agent context *)
            | "working-directory" "(" StringLit ")"
            | "env" "(" StringLit "," StringLit ")"
            | "doc" "(" StringLit ")"
            | "script" "(" StringLit ")"
            | "returns" "(" StringLit ")"    (* task outcome description, surfaced to agents *)
            | "param-doc" "(" StringLit "," StringLit ")"  (* parameter description for tool schemas *)
            | "agent-allow" "(" AllowPred { "," AllowPred } ")"  (* values an agent may pass *)
            | "plan" "(" PlanArg { "," PlanArg } ")"     (* the task makes a plan that Rune stores *)
            | "agent-output" "(" OutputArg { "," OutputArg } ")"  (* lines an agent's result keeps *)
            | "agent-summary"                             (* a failure summary for agents *)
            | "reuse"                                     (* a trusted receipt may stand in for the run *)
            | "problems" "(" StringLit { "," ProblemsArg } ")"  (* parse the output for agents *)
            | "service" "(" ServiceArg { "," ServiceArg } ")"   (* a process agents start and stop *)
            | "affected" [ "(" StringLit { "," AffectedArg } ")" ]  (* run what a change reaches *)
            | "applies" "(" StringLit ")"                (* applies the named task's stored plan *)
            | "cache" "(" "inputs" "=" List [ "," "outputs" "=" List ] ")" ;
AllowPred   = Name "=" StringLit ;               (* a parameter and the one value an agent may run with *)
PlanArg     = Name "=" StringLit ;               (* file, summary, tool, expires: each at most once *)
OutputArg   = Name "=" StringLit ;               (* head, tail: each at most once, tail required, 1 to 10000 lines *)
ProblemsArg = Name "=" StringLit ;               (* format, report: each at most once; the first string is the adapter *)
ServiceArg  = Name "=" StringLit ;               (* ready, timeout: each at most once, ready required *)
AffectedArg = Name "=" StringLit ;               (* packages: once, required by the "go" adapter *)

(* ---- Expression sublanguage (Pratt-parsed; total, non-Turing-complete) ---- *)
Expr        = Conditional | Concat ;
Conditional = "if" Expr CmpOp Expr "{" Expr "}"
              { "else" "if" Expr CmpOp Expr "{" Expr "}" }
              "else" "{" Expr "}" ;
Concat      = Primary { ("+" | "/") Primary } ;   (* "+"=concat, "/"=path-join *)
Primary     = StringLit | FuncCall | VarRef | "(" Expr ")" ;
FuncCall    = Name "(" [ Expr { "," Expr } ] ")" ;
VarRef      = Name ;
CmpOp       = "==" | "!=" | "=~" ;                (* =~ = regex match *)

StringLit   = "'" { ch } "'" | "\"" { ch } "\""
            | "'''" { ch } "'''" | "\"\"\"" { ch } "\"\"\"" ;  (* triple = de-dented *)
Name        = letter { letter | digit | "_" | "-" } ;
```

## Parameter type annotations (spec 023)

`TypeAnno` has lexical side conditions the EBNF cannot express: the `:` must be
**offset-adjacent** on both sides (`env:enum(...)`, never `env : enum`), and an
`EnumValues` list must be adjacent to its kind name (a spaced `(` after the
parameter list is the executor clause). A spaced colon is always the task-header
colon, so every pre-023 spaced form keeps its meaning. Kind names are contextual
keywords — `string` remains a valid task/parameter/variable name elsewhere.
Unknown kind names are a semantic error (RUNE2012); malformed value lists are a
parse error (RUNE1006).

One narrow re-parse ships under the constitution v1.1.0 backward-compat
exception: a legacy **unspaced** header like `deploy env:build` now reads its
only colon as an annotation and fails RUNE1005 with the exact fix ("add a
space: `env: build`"); an annotated kind that shadows a task name draws the
RUNE2016 warning. The canonical formatter has only ever emitted the spaced
form.

## Backward compatibility

Breaking changes to Runefile semantics are opt-in per file via a version pragma:

```rune
set rune_version := "1"
```

The default interpretation never changes under a user without such a pragma
(Constitution Governance / FR-033).

## Minimum Rune version

A project can pin the minimum Rune **binary** release it requires — distinct from
`rune_version`, which pins the Runefile *language* version:

```rune
set minimum_version := "0.8.0"
```

The value must be a static string literal holding a single valid semantic version
(`MAJOR.MINOR.PATCH`, optionally with a `-prerelease`/`+build` suffix); it means
"requires Rune ≥ this version". Before imports are spliced, before analysis, and
before any task runs, Rune compares the installed version (SemVer 2.0.0
precedence) and refuses an older binary with an actionable diagnostic, executing
nothing. Only the **root** Runefile's `minimum_version` is effective — an imported
file cannot impose or relax it. A non-static or non-semver value is a static
error. Ranges are not supported. Use `rune --ignore-version` to bypass the check
(it prints a warning) and `rune version --check` to report compatibility.

## Secret masking settings

Two list-valued settings control output masking (values of sensitive variables
are replaced with `***` in everything Rune emits — task output, echoed
commands, status lines, and MCP tool results):

```rune
set secrets := ["DEPLOY_CFG", "UPLOAD_URL"]   # extra names whose values are masked
set unmasked := ["OAUTH_METHOD"]              # exempt from the built-in name patterns
```

Both take a list of static string elements naming environment variables.
Masking itself is always on: variables whose names contain `TOKEN`, `SECRET`,
`PASSWORD`, `PASSWD`, `APIKEY`, `API_KEY`, `PRIVATE_KEY`, `ACCESS_KEY`,
`CREDENTIAL`, or `AUTH` (case-insensitive) are masked automatically; `secrets`
adds names the patterns miss, `unmasked` exempts false positives. Listing the
same name in both is a static error citing both spans. A listed name absent
from the environment is inert. See the
[secret masking guide](how-to/secret-masking.md) for semantics and limits.

## Receipts setting

One boolean setting turns on signed execution receipts:

```rune
set receipts
```

With it, every task Rune runs in run mode, from the command line, `rune ci run` or an
agent's tool call, writes a signed receipt to `.rune/receipts/`. Like the other boolean
settings it is written bare. Without it nothing is recorded. See
[Receipts](how-to/receipts.md).

## Reuse attribute

`[reuse]` takes no argument. It is the author's statement that the task's result depends
only on the files git does not ignore, its arguments, and Rune's version, OS and
architecture. With `--reuse-key FILE` on the command line, Rune may then skip the task when
a receipt signed by a key in FILE shows it passed recently on exactly these files. Without
the flag it changes nothing.

```rune
set receipts

# Run the tests.
[reuse]
test:
    go test ./...
```

`[reuse]` cannot be combined with `[confirm]`, `[plan]`, `[applies]` or `[network]`, or be
used on an `agent` task, and a task has at most one (`RUNE2022`). `[reuse(...)]` with an
argument is a syntax error. See
[Reuse evidence in CI](how-to/receipts.md#reuse-evidence-in-ci).

## Service attribute

`[service(ready="URL")]` and `[service(ready="URL", timeout="DURATION")]` make a task a
service, which agents start, check, read and stop over MCP with four tools. `ready` is the
`http` URL whose answer from 200 to 399 means the service is ready; its host is `localhost`,
an address in `127.0.0.0/8` or `[::1]`. `timeout` is how long a start waits for it, a Go
duration from `1s` to `10m`, `60s` when absent. Both are named; a positional value is an
error.

```rune
[service(ready="http://localhost:3000/health", timeout="30s")]
dev:
    go run ./server.go
```

A task has at most one `[service]`. The attribute cannot be combined with `[cache]`,
`[reuse]`, `[plan]`, `[applies]`, `[context]`, `[agent-output]`, `[agent-summary]` or
`[problems]`, and a service task cannot have an `agent` body or `&&` and `||` hooks, be a
dependency or a hook of another task, or depend on another service task (`RUNE2024`). On the
command line it changes nothing. See [Service tasks](mcp.md#service-tasks).

## Affected attribute

`[affected]` gives agents the tool `T__affected`, which runs the task only where the files
changed since HEAD reach it. `[affected("go", packages="NAME")]` names an adapter, `go` the
only one, and the parameter that holds the Go packages the body tests; `rune affected` and
the tool then run only the packages the change reaches. The adapter is the first argument
and positional; `packages` is named and required with it. A list of arguments without an
adapter is a parse error.

```rune
[affected("go", packages="pkgs")]
[cache(inputs=["**/*.go", "go.mod", "go.sum"])]
test pkgs:raw="./...":
    go test {{pkgs}}
```

A task has at most one `[affected]`. `NAME` must be a parameter of the task, the task cannot
be a `[service]` or apply a plan (`[applies]`), no parameter may be named `base` or `dryRun`, and `T__affected` must not be
another tool's name (`RUNE2025`). See [Run what a change affects](how-to/affected.md).

## Verify attribute

`[verify("COMMAND")]` and `[verify("COMMAND", timeout="DURATION")]` give a task a shell command
that must exit 0 after the body did, for the task to succeed. The command is the first argument
and positional; `{{...}}` in it is resolved as in a body. `timeout` is a Go duration from `1s`
to `10m`, `1m` when absent.

```rune
[verify("curl -sf --max-time 5 https://{{env}}.example.com/health", timeout="30s")]
deploy env:enum("staging", "production"):
    ./scripts/deploy.sh {{env}}
```

A task has at most one `[verify]`, and the attribute cannot be combined with `[service]` or
`[plan]` (`RUNE2026`). See [Check a task's result](how-to/verify.md).

## Secret attribute

`[secret("NAME", from="PROVIDER:REFERENCE")]` gives a task's body and its `[verify]` check the
variable `NAME`, fetched when the task runs. Both values are fixed text: `{{...}}` is an error.

```text
aws-sso:PROFILE                                   NAME must be AWS_PROFILE
vault:PATH#FIELD
op://VAULT/ITEM/[SECTION/]FIELD
gcp-sm:projects/PROJECT/secrets/SECRET/versions/VERSION
```

A task can have more than one `[secret]`. A variable has one source: it cannot also be set by
`[env]` or another `[secret]`. The attribute cannot be combined with `[service]` or an `(agent)`
body (`RUNE2027`). See [Give a task a credential](how-to/secrets.md).

## MCP output limit setting

One string-valued setting caps the task output a tool result returns to an
agent:

```rune
set mcp_output_limit := "256KiB"
```

```text
size := DIGITS [ "B" | "KiB" | "MiB" ]
```

The value is a whole number of bytes, or a count of `KiB` (1,024 bytes) or
`MiB` (1,048,576 bytes), with the unit written right after the digits and
spelled exactly. It must be from `1KiB` to `1024MiB`. Any other value is
rejected with a diagnostic at the value before any task runs. The limit applies to
stdout and to stderr separately, on `rune mcp`, `rune serve`, and the endpoint
an agent task opens; `rune mcp --output-limit` overrides it for one server.
Without the setting the limit is `64KiB`. Tasks run from the command line are
not affected. See [Output limit](mcp.md#output-limit).
