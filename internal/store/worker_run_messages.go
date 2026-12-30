package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

// ApproveWorkerRunMessages approves just this creation and one-way updates
// during its first run. No launch or continuation grant is saved.
func (s *Store) ApproveWorkerRunMessages(ctx context.Context, id string) (control.Operation, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.Operation{}, err
	}
	defer tx.Rollback()
	op, err := scanControlOperation(tx.QueryRowContext(ctx, controlOperationSelect+" WHERE id=?", id))
	if err != nil {
		return op, err
	}
	if op.Status != control.OperationWaitingForConfirmation || !control.WorkerRunMessagesEligible(op) {
		return op, errors.New("this delegation is no longer eligible for active worker messages")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO control_permissions
		(origin,provider,session_key,capability,target,constraints_json,permission_scope,expires_at)
		VALUES(?,?,?,?,?,json_object('title',json_extract(?, '$.title')),?,?)`,
		op.ProjectPath, op.Provider, op.SessionKey, control.CapabilityEngineerSendPrompt, id,
		string(op.Invocation.Args), control.PermissionScopeWorkerRun, time.Now().Add(control.ExactMessagePermissionDuration).Unix())
	if err != nil {
		return op, err
	}
	if err = confirmScopedOperation(ctx, tx, id, 0); err != nil {
		return op, err
	}
	if err = tx.Commit(); err != nil {
		return op, err
	}
	return s.GetControlOperation(ctx, id)
}

// Bind once, inside the original run transaction, before the provider starts.
// The provider's thread ID is subsequently verified against this control key.
func bindWorkerRunMessages(ctx context.Context, tx *sql.Tx, task model.AgentTask, key string) error {
	_, err := tx.ExecContext(ctx, `UPDATE control_permissions SET constraints_json=json_set(constraints_json,
		'$.task',?, '$.workspace',?, '$.worker_key',?)
		WHERE permission_scope=? AND target=? AND json_extract(constraints_json,'$.task') IS NULL
		AND EXISTS (SELECT 1 FROM control_operations WHERE id=? AND status='running' AND confirmed=1)`,
		task.ID, task.WorkspacePath, key, control.PermissionScopeWorkerRun, task.OriginOperationID, task.OriginOperationID)
	return err
}

// Use the original creation, exact caller, initial task run and provider
// binding at proposal, queue claim and provider admission. No transfer on
// handoff, even when ordinary messages could follow the successor.
func workerRunMessagePermissionID(ctx context.Context, q collaborationQuerier, op control.Operation) (int64, error) {
	if _, ok := control.ExactMessagePermissionForOperation(op); !ok {
		return 0, nil
	}
	var input control.EngineerSendPromptInput
	if json.Unmarshal(op.Invocation.Args, &input) != nil || input.DestinationPath != "" || input.Unattended != nil ||
		input.TodoLabel != "" || input.TodoText != "" || input.TodoOwnerPath != "" || input.ProjectPath == "" {
		return 0, nil
	}
	var id int64
	var workflowJSON, repositoryJSON string
	err := q.QueryRowContext(ctx, `SELECT p.id,t.workflow_json,t.repository_json
		FROM control_permissions p
		JOIN control_operations launch ON launch.id=p.target AND launch.status='completed' AND launch.confirmed=1
		JOIN agent_tasks t ON t.id=json_extract(p.constraints_json,'$.task') AND t.origin_operation_id=launch.id
		JOIN engineer_session_bindings b ON b.project_path=t.workspace_path AND b.provider=t.provider
			AND b.provider_session_id=t.session_id AND b.control_session_key=json_extract(p.constraints_json,'$.worker_key')
		WHERE p.permission_scope=? AND p.origin=? AND p.provider=? AND p.session_key=? AND p.expires_at>unixepoch()
			AND t.status='active' AND (t.expires_at IS NULL OR t.expires_at>unixepoch())
			AND t.workspace_path=? AND t.workspace_path=json_extract(p.constraints_json,'$.workspace')
			AND t.provider=? AND t.provider=json_extract(launch.args_json,'$.provider') AND t.session_id=?
			AND t.origin_provider=p.provider AND t.origin_session_key=p.session_key
			AND coalesce(nullif(t.origin_worktree_path,''),t.origin_project_path)=p.origin
			AND json_extract(t.workflow_json,'$.worker_key')=b.control_session_key
			AND NOT EXISTS (SELECT 1 FROM engineer_session_successions ss WHERE
				(ss.project_path=p.origin AND ss.provider=p.provider AND (ss.session_key=p.session_key OR ss.session_id=t.origin_session_id))
				OR (ss.project_path=t.workspace_path AND ss.provider=t.provider AND ss.session_id=t.session_id))
			AND NOT EXISTS (SELECT 1 FROM human_blocks h WHERE h.project=t.workspace_path AND h.resolved=0)
			AND NOT EXISTS (SELECT 1 FROM agent_task_owner_blocks h WHERE h.task_id=t.id AND h.revision=1)`,
		control.PermissionScopeWorkerRun, op.ProjectPath, op.Provider, op.SessionKey,
		input.ProjectPath, input.Provider, input.TargetSessionID).Scan(&id, &workflowJSON, &repositoryJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	var w model.AgentTaskWorkflow
	var repo model.AgentTaskRepository
	if json.Unmarshal([]byte(workflowJSON), &w) != nil || !w.Enabled || w.RunID != 1 || w.Phase != "working" ||
		w.WorkerKey == "" || w.CallerStopped || w.SupervisionRevoked || w.Handoff || w.Result != nil || w.Review != nil ||
		json.Unmarshal([]byte(repositoryJSON), &repo) != nil || repo.Error != "" ||
		(repo.Write && (repo.State != "held" || repo.SessionKey != w.WorkerKey)) {
		return 0, nil
	}
	return id, nil
}
