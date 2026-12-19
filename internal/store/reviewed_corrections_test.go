package store

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func TestReviewedCorrectionOneReviewCoversTwoFurtherRuns(t *testing.T) {
	ctx := t.Context()
	db := filepath.Join(t.TempDir(), "state.sqlite")
	st, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	task := supervisionTask(t, st, 0)
	if err := st.RecordAgentTaskEngineerSession(ctx, task.ID, model.SessionSourceCodex, "exact-worker"); err != nil {
		t.Fatal(err)
	}
	saved := model.AgentTaskModelSelection{Provider: model.SessionSourceCodex, Model: "saved-model", ReasoningEffort: "medium"}
	if _, err := st.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: task.ID, ModelSelection: &saved}); err != nil {
		t.Fatal(err)
	}
	repo, _ := json.Marshal(model.AgentTaskRepository{Isolated: true, Write: true, State: "released", HandoffFingerprint: "reviewed-edits"})
	if _, err := st.db.ExecContext(ctx, `UPDATE agent_tasks SET repository_json=? WHERE id=?`, string(repo), task.ID); err != nil {
		t.Fatal(err)
	}
	task, err = st.GetAgentTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	reviewedRun := func(revision int64) {
		t.Helper()
		current, err := st.GetAgentTask(ctx, task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := st.BeginStructuredTaskRun(ctx, current, "worker-key", false); err != nil {
			t.Fatal(err)
		}
		worker := model.AgentTaskActor{ProjectPath: current.WorkspacePath, Provider: current.Provider, SessionKey: "worker-key"}
		submitted, err := st.SubmitAgentTaskResult(ctx, worker, control.AgentTaskSubmitResultInput{
			TaskID: task.ID, RunID: revision, AgentTaskResultPayload: model.AgentTaskResultPayload{Outcome: "ready_for_review", Summary: "Completed the requested test."},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.FinalizeStructuredTask(ctx, submitted); err != nil {
			t.Fatal(err)
		}
		caller := model.AgentTaskActor{ProjectPath: supervisionCaller, Provider: model.SessionSourceCodex, SessionKey: "caller-key"}
		if _, err := st.ReviewAgentTaskResult(ctx, caller, control.AgentTaskReviewResultInput{
			TaskID: task.ID, Revision: revision, Decision: "changes_requested", Summary: "One more correction is needed.",
		}); err != nil {
			t.Fatal(err)
		}
	}
	reviewedRun(1)
	request := func() control.Operation {
		return continueOperation(t, st, task.ID, func(input *control.AgentTaskContinueInput) { input.Provider = control.ProviderCodex }, nil)
	}
	first := request()
	preview, err := st.ReviewedCorrectionPreview(ctx, first)
	if err != nil || preview == "" {
		t.Fatalf("preview: %q %v", preview, err)
	}
	if _, allowed, err := st.ConfirmDelegationSupervision(ctx, first.ID); allowed || err != nil {
		t.Fatalf("automatic before opt-in: %v %v", allowed, err)
	}
	if _, err := st.ApproveReviewedCorrection(ctx, first.ID, preview+" changed"); err == nil {
		t.Fatal("stale review was accepted")
	}
	op, err := st.ApproveReviewedCorrection(ctx, first.ID, preview)
	if err != nil || op.ConfirmationBy != control.ConfirmationReviewedCorrection {
		t.Fatalf("approve: %s %v", op.ConfirmationBy, err)
	}
	if err := st.ValidateReviewedCorrectionLaunch(ctx, op); err != nil {
		t.Fatal(err)
	}
	if _, accepted, err := st.ConfirmDelegationSupervision(ctx, first.ID); accepted || err != nil {
		t.Fatalf("replayed approval: %v %v", accepted, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(db); err != nil {
		t.Fatal(err)
	}
	for revision := int64(2); revision <= 3; revision++ {
		reviewedRun(revision)
		next := request()
		admitted, allowed, err := st.ConfirmDelegationSupervision(ctx, next.ID)
		if err != nil || !allowed {
			t.Fatalf("revision %d asked again: %v %v", revision, allowed, err)
		}
		if err := st.ValidateReviewedCorrectionLaunch(ctx, admitted); err != nil {
			t.Fatal(err)
		}
		if revision == 2 {
			replacement := "replacement-worker"
			if _, err := st.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: task.ID, SessionID: &replacement}); err != nil {
				t.Fatal(err)
			}
			if err := st.ValidateReviewedCorrectionLaunch(ctx, admitted); err == nil {
				t.Fatal("queued approval survived a worker replacement")
			}
			original := "exact-worker"
			if _, err := st.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: task.ID, SessionID: &original}); err != nil {
				t.Fatal(err)
			}
		}
	}
	reviewedRun(4)
	if _, allowed, err := st.ConfirmDelegationSupervision(ctx, request().ID); allowed || err != nil {
		t.Fatalf("fourth continuation escaped allowance: %v %v", allowed, err)
	}
}

func TestReviewedCorrectionRefusesWrongWorkerModelAndExpiredGrant(t *testing.T) {
	now := time.Now()
	task := model.AgentTask{WorkspacePath: "/worker", SessionID: "worker", ModelSelection: model.AgentTaskModelSelection{Model: "saved"},
		Workflow: model.AgentTaskWorkflow{Enabled: true, RunID: 2, WorkerKey: "worker-key",
			ReviewedCorrection: &model.ReviewedCorrectionGrant{CallerKey: "caller", SessionID: "worker", WorkerKey: "worker-key",
				Workspace: "/worker", Model: model.AgentTaskModelSelection{Model: "saved"}, Remaining: 2, Revision: 1, ExpiresAt: now.Add(time.Hour)}}}
	task.Workflow.ReviewedCorrection.ScopeFingerprint = reviewedCorrectionScope(task)
	op := control.Operation{SessionKey: "caller"}
	if !matchingReviewedCorrection(task, op, now) {
		t.Fatal("fixture does not match")
	}
	for name, change := range map[string]func(*model.AgentTask){
		"worker":            func(t *model.AgentTask) { t.SessionID = "another-worker" },
		"scope":             func(t *model.AgentTask) { t.Capabilities = []string{"changed"} },
		"model":             func(t *model.AgentTask) { t.ModelSelection.Model = "changed" },
		"revoked":           func(t *model.AgentTask) { t.Workflow.SupervisionRevoked = true },
		"stopped":           func(t *model.AgentTask) { t.Workflow.CallerStopped = true },
		"replayed revision": func(t *model.AgentTask) { t.Workflow.RunID-- },
	} {
		copy := task
		change(&copy)
		if matchingReviewedCorrection(copy, op, now) {
			t.Errorf("%s escaped scope", name)
		}
	}
	if matchingReviewedCorrection(task, op, now.Add(time.Hour)) || matchingReviewedCorrection(task, control.Operation{SessionKey: "different"}, now) {
		t.Fatal("expiry or caller escaped scope")
	}
}
