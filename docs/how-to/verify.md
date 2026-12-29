# Check a task's result

> How to make a task fail when its commands succeeded and its result is wrong. Part of the
> [guides](README.md); full syntax in the [language guide](../runefile.md#attributes).

## Concept

A deploy script can exit 0 while the new version never answers. `[verify("COMMAND")]` gives a
task a check that must pass after its body did:

```rune
# Deploy the service.
[verify("curl -sf --max-time 5 https://{{env}}.example.com/health", timeout="30s")]
deploy env:enum("staging", "production"): build && announce || diagnose
    ./scripts/deploy.sh {{env}}

build:
    ./scripts/build.sh

announce:
    @echo "deployed"

diagnose:
    @echo "$RUNE_FAILED_TASK failed in its $RUNE_FAILED_PHASE"
```

The task succeeds only when the body and the check both exit 0.

`[verify]` is not [`rune verify`](receipts.md#verify-a-revision), which checks signed receipts
of past runs against a git revision and runs no task.

## Order

1. The dependencies.
2. The body. When it fails, the check does not run and the failure is the body's.
3. The check, once. A task without a body is checked after its dependencies.
4. The `&&` hooks when the check passed, or the `||` hooks when the body or the check failed.

The `||` hooks run once for either failure, with `RUNE_FAILED_PHASE` set to `body` or
`verification`. They never change the exit code. A task that runs as a `||` hook and has a
`[verify]` of its own is checked too, and its failure is a warning, as any hook's is.

A failed check says that the body had run:

```text
rune: verification of task "deploy" failed: exit status 22; the body had completed, and its effects remain
```

Rune exits with the check's exit code, or with 1 when the check timed out or could not run.
**Nothing is rolled back.** Write a rollback as a task and call it, or call it from a `||` hook.

## What the command sees

The command runs in the file's shell (the built-in one, or `set shell`), whatever runs the
body: a `python` or `agent` task has a shell check. It has the body's parameters, variables,
environment, `[env]` values and directory, and no standard input. `{{...}}` in it is resolved
before the body runs, so a check that cannot be resolved, or that is blank once it is, stops
the task before it does anything. Quote a parameter that anyone can choose with `{{quote(name)}}`; `rune analyze` warns
about one that is not quoted.

Its output goes where the body's goes, with [secrets masked](secret-masking.md).

## Time limit and waiting

`timeout` is a duration from `1s` to `10m`, `1m` when absent, and covers the whole command. At
the limit Rune ends the command and the processes it started. Give each request a shorter limit
of its own, such as curl's `--max-time`.

Rune runs the check once and has no retry option. A service that needs time to come up is
waited for in the command, inside the limit:

```rune
[verify("until curl -sf --max-time 5 https://staging.example.com/health; do sleep 2; done", timeout="2m")]
deploy:
    ./scripts/deploy.sh staging
```

The body is never run again.

## With the cache and receipts

- A [cached](caching.md) body is skipped and its check still runs: the service can be down
  although no input changed. The same holds for a [reused](receipts.md#reuse-evidence-in-ci) one.
- The cache record is written only after the check passed. A failed check removes the record of
  an earlier run, so the next run runs the body.
- A failed check does not take back a receipt or a cache entry that lives elsewhere. With
  `--reuse-key`, a run on the same files reuses the earlier receipt again and only repeats the
  check: run the task without the flag to run its body. In a
  [generated workflow](ci-github.md) a re-run restores the same cache entry: leave `[cache]`
  off a task whose result can break while its inputs stay the same, such as a deployment.
- A [receipt](receipts.md) is signed as `passed` only after the check passed. Its
  `verification` says how the check ended.

## With AI agents

Over MCP the check runs in the same [sandbox](../mcp.md#the-sandbox) rules as the body: a check
that uses the network needs `[network]` on the task. The result says which phase failed, so an
agent does not take a failed check for a deployment that did not happen. See
[Checked tasks](../mcp.md#checked-tasks).

## What it cannot be combined with

A `[service]` task has its `ready` URL, and a `[plan]` task's plan is stored before a check
could fail. Both are static errors (`RUNE2026`), as is a second `[verify]` on a task: join the
commands with `&&`. `--list`, `--dry-run` and `rune analyze` never run a check.

## Limits of a health check

- It proves what the command looked at, at that moment. A service can fail a second later.
- A health endpoint often answers from the old version during a rollout. Check something that
  only the new version has, such as its version string.
- A check that passes without the body proves nothing about the body. Try it once against the
  old state and watch it fail.

## Runnable example

See [examples/verify](../examples/verify/README.md).

---

**Next:** [Dependencies & post-hooks](dependencies-and-hooks.md) · [Caching](caching.md) · [Receipts](receipts.md)
