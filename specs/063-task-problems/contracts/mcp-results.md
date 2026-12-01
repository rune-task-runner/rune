# Contract: Tool Results with Problems

Extends [spec 044](../../044-mcp-structured-results/contracts/mcp-results.md) and
[spec 057](../../057-agent-output-policy/contracts/mcp-results.md). A call in which no task
with `[problems]` ran its body gets exactly the results those contracts define.

## Text shape

```text
<stdout, kept>
<stderr, kept>
[exit N]
[failure summary - from rune]          only with [agent-summary] and N != 0
...
[problems - from rune]                 only when a task with [problems] ran its body
...
[fix suggestion - from Runefile || failure hooks]   only when a || hook printed something
...
```

The problems section starts on the line after the line before it and has no final line feed.

## The problems section

For each report, in order:

```text
<task>: <adapter> <format>, <found> problem[s][, <listed> listed][, incomplete]
warning: <warning>                 one line per warning
<problem>                          its problems in the list, while fewer than 20 were shown
```

`, <listed> listed` appears when `listed` differs from `found`. A problem is:

```text
[<file>[:<line>[:<column>]]: ]<severity>: <first line of message>[ [<code>]][ (<identity>)]
    <next line of message>         one line, indented by 4 spaces, per further line
```

`<identity>` is `test <test>`, `package <package>`, or both joined by `, `. After the last
report, when problems of the list were not shown: `[<n> more problem[s] not shown]`; then,
when reports were left out past the first 20: `[<n> more report[s] left out, with their
problems]`.

Example:

```text
[exit 1]
[problems - from rune]
test: go text, 2 problems
internal/parse/parse_test.go:12: error: want 2, got 3 (test TestParse, package example.com/app/internal/parse)
internal/parse/parse.go:8:2: error: undefined: tokenz (package example.com/app/internal/parse)
lint: eslint json, 0 problems, incomplete
warning: the output is not ESLint JSON: invalid character 'O' looking for beginning of value
```

## Structured content

Two optional properties join the output schema of every tool:

```json
"problems": {
  "type": "array",
  "description": "Present when a task with [problems] ran in this call: the problems its output reported, at most 100, in the order of problemReports. Empty when none was found; an empty list does not mean the run succeeded.",
  "items": {
    "type": "object",
    "properties": {
      "message":  {"type": "string"},
      "severity": {"type": "string", "enum": ["error", "warning", "info"]},
      "adapter":  {"type": "string"},
      "task":     {"type": "string"},
      "file":     {"type": "string"},
      "line":     {"type": "integer", "minimum": 1},
      "column":   {"type": "integer", "minimum": 1},
      "code":     {"type": "string"},
      "package":  {"type": "string"},
      "test":     {"type": "string"}
    },
    "required": ["message", "severity", "adapter", "task"],
    "additionalProperties": false
  }
},
"problemReports": {
  "type": "array",
  "description": "Present with problems: one report for each run of a task with [problems] in this call, at most 20.",
  "items": {
    "type": "object",
    "properties": {
      "task":     {"type": "string"},
      "adapter":  {"type": "string"},
      "format":   {"type": "string"},
      "version":  {"type": "integer"},
      "found":    {"type": "integer"},
      "listed":   {"type": "integer"},
      "complete": {"type": "boolean"},
      "warnings": {"type": "array", "items": {"type": "string"}},
      "fallback": {"type": "string"}
    },
    "required": ["task", "adapter", "format", "version", "found", "listed", "complete"],
    "additionalProperties": false
  }
},
"problemReportsOmitted": {
  "type": "integer",
  "description": "Present when more than 20 runs of tasks with [problems] were read: how many past the first 20 have no report here, and none of their problems in the problems field."
}
```

Every property carries a one-sentence description in the schema the server emits; the
descriptions are fixed text. No `$ref` is emitted.

Rules:

- `problems` and `problemReports` are present exactly when `Result.Problems` is not nil,
  `problems` possibly `[]`. `problemReportsOmitted` is present only when it is above 0.
- `problems` holds the problems of the reports in report order, at most 100. `listed` of a
  report is how many of its problems are in it. A report that lost a problem to the bound has
  `complete: false`.
- Each problem in the text section is the problem at the same position in `problems`.
- `exitCode` and `isError` are what they would be without the attribute.

## Bounds

Applied by the server, after the engine masked:

- In every string field, each control character other than tab becomes a space and each
  invalid UTF-8 sequence becomes U+FFFD; `message` and `fallback` keep their line feeds.
- Then each is cut (`boundField`, ` [cut N bytes]` marker): message 512, file 256, code 64,
  package 256, test 256, task 128, adapter and format 32, each warning 256; at most 5
  warnings; fallback 2,048 bytes, cut at its start after a `[cut N bytes]` line.
- `line` or `column` below 1 is removed; a column without a line, and a line without a file,
  are removed. A severity outside the set becomes `error`.
- Whole result: at most 20 reports, in order, the rest counted in `problemReportsOmitted`;
  `problems` at most 100 entries of at most about 1.5 KiB. A report that loses problems to
  that bound is incomplete, with the warning `a result lists at most 100 problems; N of this
  report's are left out`, in place of its fifth warning when it has five; the text section at most 20
  problems plus one header line and 5 warnings per report.

## Unchanged

- A call that parses no task: text and structured content byte for byte as before.
- A call that runs no task: an error result with text only.
- `isError` is `exitCode != 0`.
- The audit record of the call.
- The command line.
