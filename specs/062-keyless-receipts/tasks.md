---

description: "Task list for spec 062: keyless signing of receipts"
---

# Tasks: Keyless Signing of Receipts

**Input**: Design documents from `/specs/062-keyless-receipts/`

**Prerequisites**: [plan.md](plan.md), [spec.md](spec.md), [research.md](research.md),
[data-model.md](data-model.md), [contracts/](contracts/), [quickstart.md](quickstart.md)

**Tests**: Required. Constitution Principle VI asks for them, and the issue's acceptance criteria
name tampering, untrusted signers and credentials tasks must not reach. In every phase the test
tasks come first, and a test is written and seen to fail before the change that makes it pass.

**Organization**: Tasks are grouped by user story. Paths are from the repository root.

## Format: `[ID] [P?] [Story] Description`

- **[P]**: Can run in parallel (a different file from the tasks beside it, no dependency on an
  incomplete task)
- **[Story]**: The user story the task belongs to (US1 to US4)

## Conventions for every task

- Tests run in Docker only:
  `docker compose run --rm -e GOFLAGS=-buildvcs=false test go test <pkgs>`.
  Add `-e CGO_ENABLED=1` and `-race` for race runs.
- Every function added or changed gets a unit test of its own, with a case for each branch.
  The target is 90% statement coverage of the new code.
- No test reaches the network: the public Sigstore instance is replaced by
  `internal/receipt/sigstoretest`, HTTP endpoints by `httptest` servers.
- Git fixtures are temporary repositories made with `git init`, with `user.name` and
  `user.email` set locally; tests never touch the repository they run in.
- Keep it simple: no abstraction, option or helper that a task below does not name.
- New prose and comments avoid the em dash.

---

## Phase 1: Setup

- [X] T001 Write `internal/receipt/sigstoretest/authority.go` (package `sigstoretest`, no import
  of `internal/receipt`; research R12, data-model.md "Test authority"), test first in
  `internal/receipt/sigstoretest/authority_test.go`:
  - `New() (*Authority, error)`: a root certificate authority and a Fulcio intermediate
    (`ca.GenerateRootCa`, `ca.GenerateFulcioIntermediate`), an ECDSA P-256 certificate
    transparency log key and transparency log key; `TrustedRoot() *root.TrustedRoot` built as
    `upgradetest.newAuthority` builds it (logs valid from an hour ago to a day ahead).
  - `Token(issuer, subject string) string`: an unsigned JWT (`header.payload.` with
    `{"iss","sub","aud":"sigstore"}`).
  - `CA() sign.CertificateProvider`: `GetCertificate` reads the `iss` and `sub` claims of
    `opts.IDToken` without checking it, refuses an `aud` other than `sigstore`, and issues a leaf
    for the keypair's public key valid from a minute ago for ten minutes, with the subject as a
    URI SAN when it contains `://` (else an email SAN), the issuer extension
    `1.3.6.1.4.1.57264.1.1`, and an embedded certificate transparency timestamp (the two-step
    issue of `upgradetest.issue` and `sctList`); returns DER.
  - `Log() sign.Transparency`: `GetTransparencyLogEntry` builds the `dsse` proposed entry from
    the bundle's envelope and the certificate PEM (`dsse.New().CreateProposedEntry`), canonicalizes
    it (`types.CreateVersionedEntry`, `types.CanonicalizeEntry`), signs the inclusion promise over
    `{body, integratedTime, logID, logIndex}`, adds an inclusion proof with a checkpoint signed by
    the log key (as `ca.VirtualSigstore.GetInclusionProof` does), converts with
    `tle.GenerateTransparencyLogEntry`, and appends it to the bundle.
  - `Sign(statement []byte, o SignOptions) ([]byte, error)`: a compact bundle line through
    `sign.Bundle` with `CA()` and `Log()`, for fixtures. `SignOptions{Issuer, Subject string;
    NoSCT, Expired bool}`: `NoSCT` issues the leaf without the timestamp extension; `Expired`
    issues a leaf that expired before the signature was logged.
  - `Save(path string) error` and `Load(path string) (*Authority, error)`: a JSON file of PEM
    blocks (root, intermediate and its key, both log keys); a loaded authority issues
    certificates and entries the saved one's trusted root accepts.
  Tests: a bundle from `Sign` verifies with `verify.NewVerifier(TrustedRoot(),
  WithSignedCertificateTimestamps(1), WithTransparencyLog(1), WithObserverTimestamps(1))` and
  identity policy `(Issuer, Subject)`; `NoSCT` and `Expired` fail it; a bundle signed by one authority fails against another's root; `Save` then `Load`
  round-trips; `CA()` refuses a token with another audience and a token that is not a JWT

**Checkpoint**: a private Sigstore whose bundles `sigstore-go` verifies.

---

## Phase 2: Foundational (blocking prerequisites)

**Purpose**: trust by identity in the judging code, shared by verify, attach and reuse.

- [X] T002 Write failing tests in `internal/receipt/trust_test.go` for `Identity`: `ExactIdentity("a").Matches`
  is true only for `a`; `PatternIdentity("https://github\\.com/o/r/.*")` matches
  `https://github.com/o/r/x` and not `https://evil.example/?https://github.com/o/r/x` (full match,
  research R7); `PatternIdentity("(")` is an error; `Trust.trusts(identity, issuer)` needs both a
  matching identity and an equal issuer, and is false with no identities
- [X] T003 Implement `internal/receipt/trust.go`: `Trust{Keys []ed25519.PublicKey; Identities
  []Identity; Issuer string; Root root.TrustedMaterial}`, `Identity{Exact string; Pattern
  *regexp.Regexp}`, `ExactIdentity`, `PatternIdentity` (compiles `^(?:P)$`), `Matches`,
  `trusts`, and `Signer{ID, Issuer string}` (ID is a key ID or a certificate identity). T002
  passes
- [X] T004 Write failing tests in `internal/receipt/trust_test.go` for reading and opening a line:
  `readEnvelope` of a keyed line gives its payload type, payload and key ID as `Signer.ID`; of a
  bundle line from `sigstoretest.Sign` gives the DSSE payload type and payload and the
  certificate's SAN and issuer; a JSON object with a Sigstore `mediaType` that is not a valid
  bundle, and a bundle whose content is a message signature rather than a DSSE envelope, are
  `ErrMalformed`. `Open(line, trust)`: keyed cases as today's `Open` tests (move them, same
  assertions); a bundle with no identities trusted is `ErrUnknownSigner` with `Trust.Root` nil
  (nothing fetched, nothing verified); trusted identity and issuer return the payload and
  signer; another identity, another issuer and a pattern matching part of the identity are
  `ErrUnknownSigner`; changed payload, changed signature, no SCT, another authority, no tlog
  entry, the tlog entry of another bundle, and a log time after the certificate expired are
  `ErrBadSignature`; a keyed line with only identities trusted, and a bundle with only keys
  trusted, are `ErrUnknownSigner` (FR-015)
- [X] T005 Implement in `internal/receipt/trust.go` and `internal/receipt/dsse.go`: `envelope`
  (payload type, payload, claimed `Signer`, the DSSE `Envelope` or the `*bundle.Bundle`),
  `readEnvelope(line)` (a top-level `mediaType` means a bundle: `bundle.Bundle.UnmarshalJSON`, the
  DSSE content, the leaf from its verification content summarized with
  `certificate.SummarizeCertificate`; else spec 060's `Decode`), `Trust.check(e)` (keys as
  today; a bundle: `ErrUnknownSigner` unless `trusts`, else `verify.NewVerifier(Root,
  WithSignedCertificateTimestamps(1), WithTransparencyLog(1), WithObserverTimestamps(1))` with
  `verify.NewPolicy(verify.WithoutArtifactUnsafe(),
  verify.WithCertificateIdentity(NewShortCertificateIdentity(issuer, "", identity, "")))`, any
  error wrapped in `ErrBadSignature`), and `Open(line []byte, t Trust) (payload []byte, signer
  Signer, err error)` replacing `Open(line, keys)`, with the payload type check after the
  signature as today. T004 passes
- [X] T006 Change `judge`, `judgeAll`, `Evaluate` in `internal/receipt/verify.go` and `Reuse` in
  `internal/receipt/reuse.go` to take a `Trust`; `summarize` takes the `Signer` and sets
  `Summary.Signer` to its ID and a new `Summary.Issuer string \`json:"issuer,omitempty"\``. Update
  every existing caller in `internal/receipt` tests to `Trust{Keys: ...}` without changing an
  assertion; add `TestEvaluateKeyless` in `internal/receipt/verify_test.go`: a keyless passing
  receipt verifies with its identity and issuer and the summary has both; the same receipt
  without identities is `unknown-signer` with the claimed identity as signer; keyed and keyless
  receipts of one task with both kinds of trust: the newest accepted wins. T006 and T009 land
  together: `internal/cli` calls `Open` and `Evaluate`, so the build is green only once both are
  done
- [X] T007 Add the adversarial matrix in `internal/receipt/verify_test.go`
  (`TestEvaluateKeylessRefusals`) and `internal/receipt/reuse_test.go`
  (`TestReuseKeylessRefusals`): the ten fixtures of SC-002 each give the task not verified, with
  `unknown-signer` for untrusted identity, other issuer and partial pattern match, and
  `bad-signature` for the other seven; and `TestReuseKeyless`: a qualifying keyless receipt is
  reused with its identity as signer
- [X] T008 [P] Write a failing case in `internal/receipt/notes_test.go` (`TestSnapshotOf`): a bundle
  line's snapshot is read from its DSSE payload; then make `snapshotOf` in
  `internal/receipt/notes.go` use `readEnvelope`, so a note on an unfetched commit holding keyless
  lines keeps those of the current tree
- [X] T009 Change `ReceiptAttach` and the judging callers in `internal/cli/verify.go` and
  `internal/cli/reuse.go` to build a `receipt.Trust{Keys: ...}` from today's keys, with no new
  flag yet; every test of `internal/cli` passes unchanged

**Checkpoint**: keyless receipts are judged; nothing new is reachable from the command line yet.

---

## Phase 3: User Story 1 - A CI job signs receipts with its identity (Priority: P1) MVP

**Goal**: `RUNE_RECEIPT_SIGNER=sigstore` makes every receipt a verified keyless bundle; no task
can reach the token.

**Independent Test**: run tasks with keyless signing on through the test authority and both
token sources; check receipts, task environment, failures.

### Tests for User Story 1

- [X] T010 [P] [US1] Write failing tests in `internal/receipt/token_test.go` for
  `GitHubToken(ctx, client, requestURL, bearer)` against an `httptest` server: the request has
  `audience=sigstore` added to an existing query (`?api-version=2.0` kept) and
  `Authorization: bearer TOKEN`; a `{"value":"T"}` answer gives `T`; a non-200 status, a body
  that is not JSON, an empty value, and a cancelled context are errors; the body read is bounded
- [X] T011 [P] [US1] Write failing tests in `internal/receipt/sigstore_test.go`: the TUF fetcher
  returns a body, maps 404 to `*metadata.ErrDownloadHTTP` with the status, refuses a body longer
  than the maximum, and honors a cancelled context (as `selfupgrade.TestTUFFetcher`);
  `publicSigstore` against a host that is not a TUF repository fails closed; `servicesOf` with a
  signing configuration fixture `internal/receipt/testdata/signing_config.json` (one Fulcio v1,
  one Rekor v1, one timestamp authority, all valid now) gives one CA, one log and one timestamp
  authority, and with no valid Fulcio service is an error
- [X] T012 [P] [US1] Write failing tests in `internal/receipt/keyless_test.go` with
  `sigstoretest`: `NewKeyless` gets one certificate; `Sign` returns one line with a line break,
  compact JSON with the bundle media type, which `Open` accepts with the token's identity, and
  whose payload is the statement; two signs within the certificate's life ask the CA once; a
  sign when fewer than two minutes remain (the signer's clock moved forward) asks again with a
  new key; eight concurrent signs at renewal time ask once more in total; a token error, a CA
  error and a log error are errors and return no line; a log that returns an entry for other
  content makes `Sign` fail (the bundle is checked before it is returned)
- [X] T013 [P] [US1] Write failing tests in `cmd/rune/root_test.go` for `readSigningEnv`: with
  `RUNE_RECEIPT_SIGNER=sigstore` it copies `SIGSTORE_ID_TOKEN`, `ACTIONS_ID_TOKEN_REQUEST_URL` and
  `ACTIONS_ID_TOKEN_REQUEST_TOKEN` into the options and unsets all four; with another non-empty
  value it copies and unsets only `RUNE_RECEIPT_SIGNER`; unset, it changes nothing and leaves the
  token variables in place (use `t.Setenv`)
- [X] T014 [US1] Write failing tests in `internal/cli/keyless_test.go`: `signerMode` errors with
  the contract messages for an unknown value and for both variables set; `tokenSource` prefers
  `IDToken`, else requests from the GitHub URL with the bearer, else gives the contract's "needs
  an identity token" error; `newReceiptSigner` with keyless on and `opts.Sigstore` returning the
  test authority makes a signer with `keyless` set and no key, and maps a services failure and a
  certificate failure to the contract messages; `ReceiptKey` with keyless on is the contract's
  usage error and creates no key file
- [X] T015 [US1] Write failing engine tests in `internal/cli/receipts_engine_test.go`
  (`TestKeylessReceipts`): a run of two tasks with keyless on writes two bundle lines that
  `receipt.Open` accepts with the authority's identity; a log failure for one receipt prints
  `receipt for TASK not written: keyless signing: ...`, writes no line, and the run still
  succeeds; with no token source the run returns a usage error and no body runs (a marker file is
  absent); a Runefile outside a git repository gets a bundle line whose subject is the
  Runefile's digest; and `loadMCPAdapter` with keyless on gives an adapter whose signer is
  keyless
- [X] T016 [US1] Write failing binary-level tests in `test/integration/keyless_test.go`
  (`TestKeylessSigning`), building with `-tags runetest` as the harness does and setting
  `RUNE_TEST_SIGSTORE` to a saved `sigstoretest` authority and `XDG_STATE_HOME` to a temporary
  directory: with `SIGSTORE_ID_TOKEN` and with a GitHub token endpoint served by the test (it
  checks the audience and the bearer), `rune check` exits 0 and the receipt is a bundle line;
  the body prints `[$SIGSTORE_ID_TOKEN][$ACTIONS_ID_TOKEN_REQUEST_URL][$ACTIONS_ID_TOKEN_REQUEST_TOKEN][$RUNE_RECEIPT_SIGNER]`
  and the output is `[][][][]`; after that run `XDG_STATE_HOME/rune/receipts/key.pem` does not
  exist (no key is created, SC-001); in a separate run with its own state directory, a body that
  starts the binary under test by its absolute path as `receipt key` succeeds (the nested rune
  uses the machine key); no token source exits 2 and the body's marker file is absent; an unknown
  signer value and both variables set exit 2 with the contract messages; `rune receipt key` with
  keyless on exits 2

### Implementation for User Story 1

- [X] T017 [US1] Implement `internal/receipt/token.go`: `GitHubToken` with
  `http.NewRequestWithContext`, the `audience` query parameter set through `url.Values`, the
  bearer header, a 64 KiB bounded body read, and errors naming the status. T010 passes
- [X] T018 [US1] Implement `internal/receipt/sigstore.go`: `Sigstore{Trust, CA, Logs, Timestamps}`;
  a `tufFetcher{ctx, client}` with the selfupgrade fetcher's behavior; `publicSigstore(ctx,
  client, repoURL string, signing bool)` with `tuf.DefaultOptions()`, the local cache off, the
  fetcher, `root.GetTrustedRoot` and, when signing, `root.GetSigningConfig` and `servicesOf`;
  `servicesOf(sc, now)` selecting with `root.SelectService(sc.FulcioCertificateAuthorityURLs(),
  sign.FulcioAPIVersions, now)` and `root.SelectServices` for Rekor (`Version:
  MajorAPIVersion`) and timestamp authorities, each client with a 30 second timeout and no
  retry; exported `PublicSigstore(ctx, signing bool)` with an `http.Client` of 30 second timeout.
  Add the fixture `internal/receipt/testdata/signing_config.json`. T011 passes
- [X] T019 [US1] Implement `internal/receipt/keyless.go`: `Keyless{sigstore, token, now, mu, key,
  cert, notAfter}`, `NewKeyless(ctx, s, token)`, `renew` (new `sign.NewEphemeralKeypair(nil)`, a
  token, `CA.GetCertificate`, parse `NotAfter`), `Sign(ctx, statement)` (under the mutex: renew
  when `now()` is within two minutes of `notAfter`; then `sign.Bundle(&sign.DSSEData{Data:
  statement, PayloadType: PayloadType}, key, BundleOptions{CertificateProvider: a provider that
  returns the held certificate, TransparencyLogs, TimestampAuthorities, Context: ctx,
  TrustedRoot})`, `protojson.Marshal`, `json.Compact`, a line break). T012 passes
- [X] T020 [US1] Add to `internal/cli/dispatch.go` the options `ReceiptSigner`, `IDToken`,
  `GitHubTokenURL`, `GitHubTokenRequest` (each with a comment naming its variable) and `Sigstore
  func(ctx context.Context, signing bool) (*receipt.Sigstore, error)` (nil means
  `receipt.PublicSigstore`). Implement `readSigningEnv(opts *cli.Options) error` in
  `cmd/rune/root.go`, called in `PersistentPreRunE` right after `RUNE_RECEIPT_KEY` is read. T013
  passes
- [X] T021 [US1] Implement `internal/cli/keyless.go`: `signerMode(opts) (bool, error)`,
  `tokenSource(opts) (func(context.Context) (string, error), error)`, `sigstoreOf(opts)`, and
  `newKeyless(ctx, opts) (*receipt.Keyless, error)` with the contract messages. In
  `internal/cli/receipts.go`: `signingKey` stays as it is (verify and attach still trust the key
  this machine has, research R1); `receiptSigner` gains `keyless *receipt.Keyless`;
  `newReceiptSigner` calls `signerMode` first and makes the keyless signer instead of loading a
  key when keyless is on; `writeReceipt` signs with whichever is set, wrapping keyless errors as
  `keyless signing: %w`. In `internal/cli/verify.go`: `ReceiptKey` refuses keyless with the
  contract message after calling `signerMode` first, and the long help of `rune receipt key` in `cmd/rune/receipt.go` says so.
  T014 and T015 pass
- [X] T022 [US1] Add `cmd/rune/sigstorehook.go` (`//go:build !runetest`: `sigstoreSource()`
  returns nil) and `cmd/rune/sigstorehook_runetest.go` (`//go:build runetest`: when
  `RUNE_TEST_SIGSTORE` is set, `sigstoretest.Load` it and return a function giving
  `&receipt.Sigstore{Trust: a.TrustedRoot(), CA: a.CA(), Logs: []sign.Transparency{a.Log()}}`;
  the file is loaded when the function is called, and a load error is returned then, so a command
  that never needs Sigstore is not affected); set `opts.Sigstore = sigstoreSource()` in
  `PersistentPreRunE`. T016 passes

**Checkpoint**: keyless signing works end to end through the binary: the MVP.

---

## Phase 4: User Story 2 - A reviewer trusts receipts by identity (Priority: P1)

**Goal**: `rune verify` trusts identities named with `--identity`, `--identity-regexp` and
`--issuer`, and refuses every adversarial fixture.

**Independent Test**: the ten fixtures of SC-002 and the usage errors, through the binary.

### Tests for User Story 2

- [X] T023 [P] [US2] Write failing tests in `internal/cli/keyless_test.go` for
  `identityTrust(prefix string, exact, patterns []string, issuer string) ([]receipt.Identity,
  error)`: the three usage errors of contracts/cli.md, with `prefix` `--` and `--reuse-`; exact
  and pattern identities in order; none given and no issuer gives none. And for
  `trustRoot(ctx, opts, what string)`: a source error gives `WHAT: the Sigstore trust root could
  not be fetched: ERR`
- [X] T024 [P] [US2] Write failing tests in `internal/cli/verify_test.go`: `reasonText` gives the
  keyless texts of contracts/cli.md for `unknown-signer` and `bad-signature` when the summary has
  an issuer, and the keyed texts otherwise; `Verify` with identity flags and a source that fails
  returns a command failure with the contract message and prints no verdict; `Verify` with only
  keyless receipts and no identity flags never calls the source (a source that fails the test)
- [X] T025 [P] [US2] Write failing binary-level tests in `test/integration/keyless_test.go`
  (`TestKeylessVerify`): after a keyless `rune check` and a commit, `rune verify --issuer I
  --identity S HEAD check` exits 0 and prints `signed by S`, and `--json` has `"signer": S` and
  `"issuer": I`; `--identity-regexp` with a full pattern verifies; one subtest per fixture of
  SC-002 (written into `.rune/receipts/` from the test with `sigstoretest`) exits 1 with the
  reason text; no identity flags gives the untrusted identity text and succeeds in deciding with
  `RUNE_TEST_SIGSTORE` pointing at a missing file (no fetch); identity flags with
  `RUNE_TEST_SIGSTORE` pointing at a missing file exit 1 with the trust root message; the three
  usage errors exit 2

### Implementation for User Story 2

- [X] T026 [US2] Implement in `internal/cli/keyless.go` `identityTrust` and `trustRoot`; in
  `internal/cli/verify.go` add `Identities`, `IdentityRegexps`, `Issuer` to `VerifyFlags`, a
  `trust(ctx, opts, keys, prefix, identities, patterns, issuer, what) (receipt.Trust, error)` that
  builds `Trust` from the keys its caller gives (verify and attach pass `trustedKeys`, reuse
  passes `publicKeyFiles` of `--reuse-key` only), identities through `identityTrust`, and `Root`
  through `trustRoot` only when there are identities; use it in `Verify`, and give `reasonText` the
  keyless texts. T023 and T024 pass
- [X] T027 [US2] Add the flags `--identity`, `--identity-regexp`, `--issuer` with the contract's
  help texts to `cmd/rune/verify.go` through a helper `identityFlags(f, *[]string, *[]string,
  *string)` in the same file, and name them in the command's long help and examples. T025 passes

**Checkpoint**: SC-002 holds for verify; SC-006 holds.

---

## Phase 5: User Story 3 - CI reuses evidence signed by a trusted identity (Priority: P2)

**Goal**: `--reuse-identity`, `--reuse-identity-regexp` and `--reuse-issuer` on the run command
and `rune ci run`.

**Independent Test**: reuse by identity and by pattern, refusals, `ci run`, trust root failure.

### Tests for User Story 3

- [X] T028 [P] [US3] Write failing tests in `cmd/rune/root_test.go` (`TestReuseFlags`):
  `--reuse-max-age` with only `--reuse-identity` and `--reuse-issuer` is accepted; without any
  reuse trust it fails with the new message; the identity flags are registered on the root and
  on `ci run`; `TestEveryRootFlagConflictsWithSelfUpgrade` passes with the new flags
- [X] T029 [P] [US3] Write failing tests in `internal/cli/reuse_test.go`: `newReuser` with only
  identity flags builds a reuser whose trust has the identities and the root; without `set
  receipts` or a repository its usage error names `--reuse-identity`, or `--reuse-identity-regexp`
  when only that was given; a failing source stops it with the contract's command failure; the
  usage errors of `identityTrust` surface with `--reuse-` names, before the `set receipts` and
  repository checks; `tryReuse` reuses a keyless receipt for the trusted identity and prints
  `signed by IDENTITY`, and refuses one for another identity with the keyless untrusted text;
  with both `--reuse-key` and `--reuse-identity`, a keyed and a keyless receipt are each reused
  (US3 scenario 3)
- [X] T030 [P] [US3] Write failing binary-level tests in `test/integration/keyless_test.go`
  (`TestKeylessReuse`): a `[reuse]` task with a keyless receipt is reused with `--reuse-issuer I
  --reuse-identity S`, and with `--reuse-identity-regexp`; another identity runs the body with the
  reason; `rune ci run` reuses as the command line does; a source failure exits 1 before any body

### Implementation for User Story 3

- [X] T031 [US3] Add `ReuseIdentities`, `ReuseIdentityRegexps`, `ReuseIssuer` to
  `internal/cli/dispatch.go`; in `internal/cli/reuse.go` make `newReuser` start when any reuse
  trust is given, name the first flag given in its usage errors, check in this order: identity
  flags (`identityTrust`), `set receipts`, the repository, key files, then fetch the trust root,
  build the trust with `trust(...)` (keys from `--reuse-key` only, as spec 061), and hold a
  `receipt.Trust`; `tryReuse` passes it to
  `receipt.Reuse`, and `reuseReasonText` falls through to the keyless texts. Clear the identity
  fields with `ReuseKeys` where `CIRun` clears them for `--key` in `internal/cli/ci.go`. T029 passes
- [X] T032 [US3] In `cmd/rune/root.go` add the three flags to `reuseFlags` with the contract's
  help texts, change the `--reuse-max-age` help and `checkReuseFlags` message; name the flags in
  `rune ci run`'s long help in `cmd/rune/ci.go`. T028 and T030 pass

**Checkpoint**: reuse by identity works; SC-002 holds for reuse.

---

## Phase 6: User Story 4 - Keyless receipts travel in notes (Priority: P2)

**Goal**: `rune receipt attach` takes the identity flags.

**Independent Test**: attach with identity flags, push and fetch through a bare remote, verify.

### Tests for User Story 4

- [X] T033 [P] [US4] Write failing tests: in `internal/cli/verify_test.go` (`TestAttachKeyless`),
  attach with `Identities` and `Issuer` adds a keyless receipt bound to HEAD and without them adds
  none (`no receipt for ... to attach`); in `test/integration/keyless_test.go`
  (`TestKeylessNotes`), attach with the flags, push the notes to a bare remote, clone, fetch the
  notes, and `rune verify` with the identity verifies in the clone with no local receipts

### Implementation for User Story 4

- [X] T034 [US4] Add `Identities`, `IdentityRegexps`, `Issuer` to `AttachFlags` in
  `internal/cli/verify.go` and build its trust with `trust(...)`; add the flags to
  `cmd/rune/receipt.go` with `identityFlags`, and name them in attach's long help. T033 passes

**Checkpoint**: every story works.

---

## Phase 7: Polish and cross-cutting concerns

- [X] T035 Write in `docs/how-to/receipts.md` (research R14): a section "Sign keylessly in CI"
  after "Sign receipts in CI" (GitHub Actions with `permissions: id-token: write` and
  `RUNE_RECEIPT_SIGNER: sigstore`; `SIGSTORE_ID_TOKEN` for other platforms; the identity a job
  gets: `https://github.com/OWNER/REPO/.github/workflows/FILE@REF` for a branch, `@refs/pull/N/merge`
  for a pull request, the reusable workflow for a called workflow; the issuer
  `https://token.actions.githubusercontent.com`; what becomes public, research R13; failures);
  identity trust in "Keys and trust" (`--identity`, `--identity-regexp`, `--issuer`, the cosign
  equivalents); a keyless variant of the GitHub reuse example in "Reuse evidence in CI"; limits
  in "What a receipt proves" (any step of a job with the token permission can sign as the job;
  Rune removes the token variables from its environment, but a task reading its parent's initial
  environment on Linux can still find them, as for the CI key; a same-repository pull request can
  change its own workflow; a wider pattern trusts more signers; checking keyless receipts needs
  the network); and the keyless envelope in "The receipt format"
- [X] T036 [P] Add rows to `docs/cli.md`: the reuse identity flags in the global flags table and on
  the `rune ci run` row, the identity flags on the `rune verify` and `rune receipt attach` rows,
  the keyless refusal on the `rune receipt key` row, and `RUNE_RECEIPT_SIGNER` and the token
  variables in the environment table
- [X] T037 Run the docs harness (`docker compose run --rm -e GOFLAGS=-buildvcs=false test go test
  ./test/docs/...`) and fix what it reports in `docs/how-to/receipts.md` and `docs/cli.md`
- [X] T038 Run the full suite, the race suite and golangci-lint as `.github/workflows/ci.yml` pins
  it (memory: docker-test-invocation); fix every failure in the files of this feature; give
  root-owned files back with `chown`
- [X] T039 Measure coverage of `internal/receipt`, `internal/receipt/sigstoretest`,
  `internal/cli` and `cmd/rune` with `-coverprofile`; add unit tests until each new or changed
  function is covered branch by branch, with the target of 90% for the new code
- [X] T040 Walk through parts 1 and 2 of `specs/062-keyless-receipts/quickstart.md` with a binary
  built in Docker and fix any step that does not behave as written; part 3 needs GitHub Actions
  and is reported as not run

---

## Dependencies and execution order

- Phase 1 (T001) blocks every test that signs keylessly.
- Phase 2 blocks every story. Inside it: T002 before T003; T003 before T004 and T005; T005
  before T006; T006 and T009 together; T007 after them; T008 after T005.
- US1 (Phase 3) needs Phase 2. T010, T011, T012, T013 together; T017 after T010, T018 after
  T011, T019 after T012 and T018; T020 after T013; T021 after T014, T015, T019, T020; T022 after
  T016 and T021.
- US2 (Phase 4) needs US1 (its binary tests sign keylessly).
- US3 (Phase 5) needs US2's `identityTrust`, `trustRoot` and `trust`.
- US4 (Phase 6) needs US2's `trust`.
- Polish needs every story.

## Parallel examples

```text
Phase 3: T010, T011, T012, T013 together; then T017, T018 together; then T019 -> T021 -> T022
US2:     T023, T024, T025 together; then T026 -> T027
US3:     T028, T029, T030 together; then T031 -> T032
US4:     T033; then T034, beside US3
```

## Implementation strategy

1. Phase 1 and Phase 2: a private Sigstore and judging by identity, tested below the CLI.
2. US1: keyless signing through the binary. Stop and validate: this is the MVP.
3. US2: verify by identity with the adversarial fixtures; the feature is safe to ship only after
   this.
4. US3: reuse by identity.
5. US4: attach by identity.
6. Polish: docs, full gate set, coverage, quickstart.
