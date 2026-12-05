# Contract: `rune affected`

## Synopsis

```text
rune affected [--base REV] [--dry-run [--json]] [-f FILE] [--yes] [--quiet]
              [--set NAME VALUE]... [reuse flags] [--color WHEN]
              TASK [ARG...] [NAME=VALUE]... [TASK [ARG...]]...
```

Tasks, positional arguments and `NAME=VALUE` overrides are read as `rune TASK...` reads
them. A task named `affected` is run with `rune -- affected`.

## Flags

| Flag | Meaning |
|---|---|
| `--base REV` | Add the commits from the common ancestor of `REV` and HEAD to the change |
| `--dry-run` | Select and report; run nothing, write nothing |
| `--json` | With `--dry-run`: print the report as one JSON document ([report.md](report.md)) |
| `-f`, `--file` | The Runefile, as for a run |
| `--yes`, `--quiet`, `--set`, reuse flags, `--color` | As for a run |

## Behavior

1. Load and analyze the Runefile as a run does. Errors: exit 3, nothing selected.
2. Resolve the named tasks and arguments as a run does. Errors: as a run (exit 2).
3. Read the change ([report.md](report.md) reason codes, research R3 to R5).
4. Build candidates, closures and decisions (R8 to R12).
5. Print the report: to standard output with `--dry-run`, else to standard error.
6. With `--dry-run`: exit 0.
7. Otherwise run the selected candidates in order through the normal run path. Nothing
   selected: exit 0.

## Text report

```text
affected: changes since HEAD (3 files: 1 staged, 1 unstaged, 1 untracked) in 84ms
  M  web/app.js  (staged)
  A  web/new.js  (untracked)
  D  api/old.go  (unstaged)
affected: run  web-test  web/app.js matches web/** (and 1 more)
affected: skip api-test  no input changed
affected: run  lint      web/app.js matches **/*.js (and 1 more)
affected: ran 2 of 3 tasks
```

A Go candidate:

```text
affected: run  test  3 of 4 packages
    ./a                             changed: a/a.go
    ./b                             imports example.com/affected/a
    ./c                             tests import example.com/affected/b
```

A fallback follows the header:

```text
affected: changes since HEAD could not be read in 1ms
affected: the project is not in a git repository: every task runs
```

Each candidate shows its first reason, then `(and N more)`. At most 20 changed paths are
listed, then `... and N more`. Paths that need it are quoted with Go's `strconv.Quote`
rules. Paths under a `.rune` directory are not part of the change. Colors follow `--color` and the stream's terminal
state, as Rune's other status lines.

## Exit status

| Status | When |
|---|---|
| 0 | dry run done; nothing selected; or every selected task passed |
| 1, a body's own status, 130 | as a run of the selected tasks: a task failure, the failing body's exit status, an interrupt |
| 2 | usage error: no task, `--json` without `--dry-run`, an unknown task or argument, no Runefile |
| 3 | the Runefile fails analysis |

A fallback is not an error: it changes what runs, not the exit status.
