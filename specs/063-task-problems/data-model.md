# Data Model: Structured Problems from Task Output

Nothing is stored. Every value lives for one call.

## `ast.ProblemsSpec` (Runefile)

Read from `[problems("ADAPTER", format="F", report="PATH")]` by `(*ast.Task).Problems()
(ProblemsSpec, bool)`.

| Field | Rule |
|---|---|
| `Adapter` | one of `go`, `tsc`, `eslint`, `pytest`, `tofu` |
| `Format` | `text` (default) or `json`; `json` only for `go`, `eslint`, `tofu` |
| `Report` | only for `pytest`; the rule of `[plan]` paths (`ast.PlanPathError`): not empty, relative, forward slashes, no drive prefix, no `..` element |

`ast.ProblemAdapters` lists each adapter with its formats and whether it takes `report`. The
analyzer and the runtime read the same table. At most one `[problems]` per task (RUNE2023).

## `problems.Run` (one parsed body run)

Created by `problems.Start(spec, env)` before the body starts; finished once by
`Finish(failed bool) Report` after the body returned and the masking taps were flushed.

| Field | Meaning |
|---|---|
| `mu` | guards everything below: stdout and stderr are written concurrently |
| `stdout`, `stderr` | a line reader each, with its own adapter state |
| `doc` | the stdout capture for a document format, at most 4 MiB |
| `report` | the report file's path inside the project, and its state and a hash of its content before the body |
| `problems` | at most 100, in the order found, without equivalent duplicates |
| `found` | problems recognised, including those over the bound, each distinct one once (past 1,000 over the bound, repeats may count again) |
| `warnings` | at most 5 distinct texts, in the order first raised |
| `incomplete` | a reason the list may be missing problems was seen |
| `tail` | the last 2 KiB of both streams, in the order written |

Invariants: memory held is at most 2 × 64 KiB of line buffer, 4 MiB of document, 100 problems
of bounded fields, pending Go test locations (at most 100), and 2 KiB of tail. `Write` always
returns `len(p), nil`.

## `problems.Env`

| Field | Meaning |
|---|---|
| `Dir` | the absolute directory the body ran in |
| `Root` | the absolute directory of the Runefile |
| `Mask` | masks the load's secrets in report-file text |

Paths are compared with the host's `filepath`, whose `Rel` ignores case on Windows.

## `problems.Problem`

| Field | Required | Meaning |
|---|---|---|
| `Message` | yes | the tool's message; joined lines keep their line feed |
| `Severity` | yes | `error`, `warning`, `info` |
| `File` | no | published path (research R11) |
| `Line`, `Column` | no | 1-based as printed; column only with a line, line only with a file |
| `Code` | no | `TS2322`, `no-unused-vars`, `AssertionError` |
| `Package` | no | Go import path |
| `Test` | no | Go test name, pytest node id, or JUnit `classname.name` |

## `problems.Report`

| Field | Meaning |
|---|---|
| `Adapter`, `Format` | as configured |
| `Version` | the adapter's parser version, `1` |
| `Problems` | the kept problems |
| `Found` | recognised problems |
| `Complete` | no reason for incompleteness was seen and `Found == len(Problems)` |
| `Warnings` | the warnings |
| `Fallback` | the tail, cut to the last 20 lines, when the report is incomplete or the body failed with no error-severity problem |

## `mcpserver.Problem` and `mcpserver.ProblemReport` (public)

`Problem` is `problems.Problem` plus `Adapter` and `Task`, with JSON names `message`,
`severity`, `adapter`, `task`, `file`, `line`, `column`, `code`, `package`, `test`.

`ProblemReport`:

| Field | JSON | Set by |
|---|---|---|
| `Task` | `task` | engine |
| `Adapter` | `adapter` | engine |
| `Format` | `format` | engine |
| `Version` | `version` | engine |
| `Found` | `found` | engine (raised to at least the number of problems it gives) |
| `Listed` | `listed` | server: problems of this report in the result's list |
| `Complete` | `complete` | engine, then false when the server left one out |
| `Warnings` | `warnings` | engine, bounded by the server |
| `Fallback` | `fallback` | engine, bounded by the server |
| `Problems` | not in JSON | engine; the server moves them to the flat list |

## `mcpserver.Problems` and `mcpserver.Result` (extended)

`Problems{Reports []ProblemReport, Omitted int}` holds the reports of a call; `Omitted`
counts those the server left out past the first 20.

| Field | New | Meaning |
|---|---|---|
| `Problems` | yes | `*Problems`; nil when no task of the call was parsed. A pointer, so `Result` stays comparable with `==` as embedders may use it |

## The bounded result

`capResult` replaces `Result.Problems` with a bounded copy (`boundProblems`): every field
sanitised and cut (research R18), severities outside the set made `error`, locations made
consistent, at most 20 reports and 100 problems kept in the reports' order, `Listed`,
`Found`, `Complete` and `Omitted` set, and a warning added to each report that lost problems to the bound. A `Problems` with no report becomes nil. The text section and the structured
fields `problems` (the reports' problems, flattened) and `problemReports` are rendered from
it.

## States of a report

```text
body starts ──> Run.Start (report file state recorded)
body writes ──> lines parsed as they arrive; documents captured
body returns ─> taps flushed ──> Run.Finish:
                  last lines read, pending Go tests resolved,
                  document decoded, report file read,
                  fallback decided ──> Report
call ends ────> reports ordered (R19) ──> Result.Problems ──> capResult ──> text + structured
```
