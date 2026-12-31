# Feature Specification: Give a Task Its Credentials at Run Time, Not the Agent

**Feature Branch**: `067-task-secrets`

**Created**: 2026-12-30

**Status**: Draft

**Input**: GitHub issue [#63](https://github.com/rune-task-runner/rune/issues/63) (backlog SEC-1):
"Resolve task-scoped credentials at runtime without exposing them to the agent client". Builds on
secret masking (spec 013), human approval (#47, spec 049), agent value policies (#48, spec 050),
the audit log (#50, spec 052), the sandbox (#51, spec 053), receipts (#56, spec 060) and
postconditions (#60, spec 066).

## Overview

An operator wants an agent to run an approved deployment. Today the credentials must already be in
the environment the server started with, so every task the agent runs has them, the unrelated ones
too.

This feature lets a task name the credentials it needs by reference:

```rune
[network]
[confirm("Deploy {{env}}?")]
[secret("AWS_PROFILE", from="aws-sso:prod-deployer")]
[secret("DB_PASSWORD", from="vault:database/creds/app#password")]
deploy env:
    @./scripts/deploy.sh {{quote(env)}}
```

```text
$ rune mcp --allow-secret deploy=aws-sso:prod-deployer \
           --allow-secret deploy=vault:database/creds/app#password
```

Rune fetches the values with the operator's own signed-in tools once the call is authorized, gives
them to the body of `deploy` and to nothing else, hides them in all output, and lets them go when
the task ends. The agent sees the task and its result, never a credential.

| Question | Today | After |
|---|---|---|
| Who holds the deployment credential? | The server, and every task it runs | The one task that names it, while it runs |
| Which credentials can an agent reach through Rune? | All in the server's environment | Those the operator allowed for that task |
| What if an agent edits the Runefile? | The edit runs with everything | References stop working until the edit is undone or the operator restarts the server |

## User Scenarios & Testing *(mandatory)*

### User Story 1 - A task gets its credential when it runs (Priority: P1)

An author names a variable and a reference. A person runs the task; Rune fetches the value with that
person's own session and gives it to the task's body.

**Why this priority**: Everything else limits or protects this.

**Independent Test**: With a stand-in for each provider's command, run a task with one reference and
see that the body has the value, and that a dependency and a hook of the same run do not.

**Acceptance Scenarios**:

1. **Given** a single-value reference (Vault, 1Password, GCP Secret Manager), **When** the task
   runs, **Then** its body has the exact value in the named variable.
2. **Given** `[secret("AWS_PROFILE", from="aws-sso:prod-deployer")]`, **When** the task runs,
   **Then** the body has the profile's access key, secret key and session token in the variables AWS
   tools read, and no `AWS_PROFILE` or other AWS identity of the caller's.
3. **Given** two references to two fields of one Vault path, **When** the task runs, **Then** both
   values come from one read, so a generated user name and password belong together.
4. **Given** a task with `[verify]`, **When** the check runs, **Then** it has the same values.
5. **Given** dependencies, `&&` hooks, `||` hooks and other tasks of the run, **When** they run,
   **Then** none of them has the values.
6. **Given** a cached task with no check, **When** its body is skipped, **Then** nothing is fetched.
   With a check, the values are fetched for it. If that fails, the task fails and its cache record stays.

---

### User Story 2 - The operator decides what an agent's task may use (Priority: P1)

An operator starts the server and names, for each task, the references an agent's call may use.

**Why this priority**: Without it, an agent that edits a Runefile could ask for any secret the
operator can read.

**Independent Test**: Call a task over MCP with no allowance, with one for another task, with one
for another reference and with the right one; count the provider's calls.

**Acceptance Scenarios**:

1. **Given** no allowance for a reference the call can reach, **When** an agent calls the task,
   **Then** the call is refused before anything runs, a dependency included, and nothing is fetched.
   The refusal names the task, the reference and the option the operator would give.
2. **Given** an argument the value policy refuses, or an approval that is missing or declined,
   **When** an agent calls the task, **Then** nothing is fetched and nothing runs.
3. **Given** the right allowance, **When** the call is authorized, **Then** the task runs with the
   value.
4. **Given** a server whose Runefile, imports, settings or dotenv file changed since it started,
   **When** an agent calls a task that uses a secret, **Then** the call is refused and says that the
   operator must check the change and restart the server. Tasks without secrets keep working, and
   undoing the change restores the allowance.
5. **Given** an `(agent)` task, or a task started by a body of an agent's call, **When** it would run
   a task that uses a secret, **Then** it is refused: only a server holds allowances.
6. **Given** an allowance that names an unknown task, a malformed reference or one the task does not
   declare, **When** the server
   starts, **Then** it does not start and says which.

---

### User Story 3 - No credential comes back (Priority: P1)

Whatever the task prints, the agent, the records and the terminal show `***`.

**Why this priority**: A credential in a chat history is the leak this feature exists to prevent.

**Independent Test**: A body prints its credential on both streams, in two halves, in a failing
command, in a failure hook's report and in a problem report; search every output for the value.

**Acceptance Scenarios**:

1. **Given** a body that prints a fetched value, whole or split across writes, **When** it runs from
   the command line or for an agent, **Then** every place shows `***`: output streams, structured
   results, the failure summary, listed problems, fix suggestions, verification output, the audit log,
   receipts and error text.
2. **Given** `set unmasked := ["DB_PASSWORD"]`, **When** a task binds `DB_PASSWORD` with
   `[secret]`, **Then** the value is still masked.
3. **Given** two calls at once with different values, **When** both run, **Then** neither has the
   other's value in its environment or its result.
4. **Given** a provider that fails and prints a response, **When** the task fails, **Then** no text
   of that response appears anywhere.
5. **Given** a value that is empty, too short to mask or not usable in an environment, **When** it
   is fetched, **Then** the task does not run and the message says why without the value.

---

### User Story 4 - Failures and expiry are clear (Priority: P2)

A missing tool, an ended session, a denied or missing secret and an expired credential each say so.

**Why this priority**: The first run on a new machine usually fails here.

**Independent Test**: Make each stand-in provider fail in each way and compare the messages.

**Acceptance Scenarios**:

1. **Given** a missing provider tool, an ended session, denied access or an unknown secret, **When**
   the task runs, **Then** the body does not start, the message names the reference and the reason,
   and for an ended session the command that signs in again. No sign-in starts by itself.
2. **Given** a provider that does not answer, **When** the time limit passes, **Then** the fetch ends
   and the task fails.
3. **Given** a credential that is expired, or has under a minute left and cannot be renewed, **When** it is fetched, **Then**
   the task does not run.
4. **Given** a credential that ends while the task runs, **When** the task ends, **Then** a warning
   says that it had expired.
5. **Given** the caller has other credentials of the same provider in its environment, **When** the
   named identity fails, **Then** Rune does not use them instead.

---

### User Story 5 - Leased credentials live as long as the task (Priority: P3)

A Vault lease is renewed while the task runs and revoked when it ends.

**Why this priority**: It needs dynamic secrets, which fewer projects use.

**Independent Test**: With a short stand-in lease and a longer task, record the renewals and the
revocation, for a task that passes, one that fails and one that is cancelled.

**Acceptance Scenarios**:

1. **Given** a renewable lease shorter than the task, **When** the task runs, **Then** the lease is
   renewed before it ends, and never after the task did.
2. **Given** a task that ended in any way, **When** Rune finishes with it, **Then** the lease is
   revoked, a cancelled run included.
3. **Given** a renewal or revocation that fails, **When** it happens, **Then** a warning says so. The
   result of the task does not change.
4. **Given** two secrets of which the second cannot be fetched, **When** the task fails, **Then** the
   lease of the first is revoked.

### Edge Cases

- `[env]` and `[secret]` give the same variable, or two `[secret]` do: a static error.
- A reference with `{{...}}`: a static error. A reference is fixed text, so no argument chooses it.
- `aws-sso:` with a variable other than `AWS_PROFILE`, or `AWS_PROFILE` with another provider: a
  static error, since the variable holds a profile's name and not a credential.
- `[secret]` on an `(agent)` task or a `[service]` task: a static error.
- A multi-line value, such as a private key: masked line by line. Lines under four characters, such
  as a lone brace, stay visible.
- A run that can reach a secret writes through Rune's masking, so tools see a pipe and not a terminal,
  as they do today when the environment holds a secret.
- A body that encodes, encrypts or sends its credential: outside the guarantee, and documented.
- A provider's program found inside the project: refused, since a task or an agent could have put it
  there.
- A `[context]` hook that uses a secret follows the same rule: it needs an allowance and is masked.
- The reference is not part of a cache fingerprint, as `[env]` is not: a changed reference does not run
  a cached body again. It is part of the definition a receipt records.
- A job of a workflow from `rune ci github` fetches like any run, so the job has to be signed in to the
  provider. Rune does not generate that step.
- `--dry-run`, `--list`, `rune analyze` and schema or export commands never fetch.

## Requirements *(mandatory)*

### Functional Requirements

**Binding**

- **FR-001**: A task MUST be able to declare any number of secrets, each a variable name and a
  provider reference, both fixed text.
- **FR-002**: Rune MUST support AWS profiles (IAM Identity Center included), Vault paths with a
  field, 1Password secret references and GCP Secret Manager versions, each with a documented
  reference form that is checked before anything runs.
- **FR-003**: An AWS reference MUST give the body the credential bundle in the variables AWS tools
  read, remove the caller's other AWS identity variables from that body, and never put a credential
  in `AWS_PROFILE`.
- **FR-004**: References of one task to one Vault path MUST share one read.
- **FR-005**: Invalid names, references and combinations MUST be static errors with a position.

**Scope and time**

- **FR-006**: Rune MUST fetch only after argument binding, value policy, allowance, sandbox check and
  approval, and only when the body or its check is about to run.
- **FR-007**: Fetched values MUST reach only the task's body and its `[verify]` check, through their
  environment. They MUST NOT reach command lines, Rune's own environment, other tasks, hooks, an agent
  program, prompts, tool descriptions or schemas.
- **FR-008**: Each run of a task MUST fetch for itself and keep nothing after it ends.
- **FR-009**: Fetching MUST happen outside the task's sandbox and MUST NOT give the task the network.

**Authorization of agents**

- **FR-010**: The server MUST take allowances of one task and one reference each from its operator at
  start, and refuse an agent's call that can reach a secret without one, before anything runs.
- **FR-011**: Allowances MUST hold only while the Runefile, its imports, its settings and its dotenv
  values are those the server started with.
- **FR-012**: A run that descends from an agent and has no server's allowance MUST be refused.
- **FR-013**: A person's own command-line run MUST need no allowance.

**Providers**

- **FR-014**: Provider tools MUST run with the environment Rune was started with, not with variables
  from the Runefile or its dotenv file, without a terminal or input, under a time limit, and MUST NOT
  be taken from inside the project.
- **FR-015**: Rune MUST NOT start a sign-in or use an identity other than the referenced one.
- **FR-016**: Messages MUST tell apart a missing tool, an ended session, denied access, a missing
  secret, a timeout and any other failure, and MUST NOT contain provider output.
- **FR-017**: Credentials that are expired, or that end within a minute and cannot be renewed, MUST be
  refused; one that expired
  during the task MUST be reported in a warning.
- **FR-018**: A lease MUST be renewed from when it is read until its task ends, for as long as the provider extends it,
  and revoked after the task on every way out. Failures MUST be warnings.

**Masking**

- **FR-019**: Every fetched value MUST be masked before the body starts, on every surface that shows
  or records the run, and no setting may exempt it.
- **FR-020**: A value that is empty, has no line of at least four bytes or contains a zero byte MUST
  be refused.

**Documentation**

- **FR-021**: The documentation MUST cover provider setup, the reference forms, least privilege, what
  masking and the sandbox do and do not protect, the trust placed in task code, and expiry.

### Key Entities

- **Secret binding**: a task's variable name and its reference.
- **Reference**: a provider and what to fetch from it. It is not a credential.
- **Allowance**: a task and a reference an operator permits for agents' calls.
- **Fetched credential**: the values, when they end, and the lease they belong to. It lives for one
  run of one task.

## Success Criteria *(mandatory)*

### Measurable Outcomes

- **SC-001**: A search for the fetched value in everything an agent's client receives and everything
  Rune writes finds 0 occurrences, for output on both streams, split output, failures, hooks,
  problems, checks, the audit log and receipts.
- **SC-002**: Refused arguments, missing approvals and references without an allowance cause 0
  provider calls and 0 started tasks.
- **SC-003**: In a passing and a failing run of a task with a dependency, a `&&` hook and a `||` hook,
  exactly 1 of the 3 tasks each run starts has the value.
- **SC-004**: Each of the 4 providers has a passing fixture for success, ended session, denied access
  and missing secret.
- **SC-005**: Every lease taken is revoked, or its failure reported, for tasks that pass, fail and are
  cancelled.
- **SC-006**: A Runefile without `[secret]` gives the same output, byte for byte, as before.

## Assumptions

- The operator has the provider's own command-line tool and is signed in. Rune keeps no provider
  credentials and has no settings for them.
- Rune masks and scopes; it does not contain hostile task code. Code that has a credential can encode
  it or send it. The operator who allows a reference trusts the Runefile and the scripts it runs.
  Scripts are not part of FR-011, and the documentation says so.
- An unconfined task runs as the same user as the operator's session and can use that session
  directly. The documentation says how to limit that.
- Environment credentials cannot be replaced inside a running process, so AWS credentials are not
  renewed.
- Services are left out: they outlive the call, and a credential that ends under them needs a
  design of its own. GCP access tokens for a service account are left out for the same reason of
  scope; a Secret Manager version covers the issue's requirement.
- The constitution says that secrets come only from the environment or the agent's own session. This
  feature adds a third source and so needs an amendment, proposed with it.
