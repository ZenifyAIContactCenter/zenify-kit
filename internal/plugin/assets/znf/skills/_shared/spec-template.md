# Spec template — shared reference

Copy this structure when authoring an architectural spec. Skills cite it from their
spec-writing step. Follow `znf:_shared/constitution` for the principles and
`znf:_shared/artifact-style` for format, prose language, and diagrams. Write prose in the
project's own language (see the project's convention); the scaffolding here is guidance only.

Any unsettled point uses the marker `[NEEDS CLARIFICATION: …]`.

## Plane item line

When the request names a Plane item, put `**Việc Plane:**` in the spec header; rules in
`znf:_shared/plane-key.md`.

## Design line

When the request or its Plane item carries a Figma link, put `**Design:** <link>` in the spec
header (several screens: one sub-line per link) and name the node in each UI FR. Rules, and what to
write when the design cannot be read, in `znf:_shared/figma-design.md`.

## Brief

Eight fields, in order. The **floor** fields — required at every tier — are 1, 2, 5, 6, 8. Fields
3, 4, and 7 are filled in full only at the architectural tier. Floor fields 5, 6, and 8 each carry
a machine-readable line-start tag (`_Blast-radius:`, `_DB:`, `_Rollback:`) so the risk surface is
checkable, not merely prose; the tag tolerates a leading list marker or backtick wrapper, exactly
like the plan's `_Requirements:` tag.

1. **Problem.** What is wrong or missing today, and the consequence. (floor)
2. **Approach.** How you will fix it — and a necessity check: *which existing path already
   covers this, and why it is not enough* (constitution P6). (floor) When the design builds
   on a third-party tool, add one line:
   `First-party: <what the vendor's own feature covers, or none found (keywords searched)>`.
3. **Timing.** Sequencing, dependencies, resumability.
4. **Phase.** Where this sits in the milestone breakdown.
5. **Service / blast-radius.** Which services or repos this touches; what breaks if the shape
   changes. Record it as a tag line (floor): `_Blast-radius: <repos + what breaks>`. (floor)
6. **DB guarantees.** query-plan (no full collection scan) · tenant-scope negative assertion ·
   keyset (not offset) pagination; write **N/A** explicitly when no DB is touched. Record as a tag
   line (floor): `_DB: <value or N/A>`. (floor)
7. **Flow.** A diagram following `znf:_shared/artifact-style` (its conditional-diagram rule); do
   not hardcode a diagram syntax here.
8. **Rollback.** How to undo the change, and the prod-watch signal to check after deploy. Record
   as a tag line (floor): `_Rollback: <undo plan + prod-watch signal>`. (floor)

- `_Supersedes: <old-spec-slug>` — OPTIONAL. Only when this spec replaces an earlier one. Names
  the superseded spec's slug (the `<topic>` of its `…-<topic>-design.md` file). This is the single
  lifecycle fact the tooling cannot derive from git; `zenify spec status` reads it to mark the old
  spec `superseded`. Omit it for a net-new spec.

**Mini-brief (bounded tasks).** A bounded change does not fill all eight fields. Use three lines:
Problem · Approach + necessity · Blast-radius + DB + Rollback.

## Goals / Non-goals

State the goals, then the non-goals. **Each non-goal records a ceiling and a reopening trigger**
(constitution P6), for example:

    Deferred: <what>. ceiling: <known limit of leaving it out>. trigger: <when to revisit>.

A deferral with no trigger is the "later means never" failure.

## Functional requirements (FR)

A user story plus numbered acceptance criteria, each with a stable ID:

**FR-1.** As a <role>, I want <X>, so that <Y>.
- FR-1.1: <acceptance criterion>
- FR-1.2: <acceptance criterion>

*Optional EARS note* — for anyone who wants a keyword form, two shapes cover most cases:
`WHEN <event> the system SHALL <response>` and `IF <condition> THEN the system SHALL <response>`.
Not required; SC in Given/When/Then form is enough.

## Success criteria (SC)

Each with a stable ID, and testable:

**SC-1.** Given <state>, When <action>, Then <observable outcome>.

## Testing

For any non-trivial logic (a branch, a loop, a parser, a money or security path), name the
**smallest check that fails if the logic breaks**. A spike or a one-liner needs none. No
Testing-Strategy prose is required.
