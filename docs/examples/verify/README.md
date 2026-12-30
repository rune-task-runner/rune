# Check a task's result

> **Use case:** a deploy command can exit 0 while the new version is not live. Make the task
> fail then.

**Demonstrates:** `[verify("COMMAND")]`  ·  **Guide:** [Check a task's result](../../how-to/verify.md)

**Prerequisites:** none

## Run it

```sh
rune deploy
```

## Expected output

```text
announce: the new version is live
```

Now deploy a version that is not the one in `VERSION`:

```sh
rune deploy staging 1.3.0
```

The body succeeds, the check does not, and `rune` exits 1:

```text
rune: verification of task "deploy" failed: exit status 1; the body had completed, and its effects remain
diagnosing: diagnose
diagnose: deploy failed in its verification with exit 1
```

## How it works

The command of `[verify]` runs after the body, with the same parameters, environment and
directory. `&& announce` runs only when the check passed; `|| diagnose` runs when the body or
the check failed, and `RUNE_FAILED_PHASE` says which. `live-staging.txt` still holds `1.3.0`:
Rune undoes nothing.

For a real deployment, the command asks the service itself:

```rune
[verify("curl -sf --max-time 5 https://{{env}}.example.com/health", timeout="30s")]
deploy env:enum("staging", "production"):
    ./scripts/deploy.sh {{env}}
```
