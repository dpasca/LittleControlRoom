package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"lcroom/internal/control"
)

// EnableDirectorMessages is a host-only action on an existing delegation.
// The displayed row must still belong to the same caller at confirmation.
func (s *Store) EnableDirectorMessages(ctx context.Context, delegation control.ControlPermission) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := enableDirectorMessages(ctx, tx, delegation); err != nil {
		return err
	}
	return tx.Commit()
}

func enableDirectorMessages(ctx context.Context, tx *sql.Tx, p control.ControlPermission) error {
	if p.Scope != control.PermissionScopeSessionWorkers || p.ID <= 0 || p.SessionKey == "" || p.Provider == "" || p.Origin == "" {
		return errors.New("select a saved worker delegation")
	}
	// A renewal gets a fresh ID. No pending message from the old window can
	// inherit it, and duplicate clicks cannot extend the current window.
	_, err := tx.ExecContext(ctx, `DELETE FROM control_permissions WHERE permission_scope=?
		AND target=CAST(? AS TEXT) AND expires_at<=unixepoch()`, control.PermissionScopeDirectorMessages, p.ID)
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO control_permissions
		(origin,provider,session_key,capability,target,constraints_json,permission_scope,expires_at)
		SELECT origin,provider,session_key,?,CAST(id AS TEXT),'{}',?,unixepoch()+?
		FROM control_permissions m WHERE id=? AND permission_scope=? AND origin=? AND provider=? AND session_key=?
		AND NOT EXISTS (SELECT 1 FROM engineer_session_successions ss WHERE ss.project_path=m.origin
			AND ss.provider=m.provider AND (ss.session_key=m.session_key OR ss.session_id=m.session_key))
		ON CONFLICT DO NOTHING`, control.CapabilityEngineerSendPrompt, control.PermissionScopeDirectorMessages,
		int64(control.ExactMessagePermissionDuration/time.Second), p.ID, p.Scope, p.Origin, p.Provider, p.SessionKey)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n != 1 {
		return errors.New("worker delegation changed or updates already enabled. Reopen /collab")
	}
	return err
}

// Only the transaction authorizing this new task may derive a grant. A
// continuation, an existing task or a later opt-in can never mint one.
func prepareDirectorWorker(ctx context.Context, tx *sql.Tx, op control.Operation, managementID int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO control_permissions
		(origin,provider,session_key,capability,target,constraints_json,permission_scope,expires_at)
		SELECT origin,provider,session_key,capability,?,
			json_object('title',json_extract(?, '$.title'),'director',id,'management',?),?,expires_at
		FROM control_permissions WHERE permission_scope=? AND target=CAST(? AS TEXT)
			AND origin=? AND provider=? AND session_key=? AND expires_at>unixepoch()`,
		op.ID, string(op.Invocation.Args), managementID, control.PermissionScopeWorkerRun,
		control.PermissionScopeDirectorMessages, managementID, op.ProjectPath, op.Provider, op.SessionKey)
	return err
}
