package store

import (
	"context"
	"fmt"
	"testing"

	"lcroom/internal/model"
)

func addRelatedDispatch(t *testing.T, st *Store, id int, caller, worker EngineerSessionRef, todo string, at int64) {
	t.Helper()
	ctx := context.Background()
	operation := fmt.Sprintf("lcrop_%d", id)
	if _, err := st.CreateEngineerDispatch(ctx, model.EngineerDispatch{
		OriginOperationID: operation, TodoText: todo,
		WorkerProjectPath: worker.ProjectPath, WorkerProvider: worker.Provider, WorkerSessionID: worker.SessionID,
		CallerProjectPath: caller.ProjectPath, CallerProvider: caller.Provider, CallerSessionID: caller.SessionID,
		CallerSessionKey: "key-" + caller.SessionID + operation,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE engineer_dispatches SET updated_at = ? WHERE origin_operation_id = ?`, at, operation); err != nil {
		t.Fatal(err)
	}
}

func relatedChatIDs(t *testing.T, st *Store, ref EngineerSessionRef) []string {
	t.Helper()
	chats, err := st.ListRelatedChats(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, chat := range chats {
		ids = append(ids, string(chat.Role)+":"+chat.SessionID)
	}
	return ids
}

func TestListRelatedChatsCoversBothDirectionsNewestFirst(t *testing.T) {
	st := openSuccessionStore(t)
	organizer := EngineerSessionRef{"/repos/pa", model.SessionSourceCodex, "organizer"}
	otherOrganizer := EngineerSessionRef{"/repos/pa", model.SessionSourceCodex, "other-organizer"}
	director := EngineerSessionRef{"/repos/game", model.SessionSourceClaudeCode, "director"}
	engineer := EngineerSessionRef{"/repos/tool", model.SessionSourceCodex, "engineer"}
	addRelatedDispatch(t, st, 1, organizer, director, "Run the store", 100)
	addRelatedDispatch(t, st, 2, organizer, engineer, "", 200)
	addRelatedDispatch(t, st, 3, organizer, director, "", 300)
	addRelatedDispatch(t, st, 4, otherOrganizer, engineer, "", 400)
	// A delivery notice can lack the recipient's identity; it is not a chat.
	addRelatedDispatch(t, st, 5, organizer, EngineerSessionRef{"/repos/unknown", model.SessionSourceCodex, ""}, "", 500)

	if got := fmt.Sprint(relatedChatIDs(t, st, organizer)); got != "[worker:director worker:engineer]" {
		t.Fatalf("organizer chats = %s", got)
	}
	if got := fmt.Sprint(relatedChatIDs(t, st, director)); got != "[caller:organizer]" {
		t.Fatalf("director chats = %s", got)
	}
	if got := fmt.Sprint(relatedChatIDs(t, st, engineer)); got != "[caller:other-organizer caller:organizer]" {
		t.Fatalf("engineer chats = %s", got)
	}
	chats, _ := st.ListRelatedChats(context.Background(), organizer)
	if chats[0].TodoText != "Run the store" || chats[0].LastContactAt.Unix() != 300 || chats[0].Provider != model.SessionSourceClaudeCode {
		t.Fatalf("merged director chat = %+v", chats[0])
	}
	if got := relatedChatIDs(t, st, EngineerSessionRef{"/repos/pa", model.SessionSourceCodex, "unrelated"}); len(got) != 0 {
		t.Fatalf("a session in the same folder inherited chats: %v", got)
	}
}

func TestListRelatedChatsFollowsHandoffs(t *testing.T) {
	st := openSuccessionStore(t)
	ctx := context.Background()
	organizer := EngineerSessionRef{"/repos/pa", model.SessionSourceCodex, "organizer"}
	director := EngineerSessionRef{"/repos/game", model.SessionSourceClaudeCode, "director"}
	addRelatedDispatch(t, st, 1, organizer, director, "", 100)
	// The exchange is finished, so the handoff does not rewrite its record.
	if _, err := st.db.ExecContext(ctx, `UPDATE engineer_dispatches SET reply_state = 'sent'`); err != nil {
		t.Fatal(err)
	}
	for _, ref := range []EngineerSessionRef{organizer, director} {
		if _, err := st.RecordEngineerSessionSuccession(ctx, EngineerSessionSuccession{
			ProjectPath: ref.ProjectPath, Provider: ref.Provider, SessionID: ref.SessionID,
			SuccessorProvider: model.SessionSourceCodex, SuccessorSessionKey: "next", SuccessorSessionID: ref.SessionID + "-2",
		}); err != nil {
			t.Fatal(err)
		}
	}
	if got := fmt.Sprint(relatedChatIDs(t, st, EngineerSessionRef{"/repos/pa", model.SessionSourceCodex, "organizer-2"})); got != "[worker:director-2]" {
		t.Fatalf("successor chats = %s", got)
	}
	chats, err := st.ListRelatedChats(ctx, EngineerSessionRef{"/repos/pa", model.SessionSourceCodex, "organizer-2"})
	if err != nil || fmt.Sprint(chats[0].EarlierSessionIDs) != "[director]" {
		t.Fatalf("replaced session is not traceable: %+v err=%v", chats, err)
	}
	if got := fmt.Sprint(relatedChatIDs(t, st, EngineerSessionRef{"/repos/game", model.SessionSourceCodex, "director-2"})); got != "[caller:organizer-2]" {
		t.Fatalf("director successor chats = %s", got)
	}
}

func TestListRelatedChatsIncludesDelegatedTasks(t *testing.T) {
	st := openSuccessionStore(t)
	ctx := context.Background()
	organizer := EngineerSessionRef{"/repos/pa", model.SessionSourceCodex, "organizer"}
	task, err := st.CreateAgentTask(ctx, model.CreateAgentTaskInput{Title: "Check the keys", Provider: model.SessionSourceCodex, SessionID: "task-session", WorkspacePath: "/tasks/one"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE agent_tasks SET origin_project_path = ?, origin_provider = 'codex', origin_session_id = ? WHERE id = ?`,
		organizer.ProjectPath, organizer.SessionID, task.ID); err != nil {
		t.Fatal(err)
	}
	chats, err := st.ListRelatedChats(ctx, organizer)
	if err != nil || len(chats) != 1 || chats[0].AgentTaskTitle != "Check the keys" || chats[0].AgentTaskID != task.ID || chats[0].ProjectPath != "/tasks/one" {
		t.Fatalf("task chats = %+v err=%v", chats, err)
	}
	if got := fmt.Sprint(relatedChatIDs(t, st, EngineerSessionRef{"/tasks/one", model.SessionSourceCodex, "task-session"})); got != "[caller:organizer]" {
		t.Fatalf("task caller = %s", got)
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE agent_tasks SET status = 'archived'`); err != nil {
		t.Fatal(err)
	}
	if got := relatedChatIDs(t, st, organizer); len(got) != 0 {
		t.Fatalf("archived task still listed: %v", got)
	}
}
