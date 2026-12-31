# Contract: References and Provider Commands

| Provider | Parts | Variables |
|---|---|---|
| `aws-sso:PROFILE` | `PROFILE`: letters, digits, `_.@+=,/-` | the AWS bundle |
| `vault:PATH#FIELD` | `PATH`: letters, digits, `_.@+=,/-`; `FIELD`: letters, digits, `_.-` | one |
| `op://VAULT/ITEM/[SECTION/]FIELD` | letters, digits, `_.-` and spaces | one |
| `gcp-sm:projects/P/secrets/S/versions/V` | letters, digits, `_-` (and `.:` in `P`) | one |

No part is empty or starts with `-` or a space.

Messages, each after `secret NAME (REFERENCE): `:

| Case | Text |
|---|---|
| no program | `the PROGRAM program was not found on the PATH` |
| program in the project | `PROGRAM was found inside the project, where a task could have put it` |
| session | `the session has ended or was never started; sign in with "COMMAND"` |
| denied | `access was denied` |
| missing | `it was not found` |
| timeout | `PROGRAM did not answer within 30s` |
| other exit | `PROGRAM failed (exit status N)` |
| unreadable answer | `the answer of the provider's program could not be read` |
| Vault field | `it has no field "FIELD"`, `its field "FIELD" is not text` |
| expiry, not renewable | `the credential has expired or ends within a minute` |
| value | `the value is empty`, `the value is too short to be masked`, `the value contains a zero byte`, `the value is too long for a variable` |
