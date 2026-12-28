---
description: Start a fresh planner (subagent) for one pull request. It writes the plan file, a fresh reviewer checks it, and it stops for your review.
argument-hint: <issue number> [pull request number in the split] [path to design]
---

Plan this: $ARGUMENTS

Dispatch ONE subagent with the Agent tool. Use `subagent_type: deep-plan` if this session lists it, and
`general-purpose` if not. Set `model: fable`, or `opus` where Fable is not available. Fill the angle
brackets. Do not send the brief unfilled:

> You are the planner for issue <number>, pull request <k>. Read the issue, the design at <path, or "none">,
> `CLAUDE.md` and `docs/go-guide.md` first.
> Goal: <line>. Not doing: <line>. Done when: <line>. Check by: <line>.
> Write the plan to `<absolute path>/.scratch/handoffs/issue-<number>/plan-pr<k>.md`. Use
> `superpowers:writing-plans` if your skill list has it.
> - Start with Global Constraints, copied word for word from the issue or the design, and a Review Focus
>   section that names the review size.
> - Every task has: the files, the interfaces it uses and makes, the test first, the exact commands, and a
>   commit step.
> - Every task has a test table. One row for each test: the rule in one sentence, whether it runs through
>   the public API, and why it would fail with the bug present (`docs/go-guide.md`, 8.1 and 8.2).
> - Name the sections of `docs/go-guide.md` the work must follow. Do not restate them.
> - Say whether a task touches a hashed field, the hash order, tenant scoping or token handling. If none
>   does, say so in one line.
> - The last task is `make ci`, with its output kept as proof.
> - Out of scope is the "Not doing" line. Do not widen it.
> - Anything only the owner can answer goes in an "Open questions" list, not guessed.
> - Write the file, then reply with its path and the Open questions only. No implementation.

When it returns, check the plan before I see it. Dispatch ONE fresh subagent, `model: opus`, that has not
seen the planning. It checks the plan against the issue and the code on `origin/main`: every cited path
exists, every cited line still says what the plan claims, and every requirement of the issue has a task. It
lists every gap, not one example of each kind.

Then open the plan for me, list its Open questions and the checker's gaps, and STOP. I review the plan.
Nothing is built until I say so. Never start the builder from this command.
