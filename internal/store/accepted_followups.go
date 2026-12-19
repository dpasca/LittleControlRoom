package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

const acceptedFollowUpLimit = 4
const acceptedFollowUpLifetime = 30 * time.Minute

type AcceptedFollowUpItem struct {
	OperationID string
	TaskID      string
	Scope       string
	Prompt      string
	Fingerprint string
}

func (s *Store) acceptedFollowUpItem(ctx context.Context, op control.Operation) (AcceptedFollowUpItem, error) {
	request, ok := control.ReviewedCorrectionForOperation(op)
	if !ok {
		return AcceptedFollowUpItem{}, nil
	}
	task, err := s.GetAgentTask(ctx, request.TaskID)
	if errors.Is(err, sql.ErrNoRows) {
		return AcceptedFollowUpItem{}, nil
	}
	if err != nil {
		return AcceptedFollowUpItem{}, err
	}
	w := task.Workflow
	if !w.Enabled || !w.Handoff || w.CallerStopped || w.SerialFollowUpsBlocked || w.Phase != "completed" ||
		w.Review == nil || w.Review.Decision != "accept" || w.Review.Revision != w.RunID ||
		w.Result == nil || w.Result.Outcome != "ready_for_review" || task.Status != model.AgentTaskStatusCompleted ||
		task.Repository.State != "released" || task.Repository.Error != "" || !task.Repository.Isolated || !task.Repository.Write ||
		task.Repository.HandoffFingerprint == "" || task.SessionID == "" || w.WorkerKey == "" ||
		task.ModelSelection.Model == "" || task.ModelSelection.Provider != task.Provider ||
		request.SessionKey != task.OriginSessionKey || request.ProjectPath == task.WorkspacePath ||
		(request.RequestedProvider != control.ProviderAuto && request.RequestedProvider != control.Provider(task.Provider)) ||
		!s.taskCallerAuthorized(ctx, task, model.AgentTaskActor{
			ProjectPath: request.ProjectPath, Provider: model.SessionSource(request.Provider), SessionKey: request.SessionKey,
		}) {
		return AcceptedFollowUpItem{}, nil
	}
	_, replaced, err := s.EngineerSessionSupersededByKey(ctx, request.ProjectPath, model.SessionSource(request.Provider), request.SessionKey)
	if err != nil || replaced {
		return AcceptedFollowUpItem{}, err
	}
	block, err := s.SessionHumanBlock(ctx, task.WorkspacePath, string(task.Provider), task.SessionID, w.WorkerKey, "")
	if err != nil || block != nil {
		return AcceptedFollowUpItem{}, err
	}
	var input control.AgentTaskContinueInput
	if err := json.Unmarshal(op.Invocation.Args, &input); err != nil {
		return AcceptedFollowUpItem{}, err
	}
	// The operator authorizes a concrete typed request and this exact reviewed
	// boundary. Prompts are displayed verbatim and never classified for scope.
	data, err := json.Marshal([]any{op.ID, op.ProjectPath, op.Provider, op.SessionKey, op.ResumeOnSuccess, input,
		task.WorkspacePath, task.Provider, task.SessionID, task.ModelSelection, task.Repository, w, reviewedCorrectionScope(task)})
	if err != nil {
		return AcceptedFollowUpItem{}, err
	}
	return AcceptedFollowUpItem{OperationID: op.ID, TaskID: task.ID, Prompt: input.Prompt, Fingerprint: fmt.Sprintf("%x", sha256.Sum256(data)),
		Scope: fmt.Sprintf("Task %s revision %d · %s session %s · %s %s %s · %s",
			task.ID, w.RunID, task.Provider, task.SessionID, task.ModelSelection.ModelProvider, task.ModelSelection.Model,
			task.ModelSelection.ReasoningEffort, task.WorkspacePath)}, nil
}

// AcceptedFollowUpPreview selects only pending, distinct tasks of this one
// caller. The current request must itself qualify and appear first.
func (s *Store) AcceptedFollowUpPreview(ctx context.Context, first control.Operation) ([]AcceptedFollowUpItem, error) {
	if first.Status != control.OperationWaitingForConfirmation {
		return nil, nil
	}
	item, err := s.acceptedFollowUpItem(ctx, first)
	if err != nil || item.TaskID == "" {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, controlOperationSelect+` WHERE project_path=? AND provider=? AND session_key=?
		AND status='proposed' AND capability=? AND NOT EXISTS (
			SELECT 1 FROM accepted_followup_items a WHERE a.operation_id=control_operations.id)
		ORDER BY created_at,id LIMIT 32`, first.ProjectPath, first.Provider, first.SessionKey, control.CapabilityAgentTaskContinue)
	if err != nil {
		return nil, err
	}
	var proposed []control.Operation
	for rows.Next() {
		op, err := scanControlOperation(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		proposed = append(proposed, op)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	list := []AcceptedFollowUpItem{item}
	seen := map[string]bool{item.TaskID: true}
	for _, op := range proposed {
		// A request that already has a reusable permission saves no confirmation.
		id, err := scopedPermissionID(ctx, s.db, op)
		if err != nil {
			return nil, err
		}
		if id != 0 {
			continue
		}
		item, err := s.acceptedFollowUpItem(ctx, op)
		if err != nil {
			return nil, err
		}
		if item.TaskID == "" || seen[item.TaskID] {
			continue
		}
		list = append(list, item)
		seen[item.TaskID] = true
		if len(list) == acceptedFollowUpLimit {
			break
		}
	}
	if len(list) < 2 {
		return nil, nil
	}
	return list, nil
}

// ApproveAcceptedFollowUpPlan persists one finite operator decision. Future
// requests, including copies of a reviewed prompt with a new ID, are excluded.
func (s *Store) ApproveAcceptedFollowUpPlan(ctx context.Context, firstID string, items []AcceptedFollowUpItem) error {
	first, err := s.GetControlOperation(ctx, firstID)
	if err != nil {
		return err
	}
	current, err := s.AcceptedFollowUpPreview(ctx, first)
	if err != nil {
		return err
	}
	if len(current) < 2 || len(items) != len(current) {
		return errors.New("the pending follow-up batch changed; review it again")
	}
	for i := range items {
		if items[i] != current[i] {
			return errors.New("a follow-up changed; review the batch again")
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now()
	result, err := tx.ExecContext(ctx, `INSERT INTO accepted_followup_plans(origin,caller_key,expires_at) VALUES(?,?,?)`,
		first.ProjectPath, first.SessionKey, now.Add(acceptedFollowUpLifetime).Unix())
	if err != nil {
		return err
	}
	planID, err := result.LastInsertId()
	if err != nil {
		return err
	}
	for i, item := range current {
		state := control.OperationProposed
		if i == 0 {
			state = control.OperationWaitingForConfirmation
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO accepted_followup_items(operation_id,plan_id,fingerprint)
			SELECT id,?,? FROM control_operations WHERE id=? AND status=? AND confirmed=0`, planID, item.Fingerprint, item.OperationID, state)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil || n != 1 {
			return errors.New("a follow-up is no longer pending")
		}
	}
	return tx.Commit()
}

type acceptedFollowUpBinding struct {
	fingerprint string
	expiresAt   int64
	revoked     bool
}

func loadAcceptedFollowUpBinding(ctx context.Context, q collaborationQuerier, id string) (acceptedFollowUpBinding, bool, error) {
	var b acceptedFollowUpBinding
	err := q.QueryRowContext(ctx, `SELECT i.fingerprint,p.expires_at,p.revoked FROM accepted_followup_items i
		JOIN accepted_followup_plans p ON p.id=i.plan_id WHERE i.operation_id=?`, id).
		Scan(&b.fingerprint, &b.expiresAt, &b.revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return b, false, nil
	}
	return b, err == nil, err
}

var errAcceptedFollowUpEnded = errors.New("the accepted follow-up plan expired, was revoked or no longer matches the reviewed worker and request")

func (s *Store) ConfirmAcceptedFollowUp(ctx context.Context, id string) (control.Operation, bool, error) {
	op, err := s.GetControlOperation(ctx, id)
	if err != nil || op.Status != control.OperationWaitingForConfirmation {
		return op, false, err
	}
	b, exists, err := loadAcceptedFollowUpBinding(ctx, s.db, op.ID)
	if err != nil || !exists {
		return op, false, err
	}
	item, err := s.acceptedFollowUpItem(ctx, op)
	if err != nil {
		return op, false, err
	}
	if item.Fingerprint != b.fingerprint || b.revoked || b.expiresAt <= time.Now().Unix() {
		return op, false, errAcceptedFollowUpEnded
	}
	now := time.Now().Unix()
	result, err := s.db.ExecContext(ctx, `UPDATE control_operations SET status='running',confirmed=1,
		confirmation_by=?,started_at=?,updated_at=? WHERE id=? AND status='waiting_for_confirmation' AND args_json=?
		AND EXISTS (SELECT 1 FROM accepted_followup_items i JOIN accepted_followup_plans p ON p.id=i.plan_id
		WHERE i.operation_id=control_operations.id AND p.revoked=0 AND p.expires_at>?)`,
		control.ConfirmationAcceptedFollowUp, now, now, id, string(op.Invocation.Args), now)
	if err != nil {
		return op, false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return op, false, errAcceptedFollowUpEnded
	}
	op, err = s.GetControlOperation(ctx, id)
	return op, true, err
}

func (s *Store) ValidateAcceptedFollowUpLaunch(ctx context.Context, op control.Operation) (model.AgentTask, error) {
	b, exists, err := loadAcceptedFollowUpBinding(ctx, s.db, op.ID)
	if err != nil {
		return model.AgentTask{}, err
	}
	if !exists || b.revoked || b.expiresAt <= time.Now().Unix() ||
		op.ConfirmationBy != control.ConfirmationAcceptedFollowUp || op.Status != control.OperationRunning {
		return model.AgentTask{}, errAcceptedFollowUpEnded
	}
	item, err := s.acceptedFollowUpItem(ctx, op)
	if err != nil {
		return model.AgentTask{}, err
	}
	if item.Fingerprint != b.fingerprint {
		return model.AgentTask{}, errAcceptedFollowUpEnded
	}
	return s.GetAgentTask(ctx, item.TaskID)
}

func (s *Store) ListAcceptedFollowUpPlans(ctx context.Context, origin string) ([]control.ControlPermission, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id,p.expires_at,count(i.operation_id)
		FROM accepted_followup_plans p JOIN accepted_followup_items i ON i.plan_id=p.id
		JOIN control_operations o ON o.id=i.operation_id
		WHERE p.origin=? AND p.revoked=0 AND p.expires_at>? AND o.status IN ('proposed','waiting_for_confirmation','running')
		GROUP BY p.id,p.expires_at ORDER BY p.id`, origin, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var plans []control.ControlPermission
	for rows.Next() {
		p := control.ControlPermission{Scope: control.ConfirmationAcceptedFollowUp}
		if err := rows.Scan(&p.ID, &p.ExpiresAt, &p.Limit); err != nil {
			return nil, err
		}
		p.ID = -p.ID // /collab shares the list with ordinary positive permission IDs.
		plans = append(plans, p)
	}
	return plans, rows.Err()
}

func (s *Store) RevokeAcceptedFollowUpPlan(ctx context.Context, origin string, id int64) error {
	_, err := s.db.ExecContext(ctx, `UPDATE accepted_followup_plans SET revoked=1 WHERE origin=? AND id=?`, origin, id)
	return err
}

// FailInterruptedAcceptedFollowUps reports uncertainty rather than replaying a
// continuation whose provider submission may already have started.
func (s *Store) FailInterruptedAcceptedFollowUps(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM control_operations WHERE status='running' AND confirmation_by IN (?,?)`, control.ConfirmationAcceptedFollowUp, control.ConfirmationSerialFollowUp)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.UpdateControlOperationStatus(ctx, id, control.OperationFailed, nil,
			errors.New("LCR restarted after admitting this follow-up; inspect the exact worker before retrying")); err != nil {
			return err
		}
	}
	return nil
}
