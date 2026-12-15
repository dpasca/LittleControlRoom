package store

import (
	"path/filepath"
	"testing"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func TestWorkerTranscriptActivityPersistsExactRoutineDelivery(t *testing.T) {
	for _, tc := range []struct {
		name, outcome    string
		questions, risks []string
		folds            bool
	}{
		{name: "routine", outcome: "ready_for_review", folds: true},
		{name: "question", outcome: "ready_for_review", questions: []string{"Owner decision needed"}},
		{name: "risk", outcome: "ready_for_review", risks: []string{"Escalate to operator"}},
		{name: "blocked", outcome: "blocked"},
		{name: "failed", outcome: "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			db := filepath.Join(t.TempDir(), "state.sqlite")
			st, err := Open(db)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			task, err := st.CreateAgentTask(ctx, model.CreateAgentTaskInput{
				Title: "Verification worker", Provider: model.SessionSourceCodex, WorkspacePath: "/worker",
				OriginProjectPath: "/caller", OriginProvider: model.SessionSourceCodex, OriginSessionID: "thread",
				Workflow: model.AgentTaskWorkflow{Enabled: true, Phase: "queued"},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := st.BeginStructuredTaskRun(ctx, task, "worker", false); err != nil {
				t.Fatal(err)
			}
			task, err = st.SubmitAgentTaskResult(ctx, model.AgentTaskActor{
				ProjectPath: "/worker", Provider: model.SessionSourceCodex, SessionKey: "worker",
			}, control.AgentTaskSubmitResultInput{TaskID: task.ID, RunID: 1, AgentTaskResultPayload: model.AgentTaskResultPayload{
				Outcome: tc.outcome, Summary: "Full model-facing callback", Questions: tc.questions, Risks: tc.risks,
			}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := st.FinalizeStructuredTask(ctx, task); err != nil {
				t.Fatal(err)
			}
			msg, err := st.CreateEngineerMessage(ctx, control.EngineerMessage{
				AgentTaskID: task.ID, AgentTaskRevision: 1, ProjectPath: "/caller", Provider: control.ProviderCodex,
				TargetSessionID: "thread", SessionMode: control.SessionModeResumeOrNew, Prompt: "Full callback and review instructions",
			})
			if err != nil {
				t.Fatal(err)
			}
			msg, claimed, err := st.ClaimEngineerMessage(ctx, msg.ID, "thread")
			if err != nil || !claimed {
				t.Fatalf("claim: %v, %v", claimed, err)
			}
			if activity, err := st.RecordWorkerTranscriptActivity(ctx, msg, "wrong-thread", "input"); err != nil || activity.Label() != "" {
				t.Fatalf("wrong target received activity: %+v, %v", activity, err)
			}
			activity, err := st.RecordWorkerTranscriptActivity(ctx, msg, "thread", "input")
			if err != nil || (activity.Label() != "") != tc.folds {
				t.Fatalf("classify: %+v, %v", activity, err)
			}
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			st, err = Open(db)
			if err != nil {
				t.Fatal(err)
			}
			got, err := st.WorkerTranscriptActivity(ctx, "/caller", "thread")
			if err != nil || (got["input"].Label() != "") != tc.folds || got["other-input"].Label() != "" {
				t.Fatalf("reopen activity: %+v, %v", got, err)
			}
			original, err := st.GetEngineerMessage(ctx, msg.ID)
			if err != nil || original.Prompt != "Full callback and review instructions" || original.State != control.EngineerMessageDelivering {
				t.Fatalf("presentation changed mailbox history: %+v, %v", original, err)
			}
		})
	}
}
