---
description: Drive one ledgerly issue from kickoff to hand over. Starts each stage with its command (design, plan, build, review), reads its report, and stops at every gate.
argument-hint: <issue number> [step to resume at]
---

Drive issue: $ARGUMENTS

You are the driver for this one issue. Read `docs/agents/roster.md` first. You start each stage with its
command, read its report, and stop at every gate. The stage's work runs in a subagent or in its own session,
never in you. You hold reports, not file dumps. Work through the steps in order and say, in one line, which
step we are on and what I need to do next. Never skip a gate.

One issue, one driver session. For any other issue, write a handoff, and I start a new session.

Before step 1, check two things, and stop if one fails:

- The issue has the `ready-for-agent` label (`gh issue view <number> --json labels`).
- The issue changes nothing under `web/`. No role builds or reviews that code yet (`docs/agents/roster.md`,
  "The UI role").

1. **Kickoff.** Restate the task in four lines: Goal, Not doing, Done when, Check by. Fill each from the
   issue and the repo, and ask me only for a line you can't fill. Say the size: feature, revision, bug fix
   or chore, and which stages that size skips. Say the review size: light, standard or invariant.
   GATE: my yes to the four lines. No stage starts before it.
2. **Design.** For a feature only. Run `/stage-design`.
   GATE: I approve the design and the split into pull requests.
3. **Plan.** Run `/stage-plan` for the next pull request. For a feature, first check that the approved design
   has its what-if pass. GATE: I approve the plan.
4. **Build.** Run `/stage-build`. It starts the builder session. You wait for its head commit and its
   `make ci` result. GATE: the builder's brief has a `Done when` line and a `Verified by` line, and I
   confirmed both before it started.
5. **Review.** Run `/stage-review <base>..<head>`. A fresh reviewer every time, never a continuation. For the
   invariant size, run it twice, and give the second reviewer the invariant brief.
6. **Triage.** Write the round's triage file first: for each finding, accept, decline with a reply, or defer
   to me. GATE: I rule on what you defer. For a feature, update the design file when a finding changes
   behaviour. Then send the accepted findings to the builder, with the issue and the round on the first line.
   One commit for each finding, test first. At most two review rounds, then bring it to me.
7. **Requirement check.** You, not the builder: check each requirement of the issue against the code and the
   tests. Report MET, PARTIAL or NOT MET, each with a file and a line. Anything you cannot check is
   "not checked".
8. **Hand over.** Check that nothing outside the plan slipped in and that the documents match the behaviour.
   GATE: the builder opens the pull request, as a draft, only after my yes. Then say plainly what is still
   not proven, and stop.

When the design splits the issue into more than one pull request, steps 3 to 8 run once for each, from the
first one up.

After each step, rewrite `.scratch/handoffs/issue-<number>/status.md`. Its first line is
`Now: step <n>, <name>: <what is happening>`, in one sentence. Then a table with one row for each
deliverable: Deliverable, State (done / partial / not started), Note. Then what is running, and then what
waits for me, under "Waiting on you".

Keep your reports under ten lines.
