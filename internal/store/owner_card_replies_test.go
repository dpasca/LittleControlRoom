package store

import (
	"path/filepath"
	"testing"
	"time"

	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
)

func TestOwnerReplyUpgradeAndAtomicClose(t *testing.T) {
	ctx := t.Context()
	project := t.TempDir()
	db := filepath.Join(project, "fixture.sqlite")
	st, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: project, Name: "manager", PresentOnDisk: true, InScope: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(ctx, project, model.SessionSourceCodex, "key", "thread"); err != nil {
		t.Fatal(err)
	}
	manage := func(req ownerboard.Request) (map[string]any, error) {
		return st.ManageOwnerCard(ctx, project, model.SessionSourceCodex, "key", req, true)
	}
	answered := func(key string, note bool) string {
		t.Helper()
		spec := ownerboard.Spec{Key: key, Kind: "decision", Title: "Next steps", Detail: "Example", Questions: []ownerboard.Question{{Text: "Ready?", Options: []string{"Yes", "No"}}}}
		result, err := manage(ownerboard.Request{Action: "post", Card: &spec})
		if err != nil {
			t.Fatal(err)
		}
		id := result["id"].(string)
		answer := ownerboard.Answer{Choices: []string{"No"}}
		if note {
			if err := st.CommentOwnerCard(ctx, id, "Which version", 1); err != nil {
				t.Fatal(err)
			}
			answer.NotesSeen = 1
		}
		if err := st.AnswerOwnerCard(ctx, id, answer); err != nil {
			t.Fatal(err)
		}
		return id
	}
	old := ownerboard.Request{Action: "close", ID: answered("old", true), Outcome: "Version one"}
	if _, err := manage(old); err != nil {
		t.Fatal(err)
	}
	// Reproduce a database written before reply markers existed.
	if _, err := st.db.ExecContext(ctx, "DROP TABLE owner_card_replies"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(db)
	if err != nil {
		t.Fatal(err)
	}
	if cards, err := st.DeskOwnerCards(ctx, []string{project}); err != nil || len(cards) != 0 {
		t.Fatal(cards, err)
	}
	old.Reply = true
	if _, err := manage(old); err != nil {
		t.Fatal(err)
	}
	if _, err := manage(ownerboard.Request{Action: "close", ID: answered("choice-only", false), Outcome: "No question", Reply: true}); err == nil {
		t.Fatal("no user text")
	}
	req := ownerboard.Request{Action: "close", ID: answered("new", true), Outcome: "Version two", Reply: true}
	if _, err := st.db.ExecContext(ctx, `CREATE TRIGGER reject_reply BEFORE INSERT ON owner_card_replies BEGIN SELECT RAISE(ABORT,'fixture error'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := manage(req); err == nil {
		t.Fatal("expected marker failure")
	}
	if card, err := st.OwnerCard(ctx, req.ID); err != nil || card.State() != "answered" || card.Outcome != "" {
		t.Fatal(card, err)
	}
	if _, err := st.db.ExecContext(ctx, "DROP TRIGGER reject_reply"); err != nil {
		t.Fatal(err)
	}
	if _, err := manage(req); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkOwnerReplySeen(ctx, old.ID); err != nil {
		t.Fatal(err)
	}
	if cards, err := st.DeskOwnerCards(ctx, []string{project}); err != nil || len(cards) != 1 || cards[0].ID != req.ID || !cards[0].UnreadReply {
		t.Fatal(cards, err)
	}
}
