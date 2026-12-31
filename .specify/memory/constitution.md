<!--
Sync Impact Report
- Version: 1.5.0 → 2.0.0
- Rationale: MAJOR, for the second of two amendments.
  Principle V redefined: Rune is released for Linux and macOS, no longer for
  Windows. The maintainer decided it on 2026-12-31. CI tests on Linux alone,
  which principle VI and the gates now say; it had already stopped testing on
  macOS. The code for Windows stays, untested.
  Principle VII named two sources of secrets: the environment and the agent
  CLI's own session. Spec 067 (issue #63) adds a third: a secret a task names by
  reference, which Rune fetches from a provider when that task runs. The
  principle now names it with its limits: the reference is in the Runefile and
  the value never is, only the task that names it receives the value, and an
  agent's call uses it only when the operator allowed that reference for that
  task. Proposed with spec 067. The maintainer's merge of that pull request
  approves both; until then this text is a proposal.
- Modified principles: V Boringly Portable, VI Test-First, Multi-Layer
  Verification (the systems named), VII AI-Native, Secure by Default (one
  sentence changed, two added).
- Modified sections: Quality Gates 2 and 3 (the systems named).
- Added sections: none. Removed sections: none.
- Templates requiring review: .specify/templates/plan-template.md (Constitution
  Check gate references these principles): no structural change needed.
- Follow-ups: none.
-->

# Rune Constitution

Rune is a small, portable, AI-native command runner. These principles are locked
design commitments, not negotiable trade-offs. They govern what Rune is and how it
is built; every spec, plan, and change is checked against them.

## Core Principles

### I. Command Runner, Not a Build System
Tasks always run by default. Caching is per-task and opt-in via
`[cache(inputs=…, outputs=…)]`; there is no implicit timestamp-based skipping, and
every cache hit is logged to stderr so the decision is visible. Rune orchestrates
commands — it does not silently decide work is unnecessary.

### II. Errors Are a Feature
Every statically detectable error is reported with `file:line:col` plus a caret
span pointing at the offending source. The analyzer runs before any execution, so
a Runefile with an unknown task, undefined variable, dependency cycle, or arity
mismatch fails with zero side effects and a non-zero exit. A good diagnostic is
part of the product, not an afterthought.

### III. Minimal, Total DSL
The expression sublanguage has no loops and no recursion, and every program
terminates. Real logic lives in task bodies (shell, Python, Node), never in the
expression language. The expression sublanguage is frozen; growing it requires
amending this constitution, not an incremental feature. Declarative surface —
task attributes, parameter annotations, header clauses — MAY grow through the
normal spec process, provided the addition is itself total and statically
analyzable and ships with grammar documentation and fixtures per the Engineering
Constraints.
The built-in function library MAY grow through the normal spec process, provided
each new function adds no syntax, is total and free of side effects, is known to
the analyzer and the language registry, and ships with documentation and
fixtures.

### IV. Hand-Written Front End, Idiomatic Go
The lexer (Rob Pike state-function style), recursive-descent parser, and Pratt
expression parser are hand-written — no `goyacc`, ANTLR, or generated/prototype
parser code ships. Engine logic lives in small, focused `internal/` packages
(`token`, `lexer`, `ast`, `parser`, `analyzer`, `diag`, `eval`, `runtime/…`, …);
`mcpserver/` stays public so it is embeddable. This package layout is locked.

### V. Boringly Portable
Rune is pure Go, built with `CGO_ENABLED=0`, and ships as a single static binary
on Linux and macOS. The default shell executor is `mvdan.cc/sh/v3`, never
the system `/bin/sh`, so behaviour does not depend on the host shell. Paths in docs
and examples use forward slashes.

### VI. Test-First, Multi-Layer Verification
Development is test-first (Red-Green-Refactor). Verification is layered: golden
files (compared by default, regenerated deliberately — never hand-edited to make a
test pass), binary-level integration tests asserting stdout/stderr/exit, fuzz
targets for the lexer and parser, and a compatibility corpus that fails on silent
grammar drift. Documentation is a tested fixture: examples are run and links are
checked. CI runs on Linux.

### VII. AI-Native, Secure by Default
MCP (Model Context Protocol) is first-class: tasks are exposed as tools. Destructive
tasks are refused on the agent surface by default: one runs only when the operator
granted that task when the server started, or when the person at the client approves
that one call. A call is put to the person only through a client that states it can
ask, and anything but an explicit yes is a refusal. A task makes no read-only
claim unless its author declares one. Destructiveness is author-declared via the
`[confirm]` attribute and read-only via `[readonly]`, which map to the MCP
destructive and read-only hints. A task that applies a reviewed plan, declared via
the `[applies]` attribute, is also advertised as destructive and runs only when the
person approves that plan, never on a grant. A task an agent runs is confined by the
operating system where a backend exists: it has no network unless its author declares
`[network]`, and it writes only inside the project. Where no backend exists the call is
refused, unless the operator started the server unsandboxed, which every record states.
Secrets come only
from the environment, the agent CLI's own session, or a provider that a task names by
reference with `[secret]`: never from a Runefile, and never surfaced in task
descriptions, schemas, or listings. A secret fetched by reference reaches only the task
that names it, while it runs, and is masked everywhere Rune writes. An agent's call uses
one only when the operator allowed that reference for that task when the server started. Any remote MCP endpoint
is opt-in, localhost-bound, and token-gated.

### VIII. Go Engineering Discipline
Go code is idiomatic and conforms to the project's bundled Go skills. Errors are
handled explicitly and wrapped with `%w` (`errors.Is`/`errors.As` over `==` or type
switches). Every goroutine has a clear owner and a clear exit. Constructors are
preferred over `init()` and package globals. Every external call carries a context
and a timeout. Optimizations are not made without a profile. `golangci-lint run`
must report zero issues, and code must be clean under gofumpt and goimports.

## Engineering Constraints

- **Docker-only testing.** The Go test suite runs inside the `Dockerfile.test` /
  `docker-compose.yml` harness, never directly on the host.
- **Locked package layout.** The `internal/` engine packages and the public
  `mcpserver/` package follow the structure in Principle IV; structural changes
  require justification.
- **Backward compatibility.** Breaking DSL changes are opt-in per file — existing
  Runefiles keep working unless they explicitly request new behaviour. A
  narrowly-scoped re-parse MAY ship without an opt-in only when all of the
  following hold: (1) the canonical formatter has never emitted the affected
  form, (2) the compatibility corpus contains no instance of it, (3) every
  affected file fails or warns loudly with a diagnostic naming the exact fix —
  silent meaning changes are never permitted, and (4) the release notes call the
  change out.
- **Surface changes carry their docs.** Any change to DSL surface ships with an
  updated `docs/GRAMMAR.md` and the matching golden/integration fixtures in the
  same PR.

## Quality Gates

Every push and pull request runs the gate set in `.github/workflows/ci.yml`; all
must pass to merge:

1. **lint** — `golangci-lint run` is clean (covers gofmt/gofumpt/goimports and
   `go vet`).
2. **test**: the full suite with the race detector (`-race`) on Linux.
3. **build**: the static, CGO-free binary compiles on Linux and macOS.
4. **golden** — committed golden files match a fresh regeneration.
5. **fuzz-smoke** — the lexer and parser fuzz targets build and run briefly.
6. **docs-verify** — the `test/docs` harness passes: examples validate and run,
   code blocks validate, and internal links resolve.
7. **release-dryrun** — `goreleaser release --snapshot` succeeds.

## Governance

This constitution supersedes ad-hoc practice. Every feature spec's `plan.md`
includes a Constitution Check that gates the work against these principles, and any
justified deviation is recorded in that plan's Complexity Tracking table.

Amendments require editing this file and any dependent spec-kit templates (e.g.
`.specify/templates/plan-template.md`), with a version bump following semantic
versioning: MAJOR for removing or redefining a principle, MINOR for adding a
principle or section, PATCH for clarifications. Reviewers verify that changes
comply with the principles in force.

**Version**: 2.0.0 | **Ratified**: 2026-06-10 | **Last Amended**: 2026-12-31
