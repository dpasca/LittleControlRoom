# Embedded Session Restart Continuity

Little Control Room distinguishes **reopening a conversation** from
**continuing interrupted work**.

Provider session artifacts preserve conversation history, partial assistant
output, and recorded tool activity. They do not preserve a helper process's
in-memory model generation, open pipes, pending RPC requests, or every external
tool's transient state. In Codex app-server specifically, `thread/resume`
reopens a thread so a later `turn/start` can append to it; it does not restart
the old turn by itself. See the [Codex app-server API overview](https://learn.chatgpt.com/docs/app-server#api-overview).

## Graceful LCR shutdown

When the user confirms a dashboard exit (`q` or `Ctrl+C`), runs `/quit`, or
accepts an installed-update restart, LCR:

1. snapshots embedded sessions outside the Bubble Tea update/render path;
2. records only locally owned in-flight turns in
   `<data-dir>/embedded-sessions/restart-intents.json`;
3. asks each captured provider to mark its current turn interrupted; and
4. closes provider helpers and managed runtimes.

Marking the turn interrupted settles provider state; it does not add an
"aborted" message to the conversation. The helper's in-flight computation
would stop when its process closes either way. While the quit is in progress,
LCR also records these sessions as unfinished in its own database, because it
stopped the turn itself and intends to continue it.

The restart-intent file is written atomically with user-only permissions. It
contains provider, project path, session ID, active turn ID when available,
turn start time, and capture time; the provider's own artifact remains the
source of truth for conversation content.

Sessions reported as active in another process (`BusyExternal`) are never
captured or interrupted by this flow.

A helper can remain in its process-exit or `finishing` phase briefly after the
provider has durably recorded that the turn completed. LCR treats that explicit
completed lifecycle as authoritative and does not journal a continuation unless
a pending interaction or provider-owned background task still needs recovery.

## Startup restore

At the next launch, the Interrupted Turns dialog reads only the restart
journal. Every row was owned and captured by LCR before graceful shutdown.
**Continue All** reopens each exact provider session and starts a new
continuation turn in the background.

Before showing the dialog, LCR also compares each journal row with persisted
lifecycle evidence for that exact project, provider, and session, including
retained evidence for a forgotten or removed worktree. Completed evidence that
is new enough to cover the captured turn and was already durable before the
restart intent was captured removes a settled row instead of offering a false
continuation. Evidence from the capture second or later remains pending because
LCR's own shutdown interrupt also writes a terminal provider record. For Codex,
LCR reads the turn's end time from the rollout instead of its stored evidence,
whose timestamps can predate that interrupt. The
Codex and Claude recovery paths recheck the exact captured turn after
confirmation, avoiding a duplicate continuation if the turn actually completed
in the shutdown race; other providers receive the same cautious continuation
prompt described below. Older unrelated evidence, evidence for another session,
and unknown lifecycle state never invalidate a journaled turn.

A generic provider artifact whose latest turn merely looks unfinished is not
enough to enter restart recovery. It may belong to another live process, or its
completion marker may be delayed or absent. Such sessions remain visible in
the normal project/session UI for deliberate manual inspection, but they do
not trigger the startup dialog.

Choosing **Skip** defers each remaining saved continuation; its restart intent
remains so LCR can offer it again on a later launch. A remaining intent is
removed after its saved session restores successfully.

LCR starts restored provider helpers one at a time in the background. Codex
thread resume can initialize credentials and configured MCP services before it
answers, so ordered startup avoids a concurrent startup burst while keeping the
TUI responsive. While this is happening, the top bar shows `RESTART x/y` and
each queued project's Agent column shows `<provider> warmup`. LCR asks the user
to wait and prevents a second manual open of that project until its scheduled
restore attempt settles. A final status reports whether every session restored
or some still need attention; failed saved continuations remain journaled for a
later retry.

The continuation prompt tells the engineer to re-check repository and external
tool state before acting and not to repeat side effects that may already have
completed. For Codex, if the captured turn is still reported `inProgress`, LCR
interrupts it only when its turn ID matches the journal, waits for the thread to
become idle, and then calls `turn/start`. If the captured turn completed during
shutdown, LCR leaves it completed and does not create a duplicate turn.

Claude Code recovery performs the equivalent check against structured JSONL
lifecycle fields. A terminal assistant `stop_reason` or `turn_duration` record
at or after the captured turn start suppresses the continuation prompt and
settles the saved intent. An explicitly incomplete turn receives the prompt.
If the exact state cannot be verified, recovery sends nothing and leaves the
intent available for manual review or a later retry.

OpenCode reopens its saved session before receiving the continuation prompt.
LCAgent resumes from canonical thread state and starts a new continuation run.

## Boundary of the guarantee

A graceful restart retains the engineer's conversation, repository state, and
ability to continue the task. It is not a byte-for-byte continuation of model
computation. A continuation may need to reconstruct a pending approval, rerun a
read-only check, or verify whether an external write completed before shutdown.

After a crash, `SIGKILL`, or power loss, LCR may not have written the latest
restart journal. Artifact detection can still surface the session in the
normal project UI, but LCR does not offer it as restart recovery or continue it
automatically because ownership of the old process cannot be proven.
