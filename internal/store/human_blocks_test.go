package store

import (
	"lcroom/internal/control"
	"lcroom/internal/model"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHumanBlockRestartResolutionAndReissue(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	b := model.HumanBlock{Project: "/worker", Provider: "codex", SessionID: "worker-thread", Key: "browser", Request: "browser:Sign in", Message: "Sign in", Since: time.Now(), URL: "https://example.org/login"}
	if err := st.RequestHumanBlock(ctx, b); err != nil {
		t.Fatal(err)
	}
	get := func() model.HumanBlock {
		t.Helper()
		list, err := st.HumanBlocks(ctx)
		if err != nil || len(list) != 1 {
			t.Fatalf("blocks %v, %v", list, err)
		}
		return list[0]
	}
	first := get()
	st.Close()
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got := get(); !got.Since.Equal(b.Since) {
		t.Fatal(got)
	}
	if err := st.ResolveHumanBlock(ctx, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordHumanBlock(ctx, b); err != nil {
		t.Fatal(err)
	}
	if got, err := st.HumanBlocks(ctx); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if err := st.RequestHumanBlock(ctx, b); err != nil {
		t.Fatal(err)
	}
	if got := get(); got.ID == first.ID {
		t.Fatal(got)
	}
}

func TestHumanBlockDirectorChain(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	for _, pair := range [][2]string{{"worker", "director"}, {"director", "caller"}} {
		_, err = st.CreateEngineerDispatch(ctx, model.EngineerDispatch{OriginOperationID: pair[0], WorkerProjectPath: "/" + pair[0], WorkerProvider: "codex", WorkerSessionID: pair[0], CallerProjectPath: "/" + pair[1], CallerProvider: "codex", CallerSessionID: pair[1], CallerSessionKey: "key"})
		if err != nil {
			t.Fatal(err)
		}
	}
	b := model.HumanBlock{ID: 1, Project: "/worker", Provider: "codex", SessionID: "worker", Message: "Sign in", Since: time.Now(), URL: "https://example.org/login"}
	for range 2 {
		if err := st.QueueHumanBlockNotices(ctx, b); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"director", "caller"} {
		var count int
		if err := st.db.QueryRowContext(ctx, "SELECT count(*) FROM engineer_messages WHERE target_session_id=? AND instr(prompt,?)>0", id, b.Notice()).Scan(&count); err != nil || count != 1 {
			t.Fatal(id, count, err)
		}
	}
}

func TestHumanBlockOverridesTaskResult(t *testing.T) {
	st, err := Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := t.Context()
	task, err := st.CreateAgentTask(ctx, model.CreateAgentTaskInput{ID: "agt_owner", Title: "store", Provider: "codex", WorkspacePath: "/worker", Workflow: model.AgentTaskWorkflow{Enabled: true, Phase: "queued"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BeginStructuredTaskRun(ctx, task, "worker-key", false); err != nil {
		t.Fatal(err)
	}
	task, err = st.GetAgentTask(ctx, task.ID)
	if err != nil {
		t.Fatal(err)
	}
	b := model.HumanBlock{Project: "/worker", Provider: "codex", Key: "worker-key", Request: "browser:sign in", Message: "sign in", Since: time.Now()}
	if err := st.RequestHumanBlock(ctx, b); err != nil {
		t.Fatal(err)
	}
	task, err = st.FinalizeStructuredTask(ctx, task)
	if err != nil || task.ReviewState() != "needs_owner" || task.Workflow.Phase != "needs_owner" || task.Summary != b.Notice() {
		t.Fatal(task, err)
	}
	if !strings.HasPrefix(task.Summary, "BLOCKED: needs action — sign in at /worker, since ") {
		t.Fatalf("unexpected owner notice: %q", task.Summary)
	}
	result, err := st.GetAgentTaskResult(ctx, task.ID, task.Workflow.RunID)
	if err != nil || result["outcome"] != "needs_owner" || result["summary"] != b.Notice() {
		t.Fatal(result, err)
	}

	// Old summaries are opaque records. Their wording must not determine the outcome.
	const legacy = "BLOCKED: needs Davide — sign in at /worker, since 2026-01-01T00:00:00Z"
	if _, err := st.db.ExecContext(ctx, "UPDATE agent_task_owner_blocks SET summary=? WHERE task_id=? AND revision=?", legacy, task.ID, task.Workflow.RunID); err != nil {
		t.Fatal(err)
	}
	result, err = st.GetAgentTaskResult(ctx, task.ID, task.Workflow.RunID)
	if err != nil || result["outcome"] != "needs_owner" || result["summary"] != legacy {
		t.Fatal(result, err)
	}
}

func TestControlHumanBlocksDoNotReplayCompletedApprovalAfterRestart(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { st.Close() }()
	for _, id := range []string{"finished", "pending"} {
		op, err := st.CreateControlOperation(ctx, control.Operation{
			ID: id, ProjectPath: "/worker", Provider: "codex", SessionKey: "host-key",
			Invocation: control.Invocation{Capability: control.CapabilityTodoAdd, Args: []byte(`{"project_path":"/worker","text":"test"}`)},
		})
		if err != nil {
			t.Fatal(err)
		}
		claimed, found, err := st.ClaimNextControlOperation(ctx)
		if err != nil || !found || claimed.ID != id {
			t.Fatalf("initial claim: %s, %v, %v", claimed.ID, found, err)
		}
		block := model.HumanBlock{Project: op.ProjectPath, Provider: op.Provider, Key: op.SessionKey, Request: "control:" + id, Since: time.Now()}
		for range 2 {
			if err := st.RecordHumanBlock(ctx, block); err != nil {
				t.Fatal(err)
			}
		}
		if id == "finished" {
			if _, err := st.UpdateControlOperationStatus(ctx, id, control.OperationRunning, nil, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := st.UpdateControlOperationStatus(ctx, id, control.OperationCompleted, nil, nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	assertPending := func(want string) {
		t.Helper()
		blocks, err := st.HumanBlocks(ctx)
		if err != nil || len(blocks) > 1 || (want == "" && len(blocks) != 0) ||
			(want != "" && (len(blocks) != 1 || blocks[0].Request != want)) {
			t.Fatalf("attention after reopening: %v, %v, wanted %q", blocks, err, want)
		}
	}
	assertPending("control:pending")
	if err := st.RequeueWaitingControlOperations(ctx); err != nil {
		t.Fatal(err)
	}
	assertPending("")
	if err := st.ReconcileControlHumanBlocks(ctx); err != nil {
		t.Fatal(err)
	}
	claimed, found, err := st.ClaimNextControlOperation(ctx)
	if err != nil || !found || claimed.ID != "pending" {
		t.Fatalf("restart claim: %s, %v, %v", claimed.ID, found, err)
	}
	assertPending("control:pending")
	var resolved bool
	if err := st.db.QueryRowContext(ctx, "SELECT resolved FROM human_blocks WHERE request='control:finished'").Scan(&resolved); err != nil || !resolved {
		t.Fatalf("stale attention record was not retired: resolved=%v, %v", resolved, err)
	}
	finished, err := st.GetControlOperation(ctx, "finished")
	if err != nil || !finished.Confirmed || finished.Status != control.OperationCompleted {
		t.Fatalf("completed approval changed: %+v, %v", finished, err)
	}
}
