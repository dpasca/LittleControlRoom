package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func (s *Store) ensureControlPermissionScopeColumn(ctx context.Context) error {
	var exists bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM pragma_table_info('control_permissions') WHERE name='permission_scope')`).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		_, err := s.db.ExecContext(ctx, `ALTER TABLE control_permissions ADD COLUMN permission_scope TEXT NOT NULL DEFAULT ''`)
		return err
	}
	return nil
}

func scopedPermissionID(ctx context.Context, q collaborationQuerier, op control.Operation) (int64, error) {
	if id, err := exactMessagePermissionID(ctx, q, op); err != nil || id != 0 {
		return id, err
	}
	if id, err := workerRunMessagePermissionID(ctx, q, op); err != nil || id != 0 {
		return id, err
	}
	if id, err := workerWorktreeCleanupPermissionID(ctx, q, op); err != nil || id != 0 {
		return id, err
	}
	if id, err := workerDelegationPermissionID(ctx, q, op); err != nil || id != 0 {
		return id, err
	}
	p, ok := control.PermissionForOperation(op)
	if !ok {
		return 0, nil
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM control_permissions
		WHERE permission_scope = '' AND origin = ? AND provider = ? AND capability = ? AND target = ? AND constraints_json = ?
		AND (session_key = '' OR session_key = ?) AND (use_limit = 0 OR used < use_limit)
		ORDER BY CASE WHEN session_key = '' THEN 1 ELSE 0 END, id LIMIT 1`,
		p.Origin, p.Provider, p.Capability, p.Target, p.Constraints, op.SessionKey).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return id, err
}

func workerDelegationPermissionID(ctx context.Context, q collaborationQuerier, op control.Operation) (int64, error) {
	p, ok := control.WorkerDelegationForOperation(op)
	if !ok {
		return 0, nil
	}
	var id int64
	err := q.QueryRowContext(ctx, `SELECT id FROM control_permissions
		WHERE permission_scope=? AND origin=? AND provider=? AND session_key=?`,
		p.Scope, p.Origin, p.Provider, p.SessionKey).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	allowed, err := workerDelegationOwnsTask(ctx, q, op)
	if !allowed || err != nil {
		return 0, err
	}
	return id, nil
}

// An organizer can manage only its own workers. A worker, sibling checkout,
// replacement caller or agent-supplied parent ID cannot inherit this authority.
func workerDelegationOwnsTask(ctx context.Context, q collaborationQuerier, op control.Operation) (bool, error) {
	var args struct {
		TaskID       string `json:"task_id"`
		ParentTaskID string `json:"parent_task_id"`
	}
	inv, err := control.ValidateInvocation(op.Invocation)
	if err != nil {
		return false, nil
	}
	if err := json.Unmarshal(inv.Args, &args); err != nil {
		return false, err
	}
	id := args.TaskID
	if inv.Capability == control.CapabilityAgentTaskCreate {
		id = args.ParentTaskID
		if id == "" {
			return true, nil
		}
	}
	var origin, provider, key, status, workflowJSON string
	err = q.QueryRowContext(ctx, `SELECT CASE WHEN origin_worktree_path != '' THEN origin_worktree_path ELSE origin_project_path END,
		origin_provider, origin_session_key, status, workflow_json FROM agent_tasks WHERE id=?`, id).
		Scan(&origin, &provider, &key, &status, &workflowJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if filepath.Clean(origin) != filepath.Clean(op.ProjectPath) || provider != op.Provider || key != op.SessionKey || status == string(model.AgentTaskStatusArchived) {
		return false, nil
	}
	if inv.Capability != control.CapabilityAgentTaskClose {
		var workflow model.AgentTaskWorkflow
		if err := json.Unmarshal([]byte(workflowJSON), &workflow); err != nil {
			return false, err
		}
		if workflow.CallerStopped || workflow.SupervisionRevoked {
			return false, nil
		}
	}
	return true, nil
}

func (s *Store) PermissionAllowsOperation(ctx context.Context, op control.Operation) (bool, error) {
	id, err := scopedPermissionID(ctx, s.db, op)
	return id != 0, err
}

// WorkerDelegationEligible checks the same persisted ownership used when saving
// a grant. Call this off the UI thread before offering worker management.
func (s *Store) WorkerDelegationEligible(ctx context.Context, op control.Operation) (bool, error) {
	if _, ok := control.WorkerDelegationForOperation(op); !ok {
		return false, nil
	}
	return workerDelegationOwnsTask(ctx, s.db, op)
}

// ApproveControlPermission is host-only; grant creation and the first use are
// atomic. A session grant is bound to the actual control channel, not model input.
func (s *Store) ApproveControlPermission(ctx context.Context, operationID string, sessionOnly bool) (control.Operation, error) {
	return s.approveControlPermission(ctx, operationID, sessionOnly, "")
}

// ApproveWorkerDelegation is host-only and always binds to the exact caller.
func (s *Store) ApproveWorkerDelegation(ctx context.Context, operationID string) (control.Operation, error) {
	return s.approveControlPermission(ctx, operationID, true, control.PermissionScopeSessionWorkers)
}

// ApproveWorkerDelegationWithMessages is the separate, explicit combined choice.
func (s *Store) ApproveWorkerDelegationWithMessages(ctx context.Context, operationID string) (control.Operation, error) {
	return s.approveControlPermission(ctx, operationID, true, control.PermissionScopeDirectorMessages)
}

// ApproveWorkerWorktreeCleanup is host-only and never grants cross-session deletion.
func (s *Store) ApproveWorkerWorktreeCleanup(ctx context.Context, operationID string) (control.Operation, error) {
	return s.approveControlPermission(ctx, operationID, true, control.PermissionScopeSessionWorkerCleanup)
}

func (s *Store) approveControlPermission(ctx context.Context, operationID string, sessionOnly bool, scope string) (control.Operation, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.Operation{}, err
	}
	defer tx.Rollback()
	op, err := scanControlOperation(tx.QueryRowContext(ctx, controlOperationSelect+` WHERE id = ?`, operationID))
	if err != nil {
		return control.Operation{}, err
	}
	if op.Status != control.OperationWaitingForConfirmation {
		return op, fmt.Errorf("this request is %s; it is no longer waiting for approval", op.Status)
	}
	p, ok := control.PermissionForOperation(op)
	withMessages := scope == control.PermissionScopeDirectorMessages
	if withMessages && !control.WorkerRunMessagesEligible(op) {
		return control.Operation{}, errors.New("this delegation is ineligible for first-run messages")
	}
	if scope == control.PermissionScopeSessionWorkers || withMessages {
		p, ok = control.WorkerDelegationForOperation(op)
		if ok {
			ok, err = workerDelegationOwnsTask(ctx, tx, op)
			if err != nil {
				return control.Operation{}, err
			}
			if !ok {
				return control.Operation{}, errors.New("worker management requires an eligible task owned by this caller session")
			}
		}
	}
	if scope == control.PermissionScopeSessionWorkerCleanup {
		p, ok = control.WorkerWorktreeCleanupForOperation(op)
		if ok {
			ok, err = workerWorktreeCleanupOwnsTarget(ctx, tx, op)
			if err != nil {
				return control.Operation{}, err
			}
		}
	}
	if !ok {
		return control.Operation{}, errors.New("this request does not support the selected permission scope")
	}
	if sessionOnly {
		p.SessionKey = op.SessionKey
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO control_permissions
		(origin,provider,session_key,capability,target,constraints_json,use_limit,permission_scope,used)
		VALUES(?,?,?,?,?,?,?,?,1)
		ON CONFLICT(origin,provider,session_key,capability,target,constraints_json)
		DO UPDATE SET use_limit=excluded.use_limit, used=1 RETURNING id`, p.Origin, p.Provider, p.SessionKey, p.Capability, p.Target, p.Constraints, p.Limit, p.Scope).Scan(&p.ID)
	if err != nil {
		return control.Operation{}, err
	}
	if withMessages {
		if err = enableDirectorMessages(ctx, tx, p); err != nil {
			return control.Operation{}, err
		}
		if err = prepareDirectorWorker(ctx, tx, op, p.ID); err != nil {
			return control.Operation{}, err
		}
	}
	if err = confirmScopedOperation(ctx, tx, op.ID, 0); err != nil {
		return control.Operation{}, err
	}
	if err = tx.Commit(); err != nil {
		return control.Operation{}, err
	}
	return s.GetControlOperation(ctx, op.ID)
}

func confirmScopedOperation(ctx context.Context, tx *sql.Tx, id string, permissionID int64) error {
	by := control.ConfirmationScopedPermission
	if permissionID != 0 {
		by = control.ConfirmationExactMessage
		if _, err := tx.ExecContext(ctx, `INSERT INTO exact_message_authorizations(operation_id,permission_id) VALUES(?,?)`, id, permissionID); err != nil {
			return err
		}
	}
	now := time.Now().Unix()
	_, err := tx.ExecContext(ctx, `UPDATE control_operations SET status='running', confirmed=1,
		confirmation_by=?, started_at=?, updated_at=? WHERE id=?`, by, now, now, id)
	return err
}

// Recheck and consume immediately before execution. Replays cannot consume a
// second use, and a revocation between queue claim and execution takes effect.
func (s *Store) ConfirmControlPermission(ctx context.Context, operationID string) (control.Operation, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.Operation{}, false, err
	}
	defer tx.Rollback()
	op, err := scanControlOperation(tx.QueryRowContext(ctx, controlOperationSelect+` WHERE id=?`, operationID))
	if err != nil || op.Status != control.OperationWaitingForConfirmation {
		return op, false, err
	}
	id, err := scopedPermissionID(ctx, tx, op)
	if err != nil || id == 0 {
		return op, false, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE control_permissions SET used=used+1 WHERE id=?`, id); err != nil {
		return op, false, err
	}
	var scope string
	if err := tx.QueryRowContext(ctx, `SELECT permission_scope FROM control_permissions WHERE id=?`, id).Scan(&scope); err != nil {
		return op, false, err
	}
	var exactID int64
	if scope == control.PermissionScopeExactMessage || scope == control.PermissionScopeWorkerRun {
		exactID = id
	}
	if scope == control.PermissionScopeSessionWorkers && control.WorkerRunMessagesEligible(op) {
		if err = prepareDirectorWorker(ctx, tx, op, id); err != nil {
			return op, false, err
		}
	}
	if err = confirmScopedOperation(ctx, tx, op.ID, exactID); err != nil {
		return op, false, err
	}
	if err = tx.Commit(); err != nil {
		return op, false, err
	}
	op, err = s.GetControlOperation(ctx, op.ID)
	return op, true, err
}

func (s *Store) ListControlPermissions(ctx context.Context, origin string) ([]control.ControlPermission, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,origin,provider,session_key,capability,target,constraints_json,use_limit,used,permission_scope,expires_at FROM control_permissions WHERE origin=? ORDER BY id`, origin)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []control.ControlPermission
	for rows.Next() {
		var p control.ControlPermission
		if err := rows.Scan(&p.ID, &p.Origin, &p.Provider, &p.SessionKey, &p.Capability, &p.Target, &p.Constraints, &p.Limit, &p.Used, &p.Scope, &p.ExpiresAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) RevokeControlPermission(ctx context.Context, origin string, id int64) error {
	// A management revoke also removes the add-on. Revoking either invalidates
	// its derived grants, including queued messages, in the same statement.
	_, err := s.db.ExecContext(ctx, `DELETE FROM control_permissions WHERE origin=? AND
		(id=? OR (permission_scope=? AND target=CAST(? AS TEXT)) OR
		(permission_scope=? AND ? IN (json_extract(constraints_json,'$.director'),json_extract(constraints_json,'$.management'))))`,
		origin, id, control.PermissionScopeDirectorMessages, id, control.PermissionScopeWorkerRun, id)
	return err
}
