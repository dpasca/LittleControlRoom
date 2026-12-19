package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func acceptedFollowUpFixture(t *testing.T, st *Store) model.AgentTask {
	t.Helper()
	ctx := t.Context()
	task := supervisionTask(t, st, 0)
	saved := model.AgentTaskModelSelection{Provider: model.SessionSourceCodex, Model: "fixture-model"}
	repo := model.AgentTaskRepository{Write: true, Isolated: true, Root: task.WorkspacePath, State: "released", HandoffFingerprint: "accepted-baseline"}
	session := task.ID + "-worker"
	task, err := st.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: task.ID, ModelSelection: &saved, Repository: &repo, SessionID: &session})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BeginStructuredTaskRun(ctx, task, "worker-key", false); err != nil {
		t.Fatal(err)
	}
	task, err = st.SubmitAgentTaskResult(ctx, model.AgentTaskActor{ProjectPath: task.WorkspacePath, Provider: task.Provider, SessionKey: "worker-key"}, control.AgentTaskSubmitResultInput{
		TaskID: task.ID, RunID: 1, AgentTaskResultPayload: model.AgentTaskResultPayload{Outcome: "ready_for_review", Summary: "Done"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.FinalizeStructuredTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	task, err = st.ReviewAgentTaskResult(ctx, model.AgentTaskActor{ProjectPath: supervisionCaller, Provider: model.SessionSourceCodex, SessionKey: "caller-key"}, control.AgentTaskReviewResultInput{
		TaskID: task.ID, Revision: 1, Decision: "accept", Summary: "Reviewed",
	})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func proposeAcceptedFollowUp(t *testing.T, st *Store, id, caller string, task model.AgentTask, input control.AgentTaskContinueInput) control.Operation {
	t.Helper()
	input.TaskID, input.Prompt = task.ID, "Next local work on "+task.ID
	input.SessionMode = control.SessionModeResumeOrNew
	if input.Provider == "" {
		input.Provider = control.ProviderCodex
	}
	raw, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	op, err := st.CreateControlOperation(t.Context(), control.Operation{ID: id, Source: "mcp", Provider: "codex",
		ProjectPath: supervisionCaller, SessionKey: caller, Invocation: control.Invocation{Capability: control.CapabilityAgentTaskContinue, Args: raw}})
	if err != nil {
		t.Fatal(err)
	}
	return op
}

func TestAcceptedFollowUpBatchIsFiniteAndSurvivesRestart(t *testing.T) {
	ctx := t.Context()
	db := filepath.Join(t.TempDir(), "state.sqlite")
	st, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	left, right, outside := acceptedFollowUpFixture(t, st), acceptedFollowUpFixture(t, st), acceptedFollowUpFixture(t, st)
	first := proposeAcceptedFollowUp(t, st, "lcrop_batch_first", "caller-key", left, control.AgentTaskContinueInput{})
	claimed, found, err := st.ClaimNextControlOperation(ctx)
	if err != nil || !found || claimed.ID != first.ID {
		t.Fatalf("claim first: %s %v %v", claimed.ID, found, err)
	}
	if _, approved, err := st.ConfirmAcceptedFollowUp(ctx, first.ID); approved || err != nil {
		t.Fatalf("acceptance authorized new work by itself: %v %v", approved, err)
	}
	second := proposeAcceptedFollowUp(t, st, "lcrop_batch_second", "caller-key", right, control.AgentTaskContinueInput{})
	proposeAcceptedFollowUp(t, st, "lcrop_batch_other_caller", "another-caller", outside, control.AgentTaskContinueInput{})
	proposeAcceptedFollowUp(t, st, "lcrop_batch_model", "caller-key", outside, control.AgentTaskContinueInput{
		EngineerModelSelection: control.EngineerModelSelection{Model: "different-model"},
	})
	proposeAcceptedFollowUp(t, st, "lcrop_batch_duplicate_task", "caller-key", left, control.AgentTaskContinueInput{})
	items, err := st.AcceptedFollowUpPreview(ctx, claimed)
	if err != nil || len(items) != 2 || items[0].OperationID != first.ID || items[1].OperationID != second.ID {
		t.Fatalf("preview: %+v %v", items, err)
	}
	changed := append([]AcceptedFollowUpItem(nil), items...)
	changed[1].Prompt = "substituted prompt"
	if err := st.ApproveAcceptedFollowUpPlan(ctx, first.ID, changed); err == nil {
		t.Fatal("approved a different plan than the preview")
	}
	if err := st.ApproveAcceptedFollowUpPlan(ctx, first.ID, items); err != nil {
		t.Fatal(err)
	}
	op, approved, err := st.ConfirmAcceptedFollowUp(ctx, first.ID)
	if err != nil || !approved || op.ConfirmationBy != control.ConfirmationAcceptedFollowUp {
		t.Fatalf("confirm first: %v %v", approved, err)
	}
	if _, err := st.ValidateAcceptedFollowUpLaunch(ctx, op); err != nil {
		t.Fatal(err)
	}
	if _, replayed, err := st.ConfirmAcceptedFollowUp(ctx, first.ID); replayed || err != nil {
		t.Fatalf("replay: %v %v", replayed, err)
	}

	// The pending second request keeps its binding through a host restart.
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(db); err != nil {
		t.Fatal(err)
	}
	if err := st.RequeueWaitingControlOperations(ctx); err != nil {
		t.Fatal(err)
	}
	if err := st.FailInterruptedAcceptedFollowUps(ctx); err != nil {
		t.Fatal(err)
	}
	if interrupted, err := st.GetControlOperation(ctx, first.ID); err != nil || interrupted.Status != control.OperationFailed {
		t.Fatalf("running request was not settled as uncertain: %+v %v", interrupted, err)
	}
	for {
		next, found, err := st.ClaimNextControlOperation(ctx)
		if err != nil || !found {
			t.Fatalf("claim after reopen: %v %v", found, err)
		}
		if next.ID == second.ID {
			break
		}
		if _, approved, err := st.ConfirmAcceptedFollowUp(ctx, next.ID); approved || err != nil {
			t.Fatalf("unlisted proposal escaped scope: %v %v", approved, err)
		}
		// Leave an unrelated approval waiting. The queued plan may pass it.
	}
	secondOp, approved, err := st.ConfirmAcceptedFollowUp(ctx, second.ID)
	if err != nil || !approved {
		t.Fatalf("second approval: %v %v", approved, err)
	}
	replacement := "replacement-worker"
	if _, err := st.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: right.ID, SessionID: &replacement}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ValidateAcceptedFollowUpLaunch(ctx, secondOp); err == nil {
		t.Fatal("admitted a replacement worker")
	}
	plans, err := st.ListAcceptedFollowUpPlans(ctx, supervisionCaller)
	if err != nil || len(plans) != 1 {
		t.Fatalf("plans: %+v %v", plans, err)
	}
	if err := st.RevokeAcceptedFollowUpPlan(ctx, supervisionCaller, -plans[0].ID); err != nil {
		t.Fatal(err)
	}
	original := right.SessionID
	if _, err := st.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: right.ID, SessionID: &original}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ValidateAcceptedFollowUpLaunch(ctx, secondOp); err == nil {
		t.Fatal("admitted a revoked item")
	}
}

func TestAcceptedFollowUpExpiryRefusesQueuedApproval(t *testing.T) {
	ctx := t.Context()
	st := supervisionStore(t)
	left, right := acceptedFollowUpFixture(t, st), acceptedFollowUpFixture(t, st)
	first := proposeAcceptedFollowUp(t, st, "lcrop_expire_first", "caller-key", left, control.AgentTaskContinueInput{})
	claimed, _, err := st.ClaimNextControlOperation(ctx)
	if err != nil || claimed.ID != first.ID {
		t.Fatalf("claim: %s %v", claimed.ID, err)
	}
	proposeAcceptedFollowUp(t, st, "lcrop_expire_later", "caller-key", right, control.AgentTaskContinueInput{})
	items, err := st.AcceptedFollowUpPreview(ctx, claimed)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ApproveAcceptedFollowUpPlan(ctx, first.ID, items); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE accepted_followup_plans SET expires_at=?`, time.Now().Add(-time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, approved, err := st.ConfirmAcceptedFollowUp(ctx, first.ID); approved || err == nil {
		t.Fatalf("expired item: %v %v", approved, err)
	}
}
