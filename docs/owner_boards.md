# Owner boards in Little Control Room

The **Owner boards** link on the local LCR dashboard opens `/boards`.
Start the usual LCR TUI with its web listener enabled to use the page and
process review notifications. The review desk handles new LCR cards directly.
Existing project acceptance boards keep their own answer controls and links.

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

**Needs you** shows decisions and media reviews together. Explicit
`impact` values (`release`, `store`, `post`) require a short `blocks` description.
These blockers come first, then deadlines and older requests. Undated brief
questions and upcoming information follow. Use the actual options, such as
Accept and Reject, or multiple questions. Nothing is preselected.

- **Comment** sends feedback on its own, even if an option is selected.
  The card stays open. A director reads all `notes` using `get`.
- **Review answer** shows the exact selections and comment before confirmation.
  A review without questions offers **Finish review** for final feedback.
  Switching cards keeps drafts on this page. Confirmed answers are final.
  A changed note count or changed media blocks a stale answer.
- Project board rows use their original answer page. LCR reads headings only
  when the board item identity matches exactly. Offline boards keep the last
  successful inventory with a timestamp. Current director briefs are prompts
  to verify in chat. Human requests retain their LCR controls. The page refreshes
  once a minute when visible and idle, or manually with Refresh.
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
  conversation in the same transaction. The usual mailbox follows a recorded
  handoff, with a 24-hour delivery deadline. If delivery fails, the saved
  answer stays available. The director should read it on return.

The desk is a partial view. Keep personal tasks, device automation and
chat-only questions on their original surfaces. A newer brief replaces the
previous snapshot and cannot establish an answer. Avoid repeating the same
card in brief needs. No titles or votes are inferred from chat. Palace can link
to `/boards` without maintaining a second count or answer store.

The origin or its recorded successor calls
`{"action":"get","id":"card_EXAMPLE"}`. Reread the whole comment alongside
all choices. Report the outcome with
`{"action":"close","id":"card_EXAMPLE","outcome":"Revision requested. Testing remains on hold."}`.
Upcoming items can be closed directly. A manager using portfolio MCP can
check its own linked item's `dependency_state` for a visible nonprivate
project. It receives neither the director's answers nor the comment.
Coordinate next steps with the director. Delivery, an answered state and
closure are all distinct from approval to proceed.

### Media and trust boundaries

Use up to six regular files under the checkout's `out/review/` directory.
Supported previews are PNG, JPEG, WebP, MP4, WebM (up to 128 MiB each),
plain text and Markdown (up to 256 KiB, displayed as text). Playback depends
on browser codec support. Absolute paths, remote links, hidden files and
symlinks are rejected. LCR stores hashes and checks them on preview and
submission. For shared storage, stage only the approved files in a versioned review folder and check the hashes against the originals. Keep versioned originals available for later playback. Removing
them leaves the saved reply and outcome intact.

The desk trusts the local host. It checks loopback access and same-origin
browser submission but cannot authenticate a person against other local
programs. Do not use it as a security boundary or submit on the owner's
behalf. Existing holds, provider confirmations and external permissions still
apply. The desk does not publish, install builds or change grants.

## Link a director brief to a project-board decision

If a brief repeats a decision that already has a project board, the director
can include this optional field inside `record_project_brief.needs`.

```json
"board_item": {"board_id":"demo-board","item_id":"clip-4","view_revision":"revision-7"}
```

Copy the board ID from the host registry and the active item ID and current
`view_revision` from that board's `/api/owner`. The whole question must match.
Keep independent follow-ups separate. A Git check and board link are mutually
exclusive. The desk requires the visible checkout, provider and exact author
session to match the assigned director. It shows the question and deadline
once, with expandable brief details and a link to the original decision.
No answer or permission transfers between sources.

For an already saved brief without this field, the LCR host can supply a
reviewed pairing in `owner-desk-links.json` beside the database. Keep this
local file private. Each entry pins one checkout and exact recorded timestamp.

```json
[
  {"checkout_path":"/absolute/path/to/studio","recorded_at":"2026-12-01T09:00:00Z",
   "board_id":"demo-board","item_id":"clip-4","view_revision":"revision-7"}
]
```

A new brief invalidates its old pairing. Multiple mappings for the same brief
are ignored. Closed items, an unconfirmed owner or a changed board revision
leave the brief separate. Even an unrelated board edit may change the view
revision. Recheck before supplying a new link. An offline board can retain a
pair from the same cached revision with its last-seen warning.

Run `node --test internal/server/owner_board_rows.test.cjs` to check the
combined list in addition to the Go tests.

## Register an acceptance board

Add one entry to the LCR host's TOML config. Use a stable board ID and the
exact LCR project or worktree path. Use the same ID as the board's review
watch so LCR can attach the watch's receipts to the board. The URL must be
an HTTP root on a numeric loopback address with an explicit port.

```toml
[[owner_boards]]
id = "air-crisis-game"
title = "Air Crisis development"
project_path = "/absolute/path/to/the/air-crisis-director-worktree"
url = "http://127.0.0.1:8743/"
legacy_acceptance = true
```

Use `legacy_acceptance = true` for the Air Crisis development board, which
serves **Needs you** and **Ready for you to check** sections and saved choices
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

## Palace integration

For project navigation, the host's `GET /projects` includes an optional
`owner_boards` array with each registered board's `id`, `title`, and root
`url`. It is attached to the exact project or linked checkout in the registry.
Use these links whenever the project is shown, including when it has no
pending decisions or the board is offline. Project reads never wait for a
board to respond. The links are only included on loopback requests and follow
the visibility rules of the project list.

The Palace backend can read `GET /api/owner-boards` from the same local LCR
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

Palace links to the original card for decisions. The inventory uses read-only
requests and exposes card titles and status without saved answer text or
notes. A board can stay online with unchanged cards indefinitely.
