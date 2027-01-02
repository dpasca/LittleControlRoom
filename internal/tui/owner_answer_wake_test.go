package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
)

type wakeTestSession struct {
	*fakeCodexSession
	submitErr error
}

func (s *wakeTestSession) SubmitInput(input codexapp.Submission) error {
	if err := input.BeforeStart(); err != nil {
		return err
	}
	if s.submitErr != nil {
		return s.submitErr
	}
	return s.fakeCodexSession.SubmitInput(input)
}

func TestOwnerAnswerWakesIdleClaudeParentOnFirstMailboxPoll(t *testing.T) {
	for _, outcome := range []string{"delivered", "parent resumed", "uncertain", "card closed"} {
		t.Run(outcome, func(t *testing.T) { exerciseOwnerWake(t, outcome) })
	}
}

func exerciseOwnerWake(t *testing.T, outcome string) {
	m, st := wakeupsTestModel(t)
	m.claudeAPIKeyWarningAcknowledged = true
	ctx := t.Context()
	path := t.TempDir()
	const thread = "director"
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: path, Name: "Example", PresentOnDisk: true, InScope: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(ctx, path, model.SessionSourceClaudeCode, "control", thread); err != nil {
		t.Fatal(err)
	}
	live := &fakeCodexSession{projectPath: path, snapshot: codexapp.Snapshot{
		Provider: codexapp.ProviderClaudeCode, ThreadID: thread, Started: true, Busy: true, Phase: codexapp.SessionPhaseRunning,
		ParentAwaitingBackgroundTasks: true, BackgroundInputSupported: true, LatestTurnStateKnown: true, LatestTurnCompleted: false,
		BackgroundTasks: []codexapp.BackgroundTaskSnapshot{{ID: "watch", Status: "running"}},
	}}
	session := &wakeTestSession{fakeCodexSession: live}
	opens := 0
	m.codexManager = codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, _ func()) (codexapp.Session, error) { opens++; return session, nil })
	if _, _, err := m.codexManager.Open(codexapp.LaunchRequest{Provider: codexapp.ProviderClaudeCode, ProjectPath: path}); err != nil {
		t.Fatal(err)
	}
	m.allProjects = []model.ProjectSummary{{Path: path, Name: "Example", PresentOnDisk: true, LatestSessionSource: model.SessionSourceClaudeCode}}
	post, err := st.ManageOwnerCard(ctx, path, model.SessionSourceClaudeCode, "control", ownerboard.Request{Action: "post", Card: &ownerboard.Spec{
		Title: "Example question", Detail: "Check this", Kind: "decision", Key: "first",
		Questions: []ownerboard.Question{{Text: "Ready?", Options: []string{"Yes", "No"}}},
	}}, false)
	if err != nil {
		t.Fatal(err)
	}
	id := post["id"].(string)
	if err := st.AnswerOwnerCard(ctx, id, ownerboard.Answer{Choices: []string{"No"}, Comment: "private comment"}); err != nil {
		t.Fatal(err)
	}
	loaded := m.loadEngineerMessagesCmd(true)().(engineerMessagesLoadedMsg)
	if loaded.err != nil || len(loaded.messages) != 1 {
		t.Fatal(loaded.err, len(loaded.messages))
	}
	answer := loaded.messages[0]
	if !answer.OwnerAnswer() || answer.TargetSessionID != thread {
		t.Fatal("not an exact owner answer")
	}
	ordinary := answer
	ordinary.OperationID = "ordinary"
	if !m.engineerMessageDisposition(ordinary).deliver || !m.engineerMessageDisposition(answer).backgroundOwnerAnswer {
		t.Fatal("the answer must be eligible on the same poll as ordinary mail")
	}
	for _, change := range []func(*codexapp.Snapshot){
		func(s *codexapp.Snapshot) { s.ParentTurnActive = true },
		func(s *codexapp.Snapshot) { s.ParentAwaitingBackgroundTasks = false },
		func(s *codexapp.Snapshot) { s.BackgroundInputSupported = false },
		func(s *codexapp.Snapshot) { s.BusyExternal = true },
		func(s *codexapp.Snapshot) { s.Compacting = true },
		func(s *codexapp.Snapshot) { s.CheckpointPending = true },
		func(s *codexapp.Snapshot) { s.PendingModel = "other" },
		func(s *codexapp.Snapshot) { s.ThreadID = "other" },
		func(s *codexapp.Snapshot) { s.BackgroundTasks = nil },
		func(s *codexapp.Snapshot) { s.PendingApproval = &codexapp.ApprovalRequest{} },
	} {
		saved := live.snapshot
		change(&live.snapshot)
		if got := m.engineerMessageDisposition(answer); got.deliver {
			t.Fatalf("unsafe delivery: %+v", live.snapshot)
		}
		live.snapshot = saved
	}
	uncertain := answer
	uncertain.SubmissionUncertain = true
	if got := m.engineerMessageDisposition(uncertain); got.deliver {
		t.Fatal("uncertain delivery must wait for full reconciliation")
	}
	next, claim := m.applyEngineerMessagesLoaded(loaded)
	if claim == nil {
		t.Fatal("no immediate claim")
	}
	m = next.(Model)
	claimed := claim().(engineerMessageClaimedMsg)
	if !claimed.claimed || claimed.err != nil {
		t.Fatal(claimed.err)
	}
	_, deliver := m.applyEngineerMessageClaimed(claimed)
	if deliver == nil {
		t.Fatal("missing launch command")
	}
	switch outcome {
	case "parent resumed":
		live.snapshot.ParentTurnActive = true
		live.snapshot.ParentAwaitingBackgroundTasks = false
	case "uncertain":
		session.submitErr = errors.New("write outcome unknown")
	case "card closed":
		if _, err := st.ManageOwnerCard(ctx, path, model.SessionSourceClaudeCode, "control", ownerboard.Request{Action: "close", ID: id, Outcome: "Handled separately"}, false); err != nil {
			t.Fatal(err)
		}
	}
	deliver()
	receipt, err := st.GetEngineerMessage(ctx, answer.ID)
	if outcome != "delivered" {
		want := control.EngineerMessageQueued
		if outcome == "card closed" {
			want = control.EngineerMessageFailed
		}
		if err != nil || receipt.State != want || receipt.SubmissionUncertain != (outcome == "uncertain") || receipt.TargetSessionID != thread || len(live.submissions) != 0 || opens != 1 {
			t.Fatalf("state=%s uncertain=%v submissions=%d error=%v %s", receipt.State, receipt.SubmissionUncertain, len(live.submissions), err, receipt.LastError)
		}
		return
	}
	if err != nil || receipt.State != control.EngineerMessageDelivered || receipt.AttemptCount != 1 || opens != 1 || len(live.submissions) != 1 {
		t.Fatalf("state=%s attempts=%d opens=%d submissions=%d error=%v %s", receipt.State, receipt.AttemptCount, opens, len(live.submissions), err, receipt.LastError)
	}
	in := live.submissions[0]
	if !in.RequireIdle || in.BeforeStart == nil || !strings.Contains(in.Text, id) || strings.Contains(in.Text, "private comment") || !live.snapshot.Busy {
		t.Fatal("expected the verified pointer on the original busy stream")
	}
	if replay := m.loadEngineerMessagesCmd(true)().(engineerMessagesLoadedMsg); replay.err != nil || len(replay.messages) != 0 {
		t.Fatal("replayed owner answer", replay.err)
	}
}
