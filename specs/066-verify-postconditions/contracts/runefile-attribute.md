# Contract: the `[verify]` attribute

```ebnf
"verify" "(" StringLit { "," VerifyArg } ")"
VerifyArg = Name "=" StringLit ;    (* timeout: at most once *)
```

The command is the first argument and positional. The formatter writes
`[verify("COMMAND", timeout="30s")]`. Interpolation in the command follows the rules of body
lines, `{{{{` included.

`RUNE2026`, an error, at the part that is wrong:

| Mistake | Message |
|---|---|
| blank command | `[verify] needs a command that checks the task's result` |
| unknown argument | `unknown [verify] argument "timout" (expected timeout) (did you mean "timeout"?)` |
| repeated argument | `[verify] argument "timeout" given twice` |
| bad time limit | `timeout "2h" must be from 1s to 10m` |
| second attribute | as for the other single attributes |
| `[service]` | `a [service] task cannot use [verify]: its ready URL is its check` |
| `[plan]` | `a [plan] task cannot use [verify]: its plan is stored before a check could fail` |

A missing command is `RUNE2007`: `verify(...) requires a command`. An undefined name is
`RUNE2004` and an unknown function is reported as in a body, both at the command's string.
`rune analyze` and the editor warn of an unquoted string parameter in it (`RUNE2017`).
