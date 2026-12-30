# Give a task a credential

> How to fetch a credential for one task when it runs, without giving it to the agent, the
> other tasks or a file. Part of the [guides](README.md); full syntax in the
> [language guide](../runefile.md#attributes).

## Concept

`[secret("NAME", from="provider:reference")]` names an environment variable and where its value
comes from. Rune fetches it with your own signed-in session right before the task's body starts:

```rune
# Deploy the service.
[network]
[secret("AWS_PROFILE", from="aws-sso:prod-deployer")]
[secret("DB_PASSWORD", from="vault:database/creds/app#password")]
deploy env:enum("staging", "production"):
    ./scripts/deploy.sh {{env}}
```

Only the body of `deploy` and its [`[verify]`](verify.md) check get the variables. Its
dependencies, its `&&` and `||` hooks, other tasks, the command line, the MCP server's own
environment and the agent do not. A hook that needs a credential has a `[secret]` of its own.

Rune masks every fetched value as `***` in everything it prints or returns, and
`set unmasked` does not exempt it.

## Providers

Rune runs the provider's own command line program, which must be on your `PATH`. Sign in before
you run the task: Rune never starts a sign-in. The program runs without the directories of your
project, and without relative ones, on its `PATH`, so it cannot pick up an interpreter a task
wrote there.

| Reference | Gives | Program | Sign in |
|---|---|---|---|
| `aws-sso:PROFILE` | the AWS variables, see below | `aws` (version 2) | `aws sso login --profile PROFILE` |
| `vault:PATH#FIELD` | one field of a Vault secret | `vault` | `vault login` |
| `op://VAULT/ITEM/[SECTION/]FIELD` | one field of a 1Password item | `op` | `op signin` |
| `gcp-sm:projects/P/secrets/S/versions/V` | one version of a Secret Manager secret | `gcloud` | `gcloud auth login` |

A reference is fixed text. `{{...}}` in it is an error, so no argument can choose another secret.
Write names, not values: the reference is in the Runefile and in error messages.

**AWS.** Bind `aws-sso:` to `AWS_PROFILE`. The body does not get that variable: it gets
`AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN` and
`AWS_CREDENTIAL_EXPIRATION` for the profile, and every other AWS identity variable of your shell
is removed, the `AWS_BEARER_TOKEN_...` ones included. The region is not part of the credentials: set `AWS_REGION` with `[env]`.
The role of the EC2 instance or container Rune runs on is never used, so a profile that takes its
credentials from there (`credential_source`) does not work here.

**Vault.** `PATH` is the one `vault read` takes: for a KV version 2 engine it has `data/` in it,
such as `secret/data/app`. Two variables of one path come from one read, so a generated user name
and password belong together. `VAULT_ADDR` and `VAULT_NAMESPACE` come from your environment, not
from the Runefile or its dotenv file.

**1Password.** With the desktop app's integration, the app may ask you to approve the read.

## When the credential is fetched and given back

1. The dependencies run, and the task's own gates: `[agent-allow]`, the sandbox, `[confirm]`.
2. Rune fetches all the task's secrets. When one fails, the body does not run, and neither do
   the `||` hooks.
3. The body and its check run.
4. Rune revokes a Vault lease, also when the task failed or was cancelled, before the hooks run.
   A cancelled body that does not end is waited for 6 seconds.
   When an agent's call is cancelled, its programs get an interrupt and 2 seconds to clean up.
   Windows has no such interrupt, so there they are ended at once.

A Vault lease that can be renewed is renewed while the task runs. A renewal or a revocation that
fails is a warning, which an MCP server also prints on its own standard error. AWS credentials are not renewed: give the profile a session that is longer
than the task. A credential that cannot be renewed and ends within a minute is refused.

`--list`, `--dry-run` and `rune analyze` fetch nothing, and neither does a [cached](caching.md)
task without a check.

## Errors

```text
rune: task "deploy" was not run: secret DB_PASSWORD (vault:database/creds/app#password): access was denied
```

| Message | What to do |
|---|---|
| `the vault program was not found on the PATH` | Install the program. |
| `vault was found inside the project, ...` | A task could have written that program. Use one outside the project. |
| `the session has ended or was never started; sign in with "..."` | Run the command it names. |
| `access was denied` | Your account may not read it. Vault can also answer this for an ended session. |
| `it was not found`, `it has no field "..."` | Check the reference. |
| `vault did not answer within 30s` | Check the network, and that the program does not wait for you. |
| `the value is too short to be masked` | A value needs a line of at least 4 bytes. |

The provider's own message is not shown, since it can hold parts of a secret. Run the program
yourself to see it. Rune never falls back to another identity.

## With AI agents

An agent's call that can reach a `[secret]` task is refused until you allow it. Name the task and
the reference when you start the server:

```sh
rune mcp --allow-secret deploy=aws-sso:prod-deployer \
         --allow-secret 'deploy=vault:database/creds/app#password'
```

The allowance holds for the Runefile, the settings and the `set dotenv` file the server started
with. When one changes, Rune refuses the task's secrets until you restart the server, so an agent that edits the Runefile
cannot use them. Undoing the change restores them. See
[Secrets for a call](../mcp.md#secrets-for-a-call).

Rune fetches outside the sandbox and the task runs in it. A `[secret]` gives no network: a
deployment still needs `[network]`.

## Least privilege

- Make a role or policy for the task that can do what the task does and nothing else.
- Prefer credentials that end: IAM Identity Center sessions and Vault dynamic secrets.
- Put `[confirm]` on a task that changes production, and `[agent-allow]` on the parameters an
  agent may choose.
- Do not start the MCP server with a credential in its environment. Tasks inherit it.

## Limits

- **`gcloud` finds Python on your `PATH`.** Rune drops the project's directories from it, but does
  not follow a `python3` link in another directory. Do not link one to the project's `.venv`.
- **You trust the task's code.** The body has the credential and can send it anywhere it can
  reach. Rune checks the Runefile, not the scripts it runs: an agent that can edit
  `scripts/deploy.sh` can use what `deploy` gets. Review such scripts, or keep them where the
  agent cannot write.
- **Without a sandbox a task can use your session itself.** With `--sandbox off`, or on the
  command line, a body can run `aws` or `vault` as you.
- **Masking finds the value as it is.** An encoded or cut value passes, as does a line shorter
  than 4 bytes of a longer value. See [Secret masking](secret-masking.md).
- **The task's output goes through a pipe**, not directly to the terminal, so that it can be
  masked. Programs that look for a terminal may drop colors or progress bars.
- **The reference is not part of the cache key.** A `[cache]` task does not run again because the
  secret changed.
- **In CI the job signs in itself.** A [generated workflow](ci-github.md) does not do it.

## What it cannot be combined with

An `(agent)` task would hand the credential to its agent, and a `[service]` outlives it. Both are
static errors (`RUNE2027`), and so is a secret called `RUNE_AGENT_RUN`, which Rune sets itself. A
service can depend on a task that has a `[secret]`.

---

**Next:** [Secret masking](secret-masking.md) · [Using Rune with AI agents](../mcp.md) · [Check a task's result](verify.md)
