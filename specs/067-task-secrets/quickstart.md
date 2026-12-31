# Quickstart: Validate Task Secrets

Needs a built `rune` and stand-in provider programs, as the integration tests make them.

1. A stand-in `vault` on `PATH` prints
   `{"lease_id":"","data":{"password":"s3cret-value"}}` for `read`.
2. A Runefile with `[secret("DB_PASSWORD", from="vault:kv/app#password")]` on `show`, whose body is
   `@echo "$DB_PASSWORD"; @echo ${#DB_PASSWORD}`.
3. `rune show` prints `***` and `12`.
4. `rune --dry-run show` prints `would run: show` and the stand-in is not called.
5. Over MCP without an allowance, `show` is refused and the stand-in is not called. With
   `--allow-secret show=vault:kv/app#password` it prints `***` and `12`.
6. Edit the Runefile while the server runs: `show` is refused and names the restart.
7. A stand-in that prints `permission denied s3cret-value` and exits 2: the message says that access
   was denied, without the text.

Suites: `docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./...`, and service
`test-sandbox` for the real sandbox.
