# Owner boards in Little Control Room

The **Owner boards** link on the local LCR dashboard opens `/boards`.
Press **alt+d** in the TUI to open the local desk. With mobile access off,
LCR serves just the desk on an ephemeral loopback port. Personal instruction
files are optional. Settings → Advanced → User name applies to new sessions.
The default is empty and displays as “user”. No account details are consulted.

## Confirmations and stalled work

The desk lists pending host confirmations with the requester, action and original
wait time. Open the corresponding review in LCR with **ctrl+g**. A desk vote
does not authorize an operation. Hidden projects keep their details private.

The existing session classifier can flag an unfinished turn that needs a person
or has no next trigger. After three minutes the host can send one reminder to
the same open, idle engineer. It checks the session and work again just before
delivery. An open card, pending approval, worker, scheduled wake, deliberate
pause or newer turn prevents that reminder. It never opens a session or adds
permissions. Failed delivery or an unresolved follow-up appears on the desk.
The host won't replay a reminder interrupted by a restart.

This depends on a current, confident assessment and a known completed turn.
Unclassified chats can be missed. Recent older assessments can appear on the
desk without sending a reminder. Use `record_project_brief` with
`next_state: owner` and `needs.owner_card_id` for human input. Use `scheduled`
with a future RFC3339 `retry_at` for an existing trigger, `continue` for work
still owned, or `paused` or `finished` as appropriate. Writing a brief does
not create a wakeup.

## Ask for a review

After updating LCR, start the updated TUI and refresh the managed session's
tool connection if `owner_card` is missing. No board registration or separate
web service is needed for an LCR card. Directors post explicitly. LCR does
not import an earlier conversation or follow paths in chat.

The executing director calls `owner_card` from its bound conversation. For
example, prepare the following files in the tracked checkout and post once.

```json
{
  "action": "post",
  "card": {
    "key": "winter-cut-r4",
    "kind": "decision",
    "title": "Is the winter tour ready for device testing?",
    "blocks": "Release testing",
    "impact": "release",
    "detail": "Check the ending before device testing. Testing stays on hold until you answer.",
    "attachments": [
      {"path": "out/review/r4/tour.mp4", "caption": "Watch the ending"},
      {"path": "out/review/r4/snow.png", "caption": "A on the left, B on the right"}
    ],
    "questions": [
      {"text": "Ready for device testing?", "options": ["Yes", "Revise first"]},
      {"text": "Which snow effect?", "options": ["A", "B"], "recommended": "B"}
    ]
  }
}
```

Share the returned `/boards#card_…` link. The same project key, originating
conversation, content and files return the same card on retry. Use a new key
for a new version. To retire an unanswered review, call `withdraw` with its
`id` and an `outcome` explaining why.

**Open questions** shows decisions and media reviews together. Explicit
`impact` values (`release`, `store`, `post`) require a short `blocks` description.
These blockers come first, then deadlines and older requests. Upcoming items live in History. Use the actual options, such as
Accept and Reject, or multiple questions. Nothing is preselected.

- **Comment** sends feedback on its own, even if an option is selected.
  The card stays open. A director reads all `notes` using `get`.
- **Review answer** shows the exact selections and comment before confirmation.
  A review without questions offers **Finish review** for final feedback.
  Switching cards keeps drafts on this page. Confirmed answers are final.
  A changed note count or changed media blocks a stale answer.
- Use **Review in LCR** to request the original host dialog. The browser
  cannot approve a control operation. **alt+w** lists outstanding human
  requests. **ctrl+g** opens the current control confirmation.
- For a sign-in card, **Enter** in **alt+w** opens the desk card.
  Use **Open browser** there and return to that card to answer.
- On other managed browser requests, **Enter** shows the browser and leaves the
  requesting chat ready behind it when that exact session is open. Return
  to LCR to reply. In **alt+w**, **s** goes straight to the chat and **d**
  prepares an editable “Done” in an empty, idle composer. Existing drafts
  stay intact. Only send the reply after completing the requested step.
  Showing a page or drafting a reply leaves the request open.
- Enable alerts in the desk for cards and host requests. With the desk open
  it checks every 15 seconds, including while editing. An unfinished draft
  keeps its form. Clicking an alert tries existing tabs in order. A tab has
  three seconds to load and select the item. If no tab succeeds the browser
  opens its exact link. A hidden confirmation shows only a count and the
  **ctrl+g** shortcut. The original host still enforces visibility.
- With all desk tabs closed or permission denied, there is no browser
  notification. Look for **alt+d · Decisions** just below the TUI header and the
  existing **ctrl+g** or **alt+w** notices. The decision count comes from
  a background read and excludes upcoming and answered cards.
- Earlier requests that cannot be safely matched keep their source links
  during migration. The old inventory is loaded separately. Directors
  reconcile unresolved requests and conditions before disabling old forms.
- A manager can link an upcoming item to the director's card using its
  returned ID. Replace `card_EXAMPLE` below. A date does not schedule execution.

```json
{
  "action": "post",
  "card": {
    "key": "holiday-post-v1",
    "kind": "upcoming",
    "title": "Friday post",
    "detail": "Waiting for reviewed footage. Use the fallback if delayed.",
    "due": "2026-12-25T12:00:00+09:00",
    "depends_on": "card_EXAMPLE"
  }
}
```

- **History** preserves answers, delivery state and director outcomes. Submit
  saves the choices and comment together and queues one pointer to the exact
  conversation in the same transaction. The mailbox follows a recorded
  handoff and retries pending answers across restarts without expiry.
  An idle Claude Code director can receive an answer while its managed
  stream still runs background work. LCR checks the exact conversation,
  idle parent and open review again before submission. Active turns,
  pending approvals and model changes still wait. An uncertain submission
  requires reconciliation before acting. Delivery alone proves no action.
  Comments, ordinary messages and legacy board wakes retain their deadlines.
  A different open session in the checkout cannot inherit an answer by
  coincidence. After a retry, check the existing effect before acting.
  Close with evidence of what changed or a specific blocker.

Use a single card for every decision. Link its immutable ID from a brief.
Use the separate status and history APIs for integrations. Retain the old
board and follow-up settings during migration.

The origin or its recorded successor calls
`{"action":"get","id":"card_EXAMPLE"}`. Reread the whole comment alongside
all choices. Report the outcome with
`{"action":"close","id":"card_EXAMPLE","outcome":"Revision requested. Testing remains on hold."}`.
Upcoming items can be closed directly. A manager using portfolio MCP can
check its own linked item's `dependency_state` for a visible nonprivate
project. It receives neither the director's answers nor the comment.
Coordinate next steps with the director. Delivery, an answered state and
closure are all distinct from approval to proceed.

### Replying to a question in a comment

When a user asks a question in a comment or earlier note, answer it in the
outcome and set `reply` to true when closing the answered card.

```json
{
  "action": "close",
  "id": "card_EXAMPLE",
  "outcome": "Yes, the preview includes both sizes. The release is still on hold.",
  "reply": true
}
```

The reply appears under **Replies** on the desk until the user clicks
**Mark as read**. It needs no decision. Opening the desk, refreshing and
restarting leave the reply unread. The full card stays in History.
Marking a reply read changes no answer, permission or delivery.

Old outcomes stay in History by default. To surface a missed reply, the
author or recorded successor can call close with the identical outcome
and `reply: true`. Never rerun the original action. A retry cannot edit
the outcome or resurface a reply already marked read. A note alone cannot
close a pending decision.

### Media and trust boundaries

Use up to six regular files under the checkout's `out/review/` directory.
Supported previews are PNG, JPEG, WebP, MP4, WebM (up to 128 MiB each),
plain text and Markdown (up to 256 KiB each). The desk formats Markdown in
card details, outcomes, director briefs and `.md` previews. Single line breaks
are preserved. Headings, emphasis, lists, tables, code and explicit HTTP,
HTTPS and mailto links are supported. HTML is inert, and Markdown cannot
embed remote images. Oversized or deeply nested formatting falls back to
plain text. Owner comments, answer choices and `.txt` previews stay literal.
Playback depends on browser codec support. LCR rejects absolute attachment
paths, remote attachments, hidden files and symlinks. It stores hashes and checks them on preview and
submission. For shared storage, stage only the approved files in a versioned review folder and check the hashes against the originals. Keep versioned originals available for later playback. Removing
them leaves the saved reply and outcome intact.

The desk trusts the local host. It checks loopback access and same-origin
browser submission but cannot authenticate a person against other local
programs. Do not use it as a security boundary or submit on the owner's
behalf. Existing holds, provider confirmations and external permissions still
apply. The desk does not publish, install builds or change grants.

## Keep one row per decision

When a card already owns the whole question, prefer `needs: null` and link
it in the brief's next step. If the question also belongs in the brief, use
`"owner_card_id":"card_EXAMPLE"` inside `record_project_brief.needs`. Use
the exact ID returned by `owner_card` for that version. Only the same visible
checkout, provider and author session can pair them. A newer card gets a new
ID. An older linked brief follows a saved answer into History. Newer briefs,
withdrawals and uncertain matches stay separate. An ID in prose cannot fold
anything. Use a Git check only for machine-resolvable status.

## Local chat replies

In a live local web conversation, type a choice and use **Reply to a
decision…**. Select the intended question. For one exact option in the
original channel, the button states what it will send. Other conversations,
attachments, notes and sensitive actions go through the desk for confirmation.
The browser transfers a draft to the current tab. The URL contains only the
card ID. Ordinary messages, agent relays and notes cannot cast votes.

## Managed sign-in

Prepare one unresized tab at the exact step using the session's managed
Playwright browser. Call `request_browser_attention` once with a stable key
for this attempt, a URL without credentials or tokens and a short instruction.

```json
{
  "sign_in_key": "reports-sign-in-1",
  "url": "https://login.example.test/account",
  "message": "Sign in to the reports account, then return to this card."
}
```

LCR raises the existing window, verifies it is visible and records a linked
card and request together. Stop the turn on success. A repeat with the same
key and request returns the pending card without another reveal. Never use
a plain card as a fallback. Existing free-text cards are unchanged. Without
the key, ordinary browser attention keeps its previous lifecycle.

On the same Mac, **Open browser** raises that tab again. The desk sends
only the card ID. It cannot navigate to a supplied URL, start a browser or
transfer a login. Verification requires a live, managed Chromium window
with local launch evidence, a debugging port and one matching page.
Headless sessions and platforms without this visibility check cannot post
sign-in cards. A competing foreground session, changed URL (including query
or fragment), replaced tab, expired session or failed reveal blocks opening.

Opening, commenting and unrelated messages leave the card pending.
Answer **Signed in** or **Could not sign in** on the card. If the page is
gone, the second choice still works. The originating director can also use
`owner_card` to withdraw an obsolete request. Read the full answer and
notes before resuming. Verify the account separately. No action permission
is implied.

## Migration from earlier versions

On startup LCR can link an unambiguous old brief to a new card when the
author binding and exact snapshot still exist. Review any remaining earlier
requests before switching off old forms. Board references in previous briefs
remain readable. New reports may link only their own open card.

For an already saved brief without this field, the LCR host can supply a
reviewed pairing in `owner-desk-links.json` beside the database. Keep this
local file private. Each entry pins one checkout and exact recorded timestamp.

```json
[
  {"checkout_path":"/absolute/path/to/studio","recorded_at":"2026-12-01T09:00:00Z",
   "board_id":"demo-board","item_id":"clip-4","view_revision":"revision-7"}
]
```

For a native card, replace the three board fields with `owner_card_id`.
A host-reviewed brief covering several items on the same board can include
`also_item_ids` with the other IDs. All must be open at the same revision.
Verify all original conditions before migrating a combined request.
For a relay from another registered director, pin `target_checkout`,
`target_provider` and `target_session` in the private mapping as well.
Both board assignments must still match. Only the host can supply relays.

A new brief invalidates its old pairing. Multiple mappings for the same brief
are ignored. Closed items, an unconfirmed owner or a changed board revision
leave the brief separate. Even an unrelated board edit may change the view
revision. Recheck before supplying a new link. An offline board can retain a
pair from the same cached revision with its last-seen warning.

For a legacy brief that still asks a reviewed question, first verify the
original answer and the director's review. An explicit mapping can then
replace `view_revision` with `review_event_id` and `review_item_id` from
that receipt. Keep the original `item_id` for the source link. The watch
may use a different identifier for the receipt. Never derive it from text.
This works only for a single item from the same director. The desk moves
the brief to History with the delivered, reviewed receipt while the current
watch, timestamps and online board confirm the match. If the receipt leaves
the visible history, the item reopens or evidence conflicts, the brief is
shown again. Refresh the original brief once the question is settled.

## Compatibility feed for independent follow-ups

The compatibility API retains independent tasks such as a separate
playtest. To opt in, place a private regular file named `owner-desk-source.json`
(mode 0600) in the LCR data directory beside `owner-desk-links.json`.

```json
{"project_path":"/absolute/path/to/assistant","url":"http://127.0.0.1:8770/"}
```

Use the exact assistant checkout and a numeric loopback HTTP origin with a
port. The compatibility endpoint reads both files. Remove them to undo
the integration. Keep them out of repositories. Keep the original source
available until its open items and history have been checked.

The host requests `GET /api/owner-followups` directly, without credentials,
proxies or redirects. The adapter checks current visibility independently
and emits only unsnoozed personal actions. It must exclude board and chat
copies, answers, receipts and controls. A sample response follows.

```json
{"version":1,"as_of":"2026-12-22T10:00:00+09:00","complete":true,
 "items":[{"id":"drive-2","title":"Try the updated drive",
           "project_path":"/absolute/path/to/game","url":"/#today",
           "since":"2026-12-19T00:00:00+09:00"}]}
```

Use stable IDs and RFC 3339 timestamps. Both `since` and `due` are optional.
The host checks the source and item checkouts again. Only visible, in-scope
projects on disk qualify. The only link is the registered origin's `/#today`.
The feed has an eight-second timeout and a two-minute freshness limit.
Read the feed status from the compatibility response. Independent personal
tasks stay in the originating service. A successful read does not establish
whether someone completed a task.

Before switching, compare IDs, versions, destinations and comments against
the original sources. Check that an independent follow-up survives beside
a board decision for the same project, that privacy changes remove both links
and rows, and that the API reports offline sources after refresh and restart. Confirm
delivery and execution separately. Keep the previous routes available.

Run `node --test internal/server/owner_board_rows.test.cjs` to check the
inbox and notification routing in addition to the Go tests. Run
`bash scripts/test-decision-upgrade.sh` for a temporary profile created
with v0.8.12 and read back with the candidate at HEAD.

## Existing acceptance board registry

Add one entry to the LCR host's TOML config. Use a stable board ID and the
exact LCR project or worktree path. Use the same ID as the board's review
watch so LCR can attach the watch's receipts to the board. The URL must be
an HTTP root on a numeric loopback address with an explicit port.

```toml
[[owner_boards]]
id = "example"
title = "Example"
project_path = "/absolute/path/to/studio"
url = "http://127.0.0.1:9876/"
legacy_acceptance = true
```

Use `legacy_acceptance = true` for legacy boards that
serve **Open questions** and **Ready for you to check** sections and saved choices
in `/api/state`. Other acceptance boards default to the structured
`/api/owner` active items. The registry works without a review watch. To
display the director in that case, optionally supply `director_provider`
and the exact `director_session_id` together in the local config.

Register the [review watch](owner_board_click_to_wake.md) from the director
session once the board writes review events. An existing watch supplies the
director and overrides the optional config binding. LCR follows recorded
`/handoff` successions. An unregistered or broken watch is visible in the
inventory. Rebind explicitly if the board or its outbox moves to a new
checkout.

## Read-only inventory integration

For project navigation, the host's `GET /projects` includes an optional
`owner_boards` array with each registered board's `id`, `title`, and root
`url`. It is attached to the exact project or linked checkout in the registry.
Use these links whenever the project is shown, including when it has no
pending decisions or the board is offline. Project reads never wait for a
board to respond. The links are only included on loopback requests and follow
the visibility rules of the project list.

An integration can read `GET /api/owner-boards` from the same local LCR
listener for card, availability, and receipt updates. The endpoint is host-only
and uses the same project visibility filtering as LCR's other read surfaces.
The version 1 envelope includes `as_of`, `boards` and an optional `cards`
list for the review desk. Each LCR card includes `id`, `project_path`, `kind`,
`title`, `state`, optional `due` and a relative `url` to open on the LCR host.
The inventory omits feedback, answers and media paths. For each board, use the
following fields.

| Field | Meaning |
| --- | --- |
| `id`, `title`, `project_path`, `url` | Stable board identity, display name, LCR project, and original board link |
| `availability`, `last_checked_at`, `last_seen_at`, `problem` | Most recent read result and last successful observation. When unavailable, any shown cards are from that last successful read |
| `director`, `review_watch` | Exact current director when known and the watch's registration or integrity state |
| `open_cards` | Owner actions still lacking a saved choice. Each card has a deep link |
| `receipts` | Recent native review requests, with review and delivery reported independently. A saved choice with no known receipt is marked unknown for both |

LCR refreshes board reads on demand, at most once per board per 15 seconds.
The last successful read is retained across LCR restarts. Empty open cards
on an unavailable board mean its current state could not be verified. An
expired notification remains an outstanding review until the board reports a
resolution or cancellation. An answer saved on a board without an LCR
review event has no delivery or review evidence in LCR.

An integration links to the original card for decisions. The inventory uses read-only
requests and exposes card titles and status without saved answer text or
notes. A board can stay online with unchanged cards indefinitely.
