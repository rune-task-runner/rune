# Contract: receipts, verify, reuse, audit

## Receipts

With `set receipts`, the receipt of every task invocation that ran because it was a selected
candidate gains `selection`. Prerequisites and hooks of a candidate keep ordinary receipts:
they ran as in any run.

```json
"selection": {
  "base": {"kind": "head", "rev": "", "commit": "4f1c..."},
  "reasons": ["input"],
  "packages": ["./internal/lexer", "./internal/parser"],
  "scope": ["./..."]
}
```

`packages` and `scope` are present only when a Go candidate ran a subset of its scope. The
receipt's `args` show the arguments the run received, which for a subset include the
selected packages.

## `rune verify`

| Receipt | Counts as evidence | Reason in the report |
|---|---|---|
| no `selection` | as today | as today |
| `selection` without `packages` | yes, as any passing run | as today |
| `selection` with `packages` | no | `subset`: `a run of some of the task's packages, not evidence that the task passes` |

## Reuse

A receipt whose `selection` has `packages` is never reused. Other receipts are matched as
today.

## Audit log

The call record of a `T__affected` call:

```json
"affected": {"base": "HEAD", "dryRun": false, "unit": "packages", "ran": 3, "of": 41, "fallback": ""}
```

`fallback` is the code of an `all` fallback or of a whole-scope Go reason, else empty.

## `rune log`

A `T__affected` call is listed under its tool name (as service tools are), with a detail line:

```text
  affected: ran 3 of 41 packages since HEAD
  affected: dry run, would run 2 of 3 tasks since main
  affected: ran 2 of 2 tasks since HEAD (runefile)
```

`rune log --json` carries the `affected` object as recorded.
