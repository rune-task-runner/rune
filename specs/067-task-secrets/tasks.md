# Tasks: Give a Task Its Credentials at Run Time, Not the Agent

**Input**: Design documents from `/specs/067-task-secrets/`

**Tests**: required (constitution VI). In each phase the tests are written first and fail.

## Phase 1: Setup

- [X] T001 Amend `.specify/memory/constitution.md` to 1.6.0: Principle VII names the third source of secrets, with the sync impact report

## Phase 2: Foundational

**Purpose**: the attribute, the reference grammar and the growing mask set, which every story needs.

- [X] T002 [P] Test every form and every rejected form of a reference in `internal/secrets/ref_test.go`
- [X] T003 Implement `Ref` and `Parse` in `internal/secrets/ref.go`: `data-model.md` `Ref.Provider`, `data-model.md` `Ref.Path`, `data-model.md` `Ref.Field`
- [X] T004 [P] Test `Growing` and `Add` in `internal/mask/set_test.go` and `internal/mask/writer_test.go`: values split across writes, added while a writer runs, two copies apart, `unmasked` without effect (FR-019)
- [X] T005 Implement `Growing` and `Add` in `internal/mask/set.go`
- [X] T006 [P] Tests for the attribute in `internal/ast/secret_test.go`, `internal/analyzer/secret_test.go` and fixtures `testdata/corpus/secret.*`, `testdata/fmt/secret.*` (FR-001, FR-005)
- [X] T007 Implement `[secret]` in `internal/ast/secret.go`, `internal/ast/ast.go`, `internal/ast/dump.go`, `internal/parser/attribute.go`, `internal/formatter/formatter.go`, `internal/language/builtin.go` and `editors/vscode/syntaxes/runefile.tmLanguage.json`
- [X] T008 Implement `RUNE2027` in `internal/diag/codes.go` and `internal/analyzer/secret.go`: `data-model.md` `SecretSpec.Name`, `data-model.md` `SecretSpec.From`, and the combinations of `contracts/runefile-attribute.md`

**Checkpoint**: a Runefile with `[secret]` parses, formats and is checked.

## Phase 3: User Story 1 - A task gets its credential when it runs (P1)

**Goal**: the body and its check have the value; nothing else does.

**Independent Test**: a passing and a failing run of a task with a dependency and both hooks, stand-in providers, one holder.

- [X] T009 [P] [US1] Test each provider's command, answer and environment with a stand-in runner in `internal/secrets/fetch_test.go`: exact values, the AWS bundle, one read per Vault path, KV v1 and v2 (FR-002, FR-003, FR-004, FR-014)
- [X] T010 [US1] Implement the four providers in `internal/secrets/provider.go` and `Fetcher.Fetch` in `internal/secrets/fetch.go`: `data-model.md` `Credentials.Env`, `data-model.md` `Credentials.Drop`, `data-model.md` `Credentials.Values`
- [X] T011 [P] [US1] Engine tests in `internal/cli/secrets_test.go`: body and check have it, dependency, hooks and the process environment do not, a cache hit fetches only for a check and keeps its record when that fetch fails, a `[context]` hook, plan modes fetch nothing, a failed fetch runs no body and no `||` hook (FR-006, FR-007, FR-008, FR-013)
- [X] T012 [US1] Implement the credentials of a run in `internal/cli/secrets.go` and use them in `internal/cli/run.go` (`execute`, `executeTask`, `executeFailHook`, `runBodyTo`, `bodyEnv`) and `internal/cli/verification.go`

**Checkpoint**: `rune TASK` works for a person.

## Phase 4: User Story 2 - The operator decides what an agent's task may use (P1)

**Goal**: no allowance, no fetch.

**Independent Test**: calls with no, wrong and right allowances; count provider runs.

- [X] T013 [P] [US2] Tests in `internal/cli/secrets_mcp_test.go`: refusals direct, through a dependency and through a hook, policy and approval first with 0 fetches, a changed load, an `(agent)` endpoint, an agent's nested run (FR-010, FR-011, FR-012)
- [X] T014 [P] [US2] Tests of the option in `internal/cli/serve_test.go` and `cmd/rune/serve_test.go`
- [X] T015 [US2] Implement `--allow-secret` in `cmd/rune/serve.go`, `internal/cli/dispatch.go` and `internal/cli/serve.go`
- [X] T016 [US2] Implement the walk and the allowance of a load in `internal/cli/secrets.go`, `internal/cli/mcp.go`, `internal/cli/mcpreload.go` and `internal/cli/run.go`

## Phase 5: User Story 3 - No credential comes back (P1)

**Goal**: `***` on every surface.

**Independent Test**: search everything a call produces for the value.

- [X] T017 [P] [US3] Tests in `internal/cli/secrets_mcp_test.go`: both streams, a split value, failure summary, problems, fix suggestion, check output, receipt, error text, `unmasked`, two calls at once, a service's dependency (FR-019, SC-001)
- [X] T018 [P] [US3] Test the refused values and that no provider text appears in `internal/secrets/fetch_test.go` (FR-016, FR-020)
- [X] T019 [US3] Give each call and run that reaches a secret its own mask set in `internal/cli/mcp.go`, `internal/cli/service.go` and `internal/cli/run.go`; refuse values in `internal/secrets/fetch.go`

## Phase 6: User Story 4 - Failures and expiry are clear (P2)

- [X] T020 [P] [US4] Test every message of `contracts/providers.md` for each provider, the time limit, an expired answer, a program in the project and the stripped AWS identity in `internal/secrets/fetch_test.go` (FR-014, FR-015, FR-016, FR-017)
- [X] T021 [US4] Implement the classification, the time limit and the expiry in `internal/secrets/provider.go` and `internal/secrets/fetch.go`: `data-model.md` `lease.expires`

## Phase 7: User Story 5 - Leased credentials live as long as the task (P3)

- [X] T022 [P] [US5] Tests in `internal/secrets/lease_test.go`: renewed in time, stops when not extended, revoked after success, failure and cancellation, a half-finished fetch, failures as warnings, the provider environment and a time limit for both commands (FR-014, FR-018)
- [X] T023 [US5] Implement renewal and release in `internal/secrets/lease.go`: `data-model.md` `Credentials.leases`

## Phase 8: Polish and Cross-Cutting

- [X] T024 [P] Binary-level tests with stand-in programs in `test/integration/secrets_unix_test.go`: command line, MCP with and without the allowance, audit log and receipts searched for the value, a Runefile edit, a cancelled run that revokes (SC-001, SC-002, SC-003, SC-004, SC-005)
- [X] T025 [P] Real-sandbox test in `internal/cli/secrets_sandbox_unix_test.go`: the body has the value and no network (FR-009)
- [X] T026 [P] Guide `docs/how-to/secrets.md` with `docs/nav.yaml` and `docs/how-to/README.md`: setup, forms, least privilege, limits, cache, CI jobs (FR-021)
- [X] T027 [P] Reference pages: `docs/GRAMMAR.md`, `docs/runefile.md`, `docs/diagnostics.md`, `docs/cli.md`, `docs/mcp.md`, `docs/how-to/secret-masking.md`
- [X] T028 Run the full gates: tests with `-race`, integration, real sandbox, lint, goldens, docs, `go vet` for Windows and macOS; check that output without `[secret]` is unchanged through the untouched goldens (SC-006)

## Dependencies & Execution Order

Phase 2 before all stories. US1 before US2 to US5: they limit, hide or explain what it fetches. US2 and
US3 touch the same functions, so in this order. US4 and US5 are independent of both. Phase 8 last.

**Parallel**: tests marked [P] in one phase; T026 and T027 with each other.

## Implementation Strategy

The first usable step is US1 for a person's own runs. Nothing ships before US2 and US3: without them an
agent could ask for a secret or read one.
