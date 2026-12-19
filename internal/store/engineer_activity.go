package store

import (
	"context"
	"strings"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

// RecordWorkerTranscriptActivity is called only after Codex returned the
// initial user item for the turn started by this mailbox delivery.
func (s *Store) RecordWorkerTranscriptActivity(ctx context.Context, message control.EngineerMessage, threadID, itemID string) (model.EngineerActivity, error) {
	if message.ID == "" || message.AgentTaskRevision <= 0 || message.AgentTaskID == "" ||
		message.Provider != control.ProviderCodex || threadID == "" || threadID != message.TargetSessionID || itemID == "" {
		return model.EngineerActivity{}, nil
	}
	task, err := s.GetAgentTask(ctx, message.AgentTaskID)
	if err != nil || !model.RoutineWorkerResult(task, message.AgentTaskRevision) {
		return model.EngineerActivity{}, err
	}
	sender := strings.Join(strings.Fields(task.Title), " ")
	if sender == "" {
		sender = "Delegated worker"
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO engineer_transcript_activity
		(project_path, thread_id, item_id, message_id, sender, status)
		SELECT project_path, target_session_id, ?, id, ?, ? FROM engineer_messages
		WHERE id = ? AND project_path = ? AND target_session_id = ? AND provider = ?
		  AND agent_task_id = ? AND agent_task_revision = ? AND state = ?
		ON CONFLICT DO NOTHING`, itemID, sender, model.EngineerActivityReadyForReview,
		message.ID, message.ProjectPath, threadID, control.ProviderCodex, task.ID,
		message.AgentTaskRevision, control.EngineerMessageDelivering)
	if err != nil {
		return model.EngineerActivity{}, err
	}
	written, err := result.RowsAffected()
	if err != nil || written != 1 {
		return model.EngineerActivity{}, err
	}
	return model.EngineerActivity{Sender: sender, Status: model.EngineerActivityReadyForReview}, nil
}

func (s *Store) WorkerTranscriptActivity(ctx context.Context, projectPath, threadID string) (map[string]model.EngineerActivity, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT item_id, sender, status FROM engineer_transcript_activity
		WHERE project_path = ? AND thread_id = ? ORDER BY rowid DESC LIMIT 1200`, projectPath, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	activity := make(map[string]model.EngineerActivity)
	for rows.Next() {
		var itemID string
		var entry model.EngineerActivity
		if err := rows.Scan(&itemID, &entry.Sender, &entry.Status); err != nil {
			return nil, err
		}
		activity[itemID] = entry
	}
	return activity, rows.Err()
}

func (s *Store) HasWorkerTranscriptActivity(ctx context.Context, messageID string) bool {
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT message_id FROM engineer_transcript_activity WHERE message_id = ?`, messageID).Scan(&id)
	return err == nil
}

// RecordCompletionTranscriptActivity links a host-classified mailbox reply
// to the exact provider item. Ordinary prompts carry no completion sender.
func (s *Store) RecordCompletionTranscriptActivity(ctx context.Context, message control.EngineerMessage, threadID, itemID string) (model.EngineerActivity, error) {
	if message.ID == "" || message.CompletionSender == "" || message.Provider != control.ProviderCodex ||
		threadID == "" || threadID != message.TargetSessionID || itemID == "" {
		return model.EngineerActivity{}, nil
	}
	activity := model.EngineerActivity{Sender: message.CompletionSender, Status: model.EngineerActivityTurnEnded}
	if message.CompletionStatus == model.EngineerActivityReportedDirectly {
		activity.Status = message.CompletionStatus
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO engineer_transcript_activity
		(project_path, thread_id, item_id, message_id, sender, status)
		SELECT project_path, target_session_id, ?, id, completion_sender, ? FROM engineer_messages
		WHERE id = ? AND project_path = ? AND target_session_id = ? AND provider = ?
		  AND completion_sender = ? AND completion_status = ? AND state = ?
		ON CONFLICT DO NOTHING`, itemID, activity.Status, message.ID, message.ProjectPath,
		threadID, control.ProviderCodex, activity.Sender, message.CompletionStatus, control.EngineerMessageDelivering)
	if err != nil {
		return model.EngineerActivity{}, err
	}
	written, err := result.RowsAffected()
	if err != nil || written != 1 {
		return model.EngineerActivity{}, err
	}
	return activity, nil
}
