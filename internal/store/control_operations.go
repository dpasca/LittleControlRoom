package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func (s *Store) CreateControlOperation(ctx context.Context, operation control.Operation) (control.Operation, error) {
	if s == nil || s.db == nil {
		return control.Operation{}, errors.New("store unavailable")
	}
	operation.ID = strings.TrimSpace(operation.ID)
	operation.ClientRequestID = strings.TrimSpace(operation.ClientRequestID)
	operation.Source = strings.TrimSpace(operation.Source)
	operation.Provider = strings.TrimSpace(operation.Provider)
	operation.SessionKey = strings.TrimSpace(operation.SessionKey)
	operation.ProjectPath = strings.TrimSpace(operation.ProjectPath)
	operation.RequestedBy = strings.TrimSpace(operation.RequestedBy)
	if operation.ID == "" {
		return control.Operation{}, errors.New("control operation id is required")
	}
	if operation.Invocation.RequestID == "" {
		operation.Invocation.RequestID = operation.ID
	}
	if operation.Invocation.RequestID != operation.ID {
		return control.Operation{}, errors.New("control operation invocation request_id must equal operation id")
	}
	normalized, err := control.ValidateInvocation(operation.Invocation)
	if err != nil {
		return control.Operation{}, err
	}
	operation.Invocation = normalized
	operation.Capability = normalized.Capability
	if operation.Status == "" {
		operation.Status = control.OperationProposed
	}
	if operation.Status != control.OperationProposed {
		return control.Operation{}, fmt.Errorf("new control operation status must be %s", control.OperationProposed)
	}
	if operation.Source == "" {
		operation.Source = "unknown"
	}
	if operation.RequestedBy == "" {
		operation.RequestedBy = operation.Provider
	}
	if operation.ClientRequestID != "" {
		existing, found, err := s.FindControlOperationByClientRequest(ctx, operation.Source, operation.SessionKey, operation.ClientRequestID)
		if err != nil {
			return control.Operation{}, err
		}
		if found {
			if !sameControlOperationRequest(existing, operation) {
				return control.Operation{}, errors.New("client request id is already bound to a different control operation")
			}
			if existing.Status == control.OperationFailed && existing.Capability == control.CapabilityTodoCreateWorktreeAndStartEngineer {
				return s.RetryFailedTodoLaunchOperation(ctx, existing.ID, false)
			}
			return existing, nil
		}
	}
	now := time.Now()
	if operation.CreatedAt.IsZero() {
		operation.CreatedAt = now
	}
	operation.UpdatedAt = now
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.Operation{}, err
	}
	defer tx.Rollback()
	if operation.ResumeOnSuccess && operation.SessionKey != "" {
		var waiting bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS(
			SELECT 1 FROM control_continuations c JOIN control_operations o ON o.id=c.operation_id
			WHERE o.source=? AND o.session_key=? AND c.state IN ('pending','armed','dispatching')
			AND o.status NOT IN ('failed','canceled') AND (?='' OR o.client_request_id<>?))`,
			operation.Source, operation.SessionKey, operation.ClientRequestID, operation.ClientRequestID).Scan(&waiting)
		if err != nil {
			return control.Operation{}, err
		}
		if waiting {
			return control.Operation{}, errors.New("this calling session already has a pending continuation; end the turn and wait for its operation instead of queuing another")
		}
	}
	if _, err := tx.ExecContext(ctx, `
        INSERT INTO control_operations(
			id, client_request_id, source, provider, session_key, project_path,
			capability, args_json, status, requested_by, confirmed, confirmation_by,
			result_json, error, created_at, updated_at, started_at, completed_at
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, operation.ID, operation.ClientRequestID, operation.Source, operation.Provider, operation.SessionKey,
		operation.ProjectPath, string(operation.Capability), string(operation.Invocation.Args), string(operation.Status),
		operation.RequestedBy, boolToInt(operation.Confirmed), operation.ConfirmationBy, string(operation.Result),
		operation.Error, operation.CreatedAt.Unix(), operation.UpdatedAt.Unix(),
		nullableTimeUnixValue(operation.StartedAt), nullableTimeUnixValue(operation.CompletedAt)); err != nil {
		_ = tx.Rollback()
		if operation.ClientRequestID != "" {
			existing, found, lookupErr := s.FindControlOperationByClientRequest(ctx, operation.Source, operation.SessionKey, operation.ClientRequestID)
			if lookupErr == nil && found {
				if !sameControlOperationRequest(existing, operation) {
					return control.Operation{}, errors.New("client request id is already bound to a different control operation")
				}
				if existing.Status == control.OperationFailed && existing.Capability == control.CapabilityTodoCreateWorktreeAndStartEngineer {
					return s.RetryFailedTodoLaunchOperation(ctx, existing.ID, false)
				}
				return existing, nil
			}
		}
		return control.Operation{}, fmt.Errorf("create control operation: %w", err)
	}
	if operation.ResumeOnSuccess {
		if _, err := tx.ExecContext(ctx, `INSERT INTO control_continuations(operation_id,requested_at) VALUES(?,?)`, operation.ID, time.Now().UnixNano()); err != nil {
			return control.Operation{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return control.Operation{}, err
	}
	return s.GetControlOperation(ctx, operation.ID)
}

func sameControlOperationRequest(existing, proposed control.Operation) bool {
	if existing.Capability != proposed.Capability || existing.ResumeOnSuccess != proposed.ResumeOnSuccess {
		return false
	}
	return bytes.Equal(
		controlOperationComparableArgs(existing.Invocation.Args),
		controlOperationComparableArgs(proposed.Invocation.Args),
	)
}

func controlOperationComparableArgs(args json.RawMessage) []byte {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(args, &payload); err != nil {
		return nil
	}
	delete(payload, "request_id")
	normalized, err := json.Marshal(payload)
	if err != nil {
		return nil
	}
	return normalized
}

func (s *Store) GetControlOperation(ctx context.Context, id string) (control.Operation, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return control.Operation{}, errors.New("control operation id is required")
	}
	return scanControlOperation(s.db.QueryRowContext(ctx, controlOperationSelect+` WHERE id = ?`, id))
}

// ListSessionControlOperations uses host-observed bindings, never the newest
// conversation in a project. Resumed channels can belong to the same session.
func (s *Store) ListSessionControlOperations(ctx context.Context, projectPath string, source model.SessionSource, sessionID string, limit int) ([]control.Operation, error) {
	if limit <= 0 || limit > 50 {
		limit = 16
	}
	rows, err := s.db.QueryContext(ctx, controlOperationSelect+`
		WHERE project_path = ? AND provider = ? AND session_key IN (
			SELECT control_session_key FROM engineer_session_bindings
			WHERE project_path = ? AND provider = ? AND provider_session_id = ?
		)
		ORDER BY updated_at DESC, id DESC LIMIT ?`, projectPath, string(source), projectPath, string(source), sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var operations []control.Operation
	for rows.Next() {
		operation, err := scanControlOperation(rows)
		if err != nil {
			return nil, err
		}
		operations = append(operations, operation)
	}
	return operations, rows.Err()
}

func (s *Store) FindControlOperationByClientRequest(ctx context.Context, source, sessionKey, clientRequestID string) (control.Operation, bool, error) {
	source = strings.TrimSpace(source)
	sessionKey = strings.TrimSpace(sessionKey)
	clientRequestID = strings.TrimSpace(clientRequestID)
	if source == "" || clientRequestID == "" {
		return control.Operation{}, false, nil
	}
	operation, err := scanControlOperation(s.db.QueryRowContext(ctx, controlOperationSelect+`
		WHERE source = ? AND session_key = ? AND client_request_id = ?
	`, source, sessionKey, clientRequestID))
	if errors.Is(err, sql.ErrNoRows) {
		return control.Operation{}, false, nil
	}
	if err != nil {
		return control.Operation{}, false, err
	}
	return operation, true, nil
}

func (s *Store) ClaimNextControlOperation(ctx context.Context) (control.Operation, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.Operation{}, false, err
	}
	defer tx.Rollback()
	// Read the queue off the UI thread. Trusted messages must be able to pass
	// an unrelated pending manual confirmation.
	rows, err := tx.QueryContext(ctx, controlOperationSelect+` WHERE status = ? ORDER BY created_at, id`, string(control.OperationProposed))
	if err != nil {
		return control.Operation{}, false, err
	}
	var candidates []control.Operation
	for rows.Next() {
		op, scanErr := scanControlOperation(rows)
		if scanErr != nil {
			rows.Close()
			return control.Operation{}, false, scanErr
		}
		candidates = append(candidates, op)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return control.Operation{}, false, err
	}
	var waiting bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM control_operations WHERE status = ?)`, string(control.OperationWaitingForConfirmation)).Scan(&waiting); err != nil {
		return control.Operation{}, false, err
	}
	var id string
	for _, candidate := range candidates {
		allowed, checkErr := collaborationAllowed(ctx, tx, candidate)
		if checkErr != nil {
			return control.Operation{}, false, checkErr
		}
		if !allowed {
			permissionID, permissionErr := scopedPermissionID(ctx, tx, candidate)
			if permissionErr != nil {
				return control.Operation{}, false, permissionErr
			}
			allowed = permissionID != 0
		}
		if !allowed && waiting && candidate.Capability == control.CapabilityAgentTaskContinue {
			_, allowed, checkErr = loadAcceptedFollowUpBinding(ctx, tx, candidate.ID)
			if checkErr != nil {
				return control.Operation{}, false, checkErr
			}
		}
		if !allowed && waiting && candidate.Capability == control.CapabilityAgentTaskContinue {
			allowed, checkErr = s.SupervisionAllowsOperation(ctx, candidate)
			if checkErr != nil {
				return control.Operation{}, false, checkErr
			}
		}
		if !allowed && waiting && candidate.Capability == control.CapabilityAgentTaskContinue {
			allowed, checkErr = s.SerialFollowUpAvailable(ctx, candidate)
			if checkErr != nil {
				return control.Operation{}, false, checkErr
			}
		}
		if allowed || !waiting {
			id = candidate.ID
			break
		}
	}
	if id == "" {
		return control.Operation{}, false, nil
	}

	now := time.Now()
	result, err := tx.ExecContext(ctx, `
		UPDATE control_operations
		SET status = ?, updated_at = ?
		WHERE id = ? AND status = ?
	`, string(control.OperationWaitingForConfirmation), now.Unix(), id, string(control.OperationProposed))
	if err != nil {
		return control.Operation{}, false, fmt.Errorf("claim control operation: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return control.Operation{}, false, err
	}
	if changed != 1 {
		return control.Operation{}, false, nil
	}
	if err := tx.Commit(); err != nil {
		return control.Operation{}, false, err
	}
	operation, err := s.GetControlOperation(ctx, id)
	if err != nil {
		return control.Operation{}, false, err
	}
	return operation, true, nil
}

func (s *Store) RequeueWaitingControlOperations(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("store unavailable")
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE control_operations
		SET status = ?, confirmed = 0, confirmation_by = '', updated_at = ?
		WHERE status = ?
	`, string(control.OperationProposed), time.Now().Unix(), string(control.OperationWaitingForConfirmation))
	if err != nil {
		return fmt.Errorf("requeue waiting control operations: %w", err)
	}
	return nil
}

func (s *Store) UpdateControlOperationStatus(ctx context.Context, id string, status control.OperationStatus, result json.RawMessage, operationErr error) (control.Operation, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return control.Operation{}, errors.New("control operation id is required")
	}
	switch status {
	case control.OperationProposed, control.OperationWaitingForConfirmation, control.OperationRunning,
		control.OperationCompleted, control.OperationFailed, control.OperationCanceled:
	default:
		return control.Operation{}, fmt.Errorf("unsupported control operation status: %s", status)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.Operation{}, err
	}
	defer tx.Rollback()
	current, err := scanControlOperation(tx.QueryRowContext(ctx, controlOperationSelect+` WHERE id = ?`, id))
	if err != nil {
		return control.Operation{}, err
	}
	if current.Status.Terminal() {
		return current, nil
	}
	now := time.Now()
	confirmed := current.Confirmed
	confirmationBy := current.ConfirmationBy
	startedAt := current.StartedAt
	completedAt := current.CompletedAt
	if status == control.OperationRunning {
		confirmed = true
		if confirmationBy == "" {
			confirmationBy = "operator"
		}
		if startedAt.IsZero() {
			startedAt = now
		}
	}
	if status.Terminal() {
		completedAt = now
	}
	errText := ""
	if operationErr != nil {
		errText = strings.TrimSpace(operationErr.Error())
	}
	if result == nil {
		result = current.Result
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE control_operations
		SET status = ?, confirmed = ?, confirmation_by = ?, result_json = ?, error = ?,
			updated_at = ?, started_at = ?, completed_at = ?
		WHERE id = ?
	`, string(status), boolToInt(confirmed), confirmationBy, string(result), errText, now.Unix(),
		nullableTimeUnixValue(startedAt), nullableTimeUnixValue(completedAt), id); err != nil {
		return control.Operation{}, fmt.Errorf("update control operation: %w", err)
	}
	if status == control.OperationFailed && current.Capability == control.CapabilityEngineerSendPrompt {
		var input control.EngineerSendPromptInput
		// Even a malformed legacy request must retain its failure and notify
		// the caller; decoding its optional destination is not a prerequisite.
		_ = json.Unmarshal(current.Invocation.Args, &input)
		message := control.EngineerMessage{ID: id, OperationID: id, ProjectPath: input.ProjectPath, Provider: input.Provider, TargetSessionID: input.TargetSessionID}
		if err := recordEngineerMessageNotice(ctx, tx, message, "failed", "Engineer message request failed before delivery: "+errText, now); err != nil {
			return control.Operation{}, err
		}
	}
	if status == control.OperationFailed {
		if err := recordControlFailureNotice(ctx, tx, current, errText, now); err != nil {
			return control.Operation{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return control.Operation{}, err
	}
	return s.GetControlOperation(ctx, id)
}

const controlOperationSelect = `
	SELECT id, client_request_id, source, provider, session_key, project_path,
		capability, args_json, status, requested_by, confirmed, confirmation_by,
		result_json, error, created_at, updated_at, started_at, completed_at,
        COALESCE((SELECT state FROM control_continuations WHERE operation_id=control_operations.id),''),
        COALESCE((SELECT reason FROM control_continuations WHERE operation_id=control_operations.id),'')
    FROM control_operations
`

// These confirmed sends died between recording confirmation and persisting
// their mailbox entry. Delivery cannot have started without that entry.
func (s *Store) ListUnqueuedEngineerOperations(ctx context.Context) ([]control.Operation, error) {
	rows, err := s.db.QueryContext(ctx, controlOperationSelect+` WHERE status = ? AND confirmed = 1 AND capability = ?
		AND NOT EXISTS (SELECT 1 FROM engineer_messages m WHERE m.operation_id = control_operations.id)
		ORDER BY created_at, id`, string(control.OperationRunning), string(control.CapabilityEngineerSendPrompt))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var operations []control.Operation
	for rows.Next() {
		op, err := scanControlOperation(rows)
		if err != nil {
			return nil, err
		}
		operations = append(operations, op)
	}
	return operations, rows.Err()
}

type controlOperationScanner interface {
	Scan(dest ...any) error
}

func scanControlOperation(scanner controlOperationScanner) (control.Operation, error) {
	var (
		operation                   control.Operation
		capability, status, argsRaw string
		resultRaw                   string
		confirmed                   int
		createdAt, updatedAt        int64
		startedAt, completedAt      sql.NullInt64
	)
	if err := scanner.Scan(
		&operation.ID,
		&operation.ClientRequestID,
		&operation.Source,
		&operation.Provider,
		&operation.SessionKey,
		&operation.ProjectPath,
		&capability,
		&argsRaw,
		&status,
		&operation.RequestedBy,
		&confirmed,
		&operation.ConfirmationBy,
		&resultRaw,
		&operation.Error,
		&createdAt,
		&updatedAt,
		&startedAt,
		&completedAt,
		&operation.ContinuationState,
		&operation.ContinuationReason,
	); err != nil {
		return control.Operation{}, err
	}
	operation.ResumeOnSuccess = operation.ContinuationState != ""
	operation.Capability = control.CapabilityName(capability)
	operation.Status = control.OperationStatus(status)
	operation.Confirmed = confirmed != 0
	operation.Invocation = control.Invocation{
		RequestID:  operation.ID,
		Capability: operation.Capability,
		Args:       json.RawMessage(argsRaw),
	}
	operation.Result = json.RawMessage(resultRaw)
	operation.CreatedAt = time.Unix(createdAt, 0)
	operation.UpdatedAt = time.Unix(updatedAt, 0)
	if startedAt.Valid {
		operation.StartedAt = time.Unix(startedAt.Int64, 0)
	}
	if completedAt.Valid {
		operation.CompletedAt = time.Unix(completedAt.Int64, 0)
	}
	return operation, nil
}

// WorkerCleanupHasPendingActivity checks typed task and checkout bindings.
// No operation or conversation bodies are needed for the cleanup review.
func (s *Store) WorkerCleanupHasPendingActivity(ctx context.Context, task model.AgentTask) (bool, error) {
	var pending bool
	err := s.db.QueryRowContext(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM control_operations
			WHERE status IN ('proposed', 'waiting_for_confirmation', 'running')
			AND (project_path = ?1 OR json_extract(args_json, '$.project_path') = ?1
				OR json_extract(args_json, '$.worktree_path') = ?1
				OR json_extract(args_json, '$.parent_path') = ?1
				OR json_extract(args_json, '$.destination_path') = ?1
				OR json_extract(args_json, '$.task_id') = ?2)
		) OR EXISTS (
			SELECT 1 FROM engineer_messages
			WHERE state IN ('queued','delivering') AND (project_path = ?1 OR agent_task_id = ?2)
		) OR EXISTS (
			SELECT 1 FROM human_blocks WHERE resolved = 0
			AND (project = ?1 OR (?3 <> '' AND session = ?3 AND provider = ?4))
		)`, task.WorkspacePath, task.ID, task.SessionID, task.Provider).Scan(&pending)
	return pending, err
}

// DeskConfirmations includes proposals waiting behind the current dialog.
// Never read prompts, arguments or approval tokens into the desk feed.
type DeskConfirmation struct {
	ID, Project string
	Capability  control.CapabilityName
	Status      control.OperationStatus
	Since       time.Time
}

func (s *Store) DeskConfirmations(ctx context.Context) ([]DeskConfirmation, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,project_path,capability,status,created_at FROM control_operations
	 WHERE status IN (?,?) AND confirmed=0 ORDER BY created_at,id`, control.OperationProposed, control.OperationWaitingForConfirmation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeskConfirmation
	for rows.Next() {
		var c DeskConfirmation
		var since int64
		if err := rows.Scan(&c.ID, &c.Project, &c.Capability, &c.Status, &since); err != nil {
			return nil, err
		}
		c.Since = unixTime(since)
		out = append(out, c)
	}
	return out, rows.Err()
}
