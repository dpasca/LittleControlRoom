package helpmeta

import (
	"sort"
	"strings"

	"lcroom/internal/codexslash"
	"lcroom/internal/commands"
	"lcroom/internal/control"
	"lcroom/internal/slashcmd"
)

type TopicKind string

const (
	TopicKindCommand    TopicKind = "command"
	TopicKindCapability TopicKind = "capability"
	TopicKindWorkflow   TopicKind = "workflow"
	TopicKindKeybinding TopicKind = "keybinding"
	TopicKindSetting    TopicKind = "setting"
	TopicKindState      TopicKind = "state_signal"
)

type Surface string

const (
	SurfaceMainTUI          Surface = "main_tui"
	SurfaceEmbeddedEngineer Surface = "embedded_engineer"
	SurfaceChat             Surface = "chat"
	SurfaceControl          Surface = "control"
)

type Topic struct {
	ID          string                   `json:"id"`
	Kind        TopicKind                `json:"kind"`
	Surface     Surface                  `json:"surface"`
	Title       string                   `json:"title"`
	Summary     string                   `json:"summary"`
	Usage       []string                 `json:"usage,omitempty"`
	ManualSteps []string                 `json:"manual_steps,omitempty"`
	CanDoVia    []control.CapabilityName `json:"can_do_via,omitempty"`
	Related     []string                 `json:"related,omitempty"`
	SourceRefs  []string                 `json:"source_refs,omitempty"`
}

func Topics() []Topic {
	topics := make([]Topic, 0, len(commands.Specs())+len(codexslash.Specs())+len(control.Capabilities())+len(CuratedTopics()))
	topics = append(topics, MainCommandTopics()...)
	topics = append(topics, EmbeddedCommandTopics()...)
	topics = append(topics, ControlCapabilityTopics()...)
	topics = append(topics, CuratedTopics()...)
	sortTopics(topics)
	return cloneTopics(topics)
}

func TopicByID(id string) (Topic, bool) {
	id = strings.TrimSpace(id)
	if id == "" {
		return Topic{}, false
	}
	for _, topic := range Topics() {
		if topic.ID == id {
			return topic, true
		}
	}
	return Topic{}, false
}

func TopicsByKind(kind TopicKind) []Topic {
	kind = TopicKind(strings.TrimSpace(string(kind)))
	if kind == "" {
		return nil
	}
	var out []Topic
	for _, topic := range Topics() {
		if topic.Kind == kind {
			out = append(out, topic)
		}
	}
	return out
}

func MainCommandTopics() []Topic {
	return commandTopics(SurfaceMainTUI, "commands.Specs", commands.Specs())
}

func EmbeddedCommandTopics() []Topic {
	return commandTopics(SurfaceEmbeddedEngineer, "codexslash.Specs", codexslash.Specs())
}

func ControlCapabilityTopics() []Topic {
	capabilities := control.Capabilities()
	topics := make([]Topic, 0, len(capabilities))
	for _, capability := range capabilities {
		name := strings.TrimSpace(string(capability.Name))
		if name == "" {
			continue
		}
		topic := Topic{
			ID:          CapabilityTopicID(capability.Name),
			Kind:        TopicKindCapability,
			Surface:     SurfaceControl,
			Title:       name,
			Summary:     strings.TrimSpace(capability.Description),
			Usage:       []string{name},
			ManualSteps: capabilityManualSteps(capability),
			CanDoVia:    []control.CapabilityName{capability.Name},
			Related:     capabilityRelatedTopics(capability),
			SourceRefs:  []string{"control.Capabilities"},
		}
		topics = append(topics, topic)
	}
	sortTopics(topics)
	return cloneTopics(topics)
}

func CuratedTopics() []Topic {
	return cloneTopics([]Topic{
		{
			ID:   TopicID(SurfaceMainTUI, TopicKindWorkflow, "agent-integrations"),
			Kind: TopicKindWorkflow, Surface: SurfaceMainTUI,
			Title:   "Manage agent skills, MCP connections, and plugins",
			Summary: "Ask Help Chat or any embedded engineer to inspect and propose integration changes for an explicit agent and user/project scope, or use /skills (alias /integrations). All changes and MCP probes require confirmation. Saved configuration is not proof of running-session tool availability.",
			Usage:   []string{"/skills", "/integrations", "/reconnect"},
			ManualSteps: []string{
				"Open /skills; Tab changes kind, p changes agent, and s changes scope.",
				"Use a to add/install, Space to toggle, d to remove, or t to check an MCP. Enter reviews/confirms; Esc cancels. v shows the last result and recovery paths.",
				"Alternatively ask Chat or an engineer to discover integrations.list / integrations.catalog and propose integrations.manage with the inspected revision.",
				"Use environment-variable names for credentials. Native authentication and project trust remain separate steps. Reconnect affected engineers with /reconnect when idle.",
				"Codex and Claude support native plugin installers; OpenCode plugins are inspected only. LCAgent supports skills but not arbitrary configurable MCP servers.",
			},
			CanDoVia:   []control.CapabilityName{control.CapabilityIntegrationsManage},
			Related:    []string{CommandTopicID(SurfaceMainTUI, "skills"), CapabilityTopicID(control.CapabilityIntegrationsManage)},
			SourceRefs: []string{"docs/agent_integrations.md", "tui.skills_dialog", "integrations.Manager"},
		},
		{
			ID:   TopicID(SurfaceChat, TopicKindWorkflow, "chat-history"),
			Kind: TopicKindWorkflow, Surface: SurfaceChat,
			Title:   "Browse saved Chat history",
			Summary: "Inside Chat, use /sessions to browse saved conversations or /sessions <session-id> to open one directly. History source links in replies open the saved Markdown transcript.",
			Usage:   []string{"/sessions", "/sessions <session-id>", "/log"},
			ManualSteps: []string{
				"Open Chat with the backtick key or /chat, then type /sessions and press Enter.",
				"Choose a conversation with Up/Down and press Enter to open it. Esc closes the picker.",
				"Wait for an active reply to finish, or stop it with Ctrl+C, before switching history.",
				"Use /log inside Chat to read saved work receipts. /new starts a fresh conversation and preserves earlier sessions.",
			},
			SourceRefs: []string{"boss.openHelpChatSessions", "boss.session_store", "boss.session_picker"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindKeybinding, "chat"),
			Kind:    TopicKindKeybinding,
			Surface: SurfaceMainTUI,
			Title:   "Open Chat",
			Summary: "Use /chat or the backtick key to open the active Chat overlay.",
			Usage:   []string{"/chat", "`"},
			ManualSteps: []string{
				"Press ` from the main project list to open or hide Chat.",
				"Run /chat from the slash-command palette to open Chat.",
				"Press Esc or ` to hide Chat.",
			},
			Related:    []string{CommandTopicID(SurfaceMainTUI, "chat")},
			SourceRefs: []string{"tui.updateNormalMode", "tui.dispatchCommand", "tui.renderHelpChatOverlay"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindKeybinding, "project-todos"),
			Kind:    TopicKindKeybinding,
			Surface: SurfaceMainTUI,
			Title:   "Open a project's TODO list",
			Summary: "Press t on the selected project, or run /todo, to open that project's TODO dialog.",
			Usage:   []string{"t", "/todo"},
			ManualSteps: []string{
				"Select a project in the main list.",
				"Press t, or open the slash-command palette and run /todo.",
				"In the TODO dialog, use a to add, e to edit, space to mark done, c to start work, and Esc to close.",
				"In the TODO editor, Ctrl+S saves, Ctrl+Z undoes, and Ctrl+Y (or Alt+Z) redoes. Esc keeps a draft for this app session; a/e resumes it. Drafts do not survive an app restart.",
			},
			CanDoVia: []control.CapabilityName{control.CapabilityTodoAdd, control.CapabilityTodoComplete},
			Related: []string{
				CommandTopicID(SurfaceMainTUI, "todo"),
				CapabilityTopicID(control.CapabilityTodoAdd),
				CapabilityTopicID(control.CapabilityTodoComplete),
			},
			SourceRefs: []string{"tui.updateNormalMode", "tui.todoDialogLegendLine", "commands.Specs"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindWorkflow, "start-todo-work"),
			Kind:    TopicKindWorkflow,
			Surface: SurfaceMainTUI,
			Title:   "Start an engineer session from a TODO",
			Summary: "From the TODO dialog, start work on a TODO in the current project or in a dedicated TODO worktree, choosing Codex, OpenCode, Claude Code, or LCAgent.",
			Usage:   []string{"TODO dialog: c", "Start TODO dialog: Enter", "Start TODO dialog: w"},
			ManualSteps: []string{
				"Open the selected project's TODO list with t or /todo.",
				"Select a TODO and press c to open Start TODO.",
				"Choose the agent, optionally toggle a dedicated worktree with w, then press Enter to start the engineer session.",
				"If a pending TODO worktree row appears, press Enter to inspect its status or x to abort it.",
			},
			CanDoVia: []control.CapabilityName{control.CapabilityEngineerSendPrompt},
			Related: []string{
				TopicID(SurfaceMainTUI, TopicKindKeybinding, "project-todos"),
				CommandTopicID(SurfaceMainTUI, "todo"),
				CommandTopicID(SurfaceMainTUI, "codex"),
				CommandTopicID(SurfaceMainTUI, "opencode"),
				CommandTopicID(SurfaceMainTUI, "claude"),
				CommandTopicID(SurfaceMainTUI, "lcagent"),
				CapabilityTopicID(control.CapabilityEngineerSendPrompt),
			},
			SourceRefs: []string{"tui.todoDialogLegendLine", "tui.renderTodoCopyDialogOverlay", "tui.startTodoInProjectPath"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindWorkflow, "demo-recording"),
			Kind:    TopicKindWorkflow,
			Surface: SurfaceMainTUI,
			Title:   "Record a Little Control Room demo without restarting",
			Summary: "Start and stop rendered-view recording from the running LCR TUI with /record. LCR saves default recordings under its demo-recordings data directory and keeps the startup recording commands for scripted workflows.",
			Usage: []string{
				"/record",
				"/record start [recording.lcrdemo]",
				"/record stop",
				"/record status",
				"lcroom demo record [recording.lcrdemo]",
				"lcroom tui --demo-record <recording.lcrdemo>",
				"make tui-record",
			},
			ManualSteps: []string{
				"Run /record in the dashboard or an embedded engineer pane to start recording immediately; the REC badge stays visible while capture is active.",
				"Run /record stop to finalize the recording. Bare /record toggles between start and stop, and /record status reports the current path.",
				"Use /record start <recording.lcrdemo> for a custom destination; without a path LCR creates a timestamped recording under its demo-recordings data directory.",
				"For scripted launch-time capture, use lcroom demo record, lcroom tui --demo-record, or make tui-record. Exiting LCR also finalizes any active recording.",
			},
			Related: []string{
				CommandTopicID(SurfaceMainTUI, "record"),
				CommandTopicID(SurfaceMainTUI, "privacy"),
			},
			SourceRefs: []string{"tui.handleDemoRecordingCommand", "demorecord.Controller", "cli.runDemoRecord", "Makefile:tui-record", "docs/reference.md#demo-recordings"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-lanes"),
			Kind:    TopicKindWorkflow,
			Surface: SurfaceMainTUI,
			Title:   "Understand linked worktree lanes",
			Summary: "Linked worktrees are always shown below their repo root with an indented arrow marker.",
			ManualSteps: []string{
				"Find the repo root row in the project list.",
				"Read its linked worktrees directly below it; lanes stay visible without an expand or collapse control.",
				"Use the linked worktree row actions when you need merge, remove, or status operations.",
			},
			Related: []string{
				CommandTopicID(SurfaceMainTUI, "wt"),
				TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-restore-deleted-session"),
				TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-update-from-parent"),
				TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-merge-back"),
			},
			SourceRefs: []string{"tui.buildProjectRows", "tui.renderProjectList"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-restore-deleted-session"),
			Kind:    TopicKindWorkflow,
			Surface: SurfaceMainTUI,
			Title:   "Restore a deleted Codex worktree session",
			Summary: "Use /wt restore on a repository family to recreate a missing linked worktree from safe Git evidence and resume its globally stored Codex conversation.",
			Usage:   []string{"/wt restore", "/wt undelete"},
			ManualSteps: []string{
				"Select the repository root or any linked worktree in the same family.",
				"Run /wt restore and select a recorded Codex session whose former checkout is missing.",
				"Review any blocked reason; LCR will not overwrite a path, steal a branch checked out elsewhere, or guess a missing commit.",
				"Press Enter to recreate the exact worktree path, run its preparation profile, and resume the original Codex thread.",
			},
			Related: []string{
				CommandTopicID(SurfaceMainTUI, "wt"),
				TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-lanes"),
			},
			SourceRefs: []string{"tui.openWorktreeRestoreForSelection", "service.ListRestorableWorktreeSessions", "service.RestoreWorktreeSession", "commands.Specs"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindWorkflow, "clean-stale-worktrees"),
			Kind:    TopicKindWorkflow,
			Surface: SurfaceMainTUI,
			Title:   "Clean stale worktrees",
			Summary: "Use /clean to review and remove merged, clean worktrees inactive for more than 24 hours. Recorded sessions must have a completed turn assessed done; worktrees without a recorded session use their own Git activity for age.",
			Usage:   []string{"/clean"},
			ManualSteps: []string{
				"Run /clean from the dashboard or an embedded engineer pane. Every currently eligible worktree starts selected.",
				"Review the branch, parent, idle age, linked TODO, and whether an idle managed engineer session will close; press Space to unselect anything you want to keep.",
				"Press Enter to start. LCR freshly revalidates each selection and skips anything that became active, dirty, conflicted, unmerged, pinned, recent, waiting, or otherwise unsafe.",
				"Press Esc to cancel and close immediately. Reopen /clean for progress or the retained report; queued items are skipped and completed removals remain applied.",
				"Review the final removed/skipped/failed report. Close any apps named in process-use skips before retrying. Removed worktrees keep their Git branches and AI conversation history.",
			},
			Related: []string{
				CommandTopicID(SurfaceMainTUI, "clean"),
				CommandTopicID(SurfaceMainTUI, "wt"),
			},
			SourceRefs: []string{"tui.openStaleWorktreeCleanup", "service.AuditStaleWorktreeCleanup", "service.RevalidateStaleWorktreeCleanupCandidate", "service.FinalizeMergedWorktree", "commands.Specs"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindWorkflow, "codex-gc-session-storage"),
			Kind:    TopicKindWorkflow,
			Surface: SurfaceMainTUI,
			Title:   "Clean up old Codex and Claude Code sessions",
			Summary: "Use /session-gc to review Codex or Claude Code storage, review reclaimable space by cleanup mode, and explicitly confirm permanent deletion.",
			Usage:   []string{"/session-gc", "/codex-gc", "/claude-gc"},
			ManualSteps: []string{
				"Run /session-gc, choose Codex or Claude Code, and wait for the read-only audit. /codex-gc and /claude-gc open the same dialog with that provider selected. Periodic Codex audits are read-only by default.",
				"Choose Orphaned worktrees, Stale sessions, or (for Codex) Missing folders. Review the remove/keep counts, age and reclaimable size. Storage breakdown shows kept bytes and available native Codex commands.",
				"Press Space to toggle individual groups or a to select or deselect all, then Enter to open the irreversible-deletion warning.",
				"The review defaults to Back. Explicitly select Delete sessions permanently to proceed. LCR repeats the audit and deletes through Codex app-server or the Claude transcript-file backend, then verifies reclaimed bytes.",
				"While deletion runs, press b to use the rest of the TUI and reopen progress with /session-gc. Esc aborts the active request and skips queued groups; completed deletions remain permanent and are still verified.",
			},
			Related: []string{
				CommandTopicID(SurfaceMainTUI, "session-gc"),
				CommandTopicID(SurfaceMainTUI, "claude-gc"),
				CommandTopicID(SurfaceMainTUI, "codex-gc"),
				TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-restore-deleted-session"),
			},
			SourceRefs: []string{"tui.openCodexCleanup", "service.AuditSessionStorage", "service.AuditClaudeSessionStorage", "service.DeleteClaudeCleanupWorktree", "service.AuditCodexSessionStorage", "service.DeleteCodexCleanupWorktree", "codexapp.DeleteThreads", "commands.Specs"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-update-from-parent"),
			Kind:    TopicKindWorkflow,
			Surface: SurfaceMainTUI,
			Title:   "Update a linked worktree from its parent",
			Summary: "Select a clean linked worktree and use /wt update to merge its recorded parent branch into it without modifying the canonical checkout.",
			Usage:   []string{"/wt update"},
			ManualSteps: []string{
				"Select the linked worktree row under its repo family.",
				"Commit or discard changes, stop its runtime, and let any active engineer turn finish.",
				"Run /wt update to merge the recorded parent branch into the linked worktree; this does not fetch or pull a remote.",
				"If conflicts occur, resolve them in the linked worktree with /resolve or abort the merge before retrying.",
			},
			Related: []string{
				CommandTopicID(SurfaceMainTUI, "wt"),
				CommandTopicID(SurfaceMainTUI, "resolve"),
				TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-merge-back"),
				TopicID(SurfaceMainTUI, TopicKindWorkflow, "merge-conflict-recovery"),
			},
			SourceRefs: []string{"tui.updateWorktreeFromParentForSelection", "service.UpdateWorktreeFromParent", "commands.Specs"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-merge-back"),
			Kind:    TopicKindWorkflow,
			Surface: SurfaceMainTUI,
			Title:   "Merge a linked worktree back",
			Summary: "Select a linked worktree and use M or /wt merge to merge it back to its parent branch, with checks for dirty state, runtime activity, linked TODOs, and optional cleanup.",
			Usage:   []string{"M", "/wt merge"},
			ManualSteps: []string{
				"Select the linked worktree row under its repo family.",
				"Press M, or run /wt merge.",
				"Review the confirmation dialog; Little Control Room can stop the runtime, commit dirty worktree changes first, mark a linked TODO done, and remove the merged worktree after merge.",
				"If the merge is blocked by conflicts or dirty root state, resolve that Git state first, then refresh and retry.",
			},
			Related: []string{
				CommandTopicID(SurfaceMainTUI, "wt"),
				CommandTopicID(SurfaceMainTUI, "commit"),
				CommandTopicID(SurfaceMainTUI, "diff"),
				TopicID(SurfaceMainTUI, TopicKindWorkflow, "merge-conflict-recovery"),
			},
			SourceRefs: []string{"tui.worktreeFooterActions", "tui.openWorktreeMergeConfirmForSelection", "tui.mergeBackRulesSummary", "commands.Specs"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-remove-prune"),
			Kind:    TopicKindWorkflow,
			Surface: SurfaceMainTUI,
			Title:   "Remove or prune linked worktrees",
			Summary: "Use x or /wt remove on a linked worktree to remove it. On a root with orphaned folders, the same action offers strictly guarded .DS_Store-only cleanup. Use /wt prune to clean stale Git worktree registrations.",
			Usage:   []string{"x", "/wt remove", "/wt prune"},
			ManualSteps: []string{
				"Select a linked worktree and press x, or run /wt remove, to open the remove confirmation.",
				"Known task workspaces stay on their task rows, even when Git metadata is unavailable. Use /workspace on the selected task for read-only ownership, checkout health and historical handoff details.",
				"Use /trash to browse retained task workspaces and their cleanup dates. Normal retention does not raise attention; failed cleanup appears on its owning task. Enter inspects a retained workspace before any Delete Now action.",
				"On a repository root with orphaned checkout folders, x or /wt remove offers to delete only folders whose sole entry is one regular .DS_Store file; every other folder is kept.",
				"For a clean worktree linked to an open TODO, leave Mark linked TODO done enabled to complete the item before removing the checkout, even when its branch is not merged. Dirty force-removals leave this option disabled by default.",
				"If the selected row is a pending TODO worktree launch, x aborts the pending launch.",
				"Select a repo root or family and run /wt prune to clean stale Git worktree registrations.",
			},
			Related: []string{
				CommandTopicID(SurfaceMainTUI, "wt"),
				TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-lanes"),
			},
			SourceRefs: []string{"tui.updateNormalMode", "tui.worktreeFooterActions", "tui.openWorktreeRemoveConfirmForSelection", "commands.Specs"},
		},
		{
			ID:      TopicID(SurfaceMainTUI, TopicKindWorkflow, "merge-conflict-recovery"),
			Kind:    TopicKindWorkflow,
			Surface: SurfaceMainTUI,
			Title:   "Recover from merge conflicts",
			Summary: "When Little Control Room reports unresolved conflicts, use /resolve when available or resolve/abort the Git operation manually, then refresh before retrying commits or worktree merges.",
			Usage:   []string{"/resolve", "/diff", "/commit", "/refresh"},
			ManualSteps: []string{
				"Open /diff to inspect changed files and conflict markers when the project is dirty or conflicted.",
				"Use /resolve if the project exposes the resolve action; otherwise resolve or abort the Git merge/rebase/cherry-pick in the repository.",
				"Run /refresh after resolving the Git state so Little Control Room reloads repo status.",
				"Retry /commit, /wt update, or /wt merge only after the project no longer shows unresolved conflicts.",
			},
			Related: []string{
				CommandTopicID(SurfaceMainTUI, "resolve"),
				CommandTopicID(SurfaceMainTUI, "diff"),
				CommandTopicID(SurfaceMainTUI, "commit"),
				CommandTopicID(SurfaceMainTUI, "refresh"),
				TopicID(SurfaceMainTUI, TopicKindWorkflow, "worktree-merge-back"),
			},
			SourceRefs: []string{"tui.worktreeMergeReadiness", "tui.worktreeFooterActions", "commands.Specs"},
		},
	})
}

func CommandTopicID(surface Surface, name string) string {
	return strings.TrimSpace(string(surface)) + ".command." + normalizeTopicIDPart(name)
}

func CapabilityTopicID(name control.CapabilityName) string {
	return string(SurfaceControl) + ".capability." + normalizeTopicIDPart(string(name))
}

func TopicID(surface Surface, kind TopicKind, name string) string {
	return strings.TrimSpace(string(surface)) + "." + strings.TrimSpace(string(kind)) + "." + normalizeTopicIDPart(name)
}

func commandTopics(surface Surface, sourceRef string, specs []slashcmd.Spec) []Topic {
	topics := make([]Topic, 0, len(specs))
	for _, spec := range specs {
		if spec.Hidden {
			continue
		}
		name := strings.TrimSpace(spec.Name)
		usage := strings.TrimSpace(spec.Usage)
		if name == "" || usage == "" {
			continue
		}
		topics = append(topics, Topic{
			ID:          CommandTopicID(surface, name),
			Kind:        TopicKindCommand,
			Surface:     surface,
			Title:       usage,
			Summary:     strings.TrimSpace(spec.Summary),
			Usage:       []string{usage},
			ManualSteps: []string{"Run " + usage + "."},
			Related:     commandRelatedTopics(surface, name),
			SourceRefs:  []string{strings.TrimSpace(sourceRef)},
		})
	}
	sortTopics(topics)
	return cloneTopics(topics)
}

func commandRelatedTopics(surface Surface, name string) []string {
	switch surface {
	case SurfaceMainTUI:
		switch strings.TrimSpace(name) {
		case "codex", "new-codex", "opencode", "new-opencode", "claude", "new-claude", "lcagent", "new-lcagent":
			return []string{CommandTopicID(SurfaceEmbeddedEngineer, "new"), CommandTopicID(SurfaceEmbeddedEngineer, "sessions")}
		}
	case SurfaceEmbeddedEngineer:
		switch strings.TrimSpace(name) {
		case "help":
			return []string{CommandTopicID(SurfaceMainTUI, "help")}
		}
	}
	return nil
}

func capabilityManualSteps(capability control.Capability) []string {
	if capability.Confirmation == control.ConfirmationRequired {
		return []string{"Confirm the proposal before Little Control Room changes state or contacts an engineer session."}
	}
	return nil
}

func capabilityRelatedTopics(capability control.Capability) []string {
	switch capability.Name {
	case control.CapabilityEngineerSendPrompt:
		return []string{
			CommandTopicID(SurfaceMainTUI, "codex"),
			CommandTopicID(SurfaceMainTUI, "opencode"),
			CommandTopicID(SurfaceMainTUI, "claude"),
			CommandTopicID(SurfaceMainTUI, "lcagent"),
		}
	case control.CapabilityTodoAdd, control.CapabilityTodoComplete:
		return []string{CommandTopicID(SurfaceMainTUI, "todo")}
	case control.CapabilityGitPrepareCommit:
		return []string{CommandTopicID(SurfaceMainTUI, "commit")}
	case control.CapabilityWorktreeRemove:
		return []string{CommandTopicID(SurfaceMainTUI, "remove")}
	case control.CapabilitySettingsUpdate:
		return []string{CommandTopicID(SurfaceMainTUI, "settings"), CommandTopicID(SurfaceMainTUI, "setup")}
	case control.CapabilityProjectArchive, control.CapabilityScratchTaskArchive:
		return []string{CommandTopicID(SurfaceMainTUI, "archive"), CommandTopicID(SurfaceMainTUI, "unarchive"), CommandTopicID(SurfaceMainTUI, "remove")}
	default:
		return nil
	}
}

func normalizeTopicIDPart(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	value = strings.ReplaceAll(value, " ", "-")
	value = strings.ReplaceAll(value, "_", "-")
	return value
}

func sortTopics(topics []Topic) {
	sort.SliceStable(topics, func(i, j int) bool {
		if topics[i].Surface != topics[j].Surface {
			return topics[i].Surface < topics[j].Surface
		}
		if topics[i].Kind != topics[j].Kind {
			return topics[i].Kind < topics[j].Kind
		}
		return topics[i].ID < topics[j].ID
	})
}

func cloneTopics(topics []Topic) []Topic {
	out := make([]Topic, len(topics))
	for i, topic := range topics {
		out[i] = cloneTopic(topic)
	}
	return out
}

func cloneTopic(topic Topic) Topic {
	topic.Usage = append([]string(nil), topic.Usage...)
	topic.ManualSteps = append([]string(nil), topic.ManualSteps...)
	topic.CanDoVia = append([]control.CapabilityName(nil), topic.CanDoVia...)
	topic.Related = append([]string(nil), topic.Related...)
	topic.SourceRefs = append([]string(nil), topic.SourceRefs...)
	return topic
}
