# Contract: `[secret]`

```text
secret-attr = "[" "secret" "(" STRING "," "from" "=" STRING ")" "]"
```

Any number per task. Both strings are fixed text.

`RUNE2027` (error), with the span of the part at fault:

| Case | Message |
|---|---|
| bad name | `"NAME" is not a variable name` |
| no `from`, unknown or repeated argument | `[secret] needs from="provider:reference"`, `unknown [secret] argument ...`, `... given twice` |
| bad reference | `from "..." ` + the reason |
| `AWS_PROFILE` rule | `aws-sso: gives AWS credentials: bind it to AWS_PROFILE`, `AWS_PROFILE holds a profile, not a credential: bind it from aws-sso:` |
| the mark of an agent's run | `"RUNE_AGENT_RUN" is a variable Rune sets` |
| same name twice, or in `[env]` | `variable "NAME" is set twice` |
| a name of the AWS bundle next to it | `"NAME" is one of the variables AWS_PROFILE sets` |
| `(agent)` | `an (agent) task cannot use [secret]: its agent would hold the credential` |
| `[service]` | `a [service] task cannot use [secret]: the service outlives the credential` |
