package codexapp

import (
	"fmt"
	"log"
	"strings"
	"time"

	"lcroom/internal/browserctl"
	"lcroom/internal/codexstate"
)

func newAppServerSession(req LaunchRequest, notify func()) (Session, error) {
	if resumeID := strings.TrimSpace(req.ResumeID); resumeID != "" {
		rootID, err := codexstate.ThreadRootID(req.CodexHome, resumeID)
		if err != nil {
			log.Printf("WARN codexapp: resolve Codex root thread resume_id=%q err=%v", resumeID, err)
		} else if rootID = strings.TrimSpace(rootID); rootID != "" {
			req.ResumeID = rootID
		}
	}
	policy := req.PlaywrightPolicy.Normalize()
	ensureManagedPlaywrightSessionKey(&req)
	ensureTodoCaptureSessionKey(&req)
	reconnectTranscript := cloneTranscriptEntries(req.ReconnectTranscript)
	var rolloutResumeState codexRolloutResumeState
	if strings.TrimSpace(req.ResumeID) != "" {
		state, err := loadCodexRolloutResumeState(req)
		if err != nil {
			log.Printf("WARN codexapp: recover Codex rollout state thread_id=%q err=%v", strings.TrimSpace(req.ResumeID), err)
		} else {
			rolloutResumeState = state
			if len(state.Transcript) > 0 {
				reconnectTranscript = mergeReconnectTranscriptSnapshots(reconnectTranscript, state.Transcript)
			}
		}
	}
	s := &appServerSession{
		sessionModelBinding:   req.binding,
		turnAdmission:         turnAdmissionForLaunch(req),
		projectPath:           req.ProjectPath,
		ephemeral:             req.ephemeral,
		preset:                req.Preset,
		notify:                notify,
		playwrightPolicy:      policy,
		playwrightMCPExpected: shouldShadowPlaywrightSkill(policy),
		runtimeMCPExpected:    shouldShadowRuntimeSkill(req),
		reportContract:        req.ReportContract, userName: req.UserName,
		imageReviewEnabled:        req.ImageReviewEnabled,
		controlSessionKey:         strings.TrimSpace(req.TodoCaptureSessionKey),
		managedBrowserSessionKey:  strings.TrimSpace(req.ManagedBrowserSessionKey),
		dataDir:                   strings.TrimSpace(req.AppDataDir),
		runtimeManager:            req.RuntimeManager,
		workspaceContract:         normalizeWorkspaceContract(req.WorkspaceContract),
		workspaceExcursionHandler: req.WorkspaceExcursionHandler,
		pending:                   make(map[string]chan rpcEnvelope),
		exitCh:                    make(chan struct{}),
		activeItems:               make(map[string]struct{}),
		entryIndex:                make(map[string]int),
		historyLoadedTurns:        make(map[string]struct{}),
		browserActivity:           browserctl.DefaultSessionActivity(policy),
		mcpServerStartup:          make(map[string]mcpServerStartupState),
		status:                    "Starting Codex app-server...",
		lastActivityAt:            time.Now(),
		reconnectThreadID:         strings.TrimSpace(req.ResumeID),
		reconnectTranscript:       reconnectTranscript,
		rolloutResumeState:        rolloutResumeState,
		workspaceExcursionItems:   make(map[string]struct{}),
	}
	s.applyRolloutResumeStateLocked(rolloutResumeState)
	if err := s.start(req); err != nil {
		_ = s.Close()
		return nil, err
	}
	return s, nil
}

func (s *appServerSession) ProjectPath() string {
	return s.projectPath
}

func (s *appServerSession) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.promoteHardStalledBusyLocked(time.Now())
	entries, transcript := s.exportedTranscriptLocked()
	snapshot := s.stateSnapshotLocked()
	snapshot.Entries = entries
	snapshot.Transcript = transcript
	return snapshot
}

func (s *appServerSession) TrySnapshot() (Snapshot, bool) {
	if !s.mu.TryLock() {
		return Snapshot{}, false
	}
	defer s.mu.Unlock()
	s.promoteHardStalledBusyLocked(time.Now())
	entries, transcript := s.exportedTranscriptLocked()
	snapshot := s.stateSnapshotLocked()
	snapshot.Entries = entries
	snapshot.Transcript = transcript
	return snapshot, true
}

func (s *appServerSession) StateSnapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.promoteHardStalledBusyLocked(time.Now())
	return s.stateSnapshotLocked()
}

func (s *appServerSession) TryStateSnapshot() (Snapshot, bool) {
	if !s.mu.TryLock() {
		return Snapshot{}, false
	}
	defer s.mu.Unlock()
	s.promoteHardStalledBusyLocked(time.Now())
	return s.stateSnapshotLocked(), true
}

func (s *appServerSession) stateSnapshotLocked() Snapshot {
	tokenUsage := exportedTokenUsageSnapshot(s.tokenUsage)
	usageWindows := exportedUsageWindowsSnapshot(s.rateLimits, s.rateLimitsByID)
	tier := s.serviceTier
	if s.fastMode != nil && !s.busy && !s.busyExternal && s.activeTurnID == "" && s.fastModeApplied != "" {
		tier = s.fastModeApplied
	}
	if s.closed && s.fastMode != nil {
		tier = s.fastMode.value.Load().Tier
	}
	return Snapshot{
		Provider:                 ProviderCodex,
		ProjectPath:              s.projectPath,
		ImageReviewEnabled:       s.imageReviewEnabled,
		ThreadID:                 s.threadID,
		Preset:                   s.preset,
		BrowserActivity:          s.browserActivity.Normalize(),
		ControlInput:             s.controlInput,
		ControlSessionKey:        strings.TrimSpace(s.controlSessionKey),
		ManagedBrowserSessionKey: strings.TrimSpace(s.managedBrowserSessionKey),
		CurrentBrowserPageURL:    strings.TrimSpace(s.currentBrowserPageURL),
		CurrentBrowserPageStale:  s.currentBrowserPageStale,
		TranscriptRevision:       s.transcriptRevision,
		Phase:                    s.phaseLocked(),
		Started:                  s.started,
		Busy:                     s.busy,
		BusyExternal:             s.busyExternal,
		Compacting:               s.compacting,
		BusySince:                s.busySince,
		LastBusyActivityAt:       s.lastBusyActivityAt,
		Closed:                   s.closed,
		ActiveTurnID:             s.activeTurnID,
		LatestTurnStartedAt:      s.latestTurnStartedAt,
		LatestTurnStateKnown:     s.latestTurnStateKnown,
		LatestTurnCompleted:      s.latestTurnCompleted,
		HistoryHasMore:           s.historyHasMore,
		HistoryLoading:           s.historyLoading,
		HistoryLoadError:         s.historyLoadError,
		PendingApproval:          cloneApprovalRequest(s.pendingApproval),
		PendingToolInput:         cloneToolInputRequest(s.pendingToolInput),
		PendingElicitation:       cloneElicitationRequest(s.pendingElicitation),
		ActivityPreview:          activityPreviewFromInternalEntries(s.entries),
		Status:                   s.status,
		LastError:                s.lastError,
		LastSystemNotice:         s.lastSystemNotice,
		LastActivityAt:           s.lastActivityAt,
		CurrentCWD:               s.currentCWD,
		Model:                    s.model,
		ModelProvider:            s.modelProvider,
		ReasoningEffort:          s.reasoningEffort,
		ServiceTier:              tier,
		FastMode:                 s.fastModeSnapshotLocked(),
		PinnedModel:              s.sessionModelBinding.pinnedModel(),
		PendingModel:             s.pendingModel,
		PendingReasoning:         s.pendingReasoning,
		MCPUsage:                 exportedMCPUsageSnapshot(s.mcpUsage),
		TokenUsage:               tokenUsage,
		UsageWindows:             usageWindows,
		Goal:                     cloneThreadGoal(s.goal),
	}
}

func (s *appServerSession) invalidateTranscriptCacheLocked() {
	s.transcriptCache.invalidate(&s.transcriptRevision)
}

func (s *appServerSession) exportedTranscriptLocked() ([]TranscriptEntry, string) {
	if !s.transcriptCache.ready || s.transcriptCache.revision != s.transcriptRevision {
		entries := exportTranscriptEntries(s.entries)
		for i := range entries {
			if entries[i].Kind == TranscriptUser {
				entries[i].Activity = s.engineerActivity[entries[i].ItemID]
			}
		}
		s.transcriptCache.entries = entries
		s.transcriptCache.transcript = buildTranscriptText(ProviderCodex, entries, "\n\n", false)
		s.transcriptCache.revision = s.transcriptRevision
		s.transcriptCache.ready = true
	}
	return cloneTranscriptEntries(s.transcriptCache.entries), s.transcriptCache.transcript
}

func newEmbeddedSession(req LaunchRequest, notify func()) (Session, error) {
	switch req.Provider.Normalized() {
	case ProviderOpenCode:
		return newOpenCodeSession(req, notify)
	case ProviderClaudeCode:
		return newClaudeCodeSession(req, notify)
	case ProviderLCAgent:
		return newLCAgentSession(req, notify)
	default:
		return newAppServerSession(req, notify)
	}
}

func (s *appServerSession) phaseLocked() SessionPhase {
	switch {
	case s.closed:
		return SessionPhaseClosed
	case s.busyExternal:
		return SessionPhaseExternal
	case s.compacting:
		return SessionPhaseReconciling
	case s.stalled:
		return SessionPhaseStalled
	case s.reconciling:
		return SessionPhaseReconciling
	case s.pendingCompletion != nil && s.busy:
		return SessionPhaseFinishing
	case s.busy:
		return SessionPhaseRunning
	default:
		return SessionPhaseIdle
	}
}

func (s *appServerSession) setBusyLocked(turnID string, external bool) {
	s.updateBusyLocked(turnID, external, true)
}

func (s *appServerSession) restoreBusyLocked(turnID string, external bool) {
	s.updateBusyLocked(turnID, external, false)
}

func (s *appServerSession) updateBusyLocked(turnID string, external, refreshActivity bool) {
	turnID = strings.TrimSpace(turnID)
	now := time.Now()
	startingWork := !s.busy || (turnID != "" && turnID != strings.TrimSpace(s.activeTurnID))
	if !s.markTurnStartedLocked(turnID, now) {
		return
	}
	if startingWork {
		s.lastError = ""
	}
	turnChanged := turnID != "" && s.activeTurnID != "" && s.activeTurnID != turnID
	if turnChanged {
		s.activeItems = nil
		s.pendingCompletion = nil
		s.busySince = time.Time{}
	}
	if s.pendingCompletion != nil {
		pendingTurnID := strings.TrimSpace(s.pendingCompletion.TurnID)
		if turnID != "" && pendingTurnID != "" && pendingTurnID != turnID {
			s.pendingCompletion = nil
		}
	}
	s.busy = true
	s.busyExternal = external
	s.reconciling = false
	s.stalled = false
	s.stallCount = 0
	if turnID != "" {
		s.activeTurnID = turnID
	}
	if s.busySince.IsZero() {
		s.busySince = now
	}
	if refreshActivity {
		s.lastActivityAt = now
		s.lastBusyActivityAt = now
	} else if s.lastActivityAt.IsZero() {
		s.lastActivityAt = now
	}
}

func (s *appServerSession) shouldRefreshBusyBeforeSteerLocked(now time.Time) bool {
	if !s.busy || s.busyExternal || strings.TrimSpace(s.activeTurnID) == "" {
		return false
	}
	age, ok := s.busyActivityAgeLocked(now)
	if !ok {
		return false
	}
	return age >= busyStateReconcileAfter
}

func (s *appServerSession) busyActivityAgeLocked(now time.Time) (time.Duration, bool) {
	lastBusyActivityAt := s.lastActivityAt
	if !s.lastBusyActivityAt.IsZero() {
		lastBusyActivityAt = s.lastBusyActivityAt
	}
	if lastBusyActivityAt.IsZero() {
		return 0, false
	}
	if now.Before(lastBusyActivityAt) {
		return 0, true
	}
	return now.Sub(lastBusyActivityAt), true
}

func (s *appServerSession) activeTurnLooksStuckLocked(turnID string, now time.Time) bool {
	if !s.busy || s.busyExternal || s.pendingApproval != nil || s.pendingToolInput != nil || s.pendingElicitation != nil {
		return false
	}
	turnID = strings.TrimSpace(turnID)
	if turnID == "" || strings.TrimSpace(s.activeTurnID) != turnID {
		return false
	}
	age, ok := s.busyActivityAgeLocked(now)
	if !ok {
		return false
	}
	return age >= busyStateUnresponsiveFor
}

func (s *appServerSession) setBusyStalledLocked(notice ...string) {
	message := codexReconnectSuggestion
	if len(notice) > 0 && strings.TrimSpace(notice[0]) != "" {
		message = strings.TrimSpace(notice[0])
	}
	if !s.stalled {
		s.appendEntryLocked("", TranscriptSystem, message)
	}
	s.stalled = true
	if s.stallCount < busyStateStallAfter {
		s.stallCount = busyStateStallAfter
	}
	s.status = message
	s.lastSystemNotice = message
}

func (s *appServerSession) promoteHardStalledBusyLocked(now time.Time) {
	if !s.busy || s.busyExternal || s.pendingApproval != nil || s.pendingToolInput != nil || s.pendingElicitation != nil {
		return
	}
	if strings.TrimSpace(s.activeTurnID) == "" {
		return
	}
	age, ok := s.busyActivityAgeLocked(now)
	threshold := busyStateHardStallAfter
	stallNotice := codexReconnectSuggestion
	if s.compacting || s.contextCompactionActive {
		threshold = compactionWaitTimeout
		stallNotice = codexCompactionStuckSuggestion
	}
	if !ok || age < threshold {
		return
	}
	s.compacting = false
	s.contextCompactionActive = false
	s.reconciling = false
	s.setBusyStalledLocked(stallNotice)
}

func (s *appServerSession) noteSuspectedBusyStallLocked() {
	s.stallCount++
	if s.stallCount >= busyStateStallAfter {
		s.setBusyStalledLocked()
	}
}

func (s *appServerSession) clearBusyLocked(turnID string) {
	s.busy = false
	s.busyExternal = false
	s.reconciling = false
	s.stalled = false
	s.stallCount = 0
	s.busySince = time.Time{}
	s.lastBusyActivityAt = time.Time{}
	s.activeItems = nil
	s.activeCompactionItems = nil
	s.pendingCompletion = nil
	s.contextCompactionActive = false
	if turnID == "" || s.activeTurnID == turnID {
		s.activeTurnID = ""
	}
}

func (s *appServerSession) markItemActiveLocked(turnID, itemID string) {
	if s.shouldIgnoreSettledTurnReplayLocked(turnID) {
		return
	}
	s.reconciling = false
	if itemID = strings.TrimSpace(itemID); itemID != "" {
		if s.activeItems == nil {
			s.activeItems = make(map[string]struct{})
		}
		s.activeItems[itemID] = struct{}{}
	}
	turnID = strings.TrimSpace(turnID)
	if turnID == "" {
		return
	}
	if !s.busy || s.activeTurnID == "" || s.activeTurnID == turnID {
		s.setBusyLocked(turnID, false)
	}
	s.status = "Codex is working..."
}

func (s *appServerSession) markItemCompletedLocked(itemID string) {
	itemID = strings.TrimSpace(itemID)
	if itemID != "" && len(s.activeItems) > 0 {
		delete(s.activeItems, itemID)
		if len(s.activeItems) == 0 {
			s.activeItems = nil
		}
	}
	if len(s.activeItems) == 0 {
		s.finishPendingCompletionLocked()
	}
}

func (s *appServerSession) queueTurnCompletionLocked(turnID, status string) {
	s.pendingCompletion = &turnCompletionState{
		TurnID: strings.TrimSpace(turnID),
		Status: strings.TrimSpace(status),
	}
	if len(s.activeItems) == 0 {
		s.finishPendingCompletionLocked()
	}
}

func (s *appServerSession) finishPendingCompletionLocked() {
	if s.pendingCompletion == nil {
		return
	}
	completion := *s.pendingCompletion
	s.markTurnSettledLocked(completion.TurnID)
	s.clearBusyLocked(completion.TurnID)
	if completion.Status != "" {
		s.status = completion.Status
		s.lastSystemNotice = completion.Status
	}
}

func (s *appServerSession) applyRolloutResumeStateLocked(state codexRolloutResumeState) {
	if !state.TurnStateKnown {
		return
	}
	turnID := strings.TrimSpace(state.TurnID)
	s.latestTurnID = turnID
	s.latestTurnStartedAt = state.TurnStartedAt
	s.latestTurnStateKnown = true
	s.latestTurnCompleted = state.TurnSettled
}

func (s *appServerSession) resetTurnLifecycleLocked() {
	s.latestTurnID = ""
	s.latestTurnStartedAt = time.Time{}
	s.latestTurnStateKnown = false
	s.latestTurnCompleted = false
	s.rolloutResumeState = codexRolloutResumeState{}
}

func (s *appServerSession) markTurnStartedLocked(turnID string, startedAt time.Time) bool {
	turnID = strings.TrimSpace(turnID)
	if s.shouldIgnoreSettledTurnReplayLocked(turnID) {
		return false
	}
	if turnID != "" && turnID != strings.TrimSpace(s.latestTurnID) {
		s.controlInput.observeInput()
		s.latestTurnID = turnID
		s.latestTurnStartedAt = time.Time{}
		if stateTurnID := strings.TrimSpace(s.rolloutResumeState.TurnID); stateTurnID != "" && stateTurnID != turnID {
			s.rolloutResumeState = codexRolloutResumeState{}
		}
	}
	if !startedAt.IsZero() && s.latestTurnStartedAt.IsZero() {
		s.latestTurnStartedAt = startedAt
	}
	s.latestTurnStateKnown = true
	s.latestTurnCompleted = false
	return true
}

func (s *appServerSession) markTurnSettledLocked(turnID string) {
	turnID = firstNonEmpty(turnID, s.activeTurnID, s.latestTurnID)
	if turnID != "" && turnID != strings.TrimSpace(s.latestTurnID) {
		s.latestTurnID = turnID
		s.latestTurnStartedAt = time.Time{}
	}
	if s.latestTurnStartedAt.IsZero() && !s.busySince.IsZero() {
		s.latestTurnStartedAt = s.busySince
	}
	s.latestTurnStateKnown = true
	s.latestTurnCompleted = true
}

func (s *appServerSession) shouldIgnoreSettledTurnReplayLocked(turnID string) bool {
	turnID = strings.TrimSpace(turnID)
	return turnID != "" &&
		s.latestTurnStateKnown &&
		s.latestTurnCompleted &&
		turnID == strings.TrimSpace(s.latestTurnID)
}

func tracksBusyItemLifecycle(itemType string) bool {
	switch strings.TrimSpace(itemType) {
	case "agentMessage", "commandExecution", "fileChange", "plan", "reasoning", "mcpToolCall", "imageGeneration", "contextCompaction":
		return true
	default:
		return false
	}
}

func formatTurnCompletionStatus(turnStatus string, busySince, now time.Time) string {
	if isCompletedTurnStatus(turnStatus) {
		if !busySince.IsZero() {
			return "Completed in " + formatTurnStatusDuration(now.Sub(busySince))
		}
		return "Turn completed"
	}
	return "Turn " + normalizeTurnStatus(turnStatus)
}

func isCompletedTurnStatus(turnStatus string) bool {
	switch normalizeTurnStatus(turnStatus) {
	case "", "complete", "completed":
		return true
	default:
		return false
	}
}

func normalizeTurnStatus(status string) string {
	status = strings.TrimSpace(strings.ToLower(status))
	status = strings.ReplaceAll(status, "_", " ")
	status = strings.ReplaceAll(status, "-", " ")
	return strings.Join(strings.Fields(status), " ")
}

func formatTurnStatusDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalSeconds := int64(d / time.Second)
	days := totalSeconds / (24 * 60 * 60)
	hours := (totalSeconds % (24 * 60 * 60)) / (60 * 60)
	minutes := (totalSeconds % (60 * 60)) / 60
	seconds := totalSeconds % 60

	switch {
	case days > 0:
		if hours > 0 {
			return fmt.Sprintf("%dd %02dh", days, hours)
		}
		return fmt.Sprintf("%dd", days)
	case totalSeconds >= int64(time.Hour/time.Second):
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, seconds)
	default:
		return fmt.Sprintf("%02d:%02d", minutes, seconds)
	}
}
