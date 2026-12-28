package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
)

func TestDeskUncertainHandoff(t *testing.T) {
	for _, mode := range []string{"restart-first", "handoff-first", "late-failure", "late-receipt"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			root := t.TempDir()
			st, err := Open(filepath.Join(root, "fixture.sqlite"))
			check(err)
			defer st.Close()
			check(st.UpsertProjectState(ctx, model.ProjectState{Path: root, Name: "test", InScope: true, PresentOnDisk: true, UpdatedAt: time.Now()}))
			check(st.BindEngineerSession(ctx, root, model.SessionSourceCodex, "key", "a"))
			posted, err := st.ManageOwnerCard(ctx, root, model.SessionSourceCodex, "key", ownerboard.Request{Action: "post", Card: &ownerboard.Spec{Title: "Fixture", Detail: "fixture", Key: "key", Kind: "review"}}, false)
			check(err)
			check(st.AnswerOwnerCard(ctx, posted["id"].(string), ownerboard.Answer{Comment: "Check once"}))
			queued, err := st.ListQueuedEngineerMessages(ctx, 5)
			check(err)
			if len(queued) != 1 {
				t.Fatal(queued)
			}
			id := queued[0].ID
			claimed, ok, err := st.ClaimEngineerMessage(ctx, id, "a")
			check(err)
			if !ok {
				t.Fatal("not claimed")
			}
			check(st.ValidateExactMessageDelivery(ctx, claimed))
			if mode == "restart-first" {
				check(st.RequeueDeliveringEngineerMessages(ctx))
			}
			_, err = st.RecordEngineerSessionSuccession(ctx, EngineerSessionSuccession{ProjectPath: root, Provider: model.SessionSourceCodex, SessionID: "a", SuccessorProvider: model.SessionSourceCodex, SuccessorSessionID: "b", SuccessorSessionKey: "next"})
			check(err)
			if st.ValidateExactMessageDelivery(ctx, claimed) == nil {
				t.Fatal("predecessor allowed to submit")
			}
			if mode == "late-receipt" {
				_, err = st.RecordEngineerMessageState(ctx, id, control.EngineerMessageDelivered, "a", "accepted", nil)
				check(err)
			}
			if mode == "handoff-first" {
				check(st.RequeueDeliveringEngineerMessages(ctx))
			}
			if mode == "late-failure" {
				_, err = st.RecordEngineerMessageState(ctx, id, control.EngineerMessageFailed, "a", "offline", context.Canceled)
				check(err)
			}
			_, err = st.db.ExecContext(ctx, "UPDATE engineer_messages SET updated_at=unixepoch()-3600 WHERE id=?", id)
			check(err)
			_, err = st.RequeueStaleDeliveringTaskCallbacks(ctx, time.Now().Add(-time.Minute))
			check(err)
			ready, err := st.ListQueuedEngineerMessages(ctx, 5)
			check(err)
			if len(ready) != 1 || ready[0].TargetSessionID != "b" || !ready[0].SubmissionUncertain || ready[0].ID != id || !ready[0].ExpiresAt.IsZero() {
				t.Fatalf("unreconciled %v", ready)
			}
		})
	}
}
