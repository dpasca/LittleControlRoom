# One place to decide · audit and removal proposal · 27 December 2026

**Rollout held.** The [isolated checks](#isolated-verification)
met the speed threshold on three profiles. The [updated count](#recount-against-the-approved-scope)
has 987 additional production lines across three repositories before retirement.
No net reduction or end-to-end pass has been demonstrated yet.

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

- **One desk for all profiles.** Local even with mobile sharing off. Urgent open questions first, history behind a link. One TUI key and desktop alerts focus the same tab and exact card. Non-votes appear only while actionable, marked “Action required”. Use existing human-request records to open the exact host confirmation, browser or session and model picker by validated project, provider and ID. Group related switches (five in the incident) as one task with individual links and observed completion. Follow verified handoffs only.
- **Media and mistakes.** The posting session stages only selected files it can already read under versioned `out/review/` names, including explicitly shared cloud files. Reuse hash checking, inline playback, zoom and size/type/path restrictions. Do not send the user hunting for files. Missing or changed media blocks approval and triggers author repair. Keep the existing final check, with no preselection. For release, store and publishing show the exact version, destination and conditions before the confirming click. No delayed undo. Preserve withdrawals and recheck before execution.
- **Chat answers.** Count an explicit reply from the authenticated user in the card’s own conversation once, bound to that exact visible revision. Preserve verbatim text and conditions. In any other chat the session links the card with a prefilled draft for one click. Use the existing local form and never put private answers in URLs. A relay cannot vote. No free-text matching service or keyword parsing. Unknown provenance or ambiguity leaves the draft unapproved. Ask only for missing detail on that card. Always require the same final click for sensitive actions. A replay cannot overwrite an answer.
- **Misses and action.** A fresh `waiting_for_user` classification after a session stops without a matching open card, pending control or human step flags the author for reconciliation. The classifier only flags omissions. It cannot supply decisions or answers. Deduplicate by turn and clear superseded flags. Require every structured decision to link a card. Preserve Git evidence. Persist full conditions and answer IDs, resume and retry across sleep or restart without a 24h expiry, reconcile uncertain delivery before retry. Require a verified effect or explicit blocker. Route misses to the responsible session or service queue. Transfer pending work before retiring destinations.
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
execution when a director never reports back. Real provider action, physical
sleep, a native notification click, grouped session actions, joint migration
and independent end-to-end testing remain open. No restart request.

### Recount against the approved scope

Production only, excluding tests, Markdown, docs and the upgrade harness.
A plus sign in the current column is growth. Each projected cut below is
conditional on reconciliation, seven clean days, draining old grants and
keeping all records readable. These are inspection estimates, not removals.

| Candidate and baseline | Current additions / deletions | Current net | Remaining candidate lines | Net if all candidates go before replacement work |
|---|---|---:|---:|---:|
| LCR d78a8b7b vs c3ed1df2 | 1,056 / 493 | +563 | 924 | −361 |
| Palace 7fd51c6 vs 8aa2b3b | 304 / 70 | +234 | 394 | −160 |
| Shared boards d97d1ad577 vs 38a1509bbc | 203 / 13 | +190 | 224 | −34 |
| Total | 1,563 / 576 | +987 | 1,542 | −555 |

The initial estimate understated the replacement cost. LCR alone is ten
lines smaller than 5f00202d. Sharing project selection removed duplicate
filters. The earlier 116 desk lines are already reflected in the diff.
They cannot be counted again. Keep the loopback URL validator. The three
grant stores and follow-up clients alone leave little margin. The first
estimate omitted the UI and launch paths for those same three grants.

<details>
<summary>Non-overlapping code ranges for the proposed cuts</summary>

- LCR at d78a8b7b. Grant stores 579. Follow-up client 121 from
  server/owner_followups.go and ownerboard/followups.go 15–87.
  Grant-only wiring 224 under internal. In tui/external_control.go count
  26–28, 56–58, 106–114, 135–137, 146–157, 217–219, 226–274, 430–441 and
  450–452. In tui/project_collaboration.go count 66–74, 136–141, 277–285
  and 296–308. In boss/control_permission_dialog.go count 31–33, 47–49,
  86–94, 124–129, 162–167 and 215–230. Also agentcontrol/executor.go
  394–406 and 448–450, service/agent_task_repository.go 192–196,
  model/agent_task_result.go 78–88 and 108–113, tui/control_bridge.go
  1348–1356. Preserve ordinary supervision, schema and history.
- Palace uses the earlier 394-line inventory as an upper estimate. Recheck
  overlap against the final diff. Its nine focused Python and three focused
  JS tests passed independently. No real parity receipt was issued.
- Shared tools under Tools/acceptance at d97d1ad577. Count serve.py
  142–169, 203–205, 211–213, 219–220, 570–571, 574–579 and 743–813,
  owner_inbox.js 55–78, review_requests.js 6–22 and 38–50, control_panel.js 78–86 and 88–104, and
  control_panel.py 117–145. Retain the refusal for stale writes, history,
  media viewing and unrelated consumers. Eleven isolated tests passed
  including rejection of an answered but unclosed card and an upcoming card.

</details>

Recount the actual trees before switching. The estimate permits at most
155 lines of overlap, retained code and replacements to reach 400 fewer
overall. A board-only overrun of 34 lines would already remove that repo's
margin. If the measured plan falls short, report it before rollout.
