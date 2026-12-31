# Research: Give a Task Its Credentials at Run Time, Not the Agent

Sources, read on 2026-12-30: the AWS CLI reference for `configure export-credentials` and the
`config-vars` topic, Vault's `read`, `lease renew`, `lease revoke`, `commands` and lease pages and
the KV v2 API, 1Password's `op read` and secret reference pages, and gcloud's
`secrets versions access`. No provider was called.

## R1. Provider tools, not SDKs

**Decision**: run the provider's own program: `aws`, `vault`, `op`, `gcloud`.

**Rationale**: the operator's session lives there: SSO caches, token helpers, the desktop app. Rune
then holds no provider credentials and gains no dependencies.

**Alternatives**: four SDKs. Large, and each would need its own login handling.

## R2. Reference forms

**Decision**:

| Form | Command |
|---|---|
| `aws-sso:PROFILE` | `aws configure export-credentials --profile PROFILE --format process` |
| `vault:PATH#FIELD` | `vault read -format=json PATH` |
| `op://VAULT/ITEM/[SECTION/]FIELD` | `op read --no-newline REFERENCE` |
| `gcp-sm:projects/P/secrets/S/versions/V` | `gcloud secrets versions access V --secret=S --project=P --format=json --quiet` |

Each part has a closed set of characters and cannot start with `-`, so it cannot become an option.
1Password's own form is kept. Its query parameters are not supported.

**Rationale**: `vault read` with the API path covers KV v1, KV v2 (`secret/data/app`, whose values are
one level deeper) and dynamic secrets. `--format=json` gives the payload in base64, which gcloud
documents as the way around its UTF-8 output; both base64 alphabets are accepted, because the page
does not name one.

## R3. AWS as environment variables

**Decision**: `AWS_PROFILE` in the attribute stands for the bundle. The body gets
`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN` and `AWS_CREDENTIAL_EXPIRATION`.
`AWS_PROFILE`, `AWS_DEFAULT_PROFILE` and the other identity variables are removed. Two more secrets
that set one of these names next to it are a static error. The region is the author's to set.

**Rationale**: no file to protect and remove, and it works in the sandbox. Some SDKs prefer
`AWS_PROFILE` to keys, so it must go.

**Alternatives**: a private config file with the profile. It would survive a crash. A
`credential_process` that calls back would renew, but needs a channel into the sandbox.

## R4. The provider's environment

**Decision**: the environment Rune was started with, less the AWS identity variables for `aws`; the
user's home as the directory; no standard input; a process group of its own; 30 seconds. The program
is looked up on `PATH` and refused when it, or a link that leads to it, lies inside the project.

**Rationale**: a dotenv file or `set export` could set `VAULT_ADDR` and have the operator's token sent
elsewhere. An agent can write both. Version managers read a file in the working directory, so the
project is not it. A program in the project would run outside the sandbox with the operator's session.

## R5. Errors without provider text

**Decision**: the tool's standard error is searched for known phrases (session, then denied, then
missing) and dropped. The message has our words, the reference and, for a session, the sign-in
command. Anything else is "failed (exit status N)".

**Rationale**: an error can quote a response. The order matters: AWS says that a missing token "does
not exist", and Google says of a denied secret that "it may not exist".

## R6. Where the fetch happens

**Decision**: in `executeTask` and `executeFailHook`, after every gate, right before the body; on a
cache hit or reuse, only when a check will run. One `credentials` value per run of a task, released by
a `defer` next to the check's directories.

**Rationale**: that is the last point before a process starts, and both of the processes that get the
values are started below it. A failed fetch is a body that did not run, so `||` hooks do not fire, as
for a refused confirmation.

## R7. A mask set that grows

**Decision**: `(*mask.Set).Growing()` returns a copy that is never "empty" and takes `Add(values)`.
A run that can reach a `[secret]` uses one, made before its writers; others keep today's set.

**Rationale**: every surface already masks through the set of the adapter or the run: writers, the
problem reader, the failure summary, receipts, error text. Giving a call its own copy covers all of
them and keeps two calls apart. "Never empty" makes the existing "skip wrapping for an empty set"
right without touching it. `Add` takes values, not names, so `unmasked` cannot apply.

**Alternatives**: wrapping only the writers of the one body. It misses error text, problems and
receipts.

## R8. Allowances

**Decision**: `--allow-secret TASK=REFERENCE`, repeatable, on `rune mcp` and `rune serve`. The
reference must be one the task declares, or the server does not start. The check walks everything the
call can reach. A load whose definition or configuration digest differs from the first one's holds no
allowance.

**Rationale**: flags are how the operator grants destructive tasks. The task is part of it, so another
task cannot use the reference. The digests exist for plans (spec 051) and cover the composed Runefile,
the settings and the dotenv entries. The dotenv file of a Runefile with a `[secret]` is watched for
it. Values are not split on commas, which references may contain.

**Alternatives**: a file. It needs a format, a place and a rule against being inside the project.

## R9. Other agent-started runs

**Decision**: the command line in an agent's run (`RUNE_AGENT_RUN`) and the endpoint of an `(agent)`
task hold no allowances, so the same check refuses.

## R10. Leases

**Decision**: a Vault answer with a `lease_id` is a lease. From when it is read until the task ends it is renewed at half of
its remaining time, until an answer says it is not renewable or adds less than a second. A renewal that
fails is a warning once and is tried again at half of what is left. The lease is revoked at the end with a context that ignores the cancellation, 10 seconds at most,
also when it looks expired: the answer of a renewal can have been lost. KV reads can
report a duration without an id: not a lease, not an expiry.

## R11. Values Rune refuses

**Decision**: empty, a zero byte, no line of four bytes, over 64 KiB, or AWS credentials without both
keys or with an unreadable expiry.

**Rationale**: four bytes is the mask's own minimum. 64 KiB is under Linux's limit for one variable.

## R12. Combinations

**Decision**: `[secret]` on an `(agent)` task and on a `[service]` is a static error. A service may
depend on a task with a secret.

## R13. Not done

Showing the references in the approval question, recording them in the audit log, GCP access tokens
for a service account, `op` query parameters, and removing the operator's own provider variables from
other tasks. The last is documented: do not start the server with a provider token in its environment.
