package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"lcroom/internal/control"
)

func TestExactMessagePermissionSurvivesRestartAndStopsQueuedDelivery(t *testing.T) {
	ctx := t.Context()
	db := filepath.Join(t.TempDir(), "state.sqlite")
	st, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	origin, target := t.TempDir(), t.TempDir()
	propose := func(id, from, caller, to, session string) control.Operation {
		t.Helper()
		return permissionOperation(t, st, "lcrop_"+id, caller, from, to, control.CapabilityEngineerSendPrompt, map[string]any{
			"project_path": to, "provider": "codex", "session_mode": "resume_or_new", "target_session_id": session, "prompt": id,
		})
	}
	first := propose("initial", origin, "caller", target, "recipient")
	if _, found, err := st.ClaimNextControlOperation(ctx); !found || err != nil {
		t.Fatalf("claim first: %v %v", found, err)
	}
	if op, err := st.ApproveExactMessagePermission(ctx, first.ID); err != nil || op.ConfirmationBy != control.ConfirmationExactMessage {
		t.Fatalf("approve: %+v %v", op, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if st, err = Open(db); err != nil {
		t.Fatal(err)
	}
	match := propose("match", origin, "caller", target, "recipient")
	for _, op := range []control.Operation{
		propose("wrong-caller", origin, "other", target, "recipient"),
		propose("wrong-recipient", origin, "caller", target, "other"),
		propose("wrong-checkout", origin, "caller", t.TempDir(), "recipient"),
		propose("reverse-edge", target, "recipient", origin, "caller"),
	} {
		if ok, err := st.PermissionAllowsOperation(ctx, op); ok || err != nil {
			t.Fatalf("%s escaped scope: %v %v", op.ID, ok, err)
		}
	}
	if op, found, err := st.ClaimNextControlOperation(ctx); !found || err != nil || op.ID != match.ID {
		t.Fatalf("claim match: %s %v %v", op.ID, found, err)
	}
	if _, ok, err := st.ConfirmControlPermission(ctx, match.ID); !ok || err != nil {
		t.Fatalf("confirm match: %v %v", ok, err)
	}
	if _, ok, err := st.ConfirmControlPermission(ctx, match.ID); ok || err != nil {
		t.Fatalf("replay: %v %v", ok, err)
	}
	message, err := st.CreateEngineerMessage(ctx, control.EngineerMessage{OperationID: match.ID, ProjectPath: target,
		Provider: control.ProviderCodex, TargetSessionID: "recipient", SessionMode: control.SessionModeResumeOrNew, Prompt: "match"})
	if err != nil {
		t.Fatal(err)
	}
	grants, err := st.ListControlPermissions(ctx, origin)
	if err != nil || len(grants) != 1 || grants[0].Used != 2 {
		t.Fatalf("grants: %+v %v", grants, err)
	}
	if _, err := st.db.ExecContext(ctx, `UPDATE control_permissions SET expires_at=? WHERE id=?`, time.Now().Add(-time.Minute).Unix(), grants[0].ID); err != nil {
		t.Fatal(err)
	}
	if allowed, err := st.PermissionAllowsOperation(ctx, match); allowed || err != nil {
		t.Fatalf("expired grant auto-approves: %v %v", allowed, err)
	}
	if _, claimed, err := st.ClaimEngineerMessage(ctx, message.ID, "recipient"); claimed || !errors.Is(err, ErrExactMessagePermissionEnded) {
		t.Fatalf("expired queued delivery: %v %v", claimed, err)
	}
	if err := st.RevokeControlPermission(ctx, origin, grants[0].ID); err != nil {
		t.Fatal(err)
	}
	if _, claimed, err := st.ClaimEngineerMessage(ctx, message.ID, "recipient"); claimed || !errors.Is(err, ErrExactMessagePermissionEnded) {
		t.Fatalf("revoked queued delivery: %v %v", claimed, err)
	}
	failed, err := st.ExpireOverdueEngineerMessages(ctx, time.Now())
	if err != nil || len(failed) != 1 || failed[0].ID != message.ID || failed[0].State != control.EngineerMessageFailed {
		t.Fatalf("queued cancellation receipt: %+v %v", failed, err)
	}

}
