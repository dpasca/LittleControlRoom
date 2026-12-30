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
func bindWorkerRunMessages(ctx context.Context, tx *sql.Tx, task model.AgentTask, key, operationID string) error {
	w := task.Workflow
	if w.CallerStopped || w.SupervisionRevoked || w.Handoff || w.WorkerKey != "" || w.Result != nil || w.Review != nil {
		return nil
	}
	// A failed creation may have left a task without ever starting a run.
	// Only the confirmed continuation entering this transaction can prove
	// that it started run one. An unrelated later success is never evidence.
	retry := operationID != "" && operationID != task.OriginOperationID
	if retry {
		eligible, err := firstRunRetry(ctx, tx, task, operationID)
		if err != nil || !eligible {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE control_permissions SET constraints_json=json_set(constraints_json,
		'$.task',?, '$.workspace',?, '$.worker_key',?, '$.started_by',coalesce(nullif(?,''),target))
		WHERE permission_scope=? AND target=? AND json_extract(constraints_json,'$.task') IS NULL
		AND expires_at>unixepoch()
		AND (json_extract(constraints_json,'$.director') IS NOT NULL AND ?<>'' OR
			json_extract(constraints_json,'$.director') IS NULL AND NOT ?)
		AND EXISTS (SELECT 1 FROM control_operations c WHERE c.id=target AND c.confirmed=1 AND
			c.status=CASE WHEN ? THEN 'failed' ELSE 'running' END)`,
		task.ID, task.WorkspacePath, key, operationID, control.PermissionScopeWorkerRun, task.OriginOperationID,
		operationID, retry, retry)
	return err
}

func firstRunRetry(ctx context.Context, tx *sql.Tx, task model.AgentTask, id string) (bool, error) {
	if !control.IsExternalOperationID(id) || task.Workflow.RunID != 0 {
		return false, nil
	}
	op, err := scanControlOperation(tx.QueryRowContext(ctx, controlOperationSelect+" WHERE id=?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil || !op.Confirmed || op.Status != control.OperationRunning || op.Capability != control.CapabilityAgentTaskContinue ||
		op.SessionKey != task.OriginSessionKey || op.Provider != string(task.OriginProvider) ||
		op.ProjectPath != firstNonEmptyString(task.OriginWorktreePath, task.OriginProjectPath) {
		return false, err
	}
	var retry control.AgentTaskContinueInput
	if json.Unmarshal(op.Invocation.Args, &retry) != nil || retry.TaskID != task.ID || string(retry.Provider) != string(task.Provider) ||
		retry.SessionMode != control.SessionModeResumeOrNew || retry.SelectModel {
		return false, nil
	}
	launch, err := scanControlOperation(tx.QueryRowContext(ctx, controlOperationSelect+" WHERE id=?", task.OriginOperationID))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	var initial control.AgentTaskCreateInput
	if err != nil || json.Unmarshal(launch.Invocation.Args, &initial) != nil {
		return false, err
	}
	return retry.Provider == initial.Provider && (retry.Model == "" || retry.Model == initial.Model) &&
		(retry.ModelProvider == "" || retry.ModelProvider == initial.ModelProvider) &&
		(retry.ReasoningEffort == "" || retry.ReasoningEffort == initial.ReasoningEffort), nil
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
		JOIN control_operations launch ON launch.id=p.target AND launch.confirmed=1
		JOIN control_operations started ON started.id=coalesce(json_extract(p.constraints_json,'$.started_by'),p.target)
			AND started.status='completed' AND started.confirmed=1
			AND (started.id=launch.id OR (launch.status='failed' AND started.capability='agent_task.continue'))
		JOIN agent_tasks t ON t.id=json_extract(p.constraints_json,'$.task') AND t.origin_operation_id=launch.id
		JOIN engineer_session_bindings b ON b.project_path=t.workspace_path AND b.provider=t.provider
			AND b.provider_session_id=t.session_id AND b.control_session_key=json_extract(p.constraints_json,'$.worker_key')
		WHERE p.permission_scope=? AND p.origin=? AND p.provider=? AND p.session_key=? AND p.expires_at>unixepoch()
			AND (json_extract(p.constraints_json,'$.director') IS NULL OR EXISTS (
				SELECT 1 FROM control_permissions d JOIN control_permissions m ON d.target=CAST(m.id AS TEXT)
				WHERE d.id=json_extract(p.constraints_json,'$.director') AND d.permission_scope=?
					AND m.id=json_extract(p.constraints_json,'$.management') AND m.permission_scope=?
					AND d.expires_at>unixepoch() AND d.origin=p.origin AND d.provider=p.provider AND d.session_key=p.session_key
					AND m.origin=p.origin AND m.provider=p.provider AND m.session_key=p.session_key))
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
		control.PermissionScopeDirectorMessages, control.PermissionScopeSessionWorkers,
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
