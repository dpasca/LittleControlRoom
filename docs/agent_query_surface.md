# Progressive Agent Query Surface

Little Control Room gives ordinary embedded agents a bounded view of persisted
project and portfolio state without copying Help Chat's full coordinator context
into every model turn. The stable surface has three tools:

| Tool | Purpose |
| --- | --- |
| `list_lcr_queries` | List query domains, or compact summaries for one exact domain. It does not return capability schemas. |
| `describe_lcr_query` | Return the strict input schema, output envelope, scope, freshness, and sensitivity metadata for one query. |
| `run_lcr_query` | Validate and run one described query with bounded structured arguments. |

Codex, OpenCode, and Claude Code receive these tools through the `lcr_runtime`
MCP server. LCAgent and Help Chat expose native tools with the same names over
the same transport-neutral registry and executor. The registry, not any
adapter, is the source of truth.

## Agent workflow

For a cross-project question, an embedded agent:

1. Calls `list_lcr_queries` without a domain to see the small domain index.
2. Calls it again with one exact domain such as `project` or `work`.
3. Calls `describe_lcr_query` for one returned query name.
4. Calls `run_lcr_query` with arguments matching that query's input schema.
5. Follows the opaque `next_cursor` only when more records are useful.

This keeps the always-visible model cost at three generic tool definitions. A
domain listing adds only compact summaries, and a full schema is loaded only for
the query the agent intends to run.

## Query catalog

| Query | Required scope | Result |
| --- | --- | --- |
| `knowledge.list` | `project` | Index of built-in LCR operating guidance topics. |
| `knowledge.get` | `project` | One versioned documentation topic by exact id, with Markdown content and source reference. |
| `portfolio.overview` | `portfolio` | Portfolio counts and highest-attention visible projects. |
| `portfolio.chat_search` | `portfolio` | Words in user and assistant messages across every indexed session, newest message first, with project path, provider, session id, time, role and a bounded snippet. Defaults to sessions active in the last 14 days (`days: 0` for all). This is the one explicit transcript-content capability; see [chat_search.md](chat_search.md). |
| `project.list` | `project` | Visible project summaries, ordered by attention by default or newest activity with `order_by: "last_activity"`. Optional `since`/`until` bound last activity. Project scope returns only the originating project. |
| `project.search` | `portfolio` | Project metadata and persisted-summary search, never transcript search. |
| `project.detail` | `project` | One structured project snapshot with bounded TODO, session, and assessment state. |
| `project.todo_list` | `project` | Bounded TODO state for one visible project, optionally filtered by `updated_at` with `since`/`until`. |
| `project.session_list` | `project` | Persisted session metadata without transcript text or artifact paths. |
| `assessment.list` | `project` | Bounded persisted session assessments. Portfolio scope can span visible projects. |
| `work.agent_task_list` | `portfolio` | Delegated task summaries, activity hints, result lifecycle and resource references. |
| `work.agent_task_get` | `portfolio` | One delegated task by exact id, including worker activity. |
| `work.goal_run_list` | `portfolio` | Durable goal-run summaries. |
| `work.goal_run_get` | `portfolio` | One durable goal run with a bounded newest-first trace. |
| `demo_recording.latest` | `project` | The active demo recording, or latest finalized package, with conditional package-path disclosure. |
| `integrations.list` | `project` (user inventory requires `portfolio`) | Bounded native skill/plugin/MCP inventory with source, supported actions, revision, and activation warnings. |
| `integrations.catalog` | `portfolio` | Curated skill sources or available native Codex marketplace plugins. |
| `responsibility.lookup` | `portfolio` | Who covers an operator-designated responsibility such as `resource_manager`: manager project, one-line scope, audience, contact, expiry, the `expected` value for changes, and the manager's own brief status with its age. Discovery only. See [responsibility_discovery.md](responsibility_discovery.md). |

Date bounds are inclusive RFC3339 timestamps. Unknown timestamps are excluded
when either bound is supplied; unbounded activity ordering puts them last, with
project path breaking ties. Filtering and ordering happen after privacy checks
and before pagination. Omit the new arguments to retain the existing behavior.
Keep filters and ordering unchanged when following a cursor. These remain
persisted snapshots, not a historical event feed.

The internal CLI defaults query access to `project` scope. LCR's managed
embedded-session launchers explicitly grant `portfolio` scope so an agent can
coordinate with other non-private projects when the user's task calls for it.
Scope controls discovery and execution: a query outside the caller's scope is
not listed and is rejected if invoked directly.

The `knowledge` domain currently has `submodule-worktrees` and
`director-coordination` (executor-owned owner approvals, click -> durable wake ->
reread -> act -> receipt, restart/handoff reconciliation, stops and enforced
provider permission checks; it is guidance only and adds no approval path).
`submodule-worktrees` covers LCR's nested worktree
layout, safe diagnostics, shared versus worktree-specific configuration, and the
`extensions.worktreeConfig` migration trap. A short startup instruction points
agents to this topic before diagnosing submodule dirtiness or changing Git
configuration. The content is embedded from versioned Markdown in
`internal/agentquery/knowledge/`; adding knowledge requires a reviewed repository
change. It is shared across the MCP and native query adapters, including Help
Chat, without opening arbitrary file access or relying on assistant memory.
Existing provider sessions need to reload their LCR runtime/context after an
application update to receive the new guidance. The `managers` topic tells an
agent how to set up a manager when the user wants something managed: check
`responsibility.lookup`, start the manager, and propose
`responsibility.designate` for one operator confirmation.

`demo_recording.latest` is intentionally available at `project` scope so a
lower-authority caller can discover that a recording exists without learning
where the package lives. LCR-managed embedded sessions receive portfolio scope,
so they receive the authorized package path. A host may instead bind a grant to
one exact recording because it was explicitly attached or because the operator
confirmed disclosure. Grants are host inputs to the executor, never caller
claims in `run_lcr_query` arguments.

Delegated task records expose `origin.control_session_key` separately from
`origin.session_id`. The former identifies the host control channel and is never
a provider resume ID. An empty `origin.session_id` with a result delivery status
means the caller has not yet been bound; agents must not substitute the newest
session in that project.

`model_selection` holds the task's saved requested choice; `observed_model` holds
the current worker's last reported choice. Each contains `provider`, `model`,
`model_provider`, and `reasoning_effort` when known. Empty reported fields mean
unknown or still pending, not that the requested choice has been used.

## Disclosure and privacy

Portfolio scope is not unrestricted database access.

- Projects in a private category are hidden, including their summaries,
  assessments, TODOs, sessions, delegated tasks, and referenced goal runs.
- The originating project remains visible to its own embedded agent even when
  that project is private.
- With `privacy_mode` off, embedded sessions whose checkout path is listed in `private_readers` in LCR's `config.toml` can query private categories across the portfolio.
- Help Chat is a trusted host surface rather than an originating embedded
  project. With privacy mode off, it receives host visibility; with privacy
  mode on, every private-category project is hidden with no origin exception.
- A responsibility record is visible only when its manager project is
  currently tracked and passes these rules, and the caller is in the
  operator-selected audience. A hidden record returns the same `unknown`
  answer as an absent one.
- A private delegated task is visible only when it references the originating
  project. Goal runs fail closed when a referenced project or task cannot be
  proven visible.
- Help Chat transcripts, raw session event payloads, transcript excerpts,
  artifact paths, arbitrary repository files, application settings, and generic
  SQL access are not query capabilities.
- Demo recordings can contain public state from several unrelated projects.
  Without portfolio scope or an exact host-provided attachment/confirmation
  grant, `demo_recording.latest` omits `package_path` and returns only an opaque
  `lcr://demo-recordings/<id>` resource URI, status, format version, timestamps,
  duration, frame counts, and any association visible under the ordinary
  project/privacy rules.

Several queries intentionally return user-authored or model-authored text such
as TODOs, summaries, assessments, task descriptions, or goal traces. Their
catalog metadata marks them as `content`; callers should request them only when
that content is relevant. Metadata-only session listings are marked
`metadata`.

## Freshness and bounds

Every result declares its freshness and includes an `as_of` timestamp. Most
declare `persisted_snapshot` and describe persisted state read by the query—normally the
SQLite snapshot—and do not claim to mirror transient in-memory TUI state or a
provider process between persisted updates.

Integration queries instead declare `configuration_on_disk` or `catalog_fetch`.
They do not assert running-session availability. Project visibility is checked
before reading integration sources; credentials and native MCP arguments are
omitted. See [Agent integrations](agent_integrations.md) for scope and limits.

`responsibility.lookup` is a persisted snapshot of the host's
`responsibilities` table and the manager checkout's own project brief, read on
every call, so a designation, revocation or brief applies on the next call in
the same or a resumed session.

Knowledge queries declare `built_in_documentation`. Their `as_of` timestamp is
the response time, not proof of live Git state or when the documentation was
authored. Agents must still inspect the affected checkout before a repair.

The demo-recording query reads LCR's private discovery reference and the
package manifest at call time. An incomplete package is reported as active or
finalizing only while its recorded owner process is still alive; otherwise LCR
falls back to the latest finalized package. The duration of a live recording is
computed through the query's `as_of` time.

Collection queries default to 20 records and cap a page at 50. Continuations
use opaque cursors. Detail queries apply their own smaller limits, long text is
clipped, and goal traces are explicitly bounded. The executor never returns raw
session-event payloads as a shortcut around those limits.

## Architecture

```text
generated runtime guidance / LCAgent system prompt
                      |
                      v
          three list/describe/run tools
        /              |                \
 runtime MCP     LCAgent native    Help Chat native
        \              |                /
                      v
       internal/agentquery registry + executor
                      |
                      v
       bounded reads from persisted LCR state
       + private demo-recording references/manifests
```

The query surface is read-only. Mutations remain in the separate progressive
[Agent Control Surface](agent_control_surface.md), where typed actions use explicit TUI confirmation or narrowly authorized
exact-session metadata updates.

## Adding a query

1. Add one named capability to `internal/agentquery` with its domain, minimum
   scope, sensitivity, freshness, strict input schema, and documented output
   envelope.
2. Implement the bounded executor using the transport-neutral reader interface.
3. Apply privacy filtering before pagination and record serialization.
4. Add registry, disclosure, pagination, MCP-adapter, and native-adapter tests as
   appropriate.

No new transport tool is needed. The query appears in compact domain discovery,
and its schema remains deferred until an agent describes it.

Delegated-task records also include `repository`: whether exclusive managed write
ownership was requested, its exact root, state (`pending`, `held`, `blocked`,
`released`), owner control key, baseline HEAD/branch, last handoff fingerprint,
bounded changed-file status, and any preflight/handoff issue. A fingerprint is
host-captured checkout evidence, not attribution of edits to the worker. The
fields describe the latest ownership transfer, not a complete run ledger.

Structured tasks expose compact `workflow` identity and phase in list results.
`work.agent_task_get` returns the full current workflow; optional positive
`result_revision` adds one immutable historical result with separate
`worker_claims`, `caller_review`, and `host_repository_evidence`. Missing host
handoff evidence is null. Worker and caller checks are reported claims, not
host-executed test attestations. Privacy is checked before reading history.

## Delegated worker activity and busy callers

Both task queries return `activity.last_activity_at`, `source`, `age_seconds`,
`state`, `hint` and `host_observed_at`. Sources are `worker_session`,
`session_event`, `provider_log_write` and `unknown`. The host persists exact-worker
snapshots in background task refreshes for all four providers; queries also
compare persisted session events with the current recorded log's modification
time. `last_touched_at` retains its workflow meaning. `active` means evidence
less than two minutes old, `quiet` includes elapsed minutes, `exited` means a
host-observed turn exit, and `unknown` means no activity evidence. Quiet is not
proof of a stalled worker. The timestamp and source expose the evidence behind
the hint; `host_observed_at` lets callers assess snapshot freshness.

Any successful `lcr_runtime` MCP tool response can append a text content block
containing `pending_results`, even while the caller is busy. Each entry contains
`message_id`, `task_id`, `title`, `outcome`, `ready_at`, `result_revision` and
`review_instruction`. The notice is scoped to the exact project/provider/caller
binding, bounded to ten entries per response and claimed once per durable
callback across MCP reconnects. Each new result callback can produce a new notice.
The existing full idle callback remains queued; compact notification does not
mark it delivered, review the work, or consume the result. No tool calls means
no compact notice until the next call. Native LCAgent tools do not use this MCP
response adapter. Deploying requires a host restart for schema migration and
activity collection, plus reconnecting existing MCP processes.
