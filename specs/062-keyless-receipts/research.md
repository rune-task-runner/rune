# Research: Keyless Signing of Receipts

Decisions for spec 062. Each names what was chosen, why, and what else was weighed. Code
references are to the tree at the start of the feature (spec 061 merged as #118).

## R1. Turned on by `RUNE_RECEIPT_SIGNER=sigstore`

**Decision**: Keyless signing is on when the environment variable `RUNE_RECEIPT_SIGNER` is
`sigstore`. Rune reads it once at start, beside `RUNE_RECEIPT_KEY`, and removes it from its
environment when it is set. Any other non-empty value, and the variable together with
`RUNE_RECEIPT_KEY`, is a usage error where the signer is prepared (a run that records receipts,
`rune mcp`, `rune serve`, `rune receipt key`), as an invalid `RUNE_RECEIPT_KEY` is today.

**Rationale**: How a machine signs is a property of the environment, not of the Runefile (which
the contributor under test edits) or of each command line (a CI job runs `rune` several times;
`rune ci run` steps are generated). Spec 060 already chose an environment variable for the CI
key. Naming the mode keeps the variable open to another signer later without a second variable.
Removing it means a `rune` started by a task body signs with the machine key, as spec 060 says
for the CI key.

**Alternatives considered**:
- *A flag* (`--sign sigstore`): every `rune` of the job would need it, including the generated
  `rune ci run` steps.
- *Automatic when the CI offers a token*: publishes the job's identity in a public log without
  anyone asking (R13), and changes how existing jobs sign.
- *`RUNE_RECEIPT_KEY=sigstore`*: overloads a secret's variable with a mode.

## R2. Identity token sources

**Decision**: `SIGSTORE_ID_TOKEN` when set; else, when `ACTIONS_ID_TOKEN_REQUEST_URL` and
`ACTIONS_ID_TOKEN_REQUEST_TOKEN` are set, a token requested from GitHub Actions with audience
`sigstore` (an HTTP GET of the URL with `audience=sigstore` added to its query and the request
token as a bearer token; the answer is `{"value": TOKEN}`); else an error that says how to grant
one. With keyless signing on, all three variables are read at start and removed from Rune's
environment. A GitHub token is requested for each certificate; `SIGSTORE_ID_TOKEN` is used for
every certificate, as given.

**Rationale**: GitHub Actions is where Rune's users run CI and what `rune ci github` writes.
`SIGSTORE_ID_TOKEN` is the variable Sigstore's own tools read, and GitLab CI's `id_tokens`, among
others, can fill it. An explicit token wins because someone set it on purpose. Removing the
variables is what keeps a task from minting a token and signing as the job (the issue: "tasks
cannot access signing credentials"); they are left alone when keyless signing is off, so a
deploy task that uses its CI's identity keeps working.

**Alternatives considered**: cosign's provider list (Buildkite, Google, SPIFFE...): more code
for platforms no user asked for, each reachable through `SIGSTORE_ID_TOKEN`. A browser login:
the issue forbids requiring one; out of scope.

## R3. The public Sigstore instance, through TUF

**Decision**: Rune gets the public instance's trusted root and signing configuration through
its TUF repository with `sigstore-go`'s `tuf` client and the embedded root, with the local cache
off (nothing written to disk), through a fetcher bounded by a context, a timeout and a maximum
size. From the signing configuration it selects the certificate authority (Fulcio API
versions `sign.FulcioAPIVersions`), the transparency logs (`sign.RekorAPIVersions`, as the
configuration's selector says) and the timestamp authorities it lists, valid now, with
`root.SelectService` and `root.SelectServices`. Each client has a 30 second timeout and no
retry. Signing fetches both; checking fetches only what it needs, the trusted root.

**Rationale**: This is what cosign does since it follows the signing configuration: when the
instance moves to another log version or adds a timestamp authority, Rune follows without a
release. The trusted root is already fetched this way by the self-updater (`selfupgrade/trust.go`),
which proved the bounded fetcher and the no-disk choice.

**Alternatives considered**: hard-coded service URLs (break silently when the instance changes);
running the `cosign` binary (an external tool, against Principle V); caching the TUF metadata on
disk (writes outside the project and the state directory, and spec 060 says verification writes
nothing).

## R4. The keyless envelope is a Sigstore bundle

**Decision**: A keyless receipt is one line of compact JSON: a Sigstore bundle, media type
`application/vnd.dev.sigstore.bundle.v0.3+json`, whose content is the DSSE envelope of the same
in-toto statement a keyed receipt carries (payload type `application/vnd.in-toto+json`), with the
certificate and the transparency log entry (and timestamps when the instance gives them) as
verification material. Readers tell the two kinds apart by the top-level `mediaType` field. The
receipt format version stays 1.

**Rationale**: The issue asks to "reuse cosign/Sigstore blob-signing formats where practical".
The bundle is Sigstore's standard container, readable by any Sigstore client. Keeping one line
per receipt keeps the receipts directory, `rune receipt attach` and notes unchanged: they move
lines. Compacting the JSON makes the bytes stable, because the protobuf JSON encoder may add
spaces. A Rune that predates this feature fails to decode the line and reports it as malformed,
which never verifies.

**Alternatives considered**: a DSSE envelope with the certificate in an extra field
(non-standard); cosign's older bundle (deprecated); a separate `.sigstore.json` file per receipt
(notes carry one line per receipt).

## R5. One short-lived key per certificate, renewed before it expires

**Decision**: A keyless signer holds one ephemeral ECDSA P-256 key (`sign.NewEphemeralKeypair`)
and its certificate, in memory only. Before each signature it checks the certificate: when fewer
than two minutes of validity remain at the signer's clock, it makes a new key, gets a new token
and certificate, and drops the old ones. A mutex makes concurrent receipts share one renewal.
`sign.Bundle` gets a certificate provider that returns the held certificate, so it does not ask
the authority again for every receipt.

**Rationale**: The public authority issues certificates valid for ten minutes, shorter than many
CI runs. A margin of two minutes covers the log call's 30 second timeout with room. One
certificate per receipt would be simpler but would multiply calls to the authority by the
number of tasks.

**Alternatives considered**: a certificate per receipt (more load, same security); one
certificate for the whole run (fails after ten minutes).

## R6. When signing happens, and what a failure does

**Decision**: The keyless signer is prepared where the key is loaded today (`newReceiptSigner`,
before any body, in a run that records receipts, and when `rune mcp` or `rune serve` loads a
Runefile with `set receipts`): it fetches the services and the first certificate. A failure is
the error that an unusable key gives today, so no body runs. Each receipt is then signed, logged,
and verified against the trusted root by `sign.Bundle` (its `TrustedRoot` option) before it is
written; any failure there is the existing warning `receipt for TASK not written: ...` and the
run's result stands (spec 060 FR-024).

**Rationale**: The issue: "Never silently treat an unsigned record as signed. Define
signer/storage failure reporting while preserving the real task outcome." Checking the bundle
before writing it guarantees that every keyless line Rune writes verifies. Failing at the start
when no certificate can be had tells the operator once, before work is done that would leave no
evidence.

**Alternatives considered**: lazy setup at the first receipt (a misconfigured job would run every
task and leave no receipt, with one warning per task); writing an unsigned receipt on failure
(forbidden by the issue).

## R7. Trust: keys and identities in one value

**Decision**: `internal/receipt` gains `Trust{Keys, Identities, Issuer, Root}` and `Identity`
(an exact value or a compiled pattern). `Evaluate`, `Reuse` and the opening of one envelope take
a `Trust` instead of a key list. For a bundle line: decode the bundle and read the leaf
certificate's identity and issuer without checking anything; when no trusted identity matches,
or the issuer differs, the reason is `unknown-signer` and nothing else is done (no network);
otherwise verify the bundle with `sigstore-go`'s verifier against `Root`, requiring one
certificate transparency timestamp, one transparency log entry and one observer timestamp (the
log's integrated time or a timestamp authority's), with the certificate identity policy set to
the matched identity and issuer exactly, and no artifact (the statement is in the envelope and
Rune checks its subject itself through the snapshot); any failure is `bad-signature`. A pattern
`P` is compiled as `^(?:P)$`.

**Rationale**: Same order as keys (spec 060: an unknown key is not tried, a known one must
verify), so an untrusted keyless receipt costs nothing and needs no network. The verifier
options are the self-updater's (`selfupgrade/verify.go`), which match cosign's defaults.
Anchoring the pattern avoids the classic mistake where `https://github.com/acme/` also matches
`https://evil.example/?https://github.com/acme/`: `sigstore-go`'s own pattern match is
unanchored.

**Alternatives considered**: trusting the issuer alone (anyone with a GitHub workflow could
sign); sigstore-go's unanchored patterns; verifying every bundle before looking at the identity
(network for receipts nobody trusts).

## R8. Flag names

**Decision**: `rune verify` and `rune receipt attach` take `--identity IDENTITY` and
`--identity-regexp PATTERN` (both repeatable) and `--issuer URL`. The run command and
`rune ci run` take `--reuse-identity`, `--reuse-identity-regexp` and `--reuse-issuer`. One issuer
per command. The rules (an identity needs an issuer, an issuer needs an identity, a pattern must
compile, `--reuse-max-age` needs some reuse trust) are checked in `cmd/rune` and `internal/cli`
before anything runs.

**Rationale**: Short words, like `--key`, and parallel to `--reuse-key`. The pair of identity
forms is what a pull request flow needs: GitHub names a pull request's run
`.../ci.yml@refs/pull/N/merge`, so trusting any pull request needs a pattern, and an exact value
is the safe default for everything else. The docs give the cosign equivalents.

**Alternatives considered**: cosign's names (`--certificate-identity`, `--certificate-oidc-issuer`):
familiar to cosign users but long, and six of them on the run command; a policy file (a new
format for three values); patterns only (a plain URL as a pattern matches more than itself,
since `.` matches any character).

## R9. Fetching the trust root to check

**Decision**: Only when an identity or pattern is trusted, once per command, before judging.
`rune verify` and `rune receipt attach`: a failure is a command failure (exit 1) with
`the Sigstore trust root could not be fetched: ERR`, before any verdict. A run with reuse
identity flags: fetched in `newReuser`, before any task; a failure stops the run with the same
message (exit 1).

**Rationale**: FR-017 and FR-018. Fetching once per command keeps a verify of many tasks to one
round of TUF requests. Stopping the run is consistent with spec 061 R11: a CI step that asked
for reuse should not silently lose it; and a keyless job already depends on the instance.

**Alternatives considered**: dropping identity trust with a warning (the step would run every
task while appearing to reuse); fetching lazily at the first keyless candidate (the failure
would surface as a per-task reason, mid-run).

## R10. Reporting the signer

**Decision**: `Summary.Signer` is the certificate's identity for a keyless receipt (its key ID
otherwise), and a new optional `Summary.Issuer` (`issuer` in JSON) gives the issuer. Texts:
`unknown-signer` keyless: `signed by an untrusted identity IDENTITY (issuer ISSUER)`;
`bad-signature` keyless: `the signature, certificate or transparency log entry does not verify`.
The reuse notice prints `signed by IDENTITY`. Keyed texts are unchanged.

**Rationale**: The reader must know which kind of trust to fix. The identity is what a person
trusts, so it is the signer.

## R11. `rune receipt key` and nested runs

**Decision**: With keyless signing on, `rune receipt key` is a usage error:
`RUNE_RECEIPT_SIGNER=sigstore signs without a key; trust the job's identity instead (rune verify --issuer URL --identity IDENTITY)`.
A `rune` started by a task body inherits neither the signing variable nor the token variables,
so it signs with the machine key.

**Rationale**: There is no key to print, and creating a local one in a CI job would mislead.

## R12. Testing without the public instance

**Decision**: A test support package `internal/receipt/sigstoretest` holds a private Sigstore:
a root and intermediate certificate authority, a certificate transparency log key and a
transparency log key, with `New`, `Save` and `Load` (a JSON file of PEM blocks). It provides a
`sign.CertificateProvider` that issues a certificate, with an embedded certificate transparency
timestamp, for the issuer and subject an unsigned test token names; a `sign.Transparency` that
records a `dsse` entry with a signed inclusion promise and an inclusion proof; the trusted root;
and a `Sign` with options for the adversarial fixtures (another identity, no certificate
transparency timestamp, a log time after the certificate expired, and so on). Binaries built with
`-tags runetest` read `RUNE_TEST_SIGSTORE`, a saved authority, and use it in place of the public
instance for signing and checking; the token still comes from `SIGSTORE_ID_TOKEN` or from a
GitHub Actions token endpoint the test serves, so the token path runs for real. The package does
not import `internal/receipt`, so `internal/receipt`'s own tests can use it.

**Rationale**: The self-updater's `upgradetest` package and `upgradehook_runetest.go` established
both the private Sigstore and the test-only hook; a released binary honors none of it. The
library's `VirtualSigstore` issues certificates without a certificate transparency timestamp,
which the verifier requires, and its keys cannot be shared between the signing and the checking
process.

**Alternatives considered**: HTTP fakes of Fulcio and Rekor (tests the library's clients, not
Rune, at several times the code); testing only below the CLI (Principle VI asks for binary-level
tests).

## R13. What becomes public

**Decision**: Documented: a keyless signature adds an entry to the public transparency log
holding the signing certificate (which names the identity: for GitHub Actions the repository, the
workflow path and the ref) and digests and the signature of the receipt's envelope. The envelope
is sent to the log, which checks it and does not keep it (Rekor's `dsse` entry type keeps hashes,
signatures and verifiers only). The log is public and append-only.

**Rationale**: For a private repository the name and workflow become public; the operator must be
able to decide before opting in.

## R14. Documentation

**Decision**: `docs/how-to/receipts.md` gains "Sign keylessly in CI" (GitHub Actions and
`SIGSTORE_ID_TOKEN`, the identity a job gets for a branch, a pull request and a reusable
workflow, what becomes public), keyless trust in "Keys and trust" and in the GitHub reuse
example, limits, and the keyless envelope in "The receipt format". `docs/cli.md` gains the flags
and the variable. Help texts of `verify`, `receipt attach`, `receipt key`, the run command and
`ci run` name the new flags.
