# Contract: What Each Adapter Reads

Every adapter but pytest reads both streams of its task's body, each on its own, after
masking and after terminal escape sequences are removed; pytest prints its report on stdout,
and only stdout is read. A line is the bytes up to a line feed, a trailing
carriage return removed; at most 65,536 bytes of it are read. Paths are published as research
R11 says. A line or column below 1 is no value.

The tool versions the recordings were made with are listed in
`internal/problems/testdata/recorded/VERSIONS`; the docs repeat them.

## go

Commands: `go build`, `go vet`, `go test`, with or without `-v`. `format="json"` reads
`go test -json` (the author adds `-json`; Rune adds nothing).

| Form | Problem |
|---|---|
| `# PKG` / `# [PKG]` | sets the package of the compiler lines that follow; ` [PKG.test]` removed. go vet prints no header before each package's findings, so the header names only a file in that package's directory when the module maps it |
| `FILE.go:LINE:COL: MESSAGE` in column 1 | error, file, line, column, message, package |
| `FILE.go:LINE: MESSAGE` in column 1 | error, file, line, message, package |
| tab-indented lines after a compiler line | joined to its message |
| `--- FAIL: NAME (...)` | the test `NAME` failed |
| indented `FILE.go:LINE: MESSAGE` under a test | error, file (research R10), line, message, test, package |
| lines indented deeper under it | joined to its message |
| `panic: MESSAGE` in column 1 | error, message `panic: MESSAGE`, test when one is running, no location |
| a failed test with no location and no failed subtest | error, `test failed`, test, package, no location |
| `FAIL\tPKG...`, `ok  \tPKG...` | sets the package of the problems since the previous package line |
| a failed package with no other problem | error, `package failed` (plus ` [build failed]` or ` [setup failed]`), package |

JSON: see research R9. Warnings: `no go test -json events were found; run go test with -json,
or remove format="json"`; `N lines that start with "{" are not go test -json events`.

Not read: stack traces, benchmark output, coverage lines, `go test -fuzz` corpus output,
`go.work` workspaces for test locations.

## tsc

Commands: `tsc`, `tsc --noEmit`, with or without `--pretty`.

| Form | Problem |
|---|---|
| `FILE(LINE,COL): error TSNNNN: MESSAGE` | error, file, line, column, code, message |
| `FILE:LINE:COL - error TSNNNN: MESSAGE` | the same, pretty form |
| `error TSNNNN: MESSAGE` | error, code, message, no location |
| `warning` / `message` in place of `error` | severity warning / info |
| lines indented by 2 or more spaces before the first empty line | joined to the message |

Not read: code frames, related information, the `Found N errors` footer, `--watch` output,
`--build` progress lines.

## eslint

Text: the default `stylish` formatter. JSON: `eslint --format json` (or `-f json`).

| Form | Problem |
|---|---|
| a line in column 1 that is not a summary | the current file |
| `  LINE:COL  error\|warning  MESSAGE  RULE` | severity, file, line, column, message, code `RULE` (absent for a parse error) |
| JSON `messages[]` of each `filePath` | severity 2 error, 1 warning; `ruleId` as code; `line`, `column` |

Warnings: `no ESLint JSON was found on stdout; run eslint with --format json, or remove
format="json"`; `the output is not ESLint JSON: ...`; `the ESLint JSON passed 4194304
bytes; problems after that point are not listed`.

Not read: other formatters (`compact`, `unix`, `checkstyle`, ...), `--format json-with-metadata`
metadata, fix suggestions.

## pytest

Text: default tracebacks (`--tb=auto`, `long`, `short`) and the short test summary
(`-ra`/default `-rfE`). Report: `report="PATH"` reads the JUnit XML of `--junitxml=PATH`.

| Form | Problem |
|---|---|
| a `___ NAME ___` block in `FAILURES` / `ERRORS` | error, message from its `E` lines, file and line and code from its last `FILE:LINE: NAME` line |
| `FAILED NODEID - MESSAGE` | sets the test of the matching block to `NODEID`, or is a problem of its own |
| `ERROR PATH - MESSAGE` (no `::`) | error, file `PATH`, message (a collection error) |
| JUnit `testcase` with `failure` or `error` | error, message from the `E` lines of its text (from `message` when it has none), file, line and code from its text, test `classname.name` |

Warnings: `the report build/junit.xml was not written during this run; run pytest with
--junitxml=build/junit.xml, or remove report="build/junit.xml"`; `the report ... is not a
regular file inside the project`; `the report ... is not valid JUnit XML: ...`; `the report
... passed 4194304 bytes; problems after that point are not listed`.

Not read: `--tb=line`, `--tb=native`, `--tb=no`, plugins' report formats, passing or skipped
tests.

## tofu

Commands: `tofu validate`. `format="json"` reads `tofu validate -json`.

| Form | Problem |
|---|---|
| `Error: SUMMARY` / `Warning: SUMMARY` block | severity, message `SUMMARY` or `SUMMARY: DETAIL` |
| `on FILE line N, in ...:` inside the block | file, line |
| source and box-drawing lines in the block | not read |
| JSON `diagnostics[]` | `severity`, `summary` and `detail`, `range.filename`, `range.start.line`, `range.start.column` |

Warnings: `no tofu validate -json output was found on stdout; run tofu validate with -json, or
remove format="json"`; `tofu validate -json format_version "2.0" is not supported (Rune reads
1.x)`; `the output is not tofu validate -json output: ...`.

Not read: other `tofu` commands, `tofu plan -json` streaming logs, Terraform (not tested).
