package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/control"
	"lcroom/internal/model"
)

type fakeResumeAliasSession struct {
	*fakeCodexSession
	resumeIDs map[string]struct{}
}

func TestUntargetedEngineerSendResumesChosenProviderAfterNewerProvider(t *testing.T) {
	svc := newControlTestService(t)
	path := t.TempDir()
	now := time.Now()
	if err := svc.Store().UpsertProjectState(t.Context(), model.ProjectState{
		Path: path, PresentOnDisk: true, InScope: true,
		Sessions: []model.SessionEvidence{
			{SessionID: "codex-recent", Format: "modern", LastEventAt: now},
			{SessionID: "claude-director", Format: "claude_code", LastEventAt: now.Add(-7 * 24 * time.Hour)},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store().SetProjectLastOpenedSessionSource(t.Context(), path, model.SessionSourceClaudeCode); err != nil {
		t.Fatal(err)
	}
	project, err := svc.Store().GetProjectSummary(t.Context(), path, false)
	if err != nil {
		t.Fatal(err)
	}
	m := Model{svc: svc, allProjects: []model.ProjectSummary{project}}
	input := control.EngineerSendPromptInput{
		ProjectPath: path, Provider: control.ProviderAuto, SessionMode: control.SessionModeResumeOrNew, Prompt: "Continue.",
	}
	outcome := m.executeEngineerSendPromptWithTrackedTodo(input, project, model.TodoItem{ProjectPath: path})
	if outcome.err != nil || outcome.cmd == nil {
		t.Fatalf("automatic send rejected: %v", outcome.err)
	}
	queued := outcome.cmd().(engineerMessageQueuedMsg)
	if queued.err != nil || queued.message.Provider != control.ProviderClaudeCode || queued.message.TargetSessionID != "claude-director" {
		t.Fatalf("queued send did not bind the director: %+v", queued)
	}
	input.Provider = control.ProviderCodex
	outcome = m.executeEngineerSendPromptWithTrackedTodo(input, project, model.TodoItem{ProjectPath: path})
	if outcome.err == nil || !strings.Contains(outcome.err.Error(), "operator chose Claude Code") {
		t.Fatalf("untargeted Codex send was not refused: %v", outcome.err)
	}
}

func TestQueuedEngineerMessagesHandleProviderMismatch(t *testing.T) {
	path := t.TempDir()
	director := &fakeCodexSession{projectPath: path, snapshot: codexapp.Snapshot{
		Provider: codexapp.ProviderClaudeCode, ThreadID: "director", Started: true, Phase: codexapp.SessionPhaseIdle,
	}}
	launches := 0
	manager := codexapp.NewManagerWithFactory(func(codexapp.LaunchRequest, func()) (codexapp.Session, error) {
		launches++
		return director, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: path, Provider: codexapp.ProviderClaudeCode}); err != nil {
		t.Fatal(err)
	}
	svc := newControlTestService(t)
	m := Model{svc: svc, codexManager: manager, allProjects: []model.ProjectSummary{{
		Path: path, PresentOnDisk: true, LatestSessionSource: model.SessionSourceClaudeCode, LatestRawSessionID: "director",
	}}}
	for _, tc := range []struct {
		name   string
		mode   control.SessionMode
		follow bool
		state  control.EngineerMessageState
	}{
		{"implicit legacy send", control.SessionModeResumeOrNew, false, control.EngineerMessageFailed},
		{"fresh legacy send", control.SessionModeNew, false, control.EngineerMessageFailed},
		{"explicit wait", control.SessionModeResumeOrNew, true, control.EngineerMessageQueued},
	} {
		t.Run(tc.name, func(t *testing.T) {
			message, err := svc.Store().CreateEngineerMessage(t.Context(), control.EngineerMessage{
				ProjectPath: path, Provider: control.ProviderCodex, SessionMode: tc.mode, FollowCurrentSession: tc.follow, Prompt: "Review the project.",
			})
			if err != nil {
				t.Fatal(err)
			}
			_, cmd := m.applyEngineerMessagesLoaded(engineerMessagesLoadedMsg{messages: []control.EngineerMessage{message}})
			if cmd == nil {
				t.Fatal("mailbox did not record a refusal or wait reason")
			}
			receipt := cmd().(engineerMessageDeliveryRecordedMsg)
			if receipt.recordErr != nil || receipt.message.State != tc.state ||
				!strings.Contains(receipt.message.LastError, "Claude Code") || !strings.Contains(receipt.message.LastError, "Codex") {
				t.Fatalf("recorded delivery = %+v, error = %v", receipt.message, receipt.recordErr)
			}
		})
	}
	if session, ok := manager.Session(path); !ok || session != director || director.snapshot.Closed || launches != 1 {
		t.Fatalf("director was displaced: current=%v found=%t launches=%d", session, ok, launches)
	}
}

func TestEngineerMessageCanReachManagedClaudeWithRunningWorker(t *testing.T) {
	path := t.TempDir()
	live := &fakeCodexSession{projectPath: path, snapshot: codexapp.Snapshot{
		Provider: codexapp.ProviderClaudeCode, ThreadID: "claude-parent", Started: true, Busy: true,
		Phase: codexapp.SessionPhaseRunning, BackgroundInputSupported: true,
		BackgroundTasks: []codexapp.BackgroundTaskSnapshot{{ID: "worker"}},
	}}
	manager := codexapp.NewManagerWithFactory(func(codexapp.LaunchRequest, func()) (codexapp.Session, error) { return live, nil })
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: path, Provider: codexapp.ProviderClaudeCode}); err != nil {
		t.Fatal(err)
	}
	m := Model{codexManager: manager, allProjects: []model.ProjectSummary{{Path: path, PresentOnDisk: true}}}
	message := control.EngineerMessage{ProjectPath: path, Provider: control.ProviderClaudeCode, SessionMode: control.SessionModeResumeOrNew, TargetSessionID: "claude-parent"}
	if got := m.engineerMessageDisposition(message); !got.deliver || got.wait || got.failure != nil {
		t.Fatalf("responsive parent rejected: %#v", got)
	}
	settings := m.currentSettingsBaseline()
	settings.EmbeddedClaudeModel = "next"
	settings.EmbeddedFollowModels = []string{settings.EmbeddedTarget("claude_code").Key("claude_code")}
	m.settingsBaseline = &settings
	live.snapshot.Model = "previous"
	if got := m.engineerMessageDisposition(message); !got.wait || got.waitReason != "recipient-busy" {
		t.Fatalf("would queue mail on a stream due to change models: %#v", got)
	}
	live.snapshot.PinnedModel = "previous"
	if got := m.engineerMessageDisposition(message); !got.deliver {
		t.Fatalf("pinned stream delayed: %#v", got)
	}
	message.AgentTaskRevision = 1
	message.AgentTaskID = "agt_review"
	if got := m.engineerMessageDisposition(message); !got.wait || got.waitReason != "recipient-busy" || !strings.Contains(got.waitStatus, "idle") {
		t.Fatalf("task review must wait for idle and say why: %#v", got)
	}
	message.AgentTaskID = ""
	message.AgentTaskRevision = 0
	live.snapshot.BackgroundInputSupported = false
	if got := m.engineerMessageDisposition(message); !got.wait {
		t.Fatal("legacy Claude cannot accept busy mailbox input")
	}
	live.snapshot.BackgroundInputSupported = true
	message.TargetSessionID = "replaced-session"
	if got := m.engineerMessageDisposition(message); !errors.Is(got.failure, codexapp.ErrSessionChanged) {
		t.Fatal("delivery crossed to a replacement session")
	}
}

func (s *fakeResumeAliasSession) MatchesResumeID(resumeID string) bool {
	if s == nil || s.fakeCodexSession == nil {
		return false
	}
	if strings.TrimSpace(s.snapshot.ThreadID) == strings.TrimSpace(resumeID) {
		return true
	}
	_, ok := s.resumeIDs[strings.TrimSpace(resumeID)]
	return ok
}

func TestEngineerMessageReceiptFailureKeepsClaimForRetry(t *testing.T) {
	message := control.EngineerMessage{
		ID:          "lcrmsg_retry",
		ProjectPath: "/tmp/receipt-retry",
		Provider:    control.ProviderLCAgent,
		State:       control.EngineerMessageDelivering,
	}
	m := Model{
		engineerMessageDeliveries: map[string]struct{}{message.ID: {}},
	}
	updated, cmd := m.applyEngineerMessageDeliveryRecorded(engineerMessageDeliveryRecordedMsg{
		message:      message,
		desiredState: control.EngineerMessageDelivered,
		status:       "Message delivered.",
		recordErr:    errors.New("database temporarily unavailable"),
	})
	got := updated.(Model)
	if _, active := got.engineerMessageDeliveries[message.ID]; !active {
		t.Fatal("delivery claim was released before its receipt could be persisted")
	}
	if cmd == nil || !strings.Contains(got.status, "retrying") {
		t.Fatalf("receipt retry cmd=%v status=%q", cmd, got.status)
	}
}

func TestEngineerMessageClaimErrorReleasesOriginalMessageID(t *testing.T) {
	messageID := "lcrmsg_claim"
	m := Model{
		engineerMessageDeliveries: map[string]struct{}{messageID: {}},
	}
	updated, _ := m.applyEngineerMessageClaimed(engineerMessageClaimedMsg{
		messageID: messageID,
		err:       errors.New("claim failed"),
	})
	got := updated.(Model)
	if _, active := got.engineerMessageDeliveries[messageID]; active {
		t.Fatal("failed claim left the message marked in flight")
	}
}

func TestEngineerMessageRecoveryIsRetriedUntilSuccessful(t *testing.T) {
	svc := newControlTestService(t)
	m := Model{svc: svc, engineerMessageDeliveries: make(map[string]struct{})}
	updated, _ := m.applyEngineerMessagesLoaded(engineerMessagesLoadedMsg{err: errors.New("temporary recovery failure")})
	got := updated.(Model)
	if got.engineerMessagesRecovered {
		t.Fatal("failed startup recovery was marked complete")
	}
	cmd := got.requestEngineerMessagesPollCmd()
	if cmd == nil {
		t.Fatal("mailbox did not retry startup recovery")
	}
	loaded, ok := cmd().(engineerMessagesLoadedMsg)
	if !ok || loaded.err != nil || !loaded.recovered {
		t.Fatalf("recovery retry result = %#v", loaded)
	}
}

func TestEngineerMessageDispositionAcceptsOnlyMatchingLCAgentAliases(t *testing.T) {
	projectPath := "/tmp/lcagent-alias-target"
	live := &fakeResumeAliasSession{
		fakeCodexSession: &fakeCodexSession{
			projectPath: projectPath,
			snapshot: codexapp.Snapshot{
				Provider:     codexapp.ProviderLCAgent,
				ThreadID:     "lca_thread_current",
				Started:      true,
				Busy:         true,
				Phase:        codexapp.SessionPhaseRunning,
				ActiveTurnID: "lca_run_current",
			},
		},
		resumeIDs: map[string]struct{}{"lca_run_historical": {}},
	}
	manager := codexapp.NewManagerWithFactory(func(codexapp.LaunchRequest, func()) (codexapp.Session, error) {
		return live, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: projectPath, Provider: codexapp.ProviderLCAgent}); err != nil {
		t.Fatal(err)
	}
	m := Model{
		codexManager: manager,
		allProjects: []model.ProjectSummary{{
			Path:          projectPath,
			PresentOnDisk: true,
		}},
	}
	message := control.EngineerMessage{
		ProjectPath:     projectPath,
		Provider:        control.ProviderLCAgent,
		SessionMode:     control.SessionModeResumeOrNew,
		TargetSessionID: "lca_run_historical",
	}
	disposition := m.engineerMessageDisposition(message)
	if !disposition.wait || disposition.failure != nil {
		t.Fatalf("historical run alias disposition = %#v, want queued for matching active thread", disposition)
	}
	message.TargetSessionID = "lca_unrelated"
	disposition = m.engineerMessageDisposition(message)
	if disposition.failure == nil || !errors.Is(disposition.failure, codexapp.ErrSessionChanged) {
		t.Fatalf("unrelated LCAgent target disposition = %#v, want session-changed failure", disposition)
	}
}

func TestEngineerMessageTerminalReplayIsNotReportedAsPending(t *testing.T) {
	message := control.EngineerMessage{
		ID:          "lcrmsg_delivered",
		ProjectPath: "/tmp/delivered",
		Provider:    control.ProviderClaudeCode,
		State:       control.EngineerMessageDelivered,
	}
	result := engineerMessageControlResult(engineerMessageQueuedMsg{message: message})
	if result.OperationPending || result.Delivery == nil || result.Delivery.State != control.EngineerMessageDelivered {
		t.Fatalf("terminal replay result = %#v", result)
	}
	if !strings.Contains(result.Status, "delivered to") {
		t.Fatalf("terminal replay status = %q", result.Status)
	}
}

func TestStructuredReviewResumesDormantCallerAndWaitsForBusyOne(t *testing.T) {
	path := t.TempDir()
	live := &fakeCodexSession{projectPath: path, snapshot: codexapp.Snapshot{Provider: codexapp.ProviderCodex, ThreadID: "caller", Started: true, Busy: true, ActiveTurnID: "turn"}}
	manager := codexapp.NewManagerWithFactory(func(codexapp.LaunchRequest, func()) (codexapp.Session, error) { return live, nil })
	m := Model{codexManager: manager, allProjects: []model.ProjectSummary{{Path: path, PresentOnDisk: true}}}
	message := control.EngineerMessage{ProjectPath: path, Provider: control.ProviderCodex, SessionMode: control.SessionModeResumeOrNew, TargetSessionID: "caller", AgentTaskRevision: 1}
	if d := m.engineerMessageDisposition(message); !d.deliver || d.wait || d.bindSessionID != "caller" {
		t.Fatalf("dormant caller not resumed: %+v", d)
	}
	noTarget := message
	noTarget.TargetSessionID = ""
	if d := m.engineerMessageDisposition(noTarget); !d.wait || d.deliver {
		t.Fatalf("untargeted review delivered: %+v", d)
	}
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: path, Provider: codexapp.ProviderCodex}); err != nil {
		t.Fatal(err)
	}
	if d := m.engineerMessageDisposition(message); !d.wait || d.deliver {
		t.Fatalf("steered busy caller: %+v", d)
	}
	live.snapshot.Busy = false
	live.snapshot.ActiveTurnID = ""
	if d := m.engineerMessageDisposition(message); !d.deliver || d.wait {
		t.Fatalf("idle caller blocked: %+v", d)
	}
	message.TargetSessionID = "other"
	if d := m.engineerMessageDisposition(message); d.failure == nil || d.deliver {
		t.Fatalf("changed caller accepted: %+v", d)
	}
}

func TestDeskFollowUpOnlyExactOpenIdleTurn(t *testing.T) {
	path := t.TempDir()
	live := &fakeCodexSession{projectPath: path, snapshot: codexapp.Snapshot{
		Provider: codexapp.ProviderClaudeCode, ThreadID: "director", Started: true, Phase: codexapp.SessionPhaseIdle, LatestTurnStateKnown: true, LatestTurnCompleted: true,
	}}
	manager := codexapp.NewManagerWithFactory(func(codexapp.LaunchRequest, func()) (codexapp.Session, error) { return live, nil })
	m := Model{codexManager: manager, allProjects: []model.ProjectSummary{{Path: path, PresentOnDisk: true}}}
	msg := control.EngineerMessage{ID: "one", OperationID: "desk-check:one", CreatedAt: time.Now(), ProjectPath: path, Provider: control.ProviderClaudeCode, TargetSessionID: "director", SessionMode: control.SessionModeResumeOrNew}
	if got := m.engineerMessageDisposition(msg); got.deliver || got.failure == nil {
		t.Fatal("closed session", got)
	}
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: path, Provider: codexapp.ProviderClaudeCode}); err != nil {
		t.Fatal(err)
	}
	if got := m.engineerMessageDisposition(msg); !got.deliver || got.bindSessionID != "director" {
		t.Fatal(got)
	}
	live.snapshot.Busy = true
	if got := m.engineerMessageDisposition(msg); got.deliver || !got.wait {
		t.Fatal("busy", got)
	}
	live.snapshot.Busy = false
	live.snapshot.ThreadID = "other"
	if got := m.engineerMessageDisposition(msg); got.deliver || got.failure == nil {
		t.Fatal("replacement", got)
	}
}

func TestManagerScheduleWaitsForExactIdleSession(t *testing.T) {
	path := t.TempDir()
	live := &fakeCodexSession{projectPath: path, snapshot: codexapp.Snapshot{
		Provider: codexapp.ProviderClaudeCode, ThreadID: "director", Started: true,
		Busy: true, Phase: codexapp.SessionPhaseRunning, BackgroundInputSupported: true,
		BackgroundTasks: []codexapp.BackgroundTaskSnapshot{{ID: "worker"}},
	}}
	launches := 0
	manager := codexapp.NewManagerWithFactory(func(codexapp.LaunchRequest, func()) (codexapp.Session, error) {
		launches++
		return live, nil
	})
	m := Model{codexManager: manager, allProjects: []model.ProjectSummary{{Path: path, PresentOnDisk: true}}}
	message := control.EngineerMessage{
		OperationID: control.ManagerOccurrenceOperation("schedule", time.Now()),
		ProjectPath: path, Provider: control.ProviderClaudeCode, TargetSessionID: "director",
		SessionMode: control.SessionModeResumeOrNew,
	}
	if got := m.engineerMessageDisposition(message); !got.wait || got.deliver || launches != 0 {
		t.Fatalf("unopened session must wait without launching: %+v, launches=%d", got, launches)
	}
	message.ManagerAutoResume = true
	message.State = control.EngineerMessageQueued
	message.UpdatedAt = time.Now()
	message.AttemptCount = 1
	if got := m.engineerMessageDisposition(message); !got.wait || got.deliver {
		t.Fatal("reopened provider during backoff")
	}
	message.UpdatedAt = message.UpdatedAt.Add(-time.Minute)
	if got := m.engineerMessageDisposition(message); !got.deliver || got.bindSessionID != "director" || launches != 0 {
		t.Fatalf("cold wake not routed to approved conversation: %+v", got)
	}
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: path, Provider: codexapp.ProviderClaudeCode}); err != nil {
		t.Fatal(err)
	}
	if got := m.engineerMessageDisposition(message); !got.wait || got.deliver || got.waitReason != "recipient-busy" {
		t.Fatalf("busy session must wait without steering: %+v", got)
	}
	live.snapshot.Busy = false
	live.snapshot.Phase = codexapp.SessionPhaseIdle
	live.snapshot.BackgroundTasks = nil
	if got := m.engineerMessageDisposition(message); !got.deliver || got.bindSessionID != "director" || launches != 1 {
		t.Fatalf("idle exact session was not selected: %+v, launches=%d", got, launches)
	}
	live.snapshot.ThreadID = "replacement"
	if got := m.engineerMessageDisposition(message); got.failure == nil || got.deliver {
		t.Fatalf("replacement session was accepted: %+v", got)
	}
}

func TestManagerScheduleColdMailboxDelivery(t *testing.T) {
	m, st := wakeupsTestModel(t)
	m.claudeAPIKeyWarningAcknowledged = true
	ctx := t.Context()
	path := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: path, Name: "Observer", PresentOnDisk: true, InScope: true}); err != nil {
		t.Fatal(err)
	}
	role, err := st.DesignateResponsibility(ctx, control.Responsibility{Role: "observer", ProjectPath: path, Scope: "Read status",
		Audience: control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio}, DesignatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(48 * time.Hour)}, control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(ctx, path, model.SessionSourceClaudeCode, "key", "saved"); err != nil {
		t.Fatal(err)
	}
	spec := control.ManagerScheduleInput{Role: role.Role, Revision: role.Revision, ProjectPath: path, Provider: control.ProviderClaudeCode,
		SessionID: "saved", Duty: "Inspect resources", Days: 1, Timezone: "UTC", PressureWatch: control.WatchHost, AutoResume: true}
	if err := st.CreateManagerSchedule(ctx, "approved", spec, now); err != nil {
		t.Fatal(err)
	}
	if err := st.ManagerScheduleTick(ctx, now, func(string) control.PressureSample { return control.PressureSample{Alert: true} }); err != nil {
		t.Fatal(err)
	}
	live := &fakeCodexSession{projectPath: path, snapshot: codexapp.Snapshot{Provider: codexapp.ProviderClaudeCode, ThreadID: "saved", Started: true, Phase: codexapp.SessionPhaseIdle}}
	opens := 0
	m.codexManager = codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, _ func()) (codexapp.Session, error) {
		opens++
		if req.ResumeID != "saved" || req.Prompt != "" || !req.RequireResumeID || !req.RequireExactIdleThread || req.ForceNew {
			t.Fatal("unverified resume")
		}
		return live, nil
	})
	m.allProjects = []model.ProjectSummary{{Path: path, Name: "Observer", PresentOnDisk: true, LatestSessionSource: model.SessionSourceClaudeCode}}
	loaded := m.loadEngineerMessagesCmd(true)().(engineerMessagesLoadedMsg)
	next, claim := m.applyEngineerMessagesLoaded(loaded)
	if claim == nil {
		t.Fatalf("missing claim %v", loaded.err)
	}
	m = next.(Model)
	claimed := claim().(engineerMessageClaimedMsg)
	_, deliver := m.applyEngineerMessageClaimed(claimed)
	if deliver == nil {
		t.Fatal("delivery missing")
	}
	deliver()
	receipt, err := st.GetEngineerMessage(ctx, claimed.message.ID)
	if err != nil || receipt.State != control.EngineerMessageDelivered || opens != 1 || len(live.submitted) != 1 || !strings.Contains(live.submitted[0], spec.Duty) {
		t.Fatalf("state=%s opens=%d submitted=%d err=%v %s", receipt.State, opens, len(live.submitted), err, receipt.LastError)
	}
	if replay := m.loadEngineerMessagesCmd(true)().(engineerMessagesLoadedMsg); replay.err != nil || len(replay.messages) != 0 {
		t.Fatal("delivery replayed", replay.err)
	}
}
