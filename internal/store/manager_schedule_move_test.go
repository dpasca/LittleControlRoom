package store

import (
	"errors"
	"testing"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func moveFixture(t *testing.T) (*Store, string, control.ManagerScheduleInput, control.ManagerScheduleMoveInput, time.Time) {
	t.Helper()
	now := time.Date(2027, 1, 1, 7, 0, 0, 0, time.UTC)
	st, db, spec, now := managerRoleFixtureAt(t, "daily_manager", now)
	spec.Timezone = "Europe/Rome"
	spec.AutoResume = true
	if err := st.CreateManagerSchedule(t.Context(), "daily", spec, now); err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(t.Context(), spec.ProjectPath, model.SessionSourceCodex, "new-key", "replacement"); err != nil {
		t.Fatal(err)
	}
	in := control.ManagerScheduleMoveInput{RequestID: "move", ID: "daily", FromSessionID: spec.SessionID, SessionID: "replacement", Provider: spec.Provider}
	return st, db, spec, in, now
}

func TestManagerScheduleMoveAfterFailureAndRestart(t *testing.T) {
	ctx := t.Context()
	st, db, spec, in, now := moveFixture(t)
	slot := now.Add(time.Hour)
	if err := st.ManagerScheduleTick(ctx, slot, nil); err != nil {
		t.Fatal(err)
	}
	message, ok, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("daily", slot))
	if err != nil || !ok {
		t.Fatal(message, err)
	}
	if _, err = st.RecordEngineerMessageState(ctx, message.ID, control.EngineerMessageFailed, "", "wrong session", errors.New("private reason")); err != nil {
		t.Fatal(err)
	}
	before, err := st.ManagerSchedule(ctx, "daily")
	if err != nil {
		t.Fatal(err)
	}
	later := now.Add(4 * time.Hour)
	review, err := st.PreviewManagerScheduleMove(ctx, in, later)
	if err != nil {
		t.Fatal(err)
	}
	in.Review = &review
	if err := st.MoveManagerSchedule(ctx, in, later); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.MoveManagerSchedule(ctx, in, later); err != nil {
		t.Fatal("receipt replay", err)
	}
	after, err := st.ManagerSchedule(ctx, "daily")
	expected := spec
	expected.SessionID = in.SessionID
	if err != nil || after.ManagerScheduleInput != expected || !before.Expires.Equal(after.Expires) || !before.Next.Equal(after.Next) || after.State != "active" {
		t.Fatal("changed approval", after, err)
	}
	old, err := st.GetEngineerMessage(ctx, message.ID)
	if err != nil || old.TargetSessionID != spec.SessionID || old.State != control.EngineerMessageFailed {
		t.Fatal("rewrote receipt", old, err)
	}
	for _, tick := range []time.Time{later, before.Next, before.Next} {
		if err := st.ManagerScheduleTick(ctx, tick, nil); err != nil {
			t.Fatal(err)
		}
	}
	alerts, err := st.ManagerScheduleAlerts(ctx)
	if err != nil || len(alerts) != 1 || alerts[0].Outcome != "failed" || !alerts[0].Slot.Equal(slot) {
		t.Fatal(alerts, err)
	}
	next, ok, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("daily", before.Next))
	if err != nil || !ok || next.TargetSessionID != in.SessionID || next.Unattended != nil || !next.ManagerAutoResume {
		t.Fatal(next, err)
	}
	claimed, ok, err := st.claimEngineerMessageAt(ctx, next.ID, in.SessionID, before.Next)
	if err != nil || !ok {
		t.Fatal(claimed, err)
	}
	if err := st.ValidateManagerOccurrence(ctx, claimed, before.Next); err != nil {
		t.Fatal(err)
	}
	if _, err = st.RecordEngineerMessageState(ctx, next.ID, control.EngineerMessageDelivered, in.SessionID, "delivered", nil); err != nil {
		t.Fatal(err)
	}
	if alerts, err = st.ManagerScheduleAlerts(ctx); err != nil || len(alerts) != 0 {
		t.Fatal(alerts, err)
	}
	if list, err := st.ListManagerSchedules(ctx, spec.ProjectPath); err != nil || len(list) != 1 || len(list[0].RecentRuns) != 2 || list[0].Failed != 1 {
		t.Fatal(list, err)
	}
}

func TestManagerScheduleMoveGuards(t *testing.T) {
	for _, change := range []string{"pause", "cancel", "queued", "delivering", "revoke", "expiry", "unknown", "wrong_provider", "wrong_source", "different_project", "private", "no_review", "stale_review", "pending_handoff", "round_trip"} {
		t.Run(change, func(t *testing.T) {
			ctx := t.Context()
			st, _, spec, in, now := moveFixture(t)
			review, err := st.PreviewManagerScheduleMove(ctx, in, now)
			if err != nil {
				t.Fatal(err)
			}
			in.Review = &review
			switch change {
			case "pause", "cancel":
				err = st.StopManagerSchedule(ctx, in.ID, change)
			case "queued", "delivering":
				now = now.Add(time.Hour)
				if err = st.ManagerScheduleTick(ctx, now, nil); err == nil && change == "delivering" {
					msg, ok, e := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation(in.ID, now))
					if e != nil || !ok {
						t.Fatal(msg, e)
					}
					if _, ok, err = st.claimEngineerMessageAt(ctx, msg.ID, in.FromSessionID, now); !ok {
						t.Fatal("not claimed", err)
					}
				}
			case "revoke":
				role, e := st.GetResponsibility(ctx, spec.Role)
				if e != nil {
					t.Fatal(e)
				}
				_, err = st.RevokeResponsibility(ctx, spec.Role, control.ExpectedFor(role), now)
			case "expiry":
				now = time.Unix(review.ExpiresAt, 0)
			case "unknown":
				in.SessionID = "missing"
			case "wrong_provider":
				in.Provider = control.ProviderClaudeCode
			case "wrong_source":
				in.FromSessionID = "wrong"
			case "different_project":
				in.SessionID = "other"
				err = st.BindEngineerSession(ctx, t.TempDir(), model.SessionSourceCodex, "other-key", "other")
			case "private":
				c, e := st.CreateProjectCategory(ctx, "Private")
				if e != nil {
					t.Fatal(e)
				}
				if _, err = st.SetProjectCategoryPrivate(ctx, "Private", true); err == nil {
					err = st.SetResourceCategory(ctx, model.CategoryResourceProject, spec.ProjectPath, c.ID)
				}
			case "no_review":
				in.Review = nil
			case "stale_review":
				review.Spec.Duty = "changed"
			case "pending_handoff":
				_, err = st.RecordEngineerSessionSuccession(ctx, EngineerSessionSuccession{ProjectPath: spec.ProjectPath, Provider: model.SessionSourceCodex, SessionID: spec.SessionID, SuccessorProvider: model.SessionSourceCodex, SuccessorSessionKey: "pending"})
			case "round_trip":
				stale := in
				stale.RequestID = "stale"
				if err := st.MoveManagerSchedule(ctx, in, now); err != nil {
					t.Fatal(err)
				}
				in.SessionID, in.FromSessionID, in.RequestID = in.FromSessionID, in.SessionID, "back"
				back, e := st.PreviewManagerScheduleMove(ctx, in, now)
				if e != nil {
					t.Fatal(e)
				}
				in.Review = &back
				err = st.MoveManagerSchedule(ctx, in, now)
				in = stale
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := st.MoveManagerSchedule(ctx, in, now); err == nil {
				t.Fatal("unsafe move accepted")
			}
			if item, err := st.ManagerSchedule(ctx, "daily"); err != nil || item.SessionID != spec.SessionID {
				t.Fatal(item, err)
			}
		})
	}
}

func TestManagerScheduleMoveAfterHandoff(t *testing.T) {
	ctx := t.Context()
	st, _, spec, in, now := moveFixture(t)
	slot := now.Add(time.Hour)
	if err := st.ManagerScheduleTick(ctx, slot, nil); err != nil {
		t.Fatal(err)
	}
	_, err := st.RecordEngineerSessionSuccession(ctx, EngineerSessionSuccession{ProjectPath: spec.ProjectPath, Provider: model.SessionSourceCodex, SessionID: spec.SessionID, SuccessorProvider: model.SessionSourceCodex, SuccessorSessionID: in.SessionID, SuccessorSessionKey: "new-key"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.ManagerScheduleTick(ctx, slot, nil); err != nil {
		t.Fatal(err)
	}
	old, ok, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("daily", slot))
	if err != nil || !ok || old.TargetSessionID != spec.SessionID || old.State != control.EngineerMessageFailed {
		t.Fatal("old occurrence forwarded", old, err)
	}
	alerts, err := st.ManagerScheduleAlerts(ctx)
	if err != nil || len(alerts) != 1 || alerts[0].Outcome != "invalidated" {
		t.Fatal(alerts, err)
	}
	if err := st.BindEngineerSession(ctx, spec.ProjectPath, model.SessionSourceCodex, "other-key", "other"); err != nil {
		t.Fatal(err)
	}
	wrong := in
	wrong.SessionID = "other"
	if _, err := st.PreviewManagerScheduleMove(ctx, wrong, slot); err == nil {
		t.Fatal("ignored recorded successor")
	}
	review, err := st.PreviewManagerScheduleMove(ctx, in, slot)
	if err != nil {
		t.Fatal(err)
	}
	in.Review = &review
	if err := st.MoveManagerSchedule(ctx, in, slot); err != nil {
		t.Fatal(err)
	}
	item, err := st.ManagerSchedule(ctx, in.ID)
	if err != nil || item.State != "active" || item.SessionID != in.SessionID || !item.Next.Equal(slot.AddDate(0, 0, 1)) {
		t.Fatal(item, err)
	}
}

func TestManagerScheduleMoveHandoffDuringReview(t *testing.T) {
	ctx := t.Context()
	st, _, spec, in, now := moveFixture(t)
	_, err := st.RecordEngineerSessionSuccession(ctx, EngineerSessionSuccession{ProjectPath: spec.ProjectPath, Provider: model.SessionSourceCodex, SessionID: spec.SessionID, SuccessorProvider: model.SessionSourceCodex, SuccessorSessionID: in.SessionID, SuccessorSessionKey: "new-key"})
	if err != nil {
		t.Fatal(err)
	}
	review, err := st.PreviewManagerScheduleMove(ctx, in, now)
	if err != nil {
		t.Fatal(err)
	}
	in.Review = &review
	if err := st.ManagerScheduleTick(ctx, now, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.MoveManagerSchedule(ctx, in, now); err != nil {
		t.Fatal(err)
	}
	if alerts, err := st.ManagerScheduleAlerts(ctx); err != nil || len(alerts) != 0 {
		t.Fatal(alerts, err)
	}
	if err := st.StopManagerSchedule(ctx, in.ID, "cancel"); err != nil {
		t.Fatal(err)
	}
	if err := st.MoveManagerSchedule(ctx, in, now); err != nil {
		t.Fatal(err)
	}
	if got, err := st.ManagerSchedule(ctx, in.ID); err != nil || got.State != "canceled" {
		t.Fatal("replayed move revived schedule", got, err)
	}
}
