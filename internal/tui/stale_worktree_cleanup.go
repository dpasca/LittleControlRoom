package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"lcroom/internal/browserctl"
	"lcroom/internal/codexapp"
	"lcroom/internal/model"
	"lcroom/internal/projectrun"
	"lcroom/internal/service"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const staleWorktreeCleanupTimeout = tuiWorktreeRemoveTimeout

const staleWorktreeCleanupSuccessStatusPrefix = "Stale worktree cleanup finished successfully:"

type staleWorktreeCleanupDialogState struct {
	WorkerMode      bool
	RecoveryBusy    bool
	PurgeConfirm    bool
	RecoveryMessage string
	ProgressMessage string
	StartedAt       time.Time
	ProgressAt      time.Time
	Context         context.Context
	Cancel          context.CancelFunc
	CancelRequested bool
	Backgrounded    bool
	Finalizing      bool
	Audit           service.StaleWorktreeCleanupAudit
	Selected        int
	ShowDetails     bool
	DetailOffset    int
	Chosen          map[string]bool
	Loading         bool
	Removing        bool
	Finished        bool
	Queue           []service.StaleWorktreeCleanupCandidate
	QueueIndex      int
	Results         []staleWorktreeCleanupResult
	HistoryRetries  map[string]staleWorktreeCleanupResult
	LiveExcluded    int
	ErrorMessage    string
}

type staleWorktreeCleanupResult struct {
	Candidate     service.StaleWorktreeCleanupCandidate
	Finalize      service.FinalizeMergedWorktreeResult
	ClosedSession bool
	SkippedReason string
	History       *service.RemovedWorktreeCodexHistory
	HistoryErr    error
	Err           error
}

type staleWorktreeCleanupAuditMsg struct {
	ctx   context.Context
	audit service.StaleWorktreeCleanupAudit
	err   error
}

type staleWorktreeCleanupRevalidateMsg struct {
	ctx       context.Context
	candidate service.StaleWorktreeCleanupCandidate
	reason    string
	err       error
}

type staleWorktreeCleanupRemoveMsg struct {
	ctx    context.Context
	result staleWorktreeCleanupResult
}

func (m Model) openStaleWorktreeCleanup() (tea.Model, tea.Cmd) {
	if dialog := m.staleWorktreeCleanup; dialog != nil {
		dialog.Backgrounded = false
		m.status = "Stale worktree cleanup reopened"
		return m, nil
	}
	m.staleWorktreeCleanup = &staleWorktreeCleanupDialogState{
		Chosen:  make(map[string]bool),
		Loading: true,
	}
	m.resetStaleWorktreeCleanupContext()
	m.status = "Auditing stale worktrees..."
	return m, m.loadStaleWorktreeCleanupAuditCmd()
}

func (m Model) staleWorktreeCleanupVisible() bool {
	return m.staleWorktreeCleanup != nil && !m.staleWorktreeCleanup.Backgrounded
}

func (m Model) staleWorktreeCleanupFinalizing(projectPath string) bool {
	dialog := m.staleWorktreeCleanup
	return dialog != nil && dialog.Finalizing && dialog.QueueIndex < len(dialog.Queue) &&
		normalizeProjectPath(dialog.Queue[dialog.QueueIndex].ProjectPath) == normalizeProjectPath(projectPath)
}

func (m Model) resetStaleWorktreeCleanupContext() {
	dialog := m.staleWorktreeCleanup
	if dialog.Cancel != nil {
		dialog.Cancel()
	}
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	dialog.Context, dialog.Cancel = context.WithCancel(parent)
}

func (m Model) staleWorktreeCleanupContext() context.Context {
	if m.staleWorktreeCleanup != nil && m.staleWorktreeCleanup.Context != nil {
		return m.staleWorktreeCleanup.Context
	}
	return context.Background()
}

func (m Model) loadStaleWorktreeCleanupAuditCmd() tea.Cmd {
	workerMode := m.staleWorktreeCleanup != nil && m.staleWorktreeCleanup.WorkerMode
	parent := m.staleWorktreeCleanupContext()
	svc := m.svc
	now := m.currentTime()
	return func() tea.Msg {
		if svc == nil {
			return staleWorktreeCleanupAuditMsg{ctx: parent, err: fmt.Errorf("service unavailable")}
		}
		ctx, cancel := context.WithTimeout(parent, tuiProjectActionTimeout)
		defer cancel()
		var audit service.StaleWorktreeCleanupAudit
		var err error
		if workerMode {
			audit, err = svc.AuditWorkerWorktreeCleanup(ctx, now)
		} else {
			audit, err = svc.AuditStaleWorktreeCleanup(ctx, now)
		}
		err = timeoutActionError(err, tuiProjectActionTimeout, "auditing stale worktrees")
		return staleWorktreeCleanupAuditMsg{ctx: parent, audit: audit, err: err}
	}
}

func (m Model) applyStaleWorktreeCleanupAudit(msg staleWorktreeCleanupAuditMsg) (tea.Model, tea.Cmd) {
	dialog := m.staleWorktreeCleanup
	if dialog == nil || msg.ctx != dialog.Context || !dialog.Loading {
		return m, nil
	}
	dialog.Loading = false
	if msg.err != nil {
		dialog.ErrorMessage = msg.err.Error()
		m.reportError("Stale worktree audit failed", msg.err, "")
		return m, nil
	}

	filtered := msg.audit.Candidates[:0]
	liveExcluded := 0
	for _, candidate := range msg.audit.Candidates {
		reason, provider := m.staleWorktreeCleanupLiveState(candidate.ProjectPath, candidate.RootProjectPath)
		if dialog.WorkerMode && provider != "" {
			reason = "an engineer session is still loaded"
		}
		if candidate.SkipReason == "" && reason != "" {
			liveExcluded++
			if !dialog.WorkerMode {
				continue
			}
			candidate.SkipReason = reason
		}
		filtered = append(filtered, candidate)
	}
	msg.audit.Candidates = filtered
	dialog.Audit = msg.audit
	dialog.Selected = 0
	dialog.LiveExcluded = liveExcluded
	dialog.Chosen = make(map[string]bool, len(filtered))
	for _, candidate := range filtered {
		dialog.Chosen[candidate.ProjectPath] = !dialog.WorkerMode
	}
	dialog.ErrorMessage = ""
	m.err = nil
	if len(filtered) == 0 {
		m.status = fmt.Sprintf("Stale worktree audit complete: no eligible worktrees (%d linked checked)", msg.audit.ScannedLinkedWorktrees)
		return m, nil
	}
	if dialog.WorkerMode {
		m.status = "Worker checkout audit ready. Select the exact checkouts to remove."
	} else {
		m.status = fmt.Sprintf("Stale worktree audit: %d eligible and selected", len(filtered))
	}
	return m, nil
}

// Keep the reviewed queue item stable until finalization. Worker checkout
// removal rechecks eligibility inside the service's Git write boundary.
func (m Model) staleWorktreeCleanupRevalidateCmd(candidate service.StaleWorktreeCleanupCandidate) tea.Cmd {
	parent := m.staleWorktreeCleanupContext()
	return func() tea.Msg {
		return staleWorktreeCleanupRevalidateMsg{ctx: parent, candidate: candidate, err: parent.Err()}
	}
}

func (m Model) applyStaleWorktreeCleanupRevalidate(msg staleWorktreeCleanupRevalidateMsg) (tea.Model, tea.Cmd) {
	dialog := m.staleWorktreeCleanup
	if dialog == nil || msg.ctx != dialog.Context || !dialog.Removing || dialog.QueueIndex >= len(dialog.Queue) {
		return m, nil
	}
	expected := dialog.Queue[dialog.QueueIndex]
	if normalizeProjectPath(expected.ProjectPath) != normalizeProjectPath(msg.candidate.ProjectPath) {
		return m, nil
	}
	result := staleWorktreeCleanupResult{Candidate: msg.candidate, Err: msg.err, SkippedReason: msg.reason}
	if dialog.CancelRequested {
		result.Err = nil
		result.SkippedReason = "cleanup canceled before removal"
	}
	if msg.candidate.WorkerTaskID != "" && result.SkippedReason == "" {
		result.SkippedReason, _ = m.staleWorktreeCleanupLiveState(msg.candidate.ProjectPath, msg.candidate.RootProjectPath)
	}
	if result.Err != nil || result.SkippedReason != "" {
		return m.applyStaleWorktreeCleanupRemove(staleWorktreeCleanupRemoveMsg{ctx: msg.ctx, result: result})
	}

	dialog.ProgressMessage = ""
	dialog.ProgressAt = m.currentTime()
	dialog.Finalizing = true
	pending := "Removing stale worktree…"
	if _, retrying := dialog.HistoryRetries[msg.candidate.ProjectPath]; retrying {
		pending = "Retrying Codex history cleanup…"
	}
	m.setPendingGitSummary(msg.candidate.ProjectPath, pending)
	m.setPendingGitSummary(msg.candidate.RootProjectPath, pending)
	m.status = fmt.Sprintf("Stale worktree cleanup %d/%d · %s · %s", dialog.QueueIndex, len(dialog.Queue), staleWorktreeCleanupCandidateName(msg.candidate), pending)
	return m, m.staleWorktreeCleanupFinalizeCmd(msg.candidate)
}

func (m Model) staleWorktreeCleanupFinalizeCmd(candidate service.StaleWorktreeCleanupCandidate) tea.Cmd {
	parent := m.staleWorktreeCleanupContext()
	svc := m.svc
	manager := m.codexManager
	runtimes := m.runtimeManager
	var previous staleWorktreeCleanupResult
	var historyOnly bool
	if m.staleWorktreeCleanup != nil {
		previous, historyOnly = m.staleWorktreeCleanup.HistoryRetries[candidate.ProjectPath]
	}
	return func() tea.Msg {
		result := staleWorktreeCleanupResult{Candidate: candidate}
		if err := parent.Err(); err != nil {
			result.SkippedReason = "cleanup canceled before removal"
			return staleWorktreeCleanupRemoveMsg{ctx: parent, result: result}
		}
		if svc == nil {
			result.Err = fmt.Errorf("service unavailable")
			return staleWorktreeCleanupRemoveMsg{ctx: parent, result: result}
		}

		ctx, cancel := context.WithTimeout(parent, staleWorktreeCleanupTimeout)
		defer cancel()
		if candidate.WorkerTaskID != "" {
			err := svc.RemoveReviewedWorkerWorktree(ctx, candidate, time.Now(), func() bool {
				_, loaded := managerSession(manager, candidate.ProjectPath)
				return manager == nil || loaded || staleWorktreeManagedRuntimeRunning(runtimes, candidate.ProjectPath)
			})
			var skipped *service.WorkerCleanupSkippedError
			if errors.As(err, &skipped) {
				result.SkippedReason = skipped.Reason
			} else {
				result.Err = timeoutActionError(err, staleWorktreeCleanupTimeout, "removing the reviewed worker checkout")
				result.Finalize.WorktreeRemoved = err == nil
			}
			return staleWorktreeCleanupRemoveMsg{ctx: parent, result: result}
		}
		if historyOnly {
			result = previous
		} else {
			if _, ok := managerSession(manager, candidate.ProjectPath); ok {
				result.ClosedSession, _ = closeIdleEmbeddedSessionForWorktree(manager, candidate.ProjectPath, true)
			}
			result.Finalize, result.Err = svc.FinalizeWorktreeRemoval(ctx, candidate.ProjectPath, service.FinalizeWorktreeRemovalOptions{
				MarkLinkedTodoDone: candidate.LinkedTodoID > 0 && !candidate.RecoveryResume,
			})
			result.Err = timeoutActionError(result.Err, staleWorktreeCleanupTimeout, "removing the stale worktree")
		}
		if result.Finalize.WorktreeRemoved {
			history, err := svc.CleanupRemovedWorktreeCodexHistory(ctx, candidate.ProjectPath, candidate.RootProjectPath, func() []string {
				return codexapp.LoadedSessionIDs(manager, codexapp.ProviderCodex)
			})
			if previous.History != nil {
				history.DeletedSessions += previous.History.DeletedSessions
				history.ReclaimedBytes += previous.History.ReclaimedBytes
			}
			result.History = &history
			result.HistoryErr = timeoutActionError(err, staleWorktreeCleanupTimeout, "cleaning the removed worktree's Codex history")
		}
		return staleWorktreeCleanupRemoveMsg{ctx: parent, result: result}
	}
}

func managerSession(manager *codexapp.Manager, projectPath string) (codexapp.Session, bool) {
	if manager == nil {
		return nil, false
	}
	return manager.Session(projectPath)
}

func staleWorktreeManagedRuntimeRunning(manager *projectrun.Manager, projectPath string) bool {
	if manager == nil {
		return false
	}
	for _, snapshot := range manager.SnapshotsForProject(projectPath) {
		if snapshot.Running {
			return true
		}
	}
	return false
}

func (m Model) applyStaleWorktreeCleanupRemove(msg staleWorktreeCleanupRemoveMsg) (tea.Model, tea.Cmd) {
	dialog := m.staleWorktreeCleanup
	if dialog == nil || msg.ctx != dialog.Context || !dialog.Removing || dialog.QueueIndex >= len(dialog.Queue) {
		return m, nil
	}
	expected := dialog.Queue[dialog.QueueIndex]
	if normalizeProjectPath(expected.ProjectPath) != normalizeProjectPath(msg.result.Candidate.ProjectPath) {
		return m, nil
	}
	if dialog.Finalizing {
		m.clearPendingGitSummary(expected.ProjectPath)
		m.clearPendingGitSummary(expected.RootProjectPath)
		dialog.Finalizing = false
		dialog.ProgressMessage = ""
	}
	var consumerScanCanceled *service.WorktreeConsumerScanCanceledError
	if dialog.CancelRequested && errors.As(msg.result.Err, &consumerScanCanceled) {
		msg.result.SkippedReason = consumerScanCanceled.Error()
		if msg.result.Finalize.LinkedTodoMarkedDone || msg.result.Finalize.LinkedTodoAlreadyDone {
			msg.result.SkippedReason += "; linked TODO is done"
		}
		msg.result.Err = nil
	}
	previous, historyOnly := dialog.HistoryRetries[expected.ProjectPath]
	if historyOnly && !msg.result.Finalize.WorktreeRemoved {
		// A canceled or failed retry must keep the directory-removal receipt.
		msg.result = previous
	}
	// Keep partial mutation failures visible; a cancellation before finalization
	// has a separate skipped result from the revalidation handler.
	dialog.Results = append(dialog.Results, msg.result)
	dialog.QueueIndex++
	if msg.result.ClosedSession && !historyOnly {
		m.dropCodexSnapshot(msg.result.Candidate.ProjectPath)
		if normalizeProjectPath(m.codexVisibleProject) == normalizeProjectPath(msg.result.Candidate.ProjectPath) {
			m.codexVisibleProject = ""
			m.codexInput.Blur()
		}
		if normalizeProjectPath(m.codexHiddenProject) == normalizeProjectPath(msg.result.Candidate.ProjectPath) {
			m.codexHiddenProject = ""
		}
	}
	if msg.result.Finalize.WorktreeRemoved && !historyOnly {
		m.applyRemovedProjectLocally(msg.result.Candidate.ProjectPath, msg.result.Candidate.RootProjectPath)
	}
	if msg.result.Err != nil {
		m.appendErrorLogEntry("Stale worktree cleanup failed", msg.result.Err, msg.result.Candidate.ProjectPath)
	}
	if msg.result.HistoryErr != nil {
		m.appendErrorLogEntry("Worktree removed; Codex history cleanup incomplete", msg.result.HistoryErr, msg.result.Candidate.ProjectPath)
	}

	if !dialog.CancelRequested && dialog.QueueIndex < len(dialog.Queue) {
		next := dialog.Queue[dialog.QueueIndex]
		m.status = fmt.Sprintf("Stale worktree cleanup %d/%d; checking %s...", dialog.QueueIndex, len(dialog.Queue), staleWorktreeCleanupCandidateName(next))
		return m, m.staleWorktreeCleanupRevalidateCmd(next)
	}

	if dialog.CancelRequested {
		for _, candidate := range dialog.Queue[dialog.QueueIndex:] {
			if previous, ok := dialog.HistoryRetries[candidate.ProjectPath]; ok {
				dialog.Results = append(dialog.Results, previous)
			} else {
				dialog.Results = append(dialog.Results, staleWorktreeCleanupResult{Candidate: candidate, SkippedReason: "cleanup canceled before removal"})
			}
		}
		dialog.QueueIndex = len(dialog.Queue)
	}
	if dialog.Cancel != nil {
		dialog.Cancel()
	}
	dialog.Removing = false
	dialog.Finished = true
	dialog.Selected = 0
	for i, result := range dialog.Results {
		if result.Err != nil || result.HistoryErr != nil {
			dialog.Selected = i
			break
		}
	}
	dialog.ShowDetails = false
	dialog.DetailOffset = 0
	removed, skipped, failed := staleWorktreeCleanupResultCounts(dialog.Results)
	m.status = staleWorktreeCleanupFinishedStatus(removed, skipped, failed)
	if _, _, incomplete := staleWorktreeHistoryTotals(dialog.Results); incomplete > 0 {
		m.status = fmt.Sprintf("Worktree cleanup: %d removed · %d with Codex history cleanup incomplete", removed, incomplete)
	}
	if dialog.CancelRequested {
		m.status = fmt.Sprintf("Stale worktree cleanup canceled: %d removed, %d skipped, %d failed; /clean opens the report", removed, skipped, failed)
	}
	return m, m.requestProjectInvalidationCmd(invalidateProjectStructure(""))
}

func staleWorktreeCleanupFinishedStatus(removed, skipped, failed int) string {
	if failed == 0 {
		return fmt.Sprintf("%s %d removed, %d skipped", staleWorktreeCleanupSuccessStatusPrefix, removed, skipped)
	}
	return fmt.Sprintf("Stale worktree cleanup finished: %d removed, %d skipped, %d failed", removed, skipped, failed)
}

func (m Model) updateStaleWorktreeCleanupMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	dialog := m.staleWorktreeCleanup
	if dialog == nil {
		return m, nil
	}
	if dialog.RecoveryBusy {
		return m, nil
	}
	if dialog.PurgeConfirm {
		if msg.String() == "esc" {
			dialog.PurgeConfirm = false
			return m, nil
		}
		if msg.String() == "y" {
			dialog.PurgeConfirm = false
			return m, m.staleRecoveryActionCmd("purge")
		}
		return m, nil
	}
	if dialog.Removing {
		if msg.String() == "b" || msg.String() == "B" {
			dialog.Backgrounded = true
			m.status = "Worktree cleanup continues in background; /clean reopens progress or abort controls"
			return m, nil
		}
		if msg.String() == "esc" && !dialog.CancelRequested {
			dialog.CancelRequested = true
			if dialog.Cancel != nil {
				dialog.Cancel()
			}
			m.status = "Stale worktree cleanup stopping; /clean reopens progress and results"
		}
		return m, nil
	}
	if dialog.Loading {
		if msg.String() == "esc" {
			if dialog.Cancel != nil {
				dialog.Cancel()
			}
			m.staleWorktreeCleanup = nil
			m.status = "Stale worktree audit closed; no worktrees were removed"
		}
		return m, nil
	}
	if !dialog.Finished && msg.String() == "v" && len(dialog.Audit.Recoveries) > 0 {
		dialog.Results = nil
		for _, r := range dialog.Audit.Recoveries {
			r := r
			dialog.Results = append(dialog.Results, staleWorktreeCleanupResult{Candidate: service.StaleWorktreeCleanupCandidate{ProjectPath: r.ProjectPath, RootProjectPath: r.RootPath, ProjectName: filepath.Base(r.ProjectPath)}, Finalize: service.FinalizeMergedWorktreeResult{WorktreeRemoved: r.Phase == "removed", Recovery: &r}})
		}
		dialog.Finished = true
		dialog.Selected = 0
		return m, nil
	}
	if dialog.Finished {
		switch msg.String() {
		case "s":
			dialog.Backgrounded = true
			return m.openCodexCleanup()
		case "v":
			return m, m.staleRecoveryActionCmd("review")
		case "o":
			return m, m.staleRecoveryActionCmd("restore")
		case "p":
			if len(dialog.Results) > 0 && dialog.Results[dialog.Selected].Finalize.Recovery != nil {
				dialog.PurgeConfirm = true
			}
			return m, nil
		case "esc", "enter":
			if dialog.Cancel != nil {
				dialog.Cancel()
			}
			m.staleWorktreeCleanup = nil
			m.status = "Cleanup report closed"
		case "up", "k":
			dialog.Selected = max(0, dialog.Selected-1)
			dialog.DetailOffset = 0
		case "down", "j":
			dialog.Selected = max(0, min(len(dialog.Results)-1, dialog.Selected+1))
			dialog.DetailOffset = 0
		case "d":
			dialog.ShowDetails = !dialog.ShowDetails
			dialog.DetailOffset = 0
		case "pgup", "ctrl+u":
			dialog.DetailOffset = max(0, dialog.DetailOffset-5)
		case "pgdown", "ctrl+d":
			// Clamp against rendered detail lines so repeated paging can always return.
			dialog.DetailOffset = min(max(0, staleWorktreeCleanupDetailLineCount(dialog, max(34, min(max(68, m.width-12), 108)-4))-1), dialog.DetailOffset+5)
		case "e":
			if len(dialog.Results) > 0 {
				return m.askStaleWorktreeCleanupEngineer(dialog.Results[dialog.Selected])
			}
		case "r":
			// Preserve successful receipts and retry only remaining worktrees. Each goes
			// through the same asynchronous revalidation and live-state checks as before.
			var kept []staleWorktreeCleanupResult
			dialog.Queue = nil
			dialog.HistoryRetries = make(map[string]staleWorktreeCleanupResult)
			for _, result := range dialog.Results {
				if !result.Finalize.WorktreeRemoved || result.HistoryErr != nil {
					dialog.Queue = append(dialog.Queue, result.Candidate)
					if result.Finalize.WorktreeRemoved {
						dialog.HistoryRetries[result.Candidate.ProjectPath] = result
					}
				} else {
					kept = append(kept, result)
				}
			}
			if len(dialog.Queue) == 0 {
				m.staleWorktreeCleanup = nil
				return m.openStaleWorktreeCleanup()
			}
			dialog.Results = kept
			dialog.QueueIndex = 0
			dialog.Finished = false
			dialog.Removing = true
			dialog.StartedAt = m.currentTime()
			dialog.ProgressAt = dialog.StartedAt
			dialog.CancelRequested = false
			dialog.ErrorMessage = ""
			m.resetStaleWorktreeCleanupContext()
			m.status = "Rechecking remaining worktrees before cleanup..."
			return m, m.staleWorktreeCleanupRevalidateCmd(dialog.Queue[0])
		}
		return m, nil
	}

	candidates := dialog.Audit.Candidates
	switch msg.String() {
	case "s":
		if len(candidates) == 0 {
			dialog.Backgrounded = true
			return m.openCodexCleanup()
		}
	case "esc":
		if dialog.Cancel != nil {
			dialog.Cancel()
		}
		m.staleWorktreeCleanup = nil
		m.status = "Stale worktree cleanup canceled; no worktrees were removed"
	case "w", "r":
		if msg.String() == "w" {
			dialog.WorkerMode = !dialog.WorkerMode
		}
		m.resetStaleWorktreeCleanupContext()
		dialog.Loading = true
		dialog.ErrorMessage = ""
		dialog.Chosen = make(map[string]bool)
		m.status = "Refreshing stale worktree audit..."
		return m, m.loadStaleWorktreeCleanupAuditCmd()
	case "up", "k":
		if len(candidates) > 0 {
			dialog.Selected = max(0, dialog.Selected-1)
		}
	case "down", "j":
		if len(candidates) > 0 {
			dialog.Selected = min(len(candidates)-1, dialog.Selected+1)
		}
	case "pgup", "ctrl+u":
		if len(candidates) > 0 {
			dialog.Selected = max(0, dialog.Selected-5)
		}
	case "pgdown", "ctrl+d":
		if len(candidates) > 0 {
			dialog.Selected = min(len(candidates)-1, dialog.Selected+5)
		}
	case "home", "g":
		dialog.Selected = 0
	case "end", "G":
		if len(candidates) > 0 {
			dialog.Selected = len(candidates) - 1
		}
	case " ":
		if len(candidates) > 0 {
			index := max(0, min(dialog.Selected, len(candidates)-1))
			candidate := candidates[index]
			if candidate.SkipReason == "" {
				dialog.Chosen[candidate.ProjectPath] = !dialog.Chosen[candidate.ProjectPath]
			}
		}
	case "enter":
		dialog.Queue = selectedStaleWorktreeCleanupCandidates(dialog)
		if len(dialog.Queue) == 0 {
			m.status = "Select at least one stale worktree before removing"
			return m, nil
		}
		m.resetStaleWorktreeCleanupContext()
		dialog.Removing = true
		dialog.StartedAt = m.currentTime()
		dialog.ProgressAt = dialog.StartedAt
		dialog.QueueIndex = 0
		dialog.Results = nil
		dialog.ErrorMessage = ""
		first := dialog.Queue[0]
		m.status = fmt.Sprintf("Stale worktree cleanup 0/%d; checking %s...", len(dialog.Queue), staleWorktreeCleanupCandidateName(first))
		return m, m.staleWorktreeCleanupRevalidateCmd(first)
	}
	return m, nil
}

func selectedStaleWorktreeCleanupCandidates(dialog *staleWorktreeCleanupDialogState) []service.StaleWorktreeCleanupCandidate {
	if dialog == nil {
		return nil
	}
	selected := make([]service.StaleWorktreeCleanupCandidate, 0, len(dialog.Audit.Candidates))
	for _, candidate := range dialog.Audit.Candidates {
		if candidate.SkipReason == "" && dialog.Chosen[candidate.ProjectPath] {
			selected = append(selected, candidate)
		}
	}
	return selected
}

func (m Model) staleWorktreeCleanupLiveState(projectPath, rootPath string) (string, codexapp.Provider) {
	for _, task := range m.openAgentTasks {
		if !agentTaskIsVisible(task) || !agentTaskHasCapability(task, "worktree.cleanup.recover") || normalizeProjectPath(task.OriginWorktreePath) != normalizeProjectPath(projectPath) {
			continue
		}
		if model.NormalizeAgentTaskStatus(task.Status) == model.AgentTaskStatusActive {
			return "a cleanup repair engineer is active", ""
		}
		if snapshot, ok := m.liveAgentTaskSnapshot(task); ok && staleWorktreeCleanupSessionBlockReason(snapshot, m.currentTime()) != "" {
			return "a cleanup repair engineer is active", ""
		}
	}

	if _, ok := m.pendingGitOperation(projectPath); ok {
		return "a Git action is in progress", ""
	}
	if _, ok := m.pendingGitOperation(rootPath); ok {
		return "a repository-family Git action is in progress", ""
	}
	if resolver, ok := m.mergeConflictResolverForProject(projectPath); ok && resolver.active() {
		return "a merge-conflict engineer is active", ""
	}
	for _, snapshot := range m.projectRuntimeSnapshots(projectPath) {
		if snapshot.Running {
			if snapshot.External {
				return "an external local runtime is active", ""
			}
			return "a managed runtime is active", ""
		}
	}
	if m.codexPendingOpen != nil && normalizeProjectPath(m.codexPendingOpen.projectPath) == normalizeProjectPath(projectPath) {
		return "an engineer session is opening", ""
	}
	if _, ok := m.todoPendingLaunchForProjectPath(projectPath); ok {
		return "a TODO worktree launch is still being prepared", ""
	}
	if snapshot, ok := m.liveCodexSnapshot(projectPath); ok {
		provider := embeddedProvider(snapshot)
		if reason := staleWorktreeCleanupSessionBlockReason(snapshot, m.currentTime()); reason != "" {
			return reason, ""
		}
		return "", provider
	}
	return "", ""
}

func staleWorktreeCleanupSessionBlockReason(snapshot codexapp.Snapshot, now time.Time) string {
	provider := embeddedProvider(snapshot).Label()
	if embeddedSessionBlocksProviderSwitch(snapshot) {
		return "the embedded " + provider + " session is active"
	}
	if snapshot.Goal != nil && snapshot.Goal.Status == codexapp.ThreadGoalStatusActive {
		return "the embedded " + provider + " session has an active goal"
	}
	if len(snapshot.BackgroundTasks) > 0 {
		return "the embedded " + provider + " session has background work"
	}
	switch snapshot.BrowserActivity.Normalize().State {
	case browserctl.SessionActivityStateActive:
		return "the embedded " + provider + " browser task is active"
	case browserctl.SessionActivityStateWaitingForUser:
		return "the embedded " + provider + " browser task is waiting for input"
	}
	if activityAt := embeddedSnapshotActivityAt(snapshot); !activityAt.IsZero() && !activityAt.Before(now.Add(-service.StaleWorktreeCleanupWindow)) {
		return "the embedded " + provider + " session was used within the last 24 hours"
	}
	return ""
}

func (m Model) staleWorktreeCleanupCandidate(project model.ProjectSummary) (service.StaleWorktreeCleanupCandidate, codexapp.Provider, bool) {
	candidate, _, ok := service.EvaluateStaleWorktreeCleanupCandidate(project, m.currentTime())
	if !ok {
		return service.StaleWorktreeCleanupCandidate{}, "", false
	}
	reason, idleProvider := m.staleWorktreeCleanupLiveState(candidate.ProjectPath, candidate.RootProjectPath)
	if reason != "" {
		return service.StaleWorktreeCleanupCandidate{}, "", false
	}
	return candidate, idleProvider, true
}

func (m Model) staleWorktreeCleanupCount(projects []model.ProjectSummary) int {
	count := 0
	for _, project := range projects {
		if _, _, ok := m.staleWorktreeCleanupCandidate(project); ok {
			count++
		}
	}
	return count
}

func staleWorktreeCleanupCandidateName(candidate service.StaleWorktreeCleanupCandidate) string {
	return firstNonEmptyString(candidate.WorkerTaskID, strings.TrimSpace(candidate.Branch), strings.TrimSpace(candidate.ProjectName), filepath.Base(candidate.ProjectPath), "worktree")
}

func staleWorktreeCleanupSummary(candidate service.StaleWorktreeCleanupCandidate, idleProvider codexapp.Provider, now time.Time) string {
	parts := []string{"merged", "clean", "idle " + formatCleanupAge(now, candidate.LastActivity)}
	if candidate.NoRecordedSession {
		parts = append(parts, "no recorded session; Git activity")
	}
	if idleProvider != "" {
		parts = append(parts, "idle "+idleProvider.Label()+" open")
	}
	return strings.Join(parts, " · ")
}

func staleWorktreeCleanupDetail(candidate service.StaleWorktreeCleanupCandidate, idleProvider codexapp.Provider, now time.Time) string {
	text := "stale — merged, clean, idle " + formatCleanupAge(now, candidate.LastActivity)
	if candidate.NoRecordedSession {
		text += "; no recorded session; age from Git activity"
	}
	if idleProvider != "" {
		text += "; idle " + idleProvider.Label() + " session will be closed"
	}
	return text
}

func staleWorktreeCleanupStyle() lipgloss.Style {
	return lipgloss.NewStyle().Foreground(lipgloss.Color("178")).Faint(true)
}

func staleWorktreeCleanupResultCounts(results []staleWorktreeCleanupResult) (int, int, int) {
	removed := 0
	skipped := 0
	failed := 0
	for _, result := range results {
		switch {
		case result.Finalize.WorktreeRemoved:
			removed++
		case result.SkippedReason != "":
			skipped++
		case result.Err != nil:
			failed++
		default:
			failed++
		}
	}
	return removed, skipped, failed
}

func (m Model) renderStaleWorktreeCleanupOverlay(body string, bodyW, bodyH int) string {
	dialog := m.staleWorktreeCleanup
	if !m.staleWorktreeCleanupVisible() {
		return body
	}
	panelW := min(max(68, bodyW-12), 108)
	panelInnerW := max(34, panelW-4)
	content := m.renderStaleWorktreeCleanupContent(dialog, panelInnerW, bodyH)
	panel := renderDialogPanel(panelW, panelInnerW, content)
	left := max(0, (bodyW-panelW)/2)
	top := max(0, (bodyH-lipgloss.Height(panel))/2)
	return overlayBlock(body, panel, bodyW, bodyH, left, top)
}

func (m Model) renderStaleWorktreeCleanupContent(dialog *staleWorktreeCleanupDialogState, width, bodyH int) string {
	lines := []string{commandPaletteTitleStyle.Render("Clean stale worktrees")}
	if len(dialog.Audit.Recoveries) > 0 {
		lines = append(lines, renderDialogAction("v", "review retained recoveries", navigateActionKeyStyle, navigateActionTextStyle))
	}
	if dialog.Loading {
		lines = append(lines,
			commandPaletteHintStyle.Render("Read-only audit: finding merged, clean linked worktrees idle for more than 24 hours."),
			"",
			commandPaletteHintStyle.Render(spinnerFrames[m.spinnerFrame%len(spinnerFrames)]+" Checking worktree and assessment state..."),
			"",
			renderDialogAction("Esc", "close", cancelActionKeyStyle, cancelActionTextStyle),
		)
		return strings.Join(lines, "\n")
	}
	if dialog.Finished {
		return renderStaleWorktreeCleanupResults(dialog, width, bodyH)
	}
	if dialog.Removing {
		return clampDialogContent(renderStaleWorktreeCleanupProgressAt(dialog, width, m.spinnerFrame, m.currentTime()), max(12, bodyH-4), 4, detailMutedStyle.Render("… path clipped to fit terminal …"))
	}

	policy := "Eligible worktrees are present, unpinned, merged into their recorded parent, conflict-free, clean, and unused for more than 24 hours. Recorded sessions must be assessed done with a completed turn; worktrees without a recorded session use Git activity for their age. Active turns, runtimes, and Git actions are excluded; idle managed sessions close immediately before removal."
	if dialog.WorkerMode {
		policy = "Select completed, accepted workers whose clean checkouts are integrated and idle. No worker is selected automatically."
	}
	lines = append(lines, renderWrappedDialogTextLines(commandPaletteHintStyle, width, policy)...)
	lines = append(lines, "")
	if dialog.Audit.RecoveryWarning != "" {
		lines = append(lines, renderWrappedDialogTextLines(detailWarningStyle, width, "Existing archive list unavailable: "+dialog.Audit.RecoveryWarning)...)
	}
	if dialog.ErrorMessage != "" {
		lines = append(lines,
			detailDangerStyle.Render("Audit failed"),
		)
		lines = append(lines, renderWrappedDialogTextLines(detailWarningStyle, width, dialog.ErrorMessage)...)
		lines = append(lines, "", renderDialogAction("r", "retry", navigateActionKeyStyle, navigateActionTextStyle)+"   "+renderDialogAction("Esc", "close", cancelActionKeyStyle, cancelActionTextStyle))
		return strings.Join(lines, "\n")
	}

	candidates := dialog.Audit.Candidates
	selected := selectedStaleWorktreeCleanupCandidates(dialog)
	eligible := 0
	for _, candidate := range candidates {
		if candidate.SkipReason == "" {
			eligible++
		}
	}
	lines = append(lines,
		detailField("Audit", fmt.Sprintf("%d checked · %d eligible · %d live excluded", dialog.Audit.ScannedLinkedWorktrees, eligible, dialog.LiveExcluded)),
		detailField("Selected", fmt.Sprintf("%d worktree%s", len(selected), pluralSuffix(len(selected)))),
		"",
	)
	if dialog.WorkerMode {
		lines[0] = commandPaletteTitleStyle.Render("Completed worker checkout review")
		lines = append(lines, detailField("Workers", fmt.Sprintf("%d checked · %d private or unavailable", dialog.Audit.ScannedLinkedWorktrees, dialog.Audit.PrivateExcluded)))
	}
	if len(candidates) == 0 {
		lines = append(lines,
			detailMutedStyle.Render("No worktrees are currently eligible for stale cleanup."),
			"",
			renderDialogAction("s", "free Codex space", commitActionKeyStyle, commitActionTextStyle),
			renderDialogAction("w", "switch checkout list", navigateActionKeyStyle, navigateActionTextStyle)+"   "+renderDialogAction("r", "audit again", navigateActionKeyStyle, navigateActionTextStyle)+"   "+renderDialogAction("Esc", "close", cancelActionKeyStyle, cancelActionTextStyle),
		)
		return strings.Join(lines, "\n")
	}

	if dialog.WorkerMode {
		candidate := candidates[max(0, min(dialog.Selected, len(candidates)-1))]
		detail := candidate.SkipReason
		if detail == "" {
			detail = "Eligible for this batch"
		}
		lines = append(lines, detailField("Task", candidate.WorkerTaskID))
		lines = append(lines, renderWrappedDialogTextLines(detailMutedStyle, width, "Path: "+candidate.ProjectPath)...)
		lines = append(lines, detailField("Cleanup", detail))
	}
	start, end := cleanupGroupWindow(dialog.Selected, len(candidates), bodyH)
	if start > 0 {
		lines = append(lines, commandPaletteHintStyle.Render(fmt.Sprintf("↑ %d more worktrees", start)))
	}
	for index := start; index < end; index++ {
		candidate := candidates[index]
		mark := "[ ]"
		if dialog.Chosen[candidate.ProjectPath] {
			mark = "[x]"
		}
		_, idleProvider := m.staleWorktreeCleanupLiveState(candidate.ProjectPath, candidate.RootProjectPath)
		summary := candidate.SkipReason
		if summary == "" {
			summary = staleWorktreeCleanupSummary(candidate, idleProvider, m.currentTime())
		}
		row := fmt.Sprintf("%s %s · %s", mark, staleWorktreeCleanupCandidateName(candidate), summary)
		style := commandPaletteRowStyle
		if index == dialog.Selected {
			style = commandPaletteSelectStyle
		}
		lines = append(lines, style.Render(truncateText(row, width)))
	}
	if end < len(candidates) {
		lines = append(lines, commandPaletteHintStyle.Render(fmt.Sprintf("↓ %d more worktrees", len(candidates)-end)))
	}

	if !dialog.WorkerMode {
		candidate := candidates[max(0, min(dialog.Selected, len(candidates)-1))]
		_, idleProvider := m.staleWorktreeCleanupLiveState(candidate.ProjectPath, candidate.RootProjectPath)
		gitLine := staleWorktreeCleanupCandidateName(candidate) + " → " + firstNonEmptyString(candidate.ParentBranch, "parent unknown")
		lines = append(lines,
			"",
			detailField("Path", candidate.ProjectPath),
			detailField("Git", gitLine),
			detailField("Cleanup", staleWorktreeCleanupDetail(candidate, idleProvider, m.currentTime())),
		)
		if candidate.LinkedTodoID > 0 {
			lines = append(lines, detailField("TODO", fmt.Sprintf("#%d will be marked done before removal", candidate.LinkedTodoID)))
		}
	}
	lines = append(lines, "")
	warning := "Permanently deletes worktrees and eligible Codex conversations."
	hint := "Git branches are kept. Protected sessions are reported for follow-up."
	if dialog.WorkerMode {
		warning = "Permanently deletes selected worker checkouts and moves their completed tasks to Trash."
		hint = "Keeps Git branches and conversation history. Each checkout is checked again."
	}
	lines = append(lines, renderWrappedDialogTextLines(detailWarningStyle, width, warning)...)
	lines = append(lines, renderWrappedDialogTextLines(commandPaletteHintStyle, width, hint)...)
	lines = append(lines, "",
		renderDialogAction("Space", "toggle", navigateActionKeyStyle, navigateActionTextStyle)+"   "+
			renderDialogAction("Enter", "delete selected", commitActionKeyStyle, commitActionTextStyle)+"   "+
			renderDialogAction("w", "switch checkout list", navigateActionKeyStyle, navigateActionTextStyle)+"   "+
			renderDialogAction("r", "audit again", navigateActionKeyStyle, navigateActionTextStyle)+"   "+
			renderDialogAction("Esc", "cancel", cancelActionKeyStyle, cancelActionTextStyle),
	)
	return clampDialogContent(strings.Join(lines, "\n"), max(12, bodyH-4), 5, detailMutedStyle.Render("… details clipped to fit terminal …"))
}

func renderStaleWorktreeCleanupProgress(dialog *staleWorktreeCleanupDialogState, width, spinnerFrame int) string {
	return renderStaleWorktreeCleanupProgressAt(dialog, width, spinnerFrame, time.Now())
}

func renderStaleWorktreeCleanupProgressAt(dialog *staleWorktreeCleanupDialogState, width, spinnerFrame int, now time.Time) string {
	current := dialog.QueueIndex + 1
	if current > len(dialog.Queue) {
		current = len(dialog.Queue)
	}
	name := "worktree"
	if dialog.QueueIndex < len(dialog.Queue) {
		name = staleWorktreeCleanupCandidateName(dialog.Queue[dialog.QueueIndex])
	}
	removed, skipped, failed := staleWorktreeCleanupResultCounts(dialog.Results)
	lines := []string{
		commandPaletteTitleStyle.Render("Clean stale worktrees"),
		"",
		detailValueStyle.Render(fmt.Sprintf("%s Revalidating and removing %d/%d: %s", spinnerFrames[spinnerFrame%len(spinnerFrames)], current, len(dialog.Queue), name)),
		"",
		detailField("Progress", fmt.Sprintf("%d removed · %d skipped · %d failed", removed, skipped, failed)),
		"",
	}
	if dialog.ProgressMessage != "" {
		lines = append(lines, renderWrappedDialogTextLines(detailValueStyle, width, dialog.ProgressMessage)...)
	}
	lines = append(lines, renderWrappedDialogTextLines(detailMutedStyle, width,
		"Deleting approved worktree contents. Symlink targets and shared Git stores outside the selected directory are kept.")...)
	if !dialog.StartedAt.IsZero() {
		lines = append(lines, detailField("Time", cleanupJobTiming(now, dialog.StartedAt, dialog.ProgressAt)))
		if now.Sub(dialog.ProgressAt) >= 15*time.Second {
			lines = append(lines, renderWrappedDialogTextLines(detailMutedStyle, width, "The current filesystem or Git operation is still running. You can hide this panel and keep working.")...)
		}
	}
	lines = append(lines, "", cleanupJobControls(dialog.CancelRequested))
	if dialog.CancelRequested {
		lines = append(lines, detailWarningStyle.Render("Stopping cleanup; waiting for the current operation to settle."))
	}
	return strings.Join(lines, "\n")
}

func renderStaleWorktreeCleanupResults(dialog *staleWorktreeCleanupDialogState, width, bodyH int) string {
	removed, skipped, failed := staleWorktreeCleanupResultCounts(dialog.Results)
	lines := []string{
		commandPaletteTitleStyle.Render("Stale worktree cleanup report"),
		"",
		detailField("Worktrees", fmt.Sprintf("%d removed · %d skipped · %d failed", removed, skipped, failed)),
		detailMutedStyle.Render("Git branches were preserved."),
		"",
	}
	if deleted, bytes, incomplete := staleWorktreeHistoryTotals(dialog.Results); deleted > 0 || incomplete > 0 {
		lines = append(lines, detailField("Codex", fmt.Sprintf("%d sessions removed · %s verified · %d pending", deleted, formatCodexCleanupBytes(bytes), incomplete)))
	}
	if dialog.CancelRequested {
		lines = append(lines, detailWarningStyle.Render("Cleanup canceled. Completed removals were kept; remaining items were skipped."))
	}
	if len(dialog.Results) == 0 {
		return strings.Join(lines, "\n")
	}
	selected := max(0, min(dialog.Selected, len(dialog.Results)-1))
	visible := max(1, (bodyH-20)/2)
	if dialog.ShowDetails {
		visible = 1
	}
	start := max(0, selected-visible+1)
	end := min(len(dialog.Results), start+visible)
	lines = append(lines, detailMutedStyle.Render(fmt.Sprintf("Result %d of %d · ↑↓ select", selected+1, len(dialog.Results))))
	for i := start; i < end; i++ {
		result := dialog.Results[i]
		marker, detail := "!", "removal did not complete"
		style := detailDangerStyle
		switch {
		case result.Finalize.WorktreeRemoved:
			marker, detail = "✓", "removed"
			if r := result.Finalize.Recovery; r != nil && r.Phase != "purged" {
				detail = "removed with recovery retained"
			}
			style = classificationCategoryStyle(model.SessionCategoryCompleted)
			if result.ClosedSession {
				detail += "; idle session closed"
			}
			if result.Finalize.LinkedTodoMarkedDone || result.Finalize.LinkedTodoAlreadyDone {
				detail += "; linked TODO done"
			}
			if result.HistoryErr != nil {
				detail += "; Codex cleanup incomplete (d details)"
				style = detailWarningStyle
			} else if result.Err != nil {
				detail += "; follow-up failed (d details)"
			}
		case result.SkippedReason != "":
			marker, detail = "-", "skipped: "+result.SkippedReason
			style = detailWarningStyle
		case result.Err != nil:
			detail = staleWorktreeCleanupFailureSummary(result.Err)
			if result.Finalize.LinkedTodoMarkedDone || result.Finalize.LinkedTodoAlreadyDone {
				detail += " TODO done."
			}
		}
		rowStyle := style
		if i == selected {
			rowStyle = commandPaletteSelectStyle
		}
		lines = append(lines, rowStyle.Render(truncateText(marker+" "+staleWorktreeCleanupCandidateName(result.Candidate), width)), style.Render(truncateText("  "+detail, width)))
	}
	result := dialog.Results[selected]
	if r := result.Finalize.Recovery; r != nil {
		lines = append(lines, detailField("Recovery", r.Location), detailField("Retained", fmt.Sprintf("%d bytes at last check · %s", r.RetainedBytes, r.Phase)))
		if r.Phase != "purged" {
			lines = append(lines, renderDialogAction("v", "Review", navigateActionKeyStyle, navigateActionTextStyle)+"   "+renderDialogAction("o", "Restore", navigateActionKeyStyle, navigateActionTextStyle)+"   "+renderDialogAction("p", "Permanently delete", cancelActionKeyStyle, cancelActionTextStyle))
		}
	}
	if dialog.RecoveryBusy {
		lines = append(lines, detailMutedStyle.Render("Verifying recovery…"))
	}
	if dialog.RecoveryMessage != "" {
		lines = append(lines, renderWrappedDialogTextLines(detailMutedStyle, width, dialog.RecoveryMessage)...)
	}
	if dialog.PurgeConfirm {
		lines = append(lines, detailDangerStyle.Render("Permanently delete this recovery? This cannot be undone."), detailWarningStyle.Render("y confirms permanent deletion · Esc cancels"))
	}
	if dialog.ShowDetails {
		details := staleWorktreeCleanupDetailLines(result, width)
		budget := max(1, bodyH-len(lines)-11)
		offset := min(dialog.DetailOffset, max(0, len(details)-budget))
		lines = append(lines, "", detailSectionStyle.Render("Full details · PgUp/PgDn scroll"))
		lines = append(lines, details[offset:min(len(details), offset+budget)]...)
	} else {
		lines = append(lines, "", detailMutedStyle.Render(truncateText("Path: "+result.Candidate.ProjectPath, width)))
	}
	lines = append(lines, "")
	if result.Err != nil && !result.Finalize.WorktreeRemoved {
		lines = append(lines, renderDialogAction("e", "Ask Engineer", commitActionKeyStyle, commitActionTextStyle))
	}
	lines = append(lines, renderDialogAction("s", "free more space", commitActionKeyStyle, commitActionTextStyle)+"   "+
		renderDialogAction("r", "retry remaining / audit again", navigateActionKeyStyle, navigateActionTextStyle),
		renderDialogAction("d", "details", navigateActionKeyStyle, navigateActionTextStyle)+"   "+renderDialogAction("Enter/Esc", "close report", cancelActionKeyStyle, cancelActionTextStyle))
	return strings.Join(lines, "\n")
}

func staleWorktreeHistoryTotals(results []staleWorktreeCleanupResult) (deleted int, bytes int64, incomplete int) {
	for _, result := range results {
		if result.History != nil {
			deleted += result.History.DeletedSessions
			bytes += result.History.ReclaimedBytes
		}
		if result.HistoryErr != nil {
			incomplete++
		}
	}
	return deleted, bytes, incomplete
}

func staleWorktreeCleanupDetailLines(result staleWorktreeCleanupResult, width int) []string {
	detail := result.Candidate.ProjectPath
	if result.History != nil {
		detail += fmt.Sprintf("\nCodex history · %d sessions removed · %d known kept · %s verified",
			result.History.DeletedSessions, result.History.KeptSessions, formatCodexCleanupBytes(result.History.ReclaimedBytes))
	}
	if result.HistoryErr != nil {
		detail += "\nCodex cleanup incomplete: " + result.HistoryErr.Error()
	}
	if result.Err != nil {
		detail += "\n" + result.Err.Error()
	} else if result.SkippedReason != "" {
		detail += "\n" + result.SkippedReason
	}
	return renderWrappedDialogTextLines(detailMutedStyle, width, detail)
}

func staleWorktreeCleanupDetailLineCount(dialog *staleWorktreeCleanupDialogState, width int) int {
	if len(dialog.Results) == 0 {
		return 0
	}
	selected := max(0, min(dialog.Selected, len(dialog.Results)-1))
	return len(staleWorktreeCleanupDetailLines(dialog.Results[selected], width))
}

func (m Model) renderFooterWorktreeCleanupSegment() string {
	d := m.staleWorktreeCleanup
	if d == nil || !d.Backgrounded {
		return ""
	}
	if d.Removing {
		if d.CancelRequested {
			return renderFooterAlert("Worktree cleanup stopping · /clean")
		}
		return renderFooterStatus(fmt.Sprintf("Worktree cleanup %d/%d · /clean", min(d.QueueIndex+1, len(d.Queue)), len(d.Queue)))
	}
	if d.Finished {
		return renderFooterStatus("Worktree cleanup report · /clean")
	}
	return ""
}
