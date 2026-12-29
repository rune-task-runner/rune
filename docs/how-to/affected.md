# Run what a change affects: `rune affected`

> Run only the tasks, and the Go packages, that the files you changed can reach, and see
> why each one runs or is skipped. Part of the [how-to guides](README.md).

`rune affected` takes the tasks you would name to `rune`, reads what changed in the working
tree, and runs the ones the change reaches. Everything it cannot judge runs. It never turns
doubt into "nothing to run".

```sh
rune affected test lint            # run test and lint only where the change reaches them
rune affected --dry-run test       # show the selection, run nothing
rune affected --base main test     # also count what this branch committed since it left main
```

**Example:** [affected-go](../examples/affected-go/README.md)

## What counts as the change

Without `--base`, the change is what is staged, what is unstaged, and the files git does not
track and does not ignore, all against HEAD. With `--base REV`, it also holds what was
committed between the commit `REV` and HEAD share and HEAD: the branch's own commits, not
what `REV` did after the branch left it. A rename counts as its old path deleted and its new
path added. Files under a `.rune` directory, Rune's own state, are left out: no task's
inputs hold them.

Reading the change runs `git` and nothing else: no checkout, no stash, no write to the index,
no fetch. A base that is only on a remote must be fetched first.

## How a task is selected

The tasks you name are the candidates. A group, a task with dependencies and no body, no
hooks, no `[confirm]` and no `[verify]`, stands for its dependencies: each is a candidate of its own, with
the arguments the group passes it. So `rune affected test` with `test: web-test api-test`
can run `web-test` alone.

A candidate runs when a changed path matches the `[cache(inputs=[...])]` of the candidate,
or of any task its run includes: its dependencies, its post-hooks (`&&`) and its failure
hooks (`||`), with the arguments the run passes them. Patterns are the ones
[caching](caching.md) uses, relative to the Runefile's directory. A deleted file matches
too.

```rune
[cache(inputs = ["web/**"])]
web-test:
    npm test --prefix web

[cache(inputs = ["api/**"])]
api-test:
    go test ./api/...

test: web-test api-test
```

```text
$ rune affected test
affected: changes since HEAD (1 file: 1 unstaged) in 16ms
  M  web/app.js  (unstaged)
affected: run  web-test  web/app.js matches web/**
affected: skip api-test  no input changed
affected: ran 1 of 2 tasks
```

The report goes to standard error, then the selected tasks run in order as `rune` runs them:
their prerequisites first, a shared one once, with the same arguments, `[confirm]` prompts,
agent policies and exit status. The members of a `[parallel]` group run one after another.
When nothing is selected, nothing runs and the exit status is 0.

Selection is not caching. A selected task runs through the normal run path, cache included,
and a skipped task was not checked at all: a skip says the change did not reach it, not that
it passes.

## When a task runs anyway

A candidate runs, and the report says why, when the selection cannot judge it:

| Reason | Meaning |
|---|---|
| `no-inputs` | It, or a task its run includes, declares no `[cache]` inputs |
| `inputs-error` | An input expression failed to evaluate |
| `outside-input` | An input pattern reaches outside the project |
| `ignored-input` | An input matches a file git ignores, which the change cannot show; the report names up to three |

Every candidate runs when the change itself cannot be trusted:

| Reason | Meaning |
|---|---|
| `runefile` | The Runefile, an imported file, a module's file or the dotenv file changed |
| `no-repository`, `no-git`, `no-commit` | No repository, no `git`, or no commit yet |
| `base-unresolved` | `--base` names no commit |
| `shallow`, `no-merge-base` | The shared commit is not in the history (a shallow clone), or there is none |
| `hidden-changes` | The index marks a file assume-unchanged or skip-worktree, so git does not report its changes |
| `git-failed` | A git command failed |

None of these is an error: they change what runs, not the exit status.

## Preview the selection

`--dry-run` prints the report to standard output and runs nothing: no body, prerequisite or
hook, no receipt, no cache record, no signing key. `--dry-run --json` prints it as one JSON
document with the baseline, the changed paths, each candidate's decision with its reasons,
and the counts. Two previews of the same state differ only in `selectionMs`.

```sh
rune affected --dry-run --json test | jq '.decisions[] | {task, run, reasons}'
```

## Go packages

A task's inputs say whether it runs, not which packages a `go test ./...` inside it tests.
The Go adapter does that, for a task that holds its packages in a parameter:

```rune
[affected("go", packages="pkgs")]
[cache(inputs=["**/*.go", "**/testdata/**", "go.mod", "go.sum"])]
test pkgs:raw="./...":
    go test -race {{pkgs}}
```

When the change reaches `test` through its own inputs, Rune asks `go list` which packages of
`pkgs` the changed files reach, and runs `test` with only those in `pkgs`. The rest of the
body, its flags included, is unchanged.

- A changed file maps to the package of its directory, or of the nearest directory above it
  that is a package, so `pkg/testdata/` and embedded files map to `pkg`. A `.go` file maps
  only to its own directory's package.
- The affected packages are the changed ones, every package that imports one of them,
  directly or not, and every package whose tests import one of those.
- Imports in files a build constraint excludes count too.
- A variadic parameter gets one package per element; a scalar gets them joined by spaces,
  which is why `pkgs` is `:raw`.

The whole scope runs, and the report says why, when:

| Reason | Meaning |
|---|---|
| `go-prerequisite` | The change reached the task through another task, not its own inputs |
| `go-module-file` | `go.mod`, `go.sum`, `go.work`, `go.work.sum` or `vendor/modules.txt` changed |
| `go-scope` | The parameter's value is not plain package patterns, or its type would refuse the narrowed value |
| `go-metadata` | `go list` failed, or a package failed to load |
| `go-other-module` | A package of the scope is in a module outside the main modules |
| `go-unmapped`, `go-removed` | A changed file or submodule maps to no package, or a deleted `.go` file's package is gone |
| `go-policy` | On the agent surface, the agent value rules would refuse the narrowed value |

When no package of the scope is affected, the task is skipped (`no-package-in-scope`).

The adapter needs `go` on the `PATH`. The queries run from the task's directory with its
environment plus `GOPROXY=off` and `GOTOOLCHAIN=local`: they never use the network, so a
module whose dependencies are not downloaded runs its whole scope. They never write
`go.mod`, `go.sum`, `go.work` or `go.work.sum`: a `-mod=mod` in `GOFLAGS` is overridden with
`-mod=readonly`.

## Agents

A task marked `[affected]` (or `[affected("go", ...)]`) gets a second MCP tool beside its
own: `T__affected`, with the task's arguments plus `base` and `dryRun`. It selects as the
command does and runs the selection through the same path as the task's tool, with its
grants, approvals, policies and sandbox. With `dryRun` it runs nothing, so it needs no grant
or approval; its arguments are still checked. On a sandboxed server the `go list` queries run
in the task's sandbox, or not at all. See [MCP](../mcp.md#run-what-a-change-affects).

The result's first line says what ran, and `structuredContent.affected` holds the same
document as `rune affected --dry-run --json`:

```text
test: ran 3 of 4 packages (changes since HEAD)
```

## Records

With `set receipts`, the receipt of each selected candidate gains `selection`: the baseline,
the reason codes, and, for a Go task that ran some of its packages, the packages and the
scope. Prerequisites and hooks keep ordinary receipts. `rune verify` does not accept a
receipt of some of a task's packages as evidence that the task passes: it reports `subset`.
`--reuse-key` never reuses one. See [receipts](receipts.md#affected-runs).

The audit log records a `T__affected` call's selection, and `rune log` shows it:

```text
  affected: ran 3 of 41 packages since HEAD
  affected: dry run, would run 2 of 3 tasks since HEAD (runefile)
```

## Is it faster?

Selecting costs time: reading the change, matching inputs, and for Go three `go list`
queries. A run that selects most of the work is slower than the plain run. The table below
comes from `test/integration/affected_bench_test.go`, on a generated module of 17 packages
(one core package, 4 that import it, 12 that each import one of those) whose tests each sleep
300ms:

```sh
docker compose run --rm -e GOFLAGS=-buildvcs=false test go test -tags affectedbench -run TestAffectedTiming -v ./test/integration/
```

Median of 3 runs; Go 1.27.4, linux/amd64, AMD Ryzen 5 3500U (8 CPUs), in Docker:

| Change | Selection | Ran | `rune affected test` | `rune test` |
|---|---|---|---|---|
| a leaf package | 71ms | 1 of 17 packages | 690ms | 1.65s |
| the core package | 74ms | 17 of 17 packages | 1.73s | 1.65s |
| go.mod | 17ms | 1 of 1 tasks (go-module-file) | 1.69s | 1.52s |
| nothing | 29ms | 0 of 1 tasks | 30ms | 1.66s |

A change to the core package reaches every package, and a change to `go.mod` runs the whole
scope: there the plain run is as fast or faster. The gain grows with the cost of the tests
skipped; the numbers on your project and machine will differ.

## What the selection cannot see

- Files a task reads but does not declare as inputs. Declare them, or leave the task without
  `[cache]` so it always runs.
- Environment variables, tool versions, the network and anything outside the repository.
- For Go, a test that reads a file outside its package's directory tree, such as
  `../fixtures/x.json`: the file maps to the package of its own directory, if any.

## Common pitfalls

- **A task named `affected`.** `rune affected` is a command now; run the task with
  `rune -- affected`.
- **Everything runs.** Read the reason. `no-inputs` on a prerequisite selects every task that
  depends on it; `runefile` after editing the Runefile is expected.
- **`--json` alone.** It needs `--dry-run`: a run reports to standard error and prints the
  tasks' own output.

---

**Next:** [Caching](caching.md) · [Receipts](receipts.md) · [AI agents (MCP)](../mcp.md) · [CLI reference](../cli.md)
