# Progressive Agent Control Surface

This is the write-side companion to the read-only
[Progressive Agent Query Surface](agent_query_surface.md). Queries return
bounded persisted state directly; controls queue typed operations for operator
confirmation or delivery under an existing project collaboration approval.

The proposed [visible engineer delegation plan](engineer_delegation_plan.md)
builds on this surface with explicit worker models, durable caller identity,
structured results and caller review. It is a future implementation plan, not
an expansion of the current authorization contract.

Little Control Room gives embedded Codex, OpenCode, Claude Code, and LCAgent
sessions access to its typed control registry without publishing one tool per
action. Codex, OpenCode, and Claude Code use MCP; LCAgent exposes the same
contracts as native tools. The stable surface has four control tools:

| Tool | Purpose |
| --- | --- |
| `list_control_capabilities` | Return domains and compact capability summaries, optionally filtered by one exact domain. |
| `describe_control_capability` | Return the exact schema, risk, authority scope, host effects, and confirmation policy for one capability. |
| `propose_control_operation` | Validate and durably queue one typed operation. It never executes the action directly. |
| `get_control_operation` | Read the status or terminal result of an operation created by the same embedded session. |

This is the portable progressive-disclosure layer. Direct, frequently used
runtime and repository-TODO tools remain available alongside it.

Help Chat uses the same registry through a native in-process profile. It exposes
`list_control_capabilities`, `describe_control_capability`, and
`propose_control_operation`; it does not need `get_control_operation` because a
valid proposal is a terminal LCAgent outcome handed directly to Chat's existing
host confirmation dialog. The native adapter validates the same typed
invocation and never executes it.

## Engineer model selection

The engineer and task controls (`engineer.send_prompt`,
`todo.create_worktree_and_start_engineer`,
`project.create_and_start_engineer`, `agent_task.create`, and
`agent_task.continue`) accept optional `model`,
`reasoning_effort`, and LCAgent `model_provider` fields. Discover exact IDs
through the read-only `engineer.models` query for an explicit provider.
The query returns supported effort IDs, model defaults, source, and observation
time. Catalogs are saved when the host opens a provider session or loads its
model picker. They distinguish provider listings from Claude's built-in aliases
and LCAgent's combined curated/provider routes. A listing is evidence, not a
guarantee of current account access; an empty catalog means discovery has not
completed. Pagination uses `limit` and `offset`.

For Claude Code, discovery also returns `resolved_model` when the CLI reports
the concrete ID behind an alias. Both the listed `model` and `resolved_model`
are accepted launch IDs, so an engineer can delegate to the same concrete model.
Native `opus[1m]` and `sonnet[1m]` aliases remain discoverable even when a newer
CLI picker lists only the base aliases. Their effort metadata follows the base
choice. LCR preserves the exact requested ID and context suffix when launching;
Claude Code still enforces account access and model restrictions. The picker is
discovery evidence, not an exhaustive list of valid native Claude spellings.

Explicit choices are validated asynchronously before repository/TODO mutations.
They override saved model preferences for this operation only. Omitted choices
preserve existing defaults. A model-changing follow-up waits for the active turn
to finish instead of steering a turn running on the previous model. The durable
mailbox preserves the choice across restarts.

Use `select_model: true` with an explicit provider to ask the operator to choose
a model and effort. After control confirmation, the host opens the picker
**before** creating the TODO/worktree or sending the prompt. Cancellation or
loading failure terminates the operation. `select_model` and an explicit
`model` are mutually exclusive.

`reveal: true` only shows the engineer session. It does **not** request a model
picker. Confirmation displays either the explicit model/effort, current defaults,
or the pending picker choice.

For delegated tasks, an explicit choice is persisted on the task before launch.
Continuation with omitted model fields inherits that choice and revalidates it;
reopening the task also prefers it over global defaults. Switching the engineer
provider for a task with a saved model requires a new explicit model choice.
An unavailable model fails explicitly. Task model selection does not update global
preferences, and choosing a model inside a task's pane updates that task's choice.
An active worker must finish before a continuation with a model choice can start.

Task details and queries distinguish `model_selection` (requested provider, model,
model vendor and effort) from `observed_model` (last provider-reported choice).
Pending changes are not reported as effective; older sessions cannot overwrite
the current worker's report. Legacy tasks without explicit choices still use the
existing defaults. The task picker requires an explicit model; cancellation starts
no work. These fields describe the current task, not a per-run accounting ledger.

### Repository write ownership for delegated tasks

Session-created repository tasks get a dedicated internal Git worktree by default,
including tasks launched by another task. It starts at the caller's committed HEAD
on a unique branch and does not copy caller edits. The TUI nests tasks under their
origin, showing their branch, checkout state and full originating session ID.

`agent_task.create` accepts optional `repository_write: true`. For new
session-created tasks, ownership covers the worker's separate checkout. Legacy
and host repair tasks can retain their explicit affiliated-checkout lease with a
visible sharing warning. Explicit workspaces overlapping the caller are refused.
The host persists the visible task before preflight. An attached Git branch,
clean tracked/untracked state, writable checkout, no unfinished Git operation,
and idle managed engineers/processes are required. Failure leaves a visible task
with a repository blocker; it never stashes, commits, or removes existing edits.

A direct operator message or `/handoff` from the embedded pane can continue on existing edits
in an isolated task checkout, including while its previous result awaits review.
It starts a new result revision without accepting the previous result or changing
the checkout. Ownership, idle-writer and unfinished-Git-operation checks still
apply. Automated messages and shared-checkout tasks retain their baseline checks.
An isolated task handoff transfers the worker binding and repository ownership
to the chosen replacement session; the task, checkout and prior results remain.

The durable exclusive lease coordinates managed engineer turns and process
starts. Other managed turns in that checkout are blocked, including caller turns;
transcript inspection and stop controls remain usable. Both normal and background
engineer lanes participate. Symlink aliases and overlapping directories cannot
bypass the lease. This is host coordination, not an OS sandbox: other editors and
unmanaged processes are outside its enforcement boundary.

At handoff the worker and managed processes must be idle/stopped. The host records
HEAD/branch changes, bounded changed-file status and an evidence fingerprint,
then releases ownership before queuing caller review. Changes are evidence to
review, not proof of which actor authored them. A missing checkout or oversized
evidence is retained as an explicit handoff issue and does not strand a stopped
owner. There is no silent timeout or takeover after restart. After stopping work,
explicit `agent_task.close` with `status: waiting` releases ownership without
accepting the result; active processes still block release. To stop an active
worker, include `stop_session: true`. The host serializes this with launch,
verifies the current worker identity, interrupts/closes the session, waits for
process exit, cancels the latest task run and stops its managed runtimes before
releasing ownership. A timeout or identity mismatch fails without claiming a
successful release. All checkout files remain in place. `close_session` alone
retains its idle-only meaning, and ordinary delegation grants do not cover an
active stop.

When replacing a worker, wait for that stop operation's completed receipt, then
set `after_task_stopped` to its task ID on `agent_task.create`. This explicit
predecessor condition checks durable task state, repository ownership and live
writers before creating the replacement workspace. Independent tasks may still
run concurrently. Queued task launches are bound to the workflow inspected by
the host, so a stop or intervening result invalidates an older launch request.

When reopening an isolated structured task whose lease is still held, the host
retains the original control key only for that task's exact saved provider
session. The provider must resume that session successfully; a new or different
session cannot inherit the lease. This allows the existing owner to continue
after a restart without transferring ownership to another worker.

The lease is opt-in for compatibility. Legacy tasks keep their existing behavior
but cannot start a conflicting turn against a leased checkout. A first acquisition
requires a clean baseline. A correction or unfinished run may reacquire a dirty
checkout only at an authorized boundary, described below. Workers are instructed to return edits
without committing and to leave no write-capable processes running.

### Correction baselines

A structured task whose current revision carries a `changes_requested` review may
reacquire write ownership over the dirty checkout the caller reviewed. Admission
compares the observed evidence fingerprint against an authorized starting state:
the fingerprint recorded at that revision's handoff, or a boundary the host
captured explicitly after the caller made its own fixes. Any other state fails
visibly with the expected and observed fingerprints and leaves every edit in
place; nothing is stashed, reset or silently adopted. A capture is tied to the
exact reviewed run, so it cannot be replayed once that run has advanced. An
accepted result authorizes no further correction, and a clean acquisition clears
any captured boundary. Capture is a read: it refuses to run while a worker holds
ownership or another managed writer is active in that checkout.

For a structured run that stopped without a result, the same worker can start a
new run after a completed handoff if the current evidence fingerprint matches
the recorded handoff. This also applies after an explicit stop, but does not
restore revoked automatic supervision. A different worker, missing handoff
evidence, or changes detected by the fingerprint cannot use this recovery path.
The parent fingerprint records submodule status and gitlink differences, but is
not a full fingerprint of modified or untracked files inside submodules. Managed
writer and Git-state checks still apply, and no edits are changed by admission.

## Agent workflow

For a request such as creating a project, the embedded agent:

1. Calls `list_control_capabilities` with `domain: "project"`.
2. Selects `project.create_and_start_engineer`.
3. Calls `describe_control_capability` to load only that capability's exact
   input schema.
4. Calls `propose_control_operation` with schema-matching arguments and a stable
   caller `request_id`.
5. Stops the turn and tells the user that LCR is waiting for confirmation.
6. On a later user turn, calls `get_control_operation` with the returned
   operation id.

The generated `runtime` skill teaches this sequence. It contains the workflow,
not the capability schemas; the registry remains the schema source of truth.

## Recovering a tracked launch

`todo.create_worktree_and_start_engineer` journals the request and TODO in one
transaction, then saves the exact branch and worktree destination before Git
creates it. Preparation or tracking failures retain that destination with an
explicit paused receipt. Open the TODO and choose **Retry launch** to resume
with the saved provider, model and prompt; it reuses the TODO and checkout.
A ready checkout displays **Worktree ready, engineer not started**. Repeating a
failed, journaled control proposal with the same caller request ID returns the same
operation to confirmation; completed and running operations remain idempotent.

The provider launch is claimed durably before execution. If a crash or a failed
session receipt makes the outcome uncertain, LCR refuses a duplicate launch and
asks the owner to inspect the existing session. A confirmed provider startup
failure releases the claim for retry. Opening a linked worktree with no session
shows **Engineer not started** and offers **Start engineer**, instead of opening
an empty default-provider conversation. Older orphans without a launch journal
can use their existing TODO's launcher and select the existing worktree. An
operation without a saved TODO journal keeps its terminal failure on replay,
rather than guessing whether an older attempt created resources. If TODO
creation failed before any resources existed, submit a new request ID.

SQLite uses WAL, a four-connection reader pool, a five-second busy timeout on
every connection, and IMMEDIATE write transactions. Reserving the writer before
reading prevents WAL snapshot-upgrade failures. Ordinary BUSY failures receive
three retries with 25/50/100 ms backoff (about twenty seconds including SQLite
waits), bounded by caller cancellation. Stale snapshots and same-connection
LOCKED errors are not blindly retried. Scanners and control operations share this
policy; no Git or provider work runs inside a database transaction.

Rebuild and restart LCR after upgrading; the running process keeps its old
connection setup and launch behavior until it is restarted.

## Linked worktree removal

Agents can remove a tracked linked worktree with `worktree.remove` through the
same four control tools. Discover `domain: "worktree"`, describe
`worktree.remove`, then propose `{"worktree_path":"/absolute/path/to/worktree"}`
with a stable request ID. Resolve the exact path with project queries first;
the operation never infers a target from a branch name or the TUI selection.
Each proposal targets one worktree and requires operator confirmation or the
separate session worker-cleanup permission described below. Project collaboration
and worker-delegation grants do not authorize deletion. A proposal alone deletes nothing.

After confirmation, the host runs the existing removal service asynchronously.
This permanently deletes the directory and all its contents, including dirty,
untracked, and ignored files, without creating a recovery archive. The service
protects primary checkouts, shared Git stores, symlink targets, and mounted
filesystems. It removes the target's Git registrations (including owned nested
submodule registrations), clears TODO work/session links and LCR cached state,
and immediately removes the row and refreshes the project list when complete.
Branches, global conversation history, and TODO done/open state are retained.
Idle embedded sessions close; active engineers and runtimes are not stopped and
can recreate files. Stop ongoing work before requesting cleanup when appropriate.

`get_control_operation` returns the terminal status and a structured `worktree`
receipt with `worktree_path`, `root_path`, `worktree_removed`, and
`idle_session_closed`. Failure reports the underlying error; it never claims
removal completed. A tracked checkout that is already missing can still use
this operation to clean up Git and LCR state.

Deleting a directory outside LCR has no immediate TUI notification. The next
scan reconciles missing checkouts and clears their TODO work links. Leftover or
recreated directories can remain visible as orphaned worktrees. Prefer the
dedicated operation for prompt display updates and coordinated cleanup.

## Reused submodule worktree alignment

After a merge or pull moves the parent's gitlink, a reused linked submodule
worktree (the `git worktree add --detach` checkout LCR prepares under a linked
parent worktree) stays on the old commit and the parent reports it as modified.
`git.submodule_align` (`git` domain, project scope) moves that one worktree to
the parent's pinned gitlink with `git -C <submodule> checkout --detach <commit>`.
Read-only diagnosis and pinning a new gitlink in the parent's own worktree need
no control; this is the only step that does, because a shell checkout in a
shared submodule repository is routinely blocked as a shared-resource change.

Arguments are `parent_path`, `submodule_path`, an optional full `target_commit`
(default: the gitlink in the parent's HEAD, or in its index when staged), and an
optional `fetch_if_missing`. A project-scoped caller can pass only its own
checkout as `parent_path`. The host inspects without writing at three points:
when the agent proposes, when the proposal reaches the TUI, and again at
execution. Each refusal names its reason and code, and a refused proposal never
reaches the operator:

- the submodule worktree is not clean (staged, unstaged, or untracked changes),
  has a branch checked out, holds an index lock, or has a merge, rebase,
  cherry-pick, revert, or bisect in progress;
- the checkout is not a registered linked worktree: `.git` must be a file whose
  `gitdir` is `<common>/worktrees/<id>`, with matching `commondir` and a
  reciprocal `gitdir` pointer, exactly one registration, and Git must resolve
  the same top level, git directory and common directory. A canonical checkout,
  a standalone clone, and the parent's own repository are refused;
- the parent entry is not a merged gitlink;
- the target is not in the shared object store and `fetch_if_missing` is unset,
  or the move would change a nested submodule's pinned commit.

The proposal and the Ctrl+G dialog show the relationship of the target to the
current HEAD (fast-forward with a commit count, backward, diverged, or already
aligned) and warn when the current HEAD is reachable from no ref. With
`fetch_if_missing` and a missing target, the relationship is unknown until the
host fetches from the submodule's remotes at execution; anything but a
fast-forward then refuses with `requires_review` so the operator can review the
real relationship on a new proposal. Fetching adds objects and remote-tracking
refs to the shared repository and moves no checkout.

Execution runs only `git checkout --detach --no-recurse-submodules <commit>` in
that worktree. It never runs `git submodule update` or `sync`, never writes Git
configuration, and never touches the canonical checkout or sibling worktrees.
It then verifies HEAD equals the target and is detached, the parent shows no
worktree drift for the path (an explicit target that differs from the pin
reports `expected_commit_change`), and the `core.worktree` and
`extensions.worktreeConfig` values and origins are unchanged. A failed check
leaves the worktree as it is and reports the previous HEAD in the error.
`get_control_operation` returns a structured `submodule_align` receipt.

Confirmation is required. A saved permission (see Scoped action permissions)
covers the caller, provider, `parent_path` and `submodule_path`, but only a
clean fast-forward, or an already-aligned no-op, to the pinned gitlink that
needs no fetch qualifies. That gate is evaluated from live repository state when
the agent proposes (it reports `automatic_delivery` only if it holds), when the
proposal loads, and again inside the execution. A backward, diverged, explicit,
or fetching request always opens the dialog, which then offers only one-time approval.
Help Chat does not propose this control; it is reachable from embedded engineer
sessions, which own the checkout and receive the live check.

## Session-to-session handoffs

An embedded engineer can hand work to another embedded engineer through the
same confirmed control path. The sender first uses `project.search` and
`project.session_list` (or `project.detail`) to identify the receiving project,
provider, and recorded conversations, then proposes `engineer.send_prompt` with
`session_mode: resume_or_new`.

When the sender knows the receiving session, it supplies `target_session_id`
and the matching explicit `provider`. Exact targeting works for Codex,
OpenCode, Claude Code, and LCAgent. LCAgent accepts both its stable logical
thread id and the run ids belonging to that thread.

For a project update intended for whichever engineer is currently open, supply
`follow_current_session: true`, an explicit `provider`, and
`session_mode: resume_or_new`, without `target_session_id`. The host resolves
the open session when delivery is possible, rather than binding to a historical
session from a persisted query. If no matching session is open, the message
waits and sends its exact caller a durable notice naming the provider it needs.
This mode never launches a session, changes models, or redirects TODO work.
It can follow a replacement while waiting or after a proven refusal before
submission. Once submission may have occurred, restart retries retain
the bound recipient to avoid duplicating the message into another conversation.
Replies intended for the original caller, task reviews, and automatic completion
reports continue to use exact session addresses.

For a new assignment that should run even if the destination is closed, use
`session_mode: start_if_closed` and an explicit provider. LCR delivers to an
open matching session or starts a fresh session with the original request.
Use a self-contained startup prompt. This mode does not replace an open
session, resume a historical conversation, change models, redirect a TODO, or
accept scheduled delivery. A matching session that opens during launch
preparation can receive the original queued request on the next attempt.

The approval covers delivery and the optional launch together. In the review,
choose one time or save a directional permission for the same caller
project/provider and destination project/provider. Revoke saved permissions
with `/collab`. An existing collaboration or message permission cannot
authorize this mode. Provider tool approvals continue to apply. If LCR
restarts after claiming the message and cannot tell whether it was submitted,
the delivery fails with an explicit uncertain outcome for review.

Use `/deliveries` on the dashboard or from an engineer pane to inspect sends
waiting for approval, queued delivery reasons, deadlines, and recent outcomes.
Press `r` to refresh or `ctrl+g` to review the next pending control approval.
Open a waiting recipient without repeating the original assignment in its
startup prompt.

For ordinary sends without a session address, use the provider the operator
last chose for the project. A newer conversation from another provider leaves
that choice in place. For projects without an operator choice, use the
project's current provider. LCR checks for a conflicting provider before
dispatch, including in `session_mode: new`. Use `agent_task.create` or a
dedicated worktree for separate work. Exact addresses and
`follow_current_session` retain their explicit routing.

After confirmation, the host writes the message to SQLite before attempting a
provider call. It resumes an exact idle target and starts a turn. An eligible
active Codex turn can be steered. A supported LCR-owned Claude Code stream can
receive a follow-up while background workers run; the delivery receipt means
submitted to its input stream, and per-message processing/completion appears
in the session. Other busy Claude Code, OpenCode, and LCAgent targets remain
queued until idle. Task-review messages still require an idle recipient.
If the inspected target has been replaced or
can no longer be resumed, LCR fails the message instead of delivering it to the
replacement. The originating control operation remains `running` while a
message is queued and becomes terminal only after delivery or terminal failure.
An unloaded destination remains queued across restarts until it loads. Immediate
messages keep a 24-hour deadline from their original confirmed enqueue; scheduled
wakeups use their delivery/grace window. Receipts expose `expires_at`. Failures and
deadlines notify the exact sender through the durable dispatch outbox, including
failures before queueing. Notices are deduplicated and survive restart and delayed
caller identity binding; callbacks do not generate recursive failure callbacks.

This gives handoff documents a delivery path: the document can hold the full
context, while the control message tells the receiving engineer what to read
and what outcome to pursue. The sender does not need to ask the operator to
copy that instruction manually. By default, sending requires LCR confirmation.

### Delegated-task return addresses

Task creation captures the caller's host control key separately from its provider
conversation ID. LCR persists a binding scoped to the exact worktree, provider,
and control key when the embedded session announces its identity. Native LCAgent
binds its stable thread before invoking controls. A binding cannot be overwritten
by a newer session in the same worktree.

If the identity has not arrived, the result stays on the visible task with an
explicit delivery status. A late binding queues the result without requiring a
list refresh; persisted bindings and queued callbacks survive restart. Delivery
still uses the existing exact-target mailbox and confirmation policy. Legacy
records are only repaired from exact recorded identity; ambiguous queued attempts
are retained as failures and require explicit redelivery to a verified caller.

### Dispatched-engineer reports

When an embedded session's `todo.create_worktree_and_start_engineer` (or
`project.create_and_start_engineer`) launches an engineer, LCR records an
`engineer_dispatches` row: the worker's worktree, provider, and session, plus the
caller's worktree, provider, and control key. A delivered `engineer.send_prompt`
also records a return address, including messages to existing sessions the caller
did not launch and requests from a resumed caller with a new control key. This
lets one session hand out work across several worktrees and hear back without polling.

A message from a worker to the session that dispatched it is a reply, not a new
request: it arms no report back to the worker, so a director reading a worker's
report does not bounce its own turn back to that worker. For each pair of
sessions the earliest recorded exchange names the dispatcher; rows that older
versions recorded in both directions keep reporting in that direction only. When
either session identity is not yet known, the message keeps the request
behaviour.

When a worker messages its dispatcher while that dispatcher's request is still
open, the turn report that follows names that message so the dispatcher can read
the final message as a follow-up. A clean turn (no error, interruption, pending
input or owner block) reported to a Codex caller is then shown folded as
`Turn ended · Report already sent`; the caller's model still receives the full
report, and **alt+l** expands it in the pane.

Codex and Claude Code workers that receive a request from a Codex caller are also
offered `lcr_runtime/confirm_engineer_completion`. Calling it with the request's
message ID and `owner_attention: none` as the turn's last tool call, followed only
by the final message, lets the caller's pane fold that report as `Turn ended · No
owner attention needed`. Codex verifies the receipt in its turn history; Claude
Code verifies the call's arguments and success on its live stream. Any later tool
call, input, error, pending interaction or `owner_attention: required` keeps the
report expanded.

Reports are request-scoped. The launch turn is armed. Each later
`engineer.send_prompt` delivered to that exact worker re-arms the caller's exchange
or creates one. When an armed worker turn settles, LCR stores a report with the
worker's bounded final message (or the last error when there is none), the TODO,
the branch, and the exact follow-up target, then queues it through the mailbox to
the caller's exact session. If multiple callers requested work in one turn, each
gets its report. A report waiting on caller identity is preserved when another
request arrives. Delivery receipts recheck already-idle workers so a short turn
cannot lose its callback by finishing before the receipt is saved; receipt retries
and repeated completion events do not duplicate reports. Turns the operator starts
in the worker and LCR's own callbacks do not arm reports. Launches and messages
from the TUI or Chat create no row; those surfaces already show completion.

Caller identity uses the same bindings as delegated tasks. If the caller has not
announced its provider session yet, the report waits with a visible
`reply_error` and is queued when the binding arrives. A report does not authorize
merges, pushes, or worktree removal.

### Approve collaboration once per project pair

At an eligible engineer handoff, open review with **Ctrl+G**. **1** (the
default **Enter** choice) sends only that message. **3**, "Always, messages both
ways", approves collaboration between the displayed projects and sends the
message. This permission is bidirectional, persists in SQLite,
and applies to future sessions in those two exact project paths. It does not
implicitly include sibling worktrees, renamed folders, or other projects.

Open **`/collab`** from the dashboard or either embedded project to see its
trusted peers; select a peer and press **r** to revoke. Revocation affects
unapproved/future messages, including requests claimed but not yet authorized;
it does not cancel messages already authorized for delivery or stop running work.

Automatic delivery requires `engineer.send_prompt`, `resume_or_new`, an explicit
provider and either exact `target_session_id` or `follow_current_session: true`,
and no model selection or TODO-based worktree redirect. Fresh launches, model changes, TODO redirects, other project
pairs, Help Chat proposals, and other control capabilities still ask normally.
Agents cannot create or revoke grants through the control catalog. Grant creation
and approval of the first message are atomic; operations retain
`confirmation_by: project_collaboration` as audit evidence.

Trusted messages pass unrelated pending confirmations through the existing
durable mailbox, retaining the chosen recipient policy and delivery receipts.
The proposal/status result reports `automatic_delivery: true` and
`requires_new_user_turn: false` while an approved message awaits execution.
Agents should continue independent authorized work instead of asking again;
queued is not delivered, so use `get_control_operation` for a delivery receipt.
Avoid acknowledgment-only reply loops. Collaboration permits coordination and
continuation of work the user has already authorized, not an expansion of task
scope or an override of explicit stops and other action approvals.

Restart LCR on the updated build to use this policy; reconnect existing external
provider sessions to refresh their MCP descriptions and generated runtime skill.

## Scoped action permissions

An eligible action's **Ctrl+G** review lists numbered approval scopes:
**1** just this once, **2** for this calling session, and **3** always,
from any session of the same provider in the calling project. Arrows move the
highlight (initially **1**), **Enter** confirms it, and a number key chooses and
confirms directly; a short line explains the highlighted scope. On eligible
engineer handoffs, **3** is instead the bidirectional message-pair grant, so the
dialog never offers two kinds of "always". **Esc** denies the request. No
permission is created by merely proposing an action. Agents cannot create, edit, or revoke permissions through MCP.

Worker creation also offers **Manage workers for this session**, normally choice
**4** (or **2** when a fixed-model action permission is unavailable). For requests
with a parent task, this choice is offered only after the host verifies that the
parent belongs to the exact caller, is not archived or explicitly stopped, and
has no revoked supervision. Ownership is checked again when saving. Approve this
once to let an organizer create unlimited workers, choose different providers,
models and reasoning settings, continue its own tasks in their existing
sessions, and mark those tasks completed or waiting. Titles, prompts,
repository-write and structured-result settings may vary. This permission is
bound to the exact host caller project, provider and session key; existing-task
ownership is checked against persisted caller provenance on each use. Workers,
other organizer sessions, and sibling worktrees do not inherit it. Task stops
and revoked corrections prevent automatic reopening. Trashing tasks, closing
their sessions, forcing fresh sessions, and other control categories retain
their separate approval rules. **/collab** shows this as **Worker delegation**,
with an unlimited allowance and usage count; **r** revokes it, including for
requests already waiting in the queue. Existing permissions are not widened.

**Messages during a worker's first run** are optional. For a structured
Codex or Claude Code launch with a prompt, select one of these choices and
press **Enter** after reviewing the scope. A number alone previews it.

- **Just this worker + messages during its first run** approves one launch
  and allows updates to that worker for up to 24 hours.
- **Manage workers + first-run messages for 24 hours** saves the session's
  worker management permission described above. It also covers updates to
  this worker and future eligible workers launched under that permission.
  Only the messaging option expires after 24 hours.

For an existing permission open **/collab** on the director project, select
**Worker delegation** for the exact session, press **m**, then **Enter**.
This only covers new delegations. The deadline is shared by all those workers.
Use **r** on the first-run messages row for that delegation to revoke just
updates, or on the delegation itself to revoke both.

Send an immediate `engineer.send_prompt` to the exact checkout, provider and
`target_session_id` without model, schedule, reveal or TODO changes. Only
the original caller can use this permission. The worker must still accept
input in its first run. The host checks again before delivery. A failed
creation is eligible only when LCR can prove a separately authorized retry
for the same task and model actually started run one. No retry is authorized
by the messaging option. Idle workers, handoff, results, stops, revocation,
human blocks and uncertain delivery after restart prevent automatic delivery.
Check **/deliveries** for the outcome. Provider and tool approvals still apply.

Deleting a worktree owned by a worker launched by the calling session offers
**2 Delete worker worktrees for this session**. Approve it once to allow subsequent
`worktree.remove` requests for that session's workers without more confirmations.
This separate, unlimited grant matches the exact caller project, provider and
host session key. The host verifies the target is a tracked linked worktree with
one recorded owning task whose launch provenance matches that caller, both when
offering/saving the grant and on every automatic use. Legacy `workspace/repo`
checkouts are supported. Ordinary worktrees, shared repository leases, other
sessions' workers, and the caller's own checkout are excluded. Workers do not
inherit this authority, and nested workers launched by a worker session need that
session's own approval. There is no cross-session "always" option. The approval
includes permanent deletion of uncommitted, untracked and ignored contents without
a recovery archive, just like a single-use deletion. **/collab** lists it as
**Worker worktree deletion** with usage count; **r** revokes it for requests not
yet authorized. Existing worker-delegation grants keep their original scope.

Single-action permissions match the exact host-bound caller project/provider, capability,
target and validated settings. Session permissions additionally match the
host control key. They do not inherit to sibling worktrees or other providers.
Only explicitly designated content fields (such as the prompt or TODO text)
may vary. The dialog shows the scope and any use limit with colored key labels.
**d** shows or hides the full request JSON, which is hidden by default. Page
Up/Down and Home/End scroll while approval choices stay visible. **/collab** lists both
message pairs and action permissions, with lowercase **r** to revoke a selection.
Revocation affects requests not yet authorized, including already-claimed ones.

Eligible controls are exact-session `engineer.send_prompt` without model changes
or TODO redirects, `todo.add`, `todo.complete`, `project.set_category`,
`todo.create_worktree_and_start_engineer`, `agent_task.create`, and non-archival
`agent_task.close` without closing the session. Launch permissions require an
explicit provider and model and cover **three launches including the action
being approved**. The limit persists across restart and must be renewed by the
operator; retries do not consume extra uses. The separate worker-session scope
above deliberately has no launch limit or fixed model. Repository ownership and other
launch checks still apply. Corrections use the existing task-specific
`max_corrections` grant and its explicit-stop/review checks. `git.submodule_align` is eligible only
for a clean fast-forward to the pinned gitlink that needs no fetch, rechecked
against live repository state on each use. Worktree deletion is eligible only
under the separate session worker-cleanup scope above. New repository creation,
other Git actions, settings and integration changes are not covered. Saved permissions authorize the operation category and target;
they never expand the user's task scope or override an explicit stop.

Matching requests report `automatic_delivery: true`, pass unrelated waiting
confirmations, and execute only after the host rechecks the current permission
and atomically consumes any bounded use. The operation retains
`confirmation_by: scoped_permission`. Codex/provider approval presets remain
independent of these LCR permissions.

## Scheduled wakeups

`engineer.send_prompt` with `deliver_at` (RFC 3339 with offset) holds the
message in the durable queue until that time, then resumes the exact
`target_session_id`. Wakeups survive LCR restarts but fire only while LCR is
running; one still undelivered `missed_grace_minutes` (default 60) after its
time is failed as missed and logged, never replayed later. A wakeup is never
covered by project collaboration or saved scoped permissions: the operator
confirms the time and the `unattended` grant together.

The grant is what the woken turn may do while the operator is away:
`commands` or word-boundary `command_prefixes` (chained commands never match),
`file_changes` inside the project, `tools` (trailing `*` matches a prefix),
free-text `notes` for limits approvals cannot express, and `valid_minutes`.
The host answers covered approval requests once with a one-shot accept; anything
else stays pending, is logged, and raises the question notification. The grant
is held in memory and ends with the woken turn, its validity window, a session
change, or an LCR restart, so later approvals fall back to the operator. A
session that raises no approvals (for example YOLO mode) cannot be blocked by
the host; the delivery prompt states the grant and tells the engineer to stop
and report instead of exceeding it.

`engineer.wakeup_list` lists a project's pending wakeups with their grant.
`engineer.cancel_wakeup` withdraws one immediately, but only for the embedded
session that scheduled it; other callers are refused and pointed at the
operator. **`/wakeups`** on the dashboard lists every project's pending
wakeups, and from an embedded pane lists that project's; `c` cancels the
selected one.

## Owner decisions

Use one `owner_card` on /boards for decisions and media reviews. A pending answer has no expiry. Notes alone never authorize action. Read all conditions and verify the outcome before closing.

## Legacy owner-board click-to-wake

`engineer.board_watch_register` (operator-confirmed) opts one owner board's
typed review outbox in to durable wakes for one exact session of the calling
project; `engineer.board_watch_unregister` is the immediate explicit stop and
the `engineer.board_watch_status` query reports cursor, integrity, and each
event's review state separately from its mailbox delivery. A wake is an
ordinary engineer message, so it only requests review and grants no external
authority. Protocol, durability and limits: `docs/owner_board_click_to_wake.md`.

## Managers for ongoing responsibilities

`responsibility.designate` makes one stable tracked project the manager of a
role such as `resource_manager`. It sets an explicit audience, either
`visible_portfolio` or exact project paths, for 1 to 365 days (default 90).
`responsibility.revoke` ends a role. Both are portfolio-scoped and always
operator-confirmed, and neither is eligible for saved or collaboration
permissions. Each is bound to the `expected` prior designation from
`responsibility.lookup`, which is absent or an exact project path and revision.
The host applies the change atomically only if the role still matches, so stale
proposals cannot affect a replacement. A role grants discovery only. Flow,
states and limits: `docs/responsibility_discovery.md`.

Recurring checks grant no command prefixes or tool access. See the
[offline reader candidate](scheduled_reader.md) for a separate, test-only
design for scheduled reads.

## Intentional continuation after an action

`propose_control_operation` accepts optional `resume_on_success: true` for
embedded MCP and native LCAgent callers. Use it only when unfinished work should
continue after the operation succeeds **and the caller will end this turn
immediately**. Omit it for final handoffs, notifications, or work with no
follow-on steps. Immediate result/review metadata calls do not accept it.
Help Chat retains its own terminal-proposal flow and does not expose this option.

An opted-in proposal returns `end_turn: true`; this takes precedence over
`automatic_delivery`. The caller ends without polling or queuing more work.
LCR binds the wait to the live caller's host channel, exact provider session and
input revision. Only one outstanding continuation may belong to a control
channel. Once execution succeeds and the originating turn becomes idle, LCR
supplies the result in one guarded follow-up input. Engineer-message completion
means delivery; the worker's completed-task report remains a separate event.

New input (including a steer), explicit stop, closed/replaced sessions, operation
failure/cancellation, or a host restart suppress the wakeup. A canceled wakeup
does not cancel the operation itself: approving an old action can still execute
it without reviving its old workflow. Provider input guards recheck the revision
under the session lock, so a late callback cannot race past newer input.
Unknown identity and ambiguous delivery fail closed. The host persists a
single dispatch attempt before sending; after a crash it does not retry an
uncertain callback. Results and `continuation_state` remain available through
`get_control_operation`; manual continuation remains possible. These guards do
not reinterpret idle sessions or assistant prose as requests to resume.

When an opted-in operation fails, its terminal status and a failure receipt are
persisted atomically. The existing exact-session mailbox delivers the receipt
to the caller, including after a host restart or a late session binding. This
reports the error without resuming the failed workflow: the caller must report
the failure and wait for new instructions. It does not authorize a retry, create
a replacement conversation, or notify whichever session happens to be open.
Engineer-message requests retain their existing delivery-failure receipts.

LCAgent host snapshots use the same launch control key as repository admission.
Its native controls authenticate with the stable logical thread ID; both keys
refer to the same recorded conversation, while per-turn run IDs remain audit
identifiers. Across Codex, Claude Code, OpenCode, and LCAgent, reopening the exact
recorded provider session recovers an isolated task's original host key for a
held lease or an unfinished recorded handoff, including a handoff blocked by an
earlier failed resume. Admission still verifies live writers, Git state, and
the unchanged handoff fingerprint before starting a new turn. A different
provider/thread, a missing handoff, and submitted or reviewed result boundaries
do not qualify for unfinished-run recovery.

Restart on the updated build and reconnect existing provider sessions to load
the new tool schema, generated runtime skill and live input guards.

## Architecture

The `integrations` domain exposes `integrations.manage` through the same
confirmation path, with explicit provider/scope and an inspected configuration
revision. It covers skill installation/visibility/removal, supported native
plugins, MCP configuration, and separate connection checks. Help Chat and all
embedded providers can propose these actions. See
[Agent integrations](agent_integrations.md) for compatibility and activation.

```text
generated runtime skill                 embedded LCAgent
          |                                    |
          v                                    v
four MCP discovery/operation tools    four native control tools
          |                                    |
          +------------------+-----------------+
                             v
internal/control registry and strict invocation validation
                             |
                             v
                 SQLite control_operations queue
                             |
                             v
                       TUI confirmation
                             |
              +--------------+---------------+
              |                              |
              v                              v
     ordinary typed executor       SQLite engineer_messages mailbox
                                             |
                                             v
                           steer / exact resume / wait for idle
```

The isolated MCP process writes a `proposed` operation to SQLite. A background
TUI relay claims one proposal at a time and changes it to
`waiting_for_confirmation`. Arrival raises a persistent agent-request notice
without taking keyboard focus from the operator's current surface. The
operator presses `Ctrl+G` to deliberately open a TUI-owned modal showing the
capability-specific target and effects, including over an embedded Codex,
OpenCode, or Claude Code pane. The modal does not open or depend on Help Chat.
Only `Enter` after that explicit review transition moves the operation to
`running`; cancellation and the final execution result are written back for
the originating session to inspect. For `engineer.send_prompt`, a successful
confirmation receipt includes a mailbox message id and queued delivery state;
it is not a claim that the recipient has already received the prompt.

Follow-on host dialogs stay on that same surface. For example, confirming
`git.prepare_commit` opens the normal commit preview over the embedded session
and gives the preview input priority without hiding or closing the session.
Help Chat proposals reuse the same stateless structured-dialog renderer, but
Help Chat owns only proposals created by its own conversation. Its in-process
path does not enqueue an MCP operation: the typed invocation is returned to the
host model directly, then the same snapshot validation and explicit confirmation
rules apply.

A canceled or failed operation ends the originating agent's current write-side
workflow. The runtime result tells the agent to stop rather than retry the
operation or continue later mutations or external actions through shell or
another tool. A fresh proposal can be created on a later user turn.

The confirmed `engineer.send_prompt` capability can target Codex, OpenCode,
Claude Code, or LCAgent and can pin a known session id for every provider. If no
target id is supplied, LCR binds the currently selected known recipient when
possible. A Claude launch still passes through the normal `ANTHROPIC_API_KEY`
billing warning; enabling Claude in the control executor does not bypass that
operator acknowledgement.

Waiting confirmations are returned to `proposed` when a new TUI host starts, so
a restart does not strand the request. Mailbox deliveries interrupted after a
claim are returned to `queued` and retried against the same target. The
standalone web server does not claim operations because it has no equivalent
operator-confirmation or mailbox-dispatch surface.

Provider submission and the SQLite delivery receipt cannot be committed in one
transaction, so the crash-boundary guarantee is at-least-once: a host failure
after provider acceptance but before the receipt commit can repeat the prompt.
Every delivered prompt carries its stable LCR message id so the receiving agent
can recognize that narrow restart retry case as the same handoff.

## Authority and safety

Capabilities declare one of three cumulative authority scopes:

- `project`: actions bounded to a project, such as TODO and Git flows.
- `portfolio`: cross-project actions, such as project creation and delegated
  task lifecycle.
- `host`: application-wide settings.

LCR-managed embedded sessions receive `portfolio` authority. Host settings are
therefore absent from their catalog. The internal runtime-MCP CLI defaults to
`project` unless its launcher explicitly grants more.

Authority controls discovery as well as proposal validation. Capabilities require
explicit TUI confirmation, with the project collaboration and opted-in structured-task metadata exceptions. The operation id
is generated by LCR and injected as the invocation `request_id`; the caller's
optional `request_id` is an idempotency key scoped to its embedded session.
Reusing that key with different arguments is rejected.

This surface does not mean arbitrary access to LCR internals. It exposes every
action deliberately registered as a typed capability. It does not expose a
generic shell command, raw database access, TUI key injection, or an
unconfirmed mutation escape hatch.

## Adding capabilities

Add a new action to the internal control registry:

1. Define its name, typed input normalization, strict validation, output schema,
   risk, confirmation policy, host effects, domain, and authority scope.
2. Implement or reuse its TUI-hosted executor.
3. Add registry, MCP discovery/proposal, and confirmation-lifecycle tests.

No new MCP tool or extra generated-skill schema is needed. The new action
appears in compact listings and its full schema is loaded only when described.

## Performance model

The always-visible cost is four small tool definitions plus the short skill
metadata. Capability summaries are returned only after a list call, and one
full schema is returned only after a describe call. This keeps the design
portable across MCP clients.

If a model host supports native deferred tool loading or tool search, the same
MCP namespace can additionally be marked deferred by that host. That is an
optimization of the first discovery step, not a correctness dependency and not
a replacement for the registry, authority checks, confirmation, or durable
operation lifecycle.

## Structured task results and caller review

Set `structured_results: true` on `agent_task.create` to opt into this contract.
The confirmed creation authorizes bounded metadata submission by the exact worker
and review by the exact originating caller. It does not authorize correction
turns, commits, pushes or deletion. Legacy tasks retain their free-text handoff.

- `agent_task.submit_result`: exact `task_id`, current `run_id`, outcome
  (`ready_for_review`, `blocked`, `failed`), short summary, optional criteria,
  checks, base revision, changed files, risks and questions. Checks name command,
  working directory, outcome and exit code. Payloads have schema-enforced bounds.
- `agent_task.review_result`: exact current `revision`, `accept` or
  `changes_requested`, summary and independent caller checks. Acceptance requires
  a ready result and idle handoff with repository ownership released. An explicit
  host operator review is also supported. Workers cannot approve themselves.

These two metadata capabilities execute immediately through the shared control
executor. Their receipt has no queued operation ID; do not poll
`get_control_operation`. Identical submissions/reviews are idempotent by run or
revision; conflicting replacements are rejected. Actor identity comes from the
host connection, never tool arguments. Historical claims/reviews survive restart.

The worker ends its turn after submitting. The host verifies idle, captures and
releases repository ownership, then queues one revision-tagged callback. It waits
for the original caller to be live and idle, rechecks the revision immediately
before submission, and never starts a missing caller or steers an active turn.
Explicit worker/caller stop cancels pending callbacks; late worker results remain
inspectable without reviving automatic review. Free-text-only endings become
`unclassified`. Task phases and concise evidence counts remain visible in the TUI.

Review rejection does not itself launch work. `agent_task.continue` creates a new
run that resumes the same worker on the exact reviewed edits rather than a clean
checkout. After acceptance, an explicitly authorized `agent_task.continue` can
also start a new run on the accepted handoff. This preserves the
previous result and review revisions and revokes the old run's correction grant.
Generic prompts retain their boundary checks. The handoff records both an exact
fingerprint and a HEAD-independent content digest (`handoff_content`, relative
to `base_head`, recursing into changed submodule checkouts and covering
untracked files). A caller may therefore merge the result by committing exactly
the accepted edits in the worker checkout, submodules included, and still
continue: the host admits the checkout when it is on the same branch, HEAD
descends from `base_head`, and the content digest matches. Any other change
(extra or modified content, a switched branch, rewritten history, or a legacy
handoff without a digest that is no longer byte-identical) is reported with its
reason for inspection rather than adopted. The `task-merge-continue` knowledge
topic documents the caller workflow.
`agent_task.close` cannot bypass structured acceptance.

### Correction grants

`agent_task.create` accepts optional `max_corrections` (0–3, requires
`structured_results`). The operator agrees to it in the same confirmation that
creates the task, and the dialog states it. It covers nothing but a correction:
the original caller, from its host-bound session, reopening this task with
`session_mode: resume_or_new`, an inherited provider and its saved model, while a
`changes_requested` review of the current revision is outstanding. A fresh
session, a named provider or model, another caller, a worker reopening itself, an
accepted or superseded revision, an archived or completed task, and a grant that
is spent or revoked all return to ordinary confirmation rather than failing.

A round is consumed atomically when the grant authorizes execution, so a
duplicate or replayed proposal cannot spend two. The grant survives new runs
without refilling. Any explicit stop revokes the remainder, and the operator can
revoke it from the task actions dialog without stopping the worker or touching
its edits. Task detail states how much of the grant is used and whether it is
live, spent or revoked. Grants never cover commits, pushes, deletion, model
changes or a second concurrent worker.
