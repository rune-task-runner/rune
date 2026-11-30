# Quickstart: Validate Keyless Signing

Keyless signing needs an identity token and the public Sigstore instance, which a laptop does
not have. Validation therefore has three parts: the automated end-to-end tests, which use a
private Sigstore through the `-tags runetest` hook; local checks that need no token; and one real
run in GitHub Actions. See [contracts/cli.md](contracts/cli.md) for exact messages.

## 1. Automated, end to end

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test ./test/integration -run 'Keyless' -v
```

Expected: a run with `RUNE_RECEIPT_SIGNER=sigstore` signs every receipt keylessly, through both
`SIGSTORE_ID_TOKEN` and a GitHub Actions token endpoint; a task sees none of the token variables;
`rune verify --issuer ... --identity ...` accepts the receipts; each adversarial fixture is
refused with its reason; reuse by identity skips a `[reuse]` task; attach, push and fetch through
a bare remote keep the receipts verifiable.

## 2. Local checks that need no token

In a git repository with `set receipts` in its Runefile and one task `check`:

```sh
RUNE_RECEIPT_SIGNER=other rune check                 # exit 2: unknown signer
RUNE_RECEIPT_SIGNER=sigstore RUNE_RECEIPT_KEY=x rune check   # exit 2: both set
env -u ACTIONS_ID_TOKEN_REQUEST_URL -u SIGSTORE_ID_TOKEN \
  RUNE_RECEIPT_SIGNER=sigstore rune check            # exit 2, no body ran: needs an identity token
RUNE_RECEIPT_SIGNER=sigstore rune receipt key        # exit 2: no key to print
rune verify --identity x HEAD check                  # exit 2: --issuer is required
rune verify --issuer https://token.actions.githubusercontent.com HEAD check   # exit 2
rune verify --issuer i --identity-regexp '(' HEAD check                         # exit 2
rune --reuse-identity x check                        # exit 2: --reuse-issuer is required
rune check                                           # unchanged: signed with the machine key
```

## 3. One real run in GitHub Actions

On a branch of a repository whose Runefile sets receipts, add a job:

```yaml
permissions:
  contents: read
  id-token: write
steps:
  - uses: actions/checkout@v4
  - name: Test
    env:
      RUNE_RECEIPT_SIGNER: sigstore
    run: |
      rune check
      rune verify --issuer https://token.actions.githubusercontent.com \
        --identity "https://github.com/${{ github.workflow_ref }}" HEAD check
```

Expected: the job passes; the verify line names the workflow's identity as the signer; the
receipt in `.rune/receipts/` is one line starting with
`{"mediaType":"application/vnd.dev.sigstore.bundle.v0.3+json"`; and a search of the public
transparency log for the certificate finds the entry.
