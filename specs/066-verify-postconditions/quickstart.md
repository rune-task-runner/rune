# Quickstart: validating `[verify]`

Build in Docker (`docker compose run --rm test go build -buildvcs=false -o .rune/rune ./cmd/rune`), then use this
Runefile:

```rune
[verify("test {{env}} = prod", timeout="2s")]
deploy env: && after || diagnose
    @echo deployed {{env}}

after:
    @echo after

diagnose:
    @echo "phase=$RUNE_FAILED_PHASE code=$RUNE_FAILED_EXIT_CODE"
```

| Run | Expect |
|---|---|
| `rune deploy prod` | `deployed prod`, `after`, exit 0 |
| `rune deploy staging` | `deployed staging`, `phase=verification code=1`, no `after`, exit 1, and the message of [cli.md](contracts/cli.md) |
| `rune --dry-run deploy prod` | `would run: deploy`, `would verify: deploy`, nothing else |
| check `sleep 60` | exit 1 within seconds, `timed out after 2s` |

The automated scenarios are `test/integration/verify_*_test.go`:
`docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./test/integration -run Verify`.
