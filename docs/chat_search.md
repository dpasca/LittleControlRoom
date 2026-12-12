# Cross-session chat search

LCR can find which session, if any, mentions a word: every user and assistant
message of every session it knows (repository roots, linked worktrees, nested
projects and delegated agent-task workspaces; Codex, Claude Code, OpenCode and
LCAgent) is kept in a persisted SQLite FTS5 index.

## Surfaces

- TUI: `alt+/` from anywhere (dashboard, embedded pane, dialogs) or
  `/search [words]`. Results list time, project or worktree (or agent task),
  provider, short session id and match count, with the matched words
  highlighted. `Tab` toggles the last 14 days / all sessions; `Enter` resumes
  the session in its embedded pane and scrolls to the matching message once
  the transcript renders. A match older than the history loaded in the pane is
  reported in the status line instead of jumping.
- HTTP: `GET /api/mobile/search?q=words&days=14&limit=30&per_session=3`, read
  only, behind the same mobile authentication as `/api/mobile/dashboard`.
  `days=0` or `days=all` searches every indexed session. Each result has
  `project_path`, `project_name`, optional `worktree_root_path` and
  `agent_task_id`/`agent_task_title`, `provider`, `session_id` (the provider's
  id), `lcr_session_id`, `role`, `at`, `session_last_activity`, `snippet`,
  `snippet_parts` (`[{text, match}]`, ready to render with highlights) and
  `session_match_count`. `index` reports coverage (`pending_sessions` > 0 means
  results may be incomplete).
- Agents: the `portfolio.chat_search` query through `run_lcr_query`
  (portfolio scope).

## Query syntax

Words are case-insensitive and all must appear in the same message; each word
also matches as a prefix (`mesh` finds `meshy`). `"quoted words"` must appear
as a phrase. Queries containing Chinese, Japanese, Korean or Thai text switch
to case-insensitive substring matching, because those scripts are not split
into words by the tokenizer. Results are ordered newest message first, at most
`per_session` messages per session (default 3), with the session's total match
count.

## Privacy

The window filter uses session activity: a session active within the window
is searched in full. Forgotten and ignored projects are never indexed or
returned. With privacy mode on (TUI and HTTP use the host setting) a hit is
hidden when its project is in a private category, its linked worktree's
repository root is private, or its agent task (or the task's originating
project or worktree) is private. Configured `exclude_project_patterns` apply
to the TUI and HTTP surfaces the same way the dashboard applies them. Agent
queries follow the existing disclosure contract: host-trusted Help Chat and
`private_readers` sessions (privacy mode off) see everything; other embedded
sessions see private projects only for their own originating project.

## Index maintenance and cost

The host (`lcroom tui` or `lcroom serve`) runs a background indexer: a pass
every 30 seconds, each limited to 8 seconds of work, newest sessions first.
JSONL transcripts are append-only, so each session stores the byte offset of
the last complete line it indexed and later passes read only new bytes; a
partially written trailing line waits for the next pass, and a shorter or
replaced file is re-indexed from the start. OpenCode sessions are re-read when
their persisted session evidence changes. A search from the TUI or HTTP first
spends up to 1.5 seconds folding in changes from the last 14 days when no
background pass is running. Agent queries read the persisted index only.

Only user and assistant message text is stored (tool output, tool results and
attachments are skipped before JSON decoding), at most 64 KiB per message.
Deleted transcripts and sessions that leave LCR's project list are removed
from the index.

Measured on a copy of a real LCR database (12 Dec 2026, 3,034 sessions, about
63,000 messages): the first backfill read 13.3 GB of transcripts in about 95
seconds of background passes, and the index added 46 MB to the database
(33 MB message text, 12 MB FTS index, 5 MB lookup index). Afterwards a pass with
no new transcript bytes took 44 ms over all sessions (6 ms for the 14-day
catch-up). Searches took 70-110 ms for `meshy` and about 300 ms for a word as
common as `the`.

Tables: `chat_search_sessions` (per-session cursor), `chat_search_messages`
(message text, role, time, ordinal) and the external-content FTS5 table
`chat_search_fts`, kept in sync by triggers. Dropping the three tables and the
two `chat_search_messages_*` triggers removes the feature's data; the next host
start recreates them and backfills again.
