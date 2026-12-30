package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"lcroom/internal/control"
)

var ErrExactMessagePermissionEnded = errors.New("exact message permission expired, was revoked, or no longer matches the recipient")

func (s *Store) ensureControlPermissionExpiryColumn(ctx context.Context) error {
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('control_permissions') WHERE name='expires_at')`).Scan(&exists); err != nil || exists {
		return err
	}
	_, err := s.db.ExecContext(ctx, `ALTER TABLE control_permissions ADD COLUMN expires_at INTEGER NOT NULL DEFAULT 0`)
	return err
}

func exactMessagePermissionID(ctx context.Context, q collaborationQuerier, op control.Operation) (int64, error) {
	p, ok := control.ExactMessagePermissionForOperation(op)
	if !ok {
		return 0, nil
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM control_permissions
		WHERE permission_scope=? AND origin=? AND provider=? AND session_key=? AND capability=?
		  AND target=? AND constraints_json=? AND expires_at>?
		  AND NOT EXISTS (SELECT 1 FROM engineer_session_successions ss WHERE ss.project_path=control_permissions.origin
			AND ss.provider=control_permissions.provider AND (ss.session_key=control_permissions.session_key OR ss.session_id=control_permissions.session_key))`,
		p.Scope, p.Origin, p.Provider, p.SessionKey, p.Capability, p.Target, p.Constraints, time.Now().Unix()).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

// ApproveExactMessagePermission is only called by operator confirmation. Each
// approval has a new identity so a renewal cannot revive older queued sends.
func (s *Store) ApproveExactMessagePermission(ctx context.Context, operationID string) (control.Operation, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.Operation{}, err
	}
	defer tx.Rollback()
	op, err := scanControlOperation(tx.QueryRowContext(ctx, controlOperationSelect+` WHERE id=?`, operationID))
	if err != nil {
		return op, err
	}
	p, ok := control.ExactMessagePermissionForOperation(op)
	if !ok || op.Status != control.OperationWaitingForConfirmation {
		return op, errors.New("this request is no longer eligible for an exact message permission")
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM control_permissions WHERE permission_scope=?
		AND origin=? AND provider=? AND session_key=? AND capability=? AND target=? AND constraints_json=?`,
		p.Scope, p.Origin, p.Provider, p.SessionKey, p.Capability, p.Target, p.Constraints); err != nil {
		return op, err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO control_permissions
		(origin,provider,session_key,capability,target,constraints_json,permission_scope,expires_at,used)
		VALUES(?,?,?,?,?,?,?,?,1)`, p.Origin, p.Provider, p.SessionKey, p.Capability, p.Target, p.Constraints,
		p.Scope, time.Now().Add(control.ExactMessagePermissionDuration).Unix())
	if err != nil {
		return op, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return op, err
	}
	if err := confirmScopedOperation(ctx, tx, op.ID, id); err != nil {
		return op, err
	}
	if err := tx.Commit(); err != nil {
		return op, err
	}
	return s.GetControlOperation(ctx, op.ID)
}

func checkExactMessageAuthorization(ctx context.Context, q collaborationQuerier, message control.EngineerMessage) error {
	if !control.IsExternalOperationID(message.OperationID) {
		return nil
	}
	op, err := scanControlOperation(q.QueryRowContext(ctx, controlOperationSelect+` WHERE id=?`, message.OperationID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil || op.ConfirmationBy != control.ConfirmationExactMessage {
		return err
	}
	if op.Status != control.OperationRunning {
		return ErrExactMessagePermissionEnded
	}
	var id int64
	if err := q.QueryRowContext(ctx, `SELECT permission_id FROM exact_message_authorizations WHERE operation_id=?`, op.ID).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrExactMessagePermissionEnded
		}
		return err
	}
	var input control.EngineerSendPromptInput
	if json.Unmarshal(op.Invocation.Args, &input) != nil || message.Provider != input.Provider ||
		message.ProjectPath != input.ProjectPath || message.TargetSessionID != input.TargetSessionID {
		return ErrExactMessagePermissionEnded
	}
	var current int64
	if message.WorkerControlKey != "" {
		if message.SubmissionUncertain || message.AttemptCount != 1 ||
			message.EngineerModelSelection != (control.EngineerModelSelection{}) || message.Reveal || message.FollowCurrentSession ||
			message.Scheduled() || message.Unattended != nil || message.TodoID != 0 || message.SessionMode != control.SessionModeResumeOrNew {
			return ErrExactMessagePermissionEnded
		}
		current, err = workerRunMessagePermissionID(ctx, q, op)
	} else {
		current, err = exactMessagePermissionID(ctx, q, op)
	}
	if err == nil && current != id {
		return ErrExactMessagePermissionEnded
	}
	return err
}

// ValidateExactMessageDelivery rechecks time and revocation at provider admission.
func (s *Store) ValidateExactMessageDelivery(ctx context.Context, message control.EngineerMessage) error {
	if message.WorkerControlKey != "" {
		var ready bool
		// The host can attach runtime context when queueing. Compare the
		// submission with that durable payload, including any such context.
		err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM engineer_messages WHERE id=? AND operation_id=? AND prompt=?
			AND state='delivering' AND attempt_count=1 AND submission_uncertain=0 AND target_session_id=?
			AND provider=? AND project_path=? AND expires_at>=unixepoch() AND `+engineerMessageTargetNotReplaced+`)`,
			message.ID, message.OperationID, message.Prompt, message.TargetSessionID, message.Provider, message.ProjectPath).Scan(&ready)
		if err != nil {
			return err
		}
		if !ready {
			return ErrExactMessagePermissionEnded
		}
	}
	if message.OwnerAnswer() {
		var ready bool
		err := s.db.QueryRowContext(ctx, `SELECT state='delivering' AND attempt_count=? AND provider=? AND target_session_id=?
			AND `+engineerMessageTargetNotReplaced+` AND EXISTS (SELECT 1 FROM owner_cards WHERE message_id=? AND closed_at=0 AND answered_at>0)
			FROM engineer_messages WHERE id=?`, message.AttemptCount, message.Provider, message.TargetSessionID, message.ID, message.ID).Scan(&ready)
		if err == nil && !ready {
			return errors.New("owner review resolved or recipient changed")
		}
		return err
	}
	return checkExactMessageAuthorization(ctx, s.db, message)
}
