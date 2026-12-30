# Data Model: Task Secrets

## Binding (`ast.SecretSpec`)

| Field | Type | Rule |
|---|---|---|
| `SecretSpec.Name` | string | `[A-Za-z_][A-Za-z0-9_]*`, once per task, not also in `[env]` |
| `SecretSpec.From` | string | parses as a Reference; no `{{` |

`AWS_PROFILE` goes with `aws-sso:` and with nothing else, both ways.

## Reference (`secrets.Ref`)

| Field | Type | Rule |
|---|---|---|
| `Ref.Provider` | enum | `aws-sso`, `vault`, `op`, `gcp-sm` |
| `Ref.Path` | string | per [contracts/providers.md](contracts/providers.md) |
| `Ref.Field` | string | Vault only, required there |

## Allowance

`TASK=REFERENCE`, both exact text. Valid while the load's definition and configuration digests equal
those of the server's first load.

## Credentials (`secrets.Credentials`)

| Field | Type | Rule |
|---|---|---|
| `Credentials.Env` | list of `NAME=value` | added to the body's environment, last |
| `Credentials.Drop` | list of names | removed from it first |
| `Credentials.Values` | list | what is masked; each 4 bytes to 64 KiB with no zero byte |
| `lease.expires` | time or none | at least one minute away when fetched, unless a lease can renew it |
| `Credentials.leases` | list | id, duration, renewable |

Life: fetched, masked, given to the body, given to the check, released. Release happens once, on every
way out.
