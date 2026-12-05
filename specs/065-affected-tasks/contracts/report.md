# Contract: the selection report

The same document is printed by `rune affected --dry-run --json` and carried as
`structuredContent.affected` by `T__affected`. Every list is in a stable order;
`selectionMs` is the only field that differs between two selections of the same repository
state, baseline and arguments.

## Schema

```json
{
  "baseline": {"kind": "head", "rev": "", "commit": "4f1c...", "head": "4f1c..."},
  "fallback": null,
  "changes": [
    {"path": "web/app.js", "kind": "modified", "origins": ["index"]},
    {"path": "caf�.txt", "pathBytes": "Y2Fm6S50eHQ=", "kind": "added", "origins": ["untracked"]},
    {"path": "../tools/x.sh", "kind": "modified", "origins": ["worktree"], "outside": true}
  ],
  "decisions": [
    {
      "task": "web-test",
      "args": {"target": "dev"},
      "group": "",
      "run": true,
      "reasons": [
        {"code": "input", "path": "web/app.js", "pattern": "web/**"}
      ]
    },
    {
      "task": "test",
      "args": {"pkgs": "./..."},
      "run": true,
      "reasons": [{"code": "input", "path": "internal/lexer/lexer.go", "pattern": "**/*.go"}],
      "packages": {
        "scope": ["./..."],
        "scopeSize": 41,
        "whole": false,
        "selected": [
          {"importPath": "example.com/m/internal/lexer", "arg": "./internal/lexer",
           "reasons": [{"code": "changed", "path": "internal/lexer/lexer.go"}]},
          {"importPath": "example.com/m/internal/parser", "arg": "./internal/parser",
           "reasons": [{"code": "imports", "package": "example.com/m/internal/lexer"}]}
        ]
      }
    },
    {"task": "api-test", "args": {}, "run": false, "reasons": [{"code": "no-input-changed"}]}
  ],
  "ran": 2,
  "of": 3,
  "unit": "tasks",
  "dryRun": true,
  "selectionMs": 84
}
```

| Field | Notes |
|---|---|
| `baseline.kind` | `head` or `merge-base` |
| `fallback` | null, or a reason with an `all` code; then every decision has `run: true` |
| `changes[].pathBytes` | base64 of the exact bytes, present only when the path is not valid UTF-8 |
| `changes[].kind` | `added`, `modified`, `deleted`, `type-changed`, `submodule` |
| `changes[].origins` | `commit`, `index`, `worktree`, `untracked` |
| `decisions[].args` | the effective arguments, masked; a list for a variadic |
| `decisions[].group` | the named group the candidate came from |
| `decisions[].packages` | only for a Go candidate that runs |
| `packages.whole` | true: the scope runs unchanged; `wholeReason` says why and `selected` is absent |
| `unit` | `packages` when there is exactly one candidate, it is a Go candidate, and its packages were selected (`selected` is present, or it was skipped with `no-package-in-scope`): then `ran` and `of` count packages. Else `tasks`, and they count candidates |

## Reason codes

| Code | Kind | Fields |
|---|---|---|
| `input` | run | `path`, `pattern`, `via` when through another task |
| `no-inputs`, `inputs-error`, `outside-input`, `ignored-input` | run | `via`, `detail` |
| `runefile` | all | `path` |
| `no-repository`, `no-git`, `no-commit`, `base-unresolved`, `shallow`, `no-merge-base`, `git-failed` | all | `detail` |
| `no-change`, `no-input-changed` | skip | |
| `no-package-in-scope` | skip | `detail` |
| `go-prerequisite`, `go-module-file`, `go-scope`, `go-metadata`, `go-other-module`, `go-unmapped`, `go-removed`, `go-policy` | whole scope | `path`, `package`, `detail` as relevant |
| `changed`, `imports`, `tests-import` | package | `path` or `package` |

Within a decision, reasons are sorted by code, then path, then pattern.
