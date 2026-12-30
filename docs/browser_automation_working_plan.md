# Browser Automation Working Plan

This is a living workstream document for browser automation inside Little Control Room.

It is intentionally different from `STATUS.md`:

- `STATUS.md` stays short, durable, and project-wide.
- This doc tracks the active browser-automation roadmap, current design shape, safety rules, and open questions.
- Git history remains the source of truth for detailed chronology.

## Current Snapshot

- For embedded Codex, `Only when needed` now affects the actual Playwright launch path, not just the surrounding UI.
- In managed mode, embedded Codex overrides the `playwright` MCP registration per process and launches Playwright with LCR-controlled flags.
- Newly launched embedded Codex sessions now go through an LCR-owned `playwright-mcp` wrapper instead of calling `mcp-server-playwright` directly.
- The managed wrapper now gives each Codex session a stable managed browser/session key plus a persistent Playwright profile directory.
- Managed browser lifetime is tied to the embedded session. Playwright spawns Chromium as its own process-group leader, so killing a session's process group never reached it: browsers outlived their sessions (one was found reparented to PID 1 after ~6h) and blocked later sessions with "Browser is already in use for <profile>". Now every provider's process-exit path (Codex, Claude Code, OpenCode, LCAgent) reaps the session profile's browser once the provider group is gone; the `playwright-mcp` wrapper reaps after its Playwright server exits and forwards SIGHUP as SIGTERM; LCAgent's MCP and worker clients release after close; and the TUI/server cleanup loop closes orphans at startup and each interval. Graceful quit waits briefly for these reaps. Every close is SIGTERM first (Chromium flushes cookies and logins), then SIGKILL for the browser's process group after five seconds, and verifies the PID is still that profile's Chromium main process before signalling it.
- A browser counts as orphaned when its parent is PID 1 or, for guarded launches, no longer the parent recorded at launch (subreaper case). The guard's launch record now keeps the launching parent PID and the session key (passed by the launcher script; older scripts still parse). Before a profile is used (wrapper preflight and each guarded launch), LCR closes an orphaned holder and clears a SingletonLock whose PID is dead or was reused by an unrelated process. A guarded relaunch from the same Playwright server that is still the holder's parent means that server lost track of its browser (the case where `browser_close` cannot help), so the stale browser is closed and the launch proceeds. A holder that belongs to another live session sharing the profile is preserved, and the blocked launch names its session.
- The wrapper's fast profile-lock detection only attributes a lock holder to the session when it is the session's own Playwright server's child, so a second session on a shared project profile no longer records the first session's browser as its own.
- Sessions get `lcr_runtime/restart_browser` (pre-approved for Claude Code) to recover without shell `kill`, which permission checks deny: it closes the browser holding the session's profile when it belongs to the session, its own server lost track of it, or its owner is gone, then the next Playwright call relaunches on the same profile. It refuses to close another live session's browser and names that session. The browser-attention turn context, the shadow Playwright and runtime skills, and the launch-guard error text point agents to it. `lcroom browser list|close|restart` expose the same operations for debugging.
- On macOS a network change can leave an old hostname in Chromium's lock. After a conversation resumes with a new Playwright launcher, the runtime can recover the dead launch only when the conversation, provider and checkout reproduce the exact task profile. The launch must match this boot, directory, PID and lock time. Both old processes must be gone, the reservation expired and the profile uncontested. The host rechecks under the launch mutex and removes only `SingletonLock`. A changed launcher never authorizes a signal. Shared project profiles and unverifiable owners stay blocked on this path.
- `/browsers` lists running managed browsers with project, session (open embedded session thread when known), age, process group, CDP port and owner state; `x` closes an orphan immediately and asks for a second `x` on an attached browser.
- Resolved managed browser executables now pass through an LCR launch guard in both MCP paths and the direct worker. Each launch checks the actual profile argument and its live Chromium owner before executing the browser; a PID reservation serializes simultaneous first launches before Chromium writes its singleton lock. Profiles held by another live owner, or whose ownership cannot be verified, produce an explicit error asking the agent to stop its browser batch (or call `restart_browser` if the browser is its own), without opening tabs, activating the existing browser, or triggering Playwright MCP's five-attempt singleton retry loop. Ownership clears when the browser exits or when LCR closes an orphaned or abandoned holder. Implicit Playwright executable/channel selection retains its existing launch path. Profile compatibility recovery also refuses to quarantine an occupied profile. Existing wrappers need to reconnect after updating LCR.
- Newly launched embedded Codex sessions also get a session-local `CODEX_HOME` overlay that shadows the managed `playwright` skill and, when registered, the `lcr_runtime` skill, so LCR can steer browser behavior without mutating the user's real `~/.codex`.
- On macOS, `Only when needed` now runs managed Codex browser work in a backgrounded headed browser so LCR can reveal that same browser context later for login or other human steps.
- Background Chromium sessions load an LCR-owned extension that mutes all tabs at startup and follows the shared managed-browser visibility state. Audio is permitted only after a successful native reveal and is muted again on the next hide request; newly created tabs and popups inherit the policy. The extension uses native tab muting, preserves user-applied mutes, and returns to muted if its session-private loopback connection closes. Visibility changes reach it on a 250ms reconciliation interval, and ten-second heartbeats keep its service worker active. Both MCP launch paths and the direct browser worker share this setup. `Always show` and true headless launches retain Playwright's defaults.
- Automatic audio restoration requires an extension-capable Chromium executable (including Playwright Chromium or Chrome for Testing). Branded Chrome/Edge and unknown custom executables instead receive `--mute-audio`, remain silent during handoffs, and emit an explicit startup notice. `lcroom browser status` reports `audio_mode` (`visibility` or `muted`) and the `audio_allowed` reveal intent. Changes apply to newly launched browser processes; an already-running wrapper must reconnect after updating LCR. The macOS startup focus flash remains a separate launch/activation issue.
- The macOS background browser monitor first asks the PID-specific AppKit application object to hide, including during Chromium's launch transition, then uses launch-gated Accessibility hiding as a fallback. It keeps re-hiding the process while LCR marks it hidden, which reduces the interval in which a newly launched Chromium window can take focus.
- Managed browser reveal records a cross-session foreground marker before raising the macOS window. Background monitors protect the exact foreground browser PID when it is known and use application identity only as a conservative fallback, so a revealed handoff stays visible without exempting every sibling Chromium process from background hiding.
- On macOS, `ctrl+o` reveals or refocuses the existing `Only when needed` browser because that launch mode is background-headed rather than truly headless. A legacy session that actually launched with `--headless` now fails before changing reveal state and asks for a reconnect, since that process has no native window to raise.
- The next successfully submitted user message re-arms background hiding and clears that session's foreground marker under the shared visibility lock. This applies to managed Codex, OpenCode, Claude Code, and LCAgent sessions, while `Always show` remains visible.
- PID-targeted macOS reveal now retries within one bounded operation and verifies that the exact Chromium process actually became active and interactively activatable. A misleading AppKit acceptance no longer becomes a false-success status; the failed handoff is restored as an actionable browser-attention dialog.
- Managed embedded Codex submissions now wait briefly for Playwright MCP tools to become ready before starting the first turn, which avoids a fresh-session race where browser tools could be missing on the first prompt.
- Playwright/runtime MCP readiness waits now use startup-specific deadlines and cache both servers' startup notifications. The actual turn RPC always receives a fresh deadline, so a slow runtime registration cannot falsely reject an accepted message, restore it into the composer, or leave a completed browser handoff pending.
- Newly launched embedded OpenCode sessions now override `mcp.playwright` through `OPENCODE_CONFIG_CONTENT` to point at the same LCR-managed Playwright wrapper, using the same managed session/profile key model as Codex.
- Newly launched embedded OpenCode sessions also get a session-local `XDG_CONFIG_HOME` overlay that shadows the managed `playwright` skill and, when registered, the `lcr_runtime` skill, so OpenCode is steered toward the managed MCP path without changing the user's real `~/.config/opencode`.
- OpenCode sessions now track their live Playwright tool activity plus the current managed browser page URL, so the shared browser strip/reveal UI can surface the same current-page and reconnect guidance patterns that Codex already uses.
- OpenCode browser-backed question waits now reuse that same managed browser state, so when OpenCode pauses for user input the session can stay in a `waiting for user` browser state and keep `ctrl+o` available to reveal or refocus the managed browser window.
- Newly launched embedded Claude Code sessions now receive `playwright` and `lcr_runtime` through one inline `--mcp-config`, with Playwright and the structured browser-attention tool pre-approved without suppressing the user's other MCP servers.
- Claude Code sessions track live Playwright activity and current page URLs in the shared browser UI. A successful structured browser handoff keeps Claude's stream process and MCP children alive while the user acts, then reuses that exact managed browser context for the next message.
- LCAgent now exposes native `browser_*` tools backed by an LCR-managed Playwright MCP process, tracks current page state in the embedded UI, and shadows the `playwright` skill by browser capability.
- Long-lived TUI and server runtimes now clean managed Playwright state at startup and on a configurable interval. Cleanup retains live sessions and every profile they reference, expires inactive state by age, then evicts the oldest inactive state to a configurable disk ceiling, with bounded JSONL result logging.
- Already-running embedded Codex helper processes do not retroactively pick up new MCP launch wiring; they still need to be reopened or reconnected.
- Every managed Codex turn start and steer now carries LCR-owned application context for the structured browser-attention contract. A reopened or reconnected thread therefore receives current handoff guidance even when its persisted history names an older generated Playwright skill path.
- URL-based login waits already have an LCR-managed attention flow and interactive-browser lease.
- Embedded Codex, OpenCode, and Claude Code can now make an explicit, structured `lcr_runtime/request_browser_attention` handoff after Playwright reaches a human-only step. The handoff carries a bounded user-facing instruction and is cleared by the next successfully submitted user message rather than by parsing assistant prose. Codex and OpenCode also reconstruct unresolved handoffs from provider history; Claude preserves the live process while its handoff is pending.
- Managed-agent guidance now treats Playwright's `browser_resize` as per-tab viewport emulation, not native window resizing. Responsive checks belong in disposable tabs, and human handoffs use a fresh, unresized tab in the same browser context so the revealed window remains manually resizable without reloading or mutating the handoff page after it is ready.
- LCAgent's headed fallback worker now leaves the Playwright viewport unset so it follows the native browser window. Its headless mode retains a deterministic `1280x900` viewport.
- Runtime-skill availability and managed-Playwright availability are gated independently, so `Classic browser behavior` does not advertise a managed-browser handoff that cannot succeed.
- Live browser waits are now surfaced passively in the project list, detail pane, attention reasons, and footer so the popup is not the only visible signal. The project-row pulse stops once the current handoff is acknowledged, while the static wait details remain until the provider resumes; changed instructions or reveal failures demand attention again.
- Browser waits now raise the centered attention dialog even while the affected embedded session is visible, unless another provider input dialog already owns the foreground. The dialog shows the request's absolute time and age, including the original turn time when Codex reconstructs a handoff after resume, so an old project name cannot make a fresh request look stale and an old request cannot look newly emitted. Dismissing it acknowledges that specific handoff while leaving the Browser sidebar and `ctrl+o` available; a changed instruction or failed reveal can surface it again.
- Embedded Codex sessions now remember the latest Playwright page URL they reached, and the visible pane can reveal that same managed browser window with `ctrl+o`.
- `ctrl+o` now reveals or focuses a live attached managed Codex browser based on fresh managed browser state or live Codex browser activity, even when the session has not reported a current page URL, so hidden login windows do not become unreachable.
- Visible embedded sessions briefly retry managed browser-state hydration when a browser page or login handoff appears before the Playwright wrapper has written a revealable browser PID, so `ctrl+o` can become available without leaving and re-entering the session.
- Visible embedded sessions now renew managed browser liveness asynchronously from the wrapper heartbeat, independently of browser tool activity. Idle live browsers remain revealable, stale state files become detached, refreshes are coalesced, and `ctrl+o` performs a final liveness probe before revealing the existing browser context.
- Resumed embedded Codex sessions mark browser page URLs recovered from transcript history as no longer attached, so the persistent Browser panel does not offer a broken `ctrl+o` reveal or keep showing stale URLs.
- OpenCode and Claude Code still have weaker general approval and elicitation controls than Codex, but all three now use LCR-managed Playwright and the shared browser-handoff UI.

## Maintenance Rule

Update this doc whenever browser automation behavior changes in one of these ways:

- the user-facing `Browser windows` experience changes
- the actual embedded Playwright launch path changes
- provider support materially changes
- new rollback or safety behavior is added
- the near-term roadmap meaningfully changes

## Goal

Make browser automation feel quiet and predictable by default:

- background/headless when possible
- visible only when a human step is actually needed
- consistent across embedded assistants as far as each provider allows
- always reversible back to classic provider-owned behavior

## Non-Goals For Now

- Do not build a full VM or desktop virtualization layer.
- Do not remove the provider-owned fallback path.
- Do not claim general approval or elicitation parity where a provider's embedded control surface cannot support it.
- Do not turn `STATUS.md` into a running implementation log.

## What Exists Today

### Policy And Fallback

- Launch-time Playwright policy is threaded through embedded providers.
- Embedded Codex now uses per-process MCP config overrides in managed mode, so the `playwright` server can be launched with LCR-controlled flags instead of the stock provider defaults.
- Embedded Codex also uses a session-local `CODEX_HOME` overlay in managed mode, so the `playwright` skill can be shadowed per session without changing the user's global Codex install.
- The simplified `/settings` UI now centers on a plain-language `Browser windows` choice:
  - `Only when needed`
  - `Always show`
  - `Classic browser behavior`
- A raw `use config file as-is` choice can still appear when the saved Playwright policy does not fit those main modes.
- `Classic browser behavior` remains the escape hatch for original provider-owned behavior.

### Visibility

- Browser status is visible in the `Browser` settings section.
- The settings view now shows the interactive browser lease owner plus any waiting managed login flows.
- Project rows switch the assessment status to `browser`, show the Playwright/browser source in the summary column, pulse with browser-specific styling until the current handoff is acknowledged, and retain the static row plus footer alert while the embedded session remains waiting on browser input.
- The selected project's detail pane shows a dedicated `Browser` field and attention reason for live browser waits.
- Codex Playwright activity is tracked live enough to distinguish:
  - idle
  - active
  - waiting for user
- Browser-attention prompts appear when an embedded session needs help, including while that session is already visible. A specific dismissal is deduplicated without erasing the underlying Browser sidebar state.

### Actionable Handoffs

- Hidden embedded Codex sessions:
  - can raise a browser-attention popup
  - can reveal the managed browser window for that same session when policy is `managed + promote`
- Visible embedded Codex sessions:
  - can reveal the same managed browser window with `o`
  - show footer/request hints that explain the browser-login flow
  - can reveal the current managed browser window with `ctrl+o` after a background navigation finishes, even if the TUI's cached managed-browser state has expired while Codex is still actively waiting on browser input
- Managed Codex login flows now go through an LCR-owned interactive browser lease:
  - one session can hold the interactive browser slot at a time
  - an interactive reservation expires after ten minutes without newer session/browser activity or a lease renewal, so an abandoned handoff cannot block later work indefinitely
  - only recent competing flows block a later session; their browser-attention dialog offers an explicit takeover, while the previous flow remains waiting in its own session instead of being closed or discarded
  - failed browser-reveal attempts release the slot immediately
- Managed browser metadata is now written under the LCR data dir so the TUI can find and reveal the correct browser session instead of opening the URL in a disconnected desktop browser.
- On macOS, managed browser hide/reveal now targets the browser PID through Accessibility/AppKit instead of depending on the `System Events` application host. Every `osascript` attempt, including verified activation retries and the named-process fallback, is time-bounded and preserves useful diagnostics.
- On macOS, managed browser reveal now raises the target process window after un-hiding it, which keeps parallel Chrome-backed Playwright sessions from falling back to whichever Chrome window was last active.
- On macOS, PID reveal performs its short activation retries and active-process verification inside the same bounded command, so Enter/`ctrl+o` cannot report success before the browser is ready for keyboard and pointer input.
- On macOS, managed background browsers are re-hidden until the user reveals them through LCR, which reduces focus stealing from later Playwright navigations or newly created browser windows.
- After a managed browser handoff, the next accepted user message returns `Only when needed` browsers to that re-hidden state without blocking submission on macOS window control.
- The shadow Playwright skill now tells embedded Codex to use the already-registered Playwright MCP tools instead of shelling out to a separate CLI browser path.
- LCR now has a small non-TUI browser control surface:
  - `lcroom browser status --session-key ...`
  - `lcroom browser reveal --session-key ...`
  This makes managed browser state and reveal behavior scriptable for debugging and smoke checks.

### Testing

- Unit coverage now verifies that the session-local `CODEX_HOME` overlay symlinks the original Codex home while replacing only `skills/playwright`.
- A Codex smoke check can now verify the overlay without a live user session by running `codex debug prompt-input` against that overlay and checking that the shadow Playwright skill is what Codex sees.
- A managed embedded Codex smoke test now builds a real `lcroom` helper binary and verifies that a fresh trusted session can see Playwright MCP tools before the first turn starts.
- The real embedded OpenCode Playwright smoke now launches with its own temporary `XDG_DATA_HOME`, so it exercises the managed browser path without polluting the user's normal OpenCode DB or leaving `tmp-oc-browser-smoke-*` projects in the dashboard.
- Browser-attention coverage now verifies the exact structured tool identity, required instruction, stale or mismatched managed state rejection, failed tool results, idle and resume persistence with the original request time, successful-response clearing, inactivity protection, stale-lease recovery, popup acknowledgement/retry/takeover behavior, and OpenCode parity.
- Claude coverage verifies its combined inline MCP config, Playwright wildcard permission, shared session key, activity and URL tracking, successful and failed attention results, inactivity protection, and same-process follow-up after a browser handoff.
- Codex turn-start and turn-steer coverage now verifies that current managed-browser guidance is supplied as application context only when both managed Playwright and the runtime MCP are available, without rewriting the user's submitted text.
- Handoff state reads use the same cross-process state lock as the managed-browser writer, and hydration coverage verifies that initially hidden OpenCode/LCAgent waits surface as soon as their revealable browser state arrives.
- macOS window-control coverage now verifies early AppKit background hiding with a launch-gated Accessibility fallback, exact-PID foreground protection, submission-triggered re-hiding, background-headed `ctrl+o` reveal, explicit rejection of truly headless reveal attempts, PID-targeted activation postconditions, bounded verified retries, retained `(-600)` diagnostics, and termination of hung commands without requiring a live UI.
- Managed-state retention coverage verifies live owner/PID and Chromium singleton protection, shared-profile safety, age expiry, oldest-first ceiling eviction, and periodic audit logging.

## Current Provider Status

### Codex

- Best current target for managed behavior.
- Managed mode now overrides the embedded Codex `playwright` MCP launch to use the LCR wrapper plus a persistent Playwright profile.
- Embedded elicitation replies are wired.
- Managed same-context browser reveal is working in both hidden and visible session flows for newly launched embedded sessions.
- Codex reconstructs an unresolved structured browser handoff from ordered thread history after reconnect; a later structured user-message item resolves it.
- MCP launch overrides apply when an embedded helper process starts. Reopened and reconnected threads use the new helper wiring, and per-turn LCR application context prevents older persisted skill references from suppressing the current structured handoff.

### OpenCode

- Policy/status plumbing exists.
- Managed Playwright launch now overrides OpenCode's `mcp.playwright` entry to use the LCR wrapper plus persistent managed browser/session keys.
- Managed sessions now also shadow the OpenCode `playwright` skill per session, which keeps real browser tasks on the managed MCP path instead of falling back to standalone Playwright CLI/browser launches.
- OpenCode now reports live Playwright tool activity and the current managed browser page URL into the shared embedded browser UI, including `ctrl+o` reveal/focus handling and reconnect guidance when the session browser wiring no longer matches current settings.
- OpenCode browser-backed structured-input waits now keep the session in a `waiting for user` browser state, which lets the same browser-attention/reveal flow stay active while the user is answering a browser-related prompt.
- OpenCode also recognizes the exact structured runtime handoff, retains its instruction through idle/history refresh, and clears it on a successful user submission without accepting similarly named tools or failed results.
- Managed OpenCode browser smoke coverage is now isolated from the user's real OpenCode data home, so smoke verification no longer depends on or mutates the normal dashboard state.
- Embedded elicitation control is still weaker than Codex, so browser-attention/login waits are not yet at full parity.
- Treat as managed for normal Playwright browsing, with improving UI parity but still interaction-limited until the embedded reply path is clearer.

### LCAgent

- Native LCAgent `browser_*` tools are available when managed browser mode is enabled, with calls routed through an LCR-owned `mcp-server-playwright` process so LCAgent uses the same mature browser backend shape as Codex/OpenCode.
- Browser activity and current page URL flow into the shared embedded browser UI, including current-page reveal/focus affordances.
- The `playwright` skill is capability-aware: unavailable runs report the blocker, while managed runs point to native `browser_*` tools instead of CLI/MCP shell commands.
- `make lcagent-browser-smoke` runs a scripted local managed-browser smoke against an HTTP fixture and verifies snapshot, screenshot artifact, managed state, and process cleanup.

### Claude Code

- Managed mode injects the LCR Playwright wrapper and runtime MCP into Claude's inline launch config while preserving other configured MCP servers.
- Playwright tools and the structured browser-attention tool are pre-approved, and the current managed-browser contract is appended to Claude's system prompt.
- Live Playwright activity, current page URL, MCP usage, and browser waits flow into the shared embedded browser UI.
- A browser-attention result leaves the multi-turn Claude stream and its MCP children alive until the user's next message, preserving the exact managed browser process and profile through login or MFA.
- General embedded approval, tool-input, and elicitation replies are still limited, so Claude remains behind Codex outside this managed-browser path.

## Immediate Next Steps

1. Verify the hardened backgrounded browser reveal path in real login flows.
   - Exercise login, MFA, consent, and CAPTCHA pages across Chromium updates.
   - Confirm Accessibility permission failures remain actionable in the centered dialog.

2. Evaluate whether the advisory handoff should become a mechanically blocking MCP elicitation.
   - The current tool deliberately returns immediately and tells the assistant to end its turn.
   - A future blocking version would need a bidirectional runtime-MCP dispatcher plus an explicit tool timeout and granular elicitation approval policy.

3. Keep tightening tests around managed-provider transitions.
   - waiting -> show browser -> accept
   - waiting -> decline
   - waiting -> cancel
   - waiting -> blocked by another interactive lease
   - classic browser behavior still avoiding managed behavior

## Next Phase After That

1. Introduce an LCR-owned browser controller.
   - Expand the current in-memory lease manager beyond managed Codex login URLs.
   - Move from "interactive lease only" toward fuller browser/session ownership concepts.

2. Add session/profile ownership.
   - Keep refining where per-task or per-project browser state should live.
   - Reuse auth/profile state deliberately instead of implicitly.

3. Extend provider support carefully.
   - Keep hardening OpenCode and Claude Code as far as their launch/config surfaces allow.
   - Add Claude reconnect reconstruction if its provider history exposes a stable enough structured MCP result contract.

4. Expand settings/status once the controller is real.
   - Active browser owner
   - waiting-for-login state
   - queued/blocked state
   - profile/auth reuse mode

## Guardrails

- `Classic browser behavior` must remain a fast rollback path.
- Do not block the Bubble Tea update/render path with live browser or session work.
- Prefer cached or non-blocking snapshot data in TUI rendering.
- Keep provider-neutral concepts in shared helpers or a dedicated browser-control package.
- Do not overfit behavior to Playwright quirks if the logic is really about "browser needs a human".
- Never delete a managed session or profile solely to satisfy retention or a disk ceiling while its owner, MCP, browser process, shared-profile reference, or Chromium singleton indicates live use.

## Open Questions

- Should URL-based login waits stay manual on the final "accept/done" step, or should that eventually be guided more explicitly?
- Should structured browser handoffs remain advisory turn boundaries, or eventually block through MCP elicitation until the user accepts?
- When the real controller exists, should isolation default to per-task or per-project?
- How much provider-specific process lifecycle should remain before the managed browser handoff moves behind one shared session abstraction?

## Likely Follow-Up Docs

- If this grows beyond the current workstream, add a broader `docs/workstreams.md` or `docs/roadmap.md`.
- Keep provider-footprint docs separate from this one:
  - `docs/codex_cli_footprint.md`
  - `docs/claude_code_footprint.md`
