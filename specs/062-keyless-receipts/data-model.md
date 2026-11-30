# Data Model: Keyless Signing of Receipts

## Signing settings (`cli.Options`, read in `cmd/rune` before any command)

| Field | Source | Rule |
|---|---|---|
| `ReceiptKey string` | `RUNE_RECEIPT_KEY` (spec 060) | unchanged |
| `ReceiptSigner string` | `RUNE_RECEIPT_SIGNER` | `""` or `sigstore`; anything else is a usage error where the signer is prepared; removed from the environment when set |
| `IDToken string` | `SIGSTORE_ID_TOKEN` | read and removed only when `ReceiptSigner` is `sigstore` |
| `GitHubTokenURL string`, `GitHubTokenRequest string` | `ACTIONS_ID_TOKEN_REQUEST_URL`, `ACTIONS_ID_TOKEN_REQUEST_TOKEN` | read and removed only when `ReceiptSigner` is `sigstore` |
| `Sigstore func(ctx context.Context, signing bool) (*receipt.Sigstore, error)` | set by `cmd/rune`: nil in released binaries; in `-tags runetest` binaries, the authority in `RUNE_TEST_SIGSTORE` when set, loaded when the function is called | nil means `receipt.PublicSigstore`; `signing` false asks only for `Trust` |

`ReceiptSigner` set together with `ReceiptKey`: usage error.

## Sigstore (`internal/receipt`)

What keyless signing uses and what a keyless receipt is checked against.

| Field | Meaning |
|---|---|
| `Trust root.TrustedMaterial` | the trusted root: certificate authorities, certificate transparency logs, transparency logs, timestamp authorities |
| `CA sign.CertificateProvider` | issues a certificate for a key and a token |
| `Logs []sign.Transparency` | the transparency logs each signature is recorded in |
| `Timestamps []*sign.TimestampAuthority` | the timestamp authorities, when the signing configuration lists them |

`PublicSigstore(ctx, signing)` fetches the trusted root through TUF and, when `signing`, the
signing configuration, from which it selects the services (research R3). Without `signing` only
`Trust` is set.

## Keyless signer (`internal/receipt`)

| Field | Meaning |
|---|---|
| `sigstore *Sigstore` | the services |
| `token func(context.Context) (string, error)` | the token source of research R2 |
| `now func() time.Time` | the clock renewal is decided by |
| `mu sync.Mutex` | one renewal at a time |
| `key sign.Keypair`, `cert []byte` (DER), `notAfter time.Time` | the current key and certificate, in memory only |

| Operation | Behavior |
|---|---|
| `NewKeyless(ctx, sigstore, token)` | fetches the first certificate; an error means no body runs. `now` is `time.Now`; tests in the package replace it |
| `Sign(ctx, statement) (line []byte, err)` | renews when fewer than 2 minutes of validity remain, signs the DSSE envelope, records it in the logs, gets timestamps, verifies the bundle against `Trust`, returns one compact JSON line with its line break |

## Receipt signer (`internal/cli.receiptSigner`)

Gains one way to sign. Exactly one of these is set:

| Field | When |
|---|---|
| `key ed25519.PrivateKey` | `RUNE_RECEIPT_KEY` or the machine key (spec 060) |
| `keyless *receipt.Keyless` | `RUNE_RECEIPT_SIGNER=sigstore` |

`writeReceipt` signs with whichever is set.

## Trust (`internal/receipt`)

| Field | Meaning |
|---|---|
| `Keys []ed25519.PublicKey` | trusted keys (spec 060 and 061 rules unchanged) |
| `Identities []Identity` | trusted identities |
| `Issuer string` | the issuer every trusted identity must have; set exactly when `Identities` is not empty |
| `Root root.TrustedMaterial` | the trusted root; set exactly when `Identities` is not empty |

`Identity`: `Exact string` or `Pattern *regexp.Regexp` (compiled `^(?:P)$`). `Matches(s)`.

Built by `cli` from flags:

| Command | Identities | Patterns | Issuer |
|---|---|---|---|
| `rune verify`, `rune receipt attach` | `--identity` | `--identity-regexp` | `--issuer` |
| run command, `rune ci run` | `--reuse-identity` | `--reuse-identity-regexp` | `--reuse-issuer` |

## Opening an envelope

| Line | Detected by | Signer | Untrusted | Bad |
|---|---|---|---|---|
| DSSE envelope (spec 060) | no `mediaType` | key ID | key ID not among `Keys` | Ed25519 signature fails |
| Sigstore bundle | `mediaType` starts with `application/vnd.dev.sigstore.bundle` | the leaf certificate's identity, with its issuer | no identity matches, or the issuer differs, or `Identities` is empty | the bundle fails the verifier (research R7) |

Either way the payload must be of type `application/vnd.in-toto+json` and hold a Rune receipt
statement; the rest of judging is spec 060's and 061's.

## Summary (`internal/receipt`, verify's JSON)

| Field | Change |
|---|---|
| `signer` | the certificate's identity for a keyless receipt |
| `issuer` | new, optional: the certificate's issuer, keyless receipts only |

## Test authority (`internal/receipt/sigstoretest`)

| Item | Meaning |
|---|---|
| `Authority` | root and intermediate certificate authority, certificate transparency log key, transparency log key |
| `New()`, `Save(path)`, `Load(path)` | create, and share between processes as a JSON file of PEM blocks |
| `TrustedRoot()` | the trusted root of the authority |
| `CA()` | a `sign.CertificateProvider` issuing for the `iss` and `sub` claims of an unsigned token |
| `Log()` | a `sign.Transparency` recording `dsse` entries with promise and proof |
| `Token(issuer, subject)` | an unsigned token for `CA()` |
| `Sign(statement, SignOptions)` | a bundle line for fixtures: identity, issuer, no certificate transparency timestamp, log time, another authority's log |
