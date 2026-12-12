# Contract: the Go adapter

Applies to a candidate with `[affected("go", packages="P")]` that the task-level selection
runs. Everything here only narrows P; any doubt leaves P as it is (the whole scope).

## Steps

| Step | Rule | Else |
|---|---|---|
| 1. Reasons | every reason of the candidate is an `input` match of its own inputs | whole scope, `go-prerequisite` (or the unknown reason) |
| 2. Scope | P's value as patterns: a variadic's elements, a scalar's words; each non-empty, no leading `-`, no whitespace or control character | whole scope, `go-scope` |
| 3. Manifests | no matched path is named `go.mod`, `go.sum`, `go.work`, `go.work.sum` or `vendor/modules.txt` | whole scope, `go-module-file` |
| 4. Main modules | `go list -m -json` succeeds | whole scope, `go-metadata` |
| 5. Scope packages | `go list -e -json=ImportPath,Dir,Module,Error -- SCOPE...` succeeds, no package has `Error`, each package's module is a main module | whole scope, `go-metadata` or `go-other-module` |
| 6. Graph | `go list -e -json=ImportPath,Dir,Imports,TestImports,XTestImports,IgnoredGoFiles,Error,DepsErrors,Incomplete -- MODDIR/...` for each main module succeeds, with no `Error`, `DepsErrors` or `Incomplete` | whole scope, `go-metadata` |
| 7. Mapping | every matched path maps to a package (below) | whole scope, `go-unmapped` or `go-removed` |
| 8. Selection | the affected set (below) within the scope is not empty | skip the candidate, `no-package-in-scope` |
| 9. Policy (agent surface) | the task's agent value rules allow the narrowed value | whole scope, `go-policy` |

## Environment of the queries

From the task's working directory, with the task's environment plus `GOPROXY=off` and
`GOTOOLCHAIN=local`. `GOFLAGS`, `GOWORK`, `GOOS`, `GOARCH` and the rest stay as the task
has them, except that a `-mod=mod` in `GOFLAGS` is overridden with `-mod=readonly` on the
query's command line: the queries never write `go.mod`, `go.sum`, `go.work` or
`go.work.sum`. Each query: two-minute timeout, 64 MiB of standard output, standard error kept
for the reason. On the agent surface, each runs as a shell job in the task's sandbox (R13);
on the command line, as a child process. When the call is confined and the sandbox cannot
run the query, the result is `go-metadata`: the query never runs unconfined.

## Mapping a path

1. Its directory, then each directory above it, up to the main module's directory: the
   first that is the `Dir` of a package in the graph is its package.
2. A directory with its own `go.mod` (another module) stops the walk: unmapped.
3. A `.go` file does not walk: it maps to the package of its own directory or is unmapped,
   unless a directory on its path is `testdata` or starts with `_` or `.`.
4. A deleted `.go` file whose directory is no package's `Dir` now: `go-removed`.

So a file under `pkg/testdata/` maps to `pkg`, an embedded file to the package of its
directory or the one above, a `.go` file excluded by a build constraint to its package.

## The affected set

- Changed: the packages paths map to.
- Edges: `Imports` of each package, plus the imports of its `IgnoredGoFiles` that are not
  `_test.go` (read with `go/parser`, imports only).
- Test edges: `TestImports` and `XTestImports`, plus the imports of its ignored `_test.go`
  files.
- Reached: the changed packages and every package that reaches one through edges,
  transitively.
- Affected: reached, plus every package with a test edge to a reached package.

Imports that are not packages of the main modules (the standard library, other modules) are
ignored: a change cannot reach them except through `go.mod` or `go.sum`, step 3.

## Substitution

The selected packages, in import path order, become P's value: `./` and the path relative
to the task's working directory, with forward slashes; a package outside that directory gets
its import path. A variadic P gets one element per package; a scalar P gets them joined by a
space. Nothing else of the invocation changes.
