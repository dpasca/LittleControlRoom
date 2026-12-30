package store

import (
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

const engineerMessageSelect = `
	SELECT id, operation_id, agent_task_id, agent_task_revision, project_path, provider, session_mode, requested_target_session_id,
		target_session_id, follow_current_session, submission_uncertain, prompt,
		reveal, todo_id, todo_label, todo_text, state, attempt_count,
		last_error, created_at, updated_at, delivered_at, model_selection_json,
		deliver_at, expires_at, unattended_json, completion_sender, completion_status,
		CASE WHEN operation_id LIKE 'manager-check:%' THEN (
			SELECT s.spec FROM manager_schedule_runs r JOIN manager_schedules s ON s.id=r.schedule_id
			WHERE r.message_id=engineer_messages.id AND s.state='active'
		) END,
		COALESCE((SELECT json_extract(p.constraints_json,'$.worker_key') FROM exact_message_authorizations a
			JOIN control_permissions p ON p.id=a.permission_id
			WHERE a.operation_id=engineer_messages.operation_id AND p.permission_scope='worker_run_messages'),'')
	FROM engineer_messages
`

// A replaced exact target is never delivered. Completed successions forward
// such messages in the same transaction, so this only holds back messages
// whose successor has not announced its identity yet, and claim races.
const engineerMessageTargetNotReplaced = `NOT EXISTS (
		SELECT 1 FROM engineer_session_successions ss
		WHERE engineer_messages.target_session_id <> '' AND ss.project_path = engineer_messages.project_path
			AND ss.provider = engineer_messages.provider AND ss.session_id = engineer_messages.target_session_id)`

// Only answer pointers created in the same transaction as the saved card
// are durable. Comments and ordinary engineer messages retain their deadlines.
const ownerAnswerMessage = `(operation_id GLOB 'owner-card:card_*' AND EXISTS (
 SELECT 1 FROM owner_cards c WHERE c.id=substr(engineer_messages.operation_id,12)
 AND c.message_id=engineer_messages.id AND c.answered_at>0))`

// Unscheduled handoffs must not wait forever after an unavailable destination.
const EngineerMessageDeliveryDeadline = 24 * time.Hour

func (s *Store) CreateEngineerMessage(ctx context.Context, message control.EngineerMessage) (control.EngineerMessage, error) {
	if s == nil || s.db == nil {
		return control.EngineerMessage{}, errors.New("store unavailable")
	}
	message.ID = strings.TrimSpace(message.ID)
	message.OperationID = strings.TrimSpace(message.OperationID)
	message.AgentTaskID = strings.TrimSpace(message.AgentTaskID)
	message.ProjectPath = strings.TrimSpace(message.ProjectPath)
	message.Provider = message.Provider.Normalized()
	message.SessionMode = message.SessionMode.Normalized()
	message.RequestedTargetSessionID = strings.TrimSpace(message.RequestedTargetSessionID)
	message.TargetSessionID = strings.TrimSpace(message.TargetSessionID)
	if message.RequestedTargetSessionID == "" && !message.FollowCurrentSession {
		message.RequestedTargetSessionID = message.TargetSessionID
	}
	if message.TargetSessionID != "" && !message.FollowCurrentSession && message.ProjectPath != "" {
		// Exact addresses follow an operator-declared replacement. The requested
		// target is kept so receipts and idempotent retries still name the original.
		current, pending, err := s.ResolveEngineerSessionSuccessor(ctx, EngineerSessionRef{
			ProjectPath: message.ProjectPath,
			Provider:    model.SessionSource(message.Provider),
			SessionID:   message.TargetSessionID,
		})
		if err != nil {
			return control.EngineerMessage{}, fmt.Errorf("resolve engineer session successor: %w", err)
		}
		if current.SessionID != message.TargetSessionID || current.Provider != model.SessionSource(message.Provider) {
			message.ProjectPath = current.ProjectPath
			message.Provider = control.Provider(current.Provider)
			message.TargetSessionID = current.SessionID
			message.LastError = fmt.Sprintf("Forwarded from session %s, which was replaced through /handoff.", message.RequestedTargetSessionID)
		}
		if pending {
			message.LastError = engineerSuccessionPendingStatus(current.SessionID)
		}
	}
	if err := message.EngineerModelSelection.Normalize(message.Provider); err != nil {
		return control.EngineerMessage{}, err
	}
	if message.SelectModel {
		return control.EngineerMessage{}, errors.New("model picker must complete before queueing")
	}
	if message.SubmissionUncertain {
		return control.EngineerMessage{}, errors.New("new engineer messages cannot have an uncertain prior submission")
	}
	if message.FollowCurrentSession && (message.TargetSessionID != "" || message.RequestedTargetSessionID != "" ||
		message.SessionMode != control.SessionModeResumeOrNew || message.AgentTaskID != "" ||
		message.TodoID != 0 || message.EngineerModelSelection != (control.EngineerModelSelection{})) {
		return control.EngineerMessage{}, errors.New("current-session messages require resume_or_new without an exact target, task callback, model change, or TODO redirect")
	}
	if message.SessionMode == control.SessionModeStartIfClosed &&
		(message.TargetSessionID != "" || message.RequestedTargetSessionID != "" || message.AgentTaskID != "" ||
			message.TodoID != 0 || !message.DeliverAt.IsZero() || message.EngineerModelSelection != (control.EngineerModelSelection{})) {
		return control.EngineerMessage{}, errors.New("start_if_closed requires an immediate assignment without an exact target, task callback, model change, or TODO redirect")
	}
	message.Prompt = strings.TrimSpace(message.Prompt)
	message.TodoLabel = strings.TrimSpace(message.TodoLabel)
	message.TodoText = strings.TrimSpace(message.TodoText)
	if message.ProjectPath == "" {
		return control.EngineerMessage{}, errors.New("engineer message project path is required")
	}
	if message.Provider == "" || message.Provider == control.ProviderAuto {
		return control.EngineerMessage{}, errors.New("engineer message requires an explicit provider")
	}
	if message.SessionMode == "" {
		return control.EngineerMessage{}, errors.New("engineer message session mode is required")
	}
	if (message.RequestedTargetSessionID != "" || message.TargetSessionID != "") && message.SessionMode != control.SessionModeResumeOrNew {
		return control.EngineerMessage{}, fmt.Errorf("target session requires mode %s", control.SessionModeResumeOrNew)
	}
	if message.Prompt == "" {
		return control.EngineerMessage{}, errors.New("engineer message prompt is required")
	}
	unattendedJSON := ""
	if message.Unattended != nil && message.DeliverAt.IsZero() {
		return control.EngineerMessage{}, errors.New("an unattended grant requires a scheduled delivery time")
	}
	if !message.DeliverAt.IsZero() {
		if message.TargetSessionID == "" || message.FollowCurrentSession || message.AgentTaskID != "" || message.TodoID != 0 {
			return control.EngineerMessage{}, errors.New("a scheduled wakeup requires an exact target session without task callbacks or TODO redirects")
		}
		if message.ExpiresAt.IsZero() || message.ExpiresAt.Before(message.DeliverAt) {
			return control.EngineerMessage{}, errors.New("a scheduled wakeup requires an expiry at or after its delivery time")
		}
		grant := control.UnattendedGrant{}
		if message.Unattended != nil {
			grant = *message.Unattended
		}
		grant, err := control.NormalizeUnattendedGrant(grant)
		if err != nil {
			return control.EngineerMessage{}, err
		}
		message.Unattended = &grant
		encoded, err := json.Marshal(grant)
		if err != nil {
			return control.EngineerMessage{}, err
		}
		unattendedJSON = string(encoded)
	}
	if message.State == "" {
		message.State = control.EngineerMessageQueued
	}
	if message.State != control.EngineerMessageQueued {
		return control.EngineerMessage{}, fmt.Errorf("new engineer message state must be %s", control.EngineerMessageQueued)
	}
	if message.OperationID != "" {
		existing, found, err := s.FindEngineerMessageByOperation(ctx, message.OperationID)
		if err != nil {
			return control.EngineerMessage{}, err
		}
		if found {
			if !sameEngineerMessageRequest(existing, message) {
				return control.EngineerMessage{}, errors.New("control operation is already bound to a different engineer message")
			}
			return existing, s.linkEngineerMessageToAgentTask(ctx, existing)
		}
	}
	if message.ID == "" {
		id, err := control.NewEngineerMessageID()
		if err != nil {
			return control.EngineerMessage{}, err
		}
		message.ID = id
	}
	request := message
	now := time.Now()
	if message.CreatedAt.IsZero() {
		message.CreatedAt = now
	}
	message.UpdatedAt = now
	if message.DeliverAt.IsZero() && message.ExpiresAt.IsZero() {
		message.ExpiresAt = message.CreatedAt.Add(EngineerMessageDeliveryDeadline)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO engineer_messages(
			id, operation_id, agent_task_id, agent_task_revision, project_path, provider, session_mode, requested_target_session_id,
			target_session_id, follow_current_session, prompt,
			reveal, todo_id, todo_label, todo_text, state, attempt_count,
			last_error, created_at, updated_at, delivered_at, model_selection_json,
			deliver_at, expires_at, unattended_json, completion_sender, completion_status
		)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, message.ID, message.OperationID, message.AgentTaskID, message.AgentTaskRevision, message.ProjectPath, string(message.Provider),
		string(message.SessionMode), message.RequestedTargetSessionID, message.TargetSessionID, boolToInt(message.FollowCurrentSession), message.Prompt,
		boolToInt(message.Reveal), message.TodoID,
		message.TodoLabel, message.TodoText, string(message.State), message.AttemptCount,
		message.LastError, message.CreatedAt.Unix(), message.UpdatedAt.Unix(), nil, modelSelectionJSON(message.EngineerModelSelection),
		unixOrZero(message.DeliverAt), unixOrZero(message.ExpiresAt), unattendedJSON, message.CompletionSender, message.CompletionStatus)
	if err != nil {
		if message.OperationID != "" {
			existing, found, lookupErr := s.FindEngineerMessageByOperation(ctx, message.OperationID)
			if lookupErr == nil && found {
				if !sameEngineerMessageRequest(existing, request) {
					return control.EngineerMessage{}, errors.New("control operation is already bound to a different engineer message")
				}
				return existing, s.linkEngineerMessageToAgentTask(ctx, existing)
			}
		}
		return control.EngineerMessage{}, fmt.Errorf("create engineer message: %w", err)
	}
	created, err := s.GetEngineerMessage(ctx, message.ID)
	if err != nil {
		return control.EngineerMessage{}, err
	}
	return created, s.linkEngineerMessageToAgentTask(ctx, created)
}

func (s *Store) linkEngineerMessageToAgentTask(ctx context.Context, message control.EngineerMessage) error {
	if strings.TrimSpace(message.AgentTaskID) == "" {
		return nil
	}
	result, err := s.db.ExecContext(ctx, `
		UPDATE agent_tasks
		SET result_message_id = ?, updated_at = ?
		WHERE id = ? AND (?=0 OR (json_extract(workflow_json,'$.run_id')=? AND json_extract(workflow_json,'$.phase') IN ('awaiting_review','blocked','failed','unclassified')))
	`, message.ID, time.Now().Unix(), message.AgentTaskID, message.AgentTaskRevision, message.AgentTaskRevision)
	if err != nil {
		return fmt.Errorf("link engineer message to agent task: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if changed != 1 {
		return fmt.Errorf("link engineer message to missing agent task: %s", message.AgentTaskID)
	}
	return nil
}

func sameEngineerMessageRequest(existing, proposed control.EngineerMessage) bool {
	return existing.CompletionSender == proposed.CompletionSender &&
		existing.CompletionStatus == proposed.CompletionStatus &&
		existing.EngineerModelSelection == proposed.EngineerModelSelection &&
		existing.AgentTaskID == proposed.AgentTaskID &&
		existing.AgentTaskRevision == proposed.AgentTaskRevision &&
		existing.ProjectPath == proposed.ProjectPath &&
		existing.Provider == proposed.Provider &&
		existing.SessionMode == proposed.SessionMode &&
		existing.RequestedTargetSessionID == proposed.RequestedTargetSessionID &&
		existing.FollowCurrentSession == proposed.FollowCurrentSession &&
		existing.Prompt == proposed.Prompt &&
		existing.Reveal == proposed.Reveal &&
		existing.TodoID == proposed.TodoID &&
		existing.TodoLabel == proposed.TodoLabel &&
		existing.TodoText == proposed.TodoText &&
		existing.DeliverAt.Unix() == proposed.DeliverAt.Unix() &&
		(proposed.ExpiresAt.IsZero() && proposed.DeliverAt.IsZero() || existing.ExpiresAt.Unix() == proposed.ExpiresAt.Unix()) &&
		sameUnattended(existing.Unattended, proposed.Unattended)
}

func sameUnattended(a, b *control.UnattendedGrant) bool {
	if a == nil || b == nil {
		return a == b
	}
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

func unixOrZero(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func (s *Store) GetEngineerMessage(ctx context.Context, id string) (control.EngineerMessage, error) {
	if s == nil || s.db == nil {
		return control.EngineerMessage{}, errors.New("store unavailable")
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return control.EngineerMessage{}, errors.New("engineer message id is required")
	}
	return scanEngineerMessage(s.db.QueryRowContext(ctx, engineerMessageSelect+` WHERE id = ?`, id))
}

func (s *Store) FindEngineerMessageByOperation(ctx context.Context, operationID string) (control.EngineerMessage, bool, error) {
	if s == nil || s.db == nil {
		return control.EngineerMessage{}, false, errors.New("store unavailable")
	}
	operationID = strings.TrimSpace(operationID)
	if operationID == "" {
		return control.EngineerMessage{}, false, nil
	}
	message, err := scanEngineerMessage(s.db.QueryRowContext(ctx, engineerMessageSelect+` WHERE operation_id = ?`, operationID))
	if errors.Is(err, sql.ErrNoRows) {
		return control.EngineerMessage{}, false, nil
	}
	if err != nil {
		return control.EngineerMessage{}, false, err
	}
	return message, true, nil
}

func (s *Store) ListQueuedEngineerMessages(ctx context.Context, limit int) ([]control.EngineerMessage, error) {
	return s.ListQueuedEngineerMessagesAfter(ctx, time.Time{}, "", limit)
}

func (s *Store) ListQueuedEngineerMessagesAfter(ctx context.Context, afterCreatedAt time.Time, afterID string, limit int) ([]control.EngineerMessage, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store unavailable")
	}
	if limit <= 0 {
		limit = 32
	}
	afterID = strings.TrimSpace(afterID)
	query := engineerMessageSelect + `
		WHERE state = ? AND deliver_at <= ? AND
        (attempt_count=0 OR updated_at<=unixepoch()-min(900,30*attempt_count) OR NOT ` + ownerAnswerMessage + `) AND ` + engineerMessageTargetNotReplaced + `
	`
	args := []any{string(control.EngineerMessageQueued), time.Now().Unix()}
	if !afterCreatedAt.IsZero() && afterID != "" {
		query += ` AND (created_at > ? OR (created_at = ? AND id > ?))`
		afterUnix := afterCreatedAt.Unix()
		args = append(args, afterUnix, afterUnix, afterID)
	}
	query += ` ORDER BY created_at ASC, id ASC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list queued engineer messages: %w", err)
	}
	defer rows.Close()
	messages := make([]control.EngineerMessage, 0)
	for rows.Next() {
		message, err := scanEngineerMessage(rows)
		if err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read queued engineer messages: %w", err)
	}
	return messages, nil
}

func (s *Store) RequeueDeliveringEngineerMessages(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("store unavailable")
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE engineer_messages
		SET state = CASE WHEN operation_id LIKE 'manager-check:%' OR operation_id='desk-check:'||id THEN 'failed' ELSE ? END,
		    last_error = CASE WHEN operation_id LIKE 'manager-check:%' OR operation_id='desk-check:'||id
		      THEN 'Check may have been submitted before restart; refusing replay.' ELSE ? END,
		    updated_at = ?, submission_uncertain = 1
		WHERE state = ?
	`, string(control.EngineerMessageQueued), "Delivery was interrupted by an LCR restart; retrying.", time.Now().Unix(), string(control.EngineerMessageDelivering))
	if err != nil {
		return fmt.Errorf("requeue delivering engineer messages: %w", err)
	}
	// Older immediate messages had no deadline. Derive it from the original
	// enqueue time, never from restart time, so repeated restarts cannot extend it.
	_, err = s.db.ExecContext(ctx, `UPDATE engineer_messages SET expires_at = created_at + ?
		WHERE state = ? AND expires_at = 0 AND deliver_at = 0 AND NOT `+ownerAnswerMessage, int64(EngineerMessageDeliveryDeadline/time.Second), string(control.EngineerMessageQueued))
	if err != nil {
		return fmt.Errorf("backfill engineer message deadlines: %w", err)
	}
	// Upgrade queued reviews too. Never revive a canceled or terminal message.
	_, err = s.db.ExecContext(ctx, `UPDATE engineer_messages SET expires_at=0 WHERE state='queued' AND expires_at<>0 AND `+ownerAnswerMessage)
	return err
}

// RequeueStaleDeliveringTaskCallbacks releases result callbacks whose delivery
// attempt produced no outcome (for example a launch that never reported back).
// The attempt may have reached the recipient, so the retry keeps its bound
// target and is marked uncertain. It returns the released message ids so the
// host can forget any in-flight bookkeeping for them.
func (s *Store) RequeueStaleDeliveringTaskCallbacks(ctx context.Context, olderThan time.Time) ([]string, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store unavailable")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id FROM engineer_messages WHERE state = ? AND updated_at < ? AND (agent_task_id <> '' OR `+ownerAnswerMessage+`)`,
		string(control.EngineerMessageDelivering), olderThan.Unix())
	if err != nil {
		return nil, fmt.Errorf("list stale delivering callbacks: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	reason := "Delivery attempt produced no outcome; retrying."
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE engineer_messages SET state = ?, last_error = ?, updated_at = ?, submission_uncertain = 1
			WHERE id = ? AND state = ?`, string(control.EngineerMessageQueued), reason, now, id, string(control.EngineerMessageDelivering)); err != nil {
			return nil, fmt.Errorf("requeue stale callback: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE agent_tasks SET result_delivery_error = ?, updated_at = ?
			WHERE result_message_id = ? AND result_delivered_at IS NULL`, model.AgentTaskDeliveryWaitingPrefix+reason, now, id); err != nil {
			return nil, fmt.Errorf("record stale callback state: %w", err)
		}
	}
	// A succession may have finished while an answer was in flight. Unlike
	// unrelated prompts this is a pointer to a single immutable answer.
	// Follow only completed hops. An incomplete successor stays out of the poll.
	for range engineerSuccessionMaxHops {
		result, err := tx.ExecContext(ctx, `UPDATE engineer_messages
			SET provider=ss.successor_provider,target_session_id=ss.successor_session_id,submission_uncertain=1,
				last_error='Handoff after possible submission. Verify prior action before continuing.'
			FROM engineer_session_successions ss WHERE engineer_messages.state='queued' AND `+ownerAnswerMessage+`
				AND ss.project_path=engineer_messages.project_path AND ss.provider=engineer_messages.provider
				AND ss.session_id=engineer_messages.target_session_id AND ss.successor_session_id<>''`)
		if err != nil {
			return nil, err
		}
		if n, err := result.RowsAffected(); err != nil {
			return nil, err
		} else if n == 0 {
			break
		}
	}
	return ids, tx.Commit()
}

func (s *Store) ClaimEngineerMessage(ctx context.Context, id, targetSessionID string) (control.EngineerMessage, bool, error) {
	return s.claimEngineerMessageAt(ctx, id, targetSessionID, time.Now())
}

func (s *Store) claimEngineerMessageAt(ctx context.Context, id, targetSessionID string, now time.Time) (control.EngineerMessage, bool, error) {
	if s == nil || s.db == nil {
		return control.EngineerMessage{}, false, errors.New("store unavailable")
	}
	id = strings.TrimSpace(id)
	targetSessionID = strings.TrimSpace(targetSessionID)
	if id == "" {
		return control.EngineerMessage{}, false, errors.New("engineer message id is required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.EngineerMessage{}, false, err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `
		UPDATE engineer_messages
		SET state = ?,
			target_session_id = CASE WHEN target_session_id = '' THEN ? ELSE target_session_id END,
			attempt_count = attempt_count + 1,
			last_error = '',
			updated_at = ?
		WHERE id = ? AND state = ? AND (follow_current_session = 0 OR ? <> '') AND deliver_at <= ?
		  AND (expires_at = 0 OR expires_at >= ?) AND `+engineerMessageTargetNotReplaced+`
	`, string(control.EngineerMessageDelivering), targetSessionID, now.Unix(), id, string(control.EngineerMessageQueued), targetSessionID, now.Unix(), now.Unix())
	if err != nil {
		return control.EngineerMessage{}, false, fmt.Errorf("claim engineer message: %w", err)
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return control.EngineerMessage{}, false, err
	}
	if changed != 1 {
		return control.EngineerMessage{}, false, nil
	}
	message, err := scanEngineerMessage(tx.QueryRowContext(ctx, engineerMessageSelect+` WHERE id = ?`, id))
	if err != nil {
		return control.EngineerMessage{}, false, err
	}
	if err := checkExactMessageAuthorization(ctx, tx, message); err != nil {
		return message, false, err
	}
	if err := tx.Commit(); err != nil {
		return control.EngineerMessage{}, false, err
	}
	return message, true, nil
}

func (s *Store) RecordEngineerMessageState(
	ctx context.Context,
	id string,
	state control.EngineerMessageState,
	targetSessionID string,
	statusText string,
	stateErr error,
) (control.EngineerMessage, error) {
	return s.recordEngineerMessageState(ctx, id, state, targetSessionID, statusText, stateErr, "", false)
}

// RecordEngineerMessageWaiting persists both the running receipt and a single
// exact-caller notice per waiting reason, in the same transaction.
func (s *Store) RecordEngineerMessageWaiting(ctx context.Context, id, reason, status string) (control.EngineerMessage, error) {
	return s.recordEngineerMessageState(ctx, id, control.EngineerMessageQueued, "", status, nil, reason, false)
}

func (s *Store) recordEngineerMessageState(ctx context.Context, id string, state control.EngineerMessageState, targetSessionID, statusText string, stateErr error, waitingReason string, queuedOnly bool) (control.EngineerMessage, error) {
	if s == nil || s.db == nil {
		return control.EngineerMessage{}, errors.New("store unavailable")
	}
	id = strings.TrimSpace(id)
	targetSessionID = strings.TrimSpace(targetSessionID)
	statusText = strings.TrimSpace(statusText)
	if id == "" {
		return control.EngineerMessage{}, errors.New("engineer message id is required")
	}
	switch state {
	case control.EngineerMessageQueued, control.EngineerMessageDelivered, control.EngineerMessageFailed:
	default:
		return control.EngineerMessage{}, fmt.Errorf("unsupported engineer message state: %s", state)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.EngineerMessage{}, err
	}
	defer tx.Rollback()
	current, err := scanEngineerMessage(tx.QueryRowContext(ctx, engineerMessageSelect+` WHERE id = ?`, id))
	if err != nil {
		return control.EngineerMessage{}, err
	}
	if current.State.Terminal() || (queuedOnly && current.State != control.EngineerMessageQueued) {
		return current, nil
	}
	if current.OwnerAnswer() && state.Terminal() && !errors.Is(stateErr, ErrExactMessagePermissionEnded) {
		var pending, replaced bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM owner_cards WHERE message_id=? AND closed_at=0 AND answered_at>0),
			NOT `+engineerMessageTargetNotReplaced+` FROM engineer_messages WHERE id=?`, id, id).Scan(&pending, &replaced); err != nil {
			return control.EngineerMessage{}, err
		}
		if pending && (state == control.EngineerMessageFailed || replaced) {
			state, targetSessionID = control.EngineerMessageQueued, current.TargetSessionID
			current.SubmissionUncertain = true
		}
	}
	now := time.Now()
	errText := ""
	if stateErr != nil {
		errText = strings.TrimSpace(stateErr.Error())
	}
	if waitingReason != "" {
		errText = statusText
	}
	var deliveredAt any
	if state == control.EngineerMessageDelivered {
		deliveredAt = now.Unix()
	}
	// Only the host's proven pre-submission refusal may release a current-session
	// binding. Interrupted/uncertain submissions keep their recipient on retry.
	clearTarget := (current.FollowCurrentSession || current.SessionMode == control.SessionModeStartIfClosed) &&
		!current.SubmissionUncertain && state == control.EngineerMessageQueued && targetSessionID == ""
	_, err = tx.ExecContext(ctx, `
		UPDATE engineer_messages
		SET state = ?, submission_uncertain = ?,
			target_session_id = CASE WHEN ? THEN '' WHEN ? <> '' THEN ? ELSE target_session_id END,
			last_error = ?, updated_at = ?, delivered_at = ?
		WHERE id = ?
	`, string(state), current.SubmissionUncertain, clearTarget, targetSessionID, targetSessionID, errText, now.Unix(), deliveredAt, id)
	if err != nil {
		return control.EngineerMessage{}, fmt.Errorf("record engineer message state: %w", err)
	}
	if errors.Is(stateErr, errManagerOccurrenceMissed) {
		if _, err := tx.ExecContext(ctx, "UPDATE manager_schedule_runs SET outcome='missed' WHERE message_id=?", id); err != nil {
			return control.EngineerMessage{}, err
		}
	}
	current.State = state
	if clearTarget || targetSessionID != "" {
		current.TargetSessionID = targetSessionID
	}
	if state == control.EngineerMessageDelivered {
		if err := armEngineerDispatchForDelivery(ctx, tx, current, now); err != nil {
			return control.EngineerMessage{}, err
		}
	}
	if state == control.EngineerMessageFailed || waitingReason != "" {
		kind := waitingReason
		if state == control.EngineerMessageFailed {
			kind = "failed"
		}
		if err := recordEngineerMessageNotice(ctx, tx, current, kind, firstNonEmptyString(statusText, errText), now); err != nil {
			return control.EngineerMessage{}, err
		}
	}
	receipt := control.EngineerMessageReceipt{
		MessageID:       current.ID,
		State:           state,
		Provider:        current.Provider,
		ProjectPath:     current.ProjectPath,
		TargetSessionID: current.TargetSessionID,
		Status:          statusText,
		ExpiresAt:       current.ExpiresAt,
	}
	resultJSON, _ := json.Marshal(map[string]any{
		"status":   statusText,
		"delivery": receipt,
	})
	if current.OperationID != "" {
		operationStatus := control.OperationRunning
		var completedAt any
		switch state {
		case control.EngineerMessageDelivered:
			operationStatus = control.OperationCompleted
			completedAt = now.Unix()
		case control.EngineerMessageFailed:
			operationStatus = control.OperationFailed
			completedAt = now.Unix()
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE control_operations
			SET status = ?, confirmed = 1,
				confirmation_by = CASE WHEN confirmation_by = '' THEN 'operator' ELSE confirmation_by END,
				result_json = ?, error = ?, updated_at = ?,
				started_at = COALESCE(started_at, ?), completed_at = ?
			WHERE id = ? AND status NOT IN (?, ?, ?)
		`, string(operationStatus), string(resultJSON), errText, now.Unix(), now.Unix(), completedAt,
			current.OperationID, string(control.OperationCompleted), string(control.OperationFailed), string(control.OperationCanceled))
		if err != nil {
			return control.EngineerMessage{}, fmt.Errorf("record engineer message operation state: %w", err)
		}
	}
	if strings.TrimSpace(current.AgentTaskID) != "" {
		deliveryError := ""
		switch state {
		case control.EngineerMessageFailed:
			deliveryError = firstNonEmptyString(errText, statusText, "result callback delivery failed")
		case control.EngineerMessageQueued:
			// A requeued callback is pending, not lost; say why it has not landed.
			if reason := firstNonEmptyString(statusText, errText); reason != "" {
				deliveryError = model.AgentTaskDeliveryWaitingPrefix + reason
			}
		}
		var deliveredAt any
		if state == control.EngineerMessageDelivered {
			deliveredAt = now.Unix()
		}
		_, err = tx.ExecContext(ctx, `
			UPDATE agent_tasks
			SET result_delivered_at = CASE
					WHEN ? IS NOT NULL THEN COALESCE(result_delivered_at, ?)
					ELSE result_delivered_at
				END,
				result_delivery_error = ?, updated_at = ?
			WHERE id = ? AND result_message_id = ?
		`, deliveredAt, deliveredAt, deliveryError, now.Unix(), current.AgentTaskID, current.ID)
		if err != nil {
			return control.EngineerMessage{}, fmt.Errorf("record agent task result delivery state: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return control.EngineerMessage{}, err
	}
	return s.GetEngineerMessage(ctx, id)
}

type engineerMessageScanner interface {
	Scan(dest ...any) error
}

func scanEngineerMessage(scanner engineerMessageScanner) (control.EngineerMessage, error) {
	var (
		selectionJSON                    string
		message                          control.EngineerMessage
		provider, sessionMode, state     string
		reveal, followCurrent, uncertain int
		createdAt, updatedAt             int64
		deliveredAt                      sql.NullInt64
		deliverAt, expiresAt             int64
		unattendedJSON                   string
		managerSpec                      sql.NullString
	)
	if err := scanner.Scan(
		&message.ID,
		&message.OperationID,
		&message.AgentTaskID,
		&message.AgentTaskRevision,
		&message.ProjectPath,
		&provider,
		&sessionMode,
		&message.RequestedTargetSessionID,
		&message.TargetSessionID,
		&followCurrent,
		&uncertain,
		&message.Prompt,
		&reveal,
		&message.TodoID,
		&message.TodoLabel,
		&message.TodoText,
		&state,
		&message.AttemptCount,
		&message.LastError,
		&createdAt,
		&updatedAt,
		&deliveredAt,
		&selectionJSON,
		&deliverAt,
		&expiresAt,
		&unattendedJSON,
		&message.CompletionSender,
		&message.CompletionStatus,
		&managerSpec,
		&message.WorkerControlKey,
	); err != nil {
		return control.EngineerMessage{}, err
	}
	if managerSpec.Valid {
		var schedule control.ManagerScheduleInput
		if err := json.Unmarshal([]byte(managerSpec.String), &schedule); err != nil {
			return control.EngineerMessage{}, err
		}
		message.ManagerRole, message.ManagerAutoResume = schedule.Role, schedule.AutoResume
	}
	if err := json.Unmarshal([]byte(selectionJSON), &message.EngineerModelSelection); err != nil {
		return control.EngineerMessage{}, err
	}
	message.Provider = control.NormalizeProvider(provider)
	message.SessionMode = control.NormalizeSessionMode(sessionMode)
	message.State = control.EngineerMessageState(state)
	message.Reveal = reveal != 0
	message.FollowCurrentSession = followCurrent != 0
	message.SubmissionUncertain = uncertain != 0
	message.CreatedAt = time.Unix(createdAt, 0)
	message.UpdatedAt = time.Unix(updatedAt, 0)
	if deliverAt > 0 {
		message.DeliverAt = time.Unix(deliverAt, 0)
	}
	if expiresAt > 0 {
		message.ExpiresAt = time.Unix(expiresAt, 0)
	}
	if strings.TrimSpace(unattendedJSON) != "" {
		var grant control.UnattendedGrant
		if err := json.Unmarshal([]byte(unattendedJSON), &grant); err != nil {
			return control.EngineerMessage{}, err
		}
		message.Unattended = &grant
	}
	if deliveredAt.Valid {
		message.DeliveredAt = time.Unix(deliveredAt.Int64, 0)
	}
	return message, nil
}

// ListScheduledEngineerMessages returns wakeups that have not been delivered,
// soonest first, including due ones still waiting for their session.
func (s *Store) ListScheduledEngineerMessages(ctx context.Context, limit int) ([]control.EngineerMessage, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store unavailable")
	}
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, engineerMessageSelect+`
		WHERE state IN (?, ?) AND deliver_at > 0 AND operation_id NOT LIKE 'manager-check:%'
		ORDER BY deliver_at ASC, id ASC LIMIT ?
	`, string(control.EngineerMessageQueued), string(control.EngineerMessageDelivering), limit)
	if err != nil {
		return nil, fmt.Errorf("list scheduled engineer messages: %w", err)
	}
	defer rows.Close()
	var messages []control.EngineerMessage
	for rows.Next() {
		message, err := scanEngineerMessage(rows)
		if err != nil {
			return nil, err
		}
		messages = append(messages, message)
	}
	return messages, rows.Err()
}

// ExpireOverdueEngineerMessages fails queued handoffs after their delivery
// deadline, including scheduled wakeups outside their grace window.
func (s *Store) ExpireOverdueEngineerMessages(ctx context.Context, now time.Time) ([]control.EngineerMessage, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store unavailable")
	}
	rows, err := s.db.QueryContext(ctx, engineerMessageSelect+`
		WHERE state = ? AND ((expires_at > 0 AND expires_at < ?) OR EXISTS (
			SELECT 1 FROM exact_message_authorizations a
			LEFT JOIN control_permissions p ON p.id=a.permission_id
			WHERE a.operation_id=engineer_messages.operation_id AND (p.id IS NULL OR p.expires_at<=?)
		))
		ORDER BY deliver_at ASC, id ASC LIMIT 32
	`, string(control.EngineerMessageQueued), now.Unix(), now.Unix())
	if err != nil {
		return nil, fmt.Errorf("list overdue engineer messages: %w", err)
	}
	var overdue []control.EngineerMessage
	for rows.Next() {
		message, err := scanEngineerMessage(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		overdue = append(overdue, message)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	var expired []control.EngineerMessage
	for _, message := range overdue {
		reason := fmt.Sprintf("Missed wakeup: scheduled for %s and not delivered by %s.",
			message.DeliverAt.Format(time.RFC3339), message.ExpiresAt.Format(time.RFC3339))
		if !message.Scheduled() {
			reason = fmt.Sprintf("Engineer message delivery deadline exceeded: queued at %s and not delivered by %s.", message.CreatedAt.Format(time.RFC3339), message.ExpiresAt.Format(time.RFC3339))
		}
		if message.ExpiresAt.IsZero() || !message.ExpiresAt.Before(now) {
			reason = ErrExactMessagePermissionEnded.Error()
		}
		stateErr := errors.New(reason)
		if control.IsManagerOccurrence(message.OperationID) {
			stateErr = fmt.Errorf("%s: %w", reason, errManagerOccurrenceMissed)
		}
		updated, err := s.recordEngineerMessageState(ctx, message.ID, control.EngineerMessageFailed, "", reason, stateErr, "", true)
		if err != nil {
			return expired, err
		}
		if updated.State == control.EngineerMessageFailed {
			expired = append(expired, updated)
		}
	}
	return expired, nil
}

// CancelScheduledEngineerMessage withdraws a wakeup that has not started
// delivery. It reports false when the wakeup was already claimed or settled.
func (s *Store) CancelScheduledEngineerMessage(ctx context.Context, id string) (control.EngineerMessage, bool, error) {
	if s == nil || s.db == nil {
		return control.EngineerMessage{}, false, errors.New("store unavailable")
	}
	message, err := s.GetEngineerMessage(ctx, strings.TrimSpace(id))
	if err != nil {
		return control.EngineerMessage{}, false, err
	}
	if !message.Scheduled() || message.State != control.EngineerMessageQueued || control.IsManagerOccurrence(message.OperationID) {
		return message, false, nil
	}
	reason := "Wakeup canceled by the operator."
	updated, err := s.RecordEngineerMessageState(ctx, message.ID, control.EngineerMessageFailed, "", reason, errors.New(reason))
	if err != nil {
		return message, false, err
	}
	return updated, updated.State == control.EngineerMessageFailed, nil
}
