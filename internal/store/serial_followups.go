package store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func (s *Store) serialFollowUpTask(ctx context.Context, op control.Operation) (model.AgentTask, AcceptedFollowUpItem, error) {
	item, err := s.acceptedFollowUpItem(ctx, op)
	if err != nil || item.TaskID == "" {
		return model.AgentTask{}, item, err
	}
	task, err := s.GetAgentTask(ctx, item.TaskID)
	if err != nil || !task.Workflow.SerialFollowUpsAllowed() {
		return task, AcceptedFollowUpItem{}, err
	}
	return task, item, nil
}

func serialFollowUpScope(task model.AgentTask, op control.Operation) string {
	data, _ := json.Marshal([]any{task.ID, op.ProjectPath, op.SessionKey, op.Provider, task.WorkspacePath, task.Provider,
		task.SessionID, task.Workflow.WorkerKey, task.ModelSelection, task.CategoryID, task.CategoryPrivate, reviewedCorrectionScope(task)})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func serialFollowUpBoundary(task model.AgentTask, op control.Operation) string {
	data, _ := json.Marshal([]any{op.ID, op.Invocation.Args, task.Workflow.RunID, task.Repository, task.Workflow.Review})
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func matchesSerialFollowUp(task model.AgentTask, op control.Operation, now time.Time) bool {
	g := task.Workflow.SerialFollowUps
	return task.Workflow.SerialFollowUpsRemaining(now) > 0 && g.Revision < task.Workflow.RunID && g.Scope == serialFollowUpScope(task, op)
}

func (s *Store) SerialFollowUpAvailable(ctx context.Context, op control.Operation) (bool, error) {
	task, item, err := s.serialFollowUpTask(ctx, op)
	return err == nil && item.TaskID != "" && matchesSerialFollowUp(task, op, time.Now()), err
}

func serialFollowUpPreview(task model.AgentTask, item AcceptedFollowUpItem, op control.Operation) string {
	return fmt.Sprintf("%s · caller %s. Approves this request plus the next %d local follow-ups for 24 hours. Future prompts can differ and are not reviewed here. Scope receipt %s.",
		item.Scope, op.SessionKey, control.SerialFollowUpLimit, fmt.Sprintf("%x", sha256.Sum256([]byte(serialFollowUpBoundary(task, op)+serialFollowUpScope(task, op)))))
}

func (s *Store) SerialFollowUpPreview(ctx context.Context, op control.Operation) (string, error) {
	task, item, err := s.serialFollowUpTask(ctx, op)
	if err != nil || item.TaskID == "" || (task.Workflow.SerialFollowUps != nil && task.Workflow.SerialFollowUps.Revision == task.Workflow.RunID) {
		return "", err
	}
	return serialFollowUpPreview(task, item, op), nil
}

func (s *Store) ApproveSerialFollowUps(ctx context.Context, id, preview string) (control.Operation, error) {
	if preview == "" {
		return control.Operation{}, errors.New("serial follow-ups require an operator-reviewed scope")
	}
	op, allowed, err := s.confirmSerialFollowUp(ctx, id, preview)
	if err == nil && !allowed {
		err = errors.New("the worker or its authority changed; review the request again")
	}
	return op, err
}

func (s *Store) ConfirmSerialFollowUp(ctx context.Context, id string) (control.Operation, bool, error) {
	return s.confirmSerialFollowUp(ctx, id, "")
}

func (s *Store) confirmSerialFollowUp(ctx context.Context, id, preview string) (control.Operation, bool, error) {
	op, err := s.GetControlOperation(ctx, id)
	if err != nil || op.Status != control.OperationWaitingForConfirmation {
		return op, false, err
	}
	task, item, err := s.serialFollowUpTask(ctx, op)
	if err != nil || item.TaskID == "" {
		return op, false, err
	}
	w, now := task.Workflow, time.Now()
	var grant model.SerialFollowUpGrant
	if preview != "" {
		if preview != serialFollowUpPreview(task, item, op) || (w.SerialFollowUps != nil && w.SerialFollowUps.Revision == w.RunID) {
			return op, false, nil
		}
		grant = model.SerialFollowUpGrant{ExpiresAt: now.Add(24 * time.Hour), Remaining: control.SerialFollowUpLimit, Scope: serialFollowUpScope(task, op)}
	} else {
		if !matchesSerialFollowUp(task, op, now) {
			return op, false, nil
		}
		grant = *w.SerialFollowUps
		grant.Remaining--
	}
	grant.Revision, grant.OperationID, grant.Boundary = w.RunID, op.ID, serialFollowUpBoundary(task, op)
	w.SerialFollowUps = &grant
	return s.recordCorrectionAuthorization(ctx, op, task, w, control.ConfirmationSerialFollowUp)
}

func (s *Store) ValidateSerialFollowUpLaunch(ctx context.Context, op control.Operation) (model.AgentTask, error) {
	task, item, err := s.serialFollowUpTask(ctx, op)
	if err != nil {
		return task, err
	}
	g := task.Workflow.SerialFollowUps
	if item.TaskID == "" || g == nil || !time.Now().Before(g.ExpiresAt) || g.OperationID != op.ID || g.Revision != task.Workflow.RunID ||
		g.Scope != serialFollowUpScope(task, op) || g.Boundary != serialFollowUpBoundary(task, op) ||
		op.Status != control.OperationRunning || op.ConfirmationBy != control.ConfirmationSerialFollowUp {
		return task, errors.New("serial follow-up approval no longer matches the worker, scope or accepted boundary")
	}
	return task, nil
}
