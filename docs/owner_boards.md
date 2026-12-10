# Owner boards in Little Control Room

The **Owner boards** link on the local LCR dashboard opens `/boards`.
Start the usual LCR TUI with its web listener enabled to use the page and
process review notifications. Detailed cards and answer controls stay on the
original acceptance boards. Each card links directly to its board.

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
The version 1 envelope includes `as_of` and `boards`. For each board, use the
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
