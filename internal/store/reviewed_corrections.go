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

func (s *Store) reviewedCorrectionTask(ctx context.Context, op control.Operation) (model.AgentTask, bool, error) {
	request, ok := control.ReviewedCorrectionForOperation(op)
	if !ok {
		return model.AgentTask{}, false, nil
	}
	task, err := s.GetAgentTask(ctx, request.TaskID)
	if errors.Is(err, sql.ErrNoRows) {
		return task, false, nil
	}
	if err != nil {
		return task, false, err
	}
	w := task.Workflow
	if !w.Enabled || !w.Handoff || w.CallerStopped || w.SupervisionRevoked || w.Phase != "changes_requested" ||
		w.Review == nil || w.Review.Decision != "changes_requested" || w.Review.Revision != w.RunID ||
		w.Result == nil || w.Result.Outcome != "ready_for_review" || task.Status != model.AgentTaskStatusWaiting ||
		task.Repository.State != "released" || task.Repository.Error != "" || !task.Repository.Isolated || !task.Repository.Write || task.Repository.HandoffFingerprint == "" ||
		w.WorkerKey == "" || task.SessionID == "" || task.ModelSelection.Model == "" || task.ModelSelection.Provider != task.Provider ||
		request.SessionKey != task.OriginSessionKey || request.ProjectPath == task.WorkspacePath ||
		(request.RequestedProvider != control.ProviderAuto && request.RequestedProvider != control.Provider(task.Provider)) ||
		!s.taskCallerAuthorized(ctx, task, model.AgentTaskActor{
			ProjectPath: request.ProjectPath, Provider: model.SessionSource(request.Provider), SessionKey: request.SessionKey,
		}) {
		return task, false, nil
	}
	_, replaced, err := s.EngineerSessionSupersededByKey(ctx, request.ProjectPath, model.SessionSource(request.Provider), request.SessionKey)
	if err != nil || replaced {
		return task, false, err
	}
	block, err := s.SessionHumanBlock(ctx, task.WorkspacePath, string(task.Provider), task.SessionID, w.WorkerKey, "")
	return task, err == nil && block == nil, err
}

func sameReviewedCorrectionWorker(task model.AgentTask, op control.Operation) bool {
	g := task.Workflow.ReviewedCorrection
	return g != nil && g.CallerKey == op.SessionKey && g.SessionID == task.SessionID && g.Workspace == task.WorkspacePath &&
		g.WorkerKey == task.Workflow.WorkerKey && g.Model == task.ModelSelection && g.ScopeFingerprint == reviewedCorrectionScope(task)
}

// Use typed task metadata, never prompt text, to detect a change to the task's
// authority or destination. The task ID is already bound by the operation.
func reviewedCorrectionScope(task model.AgentTask) string {
	scope, _ := json.Marshal([]any{task.OriginProjectPath, task.OriginWorktreePath, task.OriginProvider,
		task.OriginSessionID, task.OriginSessionKey, task.ParentTaskID, task.Repository.Root, task.Capabilities, task.Resources})
	return fmt.Sprintf("%x", sha256.Sum256(scope))
}

func matchingReviewedCorrection(task model.AgentTask, op control.Operation, now time.Time) bool {
	return task.Workflow.ReviewedCorrectionsRemaining(now) > 0 && sameReviewedCorrectionWorker(task, op) &&
		task.Workflow.ReviewedCorrection.Revision < task.Workflow.RunID
}

func (s *Store) ReviewedCorrectionPreview(ctx context.Context, op control.Operation) (string, error) {
	task, eligible, err := s.reviewedCorrectionTask(ctx, op)
	if !eligible || (task.Workflow.ReviewedCorrection != nil && task.Workflow.ReviewedCorrection.Revision == task.Workflow.RunID) {
		return "", err
	}
	return reviewedCorrectionDescription(task, op), nil
}

func reviewedCorrectionDescription(task model.AgentTask, op control.Operation) string {
	boundary, _ := json.Marshal([]any{reviewedCorrectionScope(task), task.Workflow.WorkerKey,
		task.Repository.HandoffFingerprint, task.Repository.CorrectionBaseline, task.Repository.CorrectionRevision})
	return fmt.Sprintf("Task %s revision %d · caller %s · worker %s %s · %s / %s / %s · checkout %s. Two further reviewed corrections within 24 hours. Scope receipt %x.",
		task.ID, task.Workflow.RunID, op.SessionKey, task.Provider, task.SessionID, task.ModelSelection.ModelProvider,
		task.ModelSelection.Model, task.ModelSelection.ReasoningEffort, task.WorkspacePath, sha256.Sum256(boundary))
}

func (s *Store) ApproveReviewedCorrection(ctx context.Context, id, preview string) (control.Operation, error) {
	op, err := s.GetControlOperation(ctx, id)
	if err != nil {
		return op, err
	}
	if preview == "" {
		return op, errors.New("reviewed correction approval requires a visible scope")
	}
	op, ok, err := s.confirmReviewedCorrection(ctx, op, preview)
	if err == nil && !ok {
		err = errors.New("this request no longer qualifies for reviewed corrections")
	}
	return op, err
}

func (s *Store) confirmReviewedCorrection(ctx context.Context, op control.Operation, preview string) (control.Operation, bool, error) {
	if op.Status != control.OperationWaitingForConfirmation {
		return op, false, nil
	}
	task, eligible, err := s.reviewedCorrectionTask(ctx, op)
	if !eligible {
		return op, false, err
	}
	now := time.Now()
	next := task.Workflow
	var grant model.ReviewedCorrectionGrant
	if preview != "" {
		if preview != reviewedCorrectionDescription(task, op) {
			return op, false, nil
		}
		if next.ReviewedCorrection != nil && next.ReviewedCorrection.Revision == next.RunID {
			return op, false, nil
		}
		grant = model.ReviewedCorrectionGrant{ExpiresAt: now.Add(24 * time.Hour), Remaining: control.ReviewedCorrectionFollowUps,
			CallerKey: op.SessionKey, WorkerKey: next.WorkerKey, SessionID: task.SessionID, Workspace: task.WorkspacePath, Model: task.ModelSelection, ScopeFingerprint: reviewedCorrectionScope(task)}
	} else {
		if !matchingReviewedCorrection(task, op, now) {
			return op, false, nil
		}
		grant = *next.ReviewedCorrection
		grant.Remaining--
	}
	grant.Revision, grant.OperationID = next.RunID, op.ID
	grant.HandoffFingerprint = task.Repository.HandoffFingerprint
	grant.CorrectionBaseline, grant.CorrectionRevision = task.Repository.CorrectionBaseline, task.Repository.CorrectionRevision
	next.ReviewedCorrection = &grant
	return s.recordCorrectionAuthorization(ctx, op, task, next, control.ConfirmationReviewedCorrection)
}

func (s *Store) ValidateReviewedCorrectionLaunch(ctx context.Context, op control.Operation) error {
	task, eligible, err := s.reviewedCorrectionTask(ctx, op)
	if err != nil {
		return err
	}
	g := task.Workflow.ReviewedCorrection
	if !eligible || !sameReviewedCorrectionWorker(task, op) || !time.Now().Before(g.ExpiresAt) ||
		g.Revision != task.Workflow.RunID || g.OperationID != op.ID ||
		g.HandoffFingerprint != task.Repository.HandoffFingerprint || g.CorrectionBaseline != task.Repository.CorrectionBaseline ||
		g.CorrectionRevision != task.Repository.CorrectionRevision ||
		op.ConfirmationBy != control.ConfirmationReviewedCorrection || op.Status != control.OperationRunning {
		return errors.New("reviewed correction no longer matches the approved worker, review, or grant")
	}
	return nil
}
