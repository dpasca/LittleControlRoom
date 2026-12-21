# Hands-off internal work and service sign-in

## Starting point

The PA's message grants to individual directors do not cover publishing → game
or Store → game. Current grants apply to exact project pairs. A worker's new
linked checkout also has its own path. The same isolation explains the Meshy
handoff: a new worker checkout gets a different managed browser profile, even
with project-scoped browser isolation. While the work fits the signed-in
session's existing authority, continue there by exact session ID. Otherwise
prepare the worker's own sign-in through browser attention.

Keep the current [control surface](agent_control_surface.md) and
[browser policy](reference.md) as the baseline. Roll out each stage behind an
operator-controlled opt-in with the existing behavior as the default.

## 1. Preview trusted-team approvals

**Smallest first PR after the dispatch preview:** add a read-only simulator
for one proposed team rule. Feed it typed control requests and host-resolved
identities. Show allowed, denied, or unknown with the matched rule, target and
reason. It grants no permissions and writes no team configuration. Use the
decisions from [control permissions](../internal/control/permissions.go),
[operation storage](../internal/store/control_operations.go), and
[task supervision](../internal/store/agent_task_supervision.go) to show where
a rule would reduce confirmations. Include a fixture for PA, publishing,
Store, and game with the two missing direct edges and a newly created worker
checkout. Measure potentially avoided prompts in aggregate, without retaining
prompts, URLs, account names, or project paths in metrics.

## 2. Opt in to bounded internal approval

- The operator selects trusted project identities, direct source-to-target
  edges, and an explicit capability and argument subset. Start with internal
  messages to known recipients and bounded task creation or continuation.
  Show the edges before enabling them. Membership alone conveys no action
  authority, and trust never becomes transitive.
- Derive child checkout membership from LCR's task and repository ownership
  records at creation. Bind the grant to the worker, run, provider, repository
  and originating authority. Deny unknown provenance, sibling paths, reparenting,
  private resources outside the rule and explicit holds. Preserve exact targeting.
  Use [task repository ownership](../internal/service/agent_task_repository.go)
  and recheck authorization and lease state before execution.
- Store one decision per caller, request ID and normalized arguments. Replay
  returns the original receipt. A changed target, scope or action is a new
  decision. Reject an idempotency key reused with different arguments. Keep
  sensitive actions individually gated under current rules, including publishing,
  sending mail, destructive changes, credential access, and transfers or
  payments. Team approvals cannot override provider checks.
- Give each grant an expiry and an operator-visible revoke and emergency stop.
  Expiry, revoke and stop prevent queued operations that have not started.
  For a running operation, invoke only its supported stop path and report the
  receipt, interruption or uncertainty. Never retry a possibly completed
  external write automatically.
- Persist states for approved, queued, delivered, completed, failed and
  uncertain. Release dispatch and repository locks before waiting for another
  session or human. Use the [mailbox](../internal/store/engineer_messages.go)
  and exact continuation to wake only after the required receipt. Detect
  dependency cycles or time out with a visible reason. No worker should wait
  on its caller while holding a resource the caller needs to answer.
- Provide an overnight digest with counts by category and links to local
  receipts, outstanding approvals, stops, failures and uncertainty. Aggregate
  routine successes and keep urgent or owner-blocked items visible immediately.

**Acceptance:** missing edges stay gated with the feature off. The two explicit
team edges pass only their allowed requests with it on. A host-created eligible
worker passes while a lookalike path fails. Replay, restart and concurrent
delivery execute an internal action once. Expiry, revoke, stop and stale leases
block queued work. Busy caller and worker can exchange receipts without a
cycle. Individual approval coverage and the existing report delivery tests pass.

## 3. Dedicated service profiles

Prefer a scoped connector or OAuth connection bound to a named service account
and allowed operations. Keep refresh tokens in an OS-backed secret store such
as Keychain when durable storage is necessary. Pass agents opaque connection
handles and bounded tool results. Keep tokens and credentials out of prompts,
logs, environment dumps, arguments, receipts and tool responses.

For services that need UI interaction, the operator explicitly creates a named
persistent profile for one service and account and assigns eligible teams or
sessions. Show the selected profile, expected account, and lease status before
dispatch. Use an allowlisted service origin boundary at the browser broker,
including redirects, and fail closed when identity or scope cannot be checked.
The profile is dedicated to LCR, without access to the global personal browser.
Keep cookies and login storage in that profile. Avoid exporting, cloning, and
passing stored browser state to agents.

Build on the [managed profile and lifecycle](../internal/browserctl/managed_playwright.go)
and [profile preflight](../internal/browserctl/profile_preflight.go).
Use one host-managed browser owner per profile, with a durable exclusive
lease and a bounded queue for eligible jobs. Holders release on completion,
cancellation or verified process exit. Check the lease generation on every
attachment and before transfer. On restart or uncertain ownership, reconcile
the process and durable lease before another open. Expiry alone cannot release
a live browser. Queue waiters park without holding repository or dispatch
locks. Revoke removes future access and ends current access through supported
stop and detach paths. Rollback disables new leases and restores ordinary
isolated launches after current leases drain or the operator stops them.

For Gmail phone MFA, prefer the scoped Gmail connection. If its OAuth consent
or the dedicated browser requires a phone challenge, send one owner-attention
request for the exact login context using the
[runtime handoff](../internal/runtimemcp/server.go). Park work and keep the
context alive for a bounded time. The operator completes the phone challenge
directly. After handback, verify the expected account using connector identity
or service identity UI before proceeding. Expiry, cancellation or account
mismatch leaves the task visibly blocked. Agents never receive MFA codes,
passwords or session artifacts. Gmail sends still require their individual gate.

**Acceptance:** two eligible jobs reuse one service sign-in sequentially,
while a concurrent opener waits and an ineligible job gets no access. An
unverifiable owner or account, wrong redirect origin, revoke, cancel, crash and
restart all fail closed without cloning state or opening a second profile.
Test a simulated phone challenge and mismatch without collecting any
credentials. Verify logs and digest contain only redacted status. Test
rollback with a queued job and a live lease.

## Message permissions

For an ordinary exact-session message, Ctrl+G orders choices from narrowest
to broadest. Choose once, the exact one-way route for 24 hours, matching sends
from this caller session, or **Always both ways**. The last choice (4 when
all four are available) previews the project pair. Enter saves it. Follow-current
requests omit the exact-session choice. Check the label for other actions.

To preapprove several routes, select a project, open `/collab` and press
`a`. Mark up to 12 visible, nonprivate checkouts with Space, then press Enter
to review and `y` to save. The selected project exchanges ordinary messages
with each listed checkout. Peers acquire no access to each other. Existing
sessions may resume. New launches, schedules, TODO redirects, model changes
and unrelated controls keep their own checks. Revoke individual pairs with
`r`. Other independently saved grants still apply.

### Exact messages

The first candidate adds a 24-hour, one-way message grant between two exact
sessions. The operator reviews the first ordinary exact-target message under
`ctrl+g` and selects **24 hours · this sender → this recipient only**. The preview
shows the destination provider, session and checkout. Coverage is later
messages from that same caller with the same typed routing settings. New
sessions, other providers or checkouts, the reverse direction, follow-current
routing, scheduled messages, launches and model changes fall outside this
grant. No project or task inherits it. Repeat this once for each intended
edge. Existing operator choices remain available.

To stop queued sends authorized through this option, revoke its entry from
the calling project with `/collab` and `r`. LCR checks the grant at claim and
again at provider admission. A send already admitted to the provider may
finish. A replacement grant does not revive a send tied to the revoked
grant. Older, independently approved grants keep their existing behavior.

For corrections, use the existing `structured_results` and bounded
`max_corrections` options when approving a new task. The review shows the
allowance. The same caller can use `agent_task.continue` after recording
`changes_requested` on the current revision, with the model fields omitted
and the existing session selected. Stop or revoke supervision on that task
to end the allowance. The allowance is count- and task-bound. It never
converts an accepted result into a correction.

The profile lease primitive is covered with fake profiles and is dormant.
Next, bind it to a host-owned named registry and queue with process
reconciliation, then add the identity and origin enforcement tests before
making it selectable. Team-wide setup and the overnight digest remain queued.

### Candidate activation and rollback

At an operator-approved restart, let current turns settle and quit the existing
TUI normally. Run the staged candidate with the same launch arguments:

```sh
/private/tmp/lcr-candidate-<commit>/lcroom tui \
  --config "$HOME/.little-control-room/config.toml" \
  --codex-home "$HOME/.codex" \
  --opencode-home "$HOME/.local/share/opencode" \
  --db "$HOME/.little-control-room/little-control-room.sqlite"
```

Keep the previous executable for rollback. Revoke any exact-message grants
in `/collab` and let the candidate record terminal receipts for queued
sends before rolling back to a binary that predates this option. Then quit
normally and launch the previous executable with the same arguments. The
database change adds permission expiry metadata and a receipt binding table.

### Reviewed correction approval

On a qualifying rejected revision, the operator can choose **Continue and allow
two reviewed corrections • 24 hours** at `ctrl+g`. This approves the displayed
continuation plus two future changes-requested reviews of that task. It binds
the original caller, exact existing worker, saved model and task authority.
The caller can name the saved provider or use Auto, and must leave model
overrides and reveal off. The saved worker and the exact reviewed or captured
Git baseline must still match at admission. In the task actions, revoke
supervision to end the allowance, or use the normal task stop to stop the
worker. Before rolling back, revoke new allowances and drain their confirmed
continuations to terminal receipts.

In the previous seven days, 47 continuations had operator confirmation. Forty-six
had a compatible provider and no model override and matched the recorded caller
and checkout. Of those, 39 followed an accepted result and 7 followed a
changes-requested review. The latter formed one repeating group, with at most
one later prompt in the 24-hour window under a two-follow-up allowance. That is
an opportunity estimate from persisted metadata. It does not establish that the
historical worker, repository boundary, and hold state would all have qualified.
Accepted results still require explicit authorization for new work.

### One review for queued accepted-result follow-ups

Queue the concrete local continuation requests from the same director session.
At the first eligible `ctrl+g` review, select **Approve these listed follow-ups
• 30 minutes** and review the full list through the final page before pressing
Enter. LCR shows two to four queued requests for distinct owned workers, with
the exact task, accepted revision, worker session, saved model, checkout and
prompt. The operator authorizes those operation IDs and typed arguments only.
A later prompt or another worker requires its own review, even if its words
are identical.

The plan can be revoked from the caller's `/collab` list. Expiry and revocation
block queued work and LCR records refusals instead of silently falling back
to another scope. A restart preserves queued items. Requests already admitted
when the host restarts have an uncertain outcome and must be inspected before
retrying. Provider controls still apply. The plan carries no worker-creation,
close, model-change, cleanup, or external-action authority. It checks that the
checkout still has the exact accepted Git boundary, including when a checkout
has been cleaned. A task's existing supervision state is preserved. The batch
is a separate manual authorization for listed requests only. A stopped task,
owner block, stale result or replacement cannot enter or run under the plan.

Seven-day measurement: the 39 accepted-result follow-ups came from three exact
callers and eight workers. One caller accounted for 37 across six workers, and
five workers repeated, with 16 on the busiest worker. Four later requests had
already been proposed while another distinct-worker request from that caller
was awaiting its operator decision. These are overlap opportunities, subject
to saved worker and Git eligibility at review. A caller can intentionally queue
independent requests together for greater coverage. The existing **Manage
workers for this session** scope also permits creation and model choices. Its
current supervision predicate would exclude these historical tasks under their
current saved state, so it was not widened.

The dormant service-profile fixture now also validates the named account,
exact HTTPS origin, and eligible caller before acquiring exclusive ownership.
Real service identity verification, redirect enforcement, process
reconciliation and a live broker remain disabled.

For rollback from this candidate, revoke any accepted follow-up plans in
`/collab` and wait for listed requests to reach terminal receipts before
quitting. Retain the preceding candidate and use the same TUI arguments
from the candidate activation section.

### Serial scope for one worker

On a qualifying accepted result, use `ctrl+g` and choose **This worker + next
5 local follow-ups • 24 hours**. Review the exact caller, task, worker session,
checkout, and saved model. This is an explicit approval of the displayed
continuation plus up to five future local prompts, which can differ. Each new
turn still needs an independently accepted result and the exact approved Git
handoff at admission. Creation, cleanup, closing workers, other models and
external actions receive no authority from this option. Revoke through the
worker's task actions to refuse queued admissions. Use normal task stop for
work already running. Revoke and wait for terminal receipts before rollback.

The store now records when acceptance alone retired a previous correction
allowance. An explicit revoke or stop blocks the serial scope. An older
revoked flag with unknown provenance remains ineligible, including after
further ordinary work. This release does not reinterpret any historical
flags or change live authority.

A five-use, 24-hour simulation across the 39 matching historical accepted
follow-ups found 29 hypothetical avoided confirmations in eight exact
caller/worker groups. All 39 rows relate to tasks with a legacy revoked flag
in the current database, so none of that historical cohort is provably
eligible today. Future tasks and workflows with a recorded safe provenance
can use the option without changing the default approval behavior.

The batch chooser refreshes while its review is open. A late eligible request
can add the batch option. Any scope change resets selection and scrolling
before the operator can approve it.
