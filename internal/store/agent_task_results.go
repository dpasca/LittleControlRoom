package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func encodeTaskWorkflow(value model.AgentTaskWorkflow) string {
	data, _ := json.Marshal(value)
	return string(data)
}

var ErrAgentTaskRunChanged = errors.New("task run changed; reload the task before retrying")

func (s *Store) workflowTransaction(ctx context.Context, task model.AgentTask, next model.AgentTaskWorkflow, status model.AgentTaskStatus, extra func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE agent_tasks SET workflow_json=?,status=?,updated_at=? WHERE id=? AND workflow_json=? AND status=?`,
		encodeTaskWorkflow(next), string(status), time.Now().Unix(), task.ID, encodeTaskWorkflow(task.Workflow), task.Status)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrAgentTaskRunChanged
	}
	if task.OriginOperationID != "" && (next.RunID > 1 || next.Phase != "working" || next.Result != nil || next.CallerStopped || next.SupervisionRevoked) {
		if _, err := tx.ExecContext(ctx, "DELETE FROM control_permissions WHERE permission_scope=? AND target=?",
			control.PermissionScopeWorkerRun, task.OriginOperationID); err != nil {
			return err
		}
	}
	if extra != nil {
		if err := extra(tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) BeginStructuredTaskRun(ctx context.Context, task model.AgentTask, key string, active bool, firstLaunch ...string) error {
	if !task.Workflow.Enabled {
		return nil
	}
	if key == "" {
		return errors.New("structured task requires a host control identity")
	}
	if active {
		if task.Workflow.WorkerKey != key {
			return errors.New("finish the current task turn before beginning another result run")
		}
		if task.Workflow.Phase == "working" {
			return nil
		}
		// A submitted result ends the worker's result run, even when the
		// provider still owns background work. A follow-up in that same
		// session starts a new revision; the previous claims stay immutable.
		if task.Workflow.Phase != "submitted" {
			return errors.New("finish the current task turn before beginning another result run")
		}
	}
	// A new run resets result metadata without refilling the correction grant.
	next := model.AgentTaskWorkflow{Enabled: true, RunID: task.Workflow.RunID + 1, WorkerKey: key, Phase: "working",
		MaxCorrections: task.Workflow.MaxCorrections, CorrectionsUsed: task.Workflow.CorrectionsUsed, SupervisionRevoked: task.Workflow.SupervisionRevoked, ReviewedCorrection: task.Workflow.ReviewedCorrection,
		CorrectionEndedOnAcceptance: task.Workflow.CorrectionEndedOnAcceptance, SerialFollowUpsBlocked: task.Workflow.SerialFollowUpsBlocked,
		SerialFollowUps: task.Workflow.SerialFollowUps}
	if task.Workflow.Review != nil && task.Workflow.Review.Decision == "accept" {
		if !next.SupervisionRevoked && !next.SerialFollowUpsBlocked {
			next.CorrectionEndedOnAcceptance = true
		}
		next.SupervisionRevoked = true // New work does not inherit the accepted run's correction grant.
	}
	return s.workflowTransaction(ctx, task, next, model.AgentTaskStatusActive, func(tx *sql.Tx) error {
		if next.RunID == 1 && task.OriginOperationID != "" {
			var operationID string
			if len(firstLaunch) == 1 {
				operationID = firstLaunch[0]
			}
			if err := bindWorkerRunMessages(ctx, tx, task, key, operationID); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE engineer_messages SET state='failed',last_error='Superseded by a new task run' WHERE agent_task_id=? AND state IN ('queued','delivering')`, task.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE agent_tasks SET result_ready_at=NULL,result_message_id='',result_delivered_at=NULL,result_delivery_error='',result_consumed_at=NULL,result_consumed_by='',completed_at=NULL WHERE id=?`, task.ID)
		return err
	})
}

// ReconnectedTaskWorker recognizes the provider thread used as a control key
// on resume. This is proof of identity for the current run only. It must never
// transfer a message permission, acquire a lease or start another run.
func (s *Store) ReconnectedTaskWorker(ctx context.Context, task model.AgentTask, key string) bool {
	return reconnectedTaskWorker(ctx, s.db, task, key)
}

func reconnectedTaskWorker(ctx context.Context, q collaborationQuerier, task model.AgentTask, key string) bool {
	w := task.Workflow
	if key == "" || key != task.SessionID || key == w.WorkerKey || w.WorkerKey == "" ||
		task.Status != model.AgentTaskStatusActive || !w.Enabled || w.RunID < 1 || w.Handoff || w.CallerStopped ||
		(w.Phase != "working" && w.Phase != "submitted") ||
		(task.Repository.Write && (task.Repository.State != "held" || task.Repository.SessionKey != w.WorkerKey)) {
		return false
	}
	// Both keys must have been observed on this exact provider conversation.
	// A pending handoff is already enough to make this evidence ambiguous.
	var bound bool
	err := q.QueryRowContext(ctx, `SELECT count(*)=2 FROM engineer_session_bindings b
		JOIN agent_tasks t ON t.workspace_path=b.project_path AND t.provider=b.provider AND t.session_id=b.provider_session_id
		WHERE t.id=? AND t.workspace_path=? AND t.provider=? AND t.session_id=? AND t.status='active'
		AND (NOT ? OR EXISTS (SELECT 1 FROM agent_task_repository_leases l
			WHERE l.task_id=t.id AND l.root=? AND l.session_key=?))
		AND b.control_session_key IN (?,?) AND NOT EXISTS (
			SELECT 1 FROM engineer_session_successions s WHERE s.project_path=t.workspace_path
			AND s.provider=t.provider AND s.session_id=t.session_id)`,
		task.ID, task.WorkspacePath, task.Provider, key, task.Repository.Write, task.Repository.Root, w.WorkerKey,
		key, w.WorkerKey).Scan(&bound)
	return err == nil && bound
}

func (s *Store) SubmitAgentTaskResult(ctx context.Context, actor model.AgentTaskActor, input control.AgentTaskSubmitResultInput) (model.AgentTask, error) {
	if err := control.ValidateTaskResult(input.AgentTaskResultPayload); err != nil {
		return model.AgentTask{}, err
	}
	task, err := s.GetAgentTask(ctx, input.TaskID)
	if err != nil {
		return task, err
	}
	workflow := task.Workflow
	if !workflow.Enabled || input.RunID < 1 || workflow.RunID != input.RunID {
		return task, errors.New("result targets a stale or non-structured task run")
	}
	if actor.Operator || actor.SessionKey == "" || filepath.Clean(actor.ProjectPath) != filepath.Clean(task.WorkspacePath) || actor.Provider != task.Provider {
		return task, errors.New("only the exact worker may submit this result")
	}
	keyMatches := actor.SessionKey == workflow.WorkerKey
	// LCAgent native controls use its logical thread; that identity arrives after
	// the fresh launch key and is bound by the host's session record.
	if actor.Provider == model.SessionSourceLCAgent && task.SessionID != "" && actor.SessionKey == task.SessionID {
		keyMatches = true
	}
	if !keyMatches && !s.ReconnectedTaskWorker(ctx, task, actor.SessionKey) {
		return task, errors.New("result belongs to another worker session")
	}
	if workflow.Result != nil {
		if reflect.DeepEqual(workflow.Result.AgentTaskResultPayload, input.AgentTaskResultPayload) {
			return task, nil
		}
		return task, errors.New("this run already has an immutable result; continue into a new run for corrections")
	}
	if workflow.Phase != "working" && workflow.Phase != "unclassified" && workflow.Phase != "canceled" {
		return task, errors.New("task is not accepting a result")
	}
	result := model.AgentTaskResult{AgentTaskResultPayload: input.AgentTaskResultPayload, TaskID: task.ID, Revision: workflow.RunID, SubmittedAt: time.Now().UTC()}
	workflow.Result = &result
	if workflow.Phase != "canceled" {
		workflow.Phase = "submitted"
	}
	err = s.workflowTransaction(ctx, task, workflow, task.Status, func(tx *sql.Tx) error {
		if !keyMatches && !reconnectedTaskWorker(ctx, tx, task, actor.SessionKey) {
			return ErrAgentTaskRunChanged
		}
		raw, _ := json.Marshal(result)
		_, err := tx.ExecContext(ctx, `INSERT INTO agent_task_results(task_id,revision,result_json) VALUES(?,?,?)`, task.ID, result.Revision, string(raw))
		return err
	})
	if err != nil {
		return task, err
	}
	return s.GetAgentTask(ctx, task.ID)
}

func (s *Store) FinalizeStructuredTask(ctx context.Context, task model.AgentTask) (model.AgentTask, error) {
	return s.FinalizeStructuredTaskWithReason(ctx, task, "")
}

// FinalizeStructuredTaskWithReason additionally records the host-observed cause
// (for example a provider error) when the worker stopped without a result.
func (s *Store) FinalizeStructuredTaskWithReason(ctx context.Context, task model.AgentTask, stopReason string) (model.AgentTask, error) {
	workflow := task.Workflow
	if !workflow.Enabled {
		return task, errors.New("structured workflow required")
	}
	if workflow.Phase != "working" && workflow.Phase != "submitted" && workflow.Phase != "canceled" {
		return task, nil
	}
	workflow.Handoff = true
	summary := "Worker stopped without a structured result; inspect its transcript."
	var readyAt any
	if workflow.Phase == "canceled" && workflow.Result != nil {
		summary = "Worker stopped. Submitted result retained for manual review."
	} else if workflow.Phase != "canceled" {
		if workflow.Result == nil {
			workflow.Phase = "unclassified"
			if stopReason = strings.Join(strings.Fields(stopReason), " "); stopReason != "" {
				if len(stopReason) > 300 {
					stopReason = stopReason[:300] + "..."
				}
				summary += " Last worker error: " + stopReason
			}
		} else {
			workflow.Phase = workflow.Result.Outcome
			if workflow.Phase == "ready_for_review" {
				workflow.Phase = "awaiting_review"
			}
			summary = workflow.Result.Summary
			readyAt = time.Now().Unix()
		}
	}
	status := model.AgentTaskStatusWaiting
	if workflow.Phase != "canceled" {
		block, err := s.SessionHumanBlock(ctx, task.WorkspacePath, string(task.Provider), task.SessionID, workflow.WorkerKey, "")
		if err != nil {
			return task, err
		}
		if block != nil {
			status = model.AgentTaskStatusNeedsOwner
			workflow.Phase = "needs_owner"
			summary = block.Notice()
			readyAt = time.Now().Unix()
		}
	}
	err := s.workflowTransaction(ctx, task, workflow, status, func(tx *sql.Tx) error {
		if status == model.AgentTaskStatusNeedsOwner {
			if _, err := tx.ExecContext(ctx, `INSERT INTO agent_task_owner_blocks(task_id,revision,summary) VALUES(?,?,?)`, task.ID, workflow.RunID, summary); err != nil {
				return err
			}
		}
		if workflow.Result != nil {
			evidence, err := json.Marshal(task.Repository)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO agent_task_result_handoffs(task_id,revision,repository_json) VALUES(?,?,?)`, task.ID, workflow.RunID, string(evidence)); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `UPDATE agent_tasks SET summary=?,result_ready_at=? WHERE id=?`, summary, readyAt, task.ID)
		return err
	})
	if err != nil {
		return task, err
	}
	return s.GetAgentTask(ctx, task.ID)
}

func (s *Store) taskCallerAuthorized(ctx context.Context, task model.AgentTask, actor model.AgentTaskActor) bool {
	if actor.Operator {
		return true
	}
	if actor.SessionKey == "" || actor.Provider != task.OriginProvider || filepath.Clean(actor.ProjectPath) != filepath.Clean(firstNonEmptyString(task.OriginWorktreePath, task.OriginProjectPath)) {
		return false
	}
	if task.OriginSessionKey != "" && actor.SessionKey == task.OriginSessionKey {
		return true
	}
	if task.OriginSessionID == "" {
		return false
	}
	if actor.Provider == model.SessionSourceLCAgent && actor.SessionKey == task.OriginSessionID {
		return true
	}
	bound, err := s.ResolveEngineerSession(ctx, actor.ProjectPath, actor.Provider, actor.SessionKey)
	return err == nil && bound != "" && bound == task.OriginSessionID
}

func (s *Store) ReviewAgentTaskResult(ctx context.Context, actor model.AgentTaskActor, input control.AgentTaskReviewResultInput) (model.AgentTask, error) {
	raw, _ := json.Marshal(input)
	if _, err := control.ValidateInvocation(control.Invocation{Capability: control.CapabilityAgentTaskReviewResult, Args: raw}); err != nil {
		return model.AgentTask{}, err
	}
	task, err := s.GetAgentTask(ctx, input.TaskID)
	if err != nil {
		return task, err
	}
	workflow := task.Workflow
	if !workflow.Enabled || workflow.Result == nil || workflow.RunID != input.Revision {
		return task, errors.New("review targets a stale or missing result revision")
	}
	if !s.taskCallerAuthorized(ctx, task, actor) {
		return task, errors.New("only the originating caller or operator may review this result")
	}
	if workflow.Review != nil {
		old := workflow.Review
		if old.Revision == input.Revision && old.Decision == input.Decision && old.Summary == input.Summary && reflect.DeepEqual(old.Checks, input.Checks) {
			return task, nil
		}
		return task, errors.New("result revision already reviewed")
	}
	if !workflow.Handoff || task.Repository.State == "held" || workflow.Phase == "submitted" {
		return task, errors.New("worker handoff is not complete; review cannot proceed")
	}
	stopped := workflow.Phase == "canceled"
	if stopped && (task.Status != model.AgentTaskStatusWaiting || !workflow.SupervisionRevoked ||
		!workflow.SerialFollowUpsBlocked || workflow.Result.Revision != input.Revision ||
		(task.Repository.Write && task.Repository.State != "released")) {
		return task, errors.New("stopped task has no verified result handoff")
	}
	if input.Decision == "accept" && workflow.Phase != "awaiting_review" && !(stopped && workflow.Result.Outcome == "ready_for_review") {
		return task, errors.New("only a ready_for_review result can be accepted")
	}
	reviewer := actor.SessionKey
	if actor.Operator {
		reviewer = "operator"
	}
	workflow.Review = &model.AgentTaskReview{Revision: input.Revision, Decision: input.Decision, Summary: input.Summary, Checks: input.Checks, Reviewer: reviewer, ReviewedAt: time.Now().UTC()}
	workflow.Phase = "changes_requested"
	status := model.AgentTaskStatusWaiting
	if input.Decision == "accept" {
		workflow.Phase = "completed"
		status = model.AgentTaskStatusCompleted
	}
	err = s.workflowTransaction(ctx, task, workflow, status, func(tx *sql.Tx) error {
		// Ownership can be reacquired between the initial read and this CAS.
		// Check it in the same write transaction as acceptance.
		var repositoryState string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE(json_extract(repository_json,'$.state'),'') FROM agent_tasks WHERE id=?`, task.ID).Scan(&repositoryState); err != nil {
			return err
		}
		if repositoryState == "held" {
			return errors.New("repository ownership changed; reload before reviewing")
		}
		if stopped {
			// A late submission after an empty stop has no handoff for that
			// result. A stop must not turn a human block into an approval.
			block, err := sessionHumanBlock(ctx, tx, task.WorkspacePath, string(task.Provider), task.SessionID, workflow.WorkerKey, "")
			if err != nil {
				return err
			}
			if block != nil {
				return errors.New("resolve the worker's human block before reviewing the stopped result")
			}
			var handedOff bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
				SELECT 1 FROM agent_task_result_handoffs h WHERE h.task_id=? AND h.revision=?
				AND NOT EXISTS (SELECT 1 FROM agent_task_owner_blocks b WHERE b.task_id=h.task_id AND b.revision=h.revision))`,
				task.ID, input.Revision).Scan(&handedOff); err != nil {
				return err
			}
			if !handedOff || (task.Repository.Write && repositoryState != "released") {
				return errors.New("stopped result requires an unblocked, completed handoff")
			}
		}
		reviewJSON, _ := json.Marshal(workflow.Review)
		if _, err := tx.ExecContext(ctx, `UPDATE agent_task_results SET review_json=? WHERE task_id=? AND revision=?`, string(reviewJSON), task.ID, input.Revision); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE engineer_messages SET state='failed',last_error='Result already reviewed' WHERE agent_task_id=? AND state IN ('queued','delivering')`, task.ID); err != nil {
			return err
		}
		var completed any
		if input.Decision == "accept" {
			completed = time.Now().Unix()
		}
		_, err := tx.ExecContext(ctx, `UPDATE agent_tasks SET result_consumed_at=?,result_consumed_by=?,completed_at=? WHERE id=?`, time.Now().Unix(), reviewer, completed, task.ID)
		return err
	})
	if err != nil {
		return task, err
	}
	return s.GetAgentTask(ctx, task.ID)
}

func (s *Store) GetAgentTaskResult(ctx context.Context, taskID string, revision int64) (map[string]any, error) {
	var ownerSummary string
	ownerErr := s.db.QueryRowContext(ctx, `SELECT summary FROM agent_task_owner_blocks WHERE task_id=? AND revision=?`, taskID, revision).Scan(&ownerSummary)
	if ownerErr != nil && !errors.Is(ownerErr, sql.ErrNoRows) {
		return nil, ownerErr
	}
	var resultJSON, reviewJSON, repositoryJSON string
	err := s.db.QueryRowContext(ctx, `SELECT r.result_json,r.review_json,COALESCE(h.repository_json,'null') FROM agent_task_results r LEFT JOIN agent_task_result_handoffs h ON h.task_id=r.task_id AND h.revision=r.revision WHERE r.task_id=? AND r.revision=?`, taskID, revision).Scan(&resultJSON, &reviewJSON, &repositoryJSON)
	if errors.Is(err, sql.ErrNoRows) && ownerErr == nil {
		return map[string]any{"outcome": "needs_owner", "summary": ownerSummary}, nil
	}
	if err != nil {
		return nil, err
	}
	var result model.AgentTaskResult
	var review model.AgentTaskReview
	if err := json.Unmarshal([]byte(resultJSON), &result); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(reviewJSON), &review); err != nil {
		return nil, err
	}
	var repository *model.AgentTaskRepository
	if err := json.Unmarshal([]byte(repositoryJSON), &repository); err != nil {
		return nil, err
	}
	payload := map[string]any{"worker_claims": result, "caller_review": review, "host_repository_evidence": repository}
	if ownerErr == nil {
		payload["outcome"] = "needs_owner"
		payload["summary"] = ownerSummary
	}
	return payload, nil
}

func (s *Store) StopStructuredTask(ctx context.Context, task model.AgentTask, caller bool) error {
	if !task.Workflow.Enabled {
		return nil
	}
	next := task.Workflow
	next.SupervisionRevoked = true
	next.CorrectionEndedOnAcceptance = false
	next.SerialFollowUpsBlocked = true
	if task.Workflow.Review != nil {
		return s.workflowTransaction(ctx, task, next, task.Status, nil)
	}
	if caller {
		next.CallerStopped = true
	} else {
		next.Phase = "canceled"
	}
	return s.workflowTransaction(ctx, task, next, task.Status, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE engineer_messages SET state='failed',last_error='Engineer explicitly stopped; automatic review suppressed' WHERE agent_task_id=? AND state IN ('queued','delivering')`, task.ID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `UPDATE agent_tasks SET result_delivery_error=? WHERE id=?`, fmt.Sprintf("%s stopped; result retained without automatic review", map[bool]string{true: "Caller", false: "Worker"}[caller]), task.ID)
		return err
	})
}

func (s *Store) ValidateTaskReviewDelivery(ctx context.Context, message control.EngineerMessage) error {
	if message.AgentTaskRevision == 0 {
		return nil
	}
	task, err := s.GetAgentTask(ctx, message.AgentTaskID)
	if err != nil {
		return err
	}
	workflow := task.Workflow
	unclassified := (workflow.Phase == "unclassified" && workflow.Result == nil) || workflow.Phase == "needs_owner"
	if !workflow.Enabled || workflow.RunID != message.AgentTaskRevision || (workflow.Result == nil && !unclassified) || !workflow.Handoff || workflow.Review != nil || workflow.CallerStopped || workflow.Phase == "canceled" {
		return errors.New("task result delivery was canceled or superseded")
	}
	if !unclassified && workflow.Phase != "awaiting_review" && workflow.Phase != "blocked" && workflow.Phase != "failed" {
		return errors.New("task result is no longer ready for caller review")
	}
	current, err := s.GetEngineerMessage(ctx, message.ID)
	if err != nil {
		return err
	}
	if current.State != control.EngineerMessageDelivering && current.State != control.EngineerMessageQueued {
		return errors.New("task result message is no longer pending")
	}
	return nil
}
