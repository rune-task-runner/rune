# Specification Quality Checklist: Run What a Change Affects

**Purpose**: Validate specification completeness and quality before proceeding to planning
**Created**: 2026-12-04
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

- The feature is a developer tool, so its user-facing surface is technical by nature: the
  `rune affected` command and flags, Git baselines, the `[affected]` attribute, the
  `T__affected` MCP tool and the JSON report. These are the product's interface, not its
  implementation; no internal package, type or algorithm is specified.
- The Go adapter's inputs (`go.mod`, `testdata`, build constraints) are named because the
  issue's acceptance criteria name them and users write them; how metadata is read is left
  to the plan.
- Two questions were asked and answered before writing: the MCP entry point is a companion
  tool `T__affected` for tasks marked `[affected]`, and a named task with no body and no
  hooks is a group whose dependencies are selected.
- Validation passed on the first iteration.
