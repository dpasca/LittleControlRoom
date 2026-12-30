package tui

import (
	"encoding/json"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"lcroom/internal/codexapp"
	"lcroom/internal/control"
	"lcroom/internal/model"
)

type activeWorkerFixture struct {
	*fakeCodexSession
	received int
}

func (s *activeWorkerFixture) SubmitInput(input codexapp.Submission) error {
	if input.ActiveWorkerKey != s.snapshot.ControlSessionKey || input.TurnAdmission == nil || input.BeforeStart == nil {
		return codexapp.ErrSessionChanged
	}
	release, err := input.TurnAdmission()
	if err != nil {
		return err
	}
	defer release()
	if err := input.BeforeStart(); err != nil {
		return err
	}
	s.received++
	return nil
}

func TestWorkerRunApprovalThroughLiveDelivery(t *testing.T) {
	for _, mode := range []string{"single", "combined", "automatic", "retry", "collab"} {
		t.Run(mode, func(t *testing.T) { checkWorkerDelivery(t, mode) })
	}
}

func checkWorkerDelivery(t *testing.T, mode string) {
	ctx := t.Context()
	svc := newControlTestService(t)
	st := svc.Store()
	origin, target := t.TempDir(), t.TempDir()
	propose := func(id string, capability control.CapabilityName, args any) externalControlProposalLoadedMsg {
		t.Helper()
		raw, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		op, err := st.CreateControlOperation(ctx, control.Operation{ID: id, Source: "mcp", Provider: "claude_code",
			SessionKey: "caller", ProjectPath: origin, Invocation: control.Invocation{Capability: capability, Args: raw}})
		if err != nil {
			t.Fatal(err)
		}
		if _, ok, err := st.ClaimNextControlOperation(ctx); err != nil || !ok {
			t.Fatal(err)
		}
		m := Model{ctx: ctx, svc: svc, allProjects: []model.ProjectSummary{{Path: target, PresentOnDisk: true}}}
		return m.loadExternalControlProposalCmd(op.ID)().(externalControlProposalLoadedMsg)
	}
	args := map[string]any{"provider": "claude_code", "model": "fixture", "title": "Fixture", "prompt": "run", "structured_results": true}
	creation := propose("lcrop_fixture_launch", control.CapabilityAgentTaskCreate, args)
	if creation.err != nil || creation.automatic || !creation.workerDelegationEligible {
		t.Fatal("expected explicit approval", creation.err)
	}
	m := New(ctx, svc)
	next, _ := m.applyExternalControlProposalLoaded(creation)
	m = normalizeUpdateModel(next)
	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	m = normalizeUpdateModel(next)
	choice := '6'
	if mode == "single" {
		choice = '5'
	}
	if mode == "collab" {
		choice = '4'
	}
	next, save := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{choice}})
	m = normalizeUpdateModel(next)
	if m.externalControlConfirmation.selected != int(choice-'1') || mode != "collab" && save != nil {
		t.Fatal("worker messages need an explicit preview")
	}
	if mode != "collab" {
		next, save = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = normalizeUpdateModel(next)
	}
	if save == nil || m.externalControlConfirmation == nil || !m.externalControlConfirmation.submitting {
		t.Fatal("missing submission")
	}
	if _, again := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); again != nil {
		t.Fatal("repeat approval")
	}
	if saved := save().(projectCollaborationApprovedMsg); saved.err != nil {
		t.Fatal(saved.err)
	}
	if mode == "collab" {
		m = New(ctx, svc)
		loaded := m.openProjectCollaborations(origin)()
		next, _ := m.Update(loaded)
		m = normalizeUpdateModel(next)
		m.codexSnapshots[origin] = codexapp.Snapshot{Provider: codexapp.ProviderClaudeCode, Started: true, ThreadID: "director", ControlSessionKey: "caller"}
		if !strings.Contains(m.renderProjectCollaborations("", 112, 26), "open session director") {
			t.Fatal("cannot identify the open director")
		}
		key := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("m")}
		next, preview := m.Update(key)
		m = normalizeUpdateModel(next)
		if preview != nil || !strings.Contains(m.renderProjectCollaborations("", 90, 22), "24 hours") {
			t.Fatal("missing explicit add-on preview")
		}
		next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
		m = normalizeUpdateModel(next)
		if grants, _ := st.ListControlPermissions(ctx, origin); len(grants) != 1 {
			t.Fatal("cancel changed delegation")
		}
		next, _ = m.Update(key)
		m = normalizeUpdateModel(next)
		next, apply := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
		m = normalizeUpdateModel(next)
		if apply == nil || !m.projectCollaborationDialog.busy {
			t.Fatal("no approval")
		}
		if _, again := m.Update(tea.KeyMsg{Type: tea.KeyEnter}); again != nil {
			t.Fatal("duplicate save")
		}
		next, _ = m.Update(apply())
		m = normalizeUpdateModel(next)
		if !strings.Contains(m.renderProjectCollaborations("", 112, 26), "First-run messages") {
			t.Fatal(m.projectCollaborationDialog.errorText)
		}
	}
	if mode == "automatic" || mode == "retry" || mode == "collab" {
		if _, err := st.UpdateControlOperationStatus(ctx, creation.operation.ID, control.OperationCompleted, nil, nil); err != nil {
			t.Fatal(err)
		}
		creation = propose("lcrop_auto_launch", control.CapabilityAgentTaskCreate, args)
		if creation.err != nil || !creation.automatic {
			t.Fatal("worker was not auto-approved", creation.err)
		}
	}
	task, err := st.CreateAgentTask(ctx, model.CreateAgentTaskInput{Title: "Fixture", Kind: model.AgentTaskKindAgent,
		OriginOperationID: creation.operation.ID, OriginWorktreePath: origin, OriginProjectPath: origin,
		OriginProvider: model.SessionSourceClaudeCode, OriginSessionKey: "caller", OriginSessionID: "director",
		WorkspacePath: target, Provider: model.SessionSourceClaudeCode, SessionID: "worker", Workflow: model.AgentTaskWorkflow{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	startID := creation.operation.ID
	admit := confirmedTaskTurnAdmission(svc, task, false)
	if mode == "retry" {
		if _, err := st.UpdateControlOperationStatus(ctx, startID, control.OperationFailed, nil, nil); err != nil {
			t.Fatal(err)
		}
		resumed := propose("lcrop_resume", control.CapabilityAgentTaskContinue, map[string]any{"task_id": task.ID, "provider": "claude_code", "model": "fixture", "session_mode": "resume_or_new", "prompt": "retry"})
		if !resumed.automatic || resumed.err != nil {
			t.Fatal("retry missing its own authorization", resumed.err)
		}
		startID = resumed.operation.ID
		admit = confirmedContinuationAdmission(svc, task, "", startID)
	}
	unlock, err := admit(target, "worker-key")
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	if err := st.BindEngineerSession(ctx, target, task.Provider, "worker-key", task.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateControlOperationStatus(ctx, startID, control.OperationCompleted, nil, nil); err != nil {
		t.Fatal(err)
	}
	worker := &activeWorkerFixture{fakeCodexSession: &fakeCodexSession{projectPath: target, snapshot: codexapp.Snapshot{
		ProjectPath: target, Provider: codexapp.ProviderClaudeCode, ThreadID: task.SessionID, Started: true,
		Busy: true, Phase: codexapp.SessionPhaseRunning, ControlSessionKey: "worker-key", BackgroundInputSupported: true}}}
	manager := codexapp.NewManagerWithFactory(func(codexapp.LaunchRequest, func()) (codexapp.Session, error) { return worker, nil })
	defer manager.CloseAll()
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: target, Provider: codexapp.ProviderClaudeCode}); err != nil {
		t.Fatal(err)
	}
	project := model.ProjectSummary{Path: target, PresentOnDisk: true}
	m = Model{ctx: ctx, svc: svc, codexManager: manager, allProjects: []model.ProjectSummary{project}}
	m.claudeAPIKeyWarningAcknowledged = true
	for _, id := range []string{"lcrop_first", "lcrop_second", "lcrop_idle"} {
		input := control.EngineerSendPromptInput{Provider: control.ProviderClaudeCode, SessionMode: control.SessionModeResumeOrNew,
			ProjectPath: target, Prompt: id, TargetSessionID: task.SessionID}
		send := propose(id, control.CapabilityEngineerSendPrompt, input)
		if send.err != nil || !send.automatic {
			t.Fatal("unexpected second confirmation", send.err, send.preflight.refusal)
		}
		if err := json.Unmarshal(send.operation.Invocation.Args, &input); err != nil {
			t.Fatal(err)
		}
		outcome := m.executeEngineerSendPromptWithTrackedTodo(input, project, model.TodoItem{ProjectPath: target})
		if outcome.err != nil || outcome.cmd == nil {
			t.Fatal("queue", outcome.err)
		}
		queued := outcome.cmd().(engineerMessageQueuedMsg)
		claimed := m.claimEngineerMessageCmd(queued.message.ID, task.SessionID)().(engineerMessageClaimedMsg)
		if queued.err != nil || !claimed.claimed || claimed.err != nil || claimed.message.WorkerControlKey != "worker-key" {
			t.Fatal("claim", queued.err, claimed.claimed, claimed.err)
		}
		_, deliver := m.applyEngineerMessageClaimed(claimed)
		if deliver == nil {
			t.Fatal("missing delivery")
		}
		want := control.EngineerMessageDelivered
		if id == "lcrop_idle" {
			// End the turn between queue claim and provider admission.
			worker.snapshot.Busy = false
			want = control.EngineerMessageFailed
		}
		deliver()
		receipt, err := st.GetEngineerMessage(ctx, claimed.message.ID)
		if err != nil || receipt.State != want {
			t.Fatal(id, receipt.State, receipt.LastError, err)
		}
	}
	current, err := st.GetAgentTask(ctx, task.ID)
	if err != nil || current.Workflow.RunID != 1 || worker.received != 2 {
		t.Fatal(current.Workflow, worker.received, err)
	}
}
