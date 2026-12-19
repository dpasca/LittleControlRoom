package store

import (
	"path/filepath"
	"testing"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func TestSerialFollowUpsAuthorizeDifferentPromptsAfterAcceptanceAndRestart(t *testing.T) {
	ctx := t.Context()
	db := filepath.Join(t.TempDir(), "serial.sqlite")
	st, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	task := acceptedFollowUpFixture(t, st)
	first := proposeAcceptedFollowUp(t, st, "lcrop_serial_first", "caller-key", task, control.AgentTaskContinueInput{})
	op, found, err := st.ClaimNextControlOperation(ctx)
	if err != nil || !found || op.ID != first.ID {
		t.Fatalf("claim first: %s %v %v", op.ID, found, err)
	}
	if _, auto, err := st.ConfirmSerialFollowUp(ctx, first.ID); auto || err != nil {
		t.Fatalf("auto-approved without opt-in: %v %v", auto, err)
	}
	preview, err := st.SerialFollowUpPreview(ctx, op)
	if err != nil || preview == "" {
		t.Fatalf("preview: %q %v", preview, err)
	}
	if _, err := st.ApproveSerialFollowUps(ctx, first.ID, preview+" stale"); err == nil {
		t.Fatal("stale operator preview accepted")
	}
	op, err = st.ApproveSerialFollowUps(ctx, first.ID, preview)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.ValidateSerialFollowUpLaunch(ctx, op); err != nil {
		t.Fatal(err)
	}
	if _, replay, err := st.ConfirmSerialFollowUp(ctx, first.ID); replay || err != nil {
		t.Fatalf("replay: %v %v", replay, err)
	}
	if _, err := st.UpdateControlOperationStatus(ctx, first.ID, control.OperationCompleted, nil, nil); err != nil {
		t.Fatal(err)
	}
	current, err := st.GetAgentTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BeginStructuredTaskRun(ctx, current, "worker-key", false); err != nil {
		t.Fatal(err)
	}
	submitted, err := st.SubmitAgentTaskResult(ctx, model.AgentTaskActor{ProjectPath: task.WorkspacePath, Provider: task.Provider, SessionKey: "worker-key"},
		control.AgentTaskSubmitResultInput{TaskID: task.ID, RunID: 2, AgentTaskResultPayload: model.AgentTaskResultPayload{Outcome: "ready_for_review", Summary: "serial work done"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.FinalizeStructuredTask(ctx, submitted); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ReviewAgentTaskResult(ctx, model.AgentTaskActor{ProjectPath: supervisionCaller, Provider: model.SessionSourceCodex, SessionKey: "caller-key"},
		control.AgentTaskReviewResultInput{TaskID: task.ID, Revision: 2, Decision: "accept", Summary: "checked"}); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(db); err != nil {
		t.Fatal(err)
	}
	second := permissionOperation(t, st, "lcrop_serial_next", "caller-key", supervisionCaller, "", control.CapabilityAgentTaskContinue,
		map[string]any{"task_id": task.ID, "provider": "codex", "session_mode": "resume_or_new", "prompt": "A different local prompt"})
	if first.ID == second.ID {
		t.Fatal("fixture must test a new operation")
	}
	if op, found, err := st.ClaimNextControlOperation(ctx); err != nil || !found || op.ID != second.ID {
		t.Fatalf("claim second: %s %v %v", op.ID, found, err)
	}
	op, auto, err := st.ConfirmSerialFollowUp(ctx, second.ID)
	if err != nil || !auto {
		t.Fatalf("normal acceptance retirement lost the serial grant: %v %v", auto, err)
	}
	if _, err := st.ValidateSerialFollowUpLaunch(ctx, op); err != nil {
		t.Fatal(err)
	}
	current, err = st.GetAgentTask(ctx, task.ID)
	if err != nil || current.Workflow.SerialFollowUps.Remaining != control.SerialFollowUpLimit-1 {
		t.Fatalf("remaining: %+v %v", current.Workflow.SerialFollowUps, err)
	}
	changed := "replacement"
	if _, err := st.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: task.ID, SessionID: &changed}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ValidateSerialFollowUpLaunch(ctx, op); err == nil {
		t.Fatal("admitted a different worker")
	}
	if _, err := st.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: task.ID, SessionID: &task.SessionID}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RevokeAgentTaskSupervision(ctx, task.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ValidateSerialFollowUpLaunch(ctx, op); err == nil {
		t.Fatal("admitted queued work after explicit revoke")
	}
}

func TestSerialFollowUpsFailClosedForAmbiguousLegacyAndStops(t *testing.T) {
	st := supervisionStore(t)
	ctx := t.Context()
	task := acceptedFollowUpFixture(t, st)
	op := proposeAcceptedFollowUp(t, st, "lcrop_serial_legacy", "caller-key", task, control.AgentTaskContinueInput{})
	next := task.Workflow
	next.SupervisionRevoked = true // No recorded cause in an old workflow.
	if err := st.workflowTransaction(ctx, task, next, task.Status, nil); err != nil {
		t.Fatal(err)
	}
	if preview, err := st.SerialFollowUpPreview(ctx, op); err != nil || preview != "" {
		t.Fatalf("legacy preview: %q %v", preview, err)
	}
	task, err := st.GetAgentTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	next.CorrectionEndedOnAcceptance = true
	if err := st.workflowTransaction(ctx, task, next, task.Status, nil); err != nil {
		t.Fatal(err)
	}
	task, err = st.GetAgentTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if preview, err := st.SerialFollowUpPreview(ctx, op); err != nil || preview == "" {
		t.Fatalf("known acceptance preview: %q %v", preview, err)
	}
	if err := st.StopStructuredTask(ctx, task, true); err != nil {
		t.Fatal(err)
	}
	if preview, err := st.SerialFollowUpPreview(ctx, op); err != nil || preview != "" {
		t.Fatalf("stopped preview: %q %v", preview, err)
	}
}

func TestSerialFollowUpScopeAndExpiry(t *testing.T) {
	now := time.Now()
	op := control.Operation{SessionKey: "caller", Provider: "codex", ProjectPath: "/caller"}
	task := model.AgentTask{ID: "task", WorkspacePath: "/worker", SessionID: "thread", Provider: model.SessionSourceCodex,
		Workflow: model.AgentTaskWorkflow{Enabled: true, RunID: 2, WorkerKey: "worker"}}
	task.Workflow.SerialFollowUps = &model.SerialFollowUpGrant{Remaining: 1, ExpiresAt: now.Add(time.Hour), Revision: 1, Scope: serialFollowUpScope(task, op)}
	if !matchesSerialFollowUp(task, op, now) || matchesSerialFollowUp(task, op, now.Add(time.Hour)) {
		t.Fatal("expiry not enforced")
	}
	task.Capabilities = []string{"different"}
	if matchesSerialFollowUp(task, op, now) {
		t.Fatal("accepted a changed task authority")
	}
}
