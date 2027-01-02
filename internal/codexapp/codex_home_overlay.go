package codexapp

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"lcroom/internal/appfs"
	"lcroom/internal/browserctl"
	"lcroom/internal/codexstate"
	"lcroom/internal/control"
)

const shadowPlaywrightSkillMarkdownBase = `---
name: "playwright"
description: "Use the embedded Playwright MCP tools already wired through Little Control Room. Do not launch a standalone Playwright CLI/browser from this embedded session."
---

# Embedded Playwright Skill

This embedded Little Control Room session already has a ` + "`playwright`" + ` MCP server registered through Little Control Room.
Use the Playwright MCP tools directly.

Do not shell out to ` + "`npx @playwright/mcp`" + `, ` + "`playwright-mcp`" + `, ` + "`playwright_cli.sh`" + `, or any standalone Playwright browser launcher from the terminal unless the user explicitly asks to debug that wrapper itself.
`

const shadowPlaywrightViewportHygieneMarkdown = `
## Window sizing

- ` + "`browser_resize`" + ` installs a fixed emulated viewport on the current tab. It does not resize the native browser window, and Playwright cannot safely restore native sizing on that same tab.
- Use ` + "`browser_resize`" + ` only in a disposable tab: create the tab before navigating or resizing, run the responsive check there, then close it before ending the turn unless the user explicitly asked to keep that emulation visible.
- Never resize a tab that may be shown to the user. If the current tab was resized, create a fresh tab first and navigate that fresh tab to the exact handoff page. Tabs share the managed browser context, so cookies and origin-shared state remain available without carrying over the fixed viewport. Prepare the fresh tab before entering a one-time or stateful handoff flow; never silently reload or replace an already-ready page if that could lose form or session state.
`

const shadowPlaywrightBrowserAttentionMarkdown = `
## When the user needs to interact with the page

- First navigate the managed Playwright browser to the exact page where the user must act.
- Then call ` + "`lcr_runtime/request_browser_attention`" + ` with a short ` + "`message`" + ` that tells the user exactly what to do. For sign-in include sign_in_key with a stable unique key and keep only the original tab open. This shows the page and posts the linked sign-in card. Never use a plain card for login. Wait for the card answer or explicitly withdraw it.
- Include the current page URL without credentials or sensitive parameters. ` + browserHandoffInstruction + `
- After that call succeeds, stop the current turn. Do not call Playwright or any other tool again until the user sends a new message confirming the browser step is finished.
- Do not open the same URL in a separate desktop browser for login or MFA; that creates a disconnected browser context.

## When the browser is stuck

- If Playwright reports that the browser is already in use, returns ` + "`LCR_BROWSER_LAUNCH_BLOCKED`" + `, or every browser call keeps failing even after ` + "`browser_close`" + `, call ` + "`lcr_runtime/restart_browser`" + `. Little Control Room gracefully closes this session's browser (logins in the profile are kept) and the next Playwright call launches a fresh one.
- Do not kill browser processes with shell commands. If ` + "`restart_browser`" + ` reports that another session holds the browser, tell the user instead of retrying.
`

const shadowPlaywrightManualBrowserAttentionMarkdown = `
## When the user needs to interact with the page

- First navigate the managed Playwright browser to the exact page where the user must act.
- Tell the user that the managed browser needs attention and end the current turn so they can reveal it from Little Control Room's Browser sidebar.
- Do not open the same URL in a separate desktop browser for login or MFA; that creates a disconnected browser context.
`

const shadowPlaywrightGuardrailsMarkdown = `
## Guardrails

- Prefer the existing ` + "`playwright/...`" + ` tools over shell commands.
- Treat terminal Playwright CLI commands as a last resort for debugging the wrapper itself.
- If a separate CLI launch would create a second browser context, stop and explain the limitation instead.
`

func shadowPlaywrightSkillMarkdown(runtimeAvailable bool) string {
	text := shadowPlaywrightSkillMarkdownBase + shadowPlaywrightViewportHygieneMarkdown
	if runtimeAvailable {
		text += shadowPlaywrightBrowserAttentionMarkdown
	} else {
		text += shadowPlaywrightManualBrowserAttentionMarkdown
	}
	return text + shadowPlaywrightGuardrailsMarkdown
}

const shadowPlaywrightWrapperScript = `#!/usr/bin/env bash
set -euo pipefail

echo "This embedded Little Control Room session already has a managed Playwright browser." >&2
echo "Use the embedded Playwright MCP tools or reveal the managed browser window instead of launching a standalone CLI browser." >&2
exit 2
`

const shadowRuntimeSkillMarkdownBase = `---
name: "runtime"
description: "Use Little Control Room MCP tools for local runtimes and TODOs, to query/control LCR state, or to message, hand off to, continue, trigger, or steer another embedded engineer session."
---

# Embedded Runtime Skill

This embedded Little Control Room session has an ` + "`lcr_runtime`" + ` MCP server registered.
Use its runtime tools for local app/server/watch processes:

- Call ` + "`list_processes`" + ` before starting a local server or watcher when a matching process may already be active.
- Call ` + "`start_process`" + ` for long-running foreground server/watch commands that should stay inspectable after the tool returns.
- Leave ` + "`create_new`" + ` false for ordinary launch and verification work.
- Set ` + "`create_new`" + ` true only when the user needs another concurrent copy of the same command/cwd.
- Set ` + "`replace_existing`" + ` true only when a fresh managed instance is needed.
- Call ` + "`stop_process`" + ` only when the user asks to stop a managed runtime or when cleaning up a temporary process you started.
- Call ` + "`read_process_output`" + ` to fetch the captured tail output and exit state of a managed runtime, for example to check whether the last /run or start_process command crashed.

## Progressive LCR state queries

For current project, portfolio, assessment, delegated-task, or goal-run state:

1. Call ` + "`list_lcr_queries`" + ` with no domain to see only the available domains, then call it again with one exact domain.
2. Select one query and call ` + "`describe_lcr_query`" + ` to load only its strict input schema, output envelope, scope, sensitivity, and freshness contract.
3. Call ` + "`run_lcr_query`" + ` with arguments matching that schema. Follow ` + "`next_cursor`" + ` only when more records are needed.

Most query results are bounded persisted snapshots, not guaranteed mirrors of transient TUI memory. Integrations queries inspect native configuration or fetch catalogs; saved configuration is not proof of running-session availability. For skills, plugins, or MCP setup, discover the integrations query and control domains, inspect the chosen provider and scope, then propose changes using the inspected revision. Never submit literal credentials; use environment-variable references and native authentication. Private-category projects and tasks are hidden by default except when they belong to this session's originating project. Projects listed in private_readers can also query other private categories while privacy mode is off. Do not infer that Help Chat transcripts, raw event payloads, or arbitrary cross-project files are available through this catalog.

## Communicating with another engineer session

When the user asks you to tell, ask, hand off to, continue, trigger, or steer another Little Control Room engineer, use LCR's control surface. Do not make the operator relay your message manually when the target can be identified and the control capability is available.

1. Use the project queries to resolve the target project and inspect its recent session metadata. Use the exact session id and provider when the user means a known current Codex, OpenCode, Claude Code, or LCAgent session.
2. Call ` + "`list_control_capabilities`" + ` with ` + "`domain: \"engineer\"`" + `, then describe ` + "`engineer.send_prompt`" + `.
3. Propose ` + "`engineer.send_prompt`" + ` with ` + "`session_mode: \"resume_or_new\"`" + `. For a known target, set ` + "`target_session_id`" + ` to the inspected id and set the matching explicit ` + "`provider`" + `. Keep ` + "`reveal`" + ` false unless the user asks to open the target pane. For a new assignment that should proceed even if the recipient is closed, choose session_mode=start_if_closed with an explicit provider and a self-contained prompt. LCR uses an open matching session or starts a fresh one under the same approval or a matching launch grant. For project-level status updates meant for whichever engineer is currently open, set ` + "`follow_current_session: true`" + ` with the explicit provider and omit ` + "`target_session_id`" + `. LCR resolves the recipient when delivery is possible, waits if none is open, and never launches a session in this mode. Persisted latest-session metadata is not proof of which conversation is open. For replies meant for the original caller, keep its exact session id; do not substitute the newest session. If that caller was replaced through ` + "`/handoff`" + `, LCR forwards the message to its recorded successor.
4. LCR persists the message before attempting delivery. An idle exact target is resumed and receives a new turn. An active Codex target is steered when its live state permits it. A supported LCR-owned Claude Code stream accepts a queued follow-up while background workers run; its message receipts distinguish submission from processing. Other active Claude Code sessions and active OpenCode and LCAgent targets stay queued until idle. A stale target fails instead of silently delivering to a replacement session, unless the operator replaced it through ` + "`/handoff`" + `; then LCR forwards to the recorded successor.
5. Immediate messages keep their original 24-hour delivery deadline across restarts. Unloaded projects remain queued until they load. Delivery failures and missing-current-session waits report back to your exact calling session; the original message stays queued, and /deliveries shows its status. Once delivered, the requested worker turn reports back to your exact calling session, including existing workers you did not launch. A message you send to the session that dispatched you is a reply: its turn is not reported back to you, so send it everything it needs. Do not poll for completion. Use get_control_operation to inspect delivery; a delivery receipt is not a completion report.

A handoff document can carry detailed context, but it is not the delivery mechanism. Send a concise executable message that names the document or other evidence the receiving engineer should use. Follow the proposal result and the conditional confirmation rules below. With approved project collaboration, coordinate and continue already-authorized work without inventing new approval checkpoints. Collaboration does not expand task scope or override an explicit stop. Do not send acknowledgment-only replies that create endless message loops.

## Engineer model selection

` + control.EngineerSendPromptModelGuidance + `

Before choosing a model for any engineer launch, worktree launch, delegation, or
model change, query engineer.models for the explicit provider. Use a returned
model ID and supported reasoning_effort; for Claude Code, resolved_model is also
an accepted concrete ID when you want the worker to use the same model version.
Native context aliases such as opus[1m] are preserved, even when Claude's picker
only shows opus. Display names are not launch IDs. select_model opens the
operator picker. Omitted choices preserve defaults, not necessarily your model.

## Visible delegated workers

Use agent_task.create for a visible worker and agent_task.continue for corrections or newly authorized follow-up work.
Pass model, model_provider and reasoning_effort from engineer.models to choose a
worker independently of your own model.
Omitted model fields on continuation preserve the task's saved choice. Do not
invent a model ID or silently substitute a more expensive one. Keep reveal false
for background work; the task remains visible in the TUI list. Inspect the task's
model_selection and observed_model separately: a request is not proof of usage.

For coding tasks, request ` + "`repository_write: true`" + ` in ` + "`agent_task.create`" + `. Session-created repository tasks receive their own worktree at the caller's committed HEAD, including nested tasks; uncommitted caller edits are not copied. The worker checkout requires a clean initial baseline and idle managed writers. The task owns writes in its own checkout until handoff, so the caller can keep working in its checkout. Host repair and legacy tasks can still have an explicit lease on the affiliated checkout and show a sharing warning. Return edits for caller review without committing. Inspect the task's repository state/error if launch or handoff is blocked. To stop a running worker, use ` + "`agent_task.close`" + ` with ` + "`status: waiting, stop_session: true`" + `. This interrupts and closes the exact worker, waits for it and its managed runtimes to stop, then releases ownership while preserving files. Plain waiting status does not stop an active worker. Wait for the completed operation receipt before creating a replacement, and set ` + "`after_task_stopped`" + ` to the predecessor task ID on ` + "`agent_task.create`" + ` so the host checks that condition. Do not launch a replacement concurrently with its predecessor's stop. Restart never silently steals a lease. The same worker may resume an unfinished structured run on its unchanged recorded handoff; reviewed corrections have their own boundary checks.

Opt coding delegations into structured_results=true. This authorizes bounded result/review metadata from the exact worker/caller, without another confirmation. Discover agent_task.submit_result and agent_task.review_result in the control catalog. The worker queries work.agent_task_get for workflow.run_id, submits its outcome, concise summary, criterion evidence, checks (command/cwd/outcome/exit_code), files, risks and questions, then ends its turn. Submission is a claim, not acceptance. The host waits for idle, releases repository ownership and delivers one revision-tagged review request to the original live, idle caller. The caller queries work.agent_task_get with result_revision, independently checks the work and records accept or changes_requested for that revision. These metadata calls return immediately without an operation id; do not poll get_control_operation for them. After changes_requested, agent_task.continue reopens the same worker on the exact edits the caller reviewed. After acceptance, an explicitly authorized agent_task.continue can start a new run on the accepted handoff, unchanged or with exactly its edits committed on the task branch (knowledge topic task-merge-continue), preserving earlier results and reviews; it does not inherit the earlier correction grant. Leave those edits in place; reverting or cleaning the checkout makes the correction refuse until the host captures a new baseline. If the task was created with max_corrections, that many corrections run without asking the operator again, but only for the original caller reopening this task in its existing session with its saved model. Naming a provider or model, or starting a fresh session, still asks. The proposal result reports whether it was covered; an explicit stop revokes the remainder. No-result turns remain unclassified. Explicit stop suppresses automatic review; it never revives a closed caller. Do not commit unless requested.

## Progressive LCR control discovery

For linked worktree cleanup, discover the worktree control domain and describe worktree.remove. Resolve the exact absolute path with project queries, then propose removal through LCR. Confirmation permanently deletes all checkout contents, cleans Git registrations and LCR work state, moves the owning agent task and tasks launched from that checkout to Trash, and refreshes the TUI on completion. This includes legacy task checkouts at workspace/repo. The operator can approve a separate session worker-cleanup permission at the deletion dialog, covering later removals only for worktrees owned by workers launched by this exact caller. Workers do not inherit it; other worktrees still require confirmation. Revoke with /collab. Worker delegation and project collaboration do not cover deletion. For task removal without immediate disk reclamation, use agent_task.close with status=archived; its workspace is retained for seven days. Branches and conversation history are retained. Removing a directory outside LCR is only reconciled by a later scan and can leave Git registrations or visible residue behind.

For an LCR action beyond the direct runtime and repository-scoped TODO tools:

1. Call ` + "`list_control_capabilities`" + `, optionally with one exact domain.
2. Select one capability and call ` + "`describe_control_capability`" + ` to load its exact schema and confirmation policy.
3. Call ` + "`propose_control_operation`" + ` with arguments matching that schema. Supply a stable ` + "`request_id`" + ` for exact retries.
4. Set resume_on_success=true only when unfinished work should continue after this operation succeeds and you intend to end this turn immediately. Omit it for a final handoff, notification, or when no follow-on work remains. If end_turn is true, end this turn without polling or further actions; LCR will resume the exact waiting session with the result if it remains eligible. New input, stop, replacement, or host restart cancels that continuation. Otherwise, a successful proposal does not mean the action ran. When automatic_delivery is true, a saved permission already covers this action: do not ask for confirmation; continue independent authorized work. When requires_new_user_turn is true, stop the turn, tell the user what needs confirmation, and do not poll. Other requests require confirmation unless covered by a saved scoped permission. Permissions are granted only by the operator in LCR and managed with /collab. They never expand the user's task scope.
5. If you did not request automatic continuation, for automatic delivery or on a later user turn after confirmation, call ` + "`get_control_operation`" + ` with the returned operation id to read the confirmed result.

Never claim that a proposed action completed until ` + "`get_control_operation`" + ` reports a terminal result. Do not bypass this confirmation path with shell commands, direct database edits, or another tool.

If ` + "`get_control_operation`" + ` reports that an operation was canceled or failed, stop that turn and report the result. Do not retry it or continue with later write or external-action steps from the same requested workflow, even if those steps appear separately authorized. Wait for a new user turn before creating a fresh proposal.
`

const shadowRuntimeBrowserAttentionMarkdown = `
- For sign-in use sign_in_key with a stable unique key and a single managed tab. This shows the tab and creates the sign-in card. Never substitute an ordinary card or assume a later message confirms sign-in.
- Call ` + "`request_browser_attention`" + ` with a short user-facing ` + "`message`" + ` after Playwright has navigated to an exact page that needs login, MFA, consent, CAPTCHA, or another human-only browser step. Include the current page URL without credentials or sensitive parameters. ` + browserHandoffInstruction + ` After it succeeds, stop the current turn and wait for a new user message before using any more tools. This lets Little Control Room show its browser-attention dialog for the same managed browser context.
- Call ` + "`restart_browser`" + ` when Playwright reports that the browser is already in use or keeps failing after ` + "`browser_close`" + `. It closes only this session's browser (or one whose owner is gone) and keeps the profile's logins; never kill browser processes from the shell.
`

const shadowRuntimeSkillMarkdownFooter = `
Do not use shell backgrounding, ad-hoc port hopping, or a bounded terminal command for dev servers/watchers when the runtime MCP tools are available.

## Project TODO capture

When ` + "`list_project_todos`" + ` and ` + "`add_project_todo`" + ` are available, follow the TODO-capture mode in the MCP server instructions:

- TODO scope is the repository resolved by Little Control Room, not the current worktree. The tools intentionally provide no project-path override.
- Call ` + "`list_project_todos`" + ` first and compare the proposed item with every open TODO for semantic duplicates.
- Pass that list call's exact ` + "`review_revision`" + ` to ` + "`add_project_todo`" + `.
- Capture only a direct user request unless the server explicitly permits ` + "`clear_deferral`" + `, and use that only for an unambiguous user decision to postpone concrete work.
- Never capture your own suggestion, inference, code comment, or tool output. Ask when the user's intent is unclear.
- Tell the user whether the item was created, already existed, or must be reconsidered because the TODO list changed.
`

func shadowRuntimeSkillMarkdown(browserAttentionAvailable bool) string {
	text := shadowRuntimeSkillMarkdownBase
	if browserAttentionAvailable {
		text += shadowRuntimeBrowserAttentionMarkdown
	}
	return text + shadowRuntimeSkillMarkdownFooter
}

const codexRMGuardRuleFilename = "lcroom-guarded-rm.rules"

const codexRMGuardExecPolicy = `# Managed by Little Control Room.
# Named rm is validated by the PATH-pinned Little Control Room shim so it can
# permit non-recursive file removal and tightly scoped /tmp cleanup. Keep
# executable paths that bypass that shim forbidden.
prefix_rule(
    pattern = [["/bin/rm", "/usr/bin/rm"]],
    decision = "forbidden",
    justification = "Little Control Room requires named rm commands to pass through its guarded PATH. Use plain rm file.txt for non-recursive file removal, rm -rf /tmp/<name> for temporary cleanup, or ask the user to run other intentional directory cleanup manually.",
    match = ["/bin/rm -fr build", "/usr/bin/rm -rf /tmp/example"],
    not_match = ["rm file.txt", "rm -rf /tmp/example", "rmdir empty-dir"],
)

prefix_rule(
    pattern = [["command", "builtin", "exec", "nohup", "sudo", "env", "/usr/bin/env"], ["rm", "/bin/rm", "/usr/bin/rm"]],
    decision = "forbidden",
    justification = "Little Control Room disables wrapped rm commands because they may bypass its guarded PATH. Use plain rm file.txt for non-recursive file removal, rm -rf /tmp/<name> for temporary cleanup, or ask the user to run other intentional directory cleanup manually.",
    match = ["command rm file.txt", "sudo /bin/rm -rf build", "env rm -rf /tmp/example"],
    not_match = ["command echo rm", "sudo echo rm", "env MODE=rm echo ok"],
)
`

const codexRMGuardShim = `#!/bin/sh
block_rm() {
    printf '%s\n' 'Blocked by Little Control Room: recursive rm is disabled except for recursive forced cleanup of validated /tmp descendants.' >&2
    printf '%s\n' 'Use plain rm file.txt for non-recursive file removal, rm -rf /tmp/<name> for temporary cleanup, or ask the user to run other intentional directory cleanup manually.' >&2
    exit 126
}

run_system_rm() {
    if [ -x /bin/rm ]; then
        exec /bin/rm "$@"
    fi
    if [ -x /usr/bin/rm ]; then
        exec /usr/bin/rm "$@"
    fi
    printf '%s\n' 'Little Control Room could not find the system rm executable.' >&2
    exit 127
}

tmp_root=$(
    CDPATH=
    cd -P /tmp 2>/dev/null && pwd -P
) || block_rm

is_safe_tmp_target() {
    target=$1

    # Require an absolute child spelled through /tmp. Do not allow /tmp itself,
    # trailing slashes, or dot components that make the intended target unclear.
    case "$target" in
        /tmp/?*) ;;
        *) return 1 ;;
    esac
    case "$target" in
        */) return 1 ;;
    esac
    relative=${target#/tmp/}
    case "/$relative/" in
        */./*|*/../*) return 1 ;;
    esac

    # rm does not follow a final symlink, so validate the nearest existing
    # parent. Resolving it physically prevents a symlinked parent from escaping
    # the canonical /tmp tree and still permits a nonexistent final target.
    parent=${target%/*}
    while [ ! -e "$parent" ] && [ ! -L "$parent" ]; do
        next_parent=${parent%/*}
        if [ -z "$next_parent" ]; then
            next_parent=/
        fi
        if [ "$next_parent" = "$parent" ]; then
            return 1
        fi
        parent=$next_parent
    done
    if [ ! -d "$parent" ]; then
        return 1
    fi
    canonical_parent=$(
        CDPATH=
        cd -P "$parent" 2>/dev/null && pwd -P
    ) || return 1
    case "$canonical_parent" in
        "$tmp_root"|"$tmp_root"/*) return 0 ;;
        *) return 1 ;;
    esac
}

recursive=0
force=0
scan_options=1
target_count=0
safe_targets=1
for arg
do
    if [ "$scan_options" -eq 1 ]; then
        case "$arg" in
            --)
                scan_options=0
                continue
                ;;
            --r|--re|--rec|--recu|--recur|--recurs|--recursi|--recursiv|--recursive|--recursive=*)
                recursive=1
                continue
                ;;
            --force)
                force=1
                continue
                ;;
            --*)
                continue
                ;;
            -?*)
                flags=${arg#-}
                case "$flags" in *r*|*R*) recursive=1 ;; esac
                case "$flags" in *f*) force=1 ;; esac
                continue
                ;;
        esac
    fi
    target_count=$((target_count + 1))
    if ! is_safe_tmp_target "$arg"; then
        safe_targets=0
    fi
done

if [ "$recursive" -eq 0 ]; then
    run_system_rm "$@"
fi

if [ "$force" -ne 1 ] || [ "$target_count" -eq 0 ] || [ "$safe_targets" -ne 1 ]; then
    block_rm
fi

run_system_rm "$@"
`

func prepareCodexHomeOverlay(dataDir, requestedHome string) (string, error) {
	return prepareCodexHomeOverlayForLaunch(dataDir, requestedHome, true, true)
}

func prepareCodexHomeOverlayWithOptions(dataDir, requestedHome string, shadowSkills bool) (string, error) {
	return prepareCodexHomeOverlayForLaunch(dataDir, requestedHome, shadowSkills, shadowSkills)
}

func prepareCodexHomeOverlayForLaunch(dataDir, requestedHome string, shadowPlaywright, shadowRuntime bool) (string, error) {
	sourceHome, err := effectiveCodexHome(requestedHome)
	if err != nil {
		return "", err
	}

	overlayRoot, err := appfs.CreateInternalWorkspace(dataDir, "lcroom-codex-home-*")
	if err != nil {
		return "", fmt.Errorf("create codex home overlay: %w", err)
	}
	if err := populateCodexHomeOverlay(overlayRoot, sourceHome, shadowPlaywright, shadowRuntime); err != nil {
		_ = os.RemoveAll(overlayRoot)
		return "", err
	}
	return overlayRoot, nil
}

func populateCodexHomeOverlay(overlayRoot, sourceHome string, shadowPlaywright, shadowRuntime bool) error {
	if err := os.MkdirAll(overlayRoot, 0o700); err != nil {
		return fmt.Errorf("mkdir codex overlay root: %w", err)
	}
	if err := mirrorCodexHomeEntries(overlayRoot, sourceHome, shadowPlaywright || shadowRuntime); err != nil {
		return err
	}
	if shadowPlaywright || shadowRuntime {
		if err := installEmbeddedSkillOverrides(overlayRoot, sourceHome, shadowPlaywright, shadowRuntime); err != nil {
			return err
		}
	}
	if err := installCodexRMGuard(overlayRoot, sourceHome); err != nil {
		return err
	}
	return nil
}

func mirrorCodexHomeEntries(overlayRoot, sourceHome string, shadowSkills bool) error {
	// The first rollout must survive disposal of this launch's overlay.
	if err := os.MkdirAll(filepath.Join(sourceHome, "sessions"), 0o700); err != nil {
		return fmt.Errorf("prepare persistent Codex sessions: %w", err)
	}
	entries, err := os.ReadDir(sourceHome)
	if err != nil {
		return fmt.Errorf("read codex home: %w", err)
	}
	for _, entry := range entries {
		name := strings.TrimSpace(entry.Name())
		if name == "" || name == "bin" || name == "rules" || (shadowSkills && name == "skills") {
			continue
		}
		sourcePath := filepath.Join(sourceHome, name)
		targetPath := filepath.Join(overlayRoot, name)
		if err := os.Symlink(sourcePath, targetPath); err != nil {
			return fmt.Errorf("symlink %s: %w", name, err)
		}
	}
	return nil
}

func installCodexRMGuard(overlayRoot, sourceHome string) error {
	overlayRulesDir := filepath.Join(overlayRoot, "rules")
	if err := os.MkdirAll(overlayRulesDir, 0o700); err != nil {
		return fmt.Errorf("mkdir overlay rules dir: %w", err)
	}

	sourceRulesDir := filepath.Join(sourceHome, "rules")
	sourceEntries, err := os.ReadDir(sourceRulesDir)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read source rules dir: %w", err)
	}
	for _, entry := range sourceEntries {
		name := strings.TrimSpace(entry.Name())
		if name == "" || name == codexRMGuardRuleFilename {
			continue
		}
		if err := os.Symlink(filepath.Join(sourceRulesDir, name), filepath.Join(overlayRulesDir, name)); err != nil {
			return fmt.Errorf("symlink rule %s: %w", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(overlayRulesDir, codexRMGuardRuleFilename), []byte(codexRMGuardExecPolicy), 0o600); err != nil {
		return fmt.Errorf("write guarded rm execpolicy: %w", err)
	}

	overlayBinDir := filepath.Join(overlayRoot, "bin")
	if err := os.MkdirAll(overlayBinDir, 0o700); err != nil {
		return fmt.Errorf("mkdir overlay bin dir: %w", err)
	}
	sourceBinDir := filepath.Join(sourceHome, "bin")
	sourceBinEntries, err := os.ReadDir(sourceBinDir)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read source bin dir: %w", err)
	}
	for _, entry := range sourceBinEntries {
		name := strings.TrimSpace(entry.Name())
		if name == "" || name == "rm" {
			continue
		}
		if err := os.Symlink(filepath.Join(sourceBinDir, name), filepath.Join(overlayBinDir, name)); err != nil {
			return fmt.Errorf("symlink bin entry %s: %w", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(overlayBinDir, "rm"), []byte(codexRMGuardShim), 0o755); err != nil {
		return fmt.Errorf("write guarded rm shim: %w", err)
	}
	return nil
}

func installEmbeddedSkillOverrides(overlayRoot, sourceHome string, shadowPlaywright, shadowRuntime bool) error {
	overlaySkillsDir := filepath.Join(overlayRoot, "skills")
	if err := os.MkdirAll(overlaySkillsDir, 0o700); err != nil {
		return fmt.Errorf("mkdir overlay skills dir: %w", err)
	}

	sourceSkillsDir := filepath.Join(sourceHome, "skills")
	sourceEntries, err := os.ReadDir(sourceSkillsDir)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read source skills dir: %w", err)
	}
	for _, entry := range sourceEntries {
		name := strings.TrimSpace(entry.Name())
		if name == "" || (shadowPlaywright && name == "playwright") || (shadowRuntime && name == "runtime") {
			continue
		}
		sourcePath := filepath.Join(sourceSkillsDir, name)
		targetPath := filepath.Join(overlaySkillsDir, name)
		if err := os.Symlink(sourcePath, targetPath); err != nil {
			return fmt.Errorf("symlink skill %s: %w", name, err)
		}
	}

	browserAttentionAvailable := shadowPlaywright && shadowRuntime
	if shadowPlaywright {
		overlayPlaywrightDir := filepath.Join(overlaySkillsDir, "playwright")
		overlayScriptsDir := filepath.Join(overlayPlaywrightDir, "scripts")
		if err := os.MkdirAll(overlayScriptsDir, 0o700); err != nil {
			return fmt.Errorf("mkdir overlay playwright scripts dir: %w", err)
		}
		if err := os.WriteFile(filepath.Join(overlayPlaywrightDir, "SKILL.md"), []byte(shadowPlaywrightSkillMarkdown(browserAttentionAvailable)), 0o644); err != nil {
			return fmt.Errorf("write overlay Playwright SKILL.md: %w", err)
		}
		if err := os.WriteFile(filepath.Join(overlayScriptsDir, "playwright_cli.sh"), []byte(shadowPlaywrightWrapperScript), 0o755); err != nil {
			return fmt.Errorf("write overlay Playwright wrapper: %w", err)
		}
	}
	if shadowRuntime {
		overlayRuntimeDir := filepath.Join(overlaySkillsDir, "runtime")
		if err := os.MkdirAll(overlayRuntimeDir, 0o700); err != nil {
			return fmt.Errorf("mkdir overlay runtime skill dir: %w", err)
		}
		if err := os.WriteFile(filepath.Join(overlayRuntimeDir, "SKILL.md"), []byte(shadowRuntimeSkillMarkdown(browserAttentionAvailable)), 0o644); err != nil {
			return fmt.Errorf("write overlay runtime SKILL.md: %w", err)
		}
	}
	return nil
}

func effectiveCodexHome(requestedHome string) (string, error) {
	if trimmed := strings.TrimSpace(requestedHome); trimmed != "" {
		return codexstate.ResolveHomeRoot(trimmed), nil
	}
	if envHome := strings.TrimSpace(os.Getenv("CODEX_HOME")); envHome != "" {
		return codexstate.ResolveHomeRoot(envHome), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home: %w", err)
	}
	return codexstate.ResolveHomeRoot(filepath.Join(home, ".codex")), nil
}

func shouldShadowPlaywrightSkill(policy browserctl.Policy) bool {
	return !policy.Normalize().UsesLegacyLaunchBehavior()
}

func shouldShadowRuntimeSkill(req LaunchRequest) bool {
	_, _, ok := runtimeMCPCommand(req)
	return ok
}

func shouldPrepareEmbeddedSkillOverlay(req LaunchRequest) bool {
	return shouldShadowPlaywrightSkill(req.PlaywrightPolicy) || shouldShadowRuntimeSkill(req)
}

func withEnvOverride(base []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(base)+1)
	for _, entry := range base {
		if strings.HasPrefix(entry, prefix) {
			continue
		}
		out = append(out, entry)
	}
	out = append(out, key+"="+value)
	return out
}

func withPathPrefix(base []string, pathPrefix string) []string {
	pathPrefix = strings.TrimSpace(pathPrefix)
	if pathPrefix == "" {
		return base
	}
	pathValue := os.Getenv("PATH")
	for _, entry := range base {
		if strings.HasPrefix(entry, "PATH=") {
			pathValue = strings.TrimPrefix(entry, "PATH=")
		}
	}
	if strings.TrimSpace(pathValue) == "" {
		return withEnvOverride(base, "PATH", pathPrefix)
	}
	return withEnvOverride(base, "PATH", pathPrefix+string(os.PathListSeparator)+pathValue)
}

func applyCodexRMGuardEnvironment(cmd *exec.Cmd, overlayRoot string) {
	if cmd == nil {
		return
	}
	guardBin := filepath.Join(overlayRoot, "bin")
	cmd.Env = withPathPrefix(cmd.Env, guardBin)
	guardedPath := envValue(cmd.Env, "PATH")
	if guardedPath == "" {
		return
	}
	// Codex applies shell_environment_policy.set after loading its login-shell
	// snapshot. The explicit override keeps the guard first even when a user's
	// shell profile rewrites PATH during startup.
	cmd.Args = append(cmd.Args, "-c", "shell_environment_policy.set.PATH="+strconv.Quote(guardedPath))
}

func envValue(env []string, key string) string {
	prefix := key + "="
	for i := len(env) - 1; i >= 0; i-- {
		if strings.HasPrefix(env[i], prefix) {
			return strings.TrimPrefix(env[i], prefix)
		}
	}
	return ""
}
