---
description: Start the builder session (Opus 5.6, own worktree) for an approved plan. The driver starts it and keeps driving.
argument-hint: <path to approved plan>
---

Start the builder for: $ARGUMENTS

A builder is its own session. You start it yourself, and you go on driving. My approval of the plan is the
go-ahead. Do not build anything yourself.

Before you start it, check two things. Stop and tell me if one fails:

1. I approved the plan at that path.
2. I confirmed a `Done when` line and a `Verified by` line for this work. They come from the four lines you
   restated at kickoff. If I haven't confirmed them, ask me now.

Then fill the prompt and start the session with `start_session`: `initiation: user_asked`, a fresh context,
its own worktree, model `claude-opus-5-6`, and a branch named `<issue#>-<slug>`. Tell me in one line that it
started. Then wait for its head commit and its `make ci` result.

If you have no `start_session` tool, show the filled prompt in a code block and tell me to start a session
on Opus 5.6, in a new worktree, and paste it.

```
You are the builder for ledgerly issue <number>, pull request <k>.
Read .claude/agents/ledgerly-builder.md first and follow it. Then read docs/go-guide.md.
Plan: <absolute path to the plan>.
Done when: <the confirmed line>.
Verified by: <the confirmed line>.

Work through the plan in order, in this session. Use superpowers:executing-plans if your skill list has it.
When the plan is done, run `make ci`, reply with the head commit and the last lines of the output, and stop.
Findings arrive as messages from the driver: fix each with its test first, one commit each, run `make ci`,
send the new head commit, and stop.
```
