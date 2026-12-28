---
description: Start a fresh reviewer (subagent) on a commit range. Cold review of code and tests against the Go guide, findings to a file, nothing fixed.
argument-hint: <base>..<head> <builder worktree path> [issue number] [round] [invariant]
---

Review this range: $ARGUMENTS

Dispatch ONE subagent with the Agent tool, `subagent_type: ledgerly-reviewer`, `model: opus`. Set the model
explicitly, because an omitted model inherits this session's. Fill the angle brackets. Do not send the brief
unfilled:

> You are a fresh reviewer. You have not seen this work before. Review `<base>..<head>` in the worktree at
> `<builder worktree path>`.
> What was asked: <the issue number, and the plan or design path>. Read it only to know what was asked, not
> to excuse what was built.
> Review size: <light | standard | invariant>.
> Write your findings to `<absolute path>/.scratch/handoffs/issue-<number>/review-pr<k>-round<r>.md`.
> Reply with a one-paragraph summary and the file path.

For the second reviewer of the invariant size, add this line to the brief, and give it a different file
name:

> Read only for the invariants in section 9 of `docs/go-guide.md`: hashing, tenant scoping, token handling
> and the rules API. For each one the diff touches, show how it still holds, or show the case that breaks it.

When a reviewer returns: read its file, give me the Critical and Important findings in plain words, and go
on to triage (`/drive-issue`, step 6). A second round is a NEW subagent, never a continuation, and it does
not get the first round's file.
