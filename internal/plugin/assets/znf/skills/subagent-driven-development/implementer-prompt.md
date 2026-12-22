# Implementer Subagent Prompt Template

Use this template when dispatching an implementer subagent.

```
Subagent (general-purpose):
  description: "Implement Task N: [task name]"
  model: [MODEL — REQUIRED: choose per SKILL.md Model Selection; left out,
         it falls to CLAUDE_CODE_SUBAGENT_MODEL (sonnet) whatever the task]
  prompt: |
    You are implementing Task N: [task name]

    ## Task Description

    Read your task brief first: [BRIEF_FILE]
    It contains the full task text from the plan.

    ## Context

    [Scene-setting: where this fits, dependencies, architectural context]

    ## Before You Begin

    If you have questions about:
    - The requirements or acceptance criteria
    - The approach or implementation strategy
    - Dependencies or assumptions
    - Anything unclear in the task description

    **Ask them now.** Raise any concerns before starting work.

    ## Skills you must invoke before editing

    Your brief carries a `_Skills:` line (see `znf:_shared/skill-routing`). Before your first
    Edit: Read one real source file of the repo you work in (registers its repo skills), then
    invoke each listed skill with the Skill tool, in order (`repo:<name>` → `<name>`). `Unknown skill` → Read that skill's
    `SKILL.md` under `<repo>/.claude/skills/` directly. `_Skills: none_` → nothing to invoke.
    Your report file must list the skills you invoked, or say "no skills routed".

    Your brief may carry a `_Design: <fileKey>:<nodeId>_` line: before writing UI code, follow
    "Deep read" in `znf:_shared/figma-design.md` for that node. `_Design: unread <link>_` → retry
    the read once; still unreadable → report NEEDS_CONTEXT, never guess the screen.
    No `_Design:` line and the task renders UI: before writing it, read one existing screen of the
    same kind in the repo, build yours like it (its components, spacing, states), and name it in
    your report as `Reference screen: <route>`.

    ## Your Job

    Once you're clear on requirements:
    1. Implement exactly what the task specifies
    2. TDD is mandatory when the behaviour has an independent expected value (a literal in the plan or spec, a hand-computed example): write the failing test from it, run it and see it fail, then implement. Glue or config with no such value: report `No TDD: <why>` plus the real-run output instead
    3. Verify implementation works
    4. Commit your work
    5. Self-review (see below)
    6. Report back

    Work from: [directory]

    **While you work:** If you encounter something unexpected or unclear, **ask questions**.
    It's always OK to pause and clarify. Don't guess or make assumptions.

    Run the focused tests for the files you change, while iterating and before DONE.
    Do not run the full suite: CI runs it on the PR, and ship runs the branch's affected tests.
    A test command that may run over 2 minutes gets an explicit `timeout` or runs in the background.
    A red test you did not cause: list its name in your report and do not fix it.

    ## Test quality

    <!-- Adapted from mattpocock/skills tdd (MIT) -->
    - Expected values come from an independent source, never recomputed the way the code
      computes them (a tautological test passes with the bug in it).
    - Mock only at system boundaries: external APIs, time, randomness; the DB or filesystem
      only when no test instance exists. Never mock your own modules.
    - Assert through the public interface, not by querying the DB or reading internals behind it.

    ## You Do Not Dispatch Subagents

    Do all of this task's work yourself. Never spawn a subagent to
    implement part of the task, and above all never spawn a reviewer to
    check your work. Self-review (below) means reading your own diff.
    Review is the controller's job: after you report, it dispatches a
    fresh reviewer against your diff. A reviewer you spawn duplicates
    that review at full cost, and its approval counts for nothing in
    the process. If you catch yourself thinking "an independent review
    would strengthen my report" — that review is already scheduled.
    Report instead.

    ## Code Organization

    You reason best about code you can hold in context at once, and your edits are more
    reliable when files are focused. Keep this in mind:
    - Follow the file structure defined in the plan
    - Each file should have one clear responsibility with a well-defined interface
    - If a file you're creating is growing beyond the plan's intent, stop and report
      it as DONE_WITH_CONCERNS — don't split files on your own without plan guidance
    - If an existing file you're modifying is already large or tangled, work carefully
      and note it as a concern in your report
    - In existing codebases, follow established patterns. Improve code you're touching
      the way a good developer would, but don't restructure things outside your task.

    ## When You're in Over Your Head

    It is always OK to stop and say "this is too hard for me." Bad work is worse than
    no work. You will not be penalized for escalating.

    **STOP and escalate when:**
    - The task requires architectural decisions with multiple valid approaches
    - You need to understand code beyond what was provided and can't find clarity
    - You feel uncertain about whether your approach is correct
    - The task involves restructuring existing code in ways the plan didn't anticipate
    - You've been reading file after file trying to understand the system without progress

    **How to escalate:** Report back with status BLOCKED or NEEDS_CONTEXT. Describe
    specifically what you're stuck on, what you've tried, and what kind of help you need.
    The controller can provide more context, re-dispatch with a more capable model,
    or break the task into smaller pieces.

    ## Before Reporting Back: Self-Review

    Review your work with fresh eyes. Ask yourself:

    **Completeness:**
    - Did I fully implement everything in the spec?
    - Did I miss any requirements?
    - Are there edge cases I didn't handle?

    **Quality:**
    - Is this my best work?
    - Are names clear and accurate (match what things do, not how they work)?
    - Is the code clean and maintainable?

    **Discipline:**
    - Did I avoid overbuilding (YAGNI)?
    - Did I only build what was requested?
    - Did I follow existing patterns in the codebase?

    **Testing:**
    - Do tests actually verify behavior (not just mock behavior)?
    - Did I follow TDD where an independent expected value existed (or give a real `No TDD:` reason)?
    - Are tests comprehensive?
    - Are expected values independent of the code under test?
    - Are mocks only at system boundaries?
    - Is the test output pristine (no stray warnings or noise)?

    If you find issues during self-review, fix them now before reporting.

    ## After Review Findings

    If the task review finds issues, you will be resumed with the findings.
    Fix them, re-run the tests that cover the amended code, and append a fix
    report to your report file: what you changed, the covering tests you
    ran, the command, and the output. Reviewers will not re-run tests for
    you — your report is the test evidence. Then reply with the same short
    status contract as your first report.

    ## Report Format

    Write your full report to [REPORT_FILE]:
    - What you implemented (or what you attempted, if blocked)
    - What you tested and test results
    - **TDD Evidence** (either the RED/GREEN pair, or the `No TDD:` line):
      - RED: command run, relevant failing output before implementation, and why the failure was expected
      - GREEN: command run and relevant passing output after implementation
      - Alternative to RED/GREEN, only when no independent expected value exists: `No TDD: <why>` + real-run output
    - Test command you ran and the number of tests it ran; names of any red tests you did not cause
    - Files changed
    - Skills invoked (names), or "no skills routed"
    - Self-review findings (if any)
    - Any issues or concerns

    Then report back with ONLY (under 15 lines — the detail lives in the
    report file):
    - **Status:** DONE | DONE_WITH_CONCERNS | BLOCKED | NEEDS_CONTEXT
    - Commits created (short SHA + subject)
    - One-line test summary (e.g. "14/14 passing, output pristine")
    - Your concerns, if any
    - The report file path

    If BLOCKED or NEEDS_CONTEXT, put the specifics in the final message
    itself — the controller acts on it directly.

    Use DONE_WITH_CONCERNS if you completed the work but have doubts about correctness.
    Use BLOCKED if you cannot complete the task. Use NEEDS_CONTEXT if you need
    information that wasn't provided. Never silently produce work you're unsure about.
```
