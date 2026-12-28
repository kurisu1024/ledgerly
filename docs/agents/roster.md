# Agent roster

This file says how agents work on ledgerly: who does what, on which model, and where the owner must say yes. "The owner" is the person who owns this repository.

Go rules are not here. They are in [../go-guide.md](../go-guide.md), and the builder and the reviewer work against that file.

## How one issue moves

One issue has one driver session. The driver runs `/drive-issue`, starts each stage with its command, reads the stage's report, and stops at every gate. A stage's work runs in a subagent or in its own session, never in the driver.

1. **Kickoff.** The driver restates the task in four lines: Goal, Not doing, Done when, Check by. Nothing starts before the owner's yes.
2. **Design** (`/stage-design`), for a feature only. A designer writes the design and a fresh reviewer checks it. The owner approves the design and the split into pull requests.
3. **Plan** (`/stage-plan`). One plan for each pull request. A fresh reviewer checks it against the issue and the code. The owner approves it.
4. **Build** (`/stage-build`). A builder session, on its own branch and worktree, builds one pull request with the failing test first.
5. **Review** (`/stage-review`). A fresh reviewer for each round, at the planned review size. At most two rounds, then the owner decides.
6. **Triage.** The driver sorts each finding: accept, decline with a reply, or defer to the owner.
7. **Requirement check.** The driver checks each requirement of the issue against the code and the tests.
8. **Hand over.** The builder opens a draft pull request, after the owner's yes.

After each step the driver rewrites the issue's status file.

## Roles

| Role | Model | Where it runs | Does | Never |
|---|---|---|---|---|
| Architect, also the driver | Fable, else Opus | One session for each issue | Kickoff, briefs, triage, the requirement check, the status file | Writes product code, opens a browser, takes a second issue |
| Designer | Opus | A fresh subagent | The design file for a feature | Writes a plan or code |
| Planner | Fable, else Opus | A fresh subagent | One plan file for one pull request | Writes code |
| Builder | Opus 5.6 | Its own session and worktree | One approved pull request, test first, with `make ci` output as proof | Opens a pull request without a yes, pushes to `main`, reviews its own work |
| Reviewer | Opus | A fresh subagent for each round | Findings with evidence, written to a file | Fixes anything, pushes, reads an earlier round's review |
| UI builder | Not set up | | | |

The builder's standing rules are in `.claude/agents/ledgerly-builder.md`. The reviewer's are in `.claude/agents/ledgerly-reviewer.md`.

### The UI role

The UI role is a reserved place and nothing is built for it. When it is set up, it adds a mockup and a runbook to the design stage, and a walk stage in which a fresh agent follows the runbook on screen.

Until then, a change under `web/` waits. No role here builds or reviews React code.

## Work sizes

| Size | Stages |
|---|---|
| Feature | Design, plan, build, review |
| Revision of existing behaviour | Plan, build, review. The design file is updated if one exists |
| Bug fix | Plan, build, review. The bug's own test fails first, then passes |
| Chore | Build and review. A typo, a wording change in a document, or a one-line config change needs no stage at all |

## Review sizes

- **Light:** documents only. One fresh reviewer.
- **Standard:** any code. One fresh reviewer.
- **Invariant:** a diff that touches auth, token handling, tenant scoping, chain hashing, the rules API, or the files under `.claude/`. Two fresh reviewers who do not see each other's findings. The second one reads only for the invariants in section 9 of the Go guide.

A finding graded Critical or Important blocks the pull request until it is fixed or the owner rules on it.

## Gates that need the owner

- The four kickoff lines.
- A design and its split into pull requests.
- Each plan.
- The builder's `Done when` and `Verified by` lines.
- Each finding the driver defers.
- Opening each pull request. Every pull request opens as a draft.
- Any change to `CLAUDE.md`, the Go guide, CI, or the files under `.claude/` and `docs/agents/`.

## Which issues may start

[issue-tracker.md](issue-tracker.md) and [triage-labels.md](triage-labels.md) still decide which issues are ready. An issue must carry the `ready-for-agent` label before `/drive-issue` starts on it.

This file is stricter than the autonomy policy in `issue-tracker.md` in two places, and for work driven with `/drive-issue` this file applies:

- That policy lets a bug start with no approval. Here a bug still needs the owner's yes to the four kickoff lines.
- That policy ends every piece of work in a pull request. Here the builder asks before it opens one.

## Working files

The driver keeps an issue's working files in `.scratch/handoffs/issue-<number>/`, which git ignores. A builder works in another worktree, so the driver gives it absolute paths.

| File | What |
|---|---|
| `status.md` | First line `Now: step <n>, <name>: <what is happening>`. Then one row for each deliverable, then what waits for the owner |
| `plan-pr<k>.md` | The approved plan for one pull request |
| `review-pr<k>-round<r>.md` | A reviewer's findings |
| `triage-pr<k>-round<r>.md` | The driver's decision on each finding |

A design is tracked, in `docs/design/<issue>-<slug>.md`.

## Working rules

1. A claim carries evidence, or it is labelled "assumed".
2. Prove a thing works before you ask the owner to try it.
3. The proof is from the final commit. A later commit makes it void.
4. Anything found outside the brief is written down with its evidence and given to the driver. It is not fixed in passing.
5. Say plainly what is not proven.

## Never

- Never push to `main`.
- Never run `git stash` in a worktree. Every worktree shares one stash. Commit to a scratch branch instead.
- Never change a hashed field, the hash order, or a tenant check unless the approved plan names that change.
- Never read or copy a `.env` file.
