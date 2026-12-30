# Contract: cache records and receipts

- A record is written only after the check passed, and removed when a check failed.
- A receipt of a run whose check ended has:

```json
"status": "failed",
"exitCode": 22,
"verification": {"outcome": "failed", "exitCode": 22}
```

- After a cache hit or a reuse: `cached` when the check passed, `failed` when it did not, with
  `related.reuses` in both.
- `timed-out` and `error` have no exit code in `verification`; the receipt's own is 1.
- `rune verify` and `--reuse-key` accept what they accepted: a `passed` receipt of the same
  definition, which includes `[verify]`.
