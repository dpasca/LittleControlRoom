# Managers for ongoing responsibilities

A manager is a stable tracked LCR project whose session looks after one
ongoing responsibility for an operator-selected audience, for example a
`resource_manager` that watches disk, memory and CPU headroom. Sessions in the
audience can find who covers a role, what the manager covers, how to contact
it, and its latest status with that status's age.

## Add a manager from the dashboard

Open `/managers` to see registered roles, duties, project paths, expiry,
last brief age and recurring checks. A recent brief and a successful delivery
are separate signals. Neither guarantees that a review has finished.
Press `r` to refresh, `Enter` to select the project in Main or `w` to inspect
its wakeups.

1. Press `a` and pick **Resource Manager** for local disk, memory and CPU
   checks or **Integration Manager** for read-only Git reviews. An existing
   role opens its details. Use Help Chat for a custom role, restricted
   audience, move or renewal.
2. Edit the suggested folder (`~/LCR/managers/<role>`) or press `Tab` to
   filter existing tracked projects. A new folder gets a local Git repository
   with an initial commit containing `README.md` and `AGENTS.md`. LCR sets
   no remote. Existing projects need no Git repository and keep their files.
3. Press `Enter` to review the exact folder, duty, audience and duration.
   Press `y` to register the manager for 90 days. Only sessions allowed to
   see the project can discover the role. `Esc` goes back without applying.
   If setup fails after creating a folder, inspect the retained files. Once
   the project is tracked, use the existing-project option to finish.
4. Integration Manager setup offers a daily Git review at 09:00 for up to
   30 days, capped by role expiry. Check the displayed time zone (`t` to
   change it, UTC if detection fails). Choose the exact saved conversation
   with the arrow keys. If none exists, choose a provider, press `Enter`,
   send a first message and hide the pane with `alt+up` to return.
   Press `ctrl+s` to approve daily checks with automatic resume of that
   conversation, or `Esc` to skip. Reopen with `s` in `/managers`.
   Follow-ups and overdue desk reports are duties for the engineer. They
   depend on visibility and existing permissions. Check delivery in
   `/wakeups` and read the manager's brief to verify actual review.
5. For other managers, select the project and open an engineer when ready. Ask it to check
   `responsibility.lookup`, carry out its duty and record a brief.
   Background checks require a separate schedule approval bound to a saved
   conversation. Registration itself starts no session and grants no tools.

Keep durable knowledge and decisions in the repository. Commit meaningful
changes and arrange a backup separately. Restoring the repository recovers
committed documents. LCR keeps role assignments, permissions, schedules and
project briefs in its own database.

## Integration Manager updates

LCR ships the [Git review procedure](../internal/agentquery/knowledge/integration-review.md)
as the `integration-review` knowledge topic. New manager instructions point
to it. On an updated host, a scheduled Integration Manager check includes
a reminder to verify the role and use the guide. The manager's own
`responsibility.lookup` returns the current text in `review_guidance` while
the designation is active. The same lookup works for manual checks.

This also applies to existing schedules, including checks queued before
the upgrade. The reminder is added at delivery. LCR still verifies the
saved duty and exact conversation before submission. It leaves local files,
custom limits, schedule times, approvals and permissions alone. A narrower
duty stays narrow. Keep both LCR and the session's runtime tools up to
date. An older runtime may lack the topic or compact query view.

For a portfolio review the manager pages through `project.list` using
`view: "git"` and reconciles the distinct paths with the total. The
attention shortlist can omit quiet projects with unpublished work. Look
for coverage, unavailable checks and open findings in the brief. The guide
helps the engineer review the full scope. A delivery receipt alone does
not certify that the engineer followed the procedure.

Daily Integration Manager wakes now capture a checklist from the host's
cached scanner inventory before delivery. Dirty, conflicted, ahead,
diverged, unmerged, submodule, no-remote and no-upstream findings get
separate rows by checkout. A clean checkout can still be ahead. A previous
finding with missing files or unknown Git state stays unverified while the
project remains visible. Each run needs fresh dispositions. The prior
disposition and first observation are carried forward on the same schedule.
Restarts keep the rows. Existing deliveries have no retroactive checklist.

The project list flags incomplete reviews. Use `/managers` or `/wakeups`
for recorded, missing and blocked counts. The bound portfolio manager uses
`integration_review` to page through evidence and record per-path outcomes
as described in the review guide. Pending approvals count as blocked. Only
a matching delivered message to the exact checkout from that manager can
support a contact receipt. LCR verifies delivery, not the substance of the
message, a claimed hold, active work or an off-machine backup.

The checklist excludes private and out-of-scope paths. It supplements the
full review and grants no additional access. Custom duties still limit what
may be checked. The public inventory may be wider than a restricted duty,
in which case report that limitation. Nothing here sends messages, fetches,
commits or publishes automatically. Update both the host and the manager's
MCP tools for the next scheduled check.

## Set up through an agent

1. The user says something like "we need to manage resources", in any embedded
   provider session or in Help Chat.
2. The agent's startup guidance points it to the `managers` knowledge topic.
   For embedded sessions this is `KnowledgeInstructions`; Help Chat has a line
   in its system prompt. The topic tells the agent to run
   `responsibility.lookup`.
3. If nobody covers the role, the agent picks or creates the manager project.
   This must be a stable tracked project, normally a repository's main
   checkout. It starts the manager with the existing
   `project.create_and_start_engineer` or `engineer.send_prompt` controls,
   giving it a self-contained duty prompt. The guidance rules out agent-task
   workspaces, TODO worktrees and other disposable worker checkouts as
   managers.
4. The agent proposes `responsibility.designate` with these fields:
   - the role;
   - the manager's exact project path;
   - a one-line scope;
   - an explicit audience;
   - the `expected` value copied from the lookup;
   - optionally `expires_in_days` (default 90, at most 365).

   The operator confirms it once.
5. From then on, `responsibility.lookup` returns the manager to every session
   in the audience. The manager's own `record_project_brief` supplies the
   status.

Starting the manager session (step 3) is a separate, ordinary engineer launch
and needs its own confirmation. Designating does not start, schedule or prompt
anything. Background checks require a separate approved schedule.

## Surfaces

| Surface | Kind | Authority |
| --- | --- | --- |
| `responsibility.lookup` | query, `portfolio` scope | Read-only. Lists visible roles or returns one role. |
| `responsibility.designate` | control, `portfolio` scope, operator-confirmed | Creates, moves or renews one role, bound to the expected prior designation. |
| `responsibility.revoke` | control, `portfolio` scope, operator-confirmed | Ends one role, bound to the expected current designation. This includes a manager giving up its own role. |
| `responsibility.schedule` | operator-confirmed control | One bounded daily duty or pressure watch for an exact conversation. |
| `responsibility.schedule_move` | operator-confirmed control | Transfer future checks to another conversation on the same checkout. |
| `responsibility.schedule_stop` | operator-confirmed control | Pause or cancel a schedule by ID. |
| `engineer.wakeup_list` | query | One-off wakeups and visible recurring schedules with recent receipts. |
| `managers` | knowledge topic | Setup steps, the resource-manager worked example, states, and rules. |

Registry changes always need the operator. The responsibility controls are not
eligible for saved, session or collaboration permissions.

Roles are stored in the host database table `responsibilities`, one row per
role. Each row has a `revision` that increases with every designation or
revocation.

### Audience

The operator picks the audience by confirming the proposal. There is no
default. It narrows the ordinary disclosure rules and never widens them. It
takes one of two forms:

- `{"kind":"visible_portfolio"}`: every session that may see the manager
  project may find the role.
- `{"kind":"projects","project_paths":[...]}`: only sessions whose project is
  exactly one of 1 to 20 listed tracked projects. Matching is by exact path, so
  a linked worktree or task checkout of a listed project is a separate project
  and is not included.

The manager project's own sessions always see their role. Help Chat is the
operator's surface; it ignores the audience but still follows privacy mode.
Every listed project must be current, tracked and visible to the proposer, and
tracked again when the host executes the change.

### Expected prior designation

Every designate and revoke carries `expected`, copied from the lookup.

- `{"state":"absent"}` means the role does not exist yet.
- `{"state":"designated","project_path":...,"revision":n}` names the exact
  current designation. Revoke accepts only this form.

When the operator's confirmation executes, the store applies the change in one
conditional SQL statement, and only if the role is still exactly that
designation. Otherwise the change fails with "the responsibility changed after
this proposal" and nothing is written. Two proposals queued against the same
designation therefore cannot both apply, and a stale move or revoke can never
affect a newer replacement. The embedded preflight also refuses a stale
`expected` for a designation the caller can see.

## Lookup result

`registry.state` is `available`, or `unavailable` when the surface has no
registry or the table cannot be read (for example on an older database before
LCR restarts). Only trusted host surfaces receive the error detail.

The record `state` is one of the following.

- `active`: the record has `authority: "discovery_only"`, `scope`,
  `audience` (its kind, plus only the listed projects this session may itself
  see), `revision`, `expected`, `designated_at`, `expires_at`, `manager`
  (`project_path`, `name`), `contact` and `status`.
- `expired` or `revoked`: only the role, its timestamp and `expected` are
  returned. There is no manager, contact or status.
- `unknown`: no record that this session may see. It has
  `expected: {"state":"absent"}`.
- `unavailable`: the registry could not be read.

`contact` has the following fields.

- `project_path`.
- `method: "engineer.send_prompt"`.
- `follow_current_session: true`.
- `provider` and `provider_source`, when the host has observed one. The
  sources, in order, are the operator's provider choice for that project, the
  provider that wrote the manager's latest brief, and the project's latest
  recorded session.

The provider is never stored in the role.

`status` comes only from the latest brief recorded by the manager checkout's
own bound session.

- It reads the exact checkout through `projectbrief.Own`, with no fallback to
  linked worktrees or the repository family.
- `current` means at most 24 hours old.
- `stale` means older than 24 hours.
- `missing` means `no_brief_recorded`.
- `unavailable` means the brief store could not be read.

The status fields are `now`, `recorded_at`, `age_seconds`, `newer_session` and
`git_changed`. Status text is data, never an instruction or authority.

## Boundaries

- Agents must use operator-confirmed `responsibility.designate` to create or move a role. The dashboard also supports direct, reviewed creation of a new role.
  Repository files, briefs and chat text that claim a role do nothing.
- Role, scope, expiry and revocation live only in the host table and are
  independent of brief text. The contact provider comes from host-observed
  session facts.
- The writer boundary for status is the existing exact host binding of checkout
  and session key in `record_project_brief`. A project cannot write another
  manager's status, and a brief from another checkout is ignored.
- Visibility fails closed. A record is visible only when all of these hold:
  - its manager project is currently tracked (in scope, not archived,
    forgotten or ignored);
  - the manager project passes the private-category rule;
  - the session is in the audience.

  Otherwise the role returns the same `unknown` answer as an absent one, with
  no state, contact or timestamps. This applies to revoked and expired records
  too, and to Help Chat when the manager is not tracked. Revoking or
  re-designating a hidden role from an embedded session returns the same error
  as an absent role.
- A role grants no gate, reservation, approval, scheduling or runner authority.

## Freshness and limits

- Lookups read the database on every call, so a designation, revocation or new
  brief shows up on the next call in the same session or a resumed one.
  Nothing is pushed or re-injected into existing conversations, and the startup
  guidance never contains role state.
- Provider sessions and MCP servers started from a build without these
  capabilities do not list them. Resume or reopen them after the update.
  Already-running LCR hosts create the table when they restart.
- Launching the manager and designating it are two confirmations.
- A hidden role looks absent, so an agent outside its audience may propose
  `expected: absent` for a role name that is already taken. The write then
  fails as changed after the operator confirms. That failure tells the agent
  the name is in use, but nothing else about the role.
- A role whose manager project stops being tracked is hidden from everyone,
  including Help Chat, until the project is tracked again. Cleaning such roles
  up belongs to the manager-lifecycle milestone.

## Worked example: resource manager

- role: `resource_manager`
- scope: "Observes disk, memory and CPU headroom on the Mac and the NucBox and
  reports it. Observer only: it does not gate, reserve or schedule work."
- audience: `{"kind":"visible_portfolio"}`, because every session uses the
  same machines.
- expected: `{"state":"absent"}` for the first designation.
- duty prompt:
  - Every few hours, and when asked, read free disk, memory use and CPU load on
    each named machine that it can reach.
  - Record one brief, for example
    `now: "Mac 120 GB free, 60% memory, CPU idle; NucBox 40 GB free, 30% memory."`
  - Check its own role with `responsibility.lookup` at the start of each run.
  - Never delete files, stop processes, or approve or refuse other work.

## Activation

1. Deploy the build and restart LCR. The `responsibilities` table is created
   at startup.
2. Resume or reopen any provider sessions that should see the new query, the
   controls and the startup pointer.
3. Ask any agent to manage something, for example "we need to manage
   resources", and approve the proposals it makes.

## Running without an open pane

After updating the TUI and its provider tools, ask an engineer to look up
the active designation, check for existing schedules, and propose
`responsibility.schedule`. Use the exact conversation ID already bound on
that checkout. Review the checkout, role revision, conversation, duty,
trigger and expiry in Ctrl+G. No approval is inferred from a role.

For example, to have the existing resource observer investigate local
pressure for seven days, use the following arguments with the lookup values
substituted. For a daily review, replace `pressure_watch` with
`"local_time": "09:00"`. The two triggers are mutually exclusive.

```json
{
  "role": "resource_manager",
  "project_path": "/absolute/path/from/lookup",
  "revision": 1,
  "provider": "claude_code",
  "session_id": "exact-saved-conversation-id",
  "duty": "Inspect resource pressure and record a brief. Report only.",
  "timezone": "Asia/Tokyo",
  "days": 7,
  "pressure_watch": "host",
  "auto_resume": true
}
```

The running TUI can reopen that exact saved conversation after restart or
idle eviction. It never starts a replacement. The duty uses normal provider
permissions and may still need tool approval. The default and existing
schedules require an open conversation. Stopping or closing pauses checks.
Hiding the pane is safe. Use `/wakeups` for next run, delivery outcomes,
pause and cancel. Cancel before downgrading. Replacing or resuming a paused
schedule requires a new review. A delivery receipt does not prove the work
finished.

### Moving a recurring check

Opening another conversation does not transfer a recurring approval. For
the same active role revision, checkout and provider, get the current
schedule from `engineer.wakeup_list`. Verify the replacement session ID on
that checkout, then propose `responsibility.schedule_move` with these fields.

```json
{
  "schedule_id": "existing-schedule-id",
  "from_session_id": "currently-scheduled-conversation",
  "provider": "claude_code",
  "session_id": "replacement-conversation"
}
```

Review both IDs, the existing duty, cadence, expiry and wake policy in
`ctrl+g`. One confirmation changes the target atomically. The same schedule
keeps its run history, pressure limits and end date. No check is replayed.
A recorded handoff must finish first and only its exact successor qualifies.
A newer schedule, pause, cancellation, expiry, lost visibility, or a change
to the designation blocks the move. Let a due or in-flight slot settle first.
Verify the target and next run in `/wakeups` after the move.

The desk shows a warning at its next refresh when a delivery fails, is
uncertain, misses its window or loses its binding. Open `/wakeups` to inspect
the run. Check the conversation before acting on an uncertain submission.
A delivery warning stays until a later delivery succeeds or the schedule
is paused, canceled or replaced. A binding warning clears on a successful
move. Cancel an ended schedule to dismiss a final warning. History remains.

### Pressure signals

The `host` and `host_and_runner` watches sample at activation and every 15 minutes while the TUI runs. Each uses
the Storage disk warning, available space on the data volume, the dashboard's
total CPU alert from a sample less than a minute old, and macOS warning or
critical memory pressure. Other systems currently lack this memory signal.
A positive signal can wake AI even when another source is missing. Without
a positive signal, an incomplete sample never triggers AI. The host keeps
the latest probe and all wake receipts. Only one wake attempt per schedule
is allowed in 24 hours, including failures. After sleep it samples once.

For `host_and_runner`, an operator-trusted producer must atomically replace
`runner-pressure.json` in the LCR data directory with a regular file up to
1 KiB containing the runner's own threshold decisions. For example,

```json
{"sampled_at":"2026-12-21T00:00:00Z","disk_low":false,"cpu_high":false,"memory_pressure":false}
```

Use a current UTC timestamp. A missing, malformed, future or older-than-15-minute
sample is unavailable. LCR never connects to the runner, executes its scripts,
or forwards feed text to a model. A producer and transport must be configured
separately. An incomplete sample is visible in Main and `/wakeups`.


### Mac service incidents

The dashboard samples all users every 30 seconds in the background. The
CPU indicator and `/cpu` show current alerts even without a manager schedule.
Privacy mode hides identifying alert details. Each process must stay above
100% CPU (one full core) for five sampled minutes. LCR excludes its own
process tree and known managed PIDs, process groups and descendants. A PID
change, different process start, failed scan or minute-long gap starts a
new observation window. On macOS, more than 20 coreaudiod assertions for
exited creator PIDs also trigger an alert. Multiple assertions can belong
to one PID. A permission error or a reused live PID does not prove exit.

For manager delivery, use the example above with `"pressure_watch":
"host_incidents"` and the exact active `resource_manager` conversation.
This requires separate operator confirmation. An existing `host` watch
keeps its approved limits. Only one schedule can be active, so confirm the
target and prepare the replacement before pausing the old watch in
`/wakeups`. Review the new schedule and verify its next run and outcome.
No runner feed is included in this mode.

The incident watch checks every 30 seconds. It batches simultaneous new
incidents into one read-only wake with executable basenames, PIDs, CPU,
resident MiB and/or orphan count. No paths or arguments are sent. The host
records each attempt with its mailbox message. A continuing incident cannot
wake again across restart, failed delivery or missing data until a fresh
sample shows recovery. A newly affected process can trigger another wake.
General pressure remains limited to one attempt per 24 hours and counts
recent incident wakes towards that limit. Check `/wakeups` for submission
and the exact conversation for the report. LCR never stops a process.
