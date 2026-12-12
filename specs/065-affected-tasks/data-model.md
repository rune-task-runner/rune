# Data Model: Run What a Change Affects

Types are named as they will be in Go; fields list what each holds. `internal/affected`
owns everything but the MCP types, which `mcpserver` owns.

## Baseline

What the change is measured against (R4).

| Field | Type | Meaning |
|---|---|---|
| `Kind` | string | `head`, or `merge-base` with `--base` |
| `Rev` | string | the revision given to `--base`; empty for `head` |
| `Commit` | string | the commit compared with: HEAD, or the merge base |
| `Head` | string | the commit of HEAD; empty when HEAD has no commit |

## Change

One changed path (R3).

| Field | Type | Meaning |
|---|---|---|
| `Path` | string (bytes) | relative to the project root, forward slashes; exact bytes |
| `Kind` | string | `added`, `modified`, `deleted`, `type-changed`, `submodule` |
| `Origins` | []string | `commit`, `index`, `worktree`, `untracked`; sorted, one or more |
| `Outside` | bool | the path is in the repository but outside the project |

A rename gives two changes (`deleted` and `added`); a copy gives one (`added`). A path
changed in several parts is one change with every origin; its kind is that of the latest
part (worktree over index over commit). A submodule change stands for every path under it
and matches a pattern whose literal prefix lies on its branch (research R6). A change under
`.rune/` matches no input.

**Validation**: the reader rejects records it cannot parse (R3), which makes the whole
selection fall back with `git-failed`.

## ChangeSet

| Field | Type | Meaning |
|---|---|---|
| `Baseline` | Baseline | |
| `Changes` | []Change | sorted by path bytes |
| `Fallback` | *Reason | set when the change could not be read (an `all` reason of R10) |

## Inputs

What a task in a closure declares, evaluated for its arguments (R6).

| Field | Type | Meaning |
|---|---|---|
| `Patterns` | []string | the evaluated input patterns |
| `Unknown` | *Reason | `no-inputs`, `inputs-error`, `outside-input` or `ignored-input` |

## Node

A task invocation in a closure.

| Field | Type | Meaning |
|---|---|---|
| `Name` | string | the task's user-visible name (`web::test`) |
| `Key` | string | name plus the canonical argument key, as the scheduler's memo |
| `Inputs` | Inputs | |
| `Edges` | []Key | dependencies, `&&` hooks, `\|\|` hooks it calls, in that order |

## Candidate

A task invocation put up for selection (R8).

| Field | Type | Meaning |
|---|---|---|
| `Node` | Key | |
| `Group` | string | the named group it came from; empty for a named task |
| `Go` | *GoAdapter | set when the task has `[affected("go", packages=...)]` |
| `Closure` | []Key | every node its run includes, itself first |

`GoAdapter`: `Param` (the parameter's name), `Variadic` (bool), `Scope` ([]string, the
parameter's value split into patterns), `Dir` (the task's working directory), `Env` (the
task's environment).

## Decision

| Field | Type | Meaning |
|---|---|---|
| `Candidate` | Key | |
| `Run` | bool | |
| `Reasons` | []Reason | sorted by code, then path |
| `Packages` | *PackageSelection | for a Go candidate that runs |

## Reason

| Field | Type | Meaning |
|---|---|---|
| `Code` | string | a code of R10 or R12 |
| `Path` | string | the changed path, for `input` and `changed` |
| `Pattern` | string | the input pattern it matched, for `input` |
| `Via` | string | the task of the closure the reason came through, when not the candidate |
| `Package` | string | the package, for Go reasons |
| `Detail` | string | the cause in words (Git's or go's message, cut to one line) |

## PackageSelection

| Field | Type | Meaning |
|---|---|---|
| `Scope` | []string | the patterns of the parameter |
| `ScopeSize` | int | packages the scope names |
| `Packages` | []Package | selected, by import path; empty when `Whole` |
| `Whole` | bool | the whole scope runs |
| `WholeReason` | *Reason | why the whole scope runs |

`Package`: `ImportPath`, `Arg` (what the parameter receives: `./internal/lexer`), `Reasons`
(`changed: PATH`, `imports PKG`, `tests import PKG`).

## Report

The one value every surface renders (R15).

| Field | Type | Meaning |
|---|---|---|
| `Baseline` | Baseline | |
| `Changes` | []Change | |
| `Fallback` | *Reason | an `all` fallback, if any |
| `Decisions` | []Decision | in run order |
| `Ran`, `Of` | int | candidates (or packages, for one Go candidate) run, out of how many |
| `Unit` | string | `tasks` or `packages` |
| `SelectionMs` | int64 | how long the selection took; the only field that varies between identical runs |
| `DryRun` | bool | |

**State**: a report is built once per `rune affected` or `T__affected` call, before anything
runs, and not changed after.

## Receipt selection (`receipt.Selection`)

On a receipt of a candidate's run under selection (R17).

| Field | Type | Meaning |
|---|---|---|
| `Base` | object | `{kind, rev, commit}` |
| `Reasons` | []string | the reason codes |
| `Packages` | []string | the packages the run received; only for a subset |
| `Scope` | []string | the original patterns; only for a subset |

`rune verify` reason `subset` when `Packages` is set. Reuse skips such receipts.

## Audit (`audit.Affected`, `mcpserver.AuditAffected`)

On the call record of `T__affected` (R18).

| Field | Type | Meaning |
|---|---|---|
| `Base` | string | `HEAD`, or the revision given |
| `DryRun` | bool | |
| `Unit` | string | `tasks` or `packages` |
| `Ran`, `Of` | int | |
| `Fallback` | string | the code of an `all` or whole-scope fallback, if any |

## MCP

- `mcpserver.AffectedInfo` on `TaskInfo.Affected`: `Adapter` (`""` or `go`). Nil: no
  companion tool.
- `mcpserver.AffectedRequest`: `Task`, `Args`, `Lists`, `Base`, `DryRun`, `Approve`,
  `Approver` (as `ServiceRequest`).
- `mcpserver.AffectedResult`: `Result` (the task's, zero for a dry run), `Report`
  (`json.RawMessage`), `Summary` (the first text line), `Audit` (`AuditAffected`).
