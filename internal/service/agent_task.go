package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lcroom/internal/appfs"
	"lcroom/internal/control"
	"lcroom/internal/model"
)

const (
	agentTaskWorkspacePrefix  = "lcroom-agent-task-"
	trashedAgentTaskRetention = 7 * 24 * time.Hour
)

func (s *Service) CreateAgentTask(ctx context.Context, input model.CreateAgentTaskInput) (model.AgentTask, error) {
	input.Kind = model.NormalizeAgentTaskKind(input.Kind)
	if input.Workflow.Enabled {
		input.Workflow = model.AgentTaskWorkflow{Enabled: true, Phase: "queued"}
	}
	if input.Repository.Write {
		root := firstNonEmpty(input.OriginWorktreePath, input.OriginProjectPath)
		if root == "" {
			return model.AgentTask{}, fmt.Errorf("repository_write requires an affiliated project or worktree")
		}
		input.Repository = model.AgentTaskRepository{Write: true, Root: canonicalRepositoryPath(root), State: "pending"}
	}
	createdWorkspace := ""
	origin := firstNonEmpty(input.OriginWorktreePath, input.OriginProjectPath)
	if origin != "" && input.WorkspacePath != "" && repositoryPathsOverlap(origin, input.WorkspacePath) {
		return model.AgentTask{}, fmt.Errorf("agent task workspace must be separate from the caller's checkout %s", origin)
	}
	if input.WorkspacePath == "" && agentTaskNeedsWorkspace(input.Kind) {
		if repositoryPathContains(origin, appfs.InternalWorkspaceRoot(s.cfg.DataDir)) {
			return model.AgentTask{}, fmt.Errorf("agent task data directory must be outside the caller's checkout %s", origin)
		}
		workspace, err := appfs.CreateInternalWorkspace(s.cfg.DataDir, agentTaskWorkspacePrefix)
		if err != nil {
			return model.AgentTask{}, err
		}
		input.WorkspacePath = workspace
		createdWorkspace = workspace
	}
	if createdWorkspace != "" && repositoryPathsOverlap(origin, createdWorkspace) {
		_ = os.RemoveAll(createdWorkspace)
		return model.AgentTask{}, fmt.Errorf("agent task data directory must be outside the caller's checkout %s", origin)
	}
	// Session-created tasks get a checkout of their own, including nested tasks.
	// Host-created repair tasks keep their explicit repository lease contract.
	if createdWorkspace != "" && origin != "" && (input.OriginSessionKey != "" || input.OriginSessionID != "" || input.ParentTaskID != "") {
		if _, err := os.Stat(filepath.Join(origin, ".git")); err == nil {
			if err := s.prepareAgentTaskCheckout(ctx, origin, &input); err != nil {
				_ = s.removeAgentTaskWorkspace(context.Background(), input.WorkspacePath, origin)
				return model.AgentTask{}, err
			}
		} else if os.IsNotExist(err) && !input.Repository.Write {
			input.Repository = model.AgentTaskRepository{Isolated: true, Root: canonicalRepositoryPath(input.WorkspacePath), State: "isolated"}
		} else {
			_ = os.RemoveAll(createdWorkspace)
			return model.AgentTask{}, fmt.Errorf("cannot prepare isolated repository task from %s: %w", origin, err)
		}
	}
	task, err := s.store.CreateAgentTask(ctx, input)
	if err != nil {
		if createdWorkspace != "" {
			_ = s.removeAgentTaskWorkspace(context.Background(), createdWorkspace, origin)
		}
		return model.AgentTask{}, err
	}
	if input.CategoryID != "" {
		if err := s.store.SetResourceCategory(ctx, model.CategoryResourceAgentTask, task.ID, input.CategoryID); err != nil {
			_ = s.store.DeleteAgentTask(ctx, task.ID)
			if createdWorkspace != "" {
				_ = s.removeAgentTaskWorkspace(context.Background(), createdWorkspace, origin)
			}
			return model.AgentTask{}, err
		}
		task, err = s.store.GetAgentTask(ctx, task.ID)
		if err != nil {
			return model.AgentTask{}, err
		}
	}
	return s.refreshAgentTaskWorkspace(ctx, task), nil
}

func (s *Service) ListOpenAgentTasks(ctx context.Context, limit int) ([]model.AgentTask, error) {
	if _, err := s.PurgeExpiredAgentTasks(ctx, time.Now()); err != nil {
		// One failed Trash deletion must not hide unrelated live tasks.
		log.Printf("WARN service: purge expired agent tasks: %v", err)
	}
	tasks, err := s.ListPersistedOpenAgentTasks(ctx, limit)
	if err != nil {
		return nil, err
	}
	expired, err := s.store.ListExpiredAgentTasks(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	// Failed or blocked cleanup belongs on the owning task, never on a second
	// anonymous worktree row. Normal retention stays out of the dashboard.
	tasks = append(tasks, expired...)
	s.repositoryMu.Lock()
	engineers := s.repositoryEngineers
	s.repositoryMu.Unlock()
	if engineers != nil {
		snapshots := engineers()
		for _, task := range tasks {
			for _, snapshot := range snapshots {
				if agentTaskWorkerMatches(task, snapshot) {
					at := snapshot.LastActivityAt
					if snapshot.LastBusyActivityAt.After(at) {
						at = snapshot.LastBusyActivityAt
					}
					exited := snapshot.Closed || (snapshot.LatestTurnStateKnown && snapshot.LatestTurnCompleted && !agentTaskEngineerActive(snapshot))
					if err := s.store.RecordAgentTaskActivity(ctx, task.ID, snapshot.ThreadID, at, exited); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	for i, task := range tasks {
		if task.Status == model.AgentTaskStatusArchived {
			tasks[i] = s.withAgentTaskCleanupError(task)
			continue
		}
		if task.Workflow.Enabled && task.Workflow.Phase == "submitted" {
			if updated, err := s.settleStructuredTask(ctx, task); err == nil {
				tasks[i] = updated
			}
		}
		updated, _ := s.QueueAgentTaskResultCallback(ctx, task.ID)
		if strings.TrimSpace(updated.ID) != "" {
			tasks[i] = updated
		}
		tasks[i] = s.refreshAgentTaskWorkspace(ctx, tasks[i])
	}
	return tasks, nil
}

// ListPersistedOpenAgentTasks reads the dashboard's saved task rows without
// inspecting workspaces, reconciling live workers, or running Trash retention.
func (s *Service) ListPersistedOpenAgentTasks(ctx context.Context, limit int) ([]model.AgentTask, error) {
	return s.store.ListAgentTasks(ctx, model.AgentTaskFilter{
		Statuses: []model.AgentTaskStatus{
			model.AgentTaskStatusActive,
			model.AgentTaskStatusWaiting,
			model.AgentTaskStatusNeedsOwner,
			model.AgentTaskStatusCompleted,
		},
		Limit: limit,
	})
}

func (s *Service) PurgeExpiredAgentTasks(ctx context.Context, now time.Time) (int, error) {
	tasks, err := s.store.ListExpiredAgentTasks(ctx, now)
	if err != nil {
		return 0, err
	}
	managedRoots := []string{appfs.InternalWorkspaceRoot(s.cfg.DataDir)}
	purged := 0
	var failures []error
	for _, task := range tasks {
		// Retention must not remove the workspace of a retained write owner,
		// including records recovered after an interrupted lifecycle update.
		if task.Repository.State == "held" {
			s.agentTaskCleanupErrors.Store(task.ID, "Cleanup blocked: task still holds write ownership")
			continue
		}
		workspace := strings.TrimSpace(task.WorkspacePath)
		if workspace != "" && appfs.IsManagedInternalPath(workspace, managedRoots) {
			if err := s.removeAgentTaskWorkspace(ctx, workspace, firstNonEmpty(task.OriginProjectPath, task.OriginWorktreePath)); err != nil {
				s.agentTaskCleanupErrors.Store(task.ID, err.Error())
				failures = append(failures, fmt.Errorf("%s: %w", agentTaskInspectionTitle(task), err))
				continue
			}
		}
		if err := s.store.DeleteAgentTask(ctx, task.ID); err != nil {
			s.agentTaskCleanupErrors.Store(task.ID, err.Error())
			failures = append(failures, fmt.Errorf("%s: %w", agentTaskInspectionTitle(task), err))
			continue
		}
		s.agentTaskCleanupErrors.Delete(task.ID)
		purged++
	}
	return purged, errors.Join(failures...)
}

func (s *Service) withAgentTaskCleanupError(task model.AgentTask) model.AgentTask {
	if problem, ok := s.agentTaskCleanupErrors.Load(task.ID); ok {
		task.CleanupError = problem.(string)
	}
	return task
}

// ListAgentTaskTrash is read-only. Opening Trash never triggers deletion or a
// status read of every retained checkout.
func (s *Service) ListAgentTaskTrash(ctx context.Context) ([]model.AgentTask, error) {
	tasks, err := s.store.ListAgentTasks(ctx, model.AgentTaskFilter{Statuses: []model.AgentTaskStatus{model.AgentTaskStatusArchived}})
	for i := range tasks {
		tasks[i] = s.withAgentTaskCleanupError(tasks[i])
	}
	return tasks, err
}

func (s *Service) GetAgentTask(ctx context.Context, taskID string) (model.AgentTask, error) {
	task, err := s.store.GetAgentTask(ctx, taskID)
	if err != nil {
		return task, err
	}
	return s.refreshAgentTaskWorkspace(ctx, task), nil
}

// RecordAgentTaskEngineerSession retains an identity announced after launch (or
// recovered while reopening). Unlike Attach, it does not start a new task turn
// or clear review/acceptance state. A stale provider cannot replace the owner.
func (s *Service) RecordAgentTaskEngineerSession(ctx context.Context, taskID string, provider model.SessionSource, sessionID string) error {
	return s.store.RecordAgentTaskEngineerSession(ctx, taskID, provider, sessionID)
}

func (s *Service) AttachAgentTaskEngineerSession(ctx context.Context, taskID string, provider model.SessionSource, sessionID string) (model.AgentTask, error) {
	task, err := s.store.GetAgentTask(ctx, taskID)
	if err != nil {
		return model.AgentTask{}, err
	}
	provider = model.NormalizeSessionSource(provider)
	sessionID = strings.TrimSpace(sessionID)
	resources := append([]model.AgentTaskResource(nil), task.Resources...)
	replaced := false
	for i, resource := range resources {
		if model.NormalizeAgentTaskResourceKind(resource.Kind) != model.AgentTaskResourceEngineerSession {
			continue
		}
		if model.NormalizeSessionSource(resource.Provider) == provider {
			resources[i].SessionID = sessionID
			resources[i].Provider = provider
			replaced = true
			break
		}
	}
	if !replaced && sessionID != "" {
		resources = append(resources, model.AgentTaskResource{
			Kind:      model.AgentTaskResourceEngineerSession,
			Provider:  provider,
			SessionID: sessionID,
			Label:     "current engineer session",
		})
	}
	status := model.AgentTaskStatusActive
	empty := ""
	zeroTime := time.Time{}
	return s.store.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{
		ID:                  taskID,
		Status:              &status,
		Provider:            &provider,
		SessionID:           &sessionID,
		ResultMessageID:     &empty,
		ResultReadyAt:       &zeroTime,
		ResultDeliveredAt:   &zeroTime,
		ResultDeliveryError: &empty,
		ResultConsumedAt:    &zeroTime,
		ResultConsumedBy:    &empty,
		Resources:           resources,
		ReplaceResources:    true,
		Touch:               true,
	})
}

func (s *Service) CompleteAgentTask(ctx context.Context, taskID, summary string) (model.AgentTask, error) {
	if task, err := s.store.GetAgentTask(ctx, taskID); err != nil {
		return task, err
	} else if task.Workflow.Enabled && task.Workflow.Phase != "completed" {
		return task, fmt.Errorf("structured task requires agent_task.review_result with the current revision before completion")
	}
	if err := s.ReleaseTaskRepository(ctx, taskID); err != nil {
		task, _ := s.store.GetAgentTask(ctx, taskID)
		return task, err
	}
	status := model.AgentTaskStatusCompleted
	completedAt := time.Now()
	zeroTime := time.Time{}
	summary = strings.TrimSpace(summary)
	input := model.UpdateAgentTaskInput{
		ID:          taskID,
		Status:      &status,
		Summary:     &summary,
		ExpiresAt:   &zeroTime,
		CompletedAt: &completedAt,
		Touch:       true,
	}
	if task, err := s.store.GetAgentTask(ctx, taskID); err == nil && !task.ResultReadyAt.IsZero() && task.ResultConsumedAt.IsZero() {
		consumedBy := "operator"
		input.ResultConsumedAt = &completedAt
		input.ResultConsumedBy = &consumedBy
	}
	return s.store.UpdateAgentTask(ctx, input)
}

func (s *Service) MarkAgentTaskReadyForReview(ctx context.Context, taskID, summary string) (model.AgentTask, error) {
	task, err := s.store.GetAgentTask(ctx, taskID)
	if err != nil {
		return task, err
	}
	if task.Workflow.Enabled {
		return s.settleStructuredTask(ctx, task)
	}
	if err := s.ReleaseTaskRepository(ctx, taskID); err != nil {
		task, _ := s.store.GetAgentTask(ctx, taskID)
		return task, err
	}
	status := model.AgentTaskStatusWaiting
	block, err := s.store.SessionHumanBlock(ctx, task.WorkspacePath, string(task.Provider), task.SessionID, task.Workflow.WorkerKey, "")
	if err != nil {
		return task, err
	}
	if block != nil {
		status = model.AgentTaskStatusNeedsOwner
		summary = block.Notice()
	}
	readyAt := time.Now()
	summary = strings.TrimSpace(summary)
	return s.store.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{
		ID:            taskID,
		Status:        &status,
		Summary:       &summary,
		ResultReadyAt: &readyAt,
		Touch:         true,
	})
}

func (s *Service) QueueAgentTaskResultCallback(ctx context.Context, taskID string) (model.AgentTask, error) {
	task, err := s.store.GetAgentTask(ctx, taskID)
	if err != nil {
		return model.AgentTask{}, err
	}
	// A worker that ended without any structured result still owes its caller a
	// notice: nothing else would ever tell them the run needs a resume.
	unclassified := task.Workflow.Enabled && (task.ReviewState() == "unclassified" || task.Status == model.AgentTaskStatusNeedsOwner)
	if task.Workflow.Enabled && (!task.Workflow.Handoff || task.Workflow.CallerStopped || task.Workflow.Phase == "canceled" || (task.Workflow.Result == nil && !unclassified) || task.Workflow.Review != nil) {
		return task, nil
	}
	provider := agentTaskResultCallbackProvider(task.OriginProvider)
	projectPath := firstNonEmpty(task.OriginWorktreePath, task.OriginProjectPath)
	if (task.ResultReadyAt.IsZero() && !unclassified) || !task.ResultConsumedAt.IsZero() || strings.TrimSpace(task.ResultMessageID) != "" ||
		provider == "" || strings.TrimSpace(projectPath) == "" {
		return task, nil
	}
	task, err = s.store.ResolveAgentTaskCaller(ctx, task)
	if err != nil {
		return task, err
	}
	if strings.TrimSpace(task.OriginSessionID) == "" {
		if task.OriginSessionKey == "" {
			return task, nil
		}
		problem := "Waiting for the originating engineer's provider session identity; callback has not been sent."
		if task.ResultDeliveryError == problem {
			return task, nil
		}
		return s.store.RecordAgentTaskCallerPending(ctx, task, problem)
	}
	operationID := fmt.Sprintf("agent-task-result:%s:%d", strings.TrimSpace(task.ID), task.ResultReadyAt.Unix())
	revision := int64(0)
	if task.Workflow.Enabled {
		revision = task.Workflow.RunID
		operationID = fmt.Sprintf("agent-task-review:%s:%d", task.ID, revision)
	}
	message := control.EngineerMessage{
		AgentTaskRevision: revision,
		OperationID:       operationID,
		AgentTaskID:       task.ID,
		ProjectPath:       projectPath,
		Provider:          provider,
		SessionMode:       control.SessionModeResumeOrNew,
		TargetSessionID:   task.OriginSessionID,
		Prompt:            agentTaskResultCallbackPrompt(task),
		State:             control.EngineerMessageQueued,
	}
	if _, err := s.store.CreateEngineerMessage(ctx, message); err != nil {
		deliveryError := err.Error()
		updated, updateErr := s.store.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{
			ID:                  task.ID,
			ResultDeliveryError: &deliveryError,
			Touch:               true,
		})
		if updateErr != nil {
			return task, fmt.Errorf("queue result callback: %v; persist callback failure: %w", err, updateErr)
		}
		return updated, fmt.Errorf("queue result callback: %w", err)
	}
	if strings.TrimSpace(task.ResultDeliveryError) != "" {
		empty := ""
		return s.store.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{
			ID:                  task.ID,
			ResultDeliveryError: &empty,
			Touch:               true,
		})
	}
	return s.store.GetAgentTask(ctx, task.ID)
}

func agentTaskResultCallbackProvider(source model.SessionSource) control.Provider {
	switch model.NormalizeSessionSource(source) {
	case model.SessionSourceCodex:
		return control.ProviderCodex
	case model.SessionSourceOpenCode:
		return control.ProviderOpenCode
	case model.SessionSourceClaudeCode:
		return control.ProviderClaudeCode
	case model.SessionSourceLCAgent:
		return control.ProviderLCAgent
	default:
		return ""
	}
}

func agentTaskResultCallbackPrompt(task model.AgentTask) string {
	if task.Status == model.AgentTaskStatusNeedsOwner {
		return fmt.Sprintf("%s\nDelegated task %s (%s) requires owner action. Relay this block to your caller.", task.Summary, task.ID, task.Title)
	}
	if task.Workflow.Enabled && task.Workflow.Result == nil {
		return fmt.Sprintf("Delegated task %s (%s) run %d ended without submitting a structured result, so there is nothing for agent_task.review_result yet. %s\nInspect work.agent_task_get (task_id) and the worker transcript. If the stop looks transient (for example the model was at capacity), offer the user to resume the same worker with agent_task.continue; it continues on the worker's existing edits, so do not clean or revert the checkout first. This notice does not authorize commits, pushes or deletion.", task.ID, task.Title, task.Workflow.RunID, strings.TrimSpace(task.Summary))
	}
	if task.Workflow.Enabled {
		return fmt.Sprintf("Delegated task %s (%s) returned revision %d with outcome %s. Inspect work.agent_task_get (task_id and result_revision), review the actual diff and independently check its evidence. Worker claims are not host verification. Record agent_task.review_result for this exact revision: accept or changes_requested, with a short summary and your checks. Acceptance keeps the task visible. After changes_requested, an explicitly authorized agent_task.continue reopens the worker on the exact edits you reviewed; leave them in place rather than reverting or cleaning the checkout, or the correction is refused until the host captures a new baseline. This notice does not authorize commits, pushes or deletion.", task.ID, task.Title, task.Workflow.RunID, task.Workflow.Result.Outcome)
	}
	lines := []string{
		"A delegated Little Control Room task you created is ready for review.",
		"Task ID: " + strings.TrimSpace(task.ID),
		"Title: " + strings.TrimSpace(task.Title),
	}
	if summary := strings.TrimSpace(task.Summary); summary != "" {
		lines = append(lines, "", "Worker result:", summary)
	}
	lines = append(lines,
		"",
		"Inspect the durable task with work.agent_task_get before relying on this summary. Verify and integrate the result in the originating project/worktree. If the result is accepted, propose agent_task.close with status completed and close_session=true; this records consumption and keeps the completed task visible until the user explicitly moves it to Trash. Use status archived only when the user explicitly wants Trash, which deletes the task record and workspace after seven days. If more work is needed, use agent_task.continue instead.",
	)
	return strings.Join(lines, "\n")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}

func (s *Service) ConsumeAgentTaskResult(ctx context.Context, taskID, consumedBy string) (model.AgentTask, error) {
	task, err := s.store.GetAgentTask(ctx, taskID)
	if err != nil {
		return model.AgentTask{}, err
	}
	if task.ResultReadyAt.IsZero() || !task.ResultConsumedAt.IsZero() {
		return task, nil
	}
	consumedAt := time.Now()
	consumedBy = strings.TrimSpace(consumedBy)
	if consumedBy == "" {
		consumedBy = "operator"
	}
	return s.store.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{
		ID:               taskID,
		ResultConsumedAt: &consumedAt,
		ResultConsumedBy: &consumedBy,
		Touch:            true,
	})
}

func (s *Service) ArchiveAgentTask(ctx context.Context, taskID string) (model.AgentTask, error) {
	if err := s.ReleaseTaskRepository(ctx, taskID); err != nil {
		task, _ := s.store.GetAgentTask(ctx, taskID)
		return task, err
	}
	task, err := s.store.GetAgentTask(ctx, taskID)
	if err != nil {
		return model.AgentTask{}, err
	}
	if err := s.store.StopStructuredTask(ctx, task, false); err != nil {
		return task, err
	}
	if _, err := s.ConsumeAgentTaskResult(ctx, taskID, "operator"); err != nil {
		return model.AgentTask{}, err
	}
	status := model.AgentTaskStatusArchived
	archivedAt := time.Now()
	expiresAt := archivedAt.Add(trashedAgentTaskRetention)
	return s.store.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{
		ID:         taskID,
		Status:     &status,
		ArchivedAt: &archivedAt,
		ExpiresAt:  &expiresAt,
		Touch:      true,
	})
}

func agentTaskNeedsWorkspace(kind model.AgentTaskKind) bool {
	switch model.NormalizeAgentTaskKind(kind) {
	case model.AgentTaskKindAgent, model.AgentTaskKindSubagent:
		return true
	default:
		return false
	}
}
