package tui

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"lcroom/internal/codexapp"
	"lcroom/internal/control"
	"lcroom/internal/model"

	tea "github.com/charmbracelet/bubbletea"
)

func TestProjectMessageResolvesCurrentSessionAfterWaiting(t *testing.T) {
	svc := newControlTestService(t)
	path := t.TempDir()
	project := model.ProjectSummary{Path: path, PresentOnDisk: true, LatestSessionID: "stale-disk-session", LatestSessionFormat: "modern"}
	live := &fakeCodexSession{projectPath: path, snapshot: codexapp.Snapshot{Provider: codexapp.ProviderOpenCode, ThreadID: "first", Started: true, Busy: true, ActiveTurnID: "turn"}}
	manager := codexapp.NewManagerWithFactory(func(codexapp.LaunchRequest, func()) (codexapp.Session, error) { return live, nil })
	m := Model{ctx: t.Context(), svc: svc, codexManager: manager, allProjects: []model.ProjectSummary{project}}
	queued := m.createEngineerMessageCmd(control.Invocation{}, control.EngineerSendPromptInput{SessionMode: control.SessionModeResumeOrNew, FollowCurrentSession: true}, project, codexapp.ProviderOpenCode, "Project update")().(engineerMessageQueuedMsg)
	if queued.err != nil {
		t.Fatal(queued.err)
	}
	message := queued.message
	if message.TargetSessionID != "" || !message.FollowCurrentSession {
		t.Fatalf("premature binding: %#v", message)
	}
	if d := m.engineerMessageDisposition(message); !d.wait || d.deliver || d.failure != nil {
		t.Fatalf("missing live recipient: %#v", d)
	}
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: path, Provider: codexapp.ProviderOpenCode}); err != nil {
		t.Fatal(err)
	}
	if d := m.engineerMessageDisposition(message); !d.wait || d.failure != nil {
		t.Fatalf("busy recipient: %#v", d)
	}
	live.snapshot.ThreadID = "replacement"
	live.snapshot.Busy = false
	live.snapshot.ActiveTurnID = ""
	d := m.engineerMessageDisposition(message)
	if !d.deliver || d.failure != nil || d.bindSessionID != "replacement" {
		t.Fatalf("replacement recipient: %#v", d)
	}
	// An interrupted submission is uncertain, so even current-session messages
	// must retain that bound recipient rather than duplicate into another thread.
	message.TargetSessionID = "first"
	if d := m.engineerMessageDisposition(message); !errors.Is(d.failure, codexapp.ErrSessionChanged) {
		t.Fatalf("bound retry crossed recipients: %#v", d)
	}
}

func TestStartIfClosedDeliversOriginalAssignment(t *testing.T) {
	for _, scenario := range []string{"closed", "already open", "opens during launch", "restart after claim"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := t.Context()
			svc := newControlTestService(t)
			path := t.TempDir()
			project := model.ProjectSummary{Path: path, PresentOnDisk: true, LatestSessionID: "historical", LatestSessionSource: model.SessionSourceCodex}
			session := &fakeCodexSession{projectPath: path, snapshot: codexapp.Snapshot{
				Provider: codexapp.ProviderCodex, ThreadID: "recipient", Started: true, Phase: codexapp.SessionPhaseIdle,
			}}
			var launches []codexapp.LaunchRequest
			manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, _ func()) (codexapp.Session, error) {
				launches = append(launches, req)
				return session, nil
			})
			m := Model{ctx: ctx, svc: svc, codexManager: manager, allProjects: []model.ProjectSummary{project}}
			manualOpen := func() {
				t.Helper()
				if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: path, Provider: codexapp.ProviderCodex}); err != nil {
					t.Fatal(err)
				}
			}
			if scenario == "already open" {
				manualOpen()
			}
			input := control.EngineerSendPromptInput{
				ProjectPath: path, Provider: control.ProviderCodex, SessionMode: control.SessionModeStartIfClosed, Prompt: "Research the options",
			}
			args, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			op, err := svc.Store().CreateControlOperation(ctx, control.Operation{
				ID: "lcrop_assignment", ProjectPath: "/caller", Provider: "codex", SessionKey: "caller",
				Invocation: control.Invocation{Capability: control.CapabilityEngineerSendPrompt, Args: args},
			})
			if err != nil {
				t.Fatal(err)
			}
			requireStatus := func(operation control.OperationStatus, state control.EngineerMessageState) {
				t.Helper()
				items, err := svc.Store().ListEngineerDeliveryStatuses(ctx, 10)
				if err != nil || len(items) != 1 || items[0].OperationID != op.ID ||
					items[0].Operation != operation || items[0].State != state {
					t.Fatalf("delivery statuses = %+v, error = %v", items, err)
				}
			}
			requireStatus(control.OperationProposed, "")
			if _, err := svc.Store().UpdateControlOperationStatus(ctx, op.ID, control.OperationRunning, nil, nil); err != nil {
				t.Fatal(err)
			}
			queue := m.createEngineerMessageCmd(op.Invocation, input, project, codexapp.ProviderCodex, input.Prompt)
			first := queue().(engineerMessageQueuedMsg)
			retry := queue().(engineerMessageQueuedMsg)
			if first.err != nil || retry.err != nil || first.message.ID != retry.message.ID || first.message.TargetSessionID != "" {
				t.Fatalf("queue did not preserve the original request: first=%+v retry=%+v", first, retry)
			}
			requireStatus(control.OperationRunning, control.EngineerMessageQueued)
			deliver := func(message control.EngineerMessage, beforeLaunch func()) control.EngineerMessage {
				t.Helper()
				updated, claim := m.applyEngineerMessagesLoaded(engineerMessagesLoadedMsg{messages: []control.EngineerMessage{message}})
				m = updated.(Model)
				if claim == nil {
					t.Fatal("no delivery attempt")
				}
				result := claim()
				cmd := func() tea.Msg { return result }
				if msg, ok := result.(engineerMessageClaimedMsg); ok {
					updated, cmd = m.applyEngineerMessageClaimed(msg)
					m = updated.(Model)
				}
				if beforeLaunch != nil {
					beforeLaunch()
				}
				for _, msg := range collectCmdMsgs(cmd) {
					if info, ok := msg.(engineerMessageDeliveryRecordedMsg); ok {
						if info.recordErr != nil {
							t.Fatal(info.recordErr)
						}
						updated, _ := m.applyEngineerMessageDeliveryRecorded(info)
						m = updated.(Model)
						return info.message
					}
				}
				t.Fatal("no delivery receipt")
				return control.EngineerMessage{}
			}
			if scenario == "restart after claim" {
				if _, claimed, err := svc.Store().ClaimEngineerMessage(ctx, first.message.ID, ""); err != nil || !claimed {
					t.Fatalf("claimed = %t, error = %v", claimed, err)
				}
				if err := svc.Store().RequeueDeliveringEngineerMessages(ctx); err != nil {
					t.Fatal(err)
				}
				original, err := svc.Store().GetEngineerMessage(ctx, first.message.ID)
				if err != nil {
					t.Fatal(err)
				}
				got := deliver(original, nil)
				if got.State != control.EngineerMessageFailed || len(launches) != 0 || !strings.Contains(got.LastError, "may have reached") {
					t.Fatalf("ambiguous delivery was not handed off for review: %+v, launches = %d", got, len(launches))
				}
				requireStatus(control.OperationFailed, control.EngineerMessageFailed)
				return
			}
			message := first.message
			if scenario == "opens during launch" {
				message = deliver(message, manualOpen)
				if message.State != control.EngineerMessageQueued || session.snapshot.Closed || len(session.submitted) != 0 {
					t.Fatalf("opening session was changed: %+v", message)
				}
			}
			message = deliver(message, nil)
			if message.ID != first.message.ID || message.State != control.EngineerMessageDelivered ||
				message.TargetSessionID != "recipient" || len(launches) != 1 {
				t.Fatalf("delivery = %+v, launches = %d", message, len(launches))
			}
			requireStatus(control.OperationCompleted, control.EngineerMessageDelivered)
			if scenario == "closed" {
				req := launches[0]
				if !req.ForceNew || !req.RequireNoLiveSession || !strings.Contains(req.Prompt, input.Prompt) {
					t.Fatalf("assignment did not start fresh: %+v", req)
				}
			} else if len(session.submitted) != 1 || !strings.Contains(session.submitted[0], input.Prompt) {
				t.Fatalf("open session submissions = %v", session.submitted)
			}
		})
	}
}

func TestCurrentRecipientRaceRequeuesOnlyBeforeSubmission(t *testing.T) {
	for _, tc := range []struct {
		name        string
		deliveryErr error
		wantState   control.EngineerMessageState
		wantTarget  string
		uncertain   bool
	}{
		{"changed before submission", codexapp.ErrCurrentSessionUnavailable, control.EngineerMessageQueued, "", false},
		{"uncertain failure", errors.New("transport disconnected"), control.EngineerMessageFailed, "original", false},
		{"delivered", nil, control.EngineerMessageDelivered, "original", false},
		{"restart followed by replacement", codexapp.ErrCurrentSessionUnavailable, control.EngineerMessageFailed, "original", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newControlTestService(t)
			message, err := svc.Store().CreateEngineerMessage(t.Context(), control.EngineerMessage{ProjectPath: t.TempDir(), Provider: control.ProviderCodex, SessionMode: control.SessionModeResumeOrNew, FollowCurrentSession: true, Prompt: "Project update"})
			if err != nil {
				t.Fatal(err)
			}
			message, _, err = svc.Store().ClaimEngineerMessage(t.Context(), message.ID, "original")
			if err != nil {
				t.Fatal(err)
			}
			if tc.uncertain {
				if err := svc.Store().RequeueDeliveringEngineerMessages(t.Context()); err != nil {
					t.Fatal(err)
				}
				message, _, err = svc.Store().ClaimEngineerMessage(t.Context(), message.ID, "original")
				if err != nil {
					t.Fatal(err)
				}
			}
			m := Model{ctx: t.Context(), svc: svc}
			cmd := m.engineerMessageDeliveryCmd(message, func() tea.Msg {
				return codexSessionOpenedMsg{projectPath: message.ProjectPath, err: tc.deliveryErr, snapshot: codexapp.Snapshot{ThreadID: "original"}}
			})
			var receipt *engineerMessageDeliveryRecordedMsg
			for _, msg := range collectCmdMsgs(cmd) {
				if recorded, ok := msg.(engineerMessageDeliveryRecordedMsg); ok {
					receipt = &recorded
				}
				if opened, ok := msg.(codexSessionOpenedMsg); ok && tc.wantState == control.EngineerMessageQueued {
					if !opened.deliveryDeferred {
						t.Fatal("queued delivery still reports a session-open failure")
					}
					pending := m
					pending.codexPendingOpen = &codexPendingOpenState{projectPath: message.ProjectPath}
					updated, _ := pending.applyCodexSessionOpenedMsg(opened)
					got := updated.(Model)
					if len(got.errorLogEntries) != 0 || got.codexPendingOpen != nil {
						t.Fatalf("deferred delivery left a failure or loading state: %#v", got.codexPendingOpen)
					}
				}
			}
			if receipt == nil || receipt.recordErr != nil {
				t.Fatalf("receipt: %#v", receipt)
			}
			if receipt.message.State != tc.wantState || receipt.message.TargetSessionID != tc.wantTarget {
				t.Fatalf("receipt: %#v", receipt.message)
			}
		})
	}
}
