# One place to decide · audit and removal proposal · 27 December 2026

## 28 December · ordinary startup

**Second miss.** At 08:21 CET the existing pane ran `make tui` from
`master` at `0bceb75f`. I had documented the first miss and left the
approved code on a branch. The ordinary start had no way to select it.
The process served the previous inbox. Nothing restarted it in place.

**Correction.** Local merge `0dba2536` includes the trial at `43fa086e`
and `560067d5`, `15cdf93b`, `0bceb75f`. The usual Go entry point now
contains the trial. No launcher, second card, remote push or user step.
For the first ordinary terminal start only, `74d1b607` adds a local
recovery option to `make tui` (+189 production lines during the transition).
Raw Go invocation builds the same desk but bypasses build recovery.
The private profile in ignored `dist/tui-recovery` pins the paths and
hash of the previous build. Defer the switch during 09:30–10:30 Rome
on 29 and 30 Dec by running the previous build if started then.

**Proof.** Private tmux with isolated home, database and settings. Verified
the actual parent command and all arguments against
`go run ./cmd/lcroom tui --config … --codex-home … --opencode-home … --db …`.
Guarded make, next make and direct Go exposed controls at 0.82, 0.55 and
0.54 seconds on a small fixture. One confirmation appeared exactly once.
A saved answer with its note survived and no message was sent. Window
deferral, build failure, exit 9 and a stalled child with the database lease
all served the previous build (1.08, 1.35, 3.42 and 29.07 seconds).
Timeout signalling requires unchanged settings and matching process,
parent, arguments and lease. A settings change disables that timeout.
The guard keeps the current database for recovery, never rolls answers back.

On a separate offline 559,546,368-byte copy the merged desk started three
times (288, 285, 280 ms). All 133 records and 117 answers survived.
Zero open, zero pending deliveries, one pending confirmation visible once.
Five forgotten closed records remained outside the visible history.
On a later copy after the confirmation cleared, system Python backed up
561,229,824 bytes and checked integrity in 2.81 seconds. Copies removed.
These are private measurements, not live startup guarantees.

**Next live check.** Verify the host pid, both inbox fields and the
confirmation comparison in `result.json`. A successful comparison retires
the profile to `started.json`. If missing, inspect the lease and failure
log before taking any action. Reconcile sessions, unfinished work and
answers before downstream switches. Remove the temporary guard and backup
after verification. Preserve the push hold, temporary instructions, live
boards and Palace until parity. The seven clean days have not started.

**Missed wakes (#2037).** One alignment on 27 Dec completed under standing
permission without a continuation record. The capability now describes
the explicit wait flag. The Claude test checks one delivery across two
passes. This does not resolve other unmarked waits or authorize replay.

## Earlier audit and rehearsals

**27 Dec baseline.** The [measured removal builds](#measured-removal-trees)
shrink every repository. Compared with the estimate of about 400 fewer
production lines the trial adds 974 and the final trees remove 1,255 on net.
See [isolated verification](#isolated-verification) for the speed gate.
The [real-session rehearsal](#real-session-rehearsal) passed with synthetic
projects. Native alert clicks and physical sleep are first-day checks.

**Keep the saved owner card and retire competing places to answer.** Even perfect mailbox delivery would have missed the Final Freeway backup. An answer reached Integration in two seconds, but its destination checkout had gone. Closing a card currently proves only that someone recorded an outcome.

**Decision summary.** The slowest sampled receipt read fell from 8.34 s to 16 ms in a read-only comparison. Live code is unchanged. Of 53 confirmations, one board registration becomes unnecessary and up to eight model selections might be redundant. See measurements below.

## Removal scope for the decision

Proposed **1,235 existing lines to retire** before replacements. These two tables cover selected, non-overlapping source blocks. They exclude tests, wiring and project boards, costed separately below. Compatibility blocks stay until their stated trigger. Require a net production reduction in each repo after migration and replacements, verified with a final diff. No features removed in this revision.

### LCR · 1e6a10d4

| Disposition | Lines | Scope |
|---|---:|---|
| Remove | 841 | Three grant stores 579, Palace follow-up client 146, board fallback HTML 26–85 and owner-boards.js 91–98, 100–135, 137–140, 209–216 (116). |
| Keep and adapt | 978 | Card validation, storage and HTTP 779. Alias reader 199 for old links and upgrades. |
| Retire in stages | 1,764 | Board watch family. Retire active send and registration after migration at step 5. Keep historical reads. No new watch required for cards. |

### Palace · 07c03bf

| Disposition | Lines | Scope under ui/ |
|---|---:|---|
| Remove | 394 | reply.js 154, turns.py 53–137, lcr.py 123–146, today.js 47–59, 64–71, 167–174, server.py 818–855, 1212–1246, 1336–1348, 1497–1498, 1730–1733, stream.js 63–70, 263–264. |
| Keep and adapt | 983 | Ledger 504, ordinary chat 161, devices 110, health and personal alerts 88, sources 120. Keep personal reminders outside the decision list. |
| Undecided | 169 | boardlink.js 58 and server.py 707–817. Retain while history or rooms need these reads. |

Retire duplicate voting, Palace review replies and Stream answer shortcuts. Old links lead to the same card. Boards become records, including for stale tabs. Lose editable review checklists and issue entry there. Preserve ordinary issue reporting via chat. Lose batches of 2–4 exact prompts for 30 minutes, five broader same-scope follow-ups and two extra reviewed corrections for 24 hours. Drain existing grants. Preserve ordinary correction budgets. Roll back via isolated removal commit reverts against these revisions and saved pre-cutover board revisions. Keep compatible readers. Never rewind answers or settings.

## Smaller target and production line budget

The first target exceeded the LCR cut. In addition to the core below, allow roughly 90 lines for a media importer, 120 for free-text model matching, 85 for timed undo and 90 for a separate action queue. That would put LCR at 1,145 additions against 841 removals. Drop all four. Keep agent staging, direct owner replies and prefilled drafts, the existing confirmation dialog and host actions.

| Target item | LCR | Palace | Shared project boards |
|---|---:|---:|---:|
| Open list and history link, remove second list, reject stale writes | 120 | 30 | 40 |
| Bind briefs, reconcile prior questions, old links and upgrades | 105 | 45 | 20 |
| Resume, retry, track action evidence and blocked outcomes | 135 | 0 | 0 |
| Bind direct chat answer or prefill same card, reuse final confirmation | 105 | 15 | 0 |
| Route existing confirmations and human actions to exact session | 80 | 0 | 0 |
| Flag unmatched waits through existing classification | 35 | 0 | 0 |
| Optional name in normal settings and session context | 60 | 0 | 0 |
| Alert and TUI key, focus existing desk tab | 95 | 0 | 0 |
| Retire grants, adapt guidance and existing clients | 25 | 10 | 0 |
| Existing inline media and confirmation, no importer or undo timer | 0 | 0 | 0 |
| **Estimated additions** | **760** | **100** | **60** |
| **Identified removals** | **841** | **394** | **97** |
| **Estimated reduction** | **81** | **294** | **37** |

Estimates include replacement code and exclude tests and docs on both sides. LCR and Palace total 1,235 out, 860 in, 375 fewer. With shared board tools, 1,332 out and 920 in, 412 fewer. Count the common implementation once. The additional 97 are `Tools/acceptance/serve.py` 674–746 and `owner_inbox.js` 55–78 at tree `c20e5cea` (same code in `633863d4`). Preserve state readers and guard unrelated consumers. No watch sunset savings counted.

Calibration from the withheld prototype at `7f1aa8e3` is 289 production additions, including 106 web lines, 75 in the card handler and 48 across the two store files and TUI delivery. Those are included, never added twice. The narrowest margin is in LCR relative to its scope. Migration, authenticated chat binding and tab focus have the most uncertainty. Recount each slice against its baseline. If the estimate grows, simplify before rollout without weakening safeguards or dropping other features. Do not count unapproved or deferred watch deletions. Require a smaller final production tree in each repository.

The independent join fix `c3ed1df2` on local master is outside this decision (+16/−8 production, 61 test lines). Even including its eight net lines leaves 404 fewer across the three estimates. No special restart. The independent PA review (`lcrmsg_1798336054474_9c014e8bc6f3`) matched all 45 synthetic comparisons. Both queries used indexed lookups. The synthetic desk case went from 189,839 to 2,603 SQLite VM steps. Live page timing after restart remains unmeasured.

## Core first

First build the local list, durable answer follow-through, fast load and migration. Retire duplicated presentation and block old writes after verified parity. Add the minimum supporting changes below before the single rollout.

- **One desk for all profiles.** Local even with mobile sharing off. Urgent open questions first, history behind a link. One TUI key and desktop alerts focus the same tab and exact card. Non-votes appear only while actionable, marked “Action required”. Use existing human-request records to open the exact host confirmation, browser or session and model picker by validated project, provider and ID. Use one link per session. Omit grouped model switches. Follow verified handoffs only.
- **Media and mistakes.** The posting session stages only selected files it can already read under versioned `out/review/` names, including explicitly shared cloud files. Reuse hash checking, inline playback, zoom and size/type/path restrictions. Do not send the user hunting for files. Missing or changed media blocks approval and triggers author repair. Keep the existing final check, with no preselection. For release, store and publishing show the exact version, destination and conditions before the confirming click. No delayed undo. Preserve withdrawals and recheck before execution.
- **Chat answers.** Count an explicit reply from the authenticated user in the card’s own conversation once, bound to that exact visible revision. Preserve verbatim text and conditions. In any other chat the session links the card with a prefilled draft for one click. Use the existing local form and never put private answers in URLs. A relay cannot vote. No free-text matching service or keyword parsing. Unknown provenance or ambiguity leaves the draft unapproved. Ask only for missing detail on that card. Always require the same final click for sensitive actions. A replay cannot overwrite an answer.
- **Misses and action.** A fresh `waiting_for_user` classification after a session stops without a matching open card, pending control or human step flags the author for reconciliation. The classifier only flags omissions. It cannot supply decisions or answers. Deduplicate by turn and clear superseded flags. Require every structured decision to link a card. Preserve Git evidence. Persist full conditions and answer IDs, resume and retry across sleep or restart without a 24h expiry, reconcile uncertain delivery before retry. Flag answers with no recorded outcome. The responsible session records the result or blocker. Route misses to the responsible session or service queue. Transfer pending work before retiring destinations.
- **Built in.** For an existing session, leave out model and effort unless switching. This is already in `control/engineer_models.go` (`EngineerSendPromptModelGuidance`), consumed by the control catalog, MCP and Codex overlay, plus `director-coordination.md` 74–78. Retain the rule across providers and test ordinary sends. Update `codexapp/report_contract.go`, `agentquery/knowledge.go` and embedded `knowledge/director-coordination.md`, removing board and PA exceptions. Align `projectbrief/tool.go`, `ownerboard/review.go`, watch descriptions (`control/board_watch.go`, `agentquery/board_watches.go`), MCP (`runtimemcp/server.go`), native adapters, provider overlays, manager guidance and `tui/integration_schedule.go`, desk copy and docs `owner_boards.md`, `owner_board_click_to_wake.md`, `project_briefs.md`, `agent_control_surface.md`. Verify effective prompts across providers. Ask via card, prove before requesting tests or restart, act without reminders, report every miss. Settings → User name defaults empty. Sessions and UI use the chosen name or “user”, never Git, account or email. No personal files required. Tell Production when the temporary instructions can go.

## Order

1. One owner card decides scope **before further building**. A yes on question 1 covers only the defined cut and its later deletion. No or silence keeps existing features. The independent speed fix stands. No restart implied.
2. If approved, reconcile open revisions, conditions and withdrawals. Keep ambiguous legacy records accessible until each has a verified destination. Disable old writes only after parity. Build on a branch. Test isolated synthetic installs without personal instructions, fresh and upgraded from the current release (latest local tag `v0.8.12`) and deployed baseline. Compare IDs, content, history and answer hashes, settings, permissions and boards after repeat upgrades. Check names empty, set and cleared.
3. Prove stopped, busy, replaced and missing recipients, restart between question and vote, real sleep/wake, simultaneous answers, notes, missing media, expiry, partial visibility, accidental click and withdrawal, chat provenance, missed-card flags, stale tabs, model actions, alert focus and speed gate. Record timestamps and IDs, one open surface, one authorized effect and verified outcome without chasing. Independent reviewer then Production check evidence.
4. Only then request one restart. Production logs misses daily against source IDs, saved answers, outstanding work and direct links. **Clean use** requires seven consecutive full days after rollout with real questions and answers observed, zero missed or duplicate questions, zero answers left without action and zero user hunts for tabs, files or sessions. An action needs verified progress or completion. A documented hold needs its condition, responsible session and next check, and must resume when released. A delivery receipt alone fails. Any miss, unexplained outstanding answer, overdue check or coverage gap restarts the count after repair. No deletion on idle time alone.
5. On a clean run, remove the approved duplicate paths and grant shortcuts. Verify net reduction and history. Retire the obsolete watch writers and registration path in the first release after migration and the seven-day pass, once all legacy registrations map to cards or archives and all pending events are reconciled. Preserve read-only history and upgrade support for users skipping releases. If migration is incomplete, retain compatibility, report the exception and retry at the next release. The 1,764 lines are a family footprint, never a promised deletion.
6. Only a yes on question 2 triggers one larger-cut proposal after that clean run. If question 1 is declined the trigger stays dormant. Settle TODO 2008 before any OpenCode retirement. A separate owner decision is mandatory before removing any larger feature.

**Redesign hold.** Local `7f1aa8e3` passes 85 Go packages, three JS tests, isolated scan, doctor and PTY startup. It narrows briefs and inbox, requests Ctrl+G review and retries answers. Hidden legacy rows and rejected new Git checks block deployment. No migration, settings change or end-to-end pass. No deployment of this checkpoint. Board stopgaps predate the hold (Store `ebfe8d349b`, AC `f3813e0d7e`, Steel `eab17dadfb`). Shared saves remain possible.

### Owner card · decision-desk-scope-20261227-v1

**Should the desk be the only place that asks for your decisions?**

I recommend yes. Each question would appear once, with its pictures and videos. Palace and the old boards would link to it. LCR would resume a stopped session if needed and follow each answer until the work is done or a blocker is reported.

You’d lose voting, editable review checklists and issue forms on the old boards, plus the separate reply boxes in Palace and Stream. Three shortcuts for approving several worker requests at once would go. LCR recorded no use of them here in their first eight days.

It’s a small cut. In LCR and Palace I estimate about 1,200 old lines replaced by about 860 new ones. Including the shared boards, that’s about 400 fewer lines overall.

Open questions, saved answers, history and settings stay. You can still report issues in chat. A clear reply in the question’s own chat counts directly. Another chat opens the answer ready to confirm. Releases, store changes and posts always need one confirming click. Most Ctrl+G approvals stay. Of the 53 reviewed, one board setup approval would go and up to eight more might be avoidable.

A yes on the first question covers building this and removing the old paths after seven consecutive days with no missed questions, neglected answers or hunting. You’d be asked once more for one restart after testing. If you say no or leave it unanswered, the current features stay. There’s no deadline.

The second choice only authorizes a later proposal. Nothing larger would be removed without a separate decision.

1. Build one desk? **Yes, build one desk** (recommended) / No, keep the current features
2. Once the desk works, should LCR propose larger cuts? Candidates here are LCAgent (about 26,000 lines, last seen 19 Nov), OpenCode (last seen 6 Oct, contributor pull request awaiting review), the goal runner (no recorded runs) and demo tools (last recording 5 Oct). **Yes, propose it once the desk works** (recommended) / No, keep them

## Evidence

<details>
<summary>Desk latency and proposed busy-machine test</summary>

### 27 Dec · why opening the desk stalled

Production, 02:33–34 CET, load 18.5 on 12 cores. Of six `/api/owner-boards` reads, five took 3.7–9.7 s and one timed out at 15 s. `/boards` took 8.4 s. At 02:35, load ~28, I measured 11.47 and 10.21 s for inventory, 6.96 s for HTML, 346 ms for native cards and 8–58 ms for each direct board.

Both routes and the following `?desk=1` read wait on `Service.OwnerBoards`. Its mutex serializes callers. Each board loads receipts even on a cache hit. The join in `store/board_watches.go:listBoardWatchEventStatuses` omits the nonempty predicate on the partial operation index. SQLite scanned 7,747 messages per candidate event before the 20-row limit. This explains seconds of work. The individual timeout was not traced.

Read-only replay at 02:36 CET, one snapshot, same Go SQLite 3.51.2 driver, load 28.9–35.6. Adding `m.operation_id <> '' AND` **inside the LEFT JOIN condition** changed `SCAN m` to `SEARCH m USING INDEX idx_engineer_messages_operation`. Generated keys always start with `board-review:`. Both indexed runs, before and after the original, matched all fields and ordering of all 54 results.

| Source | Candidates → returned | Original | Indexed before / after |
|---|---:|---:|---:|
| Game | 14 → 14 | 2.298 s | 2.77 / 0.65 ms |
| Mech | 177 → 20 | 8.335 s | 13.93 / 15.59 ms |
| Store | 21 → 20 | 1.174 s | 0.51 / 0.47 ms |

**Speed gate as specified before implementation.** Serve the page and open cards without external refresh, history or receipt locks. Use the existing index for compatibility reads and coalesce background refreshes. For a synthetic run on 12 cores at sustained one-minute load ≥18.5, replay 30 cold and 30 warm synthetic opens per profile with ≥7,747 messages, ≥212 board events, concurrent inventory reads and one offline source. Log load, plans, failures and raw times. Require p95 ≤1 s for each local desk endpoint and ≤2 s to usable answer controls, zero timeouts and identical visible items. Test degraded sources separately from media readiness. See the candidate measurements below for the isolated runs.

</details>

<details>
<summary>53 operator confirmations by cause</summary>

### What drove the 53 confirmations

Count operations with `confirmation_by=operator` in the audit window, including two later failures. These are distinct from the 122 control waits. Relocating the prompt alone saves zero.

| Cause | Count | What changes |
|---|---:|---|
| Send prompt | 15 | Three new sessions, one unaddressed, two plain exact targets, nine exact sends specifying model/effort to already approved pairs. |
| Continue task | 12 | Four task IDs, five explicit model selections. Retain checks outside existing correction budgets. |
| Remove worktree | 12 | Eight internal workspaces, four linked checkouts. Keep destructive approval. |
| Stop and close worker | 3 | All requested a stop. Keep. |
| Create project and launch | 3 | Keep. |
| Designate role / schedule | 5 / 2 | Keep separate authority. |
| Register board watch | 1 | Goes away for a card-only project. |

Matching both exact project paths against `project_collaborations.approved_at` shows nine sends across eight pairs approved before send. `control/collaboration.go` excludes model selection. One was a real model switch on 27 Dec. For ordinary messages use the verified current settings without respecifying them. Up to eight more prompts could disappear if settings already matched. Historical settings are unproven. Preflight stale targets too. Never silently change a model, expand a grant or count a suppressed error as successful delivery.

</details>

<details>
<summary>Usage, size and disposition by route, including Palace</summary>

### What runs today

LCR `1e6a10d4`, 306,713 physical lines in 724 non-test Go files. Sizes below count related implementation files, overlap, and exclude web unless marked. Read-only LCR SQLite window spans 19 Dec 00:00 to 27 Dec 01:19 UTC, end excluded. “Retained” includes earlier rows. Times are December UTC unless marked. Snapshots can overwrite older states. This measures one installation, with no reliable counts of notifications seen, pages visited or unrecorded conversations.

| Route and purpose | Lines | Evidence and last use | Recommendation |
|---|---:|---|---|
| Owner cards, media, votes and notes | 779 + 590 web | 59 cards including 3 upcoming. 51 answers, 23 comments, zero separate notes. All 51 linked messages delivered within 10s, 50 closed by cutoff. Last answer 27 01:18:54, closed 01:20:34. Of four other closures, FCX visuals and P273 cite chat, one was replaced and one withdrawn. | Keep as sole decision record. Separate action evidence from receipt. |
| Board inventory and file watches waking sessions | 1,046 + 1,764 | 11 registrations, 4 active, 4 missing paths, 3 unregistered. 59 deliveries reviewed, last 26 08:49. Longest review delay 354 min on Steam news. | Merge open items by stable ID and revision. Retain compatibility and archive readers. |
| Brief needs and Git checks | 760 | 116 latest briefs, 15 needs, last 27 01:08. One card reference, four Git checks, ten others. Open count unknown. | Keep status, references and machine checks. Retire independent prompts. |
| Ctrl+G operations and continuations | 7,133 shared | 122 control waits to 27 01:13. 53 operator confirmations, last 27 01:09. Retained continuations 119 delivered, 11 suppressed, last request 24 06:11. | One desk entry per pending ID. Keep host validation and revocation. |
| Collaboration, scoped and exact-message grants | 540 + 606 including 119 exact | 530 collaboration uses to 27 01:17, 78 scoped to 27 00:11, 71 exact to 22 00:14 by control_operations.confirmation_by. | Keep separate scopes. |
| Accepted batches, serial follow-ups, reviewed correction grants | 316 / 116 / 147 | Zero uses in 6,638 retained operations, zero stored plans or current grants. Introduced 19 Dec, just eight days of exposure here. 17 ordinary change requests to 26 12:42, 843 retained task requests with correction budgets to 26 18:49. | Candidates for removal after grant drain. Keep task review and normal correction budgets. |
| Engineer prompts, callbacks, session succession | 2,205 | 1,271 created, 1,263 delivered to 27 01:18:56, 8 failures below. Return reports at first read 684 sent, 158 awaiting. Three retained successions, last 13 Dec. | Reuse mailbox. Require acknowledgement and outcome for answers. |
| One-off wakes, responsibilities, schedules | 682 / 1,019 / 743 | Retained 6 wakes delivered through 16 08:30, 5 failed. Five roles, last assigned 20 16:49. Two active schedules, 11 runs delivered to 27 00:00. | Share dispatch. Keep timer semantics and scoped ownership. |
| Waiting list, provider input and approval popups | 721 | Retained human blocks include 3 input through 20 07:32, 1 approval on 15 Dec. | Merge decision notices. Keep provider safeguards. |
| Browser intervention and runtime overlays | 754 + 6,373 browser control / 304 | 86 retained browser waits resolved through 25 11:40. No durable overlay use counter. | Keep human login and process intervention separate from votes. |
| Attention scorer and reasons | 609 | 8,897 reasons across 5,795 projects in snapshot, updated 27. | Keep explanations. Never derive decisions from scores. |

### Personal installation and Palace

Palace `07c03bf` UI Python/JS totals 9,992 lines at top level including tests, 11,908 recursively. 57 UI commits since 13 Dec. PA audit `lcrmsg_1798334396307_0afb3c002a50`, register and logs agree that both the desk link and second list were live. HTTP log discarded. Automatic polls update the ledger.

| Route | Lines | Last evidence and disposition |
|---|---:|---|
| Today, board mirrors, brief and control list, history | turns 137, today 485, boardlink 58, ledger 504, shared server 1,859 | 200 answered board IDs, 153 at initial 19 Dec import. Of 47 later, 46 show delivery or review. Latest observed 26 09:48–09:50 local clock without offset. Replace list with link. Keep receipts. |
| Review composer and chat relay | 154 + 161, LCR client 734 | 148 opens across 144 IDs, 147 retire events. Two answer/delivery pairs 21 11:52 JST via Production. Retire review composer, keep chat. |
| Tasks, Building, Night and Stream replies, undo and wake | 651 + 112 + 270 shared | One new local reply 22 05:41 JST, wake resolved 05:44, approval withdrawn 06:31. Entry point unknown. Move decisions only. Keep devices, personal tasks and undo history. |
| 30s watcher and optional follow-up feed | 88 Python + 146 Go | 6,439 watcher runs, healthy 27 02:18 CET. Native mirrors excluded from alerts. Feed complete with zero items. Last brief follow-up removed 22 05:46 JST. Keep reminders separate. |

LCR's `owner-boards.js` names Palace even without a feed. The opt-in `owner-desk-source.json`, `/api/owner-followups` and `#today` adapter serve that setup. Remove its desk dependency. Preserve scoped APIs for other clients. Board ports and roles are local configuration. The screenshot fixture mentions a local project. No user-name setting or native desktop card sender found. The in-app question overlay and Palace watcher do not establish clickable delivery.

### Larger candidates

Retained evidence, same cutoff. TUI 102,545, Codex app 32,715, service 26,835 and store 19,805 share active paths. Keep. Session records show Codex and Claude active 27 Dec. LCAgent 25,867 last seen 19 Nov (202 sessions), OpenCode 3,611 on 6 Oct (3,209). Keep both providers. Resolve open TODO 2008 (contributor OpenCode v2 PR) before revisiting OpenCode. Boss 19,170 includes Help Chat (55 user entries through 9 Dec). Separate goal runner 977 has zero runs. Demo tools 3,296 have 17 manifests through 5 Oct. Integrations 2,901 have one manage operation on 8 Sep. Keep all outside this cut. Question 2 governs a later proposal for the four named candidates. Integrations stay. Check contributor input and optional local usage evidence before recommending removal.

Keep classification (3,775 lines, 3,201 completions through 27), tasks (5,163, 1,566 completed controls through 26), TODOs (5,793, 7,660 related events through 25), recovery safeguards (3,054, no retained recovery capability evidence). Chat search (2,327) indexed 13,402 rows through 27. Searches and mobile visits (4,202 lines) unmeasured. Indexing and service uptime cannot establish use.

</details>

<details>
<summary>Documented incidents since 19 December and source references</summary>

### Incident ledger

Grouped by source date. P denotes the nine Production reports `reports/2026-12-2*.md` by day and topic. A and L denote PA `matters/assistant.md` and `log/2026-12.md`. These are documented misses and related failures. Silent omissions remain uncounted.

- **19–20** · Four direct boards but empty inventory, incomplete registration and a startup gap. 8742 had an orphan listener and temporarily lacked a watch. Mirrors retained MC-158/163, Store, Freeway and two November reminders, duplicated terrain, X and MC-164-era chat, and missed a Git summary left in chat. Isolated Meshy login repeated and its notice lingered. G1 YouTube outlived its status. Palace listener absent, composer and overview disagreed after later activity. Explicit model fields limited Ctrl+G permission reuse. 154 historical records do not prove 154 popups. A 602–680, 799–862, L 525–643.
- **21** · Two Palace outages, one spanning 20 missed polls. Process exit suspected, supervision added. Old task and brief copies kept MC-165, iPad, FF race and approved Social posts waiting. Meshy appeared under two owners. AC callback needed reconciliation. Winter Tour and FCX VFX-120 went through Production chat, the latter had no card. A 212–225, L 617–678, P21 first review and winter 186–198, 297–325.
- **22** · Palace dropped live questions twice, exact trigger unknown. California Heat lingered. FCX rough-cut assent was withdrawn. The phone check existed only as a PA card, Android review duplicated. Store build swap, MC-169 and P272 doubled. Desk showed IDs over 37 receipts. After restart r5, Social walk and quarry were missing across feeds, then six rows described three decisions. Each copy had its own lifecycle. P22 proposal 16–26, winter 298–313, L 684–705.
- **22 continued** · FCX waited for a nonexistent Store item, then old reads repeated two release votes. Combined Store and AC rows duplicated individual items. Stale MC-171/172, AC release and Social cleanup survived source changes. P273 crossed the wrong manager. The old Palace listener returned 404 until 21:25 JST. LCR never reported the combined check and Production never chased it. No completion evidence was required. P22 winter 342–377, 443–492, P27.
- **23–26** · Reboot left all four board listeners down. Three returned, MC-173 lagged MC-174. FF had archived 8744 with zero open. Two catalogues still expected a listener and its watch lost its outbox on checkout removal. The stale entries were removed on 26 Dec (PA `ad3da3a`), the inactive watch remains in attention. P23 21–35, FF `a98f5d270f`, board_watches.
- **24–25** · Steam sign-in invisible, cause unknown, reissued. A revised Play reply via Production lacked Store authority, requiring a fresh direct answer. MC-178 needed a chat relay. An old personal reminder and elapsed instructions required manual cleanup. One PA timestamp inversion leaves event order uncertain. P24 52–77, P25 28–41, L 837–855, PA register.
- **24–26** · CRT backup v1 reached a retiring session without a successor. For v2 the checkout disappeared around 00:35:50 UTC on 25 Dec. Answer 00:36:10, delivered to Integration 00:36:12, onward operation `lcrop_1798158985205_de0538a5f657` failed before enqueue. Closed unperformed. PA completed v3, Integration verified the matching bundle. See Integration report `2026-12-26-ff-crt-backup-and-daily-checks.md` 8–35.
- **26–27** · Expired Claude reminder needed manual retirement. Four FCX cards missing until Palace added native mirrors at 19:02 CET. Meshy and bridge lived in chat or briefs, MC-181 on a board. Three Ctrl+G prompts in five minutes, stopped sessions, old tabs and history still in the way. Stopgap cards posted. First PA dispatch refused on an older model, reissued successfully. P26 22, 85–87, P27 and PA audit.
- **Mailbox cross-check** · Eight failed rows by UTC creation date. Two invalid PA session IDs on 20, missing FCX phone target on 21, replaced PA on 22 and 27, FF Steam timed out after 24h on 22–23, two Social callbacks already reviewed on 22. Those two were safe suppression. The Steam retry on 24 and CRT on 25 failed before enqueue. Overlaps the incidents above.
- **22 Dec media** · Partial terminal paths left the user searching Finder for pictures and videos. `ownerboard/review.go:170–171` accepts only files manually staged under `out/review/`. P22 proposal item 9.
- **26 Dec actions** · Five manual model switches existed only as a chat list. No direct route to FCX, Business, Resource, Integration or PA settings. Production also repeated the flight-deck question after Social had recorded the conditional answer in chat (`b8e0932`). P26 49–50, 73–84.

</details>

## Candidate verification notes · 27 December

Both scope choices were approved without notes or comment on
`card_56WRGACWVUDAG2VW6GRKIVUK4Q`. This covers the isolated build and a later
proposal only. Keep the rollout on hold. The restart needs a separate decision
after synthetic evidence and independent review. Deletion remains subject to
seven consecutive clean days.

**FCX worker, 26 December.** Compare human block 346, control
lcrop_1798311068966_92ceda5d17ba and task agt_20261226T184954_c7ab526090.
The alignment was proposed at 19:51:09 CET and completed at 19:56:34 via
a scoped permission. The block resolved. The host restart came hours later.
The report of a still-pending approval was inaccurate. The task remained
active with phase working despite an observed exit. The control record alone
cannot establish who saw the prompt or whether the worker resumed. The
previous desk filtered by project path and missed internal worker folders.

Test these separately. Reopen SQLite with an unresolved worker confirmation,
reclaim its original operation, check visibility once and ensure the desk
cannot approve it. Start that operation, verify the row disappears and show
the exited turn as waiting. Keep the underlying task and permissions intact.

**Two notices for one human request.** A browser handoff and a worker turn-end
notice both carried the same request on 27 December. Group by host request
identity. A human-only action remains with the original profile. Neither a
relay nor a second notification grants permission.

### Isolated verification

Candidate `d78a8b7b`. The 03:06 and 03:53 CET notifications each arrived twice, once from the
human handoff and once from its turn ending. An unrelated worker result
also arrived in the review thread. Each handoff was relayed once. The
duplicated callback path remains a risk.

**Busy host.** The Mac reported 12 logical cores. Every sampled one-minute
load exceeded the 18.5 threshold. Each profile used 7,747 synthetic mailbox
messages, 212 events, one unavailable loopback board and simultaneous
inventory reads. Every inventory check returned 20 receipts. All timings
below are nearest-rank p95 in milliseconds, 30 samples per column. HTTP
pairs use a new connection then reuse. The last pair measures a distinct
browser document then a refresh with enabled radio and submit controls.
The browser reused its profile and process. No real decisions were tested.

| Profile and time CET | One-minute load before and after browser loop | HTML | Inbox | Usable controls |
|---|---|---|---|---|
| Fresh 04:09 | 43.45 → 38.68 | 1.67 / 3.92 | 11.22 / 8.19 | 41 / 13 |
| Release v0.8.12 04:11 | 35.99 → 35.11 | 2.22 / 4.08 | 6.46 / 19.27 | 53 / 45 |
| Pre-change 1e6a10d4 04:12 | 27.06 → 28.33 | 1.53 / 0.82 | 5.76 / 10.06 | 35 / 13 |

[Raw HTTP timings](decision_desk_timings.csv) contain 360 measurements.
No endpoint timeout or ID mismatch. Start and end loads for the complete
fixture runs were 51.81 → 37.66, 35.46 → 37.21 and 37.21 → 27.76.
The browser test opened unique document URLs in a disposable tab, checked
the document changed, waited for the selected form and verified refresh
success. Earlier hash-only measurements and a frame blocked by the site's
security policy are excluded. Both upgrades preserved the saved board
observation, mobile and privacy settings, then set and cleared the name.
The baseline also preserved the prior native card, note and answer byte for
byte. Its unresolved answer correctly prevented automatic brief migration.
The first test expected two cards too early. The corrected test checks
preservation first, then records a synthetic outcome and verifies one
migration on repeat opens. The browser saved No with the comment Defer
on both upgraded profiles. The fresh fixture saved Share without publishing.

Reproduce endpoint checks at the candidate commit with
`LCR_DESK_LOAD=1 go test -count=1 -v -run '^TestDeskLocalProfile$' ./internal/server`
and `LCR_DESK_LOAD=1 bash scripts/test-decision-upgrade.sh REV` for each
revision above. Add `LCR_SYNTHETIC_DESK=1` for the temporary interactive
fixture. The upgrade harness uses the committed tree.

**Visibility and alerts.** The server tests cover the original operation
after reopening the database, ignored names and paths, forgotten workspaces,
private task descendants, nested workers in reverse order, cycles and
missing origins. Hidden confirmations have one aggregate count with no
name, path, operation ID or open authority. The service already runs
`StartHumanBlockNotices` in serve and TUI. It sends once per recorded
recipient through task ownership and dispatch links, respecting a stopped
caller. No recipient is invented for an unbound worker. TestHumanBlockDirectorChain
checks two passes and one message per caller. The restart test checks one
message to the original director after three hidden-workspace passes. This does not prove a retired
destination can receive it.

Node exercised a 700 ms acknowledgment under the three-second deadline,
a silent tab, rejection, failed fetch, missing card, late response, another
ready tab, and an unsent draft while a new decision and a host action arrived.
Only a rendered target acknowledges. A failed or late client leaves a
fallback. With no desk tab the TUI displays its count and existing host
requests. Browser delivery requires an open tab and permission.

Ten runs of TestDeskConcurrentAnswers raced two conflicting HTTP answers
to one question. Each race returned one success and one conflict, with the
winning comment intact and exactly one queued pointer to its director.
The restart and hidden-worker notice test also passed ten consecutive runs.

**Delivery limits.** TestDeskActionThroughMailbox checks exact idle resume,
busy deferral, handoff, restart, duplicate/conflicting answers, note content,
a simulated 72-hour time jump, the TUI count and a local outcome marker.
TestDeskUncertainHandoff checks interrupted and late-requeued answers.
The mailbox and database are real. The provider is a test double and the
harness writes the marker. A brief-time check of unclosed work cannot prove
execution when a director never reports back. At this stage real provider action, physical
sleep, a native notification click and joint migration were still open. No restart request.

### Measured removal trees

Hold all three. No live deletion or restart. The approved estimate was about
400 fewer production lines overall. The trial adds 974 lines and the removal
builds subtract 1,255 against the same baselines. All three shrink. The two
columns are alternative snapshots, so never add their net figures together.

| Repository | Baseline | Trial | Added / removed | Trial net | Removal | Added / removed | Final net |
|---|---|---|---:|---:|---|---:|---:|
| LCR | c3ed1df2 | 43fa086e | 1,107 / 557 | +550 | 0efbf902 | 1,169 / 1,643 | −474 |
| Palace | 8aa2b3b | 7fd51c6 | 304 / 70 | +234 | b9a872b | 295 / 712 | −417 |
| Shared boards | 38a1509bbc | d97d1ad577 | 203 / 13 | +190 | e9cfd0a978 | 211 / 575 | −364 |
| Total | | | 1,614 / 640 | +974 | | 1,675 / 2,930 | −1,255 |

Use Git numstat between the named revisions. Exclude tests, docs, Markdown
and the synthetic upgrade script. Count only Tools/acceptance for shared
boards. Including all tests and documentation at these hashes gives +3,122
during trial and −694 after retirement. Recount after any changes.

- LCR removes accepted batches, serial grants, reviewed correction grants and
  the optional follow-up reader. Retain the schema, settings, receipts, ordinary
  confirmation and bounded supervision. Drain grants before switching.
- Palace removes local answers and undo, the director review composer, native
  mirrors and duplicate lists. No launch flag restores writes. Missing parity
  gives a warning and a generic link. Preserve chat, tasks, device rules and history.
- Shared tools drop editing, issue forms and voting. Every queue using this
  server becomes read-only, even without a flag. Inventory all consumers first.
  Require matching revisions and open card IDs, including conditions,
  withdrawals and superseded items. No live parity is attested here.

The separate removal branches are removal/one-desk-20261227,
removal/palace-one-desk-20261227 and local/acceptance-record-only-cut.
Recover the prior serving code at the trial hashes with its verified settings.
Reconcile outstanding writes before switching. Never roll back saved data.

#### Checks on the removal builds

The first removal tree a4e7fee9 passed make test with Go vet and 85 packages, five Node tests,
the synthetic upgrade from 58fb9c23, scan, doctor and a PTY TUI launch
and exit on an empty profile. The store suite separately checked
interrupted permissions during upgrade.
Palace passed 89 Python tests under Asia/Tokyo and five Node tests. The
remaining suite exercises read-only imported records and refusal of old writes.
Tests requiring the deleted voting paths are retired with them. The original
tests remain at the trial hash. A missing controls field initially broke
Palace alerts and was corrected before the final run. All 32 Python tests
passed from a clean Git archive of the shared tools on synthetic loopback
servers. One HTTP 409 response produced a resource warning.

#### Initial independent review of 58fb9c23

Air Crisis store director, Claude Opus 5.6, session
748cb8f6-ef16-4676-8275-b572b9969c9d. Dispatched 04:19 CET and evidence
written at 04:32 CET. The reviewer used the clean LCR trial 58fb9c23 with
a Go test overlay and a Node page driver. Read the output of the probes,
since observing a failure can itself pass an observation test.

- Actual MCP post, get and close, served desk JS, HTTP vote, SQLite,
  mailbox, cold resume and submission checks. A fake provider made the
  synthetic effect and recorded the outcome. DOM, notification, handoff,
  retry clock and restart were simulated. No live provider, OS click,
  physical sleep, process kill or joint migration was tested.
- TestReviewE2E passed eight cases with one marker each. The two notes
  had no effect. Stopped, restart before delivery, two busy timings, handoff
  before delivery and crashes after claim, effect or close all ran. The
  crash after effect relied on the provider obeying the no-replay warning.
  A stale opposite vote returned 409, an identical retry 200, foreign origin
  403. A delayed 700 ms tab responded without another tab opening.
- **Blocker.** Handoff after claim or during cold open delivered to the
  predecessor. It could no longer read the card. Both runs had zero effects
  even after restart. Only the missing-result flag reached the successor.
  The last submission check validates card state but misses the new owner.
- **Blocker.** With a draft and alerts off, four ticks yielded zero reads.
  With alerts on, new items notified but stayed off the page. Erasing text
  kept the leave warning. Sending a note cleared a selected choice.
- An error after provider acceptance retried without the uncertainty flag.
  An already closed result could show failed notification delivery.
  These findings prompted the rechecks below. Do not equate any
  receipt with action or start the seven-day count from a synthetic run.

#### Recheck after the independent findings

The first pair at 58fb9c23 and a4e7fee9 measured +987 and −1,242 across
all three repositories. The six-file correction in b45637ad and c8db0824
removed another three production lines. The counts above include it.
The two trees have the same provider admission, mailbox, page and tests
for the handoff windows. No grouped session actions or effect detector.

The admission check matches the current attempt, target and open answer.
A handoff during delivery or an uncertain failure keeps the same answer ID
for reconciliation. The page checks for new rows around the active form,
including without notifications. Sending a note keeps the selected choice.
Closed history distinguishes an outcome from an incomplete notification.

The same reviewer reran b45637ad. The initial eight cases and four late
handoffs passed once the predecessor session had exited. An unrelated live
session still blocks delivery until it is safe to resume the recipient.
After a receipt, a missing result is flagged. It never authorizes replay.

The next pair 0233b6ff and 89145099 removed two more lines. Independent
recheck of 0233b6ff passed the eight cases, six additional probes and four
late handoffs. Closing a question removed its draft and dialog without a
POST. A new comment invalidated the previous confirmation. Fresh review
sent notes_seen 1. In two managed browser tabs on a disposable project,
the original choice and comment survived the second tab's note. Resolving
a second draft in another tab removed the dialog and showed the warning.
The fixture received Harbour with the original comment on fresh confirmation.

The reviewer found that the warning could vanish at the next poll or be
skipped entirely by a full refresh. At 84b4828e and 11ec9eb1 the same
warning persists until dismissed. The page now checks drafts against the
visible inbox on both refresh paths. No net change in production lines.
The 31 Node checks include the reviewer's external probes against the trial.
Their output showed the warning after a second poll, Refresh, opening the
inbox, an alert for another card and saving a second card.

#### Independent synthetic evidence before the first-run correction

The store director independently ran trial 84b4828e in 67 seconds, finishing
at 04:59 CET. The reviewer reported no blocker in this harness. Each of the
eight main cases recorded one effect. Six additional probes, four late
handoffs, stale submissions, history and both mailbox tests passed. All
47 Node checks passed, including 16 focused on persistence, dismissal and
live drafts. Both trees serve identical owner-boards.js. The test scripts,
RESULTS-84b4828e.md and logs-84b4828e are in the reviewer's isolated
`/private/tmp/lcr-review-e2e-20261227` directory.

In History a withdrawn draft keeps its leave prompt until the user returns
to Open. It then warns once and clears. No answer is sent. The reviewer
used a simulated provider, notification clients, DOM, crash, retry time and
handoff. The separate browser check above covered the previous page build.
Real provider action, live handoff, sleep and wake, process termination,
enabling and clicking native alerts and joint migration were outside this run.

Removal 11ec9eb1 passed make test including vet and 85 Go packages,
five repository Node tests, scan, doctor and PTY launch and exit on a
disposable empty profile. Fresh and both synthetic upgrades passed. In
each run 30 new and 30 reused requests per route competed with a concurrent
inventory read. The 12-core machine exceeded the 18.5 load threshold at
each sample. HTTP p95 in milliseconds, new connection then reused.

| Profile 04:58–05:00 CET | One-minute load before and after | HTML | Inbox |
|---|---|---|---|
| Fresh | 34.41 → 33.74 | 2.68 / 18.81 | 2.91 / 45.79 |
| Trial 84b4828e | 33.74 → 39.77 | 3.44 / 5.49 | 5.14 / 5.70 |
| Release v0.8.12 | 39.77 → 47.35 | 20.90 / 67.48 | 103.08 / 42.95 |

These are synthetic endpoint timings. The seven-day trial has not started.
Keep the temporary instructions in place. No live cutover or restart.

### Real-session rehearsal

27 December 2026, 05:06–05:16 CET. The first run exposed a fresh-install
defect in 84b4828e. Only existing Codex home entries were linked into
the temporary launch directory. With no sessions directory, the first
transcript stayed there. The answer remained queued with an exact-resume
error. Trial faf25ba1 and removal f05c3c96 now create the persistent
sessions directory first. TestFirstCodexSessionSurvivesFreshOverlay
discards the first overlay and opens the transcript through a second one
with skill overrides on and off. This prevents a new stranded transcript.
It does not recover an already missing file. The trial passed make test
including vet and 85 packages, plus isolated make scan and make doctor.
The focused overlay tests also passed on f05c3c96.

A second run delivered the message but the driver registered the identity
only on idle. The card read failed. The final driver calls the service's
RecordEmbeddedSessionIdentity on the first identified snapshot. No provider
or card read was mocked. A test overlay drove the TUI handlers and selected
the model. It did not time an unattended production restart.

| Step | Evidence on a new profile |
|---|---|
| Stop | GPT-6.3 Astra thread 01a2b5b2-62ad-72f3-b2b1-8a5937fb7711 stopped after the host posted card_FWCGCU7NTLITIUIGETQ4VFGSFN on its binding. |
| Kill | The isolated trial serve process on 127.0.0.1 port 51212 returned saved for Write and a random comment. SIGKILL terminated that child only. SQLite showed the exact comment, queued, zero attempts, no marker. |
| Resume | A fresh host driver polled the same SQLite mailbox, claimed the message and resumed that exact Codex thread. One delivery attempt. first.txt matched the 20 comment bytes, with a recorded outcome 28 seconds after the answer. |
| Handoff | The host posted card_RAWTKQ2UEFBR27ALZNT5QMFFVQ before entering /handoff through updateCodexMode. The model selection started Claude Opus 5.6 session 0dac532b-5c07-406b-8be6-809d8727cd03. A new Write answer with a different random comment went to Claude once. second.txt matched all 25 bytes. The outcome was recorded after 26 seconds. |

Both actions were local file writes. Both providers read their own cards
and recorded outcomes. The [two delivery records](decision_desk_rehearsal.csv) compare the files
with the stored answer comments and include the UTC timestamps. Separate feedback without a vote was covered by the earlier
synthetic suite. The providers used their existing sign-ins, a new project
and a private LCR profile. No real decision, permission or production
listener was changed.

#### Queue inventory and joint rehearsal

The three active processes matched the three registered boards. The tracked
queue search covered all 11 local worktrees of the shared repository, plus
launch documentation and the generated board location. Recheck processes,
untracked queues and configured paths at switch time.

| Queue path | Scope at rehearsal |
|---|---|
| docs/air-crisis-launch/store-board.toml | Store 8742, running |
| Apps/TheFractalA/acceptance.toml | Game 8743, running. An older reference names 8741 for this same queue. |
| docs/mech-combat/board/mech-board.toml | Steel Crisis 8745, running |
| Apps/TheRun/acceptance.toml | Dormant. Its older instructions also name 8742. Do not start it over Store. |
| _artifacts/ff-menus-board/board.toml | Final Freeway 8744, retired. Do not require a listener. |
| Tools/acceptance/examples/director-board.toml | Example only |
| docs/air-crisis-launch/history/2026-11-10/board-before.toml | Historical snapshot only |

Trial faf25ba1, Palace 7fd51c6 and shared boards d97d1ad577 ran together
on disposable loopback ports. Five deliberately open fixture rows exercised
all five operational or historical queue roles. They do not describe the
current contents of those queues. Revision-bound links covered all five.
The check rejected a missing destination for each. Palace checked its
receipt and seven aliases, including one local question and one chat alias
for existing cards. The first rehearsal stubbed unrelated feeds. A second used the full
inventory readers. After correcting the fixture receipt filename and missing
director rhythm, Palace connected to LCR on port 52517 and refreshed five
board sources. LCR saw all five online with zero remaining local asks.
Palace showed no board asks and all aliases still resolved after refresh.
Redirects were checked for
the configured destination and compared by exact fragment to the synthetic
inbox without following links to the live port.

Five distinct inbox cards matched five destinations exactly once. No open
vote remained on any record page. Thirty old board writes and three Palace
writes returned 409. Prior answer files were unchanged. This demonstrates
fixture parity only. Freeze writers and reconcile actual revisions, open
IDs, notes, approvals, holds, withdrawals and receipts with their directors
before switching. A mismatch keeps the prior serving mode.

#### Rollback rehearsal

Copy the latest database with SQLite backup and retain the matching config,
link files and source receipts. Check integrity. Stop the new writer before
opening the latest state with the prior binary. Do not restore an older
database over newer decisions. Restore old serving flags only after checking
each question has one writer. Verify card IDs, choices, conditions, receipts
and settings against the copy before reopening input. Check outstanding
deliveries separately to avoid replay.

Using a backup of the seven-card trial profile, c3ed1df2 returned all
seven card objects unchanged, including both provider outcomes and five
open cards. It saved a third answer with a comment on the copy. A second
old-version start and a return to the trial both read all seven objects
unchanged from that point. All four starts preserved config bytes. From
process launch through HTML and card retrieval these took 500 ms (trial),
5,241 ms (first old start), 235 ms (second old start) and 252 ms (trial).
These are small-profile serve timings only. They exclude shutdown, recovery
of other sessions and reconciling live boards. No live downtime estimate.

An additional settings-copy test changed privacy in the old editor.
It kept the board and mobile settings but dropped the new user_name field.
Keep the trial config separately. If settings change during fallback,
restore just that field from the saved copy when returning to the trial.
The trial parser verified the restored name together with the intervening
privacy change. Never guess a name or overwrite newer settings.

### Restart rehearsal on 27 December

**Still held.** No approval request, live switch, push or release. The
private kit is outside the product, under ignored `dist/desk-restart-20261227`.
It holds three prebuilt executables and local operator scripts, separate
from the product counts above. No profile,
credentials, live roster or armed receipt is retained there. Keep it until
the decision and recovery window, then retire it. Check the manifest again
before use. The actual running binary predates the master used in the earlier
rollback experiment.

| File | Version | SHA-256 |
|---|---|---|
| previous | Copy of the running executable | `66bace5061979b0adb305bca7f8791aa0623c572c5d17e28a65254fb4cdfe38a` |
| trial | 43fa086e with an operator-only offline entry point | `fb68bff88d70931d59fbbd5d342d63606b8eade81192e115a00862da3ec6d316` |
| rescue | c3ed1df2 | `fd701d2fc06497aa651f5132835db881afd33e9d116e39e3c9cc1f9fafdf792d` |

#### What the copy revealed

The initial check found a fifth question outside four open cards. A legacy
push question had a Git check and a 141-character goal. Both the importer
and the compatibility display skipped it, and the goal exceeded the card
title limit. The trial and removal builds now migrate an eligible, verified
open question with an unchanged Git baseline, keep the full long goal in
the detail, and preserve the original check and author. The link lives
outside the original text. Unverified or changed checks stay visible for
reconciliation. Verify current refs and conditions before any action. No
push or answer was made. A timeout is a reason to block cutover until the
author reconciles the item. On a first offline retry the empty home lacked
the usual global Git exclusions and an ignored editor file changed the
baseline. Supplying only that read-only exclusion file restored parity.

At about 05:46 CET, SQLite online backup of 557,469,696 bytes took 4.356 s.
Copied the configuration and desk aliases, with a fresh private home.
The macOS sandbox denied networking, writes outside the copy and program
launches except the executable and read-only Git. Tested the isolation with
an empty profile first. The trial's offline entry point used the actual
config parser, store upgrade, synchronous desk migration, HTTP handlers
and embedded assets. It skipped service initialization, cleanup, providers,
workers, delivery, schedules, wakes, socket listeners and external feeds.
That kept every real answer and outgoing message inert. The API responses
were compared by ID and multiplicity. Temporary homes and copies were deleted.

| Run | Schema and config | Migration | HTML | Inbox | Through assets and inbox | Whole process including reconciliation |
|---|---:|---:|---:|---:|---:|---:|
| First | 254 ms | 900 ms | 57 µs | 95 ms | 1.252 s | 2.189 s |
| Second | 287 ms | 727 ms | 99 µs | 105 ms | 1.122 s | 1.970 s |
| Third | 823 ms | 972 ms | 106 µs | 236 ms | 2.036 s | 3.230 s |

All three runs returned the same four open IDs once each. Three questions
were already cards in this later snapshot. One additional card represented
the Git question. Both visible briefs mapped to their correct cards. All
73 original rows including saved answers were unchanged. The all-cards
response returned 69 visible IDs. Five closed cards of forgotten projects
remained in storage, excluded under the existing visibility rules.
There were zero pending confirmations, zero outstanding human blocks and
zero undelivered answers. Positive cases rely on separate synthetic evidence.
Mailbox, operations, human blocks, schedules, runs, tasks and settings were
unchanged. Cached board observations are not proof of live external parity.
These are server timings. Browser paint, external reconciliation and a full
online startup with live providers remain unmeasured.

#### Launcher and recovery

Separate PTYs with empty homes and random loopback ports ran the real TUI.
The command checked the old process and lease, stopped only that process,
waited for lease release, took a backup and checked the new lease, config
path, health, desk and inbox before reporting ready. Trials used synthetic
data exclusively. The first prototype encountered a read-only WAL backup
failure and fell back safely. The final launcher opens the existing stopped
database in query-only mode on a write-capable connection for SQLite sidecar
handling and checks the backup. It never restores an old snapshot over
new answers.

| Test | Measured time from command | Result |
|---|---:|---|
| Normal switch | 9.09 s | Trial ready, roster saved |
| Failure at entry | 8.47 s | Exact previous version ready automatically |
| Stall past 25 s | 32.83 s | Stalled child stopped, previous version ready automatically |
| Separate Restore command with LCR down | 7.19 s | Previous version read a synthetic answer, note and result added after backup |

Use a one-minute pause as planning headroom. There is no guarantee for a
specific live host or provider resume time. The launcher refuses a second
instance. If a lease will not release or both recovery executables fail,
hold the switch and preserve the current files. A progress log remains
available independently of LCR. Keep the trial config separately across
older settings saves as described above.

#### Validation of the fix

Trial scan and doctor used a disposable config and database. The first
full run reached its ten-minute package limit in service worktree tests.
The final trial passed vet and 85 packages with a 20-minute test limit,
two build workers and the direct Xcode Git executable. The service tests
took 595.951 s. Both branches passed focused desk, store and brief coverage
plus five JavaScript tests each. During high load the removal build initially
timed out checking Git, then passed its brief package with direct Git.
Do not treat an unverified Git state as a decision. A fresh copy rehearsal
and any external parity check must still match immediately before cutover.

#### Same-pane rehearsal, 06:07–06:19 CET

The earlier PTY exercised process recovery but missed the real terminal
layout. The replacement launcher stays outside the TUI and starts the child
through the original interactive shell. It checks the runtime lease and
executable, checkout, process ancestry, foreground group, tmux server, pane,
shell PID, TTY, mode and exact empty prompt. A changed identity or prompt
stops command entry. The live mapping was inspected read-only. Its two
saved `make tui` prompts matched. No keys went to that pane.

A private tmux server, cloned repository on master, empty home, synthetic
database and random loopback port followed zsh → make → bash → go run →
LCR. Every switch retained server 68583, pane %0, zsh 68587 and ttys013.
The first normal switch reached the exact card link 3.68 s after requesting
quit. The repeat using Desktop symlinks reached it in 2.54 s. User response
time is excluded. These timings supplement the offline copy measurements.

| Exercise | Result |
|---|---|
| Quit through the TUI and run ordinary `make tui` | Same shell and pane. Rebuilt from the trial tree, returned inbox controls and compatibility. |
| Old launcher receipt after another start | Rejected before quit. Kept the replacement process running. |
| Failure at entry | Automatic fallback in 2.50 s. Source stayed on the prior tree. |
| No startup within 25 s | Automatic fallback in 27.70 s. No update to master. |
| Restore after stopping the host | 2.89 and 2.21 s. Reverted only the trial merge on the disposable branch. Normal `make tui` again served the old API. Latest answers and outcomes survived. |
| Guard refusal | Expired clearance left test PID 99443 intact. Injected active turn, worker and current operation each blocked. Reviewed historical rows alone passed. |

The installation order closes the gap before the double-click. Keep the
existing master and running binary until the user acts. Only after owner
authorization, healthy trial startup, matching lease, visible unanswered
check card, clean checkout and exact baseline, merge the pinned trial
locally with a single merge commit. Verify the resulting tree equals
`43fa086e` (`6a7ae0fe43aac80ade82165f03c0e842dba73a70`).
An unplanned earlier restart invalidates the process receipt. After the
merge, ordinary startup builds the trial. Any change during commit stops
further rollout for reconciliation. Restore uses the previous binary and
reverts the recorded merge only on its own clean tip. Never reset later
work. No merge, revert or source update was made on live master.

The test launcher recorded the exact URL instead of invoking macOS Open.
Managed Playwright followed that URL on the private port. No external
browser launch, OS permission or live answer was exercised. After 35 s
without an answer the launcher still waited and the TUI showed
`alt+d · Decisions (1)`. The form displayed Enable alerts. Each choice
went through Review answer and Confirm response. No confirmation was
bypassed. The test seeded only the disposable card and its author binding.
The real stopped GPT-6.3 Astra thread
`01a2b5e5-9b6c-7253-b28b-75f61bbaa5e2` received both answers.

| Synthetic card | Saved / delivered / closed, CET | Evidence |
|---|---|---|
| card_LABPANEDEMONSTRATION | 06:12:03 / 06:12:04 / 06:12:31 | Start the checks. One attempt. Wrote the exact 21-byte comment to checks.txt once and recorded the outcome. |
| card_LABPANEFAILURE | 06:17:19 / 06:17:21 / 06:17:36 | Something looks wrong. One attempt. Recorded hold. File contents and modification time unchanged. |

The 40 incomplete turns in the earlier sample were a changing count, not
40 running jobs. At 06:15 the read-only check found 37. Of those, 36 predated
the 01:31:15 host start and matched no attached session or running worker.
The remaining one matched this busy director. All seven tracked workers
had exited activity. Operation `lcrop_1791438363368_398712359fa6` last
changed on 8 October. No linked launch receipt, task or mailbox row was
found. Retain the rows for investigation. Exclude only the reviewed old
operation and detached pre-boot evidence from the running-work test.
No history was marked successful or erased. Any new running operation,
busy turn or uncertain current worker stops the switch.

The test instance and copy were removed. The unarmed operator launcher
has SHA-256 `8203d11c146fa4823853687c15eb1bd5d80b0b7bb326ca72f799d48ef25b9c46`.
The private kit now has 530 temporary lines outside the production counts.

#### Delayed clicks and the real shell, 06:29–06:37 CET

The private launcher at `dist/desk-restart-20261227/launch.py` now has
SHA-256 `af08097506ec2c953c429a61eb5d384cb34f433b0e69c89ca3685299381e24b4`.
The unarmed kit totals 574 temporary lines and 181 MiB including the three
binaries. No change to production counts. No live shortcuts or receipts.

- A synthetic receipt dated two hours past its former expiry passed. So
  did a receipt without a deadline. The 12-second token is created during
  transfer between processes, after the click. It cannot expire while
  the user is reading. Checkout, host, settings, approval receipt, exact
  check-in and session binding still have to match.
- Added and answered an unrelated card in the disposable database. Both
  passed. Injected census cases passed for a finished or removed worker,
  a cleared old operation, an advanced schedule and a future message.
  Delivery, due mail, active work, imminent schedules, unreviewed old
  operations and unresolved turns blocked. A simulated busy session printed
  its project and phase and the next check automatically continued into
  a real local switch. The file for reconciliation uses the current roster.
  The launcher checks every ten seconds during transient waits. External
  work still needs a separate freeze. Twenty simulated Italy time boundaries
  passed around the two post windows, 09:30 through 10:29 on 29 and 30 Dec.
- Private tmux server 74635, pane %0, shell 74636, ttys013. Used a relocated
  zsh profile with the original Git prompt, autosuggestions, highlighting
  and vi bindings, omitting secrets and SSH setup. Added changing time and
  exit status. Check foreground ownership, prompt terminator and cursor
  position without saving a prompt string. An initial SIGKILL left the
  terminal on the alternate screen even after zsh returned. The launcher
  now resets the screen inside the verified terminal. Restore after a
  killed `make tui` child succeeded with exit status 2 in the prompt.
- First trial merge and rollback used the real candidate in a clone.
  Replaying the same merge after a revert correctly failed the ancestry
  check. For repeats, applied the identical trial tree on the reverted
  base in the clone. The final quit-to-check-link interval was 9.28 s
  (one-minute load sampled at 52.86). Normal quit and Restore took 4.56 s
  for the Restore command. Trees matched 43fa086e then c3ed1df2, with
  all four synthetic answers retained. Restore after SIGKILL took 6.37 s.
  Both used the same pane. With an unfinished line, no command was sent
  there. The previous binary started in a separate LCR Recovery window
  of the same session in 14.24 s, leaving the typed text untouched.
  The only launcher substitution captured the emitted URL instead of
  invoking macOS Open. Answer rows here were fixtures. See the earlier
  real-session run for delivery evidence. No live answer or OS click.
- If the live trial is reverted, do not reuse the original merge target.
  Prepare and test a fresh application of the change before any new request.

**Hold on the question.** The current desk moves an answer to History.
`internal/store/owner_cards.go` rejects changing a posted key and permits
one fixed outcome. Comments belong to the user. Later briefs cannot
attach to that answer (`internal/server/owner_desk_links.go`). A director
cannot keep replacing a live wait reason on the same answered card.
Linked upcoming entries would put extra rows on the desk. Do not write
to live card tables or manufacture user comments. Report this to Production
before posting. Proposed alternative for review is to show preparation
delays by Mac notice, use the one outcome for launcher availability and
show current blockers in the launcher with automatic retries. The user
would still be free to leave the existing LCR running.

#### Final guard rehearsal, 06:41–06:46 CET

Production accepted the notice and launcher approach in
`lcrmsg_1798349994221_38b325e1efff`. Local launcher SHA-256
`a6a2573b2a1d3019f7cbd1a5cbad535ff8da6ec435d8435c3827ef5bf1f39971`.
The unarmed kit contains 692 temporary source lines and a check-in template.
No change to the trial or removal trees. No live notification, shortcut,
answer, restart or grant was used for these tests.

- The private PTY waited 60 real seconds, ignored buffered Return and stayed
  stopped for another two seconds. A new Return triggered a second validation.
  Clock tests also covered the short path, busy work after Return, and another
  recheck. The notice compiled with osacompile. Its text was captured in the
  test. macOS presentation depends on the system notification settings.
- Simulated running FCX, Fractal Strike and Air Crisis tasks each produced a
  named wait notice and neither shortcut. Idle produced both in a disposable
  Desktop. The coordinator exemption applies only to reporting during
  preparation. The actual click checks everyone. Never stop work for this.
- An early synthetic answer blocked the check. Rearming before review and
  closure was refused. After closure and a new card on the same project,
  provider and session, the waiting launcher followed the new ID. The lab
  used local fixture inserts for the cards and the real trial inbox for
  visibility. No extra permission or restart click.
- The previous and trial binaries ran on the same isolated profile. Initial
  malformed test operations failed validation and were reported missing.
  A valid operation survived by exact ID. A synthetic request without a
  previous human block was initially absent from the desk. With its matching
  pre-existing block, two rehearsals showed one Ctrl+G row. After 2.5 seconds
  the final run confirmed the relay had reclaimed it, still unapproved,
  with zero messages. The desk omits operation IDs, so join by the persisted
  block ID. Retry for up to 12 seconds during recovery. Missing, duplicated
  or unverifiable entries hold the checkout switch. Explicitly reconcile
  newly added entries too. Do not retry the underlying operation.
- Removed the 27 MiB lab after checking all four private servers and leases.

#### Sequence after authorization only

1. Production has cleared posting the question. A positive
   vote requires reading the whole saved response with notes and checking
   current permissions. Preserve temporary guidance. No answer or a decline
   leaves everything unchanged.
2. On approval, immediately check the live roster and name any long jobs
   in a Mac notice. When preparing the switch post the private template
   `after-restart.json` through owner_card on the exact executing session.
   Its title begins “After the restart:” and its first line says to wait.
   For an early answer, read every choice, comment and note. Preserve holds.
   Close with the outcome, post the next version once and use `rearm(new_id)`
   for an existing receipt or the new ID for initial staging. No user retry.
   A changed target or explicit stop requires separate reconciliation.
   No scheduled wake or separate grant. The launcher will open that card
   only on success. Leave it visible until answered. Read every note and
   the complete response. Something looks wrong holds all switches.
3. Reconcile all five queue definitions above, the Palace receipt, conditions,
   withdrawals, notes, open IDs and pending operations with their executors.
   Freeze competing writes at the switch. No competing build, upload, store
   operation, busy turn, pending mail or imminent scheduled work. Review
   parallel and private sessions separately from the dashboard. Resolve
   ambiguous activity and preserve intentional stops. A 05:48:25 CET dry
   check saw nine dashboard sessions (four running), seven workers (three
   active and four waiting, all seven with exited activity), 40 historical
   incomplete-turn records and one running operation dating from October.
   The busy guard refused the switch. This sample is not a restart roster.
4. Use the private launcher’s stage function to issue the
   single-use receipt only after preflight. Bind it to the process,
   settings, executable, original pane, reviewed exceptions and commit.
   Keep the external work freeze through the switch. Withhold readiness
   around both scheduled posts. The Ready to launch notice means the
   shortcuts are available. On double-click, recheck current activity
   and wait for idle before quitting. After a minute or more, notify the user,
   wait for a fresh Return in the launcher and repeat all checks.
   If the lease or clearance changed,
   leave LCR running and investigate before reissuing. Never kill a
   replacement. Verify the foreground shell before sending any command.
   An unclear input line means recovery only, in a separate tmux window.
   The launcher owns quit, backup, startup and fallback. It records
   private before, after and comparison files. No forced termination of
   an unrelated process or automatic approval of interrupted work.
5. On the returned desk enable alerts and answer the check-in. After
   Start the checks, the LCR director verifies every preflight identity against its current turn,
   result and exact successor. Record resumed, finished or intentionally held
   with evidence. Treat absence as unresolved. Resume only outstanding authorized
   work through its exact session and verify its next event. Escalate unresolved
   cases to Production. No repeat submissions of uncertain external actions.
6. After the desk and roster pass, the store, game and mech directors switch
   8742, 8743 and 8745 in that order. After every change verify links and stale
   write refusal. Leave 8744 retired. The PA switches Palace last after a fresh
   receipt check. On failure stop, keep writers locked, reconcile new answers
   and reverse affected switches in reverse order only where safe. Never restore
   two writable copies. No clean-day credit until the entire chain passes.
7. Native alert click and natural sleep/wake are first-day checks. A miss
   restarts the seven-day observation. No retirement or instruction removal now.

#### Remaining gates

Require the owner’s saved restart answer before preparing the live switch.
Keep temporary instructions. Day one after an authorized restart, check a
real alert click with an existing tab and check delivery across the first
natural sleep and wake. Browser notifications require an open desk and
permission. Log any miss and restart the seven-day observation period.

#### 27 Dec, 10:25–10:40 CET · Restart missed the trial

This entry supersedes the interactive steps above. The user had already
restarted at 10:25:11 when the restart vote arrived at 10:35:58.
The sole choice on `card_YTJYOP4WEYSJFRDQQODEM4PH5S` was Restart once.
There were no notes. The comment rules out further user steps and asks
for brief updates. The executing director reread and closed the card.
Do not ask again, initiate another restart, send notices, put shortcuts
on the Desktop or post a check-in. Production received the incident
(`lcrmsg_1798364264399_34bcdcd2ead1`).

**Cause.** The text depended on a special launcher prepared after voting.
The user's ordinary start ran the existing source before the launcher
was armed. PID 75562 had the normal go-run command, local master was
`c3ed1df2`, and the inbox API returned only cards, without trial controls.
No cutover receipt existed. The running process must be left alone.

**Recovery evidence.** Seven attached sessions, five running at the sample
including the coordinator. No current worker in active/waiting lacked a
matching exit record. No recent unfinished pre-boot turn in the preceding
12 hours and no undelivered card answer. No pre-quit snapshot exists for
this unscheduled restart, so individual session continuity is unproven.

A fresh isolated rehearsal at 10:38 used the hash-checked trial binary
and a 557,469,696-byte copy. The system Python failed to open the copied
SQLite file read-only. The prior Homebrew Python environment completed
three runs. All 87 original cards, including 71 answers, stayed identical.
One existing Git check became a linked decision on the copy. Six open
items and one confirmation appeared once each. No extra or missing rows.
No settings, worker, mailbox, operation, schedule or block changes. The
confirmation was created at 10:37, after the restart. This proves migration
on a copy only. Both temporary copies were removed.

**Remaining constraint.** The existing launcher requires another user
action and the current process does not load embedded assets from disk.
A future ordinary launch needs a separately verified transition with
backup, fallback, confirmation checks and director recovery without a
user wake-up. Preserve the existing healthy-start requirement before
advancing the checkout. No background restart or unreviewed startup
hook. Keep Palace, boards and temporary instructions as they are until
the running desk and reconciliation pass. No observation days yet.
