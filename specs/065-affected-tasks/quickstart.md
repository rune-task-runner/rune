# Quickstart: validating `rune affected`

Every command runs in Docker, as the project's tests do. Build the binary in the test
container first:

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test sh -c 'go build -o /tmp/rune ./cmd/rune && /tmp/rune version'
```

The scenarios below use a scratch repository made inside the container. Each names the
spec item it proves and the contract that gives the expected output.

## 1. Task-level selection (US1, US2; contracts/cli.md, report.md)

```sh
mkdir /tmp/p && cd /tmp/p && git init -q && git config user.email t@t && git config user.name t
mkdir web api
printf 'console.log(1)\n' > web/app.js
printf 'package api\n' > api/api.go
cat > Runefile <<'EOF'
[cache(inputs = ["web/**"])]
web-test:
    @echo web

[cache(inputs = ["api/**"])]
api-test:
    @echo api

[cache(inputs = ["**/*.js"])]
lint:
    @echo lint

test: web-test api-test
EOF
git add -A && git commit -qm init
printf 'console.log(2)\n' > web/app.js
/tmp/rune affected --dry-run web-test api-test lint
/tmp/rune affected test
```

Expected: the preview lists `web/app.js` (unstaged), `run web-test`, `run lint`,
`skip api-test: no input changed`; the run of the group `test` prints `web` only.

## 2. Preview changes nothing (US2, SC-004)

```sh
cd /tmp/p && git status --porcelain=v1 -z | sha256sum; sha256sum .git/index
/tmp/rune affected --dry-run --json test > /tmp/a.json
/tmp/rune affected --dry-run --json test > /tmp/b.json
git status --porcelain=v1 -z | sha256sum; sha256sum .git/index
jq 'del(.selectionMs)' /tmp/a.json > /tmp/a2; jq 'del(.selectionMs)' /tmp/b.json > /tmp/b2; cmp /tmp/a2 /tmp/b2
```

Expected: the hashes before and after match, `cmp` prints nothing.

## 3. Uncertainty runs more (US3; contracts/report.md reason codes)

| Setup | Command | Expected |
|---|---|---|
| remove `[cache]` from `api-test`, then commit | `rune affected --dry-run api-test` | `run api-test: declares no inputs` |
| `echo '# note' >> Runefile` | `rune affected --dry-run test` | every task runs: `the Runefile changed` |
| `--base nope` | `rune affected --dry-run --base nope test` | every task runs: `base-unresolved` |
| `mkdir /tmp/q && cp /tmp/p/Runefile /tmp/q/` | `rune affected -f /tmp/q/Runefile --dry-run test` | every task runs: `no-repository` |
| `echo 'web/gen.js' > .gitignore; touch web/gen.js` | `rune affected --dry-run web-test` | `run web-test: an input is ignored by git: web/gen.js` |

## 4. Branch comparison and odd paths (US5)

```sh
cd /tmp/p && git commit -qam work && git switch -qc feature
git mv web/app.js web/main.js && printf 'x' > 'api/a b.go' && git add -A && git commit -qm rename
git switch -q main && printf 'y\n' > api/api.go && git commit -qam main-moves && git switch -q feature
/tmp/rune affected --dry-run --base main web-test api-test
```

Expected: `web/app.js` (deleted) and `web/main.js` (added) from `commit`, `"api/a b.go"`
quoted; `api/api.go` is not listed (it changed on `main` after the branch left it).

## 5. Go packages (US4; contracts/go-adapter.md)

`docs/examples/affected-go` holds a module with packages `a`, `b` (imports `a`), `c` (its
tests import `b`) and `d`. Copy it to a scratch repository and commit:

```sh
cp -r docs/examples/affected-go /tmp/g && cd /tmp/g && git init -q && git add -A && git -c user.email=t@t -c user.name=t commit -qm init
echo '// x' >> a/a.go && /tmp/rune affected --dry-run test
echo '// y' >> go.mod && /tmp/rune affected --dry-run test
```

Expected: first `3 of 4 packages`: `./a` (changed), `./b` (imports `./a`), `./c` (tests
import `./b`); then the whole scope with `go-module-file`.

## 6. MCP agreement (US6, SC-005)

Covered by `test/integration/affected_test.go`: it starts `rune mcp` on the fixture, calls
`test__affected` with `dryRun`, and compares `structuredContent.affected` with
`rune affected --dry-run --json test`, ignoring `selectionMs`.

## 7. Records (US7)

With `set receipts` in the Go fixture's Runefile, run `rune affected test` after the change
to `a/a.go`, then `rune verify HEAD test`. Expected: the receipt has `selection.packages`;
verify reports `subset` and exits 1.

## 8. Timing (US8, SC-008)

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test -tags affectedbench -run TestAffectedTiming -v ./test/integration/
```

Expected: a Markdown table with, per case, the selection time, the packages run, and the
end-to-end times of `rune affected test` and `rune test`. The published table in
`docs/how-to/affected.md` comes from this command.

## Test suites

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./...
docker compose run --rm -e GOFLAGS=-buildvcs=false -e CGO_ENABLED=1 test go test -race ./...
docker compose run --rm -e GOFLAGS=-buildvcs=false test-sandbox go test -run Affected ./internal/cli/ ./test/integration/
```
