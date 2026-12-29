# Tasks: Verify a Task's Result Before Calling It a Success

**Input**: Design documents from `/specs/066-verify-postconditions/`

**Tests**: required. The constitution asks for test-first work, and every new or changed function
gets a unit test. In each phase, write the tests first and watch them fail.

**Organization**: by user story, so each can be implemented and tested on its own.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: can run in parallel (different files, no dependency on an open task)

## Phase 1: Setup

- [X] T001 Confirm a green baseline: `docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./...`

---

## Phase 2: Foundational - the attribute and its static checks (FR-001 to FR-005)

**Purpose**: a Runefile with `[verify]` parses, formats, dumps and is checked. Nothing runs it.

### Tests

- [X] T002 [P] Unit tests of `Task.Verify()` in internal/ast/verify_test.go: default and given timeout, and nil for each invalid form
- [X] T003 [P] Parser tests in internal/parser/verify_test.go: positional command, `timeout`, missing command, unclosed list, spans
- [X] T004 [P] Analyzer tests in internal/analyzer/verify_test.go: every row of contracts/runefile-attribute.md, undefined name, unknown function, invalid interpolation, valid combinations of research R11, and `RUNE2017` through `CheckQuoting`
- [X] T005 [P] Fixtures testdata/corpus/verify.rune with verify.ast, and testdata/fmt/verify.rune with verify.fmt

### Implementation

- [X] T006 Add `AttrVerify`, `VerifySpec` and `Task.Verify()` in internal/ast/verify.go and internal/ast/ast.go, with the rules data-model.md gives for `VerifySpec.Command` and `VerifySpec.Timeout`; dump it in internal/ast/dump.go
- [X] T007 Parse it in internal/parser/attribute.go through `parseAdapterArgs`, whose error text becomes a parameter; write it in internal/formatter/formatter.go
- [X] T008 Add `RUNE2026` to internal/diag/codes.go, `checkVerify` in internal/analyzer/verify.go, name resolution of the command in internal/analyzer/analyzer.go, and the command to `CheckQuoting` in internal/analyzer/quoting.go
- [X] T009 [P] Add it to internal/language/builtin.go and editors/vscode/syntaxes/runefile.tmLanguage.json

**Checkpoint**: `rune analyze`, `--fmt`, `--dump` and `--list` accept the attribute.

---

## Phase 3: User Story 1 - A task fails when its check fails (P1) MVP (FR-006 to FR-011, FR-013, FR-014)

**Goal**: body, check, hooks, in that order, with the check bounded and its failure named.

**Independent Test**: quickstart.md on the command line.

### Tests

- [X] T010 [P] [US1] Tests of the `Run` option in internal/runtime/shell/shell_test.go and internal/runtime/interp/interp_test.go: used when set, default otherwise, exit status, program not found, exported and unset variables
- [X] T011 [P] [US1] Tests of `SelectCheck` in internal/runtime/executor_test.go: built-in shell, `set shell`, and a Python, `[script]` or agent task
- [X] T012 [P] [US1] Tests of `runTree` in internal/cli/verification_tree_test.go, with the test binary as the helper program so they run on Linux, macOS and Windows: a grandchild holding the output pipe ends with the timeout; a program that exits zero and leaves one is a success; each returns within 10 seconds of the time limit (SC-002)
- [X] T013 [P] [US1] Tests in internal/cli/verification_test.go: `verifyError` text, exit code and unwrapping per outcome, printed once and before the hooks; order of phases; body failure skips the check; text resolved before the body; environment, `[env]`, `[working-directory]`, module directory and parameters equal to the body's; dry-run; `[no-exit-message]`; cancellation during the check; no body; run once when two tasks depend on it; a Python body with a shell check
- [X] T014 [P] [US1] Binary-level tests in test/integration/verify_cli_test.go: contracts/cli.md for pass, exit N, timeout and `--dry-run`, staging against production, `--list` and `rune analyze` running nothing, `rune ci run`, and an interrupt during the check (Unix)

### Implementation

- [X] T015 [US1] Add `Run func(context.Context, *exec.Cmd) error` to internal/runtime/shell/shell.go and internal/runtime/interp/interp.go (research R5)
- [X] T016 [US1] Add `SelectCheck(settings)` to internal/runtime/executor.go (research R3)
- [X] T017 [US1] Create internal/cli/verification.go: resolve the check, run it under its timeout with `runTree`, `verifyError`, the `verifying:` line
- [X] T018 [US1] Call it from `executeTask` in internal/cli/run.go after the body, share the environment of `runBodyTo` through a helper, and print `would verify:` in a dry run

**Checkpoint**: US1 works on the command line for tasks without `[cache]`.

---

## Phase 4: User Story 2 - An agent can tell a failed check from a failed command (P1) (FR-012, FR-015)

**Goal**: the phase and both exit codes in the result, and the check confined as the body is.

**Independent Test**: call a tool and read the text and the structured content.

### Tests

- [X] T019 [P] [US2] Tests in mcpserver/verification_test.go of each line of contracts/mcp-result.md, the structured field and its absence, the schema, and the summary kind in mcpserver/summary_test.go
- [X] T020 [P] [US2] Tests in internal/cli/mcp_verification_test.go: each outcome, body failure as `not-run`, secrets masked, output capped, `[problems]` not reading the check's output, `[agent-summary]`, `[agent-allow]` refusal runs no check, cancelled call
- [X] T021 [P] [US2] Sandbox tests in internal/cli/verification_sandbox_unix_test.go: no network without `[network]`, writes only inside the project, timeout ends the sandbox, a sandbox that cannot start gives outcome `error` and still fires hooks
- [X] T022 [P] [US2] test/integration/verify_mcp_test.go: pass, fail and timeout over stdio

### Implementation

- [X] T023 [US2] Add `Verification`, its text and its schema in mcpserver/verification.go, `Result.Verifications` in mcpserver/server.go, and wire handler.go and structured.go. Fields as data-model.md gives `mcpserver.Verification`: `Verification.BodyExitCode`, `Verification.Outcome`, `Verification.ExitCode`, `Verification.Timeout`
- [X] T024 [US2] Add the summary kind `verification` in mcpserver/summary.go and mcpserver/structured.go, and fill it in internal/cli/mcpoutput.go
- [X] T025 [US2] Run the check through `launchConfined` when the engine has a sandbox, and collect outcomes for the result in internal/cli/verification.go and internal/cli/mcp.go

**Checkpoint**: an agent sees the phase, and the check has no more rights than the body.

---

## Phase 5: User Story 3 - No success is recorded before the check passes (P2) (FR-018 to FR-021)

**Goal**: cache and receipts follow the check.

**Independent Test**: fail the check of a `[cache]` task with receipts on, run it again.

### Tests

- [X] T026 [P] [US3] Test of `cache.Forget` in internal/cache/cache_test.go: removes a record, no error without one
- [X] T027 [P] [US3] Tests in internal/cli/verification_records_test.go: every row of the outcome table of data-model.md that has a cache or receipt effect, A then B then A, `[reuse]` with a passing and a failing check, and `receiptStatus` for a cached body in internal/cli/receipts_test.go
- [X] T028 [P] [US3] Test of the field in internal/receipt/receipt_test.go, and test/integration/verify_records_test.go on the binary

### Implementation

- [X] T029 [US3] Add `Forget` to internal/cache/cache.go, and store or forget by the check's outcome in internal/cli/run.go, also after a cache hit and a reuse
- [X] T030 [US3] Add `receipt.Verification` in internal/receipt/receipt.go with the values data-model.md gives `receipt.Verification`: `Verification.Outcome` and `Verification.ExitCode`; record it and fix `receiptStatus` in internal/cli/receipts.go

**Checkpoint**: no failed check leaves a record of a success.

---

## Phase 6: User Story 4 - Failure hooks learn that the check failed (P3) (FR-016, FR-017)

**Goal**: hooks run once, with the phase.

**Independent Test**: a hook that prints its environment.

### Tests

- [X] T031 [P] [US4] Test in internal/runtime/scheduler/scheduler_test.go that `Failure` carries the error
- [X] T032 [P] [US4] Tests in internal/cli/verification_hooks_test.go: phase `verification` and `body`, once, a failing hook keeps the check's failure, a hook with its own `[verify]` that passes and fails, no hook on cancellation, the check's output in the fix suggestion on MCP

### Implementation

- [X] T033 [US4] Add the error to `Failure` in internal/runtime/scheduler/scheduler.go; set `RUNE_FAILED_PHASE` and run a hook task's own check in internal/cli/run.go

---

## Phase 7: Polish (FR-022, FR-023)

- [X] T034 [P] Write docs/how-to/verify.md (order, timeout and waiting, cache, receipts, agents, `rune verify`, limits), link it from docs/nav.yaml and docs/how-to/README.md
- [X] T035 [P] Update docs/GRAMMAR.md, docs/runefile.md, docs/diagnostics.md, docs/mcp.md, docs/cli.md, docs/how-to/dependencies-and-hooks.md, docs/how-to/caching.md and docs/how-to/receipts.md
- [X] T036 [P] Add docs/examples/verify/ with a Runefile and README that run without a network, and its row in docs/examples/README.md
- [X] T037 Run the full suite, the race detector and golangci-lint v2.14 in Docker; report coverage of the touched packages, 90% or more for the new files. Existing golden, receipt and result tests pass unchanged except for the added schema property (FR-022, SC-005)
- [X] T038 Walk through quickstart.md with a built binary

## Dependencies & Execution Order

- Phase 2 blocks every story. US1 blocks US2, US3 and US4, which touch its new file; those three are independent of each other.
- Within a phase, tests come before the implementation.
- T034 to T036 need the behavior to be final.

## Parallel Example: Phase 2

T002, T003, T004 and T005 touch different files and can be written together.

## Implementation Strategy

US1 is the MVP: it is usable alone for uncached tasks. It must not ship without US2 and US3, since
an agent's result and a cache record would otherwise not reflect the check.
