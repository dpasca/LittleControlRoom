package tui

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"lcroom/internal/brand"
	"lcroom/internal/browserctl"
	"lcroom/internal/claudecli"
	"lcroom/internal/codexapp"
	"lcroom/internal/codexcli"
	"lcroom/internal/config"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/service"
	"lcroom/internal/todocapture"

	tea "github.com/charmbracelet/bubbletea"
)

type embeddedModelPreferencesSavedMsg struct {
	settings config.EditableSettings
	path     string
	err      error
}

type codexSessionOpenedMsg struct {
	projectPath      string
	provider         codexapp.Provider
	openRequestID    uint64
	snapshot         codexapp.Snapshot
	status           string
	visibleStatus    string
	backgroundStatus string
	hideOnOpen       bool
	renamedTask      bool
	renameErr        error
	agentTaskID      string
	agentTaskTitle   string
	perfOpID         int64
	perfDuration     time.Duration
	restartIntentKey string
	restartWarmup    bool
	deliveryDeferred bool
	routineActivity  bool
	rememberProvider bool
	trackingErr      error
	err              error
}

type codexPendingOpenState struct {
	projectPath      string
	provider         codexapp.Provider
	requestID        uint64
	showWhilePending bool
	newSession       bool
	hideOnOpen       bool
}

type codexUpdateMsg struct {
	projectPath string
}

type codexUpdateAckMsg struct {
	projectPath string
	seq         uint64
}

type codexActionMsg struct {
	projectPath    string
	perfOpID       int64
	perfDuration   time.Duration
	status         string
	closed         bool
	closedSnapshot codexapp.Snapshot
	restoreDraft   codexDraft
	provider       codexapp.Provider
	model          string
	modelProvider  string
	reasoning      string
	awaitSettle    bool
	refreshView    bool
	checkpointDone bool
	renamedTask    bool
	renameErr      error
	err            error
}

type codexModelListMsg struct {
	projectPath  string
	target       codexModelPickerTarget
	provider     codexapp.Provider
	models       []codexapp.ModelOption
	perfOpID     int64
	perfDuration time.Duration
	err          error
}

// codexDeferredSnapshotMsg is sent when a non-blocking TrySnapshot failed due
// to lock contention and a goroutine was spawned to acquire the snapshot in
// the background. When this message arrives, the snapshot is stored in the
// cache and the normal update-cycle follow-up logic (viewport sync, model
// settle, etc.) runs.
type codexDeferredSnapshotMsg struct {
	projectPath string
	snapshot    codexapp.Snapshot
}

type codexTranscriptRenderedMsg struct {
	key         codexTranscriptRenderKey
	rendered    string
	links       []codexTranscriptLinkSpan
	turnAnchors []codexTranscriptTurnAnchor
	reports     []codexTranscriptReportSpan
}

const (
	codexStreamingUpdateAckDelay           = 120 * time.Millisecond
	codexBackgroundStreamingUpdateAckDelay = 500 * time.Millisecond
)

func (m codexModelListMsg) statusSummary() string {
	if m.err != nil {
		return ""
	}
	if len(m.models) == 0 {
		return "0 models"
	}
	return fmt.Sprintf("%d models", len(m.models))
}

func (m codexSessionOpenedMsg) statusForReveal(reveal bool) string {
	if reveal {
		if status := strings.TrimSpace(m.visibleStatus); status != "" {
			return status
		}
	} else if status := strings.TrimSpace(m.backgroundStatus); status != "" {
		return status
	}
	return strings.TrimSpace(m.status)
}

type codexResumeChoicesMsg struct {
	projectPath string
	provider    codexapp.Provider
	choices     []codexSessionChoice
	err         error
}

func (m Model) applyCodexSessionOpenedMsg(msg codexSessionOpenedMsg) (tea.Model, tea.Cmd) {
	if dialog := m.busySessionReplacement; dialog != nil && dialog.Submitting && dialog.request.projectPath == msg.projectPath && dialog.request.openRequestID == msg.openRequestID {
		m.busySessionReplacement = nil
	}
	if errors.Is(msg.err, errClaudeAPIKeyLaunchCanceled) || errors.Is(msg.err, errBusySessionReplacementCanceled) {
		m.completeAILatencyOp(msg.perfOpID, msg.perfDuration, nil, "canceled")
		m.err = nil
		m.finishCodexPendingOpenRequest(msg.projectPath, msg.openRequestID, codexapp.Snapshot{}, false, false)
		m.completeCodexOpenRequest(msg.openRequestID)
		m.clearTodoLaunchDraft(msg.projectPath)
		if msg.restartWarmup {
			m.settleRestartWarmup(msg.projectPath, false)
		}
		m.status = "Claude Code launch canceled"
		if errors.Is(msg.err, errBusySessionReplacementCanceled) {
			m.status = "New session canceled; current session kept"
		}
		return m, m.restoreTodoDialogs()
	}
	if msg.deliveryDeferred {
		m.completeAILatencyOp(msg.perfOpID, msg.perfDuration, nil, "message queued")
		m.finishCodexPendingOpenRequest(msg.projectPath, msg.openRequestID, codexapp.Snapshot{}, false, false)
		m.completeCodexOpenRequest(msg.openRequestID)
		m.status = "Current engineer changed before submission; message remains queued."
		return m, nil
	}
	m.completeAILatencyOp(msg.perfOpID, msg.perfDuration, msg.err, msg.status)
	if !msg.routineActivity {
		m.err = nil
	}
	if msg.trackingErr != nil {
		m.appendErrorLogEntry("TODO tracking update failed", msg.trackingErr, msg.projectPath)
	}
	renameRefreshCmd := m.scratchTaskRenameRefreshCmd(msg.projectPath, msg.renamedTask, msg.renameErr)
	if msg.err != nil {
		_, todoLaunch := m.todoLaunchDraftFor(msg.projectPath)
		provider := msg.provider.Normalized()
		if provider == "" {
			provider = m.codexPendingOpenProvider()
		}
		revealFailure := m.revealEmbeddedOpenOnSessionOpened(msg)
		if revealFailure {
			m.openActionNoticeDialog("Session could not open", msg.projectPath, msg.err.Error(), "Dismiss to return to the session.", "")
		}
		m.finishCodexPendingOpenRequest(msg.projectPath, msg.openRequestID, codexapp.Snapshot{}, false, false)
		m.completeCodexOpenRequest(msg.openRequestID)
		m.clearTodoLaunchDraft(msg.projectPath)
		if projectPath := strings.TrimSpace(msg.projectPath); projectPath != "" {
			shouldShowFailure := true
			if snapshot, ok := m.codexCachedSnapshot(projectPath); ok {
				shouldShowFailure = snapshot.Closed
			} else if _, ok := m.codexSession(projectPath); ok {
				shouldShowFailure = false
			}
			if shouldShowFailure && revealFailure {
				m.showEmbeddedOpenFailure(msg.projectPath, provider, msg.err)
			}
		}
		if todoLaunch {
			m.reportTodoLaunchError(msg.err, msg.projectPath)
		} else {
			m.reportError("Embedded session open failed", msg.err, msg.projectPath)
		}
		if msg.restartWarmup {
			m.settleRestartWarmup(msg.projectPath, false)
		}
		return m, nil
	}
	if task, ok := m.agentTaskForProjectPath(msg.projectPath); ok {
		selectedPath := m.currentSelectedProjectPath()
		task.Provider = modelSessionSourceFromCodexProvider(embeddedProvider(msg.snapshot))
		if sessionID := strings.TrimSpace(msg.snapshot.ThreadID); sessionID != "" {
			task.SessionID = sessionID
		}
		task.LastTouchedAt = m.currentTime()
		m.openAgentTasks = upsertAgentTask(m.openAgentTasks, task)
		m.recordAgentTaskLocalChange(task, false)
		m.rebuildProjectList(selectedPath)
	}
	renameRefreshCmd = batchCmds(renameRefreshCmd, m.recordEmbeddedSessionTransitionCmd(msg.projectPath, msg.snapshot))
	revealOnOpen := m.revealEmbeddedOpenOnSessionOpened(msg)
	superseded := msg.openRequestID != 0 && msg.openRequestID < m.codexOpenRequestSeq
	if msg.rememberProvider && !superseded {
		renameRefreshCmd = batchCmds(renameRefreshCmd, m.rememberOpenedEmbeddedProvider(msg.projectPath, embeddedProvider(msg.snapshot)))
	}
	focusInput := revealOnOpen
	draft, hasTodoLaunchDraft := m.todoLaunchDraftFor(msg.projectPath)
	if hasTodoLaunchDraft {
		if draft.openModelFirst {
			focusInput = false
		} else if draft.autoSubmit {
			revealOnOpen = false
			focusInput = false
		}
	}
	status := msg.statusForReveal(revealOnOpen)
	seenCmd := m.finishCodexPendingOpenRequest(msg.projectPath, msg.openRequestID, msg.snapshot, true, revealOnOpen)
	m.completeCodexOpenRequest(msg.openRequestID)
	restartAckCmd := tea.Cmd(nil)
	if strings.TrimSpace(msg.restartIntentKey) != "" && !msg.snapshot.BusyExternal {
		restartAckCmd = m.acknowledgeRestartIntentsCmd([]string{msg.restartIntentKey})
	}
	todoWorkStartedCmd := tea.Cmd(nil)
	if hasTodoLaunchDraft {
		todoWorkStartedCmd = m.markTodoWorkStartedCmd(msg.projectPath, draft.todoID, msg.snapshot)
		m.clearTodoLaunchDraft(msg.projectPath)
		if draft.openModelFirst {
			m.codexInput.Blur()
			projectAlreadyVisible := normalizeProjectPath(m.codexVisibleProject) == normalizeProjectPath(msg.projectPath)
			if superseded || (!revealOnOpen && !projectAlreadyVisible) {
				if !superseded {
					m.status = "Fresh " + draft.provider.Label() + " session ready in the background with its TODO draft."
				}
				return m, tea.Batch(seenCmd, todoWorkStartedCmd, restartAckCmd, renameRefreshCmd, m.maybeReadManagedBrowserStateCmd(msg.snapshot))
			}
			m.todoModelPickerLaunch = &todoModelPickerLaunchState{
				sourceProjectPath: firstNonEmptyTrimmed(draft.sourceProjectPath, draft.projectPath),
				projectPath:       msg.projectPath,
			}
			if draft.provider.Normalized() == codexapp.ProviderLCAgent {
				next, pickerCmd := m.openEmbeddedLCAgentModelPicker()
				if updated, ok := next.(Model); ok {
					m = updated
				}
				m.status = "Pick the LCAgent provider, model, and reasoning, then send the TODO draft."
				return m, tea.Batch(seenCmd, todoWorkStartedCmd, restartAckCmd, renameRefreshCmd, pickerCmd)
			}
			m.openCodexModelPickerLoading()
			m.status = "Pick a model, then send the TODO draft."
			return m, tea.Batch(seenCmd, todoWorkStartedCmd, restartAckCmd, renameRefreshCmd, m.openCodexModelPickerCmd())
		}
		if draft.autoSubmit {
			if status != "" {
				m.status = status
			} else {
				m.status = "Started TODO in background"
			}
		} else {
			m.status = "Fresh " + draft.provider.Label() + " session ready with TODO draft. Edit and press Enter to send."
		}
	} else {
		if !superseded && !msg.routineActivity {
			m.status = status
		}
	}
	if msg.restartWarmup {
		m.settleRestartWarmup(msg.projectPath, !msg.snapshot.BusyExternal)
	}
	catalogCmd := m.refreshEngineerCatalogCmd(msg.projectPath, msg.provider)
	if focusInput {
		return m, tea.Batch(catalogCmd, seenCmd, todoWorkStartedCmd, restartAckCmd, renameRefreshCmd, m.maybeReadManagedBrowserStateCmd(msg.snapshot), m.codexInput.Focus())
	}
	return m, tea.Batch(catalogCmd, seenCmd, todoWorkStartedCmd, restartAckCmd, renameRefreshCmd, m.maybeReadManagedBrowserStateCmd(msg.snapshot))
}

func (m Model) applyCodexActionMsg(msg codexActionMsg) (tea.Model, tea.Cmd) {
	if msg.checkpointDone {
		delete(m.codexCheckpointPending, msg.projectPath)
	}
	m.completeAILatencyOp(msg.perfOpID, msg.perfDuration, msg.err, msg.status)
	renameRefreshCmd := m.scratchTaskRenameRefreshCmd(msg.projectPath, msg.renamedTask, msg.renameErr)
	if msg.err != nil {
		m.reportError("Embedded session action failed", msg.err, msg.projectPath)
		if msg.projectPath != "" && !msg.restoreDraft.Empty() {
			m.restoreCodexDraft(msg.projectPath, msg.restoreDraft)
			if m.codexSubmitErrors == nil {
				m.codexSubmitErrors = make(map[string]string)
			}
			m.codexSubmitErrors[msg.projectPath] = msg.err.Error()
		}
		return m, nil
	}
	m.err = nil
	if msg.status != "" {
		m.status = msg.status
	}
	refreshCmd := tea.Cmd(nil)
	linkScanCmd := tea.Cmd(nil)
	transcriptRenderCmd := tea.Cmd(nil)
	if msg.refreshView && strings.TrimSpace(msg.projectPath) != "" {
		snapshot, ok, needsAsync := m.refreshCodexSnapshot(msg.projectPath)
		if needsAsync {
			refreshCmd = m.deferredCodexSnapshotCmd(msg.projectPath)
		}
		if ok {
			if strings.TrimSpace(m.codexVisibleProject) == strings.TrimSpace(msg.projectPath) {
				m.resetCodexToolAnswerState(msg.projectPath)
				m.syncCodexViewport(false)
				transcriptRenderCmd = m.requestVisibleCodexTranscriptRenderCmd()
				linkScanCmd = m.maybeStartCodexArtifactLinkScan(msg.projectPath, snapshot)
			}
			if !snapshot.Closed {
				m.markCodexSessionLive(msg.projectPath)
			}
		}
	}
	if msg.provider.Normalized() != "" && (strings.TrimSpace(msg.model) != "" || strings.TrimSpace(msg.reasoning) != "") {
		var asyncCmd tea.Cmd
		if msg.awaitSettle {
			m.beginModelSettleLatency(msg.projectPath, strings.TrimSpace(msg.provider.Label()+" "+msg.model+" "+msg.reasoning), msg.model, msg.modelProvider, msg.reasoning)
			if snapshot, ok := m.stageEmbeddedModelSelectionInCache(msg.projectPath, msg.provider, msg.model, msg.modelProvider, msg.reasoning); ok {
				m.completeModelSettleLatency(msg.projectPath, snapshot)
			}
			m.markCodexSkipNextLiveRefresh(msg.projectPath)
		}
		if task, ok := m.agentTaskForProjectPath(msg.projectPath); ok {
			task.ModelSelection = taskModelChoice(msg.provider, control.EngineerModelSelection{Model: msg.model, ModelProvider: msg.modelProvider, ReasoningEffort: msg.reasoning})
			task.ObservedModel = model.AgentTaskModelSelection{}
			m.upsertOpenAgentTask(task)
			asyncCmd = m.persistAgentTaskModelChoiceCmd(task)
		}
		m.recordRecentModel(msg.provider, msg.model, msg.modelProvider)
		m.returnToTodoFromModelPicker()
		if strings.TrimSpace(m.codexVisibleProject) == strings.TrimSpace(msg.projectPath) && m.todoDialog == nil && m.todoCopyDialog == nil {
			m.syncCodexViewport(false)
			transcriptRenderCmd = m.requestVisibleCodexTranscriptRenderCmd()
			return m, tea.Batch(asyncCmd, transcriptRenderCmd, m.saveEmbeddedModelPreferencesCmd(), m.codexInput.Focus())
		}
		return m, tea.Batch(asyncCmd, transcriptRenderCmd, m.saveEmbeddedModelPreferencesCmd())
	}
	if msg.closed {
		m.cancelModelSettleLatency(msg.projectPath, "session closed")
		m.markCodexSessionClosedHandled(msg.projectPath)
		m.markClosedEmbeddedSessionSettled(msg.projectPath, msg.closedSnapshot)
		if m.codexVisibleProject == msg.projectPath {
			m.codexVisibleProject = ""
			m.codexInput.Blur()
			m.syncDetailViewport(false)
		}
		if m.codexHiddenProject == msg.projectPath {
			m.codexHiddenProject = ""
		}
		// The manager already dropped the session, and render paths read only
		// from the snapshot cache. Leaving the last live snapshot behind keeps
		// the project list badge lit as if the session were still open.
		m.dropCodexSnapshot(msg.projectPath)
		refresh := invalidateProjectScan(m.visibleDetailPathForProject(msg.projectPath), false)
		return m, batchCmds(
			m.recordEmbeddedSessionSettledCmd(msg.projectPath, msg.closedSnapshot),
			m.markProjectSessionSeenWithRefresh(msg.projectPath, refresh),
		)
	}
	return m, batchCmds(renameRefreshCmd, refreshCmd, transcriptRenderCmd, linkScanCmd)
}

func (m *Model) scratchTaskRenameRefreshCmd(projectPath string, renamed bool, err error) tea.Cmd {
	if err != nil {
		m.appendErrorLogEntry("Scratch task auto-name failed", err, projectPath)
	}
	if !renamed {
		return nil
	}
	return m.requestProjectInvalidationCmd(invalidateProjectStructure(m.visibleDetailPathForProject(projectPath)))
}

func (m Model) applyCodexModelListMsg(msg codexModelListMsg) (tea.Model, tea.Cmd) {
	result := msg.statusSummary()
	if msg.target.prelaunch() {
		stale := m.codexModelPicker == nil ||
			!m.codexModelPicker.Loading ||
			(msg.perfOpID != 0 && m.codexModelPicker.ListOpID != msg.perfOpID) ||
			m.codexModelPicker.Target != msg.target ||
			m.codexModelPicker.Provider.Normalized() != msg.provider.Normalized()
		if stale {
			if result == "" {
				result = "stale"
			}
			m.completeAILatencyOp(msg.perfOpID, msg.perfDuration, msg.err, result)
			return m, nil
		}
		m.completeAILatencyOp(msg.perfOpID, msg.perfDuration, msg.err, result)
		if msg.err != nil {
			if m.codexModelPicker.ControlInvocation != nil {
				return m.cancelControlModelPicker(msg.err)
			}
			m.codexModelPicker = nil
			m.reportError("Embedded model picker failed", msg.err, "")
			return m, nil
		}
		m.err = nil
		m.openLoadedCodexModelPicker(msg.models)
		return m, nil
	}
	if strings.TrimSpace(msg.projectPath) != strings.TrimSpace(m.codexVisibleProject) {
		if result == "" {
			result = "stale"
		}
		m.completeAILatencyOp(msg.perfOpID, msg.perfDuration, msg.err, result)
		return m, nil
	}
	m.completeAILatencyOp(msg.perfOpID, msg.perfDuration, msg.err, result)
	if msg.err != nil {
		m.codexModelPicker = nil
		m.reportError("Embedded model picker failed", msg.err, msg.projectPath)
		m.defaultTodoProviderAfterCanceledModelPicker()
		m.returnToTodoFromModelPicker()
		return m, nil
	}
	m.err = nil
	m.openLoadedCodexModelPicker(msg.models)
	return m, nil
}

func (m Model) applyCodexUpdateMsg(msg codexUpdateMsg) (tea.Model, tea.Cmd) {
	cmds := []tea.Cmd{m.waitCodexCmd()}
	if m.consumeCodexSkipNextLiveRefresh(msg.projectPath) {
		m.ackCodexUpdate(msg.projectPath)
		if deferred := m.deferredCodexSnapshotCmd(msg.projectPath); deferred != nil {
			cmds = append(cmds, deferred)
		}
		transcriptRenderCmd := tea.Cmd(nil)
		if strings.TrimSpace(m.codexVisibleProject) == strings.TrimSpace(msg.projectPath) {
			m.syncCodexViewport(false)
			transcriptRenderCmd = m.requestVisibleCodexTranscriptRenderCmd()
		}
		if snapshot, ok := m.codexCachedSnapshot(msg.projectPath); ok {
			m.completeModelSettleLatency(msg.projectPath, snapshot)
			if !snapshot.Closed {
				m.markCodexSessionLive(msg.projectPath)
				m.detectBrowserAttentionNotification(msg.projectPath, snapshot)
				m.detectQuestionNotification(msg.projectPath, snapshot)
				return m, batchCmds(append(cmds, transcriptRenderCmd)...)
			}
		}
		return m, batchCmds(append(cmds, transcriptRenderCmd)...)
	}
	prevSnapshot, hadPrevSnapshot := m.codexSnapshots[strings.TrimSpace(msg.projectPath)]
	refreshStarted := time.Now()
	snapshot, ok, needsAsync := m.refreshCodexSnapshot(msg.projectPath)
	refreshDuration := time.Since(refreshStarted)
	if needsAsync {
		cmds = append(cmds, m.deferredCodexSnapshotCmd(msg.projectPath))
	}
	providerLabel := ""
	transcriptChanged := false
	statusRefreshCmd := tea.Cmd(nil)
	sidebarDiffRefreshCmd := tea.Cmd(nil)
	bossNoticeCmd := tea.Cmd(nil)
	transcriptRenderCmd := tea.Cmd(nil)
	if ok {
		providerLabel = embeddedProvider(snapshot).Label()
		transcriptChanged = !hadPrevSnapshot || codexTranscriptStateChanged(prevSnapshot, snapshot)
		if normalizeProjectPath(m.codexPendingOpenProject()) == normalizeProjectPath(msg.projectPath) && codexSnapshotCanSettlePendingOpen(snapshot) {
			requestID := m.codexPendingOpen.requestID
			reveal := m.revealPendingEmbeddedOpenForSnapshot(msg.projectPath, snapshot)
			cmds = append(cmds, m.finishCodexPendingOpenRequest(msg.projectPath, requestID, snapshot, true, reveal))
			m.setCodexOpenRequestReveal(requestID, false)
		}
		m.observeManagedBrowserLease(msg.projectPath, snapshot)
		cmds = append(cmds, m.maybeReadManagedBrowserStateCmd(snapshot))
		if shouldPersistEmbeddedSessionTransitionAfterCodexSnapshot(hadPrevSnapshot, prevSnapshot, snapshot) {
			statusRefreshCmd = m.recordEmbeddedSessionTransitionCmd(msg.projectPath, snapshot)
		}
		if shouldRefreshProjectStatusAfterCodexSnapshot(prevSnapshot, snapshot) {
			statusRefreshCmd = m.recordEmbeddedSessionSettledAndRefreshCmd(msg.projectPath, snapshot)
			sidebarDiffRefreshCmd = m.requestVisibleEmbeddedSidebarDiffRefreshCmd(msg.projectPath, true)
		}
		if m.helpChatModelActive {
			if notice := bossBrowserAttentionHostNoticeForSnapshot(msg.projectPath, hadPrevSnapshot, prevSnapshot, snapshot); notice != "" {
				var cmd tea.Cmd
				m, cmd = m.updateBossHostNotice(notice)
				bossNoticeCmd = batchCmds(bossNoticeCmd, cmd)
			}
		}
		var cmd tea.Cmd
		m, cmd = m.handleBossEngineerTurnCompletion(msg.projectPath, hadPrevSnapshot, prevSnapshot, snapshot)
		bossNoticeCmd = batchCmds(bossNoticeCmd, cmd)
		bossNoticeCmd = batchCmds(bossNoticeCmd, m.reviewWakeupGrant(msg.projectPath, snapshot))
	}
	m.recordAISyncLatency("Embedded snapshot", msg.projectPath, providerLabel, refreshDuration, "")
	if m.codexVisibleProject == msg.projectPath {
		viewportStarted := time.Now()
		m.resetCodexToolAnswerState(msg.projectPath)
		m.syncCodexViewport(false)
		transcriptRenderCmd = m.requestVisibleCodexTranscriptRenderCmd()
		m.recordAISyncLatency("Embedded viewport", msg.projectPath, providerLabel, time.Since(viewportStarted), "")
		if ok {
			cmds = append(cmds, m.maybeStartCodexArtifactLinkScan(msg.projectPath, snapshot))
			if codexSnapshotBrowserWaitingForUser(snapshot) {
				cmds = append(cmds, m.codexInput.Focus())
			}
		}
	}
	if m.shouldDeferCodexStreamingUpdateAck(msg.projectPath, hadPrevSnapshot, prevSnapshot, snapshot, ok, needsAsync, transcriptChanged) {
		cmds = append(cmds, m.deferredCodexUpdateAckCmd(msg.projectPath))
	} else {
		m.ackCodexUpdate(msg.projectPath)
	}
	if ok {
		m.completeModelSettleLatency(msg.projectPath, snapshot)
		if !snapshot.Closed {
			m.markCodexSessionLive(msg.projectPath)
			m.detectBrowserAttentionNotification(msg.projectPath, snapshot)
			m.detectQuestionNotification(msg.projectPath, snapshot)
			return m, batchCmds(append(cmds, transcriptRenderCmd, statusRefreshCmd, sidebarDiffRefreshCmd, bossNoticeCmd)...)
		}
		m.cancelModelSettleLatency(msg.projectPath, "session closed")
		if !m.markCodexSessionClosedHandled(msg.projectPath) {
			return m, batchCmds(append(cmds, transcriptRenderCmd, statusRefreshCmd, sidebarDiffRefreshCmd, bossNoticeCmd)...)
		}
		if m.codexHiddenProject == msg.projectPath {
			m.codexHiddenProject = ""
		}
		if m.codexVisibleProject == msg.projectPath && strings.TrimSpace(snapshot.Status) != "" {
			m.status = snapshot.Status
		} else if strings.TrimSpace(snapshot.Status) != "" {
			m.status = snapshot.Status
		}
		m.removeManagedBrowserLease(msg.projectPath, snapshot)
		m.loading = true
		if shouldRecordEmbeddedSessionSettledAfterClose(hadPrevSnapshot, prevSnapshot, snapshot) {
			cmds = append(cmds, m.recordEmbeddedSessionSettledCmd(msg.projectPath, snapshot))
		}
		cmds = append(cmds, m.requestProjectInvalidationCmd(invalidateProjectScan("", false)))
	} else if !needsAsync {
		m.cancelModelSettleLatency(msg.projectPath, "stale")
		if hadPrevSnapshot {
			m.removeManagedBrowserLease(msg.projectPath, prevSnapshot)
			if shouldRecordEmbeddedSessionSettledAfterDisappearance(prevSnapshot) {
				cmds = append(cmds, m.recordEmbeddedSessionSettledCmd(msg.projectPath, prevSnapshot))
			}
		}
		m.dropCodexSnapshot(msg.projectPath)
	}
	return m, batchCmds(append(cmds, transcriptRenderCmd, statusRefreshCmd, sidebarDiffRefreshCmd, bossNoticeCmd)...)
}

func (m *Model) ackCodexUpdate(projectPath string) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" || m.codexManager == nil {
		return
	}
	m.codexManager.AckUpdate(projectPath)
}

func (m *Model) deferredCodexUpdateAckCmd(projectPath string) tea.Cmd {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return nil
	}
	if m.codexUpdateAckSeq == nil {
		m.codexUpdateAckSeq = make(map[string]uint64)
	}
	m.codexUpdateAckSeq[projectPath]++
	seq := m.codexUpdateAckSeq[projectPath]
	delay := m.codexStreamingUpdateAckDelay(projectPath)
	return tea.Tick(delay, func(time.Time) tea.Msg {
		return codexUpdateAckMsg{projectPath: projectPath, seq: seq}
	})
}

func (m Model) codexStreamingUpdateAckDelay(projectPath string) time.Duration {
	if m.codexProjectHasVisiblePane(projectPath) {
		return codexStreamingUpdateAckDelay
	}
	return codexBackgroundStreamingUpdateAckDelay
}

func (m Model) applyCodexUpdateAckMsg(msg codexUpdateAckMsg) (tea.Model, tea.Cmd) {
	projectPath := strings.TrimSpace(msg.projectPath)
	if projectPath == "" {
		return m, nil
	}
	if seq, ok := m.codexUpdateAckSeq[projectPath]; !ok || seq != msg.seq {
		return m, nil
	}
	delete(m.codexUpdateAckSeq, projectPath)
	m.ackCodexUpdate(projectPath)
	return m, nil
}

func (m Model) shouldDeferCodexStreamingUpdateAck(projectPath string, hadPrev bool, prev, next codexapp.Snapshot, ok, needsAsync, transcriptChanged bool) bool {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return false
	}
	if !hadPrev || !ok || next.Closed || !next.Busy {
		return false
	}
	if codexSnapshotHasPendingUserResponse(next) || codexSnapshotBrowserWaitingForUser(next) {
		return false
	}
	if codexStreamingSnapshotNeedsImmediateAck(prev, next) {
		return false
	}
	// A hidden streaming session has no transcript pane to animate. Keep its
	// state current at a low rate instead of allowing token notifications to
	// monopolize the Bubble Tea event loop. Critical state changes above still
	// acknowledge immediately and therefore remain responsive.
	if !m.codexProjectHasVisiblePane(projectPath) {
		return true
	}
	return transcriptChanged || needsAsync
}

func codexStreamingSnapshotNeedsImmediateAck(prev, next codexapp.Snapshot) bool {
	if prev.Provider != next.Provider ||
		prev.Started != next.Started ||
		prev.Closed != next.Closed ||
		prev.Busy != next.Busy ||
		prev.BusyExternal != next.BusyExternal ||
		prev.Phase != next.Phase ||
		prev.ActiveTurnID != next.ActiveTurnID ||
		!prev.LatestTurnStartedAt.Equal(next.LatestTurnStartedAt) ||
		prev.LatestTurnStateKnown != next.LatestTurnStateKnown ||
		prev.LatestTurnCompleted != next.LatestTurnCompleted ||
		prev.Status != next.Status ||
		prev.LastError != next.LastError ||
		prev.LastSystemNotice != next.LastSystemNotice ||
		prev.SuggestedInputDraftID != next.SuggestedInputDraftID ||
		prev.ManagedBrowserSessionKey != next.ManagedBrowserSessionKey ||
		prev.CurrentBrowserPageURL != next.CurrentBrowserPageURL ||
		prev.CurrentBrowserPageStale != next.CurrentBrowserPageStale {
		return true
	}
	if codexPendingUserResponseFingerprint(prev) != codexPendingUserResponseFingerprint(next) {
		return true
	}
	return codexBrowserActivityFingerprint(prev.BrowserActivity) != codexBrowserActivityFingerprint(next.BrowserActivity)
}

func codexPendingUserResponseFingerprint(snapshot codexapp.Snapshot) string {
	switch {
	case snapshot.PendingApproval != nil:
		return "approval:" + strings.TrimSpace(snapshot.PendingApproval.ID)
	case snapshot.PendingToolInput != nil:
		return "tool:" + strings.TrimSpace(snapshot.PendingToolInput.ID)
	case snapshot.PendingElicitation != nil:
		return "elicitation:" + strings.TrimSpace(snapshot.PendingElicitation.ID)
	default:
		return ""
	}
}

func codexBrowserActivityFingerprint(activity browserctl.SessionActivity) string {
	activity = activity.Normalize()
	policy := activity.Policy.Normalize()
	return string(policy.ManagementMode) + "|" +
		string(policy.DefaultBrowserMode) + "|" +
		string(policy.LoginMode) + "|" +
		string(policy.IsolationScope) + "|" +
		string(activity.State) + "|" +
		activity.ServerName + "|" +
		activity.ToolName
}

func (m Model) applyCodexDeferredSnapshotMsg(msg codexDeferredSnapshotMsg) (tea.Model, tea.Cmd) {
	projectPath := strings.TrimSpace(msg.projectPath)
	if projectPath == "" {
		return m, nil
	}
	prevSnapshot, hadPrev := m.codexSnapshots[projectPath]
	m.storeCodexSnapshot(projectPath, msg.snapshot)
	snapshot := msg.snapshot
	m.observeManagedBrowserLease(projectPath, snapshot)
	providerLabel := embeddedProvider(snapshot).Label()
	statusRefreshCmd := tea.Cmd(nil)
	sidebarDiffRefreshCmd := tea.Cmd(nil)
	bossNoticeCmd := tea.Cmd(nil)
	transcriptRenderCmd := tea.Cmd(nil)
	if shouldPersistEmbeddedSessionTransitionAfterCodexSnapshot(hadPrev, prevSnapshot, snapshot) {
		statusRefreshCmd = m.recordEmbeddedSessionTransitionCmd(projectPath, snapshot)
	}
	if hadPrev && shouldRefreshProjectStatusAfterCodexSnapshot(prevSnapshot, snapshot) {
		statusRefreshCmd = m.recordEmbeddedSessionSettledAndRefreshCmd(projectPath, snapshot)
		sidebarDiffRefreshCmd = m.requestVisibleEmbeddedSidebarDiffRefreshCmd(projectPath, true)
	}
	if m.helpChatModelActive {
		if notice := bossBrowserAttentionHostNoticeForSnapshot(projectPath, hadPrev, prevSnapshot, snapshot); notice != "" {
			var cmd tea.Cmd
			m, cmd = m.updateBossHostNotice(notice)
			bossNoticeCmd = batchCmds(bossNoticeCmd, cmd)
		}
	}
	var cmd tea.Cmd
	m, cmd = m.handleBossEngineerTurnCompletion(projectPath, hadPrev, prevSnapshot, snapshot)
	bossNoticeCmd = batchCmds(bossNoticeCmd, cmd)
	bossNoticeCmd = batchCmds(bossNoticeCmd, m.reviewWakeupGrant(projectPath, snapshot))
	if m.codexVisibleProject == projectPath {
		viewportStarted := time.Now()
		m.resetCodexToolAnswerState(projectPath)
		m.syncCodexViewport(false)
		transcriptRenderCmd = m.requestVisibleCodexTranscriptRenderCmd()
		m.recordAISyncLatency("Embedded viewport", projectPath, providerLabel, time.Since(viewportStarted), "deferred")
		if codexSnapshotBrowserWaitingForUser(snapshot) {
			bossNoticeCmd = batchCmds(bossNoticeCmd, m.codexInput.Focus())
		}
	}
	linkScanCmd := tea.Cmd(nil)
	if m.codexVisibleProject == projectPath {
		linkScanCmd = m.maybeStartCodexArtifactLinkScan(projectPath, snapshot)
	}
	browserStateCmd := m.maybeReadManagedBrowserStateCmd(snapshot)
	m.completeModelSettleLatency(projectPath, snapshot)
	if !snapshot.Closed {
		m.markCodexSessionLive(projectPath)
		m.detectBrowserAttentionNotification(projectPath, snapshot)
		m.detectQuestionNotification(projectPath, snapshot)
		return m, batchCmds(transcriptRenderCmd, statusRefreshCmd, sidebarDiffRefreshCmd, linkScanCmd, browserStateCmd, bossNoticeCmd)
	}
	m.removeManagedBrowserLease(projectPath, snapshot)
	m.cancelModelSettleLatency(projectPath, "session closed")
	if !m.markCodexSessionClosedHandled(projectPath) {
		return m, batchCmds(transcriptRenderCmd, linkScanCmd, browserStateCmd, bossNoticeCmd)
	}
	if m.codexHiddenProject == projectPath {
		m.codexHiddenProject = ""
	}
	if m.codexVisibleProject == projectPath && strings.TrimSpace(snapshot.Status) != "" {
		m.status = snapshot.Status
	} else if strings.TrimSpace(snapshot.Status) != "" {
		m.status = snapshot.Status
	}
	m.loading = true
	cmds := []tea.Cmd{transcriptRenderCmd, statusRefreshCmd, sidebarDiffRefreshCmd, linkScanCmd, browserStateCmd, bossNoticeCmd, m.requestProjectInvalidationCmd(invalidateProjectScan("", false))}
	if shouldRecordEmbeddedSessionSettledAfterClose(hadPrev, prevSnapshot, snapshot) {
		cmds = append([]tea.Cmd{m.recordEmbeddedSessionSettledCmd(projectPath, snapshot)}, cmds...)
	}
	return m, batchCmds(cmds...)
}

func (m Model) projectPendingEmbeddedApproval(projectPath string) (*codexapp.ApprovalRequest, codexapp.Provider, bool) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return nil, "", false
	}
	snapshot, ok := m.cachedLiveCodexSnapshot(projectPath)
	if !ok {
		return nil, "", false
	}
	if snapshot.Closed || snapshot.PendingApproval == nil {
		return nil, "", false
	}
	return snapshot.PendingApproval, embeddedProvider(snapshot), true
}

func (m Model) projectApprovalPulseActive(projectPath string) bool {
	if _, _, ok := m.projectPendingEmbeddedApproval(projectPath); !ok {
		return false
	}
	return m.spinnerFrame%2 == 0
}

func (m Model) projectPendingEmbeddedQuestion(projectPath string) (string, codexapp.Provider, bool) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return "", "", false
	}
	snapshot, ok := m.cachedLiveCodexSnapshot(projectPath)
	if !ok {
		return "", "", false
	}
	if snapshot.Closed {
		return "", "", false
	}
	if snapshot.PendingToolInput != nil {
		return snapshot.PendingToolInput.Summary(), embeddedProvider(snapshot), true
	}
	if snapshot.PendingElicitation != nil {
		return snapshot.PendingElicitation.Summary(), embeddedProvider(snapshot), true
	}
	return "", "", false
}

func (m Model) projectQuestionPulseActive(projectPath string) bool {
	if _, _, ok := m.projectPendingEmbeddedQuestion(projectPath); !ok {
		return false
	}
	return m.spinnerFrame%2 == 0
}

func shouldRefreshProjectStatusAfterCodexSnapshot(prev, next codexapp.Snapshot) bool {
	return !prev.Closed && prev.Busy && !next.Closed && !next.Busy
}

func shouldRecordEmbeddedSessionSettledAfterClose(hadPrev bool, prev, next codexapp.Snapshot) bool {
	if next.Closed || !next.Started || embeddedSnapshotActivityAt(next).IsZero() {
		return false
	}
	if !hadPrev {
		return false
	}
	return prev.Busy
}

func shouldRecordEmbeddedSessionSettledAfterDisappearance(prev codexapp.Snapshot) bool {
	if prev.Closed || !prev.Started || embeddedSnapshotActivityAt(prev).IsZero() {
		return false
	}
	return prev.Busy
}

func shouldPersistEmbeddedSessionTransitionAfterCodexSnapshot(hadPrev bool, prev, next codexapp.Snapshot) bool {
	if next.ThreadID != "" && taskObservedModel(next).Model != "" && taskObservedModel(prev) != taskObservedModel(next) {
		return true
	}
	// An identity can arrive while idle, before the first turn or after replay.
	if next.ControlSessionKey != "" && next.ThreadID != "" && (!hadPrev || prev.ControlSessionKey != next.ControlSessionKey || prev.ThreadID != next.ThreadID) {
		return true
	}

	if next.Closed || !next.Started || !next.Busy || embeddedSnapshotActivityAt(next).IsZero() {
		return false
	}
	if !hadPrev || !prev.Started || prev.Closed || !prev.Busy {
		return true
	}
	if prev.Provider.Normalized() != next.Provider.Normalized() || strings.TrimSpace(prev.ThreadID) != strings.TrimSpace(next.ThreadID) {
		return true
	}
	if strings.TrimSpace(prev.ActiveTurnID) != strings.TrimSpace(next.ActiveTurnID) || !prev.BusySince.Equal(next.BusySince) {
		return true
	}
	return todoWorkStateFromEmbeddedSnapshot(prev, false) != todoWorkStateFromEmbeddedSnapshot(next, false)
}

func embeddedSessionActivityFromSnapshot(projectPath string, snapshot codexapp.Snapshot) (service.EmbeddedSessionActivity, bool) {
	latestTurnKnown := snapshot.LatestTurnStateKnown
	latestTurnCompleted := snapshot.LatestTurnCompleted
	if !latestTurnKnown {
		latestTurnKnown = snapshot.Busy
		latestTurnCompleted = false
	}
	return embeddedSessionActivityFromSnapshotWithTurnState(projectPath, snapshot, latestTurnKnown, latestTurnCompleted)
}

func (m *Model) markClosedEmbeddedSessionSettled(projectPath string, snapshot codexapp.Snapshot) {
	if snapshot.IsClaudeSubagent() {
		return
	}
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" || strings.TrimSpace(snapshot.ThreadID) == "" {
		return
	}

	changed := false
	markSettled := func(project *model.ProjectSummary) {
		if project == nil || !closedEmbeddedSnapshotMatchesProject(*project, projectPath, snapshot) {
			return
		}
		if !project.LatestTurnStateKnown || !project.LatestTurnCompleted {
			project.LatestTurnStateKnown = true
			project.LatestTurnCompleted = true
			changed = true
		}
	}
	for i := range m.allProjects {
		markSettled(&m.allProjects[i])
	}
	for i := range m.archivedProjects {
		markSettled(&m.archivedProjects[i])
	}
	for i := range m.projects {
		markSettled(&m.projects[i])
	}
	for rootPath, family := range m.orphanedWorktreesByRoot {
		for i := range family {
			markSettled(&family[i])
		}
		m.orphanedWorktreesByRoot[rootPath] = family
	}
	markSettled(&m.detail.Summary)
	if changed {
		m.invalidateProjectRenderIndexes()
	}
}

func closedEmbeddedSnapshotMatchesProject(project model.ProjectSummary, projectPath string, snapshot codexapp.Snapshot) bool {
	if normalizeProjectPath(project.Path) != projectPath {
		return false
	}
	provider := embeddedProvider(snapshot)
	source := modelSessionSourceFromCodexProvider(provider)
	if source == model.SessionSourceUnknown {
		return false
	}
	_, snapshotID, _ := model.NormalizeSessionIdentity(source, embeddedSessionFormat(provider), snapshot.ThreadID, "")
	projectSource, projectID, _ := model.NormalizeSessionIdentity(
		project.LatestSessionSource,
		project.LatestSessionFormat,
		project.LatestSessionID,
		project.LatestRawSessionID,
	)
	return projectSource == source && projectID != "" && projectID == snapshotID
}

func embeddedSessionSettledActivityFromSnapshot(projectPath string, snapshot codexapp.Snapshot) (service.EmbeddedSessionActivity, bool) {
	if !snapshot.Started {
		return service.EmbeddedSessionActivity{}, false
	}
	// A read-only observer may report a recorded terminal turn, but closing or
	// losing the observer must never synthesize a completion for external work.
	if snapshot.IsClaudeSubagent() && (snapshot.Closed || !snapshot.LatestTurnStateKnown || !snapshot.LatestTurnCompleted) {
		return service.EmbeddedSessionActivity{}, false
	}
	return embeddedSessionActivityFromSnapshotWithTurnState(projectPath, snapshot, true, true)
}

func embeddedSessionActivityFromSnapshotWithTurnState(projectPath string, snapshot codexapp.Snapshot, latestTurnKnown, latestTurnCompleted bool) (service.EmbeddedSessionActivity, bool) {
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" {
		projectPath = normalizeProjectPath(snapshot.ProjectPath)
	}
	sessionID := strings.TrimSpace(snapshot.ThreadID)
	lastActivity := embeddedSnapshotActivityAt(snapshot)
	if lastActivity.IsZero() && snapshot.ControlSessionKey != "" && sessionID != "" {
		lastActivity = time.Now()
	}
	if projectPath == "" || sessionID == "" || lastActivity.IsZero() {
		return service.EmbeddedSessionActivity{}, false
	}
	latestTurnStartedAt := snapshot.ActiveSince()
	if snapshot.EmptyConversation && !embeddedSessionBlocksProviderSwitch(snapshot) {
		// Preserve the control binding, but opening a startup-only artifact is
		// not new work. A zero timestamp tells the service to record identity only.
		lastActivity = time.Time{}
	}
	return service.EmbeddedSessionActivity{
		ProjectPath:          projectPath,
		Source:               embeddedSessionSource(snapshot.Provider),
		SessionID:            sessionID,
		ControlSessionKey:    snapshot.ControlSessionKey,
		ObservedModel:        taskObservedModel(snapshot),
		Format:               embeddedSessionFormat(snapshot.Provider),
		LastActivityAt:       lastActivity,
		LatestTurnStartedAt:  latestTurnStartedAt,
		LatestTurnStateKnown: latestTurnKnown,
		LatestTurnCompleted:  latestTurnCompleted,
		WorkState:            todoWorkStateFromEmbeddedSnapshot(snapshot, latestTurnCompleted),
	}, true
}

func todoWorkStateFromEmbeddedSnapshot(snapshot codexapp.Snapshot, latestTurnCompleted bool) model.TodoWorkState {
	if snapshot.Closed || latestTurnCompleted {
		return model.TodoWorkStateIdle
	}
	if snapshot.PendingApproval != nil || snapshot.PendingToolInput != nil || snapshot.PendingElicitation != nil {
		return model.TodoWorkStateWaiting
	}
	if snapshot.BrowserActivity.Normalize().State == browserctl.SessionActivityStateWaitingForUser {
		return model.TodoWorkStateWaiting
	}
	if strings.TrimSpace(snapshot.LastError) != "" {
		return model.TodoWorkStateBlocked
	}
	if snapshot.Busy || strings.TrimSpace(snapshot.ActiveTurnID) != "" {
		return model.TodoWorkStateWorking
	}
	return model.TodoWorkStateIdle
}

func embeddedSessionSource(provider codexapp.Provider) model.SessionSource {
	switch provider.Normalized() {
	case codexapp.ProviderOpenCode:
		return model.SessionSourceOpenCode
	case codexapp.ProviderClaudeCode:
		return model.SessionSourceClaudeCode
	case codexapp.ProviderLCAgent:
		return model.SessionSourceLCAgent
	default:
		return model.SessionSourceCodex
	}
}

func embeddedSessionFormat(provider codexapp.Provider) string {
	switch provider.Normalized() {
	case codexapp.ProviderOpenCode:
		return "opencode_db"
	case codexapp.ProviderClaudeCode:
		return "claude_code"
	case codexapp.ProviderLCAgent:
		return "lcagent_jsonl"
	default:
		return "modern"
	}
}

func embeddedSnapshotActivityAt(snapshot codexapp.Snapshot) time.Time {
	if !snapshot.LastBusyActivityAt.IsZero() {
		return snapshot.LastBusyActivityAt
	}
	return snapshot.LastActivityAt
}

func (m Model) projectHasLiveCodexSession(projectPath string) bool {
	snapshot, ok := m.liveCodexSnapshot(projectPath)
	if !ok {
		return false
	}
	return snapshot.Started && !snapshot.Closed
}

func (m Model) liveCodexSnapshot(projectPath string) (codexapp.Snapshot, bool) {
	snapshot, ok := m.cachedLiveCodexSnapshot(projectPath)
	if !ok {
		return codexapp.Snapshot{}, false
	}
	return snapshot, true
}

func (m Model) launchCodexForSelection(forceNew bool, prompt string) (tea.Model, tea.Cmd) {
	return m.launchEmbeddedForSelection(codexapp.ProviderCodex, forceNew, prompt)
}

func (m Model) launchOpenCodeForSelection(forceNew bool, prompt string) (tea.Model, tea.Cmd) {
	return m.launchEmbeddedForSelection(codexapp.ProviderOpenCode, forceNew, prompt)
}

func (m Model) launchClaudeForSelection(forceNew bool, prompt string) (tea.Model, tea.Cmd) {
	return m.launchEmbeddedForSelection(codexapp.ProviderClaudeCode, forceNew, prompt)
}

func (m Model) launchLCAgentForSelection(forceNew bool, prompt string) (tea.Model, tea.Cmd) {
	return m.launchEmbeddedForSelection(codexapp.ProviderLCAgent, forceNew, prompt)
}

func (m Model) revealPendingEmbeddedOpen(projectPath string) (Model, bool) {
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" || m.codexPendingOpen == nil {
		return m, false
	}
	pendingPath := normalizeProjectPath(m.codexPendingOpen.projectPath)
	if pendingPath == "" || pendingPath != projectPath {
		return m, false
	}
	if current := m.codexComposerProjectPath(); current != "" && normalizeProjectPath(current) != pendingPath {
		m.persistCodexDraft(current)
	}
	m.codexPendingOpen.showWhilePending = true
	m.codexPendingOpen.hideOnOpen = false
	m.setCodexOpenRequestReveal(m.codexPendingOpen.requestID, true)
	m.loadCodexDraft(projectPath)
	_ = m.codexInput.Focus()
	label := m.codexPendingOpenProvider().Label()
	m.status = "Embedded " + label + " session is still starting..."
	return m, true
}

func (m Model) launchEmbeddedForSelection(provider codexapp.Provider, forceNew bool, prompt string) (tea.Model, tea.Cmd) {
	p, ok := m.selectedProject()
	if !ok {
		m.status = "No project selected"
		return m, nil
	}
	return m.launchEmbeddedForProject(p, provider, forceNew, prompt)
}

func (m Model) launchEmbeddedForProject(p model.ProjectSummary, provider codexapp.Provider, forceNew bool, prompt string) (tea.Model, tea.Cmd) {
	return m.launchEmbeddedForProjectWithOptions(p, provider, embeddedLaunchOptions{
		forceNew:   forceNew,
		prompt:     prompt,
		reveal:     true,
		userOpened: true,
	})
}

type embeddedLaunchOptions struct {
	activeWorkerKey          string
	taskAdmission            codexapp.TurnAdmission
	requireLiveIdle          bool
	requireLiveSession       bool
	requireExactIdleThread   bool
	backgroundOwnerAnswer    bool
	requireNoLiveSession     bool
	keepExistingProvider     bool
	submissionCheck          func() error
	dispatchMessageID        string
	recordActivity           func(context.Context, string, string) (model.EngineerActivity, error)
	modelSelection           control.EngineerModelSelection
	forceNew                 bool
	prompt                   string
	reveal                   bool
	resumeID                 string
	requireResumeID          bool
	continueInterruptedTurn  bool
	interruptedTurnID        string
	interruptedTurnStartedAt time.Time
	restartWarmup            bool
	// userOpened marks a launch the user asked for directly, unlike handoffs,
	// message deliveries, or restart recovery.
	userOpened bool
}

func (m Model) embeddedLaunchRequest(p model.ProjectSummary, provider codexapp.Provider, options embeddedLaunchOptions) codexapp.LaunchRequest {
	return codexapp.LaunchRequest{
		Provider:                   provider.Normalized(),
		TurnAdmission:              options.taskAdmission,
		SubmissionAdmission:        options.taskAdmission,
		ProjectPath:                p.Path,
		ResumeID:                   firstNonEmptyTrimmed(options.resumeID, m.selectedProjectSessionID(p, provider)),
		RequireResumeID:            options.requireResumeID,
		RequireLiveIdle:            options.requireLiveIdle,
		RequireLiveSession:         options.requireLiveSession,
		RequireExactIdleThread:     options.requireExactIdleThread,
		BackgroundOwnerAnswer:      options.backgroundOwnerAnswer,
		RequireNoLiveSession:       options.requireNoLiveSession,
		KeepExistingProvider:       options.keepExistingProvider,
		SubmissionCheck:            options.submissionCheck,
		ForceNew:                   options.forceNew,
		Prompt:                     options.prompt,
		InitialInput:               codexapp.Submission{ActiveWorkerKey: options.activeWorkerKey, EngineerDispatchMessageID: options.dispatchMessageID, RecordActivity: options.recordActivity},
		ContinueInterruptedTurn:    options.continueInterruptedTurn,
		InterruptedTurnID:          options.interruptedTurnID,
		InterruptedTurnStartedAt:   options.interruptedTurnStartedAt,
		Preset:                     m.currentCodexLaunchPreset(),
		ClaudePermissionMode:       m.currentClaudePermissionMode(),
		PlaywrightPolicy:           m.currentPlaywrightPolicy(),
		AppDataDir:                 m.appDataDir(),
		CodexHome:                  m.codexHome(),
		LCAgentPath:                m.lcagentPath(),
		LCAgentEnvFile:             m.lcagentEnvFile(),
		LCAgentOpenAIAPIKey:        m.openAIAPIKey(),
		LCAgentOpenRouterAPIKey:    m.openRouterAPIKey(),
		LCAgentDeepSeekAPIKey:      m.deepSeekAPIKey(),
		LCAgentMoonshotAPIKey:      m.moonshotAPIKey(),
		LCAgentXiaomiAPIKey:        m.xiaomiAPIKey(),
		LCAgentXiaomiBaseURL:       m.xiaomiBaseURL(),
		LCAgentZaiAPIKey:           m.zaiAPIKey(),
		LCAgentZaiBaseURL:          m.zaiBaseURL(),
		LCAgentOllamaAPIKey:        m.ollamaAPIKey(),
		LCAgentOllamaBaseURL:       m.ollamaBaseURL(),
		LCAgentOllamaModel:         m.ollamaModel(),
		LCAgentProviderAccessCheck: true,
		LCAgentRoutePreset:         m.lcagentRoutePreset(),
		LCAgentProvider:            m.lcagentProvider(),
		LCAgentAuto:                m.lcagentAuto(),
		LCAgentAdminWrite:          m.lcagentAdminWrite(),
		LCAgentToolProfile:         m.lcagentToolProfile(),
		LCAgentContextProfile:      m.lcagentContextProfile(),
		LCAgentRequestTimeout:      m.lcagentRequestTimeout(),
		LCAgentUtilityProvider:     m.lcagentUtilityProvider(),
		LCAgentUtilityModel:        m.lcagentUtilityModel(),
		LCAgentUtilityReasoning:    m.lcagentUtilityReasoning(),
		LCAgentVisionProvider:      m.lcagentVisionProvider(),
		LCAgentVisionModel:         m.lcagentVisionModel(),
		LCAgentVisionReasoning:     m.lcagentVisionReasoning(),
		LCAgentWebSearchBackend:    m.lcagentWebSearchBackend(),
		LCAgentWebSearchAPIKey:     m.lcagentWebSearchAPIKey(),
		LCAgentWebSearchEngineID:   m.lcagentWebSearchEngineID(),
		LCAgentWebSearchURL:        m.lcagentWebSearchURL(),
	}
}

func (m Model) launchEmbeddedForProjectWithOptions(p model.ProjectSummary, provider codexapp.Provider, options embeddedLaunchOptions) (tea.Model, tea.Cmd) {
	if m.staleWorktreeCleanupFinalizing(p.Path) {
		m.status = "Worktree cleanup is still settling; /clean opens progress"
		return m, nil
	}
	provider = provider.Normalized()
	if !options.restartWarmup {
		if entry, ok := m.restartWarmupForProject(p.Path); ok {
			m.status = fmt.Sprintf("Restart recovery is still warming up the saved %s session for %s. Please wait before opening it manually.", entry.Provider.Label(), firstNonEmptyTrimmed(entry.ProjectName, entry.ProjectPath))
			return m, nil
		}
	}
	if !options.forceNew && strings.TrimSpace(options.prompt) == "" {
		if pending := m.codexPendingOpen; pending != nil && normalizeProjectPath(pending.projectPath) == normalizeProjectPath(p.Path) {
			if pendingProvider := m.codexPendingOpenProvider(); pendingProvider != provider {
				m.status = fmt.Sprintf("The %s session is still opening. Wait for it to settle before opening %s.", pendingProvider.Label(), provider.Label())
				return m, nil
			}
		}
		if updated, ok := m.revealPendingEmbeddedOpen(p.Path); ok {
			rememberCmd := updated.rememberUserOpenedEmbeddedProvider(options, p.Path, updated.codexPendingOpenProvider())
			return updated, rememberCmd
		}
	}
	if !p.PresentOnDisk {
		m.status = provider.Label() + " launch requires a folder present on disk"
		return m, nil
	}
	if block, blocked := m.embeddedLaunchBlock(p, provider, options.forceNew); blocked {
		actionLabel := m.attentionDialogSessionActionLabel(p, block.BlockingProvider)
		hint := fmt.Sprintf("Finish or close the %s session, then try starting %s here again.", block.BlockingProvider.Label(), provider.Label())
		if actionLabel != "" {
			hint = fmt.Sprintf("%s to finish or close it, then try starting %s here again.", actionLabel, provider.Label())
		}
		m.showAttentionDialog(attentionDialogState{
			Title:           "Launch blocked",
			ProjectName:     projectNameForPicker(p, p.Path),
			ProjectPath:     p.Path,
			Message:         block.Message,
			Hint:            hint,
			PrimaryLabel:    actionLabel,
			PrimaryProvider: block.BlockingProvider,
		})
		return m, nil
	}
	if !options.forceNew && strings.TrimSpace(options.prompt) == "" && options.resumeID == "" && p.WorktreeKind == model.WorktreeKindLinked {
		if snapshot, ok := m.liveCodexSnapshot(p.Path); ok && snapshot.CanReplaceEmptyConversation() && (p.LatestSessionID == "" || p.ExternalLatestSessionID() == snapshot.ThreadID) {
			return m.showWorktreeWithoutEngineer(p, provider)
		}
	}
	replaceEmptySessionID := ""
	if !options.forceNew && strings.TrimSpace(options.prompt) == "" {
		recoverEmpty := false
		if snapshot, ok := m.liveCodexSnapshot(p.Path); ok && emptyEmbeddedSessionCanYield(snapshot, p) && provider == providerForSessionFormat(p.LatestSessionFormat) && options.resumeID == "" {
			options.resumeID = p.ExternalLatestSessionID()
			replaceEmptySessionID = snapshot.ThreadID
			recoverEmpty = true
		}
		if _, ok := m.liveEmbeddedSnapshotForProject(p.Path, provider); ok && !recoverEmpty {
			m.rememberEmbeddedProvider(provider)
			if !options.reveal {
				m.status = "Embedded " + provider.Label() + " session is already open in the background"
				return m, nil
			}
			rememberCmd := m.rememberUserOpenedEmbeddedProvider(options, p.Path, provider)
			updated, cmd := m.showCodexProject(p.Path, "Embedded "+provider.Label()+" session reopened. alt+up hides it.")
			return updated, batchCmds(cmd, rememberCmd)
		}
		if !recoverEmpty && m.hasRestorableEmbeddedSession(p.Path, provider) {
			m.rememberEmbeddedProvider(provider)
			if !options.reveal {
				m.status = "Embedded " + provider.Label() + " session is already available in the background"
				return m, nil
			}
			rememberCmd := m.rememberUserOpenedEmbeddedProvider(options, p.Path, provider)
			updated, cmd := m.showCodexProject(p.Path, "Embedded "+provider.Label()+" session reopened. alt+up hides it.")
			return updated, batchCmds(cmd, rememberCmd)
		}
	}

	if !options.forceNew && strings.TrimSpace(options.prompt) == "" && options.resumeID == "" && p.WorktreeKind == model.WorktreeKindLinked && p.LatestSessionID == "" {
		return m.showWorktreeWithoutEngineer(p, provider)
	}

	req := m.embeddedLaunchRequest(p, provider, options)
	req.ReplaceEmptySessionID = replaceEmptySessionID
	req.PendingModel = options.modelSelection.Model
	req.PinModel = req.PendingModel != ""
	req.PendingReasoning = options.modelSelection.ReasoningEffort
	if provider == codexapp.ProviderLCAgent && options.modelSelection.Model != "" {
		if !config.LCAgentUsesSingleModel(req.LCAgentRoutePreset) {
			req.LCAgentRoutePreset = ""
		}
		if options.modelSelection.ModelProvider != "" {
			req.LCAgentProvider = options.modelSelection.ModelProvider
		}
	}
	if err := req.Validate(); err != nil {
		m.status = err.Error()
		return m, nil
	}

	m.ensureCodexRuntime()
	if strings.TrimSpace(req.ResumeID) != "" {
		m.clearDismissedSuspendedTurn(req.ProjectPath, provider, req.ResumeID)
	}
	m.clearEmbeddedLaunchProviderOverride(p.Path)
	if options.forceNew {
		m.beginNewCodexPendingOpenWithVisibilityAndReveal(p.Path, provider, options.reveal, options.reveal)
	} else {
		m.beginCodexPendingOpenWithVisibilityAndReveal(p.Path, provider, options.reveal, options.reveal)
	}
	m.err = nil
	m.rememberEmbeddedProvider(provider)
	if options.forceNew {
		m.status = "Starting a new embedded " + provider.Label() + " session..."
	} else {
		m.status = "Opening embedded " + provider.Label() + " session..."
	}
	rememberCmd := m.rememberUserOpenedEmbeddedProvider(options, p.Path, provider)
	openCmd := m.openCodexSessionCmdWithVisibilityAndWarmup(req, options.reveal, options.restartWarmup)
	return m, batchCmds(openCmd, rememberCmd)
}

func (m Model) hasRestorableEmbeddedSession(projectPath string, provider codexapp.Provider) bool {
	session, ok := m.codexSession(projectPath)
	if !ok {
		return false
	}
	provider = provider.Normalized()
	if provider == "" {
		provider = codexapp.ProviderCodex
	}
	if snapshot, got := session.TrySnapshot(); got {
		return !snapshot.Closed && embeddedProvider(snapshot) == provider
	}
	if snapshot, ok := m.codexCachedSnapshot(projectPath); ok {
		return !snapshot.Closed && embeddedProvider(snapshot) == provider
	}
	return false
}

func (m Model) shouldStageEmbeddedLCAgentAfterSettingsSave(previous, saved config.EditableSettings) (string, bool) {
	projectPath := strings.TrimSpace(m.settingsEmbeddedProject)
	if projectPath == "" || m.settingsEmbeddedProvider.Normalized() != codexapp.ProviderLCAgent {
		return "", false
	}
	if !lcagentLaunchSettingsChanged(previous, saved) {
		return "", false
	}
	session, ok := m.codexSession(projectPath)
	if !ok {
		return "", false
	}
	if snapshot, got := session.TrySnapshot(); got {
		if snapshot.Closed || embeddedProvider(snapshot) != codexapp.ProviderLCAgent {
			return "", false
		}
		return projectPath, true
	}
	if snapshot, ok := m.codexCachedSnapshot(projectPath); ok {
		if snapshot.Closed || embeddedProvider(snapshot) != codexapp.ProviderLCAgent {
			return "", false
		}
	}
	return projectPath, true
}

func lcagentLaunchSettingsChanged(previous, saved config.EditableSettings) bool {
	return strings.TrimSpace(previous.LCAgentPath) != strings.TrimSpace(saved.LCAgentPath) ||
		strings.TrimSpace(previous.LCAgentEnvFile) != strings.TrimSpace(saved.LCAgentEnvFile) ||
		strings.TrimSpace(previous.OpenAIAPIKey) != strings.TrimSpace(saved.OpenAIAPIKey) ||
		strings.TrimSpace(previous.OpenRouterAPIKey) != strings.TrimSpace(saved.OpenRouterAPIKey) ||
		strings.TrimSpace(previous.DeepSeekAPIKey) != strings.TrimSpace(saved.DeepSeekAPIKey) ||
		strings.TrimSpace(previous.MoonshotAPIKey) != strings.TrimSpace(saved.MoonshotAPIKey) ||
		strings.TrimSpace(previous.XiaomiAPIKey) != strings.TrimSpace(saved.XiaomiAPIKey) ||
		strings.TrimSpace(previous.XiaomiBaseURL) != strings.TrimSpace(saved.XiaomiBaseURL) ||
		strings.TrimSpace(previous.ZaiAPIKey) != strings.TrimSpace(saved.ZaiAPIKey) ||
		strings.TrimSpace(previous.ZaiBaseURL) != strings.TrimSpace(saved.ZaiBaseURL) ||
		strings.TrimSpace(previous.LCAgentRoutePreset) != strings.TrimSpace(saved.LCAgentRoutePreset) ||
		strings.TrimSpace(previous.LCAgentProvider) != strings.TrimSpace(saved.LCAgentProvider) ||
		strings.TrimSpace(previous.EmbeddedLCAgentModel) != strings.TrimSpace(saved.EmbeddedLCAgentModel) ||
		strings.TrimSpace(previous.EmbeddedLCAgentReasoning) != strings.TrimSpace(saved.EmbeddedLCAgentReasoning) ||
		strings.TrimSpace(previous.LCAgentAuto) != strings.TrimSpace(saved.LCAgentAuto) ||
		previous.LCAgentAdminWrite != saved.LCAgentAdminWrite ||
		strings.TrimSpace(previous.LCAgentToolProfile) != strings.TrimSpace(saved.LCAgentToolProfile) ||
		strings.TrimSpace(previous.LCAgentContextProfile) != strings.TrimSpace(saved.LCAgentContextProfile) ||
		previous.LCAgentRequestTimeout != saved.LCAgentRequestTimeout ||
		strings.TrimSpace(previous.LCAgentUtilityProvider) != strings.TrimSpace(saved.LCAgentUtilityProvider) ||
		strings.TrimSpace(previous.LCAgentUtilityModel) != strings.TrimSpace(saved.LCAgentUtilityModel) ||
		strings.TrimSpace(previous.LCAgentUtilityReasoning) != strings.TrimSpace(saved.LCAgentUtilityReasoning) ||
		strings.TrimSpace(previous.LCAgentVisionProvider) != strings.TrimSpace(saved.LCAgentVisionProvider) ||
		strings.TrimSpace(previous.LCAgentVisionModel) != strings.TrimSpace(saved.LCAgentVisionModel) ||
		strings.TrimSpace(previous.LCAgentVisionReasoning) != strings.TrimSpace(saved.LCAgentVisionReasoning) ||
		previous.LCAgentMainVisionProvider != saved.LCAgentMainVisionProvider ||
		previous.LCAgentMainVisionModel != saved.LCAgentMainVisionModel ||
		strings.TrimSpace(previous.LCAgentWebSearchBackend) != strings.TrimSpace(saved.LCAgentWebSearchBackend) ||
		strings.TrimSpace(previous.LCAgentWebSearchAPIKey) != strings.TrimSpace(saved.LCAgentWebSearchAPIKey) ||
		strings.TrimSpace(previous.LCAgentWebSearchEngineID) != strings.TrimSpace(saved.LCAgentWebSearchEngineID) ||
		strings.TrimSpace(previous.LCAgentWebSearchURL) != strings.TrimSpace(saved.LCAgentWebSearchURL)
}

func (m Model) lcagentLaunchRequestFromSettings(projectPath string, settings config.EditableSettings) codexapp.LaunchRequest {
	pendingModel := strings.TrimSpace(settings.EmbeddedLCAgentModel)
	pendingReasoning := strings.TrimSpace(settings.EmbeddedLCAgentReasoning)
	if config.LCAgentHasBundledRoute(settings.LCAgentRoutePreset) {
		pendingModel = ""
		pendingReasoning = ""
	}
	return codexapp.LaunchRequest{
		Provider:                   codexapp.ProviderLCAgent,
		ProjectPath:                strings.TrimSpace(projectPath),
		PendingModel:               pendingModel,
		PendingReasoning:           pendingReasoning,
		PlaywrightPolicy:           settings.PlaywrightPolicy,
		AppDataDir:                 m.appDataDir(),
		CodexHome:                  m.codexHome(),
		LCAgentPath:                strings.TrimSpace(settings.LCAgentPath),
		LCAgentEnvFile:             strings.TrimSpace(settings.LCAgentEnvFile),
		LCAgentOpenAIAPIKey:        strings.TrimSpace(settings.OpenAIAPIKey),
		LCAgentOpenRouterAPIKey:    strings.TrimSpace(settings.OpenRouterAPIKey),
		LCAgentDeepSeekAPIKey:      strings.TrimSpace(settings.DeepSeekAPIKey),
		LCAgentMoonshotAPIKey:      strings.TrimSpace(settings.MoonshotAPIKey),
		LCAgentXiaomiAPIKey:        strings.TrimSpace(settings.XiaomiAPIKey),
		LCAgentXiaomiBaseURL:       strings.TrimSpace(settings.XiaomiBaseURL),
		LCAgentZaiAPIKey:           strings.TrimSpace(settings.ZaiAPIKey),
		LCAgentZaiBaseURL:          strings.TrimSpace(settings.ZaiBaseURL),
		LCAgentOllamaAPIKey:        strings.TrimSpace(settings.OllamaAPIKey),
		LCAgentOllamaBaseURL:       strings.TrimSpace(settings.OllamaBaseURL),
		LCAgentOllamaModel:         strings.TrimSpace(settings.OllamaModel),
		LCAgentProviderAccessCheck: true,
		LCAgentRoutePreset:         strings.TrimSpace(settings.LCAgentRoutePreset),
		LCAgentProvider:            strings.TrimSpace(settings.LCAgentProvider),
		LCAgentAuto:                strings.TrimSpace(settings.LCAgentAuto),
		LCAgentAdminWrite:          settings.LCAgentAdminWrite,
		LCAgentToolProfile:         strings.TrimSpace(settings.LCAgentToolProfile),
		LCAgentContextProfile:      strings.TrimSpace(settings.LCAgentContextProfile),
		LCAgentRequestTimeout:      settings.LCAgentRequestTimeout,
		LCAgentUtilityProvider:     strings.TrimSpace(settings.LCAgentUtilityProvider),
		LCAgentUtilityModel:        strings.TrimSpace(settings.LCAgentUtilityModel),
		LCAgentUtilityReasoning:    strings.TrimSpace(settings.LCAgentUtilityReasoning),
		LCAgentVisionProvider:      strings.TrimSpace(settings.LCAgentVisionProvider),
		LCAgentVisionModel:         strings.TrimSpace(settings.LCAgentVisionModel),
		LCAgentMainVisionProvider:  settings.LCAgentMainVisionProvider,
		LCAgentMainVisionModel:     settings.LCAgentMainVisionModel,
		LCAgentVisionReasoning:     strings.TrimSpace(settings.LCAgentVisionReasoning),
		LCAgentWebSearchBackend:    strings.TrimSpace(settings.LCAgentWebSearchBackend),
		LCAgentWebSearchAPIKey:     strings.TrimSpace(settings.LCAgentWebSearchAPIKey),
		LCAgentWebSearchEngineID:   strings.TrimSpace(settings.LCAgentWebSearchEngineID),
		LCAgentWebSearchURL:        strings.TrimSpace(settings.LCAgentWebSearchURL),
		RuntimeManager:             m.runtimeManager,
	}
}

func (m *Model) stageEmbeddedLCAgentSettingsCmd(projectPath string, settings config.EditableSettings) tea.Cmd {
	projectPath = strings.TrimSpace(projectPath)
	manager := m.codexManager
	req := m.lcagentLaunchRequestFromSettings(projectPath, settings)
	if settings.EmbeddedTarget(string(codexapp.ProviderLCAgent)).Follow {
		req.PendingReasoning = ""
	}
	req = m.enrichEmbeddedLaunchRequest(req)
	perfOpID := m.beginAILatencyOp("Embedded settings", projectPath, "LCAgent settings")
	return func() tea.Msg {
		startedAt := time.Now()
		if manager == nil {
			return codexSessionOpenedMsg{
				projectPath:  projectPath,
				perfOpID:     perfOpID,
				perfDuration: time.Since(startedAt),
				err:          fmt.Errorf("LCAgent manager unavailable"),
			}
		}
		if existing, ok := manager.Session(projectPath); ok {
			snapshot := existing.Snapshot()
			if embeddedProvider(snapshot) != codexapp.ProviderLCAgent {
				return codexActionMsg{
					projectPath:  projectPath,
					perfOpID:     perfOpID,
					perfDuration: time.Since(startedAt),
					status:       "Settings saved. New LCAgent sessions will use the saved configuration.",
				}
			}
			if snapshot.Closed {
				req.ResumeID = strings.TrimSpace(snapshot.ThreadID)
			}
			if !snapshot.Closed {
				stager, ok := existing.(interface {
					StageLaunchSettings(codexapp.LaunchRequest) error
				})
				if !ok {
					return codexActionMsg{projectPath: projectPath, perfOpID: perfOpID, perfDuration: time.Since(startedAt), err: fmt.Errorf("LCAgent session cannot stage configuration changes")}
				}
				if err := stager.StageLaunchSettings(req); err != nil {
					return codexActionMsg{projectPath: projectPath, perfOpID: perfOpID, perfDuration: time.Since(startedAt), err: err}
				}
				status := "Settings saved. LCAgent will use the new configuration for the next prompt."
				if snapshot.Busy {
					status += " The current turn continues."
				}
				selection := existing.Snapshot()
				stagedModel := firstNonEmptyTrimmed(selection.PendingModel, selection.Model)
				if selection.PendingModelProvider != "" && selection.PendingModel == "" && selection.PendingModelProvider != selection.ModelProvider {
					stagedModel = ""
				}
				return codexActionMsg{
					projectPath:   projectPath,
					status:        status,
					provider:      codexapp.ProviderLCAgent,
					model:         stagedModel,
					modelProvider: settingsLCAgentMainProvider(settings),
					reasoning:     settings.EmbeddedLCAgentReasoning,
					awaitSettle:   true,
					refreshView:   true,
					perfOpID:      perfOpID,
					perfDuration:  time.Since(startedAt),
				}
			}
		}
		if err := req.Validate(); err != nil {
			return codexSessionOpenedMsg{
				projectPath:  projectPath,
				perfOpID:     perfOpID,
				perfDuration: time.Since(startedAt),
				err:          err,
			}
		}
		session, _, err := manager.Open(req)
		if err != nil {
			return codexSessionOpenedMsg{
				projectPath:  projectPath,
				perfOpID:     perfOpID,
				perfDuration: time.Since(startedAt),
				err:          err,
			}
		}
		snapshot := session.Snapshot()
		return codexSessionOpenedMsg{
			projectPath:      projectPath,
			snapshot:         snapshot,
			status:           "Settings saved. LCAgent is ready with the new configuration.",
			visibleStatus:    "Settings saved. LCAgent is ready with the new configuration.",
			backgroundStatus: "Settings saved. LCAgent is ready in the background.",
			perfOpID:         perfOpID,
			perfDuration:     time.Since(startedAt),
		}
	}
}

func (m Model) appDataDir() string {
	if path := strings.TrimSpace(m.appDataDirPath); path != "" {
		return path
	}
	return config.Default().DataDir
}

func (m Model) embeddedLaunchDBPath() string {
	if path := strings.TrimSpace(m.appDBPath); path != "" {
		return path
	}
	return filepath.Join(m.appDataDir(), brand.DBFileName)
}

func (m Model) embeddedLaunchTodoCaptureMode() todocapture.CaptureMode {
	if m.settingsBaseline == nil {
		return todocapture.ModeOff
	}
	return todocapture.NormalizeCaptureMode(m.settingsBaseline.EngineerTodoCaptureMode)
}

func (m Model) codexHome() string {
	if path := strings.TrimSpace(m.codexHomePath); path != "" {
		return path
	}
	return strings.TrimSpace(config.Default().CodexHome)
}

func (m Model) openAIAPIKey() string {
	return strings.TrimSpace(m.currentSettingsBaseline().OpenAIAPIKey)
}

func (m Model) openRouterAPIKey() string {
	return strings.TrimSpace(m.currentSettingsBaseline().OpenRouterAPIKey)
}

func (m Model) deepSeekAPIKey() string {
	return strings.TrimSpace(m.currentSettingsBaseline().DeepSeekAPIKey)
}

func (m Model) moonshotAPIKey() string {
	return strings.TrimSpace(m.currentSettingsBaseline().MoonshotAPIKey)
}

func (m Model) xiaomiAPIKey() string {
	return strings.TrimSpace(m.currentSettingsBaseline().XiaomiAPIKey)
}

func (m Model) xiaomiBaseURL() string {
	return strings.TrimSpace(m.currentSettingsBaseline().XiaomiBaseURL)
}

func (m Model) zaiAPIKey() string {
	return strings.TrimSpace(m.currentSettingsBaseline().ZaiAPIKey)
}

func (m Model) zaiBaseURL() string {
	return strings.TrimSpace(m.currentSettingsBaseline().ZaiBaseURL)
}

func (m Model) ollamaAPIKey() string {
	return strings.TrimSpace(m.currentSettingsBaseline().OllamaAPIKey)
}

func (m Model) ollamaBaseURL() string {
	return strings.TrimSpace(m.currentSettingsBaseline().OllamaBaseURL)
}

func (m Model) ollamaModel() string {
	return strings.TrimSpace(m.currentSettingsBaseline().OllamaModel)
}

func (m Model) lcagentPath() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentPath)
}

func (m Model) lcagentEnvFile() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentEnvFile)
}

func (m Model) lcagentRoutePreset() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentRoutePreset)
}

func (m Model) lcagentProvider() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentProvider)
}

func (m Model) lcagentAuto() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentAuto)
}

func (m Model) lcagentAdminWrite() bool {
	return m.currentSettingsBaseline().LCAgentAdminWrite
}

func (m Model) lcagentToolProfile() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentToolProfile)
}

func (m Model) lcagentContextProfile() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentContextProfile)
}

func (m Model) lcagentRequestTimeout() time.Duration {
	return m.currentSettingsBaseline().LCAgentRequestTimeout
}

func (m Model) lcagentUtilityProvider() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentUtilityProvider)
}

func (m Model) lcagentUtilityModel() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentUtilityModel)
}

func (m Model) lcagentUtilityReasoning() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentUtilityReasoning)
}

func (m Model) lcagentVisionProvider() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentVisionProvider)
}

func (m Model) lcagentVisionModel() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentVisionModel)
}

func (m Model) lcagentVisionReasoning() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentVisionReasoning)
}

func (m Model) lcagentWebSearchBackend() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentWebSearchBackend)
}

func (m Model) lcagentWebSearchAPIKey() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentWebSearchAPIKey)
}

func (m Model) lcagentWebSearchEngineID() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentWebSearchEngineID)
}

func (m Model) lcagentWebSearchURL() string {
	return strings.TrimSpace(m.currentSettingsBaseline().LCAgentWebSearchURL)
}

type embeddedLaunchBlock struct {
	Message          string
	BlockingProvider codexapp.Provider
}

func (m Model) embeddedLaunchBlock(project model.ProjectSummary, requested codexapp.Provider, forceNew bool) (embeddedLaunchBlock, bool) {
	requested = requested.Normalized()
	if requested == "" {
		requested = codexapp.ProviderCodex
	}
	if project.Path == "" {
		return embeddedLaunchBlock{}, false
	}
	if snapshot, ok := m.liveCodexSnapshot(project.Path); ok {
		liveProvider := embeddedProvider(snapshot)
		if liveProvider == requested {
			return embeddedLaunchBlock{}, false
		}
		if emptyEmbeddedSessionCanYield(snapshot, project) && requested == providerForSessionFormat(project.LatestSessionFormat) {
			return embeddedLaunchBlock{}, false
		}
		if snapshot.Started && !snapshot.Closed {
			// A fresh launch may replace LCR's read-only view without touching
			// the provider process that owns the external session. Keep ordinary
			// opens blocked so an accidental provider switch remains impossible.
			if forceNew && snapshot.BusyExternal {
				return embeddedLaunchBlock{}, false
			}
			blocking := embeddedSessionBlocksProviderSwitch(snapshot)
			if blocking || !forceNew {
				message := fmt.Sprintf("This project already has an open embedded %s session. Close it before starting %s here.", liveProvider.Label(), requested.Label())
				if blocking {
					message = fmt.Sprintf("This project already has an active embedded %s session. Finish or close it before starting %s here.", liveProvider.Label(), requested.Label())
				}
				return embeddedLaunchBlock{
					Message:          message,
					BlockingProvider: liveProvider,
				}, true
			}
		}
	} else if managedProvider, ok := m.managedEmbeddedProviderForProject(project.Path); ok {
		if managedProvider != requested {
			return embeddedLaunchBlock{
				Message:          fmt.Sprintf("This project already has an open embedded %s session. Close it before starting %s here.", managedProvider.Label(), requested.Label()),
				BlockingProvider: managedProvider,
			}, true
		}
		return embeddedLaunchBlock{}, false
	}
	latestProvider := providerForSessionFormat(project.LatestSessionFormat)
	if latestProvider == "" || latestProvider == requested {
		return embeddedLaunchBlock{}, false
	}
	if !projectLatestSessionBlocksProviderSwitch(project, m.currentTime(), m.embeddedLaunchProtectionWindow()) {
		return embeddedLaunchBlock{}, false
	}
	return embeddedLaunchBlock{
		Message:          fmt.Sprintf("This project already has an unfinished %s session. Finish or close it before starting %s here.", latestProvider.Label(), requested.Label()),
		BlockingProvider: latestProvider,
	}, true
}

func embeddedSessionBlocksProviderSwitch(snapshot codexapp.Snapshot) bool {
	if !snapshot.Started || snapshot.Closed {
		return false
	}
	if snapshot.Busy || snapshot.BusyExternal || strings.TrimSpace(snapshot.ActiveTurnID) != "" {
		return true
	}
	if snapshot.PendingApproval != nil || snapshot.PendingToolInput != nil || snapshot.PendingElicitation != nil {
		return true
	}
	switch snapshot.Phase {
	case codexapp.SessionPhaseRunning, codexapp.SessionPhaseFinishing, codexapp.SessionPhaseReconciling, codexapp.SessionPhaseStalled, codexapp.SessionPhaseExternal:
		return true
	default:
		return false
	}
}

func projectLatestSessionBlocksProviderSwitch(project model.ProjectSummary, now time.Time, protectionWindow time.Duration) bool {
	if !project.LatestTurnStateKnown || project.LatestTurnCompleted {
		return false
	}
	if project.LatestSessionLastEventAt.IsZero() {
		return true
	}
	if protectionWindow <= 0 || now.IsZero() {
		return true
	}
	return now.Sub(project.LatestSessionLastEventAt) <= protectionWindow
}

func (m Model) embeddedLaunchProtectionWindow() time.Duration {
	settings := m.currentSettingsBaseline()
	if settings.StuckThreshold > 0 {
		return settings.StuckThreshold
	}
	if settings.ActiveThreshold > 0 {
		return settings.ActiveThreshold
	}
	return config.Default().StuckThreshold
}

func (m Model) selectedProjectCodexSessionID(project model.ProjectSummary) string {
	return m.selectedProjectSessionID(project, codexapp.ProviderCodex)
}

func (m Model) liveEmbeddedSnapshotForProject(projectPath string, provider codexapp.Provider) (codexapp.Snapshot, bool) {
	projectPath = strings.TrimSpace(projectPath)
	provider = provider.Normalized()
	if projectPath == "" || provider == "" {
		return codexapp.Snapshot{}, false
	}
	snapshot, ok := m.cachedLiveCodexSnapshot(projectPath)
	if !ok {
		return codexapp.Snapshot{}, false
	}
	if strings.TrimSpace(snapshot.ThreadID) == "" {
		return codexapp.Snapshot{}, false
	}
	if embeddedProvider(snapshot) != provider {
		return codexapp.Snapshot{}, false
	}
	return snapshot, true
}

func (m Model) selectedProjectSessionID(project model.ProjectSummary, provider codexapp.Provider) string {
	if snapshot, ok := m.liveEmbeddedSnapshotForProject(project.Path, provider); ok {
		return strings.TrimSpace(snapshot.ThreadID)
	}
	if m.detail.Summary.Path == project.Path {
		for _, session := range m.detail.Sessions {
			sessionID := session.ExternalID()
			if providerForSessionFormat(session.Format) == provider.Normalized() && strings.TrimSpace(sessionID) != "" {
				return sessionID
			}
		}
	}
	if providerForSessionFormat(project.LatestSessionFormat) == provider.Normalized() {
		return strings.TrimSpace(project.ExternalLatestSessionID())
	}
	if codexProviderFromSessionSource(project.LastOpenedSessionSource) == provider.Normalized() {
		return project.LastOpenedProviderSessionID
	}
	return ""
}

func (m Model) currentCodexLaunchPreset() codexcli.Preset {
	settings := m.currentSettingsBaseline()
	if settings.CodexLaunchPreset == "" {
		return codexcli.DefaultPreset()
	}
	return settings.CodexLaunchPreset
}

func (m Model) currentClaudePermissionMode() claudecli.PermissionMode {
	settings := m.currentSettingsBaseline()
	if settings.ClaudePermissionMode == "" {
		return claudecli.DefaultPermissionMode()
	}
	return settings.ClaudePermissionMode
}

// currentClaudeOutputStyle returns the saved default output style. An unknown
// name is not rejected here; the session validates it against the style files
// on disk and falls back to Claude Code's default.
func (m Model) currentClaudeOutputStyle() string {
	return strings.TrimSpace(m.currentSettingsBaseline().EmbeddedClaudeOutputStyle)
}

func (m Model) currentPlaywrightPolicy() browserctl.Policy {
	return m.currentSettingsBaseline().PlaywrightPolicy.Normalize()
}

func providerForSessionFormat(format string) codexapp.Provider {
	switch strings.TrimSpace(format) {
	case "modern", "legacy":
		return codexapp.ProviderCodex
	case "opencode_db":
		return codexapp.ProviderOpenCode
	case "claude_code":
		return codexapp.ProviderClaudeCode
	case "lcagent_jsonl":
		return codexapp.ProviderLCAgent
	default:
		return ""
	}
}

func preferredEmbeddedProviderFromProjectSummary(project model.ProjectSummary) codexapp.Provider {
	if provider := codexProviderFromSessionSource(project.LastOpenedSessionSource); provider != "" {
		return provider
	}
	if provider := providerForSessionFormat(project.LatestSessionFormat); provider != "" {
		return provider
	}
	if provider := codexProviderFromSessionSource(project.PreferredSessionSource); provider != "" {
		return provider
	}
	return codexapp.ProviderCodex
}

func (m Model) preferredEmbeddedProviderForProject(project model.ProjectSummary) codexapp.Provider {
	if snapshot, ok := m.liveCodexSnapshot(project.Path); ok {
		if emptyEmbeddedSessionCanYield(snapshot, project) {
			return providerForSessionFormat(project.LatestSessionFormat)
		}
		return embeddedProvider(snapshot)
	}
	if provider, ok := m.managedEmbeddedProviderForProject(project.Path); ok {
		return provider
	}
	if provider, ok := m.embeddedLaunchProviderOverride(project.Path); ok {
		return provider
	}
	return preferredEmbeddedProviderFromProjectSummary(project)
}

// An idle startup-only artifact must not pin Enter to the wrong session once
// the scanner has found an actual conversation. Keep fresh, deliberately opened
// composers and any active or uncertain session under the existing protections.
func emptyEmbeddedSessionCanYield(snapshot codexapp.Snapshot, project model.ProjectSummary) bool {
	provider := providerForSessionFormat(project.LatestSessionFormat)
	return snapshot.CanReplaceEmptyConversation() &&
		project.LatestTurnStateKnown && project.ExternalLatestSessionID() != "" &&
		provider != "" && (provider != embeddedProvider(snapshot) || project.ExternalLatestSessionID() != snapshot.ThreadID)
}

func (m Model) managedEmbeddedProviderForProject(projectPath string) (codexapp.Provider, bool) {
	if m.codexManager == nil {
		return "", false
	}
	provider, ok := m.codexManager.SessionProvider(projectPath)
	if !ok {
		return "", false
	}
	if cached, cachedOK := m.codexCachedSnapshot(projectPath); cachedOK && cached.Closed && embeddedProvider(cached) == provider {
		return "", false
	}
	return provider, true
}

func embeddedLaunchProviderOptions() []codexapp.Provider {
	return []codexapp.Provider{
		codexapp.ProviderCodex,
		codexapp.ProviderOpenCode,
		codexapp.ProviderClaudeCode,
		codexapp.ProviderLCAgent,
	}
}

func (m Model) initialEmbeddedProviderForNewItem(requested codexapp.Provider) (codexapp.Provider, string) {
	if provider := explicitEmbeddedProvider(requested); provider != "" {
		return provider, ""
	}
	return m.defaultEmbeddedProviderForNewItem()
}

func (m Model) defaultEmbeddedProviderForNewItem() (codexapp.Provider, string) {
	if provider := explicitEmbeddedProvider(m.lastEmbeddedProvider); provider != "" {
		return provider, "last used"
	}
	if provider, ok := m.latestProjectListEmbeddedProvider(); ok {
		return provider, "last used"
	}
	if project, ok := m.selectedProject(); ok {
		if provider, ok := m.embeddedProviderHintForProject(project); ok {
			return provider, "selected project"
		}
	}
	if provider := embeddedProviderFromAIBackend(m.currentSettingsBaseline().AIBackend); provider != "" {
		return provider, "configured backend"
	}
	return codexapp.ProviderCodex, "built-in default"
}

func (m Model) latestProjectListEmbeddedProvider() (codexapp.Provider, bool) {
	projects := m.allProjects
	if len(projects) == 0 {
		projects = m.projects
	}
	var latest time.Time
	var selected codexapp.Provider
	for _, project := range projects {
		provider := providerForSessionFormat(project.LatestSessionFormat)
		if provider == "" {
			continue
		}
		at := project.LatestSessionLastEventAt
		if at.IsZero() {
			at = project.LastActivity
		}
		if selected == "" || at.After(latest) {
			selected = provider
			latest = at
		}
	}
	if selected == "" {
		return "", false
	}
	return selected, true
}

func (m Model) embeddedProviderHintForProject(project model.ProjectSummary) (codexapp.Provider, bool) {
	if snapshot, ok := m.liveCodexSnapshot(project.Path); ok {
		if provider := explicitEmbeddedProvider(embeddedProvider(snapshot)); provider != "" {
			return provider, true
		}
	}
	if provider, ok := m.embeddedLaunchProviderOverride(project.Path); ok {
		return provider, true
	}
	if provider := codexProviderFromSessionSource(project.LastOpenedSessionSource); provider != "" {
		return provider, true
	}
	if provider := providerForSessionFormat(project.LatestSessionFormat); provider != "" {
		return provider, true
	}
	if provider := codexProviderFromSessionSource(project.PreferredSessionSource); provider != "" {
		return provider, true
	}
	return "", false
}

func embeddedProviderFromAIBackend(backend config.AIBackend) codexapp.Provider {
	switch backend {
	case config.AIBackendCodex:
		return codexapp.ProviderCodex
	case config.AIBackendOpenCode:
		return codexapp.ProviderOpenCode
	case config.AIBackendClaude:
		return codexapp.ProviderClaudeCode
	default:
		return ""
	}
}

func (m *Model) rememberEmbeddedProvider(provider codexapp.Provider) {
	if m == nil {
		return
	}
	if provider := explicitEmbeddedProvider(provider); provider != "" {
		m.lastEmbeddedProvider = provider
	}
}

func (m *Model) rememberUserOpenedEmbeddedProvider(options embeddedLaunchOptions, projectPath string, provider codexapp.Provider) tea.Cmd {
	if !options.userOpened {
		return nil
	}
	return m.rememberOpenedEmbeddedProvider(projectPath, provider)
}

// rememberOpenedEmbeddedProvider records the agent the user opened in a
// project, so Enter and restarts reopen it rather than whichever agent's
// session saw activity last. Only direct user opens should call this.
func (m *Model) rememberOpenedEmbeddedProvider(projectPath string, provider codexapp.Provider) tea.Cmd {
	if m == nil {
		return nil
	}
	path := filepath.Clean(strings.TrimSpace(projectPath))
	source := modelSessionSourceFromCodexProvider(provider)
	if path == "" || path == "." || source == model.SessionSourceUnknown {
		return nil
	}
	changed := false
	remember := func(projects []model.ProjectSummary) {
		for i := range projects {
			if filepath.Clean(projects[i].Path) == path && projects[i].LastOpenedSessionSource != source {
				projects[i].LastOpenedSessionSource = source
				projects[i].LastOpenedProviderSessionID = ""
				changed = true
			}
		}
	}
	remember(m.allProjects)
	remember(m.archivedProjects)
	remember(m.projects)
	if filepath.Clean(m.detail.Summary.Path) == path && m.detail.Summary.LastOpenedSessionSource != source {
		m.detail.Summary.LastOpenedSessionSource = source
		m.detail.Summary.LastOpenedProviderSessionID = ""
		changed = true
	}
	if !changed || m.svc == nil || m.svc.Store() == nil || m.isAgentTaskProjectPath(path) {
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := m.actionContext(tuiQuickActionTimeout)
		defer cancel()
		err := m.svc.Store().SetProjectLastOpenedSessionSource(ctx, path, source)
		if errors.Is(err, sql.ErrNoRows) {
			err = nil
		}
		err = timeoutActionError(err, tuiQuickActionTimeout, "remembering the opened agent")
		return projectLastOpenedAgentSavedMsg{path: path, err: err}
	}
}

func (m Model) embeddedLaunchProviderOverride(projectPath string) (codexapp.Provider, bool) {
	key := normalizeProjectPath(projectPath)
	if key == "" || len(m.embeddedProviderOverrides) == 0 {
		return "", false
	}
	provider := explicitEmbeddedProvider(m.embeddedProviderOverrides[key])
	if provider == "" {
		return "", false
	}
	return provider, true
}

func (m *Model) setEmbeddedLaunchProviderOverride(projectPath string, provider codexapp.Provider) {
	if m == nil {
		return
	}
	key := normalizeProjectPath(projectPath)
	provider = explicitEmbeddedProvider(provider)
	if key == "" || provider == "" {
		return
	}
	if m.embeddedProviderOverrides == nil {
		m.embeddedProviderOverrides = make(map[string]codexapp.Provider)
	}
	m.embeddedProviderOverrides[key] = provider
}

func (m *Model) clearEmbeddedLaunchProviderOverride(projectPath string) {
	if m == nil || len(m.embeddedProviderOverrides) == 0 {
		return
	}
	key := normalizeProjectPath(projectPath)
	if key == "" {
		return
	}
	delete(m.embeddedProviderOverrides, key)
}

func explicitEmbeddedProvider(provider codexapp.Provider) codexapp.Provider {
	if strings.TrimSpace(string(provider)) == "" {
		return ""
	}
	return provider.Normalized()
}

func (m Model) currentEmbeddedLaunchLabel() string {
	if project, ok := m.selectedProject(); ok {
		if resolver, exists := m.mergeConflictResolverForProject(project.Path); exists && resolver.inspectableOnProjectOpen() {
			return "resolver"
		}
		return m.preferredEmbeddedProviderForProject(project).Label()
	}
	return codexapp.ProviderCodex.Label()
}

func (m Model) showWorktreeWithoutEngineer(p model.ProjectSummary, provider codexapp.Provider) (tea.Model, tea.Cmd) {
	m.showAttentionDialog(attentionDialogState{
		Title: "Engineer not started", ProjectPath: p.Path, ProjectName: p.Name,
		Message:      "This worktree has no engineer session with work. No task has been started here.",
		Hint:         "Choose the TODO to retry its launch, or select this existing worktree in the TODO launcher.",
		PrimaryLabel: "Start engineer", PrimaryProvider: provider, StartTodoProject: &p, DismissLabel: "Close",
	})
	return m, nil
}
