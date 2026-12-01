# Specification Quality Checklist: Structured Problems from Task Output

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-11-30
**Feature**: [spec.md](../spec.md)

## Content Quality

- [x] No implementation details (languages, frameworks, APIs)
- [x] Focused on user value and business needs
- [x] Written for non-technical stakeholders
- [x] All mandatory sections completed

## Requirement Completeness

- [x] No [NEEDS CLARIFICATION] markers remain
- [x] Requirements are testable and unambiguous
- [x] Success criteria are measurable
- [x] Success criteria are technology-agnostic (no implementation details)
- [x] All acceptance scenarios are defined
- [x] Edge cases are identified
- [x] Scope is clearly bounded
- [x] Dependencies and assumptions identified

## Feature Readiness

- [x] All functional requirements have clear acceptance criteria
- [x] User scenarios cover primary flows
- [x] Feature meets measurable outcomes defined in Success Criteria
- [x] No implementation details leak into specification

## Notes

- The attribute `[problems]`, the adapter names, the tools (`go test`, `tsc`, ESLint, pytest,
  `tofu validate`), the `[exit N]` line and the output schema are named because they are the
  surface the issue asks for, as in specs 042, 044 and 057. They are the subject of the
  feature, not implementation choices.
- No clarification was asked. The issue states the contract; its open choices have defaults
  recorded in the requirements and in Assumptions:
  - Native formats are chosen with `format="json"` (go, eslint, tofu) and `report="PATH"`
    (pytest, JUnit XML). Text is the default.
  - Every task whose body runs in the call and declares `[problems]` is parsed, each on its
    own output, so task identity survives parallel runs.
  - Paths are published relative to the Runefile directory, after being resolved from the
    directory the task ran in.
  - Severity is always set; the other location and identity fields only when printed.
  - Agents only: the command line does not change.
- The fixed numbers (line length, problems per task, field sizes, report size, text lines,
  fallback size) are left to the plan and its contract, where they are stated exactly; the
  spec requires that they exist, are documented, and hold under the edge cases.
- Scope kept small on purpose (KISS): five adapters and their listed formats only, no pattern
  language, no command-line display, no rewriting of commands.
