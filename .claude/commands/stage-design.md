---
description: Start a fresh designer (subagent) for one feature. It writes the design file, then a fresh reviewer checks it. No plan, no code.
argument-hint: <issue number> [slug]
---

Design this: $ARGUMENTS

The design stage ends with one file, `docs/design/<issue>-<slug>.md`. It has no implementation plan and no
code. Only a feature has a design.

**Before the brief.** If the issue leaves a choice about behaviour open, ask me first: one question at a
time, each with your recommended answer. Use the `grilling` skill if your skill list has it. The answers go
in the brief.

Dispatch ONE subagent with the Agent tool, `model: opus`. Set the model explicitly, because an omitted model
inherits this session's. Fill the angle brackets. Do not send the brief unfilled:

> You are the designer for issue <number>. Read the issue, its comments, `CLAUDE.md` and
> `docs/go-guide.md` first.
> Goal: <line>. Not doing: <line>. Done when: <line>. Check by: <line>. Answers from the owner: <list>.
> Write `docs/design/<issue>-<slug>.md`, in numbered sections:
> - **What changes for a caller.** Each endpoint, command or SDK call: its request, its response, each
>   status code and each error text, quoted exactly.
> - **The what-if pass.** For each action in the design, write what happens when it is late, repeated, or
>   done by two callers at once. The write path answers 202 before anything is stored, so also say what a
>   read sees before the next flush.
> - **Invariants.** Say whether the design touches a hashed field, the hash order, tenant scoping, or token
>   handling. If it does, say exactly how, and how stored chains still verify.
> - **Rollout.** A table with one row for each pull request, even for one: what is in it, what a caller sees
>   once it merges, and its review size.
> - Every claim about today's code cites a file and a line. Where the design departs from the issue's text,
>   list each departure.
> - Out of scope is the "Not doing" line. Do not widen it.
> - Anything only the owner can answer goes in an "Open questions" list, not guessed.
> - No implementation plan. No code. Post nothing to GitHub.
> - Reply with the path, the Open questions, and the choices you made that the issue did not settle.

When it returns:

1. Review the design before I see it. Dispatch ONE fresh subagent, `model: opus`. It reads the design against
   the issue and the code, and lists every disagreement with exact lines. A second review happens only after
   a must-fix.
2. Open the design for me. Bring me the Open questions one at a time, each with your recommendation, and
   name the choices the designer made.
3. GATE: I approve the design and the split into pull requests. A changed design is reviewed again.

Then STOP. Never start the planner from this command.
