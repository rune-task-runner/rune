# Contract: Command Line and MCP

`rune mcp` and `rune serve`: `--allow-secret TASK=REFERENCE`, repeatable, not split on commas.
A missing `=`, an unknown task, a malformed reference or one the task does not declare is a usage
error (exit 2) before any Runefile code runs.

A failed fetch: exit 1, nothing of the body ran, no `||` hook.

```text
rune: task "deploy" was not run: secret DB_PASSWORD (vault:database/creds/app#password): access was denied
```

A refused agent call is an error result, audit kind `policy`:

```text
task "deploy" was not run: it uses the secret aws-sso:prod-deployer, which the operator has not allowed; they can start the server with --allow-secret 'deploy=aws-sso:prod-deployer'
task "deploy" was not run: the Runefile or its settings changed after the server started, so its secrets are not allowed any more; the operator can check the change and restart the server
```

For a task reached through another: `task "release" was not run: it runs "deploy", which uses ...`.

In a run without a server (an `(agent)` task, a `rune` started by an agent's task):
`... and only the operator of a server can allow one`.

Warnings: `could not renew the lease of REFERENCE`, `could not revoke the lease of REFERENCE; it ends
by itself`, `the credential of REFERENCE expired while the task ran`.
