# Implementation Plan: Keyless Signing of Receipts

**Branch**: `062-keyless-receipts` | **Date**: 2026-11-30 | **Spec**: [spec.md](spec.md)

**Input**: Feature specification from `/specs/062-keyless-receipts/spec.md`

## Summary

Close the keyless signing part of issue #56 on top of specs 060 and 061:

1. `RUNE_RECEIPT_SIGNER=sigstore` turns keyless signing on (R1). Rune reads it, and then
   `SIGSTORE_ID_TOKEN` or GitHub Actions' token request variables, once at start, and removes them
   from its environment so no task can mint a token (R2).
2. Where the signing key is loaded today, a keyless signer fetches the public Sigstore instance's
   trusted root and signing configuration through TUF (R3) and a first certificate for a new
   in-memory key; a failure stops the run before any body (R6). Each receipt is signed, logged
   and checked against the trusted root, then written as one line: a Sigstore bundle around the
   unchanged statement (R4). The certificate is renewed when fewer than two minutes remain (R5).
3. `internal/receipt` judges with a `Trust` of keys and identities. A bundle whose certificate
   identity and issuer are not trusted is `unknown-signer` without network; a trusted one must
   pass `sigstore-go`'s verifier with certificate transparency, a log entry and an observer
   timestamp, else `bad-signature` (R7).
4. `rune verify` and `rune receipt attach` take `--identity`, `--identity-regexp`, `--issuer`; the
   run command and `rune ci run` take the `--reuse-` versions (R8). The trusted root is fetched
   once per command, only when an identity is trusted (R9).
5. Reports name the certificate's identity as the signer and give its issuer (R10).
6. A private Sigstore in `internal/receipt/sigstoretest`, and a `-tags runetest` hook, test all of
   it through the real binary (R12).

Decisions R1 to R14 are in [research.md](research.md).

## Technical Context

**Language/Version**: Go 1.27 (`go 1.27.0` in `go.mod`), pure Go, `CGO_ENABLED=0` builds

**Primary Dependencies**: no new module. `github.com/sigstore/sigstore-go` v1.4.0 (already
required by the self-updater) adds its `sign`, `bundle`, `tuf` and `fulcio/certificate`
packages; `github.com/sigstore/protobuf-specs` (bundle types, already required);
`github.com/sigstore/rekor` (already an indirect requirement) becomes used directly by the test
authority for `dsse` entries. Existing: `internal/receipt`, `internal/cli`, cobra.

**Storage**: none new. Keys and certificates live in memory only. The TUF client runs with its
local cache off. Receipts are written where spec 060 writes them.

**Testing**: `go test` in Docker only. Unit tests in `internal/receipt` (trust, opening both
envelope kinds, keyless signer and renewal, service selection, token request, TUF fetcher,
notes with bundle lines, the adversarial matrix for `Evaluate` and `Reuse`),
`internal/receipt/sigstoretest` (the authority's bundles verify; save and load),
`internal/cli` (signer selection, flag to trust, reasons, reuse setup), `cmd/rune` (environment
reading and removal, flags); binary-level `test/integration/keyless_test.go` with the
`RUNE_TEST_SIGSTORE` hook; the docs harness.

**Target Platform**: Linux, macOS, Windows.

**Project Type**: CLI tool (existing layout)

**Performance Goals**: without the variable and the identity flags, no added work. Keyless
signing: at start, one TUF round (a few small files) and one certificate request; per receipt, one
log request (and one timestamp request when configured) plus a local verification; one
certificate request per ten minutes of run. Checking: one TUF round per command when an identity
is trusted; per trusted keyless receipt, a local verification.

**Constraints**: every network call carries a context and a timeout of 30 seconds, without
retry (Principle VIII); the TUF fetcher bounds each file's size. Nothing is written outside the
receipts directory. No key, token or certificate request credential reaches a task. A receipt is
written only when its bundle verifies. New prose avoids the em dash (maintainer rule).

**Scale/Scope**: `internal/receipt`: new `keyless.go` (signer, bundle line), `sigstore.go`
(public instance, TUF fetcher, service selection), `token.go` (GitHub token request), `trust.go`
(trust, identities, opening both envelope kinds); changes in `verify.go`, `reuse.go`, `notes.go`,
`dsse.go` (decoding shared with bundles). New test support package
`internal/receipt/sigstoretest`. `internal/cli`: new `keyless.go` (signer setup, trust from flags,
trust root fetch); changes in `receipts.go`, `verify.go`, `reuse.go`, `dispatch.go`. `cmd/rune`:
`root.go` (environment, reuse flags), `ci.go`, `verify.go`, `receipt.go`, new
`sigstorehook.go` and `sigstorehook_runetest.go`. One integration test file. Docs:
`docs/how-to/receipts.md`, `docs/cli.md`.

## Constitution Check

*GATE: evaluated against `.specify/memory/constitution.md` v1.5.0. No amendment.*

| Principle | Verdict | Notes |
|---|---|---|
| I. Command runner, not a build system | PASS | Nothing about when tasks run changes. Reuse by identity follows spec 061's two opt-ins and prints every decision. |
| II. Errors are a feature | PASS | Every misconfiguration is a usage error before anything runs, with the fix in the message (how to grant a token, which flag is missing). Per-receipt failures are visible warnings. Reasons stay a fixed, documented list; their texts say which kind of trust failed. |
| III. Minimal, total DSL | PASS | No DSL change. |
| IV. Hand-written front end, idiomatic Go | PASS | No parser change. Signing and judging in `internal/receipt`, wiring in `internal/cli` and `cmd/rune`. |
| V. Boringly portable | PASS | Pure Go; the Sigstore client is a Go library already linked. No external tool (`cosign` is not run). Network use is opt-in and only for keyless signing and identity trust. |
| VI. Test-first, multi-layer verification | PASS | Failing tests first per task; unit tests with a private Sigstore; binary-level tests through a test-only hook (precedent: the self-updater); docs harness. The public instance itself is validated by one manual GitHub Actions run (quickstart part 3), as releases validate keyless release signing. |
| VII. AI-native, secure by default | PASS | Off by default. The token and the means to request one are removed from every task's environment, including sandboxed agent tasks. Trust comes only from the command line: never from the job's own identity, the Runefile, notes or the environment. Untrusted keyless receipts cost no network. Every written bundle has been verified. `rune mcp` and `rune serve` sign the same way and still never reuse. |
| VIII. Go engineering discipline | PASS | Every external call has a context and a timeout (the TUF fetcher, the token request, the certificate authority, the log, the timestamp authority). No new goroutine; one mutex guards certificate renewal. Errors wrapped with `%w`. |
| Constraint: Docker-only testing | PASS | All Go tests run in the test container. |
| Constraint: locked package layout | PASS | One test support package, `internal/receipt/sigstoretest`, like `internal/selfupgrade/upgradetest`: imported only by tests and by a `-tags runetest` file, never by a released binary. No engine package changes. |
| Constraint: backward compatibility | PASS | No Runefile changes meaning. Keyed receipts and every existing flag keep their behavior. The `--reuse-max-age` usage message and help texts name the new flags (spec FR-021). |
| Constraint: surface changes carry their docs | PASS | `docs/how-to/receipts.md`, `docs/cli.md` and help texts ship in the same PR. No grammar change, so `GRAMMAR.md` is untouched. |
| Quality gates | PASS | No gate changes. The release dry run builds the larger binary. |

**Post-design re-check**: PASS. The contracts add one variable, six flags, one optional JSON field
and two reason texts. No principle verdict changes.

## Project Structure

### Documentation (this feature)

```text
specs/062-keyless-receipts/
├── plan.md              # This file
├── research.md          # Phase 0 decisions R1 to R14
├── data-model.md        # Phase 1: settings, Sigstore, keyless signer, trust, envelope kinds
├── quickstart.md        # Phase 1: validation walk-through
├── contracts/
│   ├── cli.md           # variable, token sources, flags, errors, texts, exit status
│   └── receipt.md       # the keyless envelope
├── checklists/
│   └── requirements.md
└── tasks.md             # Phase 2 output (/speckit-tasks)
```

### Source Code (repository root)

```text
internal/receipt/sigstore.go     # Sigstore, PublicSigstore, TUF fetcher, service selection
internal/receipt/token.go        # GitHubToken: request an identity token from GitHub Actions
internal/receipt/keyless.go      # Keyless signer: certificate renewal, Sign to a bundle line
internal/receipt/trust.go        # Trust, Identity, opening a DSSE envelope or a bundle
internal/receipt/dsse.go         # decoding shared by both kinds (payload of a line)
internal/receipt/verify.go       # judge with Trust; Summary.Issuer
internal/receipt/reuse.go        # Reuse with Trust
internal/receipt/notes.go        # snapshotOf reads bundle lines too
internal/receipt/sigstoretest/   # private Sigstore for tests: authority, CA, log, Sign, Save/Load

internal/cli/dispatch.go         # Options: ReceiptSigner, IDToken, GitHub token request, Sigstore, reuse identity fields
internal/cli/keyless.go          # keyless signer setup, token source, identity trust from flags, trust root fetch
internal/cli/receipts.go         # signing mode selection; receiptSigner.keyless; writeReceipt
internal/cli/verify.go           # VerifyFlags/AttachFlags identities; trust; reason texts; receipt key refusal
internal/cli/reuse.go            # reuser trust with identities; trust root before any task

cmd/rune/root.go                 # read and remove the signing variables; reuse identity flags and checks
cmd/rune/ci.go                   # the same reuse flags on ci run (shared helper)
cmd/rune/verify.go               # --identity, --identity-regexp, --issuer
cmd/rune/receipt.go              # the same on attach; receipt key help
cmd/rune/sigstorehook.go         # !runetest: the public instance
cmd/rune/sigstorehook_runetest.go  # runetest: RUNE_TEST_SIGSTORE

test/integration/keyless_test.go # end to end with the real binary

docs/how-to/receipts.md          # "Sign keylessly in CI", identity trust, reuse example, limits, format
docs/cli.md                      # flags and the variable
```

**Structure Decision**: as in specs 060 and 061, `internal/receipt` signs and decides from values
and knows nothing of the CLI: the keyless signer takes a `Sigstore` and a token function, and
judging takes a `Trust`. `internal/cli` reads options, builds those values and prints.
`cmd/rune` reads the environment once, like `RUNE_RECEIPT_KEY`, and chooses the Sigstore source
(public, or the test authority in `runetest` builds).

## Complexity Tracking

| Violation | Why Needed | Simpler Alternative Rejected Because |
|---|---|---|
| A new test support package `internal/receipt/sigstoretest` | Signing and checking run in two processes in binary-level tests, so the private Sigstore must be shared through a file; `internal/receipt`'s own tests need it too, so it cannot import `internal/receipt` | Extending `selfupgrade/upgradetest` would make receipt tests depend on the updater's test package and still lack `dsse` log entries; `sigstore-go`'s `VirtualSigstore` issues no certificate transparency timestamp and cannot be shared between processes |
