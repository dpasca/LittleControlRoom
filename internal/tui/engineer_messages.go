package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"lcroom/internal/boardwatch"
	bossui "lcroom/internal/boss"
	"lcroom/internal/codexapp"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/service"
	"lcroom/internal/store"
	"lcroom/internal/todocontrol"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	engineerMessageStoreTimeout  = 3 * time.Second
	engineerMessagePollEveryTick = int(time.Second / spinnerTickInterval)
	engineerMessagePollLimit     = 32
	engineerMessageRetryBase     = time.Second
	engineerMessageRetryMax      = 30 * time.Second
	// A task-result callback whose delivery attempt reports no outcome for this
	// long is released for another attempt instead of stalling silently.
	engineerMessageStaleDeliveryAfter = 5 * time.Minute
)

type engineerMessageQueuedMsg struct {
	message control.EngineerMessage
	err     error
}

type engineerMessagesLoadedMsg struct {
	messages       []control.EngineerMessage
	recovered      bool
	afterCreatedAt time.Time
	afterID        string
	expired        []control.EngineerMessage
	requeued       []string
	noticeErr      error
	boardWatchErr  error
	err            error
}

type engineerMessageClaimedMsg struct {
	reportableDispatch bool
	messageID          string
	message            control.EngineerMessage
	claimed            bool
	err                error
}

type engineerMessageDeliveryRecordedMsg struct {
	message         control.EngineerMessage
	desiredState    control.EngineerMessageState
	targetSessionID string
	status          string
	stateErr        error
	recordErr       error
	retryAttempt    int
	providerWait    *engineerMessageProviderWait
}

type engineerMessageProviderWait struct {
	source          string
	projectName     string
	categoryPrivate bool
	blocking        codexapp.Provider
}

type engineerMessageReceiptRetryMsg struct {
	message         control.EngineerMessage
	desiredState    control.EngineerMessageState
	targetSessionID string
	status          string
	stateErr        error
	retryAttempt    int
}

func (m Model) createEngineerMessageCmd(inv control.Invocation, input control.EngineerSendPromptInput, project model.ProjectSummary, provider codexapp.Provider, prompt string) tea.Cmd {
	svc := m.svc
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	targetSessionID := strings.TrimSpace(input.TargetSessionID)
	if targetSessionID == "" && !input.FollowCurrentSession && input.SessionMode == control.SessionModeResumeOrNew {
		targetSessionID = m.selectedProjectSessionID(project, provider)
		if requested := controlProviderFromCodexProvider(provider); targetSessionID == "" &&
			requested == control.ChosenEngineerProvider(project) &&
			control.RecordedEngineerProvider(project) != "" && requested != control.RecordedEngineerProvider(project) {
			return func() tea.Msg {
				return engineerMessageQueuedMsg{err: fmt.Errorf("LCR could not find a saved %s session to resume. Choose an exact session or request a fresh session explicitly", provider.Label())}
			}
		}
	}
	message := control.EngineerMessage{
		EngineerModelSelection: input.EngineerModelSelection,
		OperationID:            strings.TrimSpace(inv.RequestID),
		ProjectPath:            strings.TrimSpace(project.Path),
		Provider:               controlProviderFromCodexProvider(provider),
		SessionMode:            input.SessionMode.Normalized(),
		TargetSessionID:        targetSessionID,
		FollowCurrentSession:   input.FollowCurrentSession,
		Prompt:                 strings.TrimSpace(prompt),
		Reveal:                 input.Reveal,
		TodoID:                 input.TodoID,
		TodoLabel:              input.TodoLabel,
		TodoText:               input.TodoText,
		State:                  control.EngineerMessageQueued,
	}
	if deliverAt, err := control.ParseWakeupTime(input.DeliverAt); err == nil && !deliverAt.IsZero() {
		grace := input.MissedGraceMinutes
		if grace <= 0 {
			grace = control.DefaultWakeupGraceMinutes
		}
		message.DeliverAt = deliverAt
		message.ExpiresAt = deliverAt.Add(time.Duration(grace) * time.Minute)
		message.Unattended = input.Unattended
	}
	return func() tea.Msg {
		message := message // Keep repeat command execution/idempotent retries stable.
		if svc == nil || svc.Store() == nil {
			return engineerMessageQueuedMsg{err: errors.New("service store unavailable for durable engineer messaging")}
		}
		ctx, cancel := context.WithTimeout(parent, engineerMessageStoreTimeout)
		defer cancel()
		if input.TodoID > 0 {
			plan, err := todocontrol.InspectSend(ctx, svc.Store(), input)
			if err != nil {
				return engineerMessageQueuedMsg{message: message, err: err}
			}
			if plan.DestinationPath != message.ProjectPath {
				return engineerMessageQueuedMsg{message: message, err: errors.New("TODO worker destination changed before queueing; prepare a new proposal")}
			}
		}
		if control.IsExternalOperationID(message.OperationID) {
			op, err := svc.Store().GetControlOperation(ctx, message.OperationID)
			if err != nil {
				return engineerMessageQueuedMsg{message: message, err: err}
			}
			message.CreatedAt = op.StartedAt
			if message.CreatedAt.IsZero() {
				message.CreatedAt = op.CreatedAt
			}
			if op.ConfirmationBy == control.ConfirmationProjectCollaboration {
				message.Prompt = service.CollaborationPreamble(op.ProjectPath, message.ProjectPath) + "\n\n" + message.Prompt
			}
		}
		created, err := svc.Store().CreateEngineerMessage(ctx, message)
		return engineerMessageQueuedMsg{message: created, err: err}
	}
}

func (m Model) engineerSendProviderConflict(project model.ProjectSummary, provider codexapp.Provider, mode control.SessionMode, followCurrent bool) error {
	requested := controlProviderFromCodexProvider(provider)
	chosen := control.ChosenEngineerProvider(project)
	if !followCurrent {
		if err := control.EngineerSendPreferenceConflict(requested, chosen); err != nil {
			return err
		}
	}
	if current, ok := m.managedEmbeddedProviderForProject(project.Path); ok {
		if err := control.EngineerSendProviderConflict(requested, controlProviderFromCodexProvider(current)); err != nil {
			return err
		}
		if mode != control.SessionModeNew {
			return nil
		}
	}
	if chosen != "" && !followCurrent {
		return nil
	}
	return control.EngineerSendProviderConflict(requested, control.RecordedEngineerProvider(project))
}

func (m Model) loadEngineerMessagesCmd(recoverDeliveries bool) tea.Cmd {
	svc := m.svc
	parent := m.ctx
	afterCreatedAt := m.engineerMessagesCursorAt
	afterID := m.engineerMessagesCursorID
	if recoverDeliveries {
		afterCreatedAt = time.Time{}
		afterID = ""
	}
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		if svc == nil || svc.Store() == nil {
			return engineerMessagesLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(parent, engineerMessageStoreTimeout)
		defer cancel()
		if recoverDeliveries {
			if err := svc.Store().RequeueDeliveringEngineerMessages(ctx); err != nil {
				return engineerMessagesLoadedMsg{err: err}
			}
		}
		expired, expireErr := svc.Store().ExpireOverdueEngineerMessages(ctx, time.Now())
		expireErr = errors.Join(expireErr, svc.Store().QueueDeskFollowUps(ctx, time.Now()))
		expireErr = errors.Join(expireErr, svc.Store().ManagerScheduleTick(ctx, time.Now(), m.sampleManagerPressure))
		requeued, requeueErr := svc.Store().RequeueStaleDeliveringTaskCallbacks(ctx, time.Now().Add(-engineerMessageStaleDeliveryAfter))
		expireErr = errors.Join(expireErr, requeueErr)
		noticeErr := svc.QueuePendingEngineerDispatchReplies(ctx, engineerMessagePollLimit)
		// Registered owner-board outboxes are read here, off the UI thread and
		// before the mailbox listing, so a click recorded while LCR was stopped
		// is queued and picked up in this same pass after a restart.
		boardReport := boardwatch.Poll(ctx, svc.Store(), time.Now())
		messages, err := svc.Store().ListQueuedEngineerMessagesAfter(ctx, afterCreatedAt, afterID, engineerMessagePollLimit)
		return engineerMessagesLoadedMsg{
			messages:       messages,
			recovered:      recoverDeliveries,
			afterCreatedAt: afterCreatedAt,
			afterID:        afterID,
			expired:        expired,
			requeued:       requeued,
			noticeErr:      noticeErr,
			boardWatchErr:  errors.Join(boardReport.Errors...),
			err:            errors.Join(err, expireErr),
		}
	}
}

func (m *Model) requestEngineerMessagesPollCmd() tea.Cmd {
	if m == nil || m.engineerMessagesPollInFlight || m.svc == nil || m.svc.Store() == nil {
		return nil
	}
	m.engineerMessagesPollInFlight = true
	return m.loadEngineerMessagesCmd(!m.engineerMessagesRecovered)
}

func (m Model) applyEngineerMessageQueued(msg engineerMessageQueuedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.appendBackgroundErrorLogEntry("Engineer message queue failed", msg.err, msg.message.ProjectPath)
		m.status = "Engineer message could not be queued: " + msg.err.Error()
		return m, nil
	}
	if m.engineerMessageDeliveries == nil {
		m.engineerMessageDeliveries = make(map[string]struct{})
	}
	m.status = engineerMessageStatus(msg.message)
	if msg.message.State.Terminal() {
		return m, nil
	}
	return m, m.requestEngineerMessagesPollCmd()
}

func engineerMessageStatus(message control.EngineerMessage) string {
	target := projectTitle(message.ProjectPath, "")
	provider := message.Provider.Label()
	if target == "" {
		target = message.ProjectPath
	}
	if provider == "" {
		provider = "engineer"
	}
	verb := "queued for"
	if message.Scheduled() && message.State == control.EngineerMessageQueued && message.DeliverAt.After(time.Now()) {
		verb = "scheduled for " + message.DeliverAt.Local().Format("Mon 15:04") + " to wake"
	}
	switch message.State {
	case control.EngineerMessageDelivered:
		verb = "delivered to"
	case control.EngineerMessageFailed:
		verb = "failed for"
	}
	status := fmt.Sprintf("Message %s %s the %s engineer on %s", shortID(message.ID), verb, provider, target)
	if message.TodoID > 0 {
		status += fmt.Sprintf(" for TODO #%d", message.TodoID)
		if label := strings.TrimSpace(firstNonEmptyTrimmed(message.TodoLabel, message.TodoText)); label != "" {
			status += " " + compactEngineerNoticeText(label, 48)
		}
	}
	status += "."
	if message.State == control.EngineerMessageQueued && message.LastError != "" {
		status += " " + message.LastError
	}
	return status
}

type engineerMessageDisposition struct {
	backgroundOwnerAnswer bool
	project               model.ProjectSummary
	bindSessionID         string
	deliver               bool
	wait                  bool
	failure               error
	waitReason            string
	waitStatus            string
	blocking              codexapp.Provider
}

func (m Model) engineerMessageDisposition(message control.EngineerMessage) engineerMessageDisposition {
	startIfClosed := message.SessionMode == control.SessionModeStartIfClosed
	if startIfClosed && message.SubmissionUncertain {
		return engineerMessageDisposition{failure: errors.New("delivery may have reached the recipient before LCR restarted. Check the destination before resubmitting")}
	}
	project, err := m.resolveControlProjectRef(message.ProjectPath, "")
	if err != nil {
		return engineerMessageDisposition{wait: true, waitReason: "project-unloaded", waitStatus: "Message is waiting for the destination project to load; delivery will retry automatically until its deadline."}
	}
	if !project.PresentOnDisk {
		return engineerMessageDisposition{project: project, wait: true, waitReason: "workspace-unavailable", waitStatus: "Message is waiting for the destination folder to become available; delivery will retry automatically until its deadline."}
	}
	provider := codexProviderFromControlProvider(message.Provider)
	if provider == "" {
		return engineerMessageDisposition{project: project, failure: errors.New("engineer message provider is unavailable")}
	}
	snapshot, live := m.liveEmbeddedSnapshotForProject(project.Path, provider)
	if message.WorkerControlKey != "" {
		if !live || !codexapp.CanMessageActiveWorker(snapshot, message.TargetSessionID, message.WorkerControlKey) ||
			message.SubmissionUncertain || message.AttemptCount > 1 {
			return engineerMessageDisposition{project: project, failure: errors.New("worker update requires the original running worker with no pending approval")}
		}
		return engineerMessageDisposition{project: project, deliver: true, bindSessionID: message.TargetSessionID}
	}
	if message.DeskFollowUp() {
		if !live || !snapshot.Started || snapshot.Closed || snapshot.BusyExternal || snapshot.ThreadID != message.TargetSessionID ||
			message.SubmissionUncertain || message.AttemptCount > 1 || snapshot.LastError != "" ||
			snapshot.LatestTurnStartedAt.After(message.CreatedAt) {
			return engineerMessageDisposition{project: project, failure: errors.New("desk check needs the original open conversation")}
		}
		if !snapshot.LatestTurnStateKnown || !snapshot.LatestTurnCompleted || snapshot.Phase != codexapp.SessionPhaseIdle || snapshot.Compacting || len(snapshot.BackgroundTasks) > 0 || embeddedSessionBlocksProviderSwitch(snapshot) {
			return engineerMessageDisposition{project: project, wait: true}
		}
		return engineerMessageDisposition{project: project, deliver: true, bindSessionID: message.TargetSessionID}
	}
	if control.IsManagerOccurrence(message.OperationID) {
		if message.SubmissionUncertain {
			return engineerMessageDisposition{project: project, failure: errors.New("recurring check submission was interrupted; refusing to replay")}
		}
		if !live && message.ManagerAutoResume && message.TargetSessionID != "" {
			// A provider may discover external activity only on cold open.
			// Back off between attempts instead of reopening it on every mailbox poll.
			if message.State == control.EngineerMessageQueued && message.AttemptCount > 0 && m.currentTime().Before(message.UpdatedAt.Add(time.Minute)) {
				return engineerMessageDisposition{project: project, wait: true}
			}

			if err := m.engineerSendProviderConflict(project, provider, message.SessionMode, false); err != nil {
				return engineerMessageDisposition{project: project, failure: err}
			}
			return engineerMessageDisposition{project: project, deliver: true, bindSessionID: message.TargetSessionID}
		}
		if !live || !snapshot.Started {
			return engineerMessageDisposition{project: project, wait: true, waitReason: "recipient-unavailable", waitStatus: "Recurring check waits for the exact existing session."}
		}
		if snapshot.ThreadID != message.TargetSessionID {
			return engineerMessageDisposition{project: project, failure: errors.New("recurring check target session changed")}
		}
		if embeddedSessionBlocksProviderSwitch(snapshot) || snapshot.Compacting || len(snapshot.BackgroundTasks) != 0 {
			return engineerMessageDisposition{project: project, wait: true, waitReason: "recipient-busy", waitStatus: "Recurring check waits for the exact session to become idle."}
		}
		return engineerMessageDisposition{project: project, deliver: true, bindSessionID: message.TargetSessionID}
	}
	forceNew := message.SessionMode == control.SessionModeNew || startIfClosed && !live
	if !forceNew && !live && message.FollowCurrentSession {
		status := fmt.Sprintf("Message is waiting for an open %s session.", provider.Label())
		if current, ok := m.managedEmbeddedProviderForProject(project.Path); ok && current != provider {
			status += fmt.Sprintf(" The open session is %s.", current.Label())
		}
		return engineerMessageDisposition{
			project:    project,
			wait:       true,
			waitReason: "no-current-session",
			waitStatus: status + " Open the requested session before the delivery deadline.",
		}
	}
	if !message.FollowCurrentSession && (forceNew || startIfClosed || strings.TrimSpace(message.TargetSessionID) == "") {
		if err := m.engineerSendProviderConflict(project, provider, message.SessionMode, false); err != nil {
			return engineerMessageDisposition{project: project, failure: err}
		}
	}
	if !forceNew && !live && message.AgentTaskRevision > 0 && strings.TrimSpace(message.TargetSessionID) == "" {
		return engineerMessageDisposition{project: project, wait: true, waitReason: "recipient-unavailable", waitStatus: "The originating session is closed. Delivery will retry when it opens."}
	}
	if block, blocked := m.embeddedLaunchBlock(project, provider, forceNew); blocked {
		return engineerMessageProviderBlocked(project, block)
	}
	if forceNew {
		if status, blocked := m.controlFreshSessionBlockedByActiveEngineerTurn(project, provider, "this message"); blocked {
			return engineerMessageDisposition{project: project, wait: true, waitReason: "recipient-busy", waitStatus: status + " Delivery retries automatically."}
		}
		return engineerMessageDisposition{project: project, deliver: true}
	}
	targetSessionID := strings.TrimSpace(message.TargetSessionID)
	if !live {
		return engineerMessageDisposition{project: project, deliver: true, bindSessionID: targetSessionID}
	}
	liveSessionID := strings.TrimSpace(snapshot.ThreadID)
	if startIfClosed && liveSessionID == "" {
		return engineerMessageDisposition{project: project, wait: true, waitReason: "recipient-starting", waitStatus: "The destination session is still opening. Delivery retries once its session ID is available."}
	}
	if targetSessionID == "" {
		targetSessionID = liveSessionID
	}
	if targetSessionID != "" && liveSessionID != "" && targetSessionID != liveSessionID && !m.embeddedSessionMatchesResumeID(project.Path, targetSessionID) {
		if message.OwnerAnswer() {
			return engineerMessageDisposition{project: project, wait: true, waitReason: "recipient-unavailable", waitStatus: "Owner response saved. Waiting for the exact director or a recorded handoff."}
		}
		return engineerMessageDisposition{
			project: project,
			failure: fmt.Errorf("%w: expected %s session %s, found %s", codexapp.ErrSessionChanged, provider.Label(), targetSessionID, liveSessionID),
		}
	}
	if embeddedSessionBlocksProviderSwitch(snapshot) {
		canAccept := controlPromptCanSteerActiveEmbeddedSession(snapshot)
		if provider == codexapp.ProviderClaudeCode && snapshot.BackgroundInputSupported {
			canAccept = codexapp.DescribeSessionInput(snapshot).Available
			// A queued prompt on the existing stream cannot change models.
			// Leave ordinary mail in the durable queue until an idle boundary.
			if target := m.currentSettingsBaseline().EmbeddedTarget(string(provider)); target.Follow && snapshot.PinnedModel == "" && snapshot.Model != target.Model {
				canAccept = false
			}
		}
		// Owner answers never steer a running turn. Claude can keep the
		// stream busy for hours after the parent has explicitly gone idle.
		if canAccept && message.AgentTaskRevision == 0 && message.Model == "" {
			if !message.OwnerAnswer() {
				return engineerMessageDisposition{project: project, deliver: true, bindSessionID: targetSessionID}
			}
			if !message.SubmissionUncertain && codexapp.CanWakeClaudeParent(snapshot, message.TargetSessionID) {
				return engineerMessageDisposition{project: project, deliver: true, bindSessionID: targetSessionID, backgroundOwnerAnswer: true}
			}
		}
		return engineerMessageDisposition{
			project: project, bindSessionID: targetSessionID, wait: true, waitReason: "recipient-busy",
			waitStatus: fmt.Sprintf("The target %s session is busy. Delivery will retry as the session becomes idle.", provider.Label()),
		}
	}
	return engineerMessageDisposition{project: project, deliver: true, bindSessionID: targetSessionID}
}

func engineerMessageProviderBlocked(project model.ProjectSummary, block embeddedLaunchBlock) engineerMessageDisposition {
	return engineerMessageDisposition{
		project: project, wait: true, waitReason: "recipient-unavailable", waitStatus: block.Message, blocking: block.BlockingProvider,
	}
}

func (m Model) embeddedSessionMatchesResumeID(projectPath, resumeID string) bool {
	if m.codexManager == nil || strings.TrimSpace(resumeID) == "" {
		return false
	}
	session, ok := m.codexManager.Session(projectPath)
	if !ok || session == nil {
		return false
	}
	matcher, ok := session.(interface{ MatchesResumeID(string) bool })
	return ok && matcher.MatchesResumeID(resumeID)
}

func (m Model) applyEngineerMessagesLoaded(msg engineerMessagesLoadedMsg) (tea.Model, tea.Cmd) {
	m.engineerMessagesPollInFlight = false
	if msg.recovered {
		m.engineerMessagesRecovered = true
	}
	if m.engineerMessageDeliveries == nil {
		m.engineerMessageDeliveries = make(map[string]struct{})
	}
	for _, id := range msg.requeued {
		delete(m.engineerMessageDeliveries, id)
	}
	for _, missed := range msg.expired {
		m.appendBackgroundErrorLogEntry("Engineer message delivery deadline exceeded", errors.New(strings.TrimSpace(missed.LastError)), missed.ProjectPath)
	}
	if msg.noticeErr != nil {
		m.appendBackgroundErrorLogEntry("Engineer delivery notice queue failed; retrying", msg.noticeErr, "")
	}
	if msg.boardWatchErr != nil {
		m.appendBackgroundErrorLogEntry("Owner board watch refresh reported a problem", msg.boardWatchErr, "")
	}
	if msg.err != nil {
		m.appendBackgroundErrorLogEntry("Engineer message mailbox refresh failed", msg.err, "")
		return m, nil
	}
	if len(msg.messages) == 0 && (!msg.afterCreatedAt.IsZero() || strings.TrimSpace(msg.afterID) != "") {
		m.engineerMessagesCursorAt = time.Time{}
		m.engineerMessagesCursorID = ""
	}
	for _, message := range msg.messages {
		m.engineerMessagesCursorAt = message.CreatedAt
		m.engineerMessagesCursorID = message.ID
		if _, active := m.engineerMessageDeliveries[message.ID]; active {
			continue
		}
		disposition := m.engineerMessageDisposition(message)
		switch {
		case disposition.failure != nil && !disposition.wait:
			m.engineerMessageDeliveries[message.ID] = struct{}{}
			return m, m.recordEngineerMessageStateCmd(message, control.EngineerMessageFailed, disposition.bindSessionID, "Engineer message delivery failed: "+disposition.failure.Error(), disposition.failure)
		case disposition.wait:
			if disposition.waitReason != "" && message.LastError != disposition.waitStatus {
				m.engineerMessageDeliveries[message.ID] = struct{}{}
				return m, m.recordEngineerMessageWaitingCmd(message, disposition)
			}
			continue
		case disposition.deliver:
			m.engineerMessageDeliveries[message.ID] = struct{}{}
			return m, m.claimEngineerMessageCmd(message.ID, disposition.bindSessionID)
		}
	}
	return m, nil
}

func (m Model) claimEngineerMessageCmd(messageID, targetSessionID string) tea.Cmd {
	svc := m.svc
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		if svc == nil || svc.Store() == nil {
			return engineerMessageClaimedMsg{messageID: messageID, err: errors.New("service store unavailable")}
		}
		ctx, cancel := context.WithTimeout(parent, engineerMessageStoreTimeout)
		defer cancel()
		message, claimed, err := svc.Store().ClaimEngineerMessage(ctx, messageID, targetSessionID)
		reportable := false
		// Codex and Claude Code sessions can verify a routine-completion declaration.
		if err == nil && claimed && (message.Provider == control.ProviderCodex || message.Provider == control.ProviderClaudeCode) && message.AgentTaskID == "" &&
			control.IsExternalOperationID(message.OperationID) {
			op, lookupErr := svc.Store().GetControlOperation(ctx, message.OperationID)
			// Only a Codex caller can fold the report the declaration marks routine.
			reportable = lookupErr == nil && op.Capability == control.CapabilityEngineerSendPrompt &&
				op.ProjectPath != "" && op.SessionKey != "" && control.NormalizeProvider(op.Provider) == control.ProviderCodex
			if reportable {
				// A worker answering its dispatcher arms no report back.
				reply, replyErr := svc.Store().EngineerMessageRepliesToDispatcher(ctx, message)
				reportable = replyErr == nil && !reply
			}
		}
		return engineerMessageClaimedMsg{messageID: messageID, message: message, claimed: claimed, err: err, reportableDispatch: reportable}
	}
}

func (m Model) applyEngineerMessageClaimed(msg engineerMessageClaimedMsg) (tea.Model, tea.Cmd) {
	if errors.Is(msg.err, store.ErrExactMessagePermissionEnded) {
		return m, m.recordEngineerMessageStateCmd(msg.message, control.EngineerMessageFailed, "", msg.err.Error(), msg.err)
	}
	if msg.err != nil || !msg.claimed {
		messageID := firstNonEmptyTrimmed(msg.message.ID, msg.messageID)
		delete(m.engineerMessageDeliveries, messageID)
		if msg.err != nil {
			m.appendBackgroundErrorLogEntry("Engineer message claim failed", msg.err, msg.message.ProjectPath)
		}
		return m, m.requestEngineerMessagesPollCmd()
	}
	message := msg.message
	backgroundOwnerAnswer := false
	if message.WorkerControlKey != "" || message.DeskFollowUp() || message.OwnerAnswer() || control.IsManagerOccurrence(message.OperationID) {
		disposition := m.engineerMessageDisposition(message)
		if disposition.failure != nil {
			return m, m.recordEngineerMessageStateCmd(message, control.EngineerMessageFailed, "", disposition.failure.Error(), disposition.failure)
		}
		if !disposition.deliver {
			return m, m.recordEngineerMessageWaitingCmd(message, disposition)
		}
		backgroundOwnerAnswer = disposition.backgroundOwnerAnswer
	}
	project, err := m.resolveControlProjectRef(message.ProjectPath, "")
	if err != nil {
		return m, m.recordEngineerMessageWaitingCmd(message, engineerMessageDisposition{
			waitReason: "project-unloaded",
			waitStatus: "Message is waiting for the destination project to load; delivery will retry automatically until its deadline.",
		})
	}
	provider := codexProviderFromControlProvider(message.Provider)
	startIfClosed := message.SessionMode == control.SessionModeStartIfClosed
	forceNew := message.SessionMode == control.SessionModeNew || startIfClosed && message.TargetSessionID == ""
	if !message.FollowCurrentSession && (forceNew || strings.TrimSpace(message.TargetSessionID) == "") {
		if err := m.engineerSendProviderConflict(project, provider, message.SessionMode, false); err != nil {
			return m, m.recordEngineerMessageStateCmd(message, control.EngineerMessageFailed, "", "Engineer message delivery failed: "+err.Error(), err)
		}
	}
	if block, blocked := m.embeddedLaunchBlock(project, provider, forceNew); blocked {
		return m, m.recordEngineerMessageWaitingCmd(message, engineerMessageProviderBlocked(project, block))
	}
	options := embeddedLaunchOptions{
		requireLiveIdle:        message.DeskFollowUp() || message.OwnerAnswer() || message.AgentTaskRevision > 0 || control.IsManagerOccurrence(message.OperationID),
		backgroundOwnerAnswer:  backgroundOwnerAnswer,
		requireLiveSession:     backgroundOwnerAnswer || message.WorkerControlKey != "" || message.DeskFollowUp() || message.FollowCurrentSession || startIfClosed && !forceNew || control.IsManagerOccurrence(message.OperationID) && !message.ManagerAutoResume,
		requireExactIdleThread: message.DeskFollowUp() || message.OwnerAnswer() || control.IsManagerOccurrence(message.OperationID),
		requireNoLiveSession:   startIfClosed && forceNew,
		keepExistingProvider:   true,
		submissionCheck: func() error {
			ctx, cancel := context.WithTimeout(context.Background(), engineerMessageStoreTimeout)
			defer cancel()
			if message.DeskFollowUp() {
				return m.svc.Store().ValidateDeskFollowUp(ctx, message, time.Now())
			}
			if control.IsManagerOccurrence(message.OperationID) {
				return m.svc.Store().ValidateManagerOccurrence(ctx, message, time.Now())
			}
			if message.AgentTaskRevision > 0 {
				return m.svc.Store().ValidateTaskReviewDelivery(ctx, message)
			}
			return m.svc.Store().ValidateExactMessageDelivery(ctx, message)
		},
		modelSelection:  message.EngineerModelSelection,
		forceNew:        forceNew,
		prompt:          engineerMessageDeliveryPrompt(message),
		reveal:          message.Reveal,
		resumeID:        message.TargetSessionID,
		requireResumeID: strings.TrimSpace(message.TargetSessionID) != "",
	}
	if message.WorkerControlKey != "" {
		options.activeWorkerKey = message.WorkerControlKey
		options.taskAdmission = m.svc.BeginActiveWorkerMessage
	}
	if msg.reportableDispatch {
		options.dispatchMessageID = message.ID
		options.prompt += "\n\n" + service.EngineerCompletionInstruction(message.ID)
	}
	if provider == codexapp.ProviderCodex && m.svc != nil && m.svc.Store() != nil {
		st := m.svc.Store()
		switch {
		case message.AgentTaskRevision > 0:
			options.recordActivity = func(ctx context.Context, threadID, itemID string) (model.EngineerActivity, error) {
				return st.RecordWorkerTranscriptActivity(ctx, message, threadID, itemID)
			}
		case message.CompletionSender != "":
			options.recordActivity = func(ctx context.Context, threadID, itemID string) (model.EngineerActivity, error) {
				return st.RecordCompletionTranscriptActivity(ctx, message, threadID, itemID)
			}
		}
	}
	updated, cmd := m.launchEmbeddedForProjectWithOptions(project, provider, options)
	m = normalizeUpdateModel(updated)
	if cmd == nil {
		status := strings.TrimSpace(m.status)
		if status == "" {
			status = "Engineer message delivery is waiting for its target session."
		}
		targetSessionID := message.TargetSessionID
		if (message.FollowCurrentSession || startIfClosed) && !message.SubmissionUncertain {
			targetSessionID = "" // No launch command ran, so no input was submitted.
		}
		return m, m.recordEngineerMessageStateCmd(message, control.EngineerMessageQueued, targetSessionID, status, nil)
	}
	cmd = m.todoEngineerLaunchTrackingCmd(message.ProjectPath, message.TodoID, cmd)
	if !control.IsManagerOccurrence(message.OperationID) {
		m.registerWakeupGrant(message)
	}
	return m, m.engineerMessageDeliveryCmd(message, cmd)
}

func (m Model) recordEngineerMessageWaitingCmd(message control.EngineerMessage, disposition engineerMessageDisposition) tea.Cmd {
	svc := m.svc
	parent := m.ctx
	projectPrivate := disposition.project.CategoryPrivate || m.demoRecordingProjectPrivate(message.ProjectPath)
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, engineerMessageStoreTimeout)
		defer cancel()
		st := svc.Store()
		recorded, err := st.RecordEngineerMessageWaiting(ctx, message.ID, disposition.waitReason, disposition.waitStatus)
		result := engineerMessageDeliveryRecordedMsg{
			message: recorded, desiredState: control.EngineerMessageQueued, recordErr: err,
		}
		if err != nil {
			result.message = message // The next poll can retry this atomic receipt/notice.
			result.status = disposition.waitStatus
			return result
		}
		if recorded.State != control.EngineerMessageQueued {
			return result
		}
		result.status = disposition.waitStatus
		if disposition.blocking != "" {
			source := "Engineer message " + shortID(message.ID)
			if watchID, eventID, ok := control.BoardReviewOperationParts(message.OperationID); ok {
				source = "Board review"
				if itemID, err := st.BoardWatchEventItemID(ctx, watchID, eventID); err == nil && itemID != "" {
					source += " " + itemID
				}
			}
			result.providerWait = &engineerMessageProviderWait{
				source:          source,
				projectName:     projectNameForPicker(disposition.project, message.ProjectPath),
				categoryPrivate: projectPrivate,
				blocking:        disposition.blocking,
			}
		}
		return result
	}
}

func engineerMessageDeliveryPrompt(message control.EngineerMessage) string {
	prompt := strings.TrimSpace(message.Prompt)
	if message.OwnerAnswer() && message.SubmissionUncertain {
		prompt = "Reconcile a possibly delivered answer. Use owner_card get for " + strings.TrimPrefix(message.OperationID, "owner-card:") + ". Verify prior effects, all conditions, holds and pending operation IDs. Do not replay actions. Close with evidence or report a blocker if uncertain. If a comment or note asks a question, answer it in the outcome and set reply=true on close. No new authorization."
	}
	if message.Scheduled() {
		grant := control.UnattendedGrant{}
		if message.Unattended != nil {
			grant = *message.Unattended
		}
		// Keep the stored prompt byte-for-byte verifiable across upgrades,
		// including checks already queued by the previous binary.
		if control.IsManagerOccurrence(message.OperationID) && message.ManagerRole == control.IntegrationManagerRole {
			prompt += "\n\n" + control.IntegrationReviewHint
		}
		prompt = control.WakeupPromptPreamble(message.DeliverAt, grant) + "\n\n" + prompt
	}
	messageID := strings.TrimSpace(message.ID)
	if messageID == "" {
		return prompt
	}
	return service.EngineerMessageDeliveryPrompt(messageID, prompt)
}

func (m Model) engineerMessageDeliveryCmd(message control.EngineerMessage, cmd tea.Cmd) tea.Cmd {
	svc := m.svc
	manager := m.codexManager
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return mapDeferredClaudeLaunchCommand(cmd, func(msg tea.Msg) tea.Msg {
		opened, ok := msg.(codexSessionOpenedMsg)
		if !ok {
			stateErr := errors.New("engineer message launch returned an unexpected result")
			status := "Engineer message delivery failed: " + stateErr.Error()
			recorded, recordErr := persistEngineerMessageState(parent, svc, message, control.EngineerMessageFailed, message.TargetSessionID, status, stateErr)
			if recordErr != nil {
				recorded = message
			}
			return engineerMessageDeliveryRecordedMsg{
				message:         recorded,
				desiredState:    control.EngineerMessageFailed,
				targetSessionID: message.TargetSessionID,
				status:          status,
				stateErr:        stateErr,
				recordErr:       recordErr,
			}
		}
		state := control.EngineerMessageDelivered
		stateErr := opened.err
		status := "Message delivered to the " + message.Provider.Label() + " engineer."
		if message.Provider == control.ProviderClaudeCode {
			status = "Message submitted to Claude Code. Processing and completion are shown in the session's delivery status."
		}
		targetSessionID := strings.TrimSpace(message.TargetSessionID)
		if targetSessionID == "" {
			targetSessionID = strings.TrimSpace(opened.snapshot.ThreadID)
		}
		startIfClosed := message.SessionMode == control.SessionModeStartIfClosed
		if message.WorkerControlKey != "" && stateErr != nil {
			state, status = control.EngineerMessageFailed, "Worker update failed: "+stateErr.Error()
		} else if message.OwnerAnswer() && message.Provider == control.ProviderClaudeCode && errors.Is(stateErr, codexapp.ErrCurrentSessionUnavailable) {
			state, stateErr = control.EngineerMessageQueued, nil
			status = "Owner answer waits for the exact director to become available."
			opened.deliveryDeferred = true
		} else if control.IsManagerOccurrence(message.OperationID) && errors.Is(stateErr, codexapp.ErrCurrentSessionUnavailable) {
			state, stateErr = control.EngineerMessageQueued, nil
			status = "Recurring check waits for its exact session before the deadline."
			opened.deliveryDeferred = true
		} else if (message.FollowCurrentSession || startIfClosed) && !message.SubmissionUncertain && errors.Is(stateErr, codexapp.ErrCurrentSessionUnavailable) {
			state = control.EngineerMessageQueued
			stateErr = nil
			targetSessionID = ""
			status = "The current engineer changed before submission; the message remains queued for the current session."
			if startIfClosed {
				status = "The destination session changed before submission. Delivery retries with the original request."
			}
			opened.deliveryDeferred = true
		} else if errors.Is(stateErr, store.ErrExactMessagePermissionEnded) {
			state = control.EngineerMessageFailed
			status = stateErr.Error()
		} else if opened.snapshot.BusyExternal {
			state = control.EngineerMessageQueued
			stateErr = nil
			status = "The target session is active outside LCR; the message remains queued."
		} else if stateErr != nil && engineerMessageTargetIsTemporarilyBusy(manager, message, stateErr) {
			state = control.EngineerMessageQueued
			stateErr = nil
			status = "The target session became busy; the message remains queued."
		} else if stateErr != nil {
			state = control.EngineerMessageFailed
			status = "Engineer message delivery failed: " + stateErr.Error()
		}
		if startIfClosed && state == control.EngineerMessageQueued {
			// All retryable outcomes above refuse the input before submission.
			targetSessionID = ""
		}
		if state == control.EngineerMessageDelivered && strings.TrimSpace(opened.snapshot.ThreadID) != "" {
			// A resume alias (notably an LCAgent run ID) can name the same
			// conversation. Completion routing needs the host-observed thread;
			// RequestedTargetSessionID retains the original address for retries.
			targetSessionID = strings.TrimSpace(opened.snapshot.ThreadID)
		}

		recorded, recordErr := persistEngineerMessageState(parent, svc, message, state, targetSessionID, status, stateErr)
		if recordErr != nil {
			recorded = message
		}
		receiptStatus := status
		if state == control.EngineerMessageDelivered && recordErr == nil && (message.AgentTaskRevision > 0 || message.CompletionSender != "") && svc != nil && svc.Store() != nil {
			ctx, cancel := context.WithTimeout(parent, engineerMessageStoreTimeout)
			opened.routineActivity = svc.Store().HasWorkerTranscriptActivity(ctx, message.ID)
			cancel()
			if opened.routineActivity {
				receiptStatus = ""
			}
		}
		return tea.BatchMsg{
			func() tea.Msg { return opened },
			func() tea.Msg {
				return engineerMessageDeliveryRecordedMsg{
					message:         recorded,
					desiredState:    state,
					targetSessionID: targetSessionID,
					status:          receiptStatus,
					stateErr:        stateErr,
					recordErr:       recordErr,
				}
			},
		}
	})
}

func persistEngineerMessageState(
	parent context.Context,
	svc *service.Service,
	message control.EngineerMessage,
	state control.EngineerMessageState,
	targetSessionID string,
	status string,
	stateErr error,
) (control.EngineerMessage, error) {
	if svc == nil || svc.Store() == nil {
		return control.EngineerMessage{}, errors.New("service store unavailable while recording engineer message delivery")
	}
	ctx, cancel := context.WithTimeout(parent, engineerMessageStoreTimeout)
	defer cancel()
	return svc.Store().RecordEngineerMessageState(ctx, message.ID, state, targetSessionID, status, stateErr)
}

func engineerMessageTargetIsTemporarilyBusy(manager *codexapp.Manager, message control.EngineerMessage, deliveryErr error) bool {
	// A Claude background command keeps the session busy even after a
	// write. Only a proven pre-submit refusal may retry the original wake.
	// Other failures go through the store's owner-answer uncertainty guard.
	if message.OwnerAnswer() && message.Provider == control.ProviderClaudeCode {
		return false
	}
	if manager == nil || errors.Is(deliveryErr, codexapp.ErrSessionChanged) {
		return false
	}
	session, ok := manager.Session(message.ProjectPath)
	if !ok || session == nil {
		return false
	}
	snapshot := session.Snapshot()
	if embeddedProvider(snapshot) != codexProviderFromControlProvider(message.Provider) {
		return false
	}
	return embeddedSessionBlocksProviderSwitch(snapshot)
}

func (m Model) recordEngineerMessageStateCmd(message control.EngineerMessage, state control.EngineerMessageState, targetSessionID, status string, stateErr error) tea.Cmd {
	return m.recordEngineerMessageStateAttemptCmd(message, state, targetSessionID, status, stateErr, 0)
}

func (m Model) recordEngineerMessageStateAttemptCmd(
	message control.EngineerMessage,
	state control.EngineerMessageState,
	targetSessionID string,
	status string,
	stateErr error,
	retryAttempt int,
) tea.Cmd {
	svc := m.svc
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		recorded, recordErr := persistEngineerMessageState(parent, svc, message, state, targetSessionID, status, stateErr)
		if recordErr != nil {
			recorded = message
		}
		return engineerMessageDeliveryRecordedMsg{
			message:         recorded,
			desiredState:    state,
			targetSessionID: targetSessionID,
			status:          status,
			stateErr:        stateErr,
			recordErr:       recordErr,
			retryAttempt:    retryAttempt,
		}
	}
}

func (m Model) applyEngineerMessageDeliveryRecorded(msg engineerMessageDeliveryRecordedMsg) (tea.Model, tea.Cmd) {
	if msg.recordErr != nil {
		if msg.retryAttempt == 0 {
			m.appendBackgroundErrorLogEntry("Engineer message delivery receipt failed", msg.recordErr, msg.message.ProjectPath)
		}
		m.status = fmt.Sprintf("Could not save the delivery receipt for message %s; retrying.", shortID(msg.message.ID))
		return m, m.retryEngineerMessageReceiptCmd(msg)
	}
	delete(m.engineerMessageDeliveries, msg.message.ID)
	if msg.message.State == control.EngineerMessageDelivered {
		m = m.trackDeliveredEngineerMessage(msg.message)
	}
	if msg.message.OwnerAnswer() && msg.message.State == control.EngineerMessageQueued {
		return m, nil
	}
	if msg.stateErr != nil || msg.message.State == control.EngineerMessageFailed {
		err := msg.stateErr
		if err == nil {
			err = errors.New(firstNonEmptyTrimmed(msg.message.LastError, msg.status, "engineer message delivery failed"))
		}
		m.appendBackgroundErrorLogEntry("Engineer message delivery failed", err, msg.message.ProjectPath)
	}
	if wait := msg.providerWait; wait != nil {
		if wait.categoryPrivate {
			m.status = "Engineer delivery queued for a private project."
		} else {
			m.status = fmt.Sprintf("%s queued for %s. %s blocks delivery on %s.", wait.source, msg.message.Provider.Label(), wait.blocking.Label(), wait.projectName)
		}
	} else if strings.TrimSpace(msg.status) != "" {
		m.status = msg.status
	}
	if msg.message.State == control.EngineerMessageQueued {
		return m, nil
	}
	if msg.message.State == control.EngineerMessageDelivered {
		return m, batchCmds(m.requestEngineerMessagesPollCmd(), m.reconcileEngineerMessageReplyCmd(msg.message))
	}
	return m, m.requestEngineerMessagesPollCmd()
}

func (m Model) retryEngineerMessageReceiptCmd(msg engineerMessageDeliveryRecordedMsg) tea.Cmd {
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	attempt := msg.retryAttempt + 1
	delay := engineerMessageRetryBase
	for i := 1; i < attempt && delay < engineerMessageRetryMax; i++ {
		delay *= 2
	}
	if delay > engineerMessageRetryMax {
		delay = engineerMessageRetryMax
	}
	return func() tea.Msg {
		timer := time.NewTimer(delay)
		defer timer.Stop()
		select {
		case <-parent.Done():
			return nil
		case <-timer.C:
			return engineerMessageReceiptRetryMsg{
				message:         msg.message,
				desiredState:    msg.desiredState,
				targetSessionID: msg.targetSessionID,
				status:          msg.status,
				stateErr:        msg.stateErr,
				retryAttempt:    attempt,
			}
		}
	}
}

func (m Model) applyEngineerMessageReceiptRetry(msg engineerMessageReceiptRetryMsg) (tea.Model, tea.Cmd) {
	return m, m.recordEngineerMessageStateAttemptCmd(
		msg.message,
		msg.desiredState,
		msg.targetSessionID,
		msg.status,
		msg.stateErr,
		msg.retryAttempt,
	)
}

func (m Model) trackDeliveredEngineerMessage(message control.EngineerMessage) Model {
	if message.TodoID <= 0 || m.codexManager == nil {
		return m
	}
	session, ok := m.codexManager.Session(message.ProjectPath)
	if !ok || session == nil {
		return m
	}
	snapshot := session.Snapshot()
	if embeddedProvider(snapshot) != codexProviderFromControlProvider(message.Provider) {
		return m
	}
	sessionID := strings.TrimSpace(snapshot.ThreadID)
	key := bossTrackedTodoKey(message.ProjectPath, modelSessionSourceFromCodexProvider(embeddedProvider(snapshot)), sessionID)
	if key == "" {
		return m
	}
	if m.bossTrackedTodos == nil {
		m.bossTrackedTodos = make(map[string]bossTrackedTodo)
	}
	startedAt := bossControlActivityStartedAt(snapshot)
	m.bossTrackedTodos[key] = bossTrackedTodo{
		ID:          message.TodoID,
		Label:       strings.TrimSpace(message.TodoLabel),
		Text:        strings.TrimSpace(message.TodoText),
		ProjectPath: strings.TrimSpace(message.ProjectPath),
		ProjectName: projectTitle(message.ProjectPath, ""),
		Provider:    modelSessionSourceFromCodexProvider(embeddedProvider(snapshot)),
		SessionID:   sessionID,
		StartedAt:   startedAt,
	}
	return m
}

func engineerMessageReceipt(message control.EngineerMessage, status string) *control.EngineerMessageReceipt {
	if strings.TrimSpace(message.ID) == "" {
		return nil
	}
	return &control.EngineerMessageReceipt{
		MessageID:       message.ID,
		State:           message.State,
		Provider:        message.Provider,
		ProjectPath:     message.ProjectPath,
		TargetSessionID: message.TargetSessionID,
		Status:          strings.TrimSpace(status),
		ExpiresAt:       message.ExpiresAt,
	}
}

func engineerMessageControlResult(msg engineerMessageQueuedMsg) bossui.ControlInvocationResultMsg {
	status := engineerMessageStatus(msg.message)
	if msg.err != nil {
		status = "Engineer message could not be queued: " + msg.err.Error()
	}
	return bossui.ControlInvocationResultMsg{
		Status:           status,
		Err:              msg.err,
		OperationPending: msg.err == nil && !msg.message.State.Terminal(),
		Delivery:         engineerMessageReceipt(msg.message, status),
	}
}
