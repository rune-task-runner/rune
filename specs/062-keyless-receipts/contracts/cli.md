# Contract: Keyless Signing and Identity Trust on the Command Line

## Environment

| Variable | Read by | Meaning |
|---|---|---|
| `RUNE_RECEIPT_SIGNER` | every `rune`, at start | `sigstore` signs receipts keylessly. Removed from Rune's environment when set, whatever its value |
| `SIGSTORE_ID_TOKEN` | every `rune`, at start, only with `RUNE_RECEIPT_SIGNER=sigstore` | an identity token for audience `sigstore`, used for every certificate. Removed from the environment then |
| `ACTIONS_ID_TOKEN_REQUEST_URL`, `ACTIONS_ID_TOKEN_REQUEST_TOKEN` | the same | GitHub Actions' token service, used when `SIGSTORE_ID_TOKEN` is not set: a token with audience `sigstore` is requested for each certificate. Removed from the environment then |

With `RUNE_RECEIPT_SIGNER` unset or empty, none of the token variables is read or removed.

## Errors where the signer is prepared

Where the signer is prepared: a run with `set receipts` in run mode (before any body), `rune mcp`
and `rune serve` loading a Runefile with `set receipts`, and `rune receipt key`. Each is a usage
error (exit 2), as an invalid `RUNE_RECEIPT_KEY` is today.

| Condition | Message |
|---|---|
| `RUNE_RECEIPT_SIGNER` neither empty nor `sigstore` | `RUNE_RECEIPT_SIGNER: unknown signer "VALUE"; the only signer is sigstore` |
| `RUNE_RECEIPT_SIGNER=sigstore` and `RUNE_RECEIPT_KEY` both set | `RUNE_RECEIPT_SIGNER=sigstore and RUNE_RECEIPT_KEY are both set; unset one` |
| no token source | `keyless signing needs an identity token: in GitHub Actions give the job "permissions: id-token: write"; elsewhere set SIGSTORE_ID_TOKEN` |
| the GitHub token request fails | `keyless signing: the GitHub Actions identity token could not be requested: ERR` |
| the signing configuration or trusted root cannot be fetched | `keyless signing: the Sigstore signing configuration could not be fetched: ERR` |
| the certificate authority refuses or cannot be reached | `keyless signing: no certificate for the identity token: ERR` |
| `rune receipt key` with keyless signing | `RUNE_RECEIPT_SIGNER=sigstore signs without a key; trust the job's identity instead: rune verify --issuer URL --identity IDENTITY` |

Messages pass through the run's secret mask, as today.

## Per receipt

A receipt that cannot be signed, logged or checked is not written, and the existing warning is
printed on standard error; the run's result and exit status do not change:

```text
warning: receipt for TASK not written: keyless signing: ERR
```

## Flags of `rune verify` and `rune receipt attach`

| Flag | Value | Meaning |
|---|---|---|
| `--identity IDENTITY` | repeatable | trust receipts signed keylessly for exactly this identity |
| `--identity-regexp PATTERN` | repeatable | trust receipts signed keylessly for an identity the whole pattern matches (Go syntax) |
| `--issuer URL` | one | the OIDC issuer every trusted identity must have |

Help text:

```text
--identity IDENTITY        trust receipts signed keylessly for this identity; needs --issuer (repeatable)
--identity-regexp PATTERN  trust receipts signed keylessly for an identity the whole PATTERN matches; needs --issuer (repeatable)
--issuer URL               the OIDC issuer of the trusted identities, such as https://token.actions.githubusercontent.com
```

`--key` is unchanged and may be combined with them.

## Flags of the run command and `rune ci run`

| Flag | Value | Meaning |
|---|---|---|
| `--reuse-identity IDENTITY` | repeatable | skip `[reuse]` tasks that a qualifying receipt signed keylessly for this identity shows passed |
| `--reuse-identity-regexp PATTERN` | repeatable | the same, for an identity the whole pattern matches |
| `--reuse-issuer URL` | one | the OIDC issuer of the reuse identities |

Help text:

```text
--reuse-identity IDENTITY        skip [reuse] tasks that a receipt signed keylessly for IDENTITY shows passed on these files; needs --reuse-issuer (repeatable)
--reuse-identity-regexp PATTERN  as --reuse-identity, for an identity the whole PATTERN matches (repeatable)
--reuse-issuer URL               the OIDC issuer of the --reuse-identity identities
--reuse-max-age DURATION         the oldest receipt that may be reused (default 24h0m0s)
```

Any of `--reuse-key`, `--reuse-identity`, `--reuse-identity-regexp` turns reuse on. The trusted
signers are exactly those given (spec 061 FR-007 extended).

## Usage errors (exit 2, before anything runs)

| Condition | Message |
|---|---|
| `--identity` or `--identity-regexp` without `--issuer` | `--issuer is required with --identity and --identity-regexp` |
| `--issuer` without `--identity` or `--identity-regexp` | `--issuer needs --identity or --identity-regexp` |
| a pattern that does not compile | `--identity-regexp PATTERN: ERR` |
| the same three for reuse | the same messages with `--reuse-` names |
| `--reuse-max-age` without any reuse trust | `--reuse-max-age needs --reuse-key, --reuse-identity or --reuse-identity-regexp` |
| reuse identity flags without `set receipts`, or without a repository | spec 061's messages, naming the first reuse flag given (`--reuse-key`, else `--reuse-identity`, else `--reuse-identity-regexp`) |

For the run command, the identity, issuer and pattern errors are checked first when reuse is
prepared, before the `set receipts` and repository checks. In `--dry-run`, `--summary` and
`--list` the reuse identity flags are not checked, as key files are not read there (spec 061);
the `--reuse-max-age` rule still applies.

## Trust root failure (exit 1)

| Command | Message |
|---|---|
| `rune verify` with identity flags | `verify: the Sigstore trust root could not be fetched: ERR`, before any verdict |
| `rune receipt attach` with identity flags | `receipt attach: the Sigstore trust root could not be fetched: ERR` |
| a run with reuse identity flags | `--reuse-identity: the Sigstore trust root could not be fetched: ERR`, before any task (the flag named is the first identity flag given) |

## Output

`rune verify` text: the signer of a keyless receipt is its identity:

```text
test: passed at a1b2c3d (cli, CI=true, ..., signed by https://github.com/acme/app/.github/workflows/ci.yml@refs/heads/main)
```

Reason texts that change for keyless receipts (keyed texts unchanged):

| Reason | Keyless text |
|---|---|
| `unknown-signer` | `signed by an untrusted identity IDENTITY (issuer ISSUER)` |
| `bad-signature` | `the signature, certificate or transparency log entry does not verify` |

`rune verify --json`: a keyless receipt's summary has `"signer": IDENTITY` and
`"issuer": ISSUER`; `issuer` is absent for keyed receipts.

Reuse notice: `reused: TASK (receipt ID, signed by IDENTITY)`. `not reused:` uses the texts
above.

## Exit status

Unchanged: `rune verify` exits 0 when every task is verified, 1 when one is not or the trust
root cannot be fetched, 2 for a usage error.
