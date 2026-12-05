# Affected Go packages

> **Use case:** after changing one package, run the tests of the packages that change can
> reach, and skip the rest.

**Demonstrates:** `rune affected`, the Go adapter (`[affected("go", packages="pkgs")]`)  ·  **Guide:** [Run what a change affects](../../how-to/affected.md)

**Prerequisites:** Go

## Run it

```sh
rune affected --dry-run test
```

## Expected output

With nothing changed, nothing is selected:

```text
affected: no file changed since HEAD in 12ms
affected: skip test  no file changed
affected: would run 0 of 1 tasks
```

After a change to `a/a.go`:

```text
affected: changes since HEAD (1 file: 1 unstaged) in 53ms
  M  a/a.go  (unstaged)
affected: run  test  3 of 4 packages
    ./a                             changed: a/a.go
    ./b                             imports example.com/affected/a
    ./c                             tests import example.com/affected/b
affected: would run 3 of 4 packages
```

`rune affected test` then runs `go test ./a ./b ./c`. The times differ from run to run.

## How it works

The module has four packages: `b` imports `a`, the tests of `c` import `b`, and `d` imports
none of them.

`[cache(inputs=[...])]` says which files `test` reads, so a change to any other file skips
it. `[affected("go", packages="pkgs")]` says that the parameter `pkgs` holds the packages
`test` runs. The parameter is `:raw` because Rune passes the packages as one value,
separated by spaces, for the shell to split. When the change reaches `test` through its own
inputs, Rune asks `go list` which packages of `pkgs` the changed files reach, and runs
`test` with only those:

- `a` changed;
- `b` imports `a`;
- `c` does not import `a` or `b`, but its tests import `b`, so they run too;
- `d` reaches none of them and is skipped.

A change to `go.mod` or `go.sum` runs every package of `pkgs`, as does a change Rune cannot
map to a package. The queries run offline (`GOPROXY=off`) and never write `go.mod` or
`go.sum`.
