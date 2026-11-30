# Feature Specification: Keyless Signing of Receipts

**Feature Branch**: `062-keyless-receipts`

**Created**: 2026-11-30

**Status**: Draft

**Input**: GitHub issue [#56](https://github.com/rune-task-runner/rune/issues/56), the follow-up
that specs 060 (signed receipts, `rune verify`, Git notes) and 061 (CI reuse) left out: "Reuse
cosign/Sigstore blob-signing formats where practical. Specify first-use local/offline signing
and trusted CI identity configuration; do not require an interactive OIDC login for every local
test or reuse release credentials." Acceptance: "Local/offline and trusted CI signing modes have
documented setup and trust policies; tasks cannot access signing credentials." Related: receipts
(spec 060), reuse (spec 061), release signing (`docs/releasing.md`).

## Overview

Today CI signs receipts with an Ed25519 key kept in a repository secret. Someone has to create
the key, store it, rotate it, and publish the public half where a pull request cannot change it,
and anyone who reads the secret can sign receipts as CI for as long as the key lives.

This feature lets a CI job sign its receipts with its own identity instead. The job proves who
it is with the identity token its CI platform issues (in GitHub Actions: the repository, the
workflow file and the ref it ran for). Sigstore's public certificate authority certifies a
short-lived key for that identity, and the public transparency log records each signature. No
key is created or stored. Whoever checks a receipt names the identity they trust, not a key.

```text
# In a GitHub Actions job with `permissions: id-token: write`:
$ RUNE_RECEIPT_SIGNER=sigstore rune test
ok  	example/pkg	0.412s

# Anywhere, later:
$ rune verify --issuer https://token.actions.githubusercontent.com \
    --identity https://github.com/acme/app/.github/workflows/ci.yml@refs/heads/main HEAD test
test: passed at a1b2c3d (cli, CI=true, GITHUB_ACTIONS=true, ..., signed by https://github.com/acme/app/.github/workflows/ci.yml@refs/heads/main)
working tree: matches a1b2c3d
```

| Question | Answer |
|---|---|
| Who turns it on? | The CI job, with `RUNE_RECEIPT_SIGNER=sigstore`. Without it, signing is exactly as in spec 060 |
| What does the job need? | An identity token: in GitHub Actions the `id-token: write` permission; elsewhere `SIGSTORE_ID_TOKEN` |
| Is a key stored anywhere? | No. Each key lives in Rune's memory for at most the certificate's lifetime |
| Can a task sign as CI? | Rune removes the token and the means to request one from every task's environment |
| Who is trusted? | Whoever checks names the identity and its issuer: `--identity` or `--identity-regexp` with `--issuer`, on `rune verify`, `rune receipt attach`, and for reuse `--reuse-identity`, `--reuse-identity-regexp` and `--reuse-issuer` |
| Does it need the network? | Signing does, at the start of the run and for each receipt. Checking a keyless receipt does when an identity is trusted. Nothing else changes |
| What becomes public? | The transparency log keeps the signing certificate, which names the identity, and digests of each receipt; never the receipt's content |
| What about local runs? | Unchanged: this machine's key, created on first use, no login |

### Out of scope

- **Interactive login for local signing.** A developer's receipts are signed with the machine key
  as in spec 060. A browser login per run is what the issue says not to require.
- **Private Sigstore instances and offline checking.** Rune signs with, and checks against, the
  public Sigstore instance only, and fetches its trust root when it needs it. A trust root file,
  another certificate authority or another log is a later spec.
- **Keyless signing in workflows that `rune ci github` writes.** A hand-written step sets the
  variable and the permission; a later spec may generate them.
- **Matching more of the certificate than identity and issuer**, such as the event that
  triggered the workflow or a repository ID. The identity names the repository, the workflow and
  the ref, which is what the documented policies need.
- **Several issuers in one command.** All trusted identities of one command share one issuer.
- **Changing the receipt format.** The signed statement and its version are those of spec 060;
  only the envelope around it differs.

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A CI job signs receipts with its identity (Priority: P1)

A maintainer turns on keyless signing in the CI job that runs `rune lint test`: the job gets
permission to request an identity token, and the step sets `RUNE_RECEIPT_SIGNER=sigstore`. No
secret is created. Each receipt the run writes is signed for the job's identity and recorded in
the public transparency log. A task in the run cannot obtain a token or sign anything.

**Why this priority**: This is the feature: CI evidence without a long-lived key.

**Independent Test**: In a fixture CI environment that issues identity tokens, run tasks with
keyless signing on, then check that each receipt is a keyless receipt for the fixture identity,
that a task printing its environment sees no token or token request variable, and that
verification with that identity accepts the receipts.

**Acceptance Scenarios**:

1. **Given** a Runefile with `set receipts` and a job that can obtain an identity token, **When**
   `rune lint test` runs with `RUNE_RECEIPT_SIGNER=sigstore`, **Then** both receipts are signed
   for the job's identity, each with its transparency log entry, and no key file is created.
2. **Given** keyless signing on, **When** a task body reads its environment, **Then** it finds
   neither the token, nor the variables that let it request one, nor `RUNE_RECEIPT_SIGNER`.
3. **Given** keyless signing on and no way to obtain a token, **When** Rune starts a run that
   records receipts, **Then** it stops before any body with an error that says how to grant the
   job a token.
4. **Given** keyless signing on, **When** the transparency log cannot be reached for one receipt,
   **Then** that receipt is not written, a warning says so, and the run's result and exit status
   are what they would be without receipts.
5. **Given** a run longer than one certificate's lifetime, **When** a task finishes after the
   first certificate expired, **Then** its receipt is signed with a new key and certificate and
   verifies.
6. **Given** keyless signing on, **When** a task body starts `rune`, **Then** that nested run
   signs with the machine key, never with the job's identity.

---

### User Story 2 - A reviewer trusts receipts by identity (Priority: P1)

A reviewer, or a later CI step, checks that `test` passed at a commit, trusting only receipts
signed for the main branch's workflow of their repository. They name the identity and its issuer;
receipts signed for any other identity, by another authority, or tampered with in any way are
not evidence.

**Why this priority**: A signature nobody can check against a stated identity proves nothing.

**Independent Test**: Build one keyless receipt per adversarial case and check `rune verify`'s
verdict and reason for each, with and without the identity flags.

**Acceptance Scenarios**:

1. **Given** a keyless receipt of a passing run on the revision's files, **When** `rune verify`
   runs with its identity and issuer, **Then** the task is verified and the output names the
   identity as the signer.
2. **Given** the same receipt, **When** `rune verify` runs with no identity flags, or with
   another identity, or with another issuer, **Then** the task is not verified, the reason is an
   untrusted signer, and the identity the receipt claims is shown.
3. **Given** `--identity-regexp` whose pattern matches only part of the identity, **When**
   `rune verify` runs, **Then** the receipt is not trusted: a pattern must match the whole
   identity.
4. **Given** a keyless receipt with one byte of its statement or signature changed, a
   certificate from another authority, no transparency log entry, a log entry for other content,
   no certificate transparency timestamp, or a signature made outside the certificate's validity,
   **When** `rune verify` runs with the identity and issuer, **Then** the task is not verified
   and the reason is a bad signature.
5. **Given** keyless receipts and keyed receipts for the same task, **When** `rune verify` runs
   with both `--key` and `--identity`, **Then** each is judged by its own kind of trust and the
   newest accepted one wins, as in spec 060.
6. **Given** `--identity` without `--issuer`, `--issuer` without an identity, or an invalid
   pattern, **When** `rune verify` runs, **Then** it is a usage error.
7. **Given** identity flags and no network, **When** `rune verify` runs, **Then** it fails with a
   message saying the Sigstore trust root could not be fetched, and verifies nothing.
8. **Given** `rune verify --json`, **When** a keyless receipt is reported, **Then** the receipt
   summary names the identity as its signer and gives its issuer.

---

### User Story 3 - CI reuses evidence signed by a trusted identity (Priority: P2)

CI on a pull request signs keylessly and attaches its receipts to the merge preview. CI on
`main` trusts receipts signed by the repository's CI workflow for any pull request or for
`main`, and skips `[reuse]` tasks that passed on exactly the same files, as spec 061 does for
keys.

**Why this priority**: Reuse is where CI evidence saves time; without it keyless receipts only
serve review.

**Independent Test**: Sign a passing receipt keylessly for a fixture identity, then run the task
with `--reuse-issuer` and `--reuse-identity` or `--reuse-identity-regexp`, and check the reuse,
the notice and the refusals.

**Acceptance Scenarios**:

1. **Given** a qualifying keyless receipt, **When** `rune --reuse-issuer I --reuse-identity S
   TASK` runs, **Then** the body does not run, and the notice names the receipt and the identity
   that signed it.
2. **Given** that receipt, **When** the identity or issuer given differs, or the receipt fails
   any check of User Story 2, **Then** the task runs and the notice gives the reason.
3. **Given** `--reuse-key` and `--reuse-identity` together, **When** reuse is tried, **Then**
   receipts signed by either count.
4. **Given** reuse identity flags and a Sigstore trust root that cannot be fetched, **When** Rune
   starts, **Then** it stops before any task with a message that says so.
5. **Given** `rune ci run` with the reuse identity flags, **When** a qualifying receipt exists,
   **Then** the task is reused as on the command line.

---

### User Story 4 - Keyless receipts travel in notes (Priority: P2)

The pull request job attaches its keyless receipts to the commit's note and pushes the notes
ref, naming its own identity as the one to attach. A reviewer fetches the notes and verifies.

**Why this priority**: Notes are how receipts reach anyone who did not run the job.

**Independent Test**: Attach keyless receipts with `--identity` and `--issuer`, push and fetch
the notes through a bare remote, and verify in the clone.

**Acceptance Scenarios**:

1. **Given** keyless receipts for the revision, **When** `rune receipt attach --issuer I
   --identity S` runs, **Then** they are added to the note; **When** it runs without identity
   flags, **Then** they are not, and it says no receipt was found to attach.
2. **Given** a note that holds both keyless and keyed receipts, **When** `rune verify` runs with
   the matching trust, **Then** both kinds are read.

---

### Edge Cases

- **`RUNE_RECEIPT_SIGNER` set to anything but `sigstore`**: usage error before any task, naming
  the accepted value.
- **`RUNE_RECEIPT_SIGNER=sigstore` and `RUNE_RECEIPT_KEY` both set**: usage error before any
  task: the run would not know which to sign with.
- **Both `SIGSTORE_ID_TOKEN` and the GitHub Actions token variables set**: the explicit token is
  used.
- **A token the certificate authority refuses (expired, wrong audience, unknown issuer)**: the run
  stops before any body with the authority's reason.
- **The certificate authority or the trust root unreachable at the start**: the run stops before
  any body.
- **`rune receipt key` with keyless signing on**: usage error: there is no key to print.
- **A run without `set receipts`, a `--list`, `--dry-run` or `--summary`, or a run that records no
  receipt**: keyless signing contacts nothing.
- **A Runefile outside a git repository**: keyless receipts are signed as keyed ones are, with
  the Runefile's digest as their subject.
- **`rune mcp` and `rune serve` with keyless signing on**: their receipts are signed keylessly
  too; nothing else about them changes.
- **Parallel tasks finishing together**: each receipt is signed once, and a certificate renewal
  happens once.
- **A keyless receipt read by a Rune that predates this feature**: reported as malformed, never
  accepted.
- **A keyless receipt and no identity flags**: `unknown-signer`, with the identity the receipt
  claims, and nothing is fetched from the network.
- **`--reuse-max-age` with only identity reuse flags**: allowed, as with `--reuse-key`.
- **Reuse identity flags without `set receipts`, or outside a git repository**: usage error, as
  for `--reuse-key`.
- **An identity token that names a reusable workflow**: the identity is the reusable workflow
  the certificate names; the documentation says which value to trust.

## Requirements *(mandatory)*

### Functional Requirements

**Turning keyless signing on**

- **FR-001**: Rune MUST sign receipts keylessly when the environment variable
  `RUNE_RECEIPT_SIGNER` is `sigstore`. Any other non-empty value MUST be a usage error before
  any task runs. Unset or empty, signing MUST be exactly as in spec 060.
- **FR-002**: `RUNE_RECEIPT_SIGNER=sigstore` together with `RUNE_RECEIPT_KEY` MUST be a usage
  error before any task runs.
- **FR-003**: The identity token MUST come from `SIGSTORE_ID_TOKEN` when it is set, else from
  the GitHub Actions token service the job's environment names. No other source is read, and
  Rune never opens a browser or asks for a login.
- **FR-004**: When keyless signing is on, Rune MUST read `RUNE_RECEIPT_SIGNER`,
  `SIGSTORE_ID_TOKEN` and the GitHub Actions token request variables once at start and remove
  them from its own environment, so that no task body, hook or child process inherits them. When
  it is off, the token variables MUST be left as they are; `RUNE_RECEIPT_SIGNER` itself is
  removed whenever it is set.
- **FR-005**: In a run that will record receipts, Rune MUST obtain a token and a certificate for
  a new short-lived key before the first body runs. When it cannot, the run MUST stop before any
  body with an error that names the cause and, when no token source exists, how to provide one.
- **FR-006**: Keyless signing MUST use the public Sigstore instance's certificate authority,
  transparency logs and timestamp authorities, as that instance's published signing
  configuration selects them.

**Signing**

- **FR-007**: Each receipt MUST be signed with a key certified for the job's identity, recorded
  in the transparency log, and written as one line: a standard Sigstore bundle whose content is
  the receipt's signed envelope, with the certificate and the log entry. The signed statement and
  the receipt format version MUST be those of spec 060.
- **FR-008**: When the certificate would not be valid when a receipt is signed, Rune MUST obtain
  a new key and certificate first. Concurrent receipts MUST share one renewal.
- **FR-009**: A receipt that cannot be signed or logged MUST NOT be written, MUST produce a
  warning, and MUST NOT change the run's result or exit status (spec 060 FR-024). A record without
  a verified certificate and log entry MUST never be written as signed.
- **FR-010**: Each key MUST exist only in Rune's memory and MUST NOT be written anywhere.
- **FR-011**: `rune receipt key` MUST be a usage error when keyless signing is on.

**Trusting identities**

- **FR-012**: `rune verify` and `rune receipt attach` MUST take `--identity IDENTITY` and
  `--identity-regexp PATTERN`, both repeatable, and `--issuer URL`. An identity or pattern without
  an issuer, an issuer without an identity or pattern, and a pattern that does not compile MUST be
  usage errors. A pattern MUST match the whole identity.
- **FR-013**: The run command and `rune ci run` MUST take `--reuse-identity`,
  `--reuse-identity-regexp` and `--reuse-issuer` with the same rules. They turn reuse on as
  `--reuse-key` does and are subject to the same usage errors of spec 061 FR-005;
  `--reuse-max-age` MUST be accepted with any of `--reuse-key`, `--reuse-identity` or
  `--reuse-identity-regexp`.
- **FR-014**: A keyless receipt MUST be trusted only when all of these hold: its certificate
  chains to the certificate authority of the public Sigstore trust root; the certificate carries
  a certificate transparency timestamp from a log of that trust root; the signature is recorded
  in a transparency log of that trust root, and the entry is for exactly this envelope; the
  signature was made while the certificate was valid, as the log or a timestamp authority of the
  trust root attests; the envelope's signature verifies with the certified key; the certificate's
  identity equals a trusted identity or fully matches a trusted pattern; and its issuer equals
  the trusted issuer.
- **FR-015**: A keyless receipt whose identity or issuer is not trusted MUST have the reason
  untrusted signer, and one that fails any other condition of FR-014 MUST have the reason bad
  signature. Trusted keys never trust a keyless receipt, and trusted identities never trust a
  keyed one.
- **FR-016**: The trust in identities MUST be exactly what the command was given. This machine's
  key, `RUNE_RECEIPT_KEY`, the job's own identity, the Runefile, notes, claims and the
  environment MUST NOT add a trusted identity.
- **FR-017**: Rune MUST fetch the public Sigstore trust root only when an identity is trusted,
  once per command or run (each `--watch` re-run is a run), and MUST NOT write it to disk. When it cannot be fetched, `rune verify` and
  `rune receipt attach` MUST fail without a verdict, and a run with reuse identity flags MUST stop
  before any task.
- **FR-018**: With no identity trusted, deciding a keyless receipt MUST NOT use the network.

**Reporting**

- **FR-019**: Wherever Rune names the signer of a receipt (verify's text and JSON output, reuse
  notices), a keyless receipt's signer MUST be its certificate's identity, and the JSON summary
  MUST also give the issuer. For a receipt that is not trusted, the identity shown is the one it
  claims.
- **FR-020**: The reason texts for an untrusted signer and a bad signature MUST say whether the
  receipt is keyless, so a reader knows whether to check keys or identities.

**Unchanged behavior**

- **FR-021**: Without `RUNE_RECEIPT_SIGNER` and without identity flags, every command MUST behave
  and print exactly as before this feature, except that the usage error for `--reuse-max-age`
  without reuse trust and the help texts name the new flags.
- **FR-022**: Keyed and keyless receipts MUST coexist in the receipts directory and in notes, and
  MUST be judged by spec 060's and 061's rules once their signature is trusted.

**Documentation**

- **FR-023**: The documentation MUST cover: turning keyless signing on in GitHub Actions and with
  `SIGSTORE_ID_TOKEN`; the identity a GitHub Actions job gets, for a branch, a pull request and a
  reusable workflow; trusting identities in verify, attach and reuse, with a GitHub Actions
  example that signs on pull requests and reuses on `main`; what becomes public in the
  transparency log; and the trust model's limits: any step of a job with the token permission can
  sign as that job, a same-repository pull request can change its own workflow, a pattern that
  matches more identities trusts more signers, and checking needs the network.
- **FR-024**: The reference documentation of every new flag and variable MUST be updated, and the
  receipt format section MUST describe the keyless envelope.

### Key Entities

- **Signing mode**: how this run signs: the machine key, a CI key (spec 060), or keyless.
- **Identity token**: the CI platform's short-lived statement of who the job is; used once per
  certificate, never stored, never given to a task.
- **Certificate**: the certificate authority's statement that a short-lived key belongs to an
  identity from an issuer, for a few minutes.
- **Keyless receipt**: a receipt whose envelope is a Sigstore bundle: the signed statement, the
  certificate and the transparency log entry.
- **Trusted identity**: an identity, exact or as a pattern, with its issuer, that the person
  checking receipts or reusing them names.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: In a fixture job that issues identity tokens, 100% of the receipts of a keyless run
  verify with the fixture identity and issuer, and 0 key files are created.
- **SC-002**: For each of 10 adversarial fixtures (untrusted identity, other issuer, pattern
  matching part of the identity, changed statement, changed signature, certificate from another
  authority, no log entry, log entry for other content, no certificate transparency timestamp,
  signed after the certificate expired), `rune verify` reports the task not verified, and reuse
  runs the body, every time.
- **SC-003**: A task body of a keyless run finds 0 of the token, the token request variables and
  the signing mode variable in its environment.
- **SC-004**: With no token source, 0 task bodies run; with the transparency log failing for one
  receipt, the run's exit status is the same as without receipts.
- **SC-005**: Without the signing variable and without identity flags, every existing test and
  golden file passes unchanged.
- **SC-006**: Deciding a keyless receipt with no identity trusted makes 0 network requests.
- **SC-007**: After attach on a commit, push and fetch through a bare remote, a keyless receipt
  verifies in the clone with the identity and issuer.

## Assumptions

- Specs 060 and 061 are in place: receipts, snapshots, notes, verification and reuse work as they
  describe.
- GitHub Actions is the main CI platform of Rune's users and of the workflows Rune generates;
  `SIGSTORE_ID_TOKEN` is the convention Sigstore's own tools use for every other platform (GitLab
  CI's `id_tokens`, for example).
- The public Sigstore instance is reachable from CI. A job that cannot reach it uses a CI key as
  in spec 060.
- Publishing the identity in the public transparency log is acceptable for a job that opts in;
  the documentation says what is published so a private repository can decide.
- The certificate lifetime the public certificate authority grants (minutes) is shorter than many
  CI runs, so renewal within a run is required, not optional.
- The person who writes the checking step chooses the trusted identity; the documentation
  recommends one that a contributor under test cannot sign as, and states what a pattern that
  includes pull requests trusts.
- Requiring a certificate transparency timestamp and a log entry matches what Sigstore's own
  tools require by default, and what Rune already requires to verify its release signature.
