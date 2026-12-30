package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/projectrun"
	"lcroom/internal/store"
)

// ConfigureAgentTaskRepositoryHost connects the UI-independent ownership service
// to live registries. Call once before the host accepts engineer input.
func (s *Service) ConfigureAgentTaskRepositoryHost(engineers func() []codexapp.Snapshot, processes func() []projectrun.Snapshot) {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	s.repositoryEngineers, s.repositoryProcesses = engineers, processes
}

func canonicalRepositoryPath(path string) string {
	if path == "" {
		return ""
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return filepath.Clean(path)
	}
	// Resolve the existing ancestor too: a not-yet-created child of a symlinked
	// checkout must not bypass ownership (including macOS /var -> /private/var).
	ancestor := absolute
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(ancestor); err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, suffix[i])
			}
			return resolved
		}
		parent := filepath.Dir(ancestor)
		if parent == ancestor {
			return absolute
		}
		suffix = append(suffix, filepath.Base(ancestor))
		ancestor = parent
	}
}

func repositoryPathsOverlap(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	a, b = canonicalRepositoryPath(a), canonicalRepositoryPath(b)
	return a == b || strings.HasPrefix(a, b+string(os.PathSeparator)) || strings.HasPrefix(b, a+string(os.PathSeparator))
}

func repositoryPathContains(root, path string) bool {
	root, path = canonicalRepositoryPath(root), canonicalRepositoryPath(path)
	return root != "" && path != "" && (root == path || strings.HasPrefix(path, root+string(os.PathSeparator)))
}

func taskRepositoryPath(task model.AgentTask) string {
	if task.Repository.Isolated {
		return task.WorkspacePath
	}
	if task.Repository.Root != "" {
		return task.Repository.Root
	}
	return firstNonEmpty(task.OriginWorktreePath, task.OriginProjectPath)
}

// TaskResumeControlKey preserves the identity of an isolated structured task's
// lease or unfinished handoff when reopening its exact provider session.
// A fresh or different conversation must go through ordinary ownership checks.
func (s *Service) TaskResumeControlKey(ctx context.Context, projectPath string, provider model.SessionSource, sessionID string) (string, error) {
	task, ok, err := s.store.AgentTaskForWorkspace(ctx, projectPath)
	if err != nil || !ok {
		return "", err
	}
	if (task.Status != model.AgentTaskStatusActive && task.Status != model.AgentTaskStatusWaiting && task.Status != model.AgentTaskStatusNeedsOwner) ||
		!task.Repository.Isolated || !task.Repository.Write ||
		!task.Workflow.Enabled || task.Workflow.WorkerKey == "" ||
		task.SessionID == "" ||
		task.SessionID != sessionID || task.Provider != provider {
		return "", nil
	}
	if task.Repository.State == "held" && task.Workflow.WorkerKey == task.Repository.SessionKey {
		return task.Repository.SessionKey, nil
	}
	if (task.Repository.State == "released" || task.Repository.State == "blocked") &&
		unfinishedTaskHandoff(task) && task.Repository.HandoffFingerprint != "" {
		// Recover identity only. BeginRepositoryTurn still checks live writers,
		// Git state and the exact fingerprint before admitting any new work.
		return task.Workflow.WorkerKey, nil
	}
	return "", nil
}

// BeginRepositoryTurn serializes admission with lease acquisition. The caller
// must hold the returned unlock until the provider has marked the turn active.
// All engine turns are conservatively write-capable; opening a transcript is not.
func (s *Service) BeginRepositoryTurn(projectPath, sessionKey string) (func(), error) {
	return s.beginRepositoryTurn(projectPath, sessionKey, false)
}

// BeginOperatorRepositoryTurn admits a direct operator follow-up on the existing
// edits in an isolated task checkout. Delegated turns still require a clean or
// explicitly reviewed baseline; both paths retain ownership and writer checks.
func (s *Service) BeginOperatorRepositoryTurn(projectPath, sessionKey string) (func(), error) {
	return s.beginRepositoryTurn(projectPath, sessionKey, true)
}

func (s *Service) beginRepositoryTurn(projectPath, sessionKey string, operator bool) (func(), error) {
	s.repositoryMu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := s.beginRepositoryTurnLocked(ctx, projectPath, sessionKey, operator, 0, "", ""); err != nil {
		s.repositoryMu.Unlock()
		return nil, err
	}
	return s.repositoryMu.Unlock, nil
}

// BeginActiveWorkerMessage serializes with task handoff like turn admission,
// but may neither acquire a lease nor advance the structured run.
func (s *Service) BeginActiveWorkerMessage(path, key string) (func(), error) {
	s.repositoryMu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	task, found, err := s.store.AgentTaskForWorkspace(ctx, path)
	if err == nil && (!found || key == "" || task.Workflow.WorkerKey != key ||
		task.Workflow.Phase != "working" || task.Workflow.RunID != 1 || task.Workflow.Result != nil ||
		task.Repository.Write && (task.Repository.State != "held" || task.Repository.SessionKey != key)) {
		err = errors.New("worker no longer holds the original run")
	}
	if err == nil {
		err = s.checkRepositoryOwner(ctx, taskRepositoryPath(task), task.ID, key)
	}
	if err != nil {
		s.repositoryMu.Unlock()
		return nil, err
	}
	return s.repositoryMu.Unlock, nil
}

// BeginConfirmedTaskTurn binds one confirmed launch to the workflow the host
// inspected. A stop or intervening result invalidates queued launches. Explicit
// continuation may start new work over an accepted, unchanged handoff; ordinary
// messages retain the review boundary.
func (s *Service) BeginConfirmedTaskTurn(expected model.AgentTask, sessionKey string, followUp bool, reviewedOperationID ...string) (func(), error) {
	firstLaunch := ""
	if !followUp {
		firstLaunch = expected.OriginOperationID
	}
	return s.beginConfirmedTaskTurn(expected, sessionKey, followUp, firstLaunch, reviewedOperationID...)
}

// BeginFirstTaskRetry passes the actual invoking operation into the first
// run transaction. Its ID is evidence only and cannot authorize the retry.
func (s *Service) BeginFirstTaskRetry(expected model.AgentTask, sessionKey, operationID string) (func(), error) {
	if !expected.Workflow.Enabled || expected.Workflow.RunID != 0 || expected.Workflow.Result != nil || expected.Workflow.Review != nil {
		return nil, errors.New("worker already started")
	}
	return s.beginConfirmedTaskTurn(expected, sessionKey, true, operationID)
}

func (s *Service) beginConfirmedTaskTurn(expected model.AgentTask, sessionKey string, followUp bool, firstLaunch string, reviewedOperationID ...string) (func(), error) {
	s.repositoryMu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	task, err := s.store.GetAgentTask(ctx, expected.ID)
	if err == nil && (task.Status == model.AgentTaskStatusArchived || task.Status != expected.Status || task.WorkspacePath != expected.WorkspacePath || !reflect.DeepEqual(task.Workflow, expected.Workflow)) {
		err = fmt.Errorf("task changed or was stopped before launch; inspect its current state before continuing")
	}
	if err == nil && len(reviewedOperationID) > 0 && reviewedOperationID[0] != "" {
		var op control.Operation
		op, err = s.store.GetControlOperation(ctx, reviewedOperationID[0])
		if err == nil && op.ConfirmationBy == control.ConfirmationAcceptedFollowUp {
			var approved model.AgentTask
			approved, err = s.store.ValidateAcceptedFollowUpLaunch(ctx, op)
			if err == nil && approved.ID != expected.ID {
				err = fmt.Errorf("the accepted follow-up targets a different task")
			}
		} else if err == nil && op.ConfirmationBy == control.ConfirmationSerialFollowUp {
			var approved model.AgentTask
			approved, err = s.store.ValidateSerialFollowUpLaunch(ctx, op)
			if err == nil && approved.ID != expected.ID {
				err = fmt.Errorf("the serial follow-up targets a different task")
			}
		} else if err == nil {
			err = s.store.ValidateReviewedCorrectionLaunch(ctx, op)
		}
		if err == nil && (expected.SessionID != task.SessionID || expected.ModelSelection != task.ModelSelection || expected.Provider != task.Provider) {
			err = fmt.Errorf("reviewed correction worker or model changed before launch")
		}
	}
	var reviewedFingerprint string
	if err == nil && len(reviewedOperationID) > 0 && reviewedOperationID[0] != "" {
		reviewedFingerprint = task.Repository.HandoffFingerprint
		if task.Workflow.Phase == "changes_requested" && task.Repository.CorrectionRevision == task.Workflow.RunID && task.Repository.CorrectionBaseline != "" {
			reviewedFingerprint = task.Repository.CorrectionBaseline
		}
	}
	var revision int64
	if err == nil && followUp && task.Workflow.Review != nil && task.Workflow.Review.Decision == "accept" && task.Workflow.Review.Revision == task.Workflow.RunID {
		revision = task.Workflow.RunID
	}
	if err == nil {
		err = s.beginRepositoryTurnLocked(ctx, task.WorkspacePath, sessionKey, false, revision, reviewedFingerprint, firstLaunch)
	}
	if err != nil {
		s.repositoryMu.Unlock()
		return nil, err
	}
	return s.repositoryMu.Unlock, nil
}

// RevokeAcceptedFollowUpPlan serializes revocation with task admission.
func (s *Service) RevokeAcceptedFollowUpPlan(ctx context.Context, origin string, id int64) error {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	return s.store.RevokeAcceptedFollowUpPlan(ctx, origin, id)
}

// RevokeAgentTaskSupervision serializes revocation with worker admission.
func (s *Service) RevokeAgentTaskSupervision(ctx context.Context, id string) (model.AgentTask, error) {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	return s.store.RevokeAgentTaskSupervision(ctx, id)
}

// CancelAgentTaskRun reads the current run under the same lock as launch
// admission, so a task-level stop cannot lose a race to the initial run starting.
func (s *Service) CancelAgentTaskRun(ctx context.Context, taskID string) (model.AgentTask, error) {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	for range 3 {
		task, err := s.store.GetAgentTask(ctx, taskID)
		if err != nil {
			return task, err
		}
		if err := s.store.StopStructuredTask(ctx, task, false); err != nil {
			if errors.Is(err, store.ErrAgentTaskRunChanged) {
				continue
			}
			return task, err
		}
		status := model.AgentTaskStatusWaiting
		return s.store.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: taskID, Status: &status})
	}
	return model.AgentTask{}, store.ErrAgentTaskRunChanged
}

// FinishAgentTaskStop records the idle handoff after the host has stopped the
// exact worker and its runtimes. This lets that worker later resume preserved
// edits at the captured boundary, without reviving automatic review.
func (s *Service) FinishAgentTaskStop(ctx context.Context, id string) error {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	task, err := s.store.GetAgentTask(ctx, id)
	if err != nil {
		return err
	}
	if task.Status != model.AgentTaskStatusWaiting || (task.Workflow.Enabled && task.Workflow.Phase != "canceled" && task.Workflow.Review == nil) {
		return fmt.Errorf("task changed before its stop handoff; inspect its current state")
	}
	if err := s.repositoryWritersIdle(ctx, taskRepositoryPath(task)); err != nil {
		return err
	}
	if err := s.releaseTaskRepositoryLocked(ctx, id); err != nil {
		return err
	}
	task, err = s.store.GetAgentTask(ctx, id)
	if err == nil && task.Workflow.Enabled && task.Workflow.Phase == "canceled" {
		_, err = s.store.FinalizeStructuredTask(ctx, task)
	}
	return err
}

func (s *Service) VerifyAgentTaskWorker(ctx context.Context, id string, snapshot codexapp.Snapshot) error {
	task, err := s.store.GetAgentTask(ctx, id)
	if err != nil {
		return err
	}
	if task.WorkspacePath != snapshot.ProjectPath || task.Provider != model.SessionSource(snapshot.Provider.Normalized()) ||
		!((task.SessionID != "" && task.SessionID == snapshot.ThreadID) ||
			(task.Repository.SessionKey != "" && task.Repository.SessionKey == snapshot.ControlSessionKey) ||
			(task.Workflow.WorkerKey != "" && task.Workflow.WorkerKey == snapshot.ControlSessionKey)) {
		return fmt.Errorf("task worker identity changed; inspect its current session before stopping")
	}
	return nil
}

// CheckAgentTaskStopped is a structured predecessor condition for replacement
// work. It does not infer relationships between prompts or stop other tasks.
func (s *Service) CheckAgentTaskStopped(ctx context.Context, id string) error {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	task, err := s.store.GetAgentTask(ctx, id)
	if err != nil {
		return err
	}
	canceled := task.Status == model.AgentTaskStatusWaiting && task.Workflow.Enabled && task.Workflow.Phase == "canceled" && task.Workflow.SupervisionRevoked
	accepted := task.Workflow.Handoff && task.Workflow.Phase == "completed" && task.Workflow.Review != nil && task.Workflow.Review.Decision == "accept" && task.Workflow.Review.Revision == task.Workflow.RunID
	legacyStopped := !task.Workflow.Enabled && task.Status == model.AgentTaskStatusWaiting
	if !(canceled || accepted || legacyStopped) || task.Repository.State == "held" {
		return fmt.Errorf("task %s has not been stopped; confirm agent_task.close with status waiting and stop_session true before creating its replacement", id)
	}
	return s.repositoryWritersIdle(ctx, taskRepositoryPath(task))
}

// BeginOperatorTaskHandoff transfers an idle isolated task to the operator's
// replacement conversation without discarding its checkout or result history.
func (s *Service) BeginOperatorTaskHandoff(projectPath string, source codexapp.Snapshot, provider model.SessionSource, sessionKey string) (func(), error) {
	s.repositoryMu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	fail := func(err error) (func(), error) {
		s.repositoryMu.Unlock()
		return nil, err
	}
	task, ok, err := s.store.AgentTaskForWorkspace(ctx, projectPath)
	if err != nil {
		return fail(err)
	}
	if !ok || !task.Repository.Isolated || task.Status == model.AgentTaskStatusArchived {
		return fail(fmt.Errorf("handoff requires an existing isolated task checkout"))
	}
	if task.SessionID == "" || task.SessionID != source.ThreadID || task.Provider != model.SessionSource(source.Provider.Normalized()) {
		return fail(fmt.Errorf("task worker changed before handoff; reopen its current session"))
	}
	if sessionKey == "" {
		return fail(fmt.Errorf("handoff requires a stable replacement session identity"))
	}
	if err := s.repositoryWritersIdle(ctx, taskRepositoryPath(task)); err != nil {
		return fail(err)
	}
	if task.Repository.State == "held" {
		if task.Repository.SessionKey != source.ControlSessionKey || source.ControlSessionKey == "" {
			return fail(fmt.Errorf("task repository belongs to another worker"))
		}
		if err := s.releaseTaskRepositoryLocked(ctx, task.ID); err != nil {
			return fail(err)
		}
	}
	if err := s.beginRepositoryTurnLocked(ctx, projectPath, sessionKey, true, 0, "", ""); err != nil {
		return fail(err)
	}
	// The replacement announces its provider thread after launch. Clear the old
	// thread now so late identity recording binds only the new worker.
	if _, err := s.AttachAgentTaskEngineerSession(ctx, task.ID, provider, ""); err != nil {
		return fail(err)
	}
	return s.repositoryMu.Unlock, nil
}

func (s *Service) beginRepositoryTurnLocked(ctx context.Context, projectPath, sessionKey string, operator bool, acceptedRevision int64, reviewedFingerprint, firstLaunch string) error {
	task, isTask, err := s.store.AgentTaskForWorkspace(ctx, projectPath)
	if err == nil {
		target := projectPath
		if isTask {
			target = taskRepositoryPath(task)
		}
		// An already open pane may have resumed under the provider thread ID.
		// Only direct input to that same busy worker can reuse the held lease.
		// Never turn the alias into a new run or a delegated message grant.
		if operator && isTask && task.Repository.State == "held" && sessionKey != task.Repository.SessionKey &&
			task.Workflow.Phase == "working" && s.store.ReconnectedTaskWorker(ctx, task, sessionKey) {
			if s.repositoryEngineers == nil {
				return errors.New("cannot verify the resumed worker")
			}
			found := false
			for _, snapshot := range s.repositoryEngineers() {
				if snapshot.ProjectPath != projectPath || snapshot.Closed {
					continue
				}
				if found || !snapshot.Busy || snapshot.ControlSessionKey != sessionKey || !agentTaskWorkerMatches(task, snapshot) {
					return errors.New("resumed worker is not the sole active session")
				}
				found = true
			}
			if !found {
				return errors.New("resumed worker is no longer active")
			}
			return s.checkRepositoryOwner(ctx, target, task.ID, task.Repository.SessionKey)
		}
		err = s.checkRepositoryOwner(ctx, target, task.ID, sessionKey)
		if err == nil && isTask && task.Repository.Write {
			err = s.acquireTaskRepository(ctx, task, sessionKey, operator && task.Repository.Isolated, acceptedRevision, reviewedFingerprint)
		}
		if err == nil && isTask && task.Workflow.Enabled {
			active := false
			if s.repositoryEngineers != nil {
				for _, snapshot := range s.repositoryEngineers() {
					if snapshot.ProjectPath == projectPath && snapshot.Busy && !snapshot.Closed {
						active = true
					}
				}
			}
			err = s.store.BeginStructuredTaskRun(ctx, task, sessionKey, active, firstLaunch)
		}
	}
	if err != nil {
		if isTask && task.Repository.Write {
			s.recordRepositoryProblem(ctx, task, err)
		}
		return err
	}
	return nil
}

func (s *Service) checkRepositoryOwner(ctx context.Context, target, taskID, sessionKey string) error {
	if repositoryPathsOverlap(s.storageCleanupPath, target) {
		return fmt.Errorf("LCR is reclaiming generated output in %s; retry when disk cleanup finishes", s.storageCleanupPath)
	}
	leases, err := s.store.AgentTaskRepositoryLeases(ctx)
	if err != nil {
		return err
	}
	for _, lease := range leases {
		if !repositoryPathsOverlap(lease.Root, target) {
			continue
		}
		if lease.TaskID == taskID && lease.SessionKey == sessionKey && sessionKey != "" {
			continue
		}
		return fmt.Errorf("repository %s is owned by task %s; stop its engineer and managed processes, then explicitly close the task to release ownership", lease.Root, lease.TaskID)
	}
	return nil
}

func (s *Service) acquireTaskRepository(ctx context.Context, task model.AgentTask, sessionKey string, allowExistingEdits bool, acceptedRevision int64, reviewedFingerprint ...string) error {
	if task.Repository.State == "held" {
		if task.Repository.SessionKey != sessionKey || sessionKey == "" {
			return fmt.Errorf("task repository lease belongs to another session; inspect and close the stopped task before continuing")
		}
		if task.Repository.Error != "" {
			repository := task.Repository
			repository.Error = ""
			_, err := s.store.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: task.ID, Repository: &repository})
			return err
		}
		return nil
	}
	if sessionKey == "" {
		return fmt.Errorf("repository write ownership requires a stable engineer control identity")
	}
	if task.Status == model.AgentTaskStatusArchived {
		return fmt.Errorf("trashed task cannot acquire repository ownership")
	}
	if err := s.repositoryWritersIdle(ctx, task.Repository.Root); err != nil {
		return err
	}
	for _, marker := range []string{"index.lock", "HEAD.lock", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply"} {
		raw, err := repositoryGit(ctx, task.Repository.Root, "rev-parse", "--git-path", marker)
		if err != nil {
			return err
		}
		path := strings.TrimSpace(string(raw))
		if !filepath.IsAbs(path) {
			path = filepath.Join(task.Repository.Root, path)
		}
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("repository has unfinished Git state %s; resolve it before delegation", marker)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	probe, err := os.CreateTemp(task.Repository.Root, ".lcr-write-check-*")
	if err != nil {
		return fmt.Errorf("repository is not writable: %w", err)
	}
	probe.Close()
	if err := os.Remove(probe.Name()); err != nil {
		return fmt.Errorf("remove write preflight probe: %w", err)
	}
	baseline, err := inspectTaskRepository(ctx, task.Repository.Root)
	if err != nil {
		return err
	}
	if len(reviewedFingerprint) > 0 && reviewedFingerprint[0] != "" && baseline.fingerprint != reviewedFingerprint[0] {
		return fmt.Errorf("checkout no longer matches the approved correction baseline for revision %d", task.Workflow.RunID)
	}
	dirtyBoundary := false
	if baseline.changes != "" {
		if !allowExistingEdits {
			boundaryErr := dirtyTaskBoundary(task, sessionKey, baseline.fingerprint)
			if acceptedRevision > 0 && acceptedRevision == task.Workflow.RunID && task.Repository.Isolated && task.Workflow.Handoff && task.Workflow.Review != nil && task.Workflow.Review.Decision == "accept" && task.Workflow.Review.Revision == acceptedRevision {
				if task.Repository.HandoffFingerprint != "" && baseline.fingerprint == task.Repository.HandoffFingerprint {
					boundaryErr = nil
				} else if reason := acceptedContentMismatch(ctx, task, baseline); reason == "" {
					// The caller committed exactly the accepted edits (merge-then-continue).
					boundaryErr = nil
				} else {
					boundaryErr = fmt.Errorf("checkout changed since accepted revision %d: %s. Committing exactly the accepted edits on %s is supported; inspect and resolve any other intervening edits before starting new work", acceptedRevision, reason, firstNonEmpty(task.Repository.BaseBranch, "the task branch"))
				}
			}
			if err := boundaryErr; err != nil {
				return err
			}
		}
		dirtyBoundary = true
	}
	repository := task.Repository
	repository.State, repository.SessionKey = "held", sessionKey
	repository.BaseHEAD, repository.BaseBranch = baseline.head, baseline.branch
	repository.HandoffFingerprint, repository.HandoffContent, repository.Changes, repository.Error = "", "", "", ""
	if !dirtyBoundary {
		// A clean start supersedes any captured dirty boundary.
		repository.CorrectionBaseline, repository.CorrectionRevision = "", 0
	}
	return s.store.AcquireAgentTaskRepository(ctx, task.ID, repository)
}

// dirtyTaskBoundary admits a reviewed correction or the same worker resuming
// an unfinished run at the exact recorded handoff. A mismatch fails visibly;
// nothing is stashed, reset or silently adopted.
func dirtyTaskBoundary(task model.AgentTask, sessionKey, observed string) error {
	dirty := fmt.Errorf("repository write preflight requires a clean checkout; preserve and resolve existing edits before continuing")
	workflow := task.Workflow
	if unfinishedTaskHandoff(task) && sameTaskWorkerIdentity(task, sessionKey) {
		if task.Repository.HandoffFingerprint == "" || observed == "" {
			return fmt.Errorf("unfinished task has no recorded repository handoff; inspect and preserve its edits before continuing")
		}
		if observed != task.Repository.HandoffFingerprint {
			return fmt.Errorf("checkout changed since the unfinished task stopped (recorded %s, found %s); inspect the intervening changes before continuing", shortFingerprint(task.Repository.HandoffFingerprint), shortFingerprint(observed))
		}
		return nil
	}
	if workflow.Enabled && workflow.Handoff && workflow.Result != nil && workflow.Review == nil {
		return fmt.Errorf("task %s submitted revision %d and is awaiting review; its checkout holds the submitted edits, so a new prompt cannot start there. Review it with agent_task.review_result (inspect work.agent_task_get with result_revision %d), then reopen the worker with agent_task.continue", task.ID, workflow.RunID, workflow.RunID)
	}
	review := task.Workflow.Review
	if workflow.Enabled && review != nil && review.Decision == "accept" && review.Revision == workflow.RunID {
		return fmt.Errorf("task %s revision %d was accepted and its checkout holds the accepted edits; use agent_task.continue to start further work on it", task.ID, workflow.RunID)
	}
	if !task.Workflow.Enabled || review == nil || review.Decision != "changes_requested" || review.Revision != task.Workflow.RunID {
		return dirty
	}
	if observed == "" {
		return dirty
	}
	if observed == task.Repository.HandoffFingerprint {
		return nil
	}
	if task.Repository.CorrectionBaseline != "" && task.Repository.CorrectionRevision == task.Workflow.RunID {
		if observed == task.Repository.CorrectionBaseline {
			return nil
		}
		return fmt.Errorf("checkout no longer matches the captured correction baseline for revision %d (expected %s, found %s); inspect the intervening changes and capture a new baseline", task.Workflow.RunID, shortFingerprint(task.Repository.CorrectionBaseline), shortFingerprint(observed))
	}
	return fmt.Errorf("checkout changed since revision %d was reviewed (reviewed %s, found %s); inspect the intervening changes and capture a correction baseline before continuing", task.Workflow.RunID, shortFingerprint(task.Repository.HandoffFingerprint), shortFingerprint(observed))
}

func unfinishedTaskHandoff(task model.AgentTask) bool {
	workflow := task.Workflow
	return workflow.Enabled && workflow.Handoff && workflow.Review == nil &&
		(workflow.Phase == "needs_owner" || (workflow.Result == nil && (workflow.Phase == "unclassified" || workflow.Phase == "canceled")))
}

// sameTaskWorkerIdentity reports whether sessionKey belongs to the worker that
// recorded this handoff. Host launches and restores use the recorded control
// key. Native LCAgent controls can also present its logical thread, which the
// host binds to this task after launch. Another thread, key, or provider still
// fails closed.
func sameTaskWorkerIdentity(task model.AgentTask, sessionKey string) bool {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" || task.Workflow.WorkerKey == "" {
		return false
	}
	if task.Workflow.WorkerKey == sessionKey {
		return true
	}
	return model.NormalizeSessionSource(task.Provider) == model.SessionSourceLCAgent &&
		strings.TrimSpace(task.SessionID) != "" && task.SessionID == sessionKey
}

func shortFingerprint(value string) string {
	if value == "" {
		return "none"
	}
	if len(value) > 12 {
		return value[:12]
	}
	return value
}

// CaptureAgentTaskCorrectionBaseline records the current checkout as the exact
// authorized starting state for one correction run. The caller uses it after
// making its own fixes on top of a result it rejected. It never modifies the
// checkout and cannot run while a worker holds ownership.
func (s *Service) CaptureAgentTaskCorrectionBaseline(ctx context.Context, taskID string) (model.AgentTask, error) {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	task, err := s.store.GetAgentTask(ctx, taskID)
	if err != nil {
		return task, err
	}
	if !task.Repository.Write || task.Repository.Root == "" {
		return task, fmt.Errorf("task does not own a managed checkout")
	}
	if task.Repository.State == "held" {
		return task, fmt.Errorf("worker still holds repository ownership; complete the handoff before capturing a correction baseline")
	}
	review := task.Workflow.Review
	if !task.Workflow.Enabled || review == nil || review.Decision != "changes_requested" || review.Revision != task.Workflow.RunID {
		return task, fmt.Errorf("a correction baseline requires a changes_requested review of the current revision")
	}
	if err := s.repositoryWritersIdle(ctx, task.Repository.Root); err != nil {
		return task, err
	}
	snapshot, err := inspectTaskRepository(ctx, task.Repository.Root)
	if err != nil {
		return task, err
	}
	repository := task.Repository
	repository.CorrectionBaseline, repository.CorrectionRevision = snapshot.fingerprint, task.Workflow.RunID
	// A capture is how the caller clears an earlier boundary mismatch.
	repository.State, repository.Changes, repository.Error = "released", snapshot.changes, ""
	return s.store.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: task.ID, Repository: &repository})
}

func (s *Service) repositoryWritersIdle(ctx context.Context, root string) error {
	if s.repositoryEngineers == nil || s.repositoryProcesses == nil {
		return fmt.Errorf("repository ownership host is unavailable; cannot verify active writers")
	}
	for _, snapshot := range s.repositoryEngineers() {
		if snapshot.Closed {
			continue
		}
		path := snapshot.ProjectPath
		task, ok, err := s.store.AgentTaskForWorkspace(ctx, path)
		if err != nil {
			return err
		}
		if ok {
			path = taskRepositoryPath(task)
		}
		if repositoryPathsOverlap(path, root) && agentTaskEngineerActive(snapshot) {
			return fmt.Errorf("repository has an active engineer at %s; let it finish or stop it before transferring write ownership", snapshot.ProjectPath)
		}
	}
	for _, process := range s.repositoryProcesses() {
		if !process.Running {
			continue
		}
		task, ok, err := s.store.AgentTaskForWorkspace(ctx, process.ProjectPath)
		if err != nil {
			return err
		}
		path := process.ProjectPath
		if ok {
			path = taskRepositoryPath(task)
		}
		if repositoryPathsOverlap(path, root) || repositoryPathsOverlap(process.CWD, root) {
			return fmt.Errorf("stop managed process %s (pid %d) before transferring repository write ownership", process.ID, process.PID)
		}
	}
	return nil
}

// BeginRepositoryProcess uses the same admission lock as engine turns so a
// process cannot slip between the idle check and transfer of ownership.
func (s *Service) BeginRepositoryProcess(projectPath, cwd string) (func(), error) {
	s.repositoryMu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	task, ok, err := s.store.AgentTaskForWorkspace(ctx, projectPath)
	if err == nil {
		target, key := projectPath, ""
		if ok {
			target, key = taskRepositoryPath(task), task.Repository.SessionKey
		}
		err = s.checkRepositoryOwner(ctx, target, task.ID, key)
		if err == nil {
			err = s.checkRepositoryOwner(ctx, cwd, task.ID, key)
		}
		if err == nil && ok && task.Repository.Write && task.Repository.State != "held" {
			err = fmt.Errorf("task must acquire repository ownership before starting a managed process")
		}
		if err == nil && ok && task.Repository.Isolated && !repositoryPathContains(task.WorkspacePath, cwd) {
			err = fmt.Errorf("isolated agent task processes must run within %s; refusing the caller's or another checkout", task.WorkspacePath)
		}
	}
	if err != nil {
		s.repositoryMu.Unlock()
		return nil, err
	}
	return s.repositoryMu.Unlock, nil
}

// ReleaseTaskRepository is explicit on close or invoked at a verified idle
// handoff. Missing sessions never cause an implicit timeout/takeover of a lease.
func (s *Service) ReleaseTaskRepository(ctx context.Context, taskID string) error {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	return s.releaseTaskRepositoryLocked(ctx, taskID)
}
func (s *Service) releaseTaskRepositoryLocked(ctx context.Context, taskID string) error {
	task, err := s.store.GetAgentTask(ctx, taskID)
	if err != nil {
		return err
	}
	if !task.Repository.Write || task.Repository.State != "held" {
		return nil
	}
	if err := s.repositoryWritersIdle(ctx, task.Repository.Root); err != nil {
		s.recordRepositoryProblem(ctx, task, err)
		return err
	}
	after, err := inspectTaskRepository(ctx, task.Repository.Root)
	repository := task.Repository
	repository.State, repository.SessionKey = "released", ""
	if err != nil {
		// A stopped owner must remain releasable even if repository inspection
		// fails. Preserve the failure for caller inspection.
		repository.Error = "Repository evidence unavailable at handoff: " + err.Error()
		repository.HandoffFingerprint, repository.HandoffContent, repository.Changes = "", "", ""
		return s.store.ReleaseAgentTaskRepository(ctx, taskID, repository)
	}
	repository.Changes, repository.HandoffFingerprint, repository.Error = after.changes, after.fingerprint, ""
	// Best effort: without a content digest an accepted handoff can still be
	// continued only at its exact fingerprint.
	repository.HandoffContent = ""
	if repository.BaseHEAD != "" {
		if content, err := taskRepositoryContent(ctx, task.Repository.Root, repository.BaseHEAD); err == nil {
			repository.HandoffContent = content
		}
	}
	if after.head != repository.BaseHEAD || after.branch != repository.BaseBranch {
		repository.Error = "Repository HEAD or branch changed during delegation; review this change before accepting the result."
	}
	return s.store.ReleaseAgentTaskRepository(ctx, taskID, repository)
}

func (s *Service) recordRepositoryProblem(ctx context.Context, task model.AgentTask, err error) {
	if current, loadErr := s.store.GetAgentTask(ctx, task.ID); loadErr == nil {
		task = current
	}
	task.Repository.Error = err.Error()
	if task.Repository.State != "held" {
		task.Repository.State = "blocked"
	}
	_, _ = s.store.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: task.ID, Repository: &task.Repository})
}

type taskRepositorySnapshot struct{ head, branch, changes, fingerprint string }

type boundedRepositoryOutput struct{ bytes.Buffer }

func (b *boundedRepositoryOutput) Write(p []byte) (int, error) {
	if b.Len()+len(p) > 8<<20 {
		return 0, fmt.Errorf("repository evidence exceeds 8 MiB; inspect manually")
	}
	return b.Buffer.Write(p)
}

func repositoryGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	return repositoryGitInput(ctx, root, nil, args...)
}

func repositoryGitInput(ctx context.Context, root string, stdin []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0")
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out boundedRepositoryOutput
	cmd.Stdout = &out
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("repository preflight git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return out.Bytes(), nil
}

func inspectTaskRepository(ctx context.Context, root string) (taskRepositorySnapshot, error) {
	var result taskRepositorySnapshot
	top, err := repositoryGit(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		return result, err
	}
	if canonicalRepositoryPath(strings.TrimSpace(string(top))) != canonicalRepositoryPath(root) {
		return result, fmt.Errorf("repository scope must be the exact checkout root")
	}
	head, err := repositoryGit(ctx, root, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return result, err
	}
	branch, err := repositoryGit(ctx, root, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return result, fmt.Errorf("repository preflight requires an attached branch: %w", err)
	}
	status, err := repositoryGit(ctx, root, "status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil {
		return result, err
	}
	diff, err := repositoryGit(ctx, root, "diff", "HEAD", "--binary", "--no-ext-diff", "--no-textconv", "--submodule=diff")
	if err != nil {
		return result, err
	}
	hash := sha256.New()
	for _, data := range [][]byte{head, branch, status, diff} {
		hash.Write(data)
		hash.Write([]byte{0})
	}
	untracked, err := repositoryGit(ctx, root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return result, err
	}
	for _, name := range bytes.Split(untracked, []byte{0}) {
		if len(name) == 0 {
			continue
		}
		path := filepath.Join(root, string(name))
		info, err := os.Lstat(path)
		if err != nil {
			return result, err
		}
		hash.Write(name)
		hash.Write([]byte{0})
		if info.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return result, err
			}
			hash.Write([]byte(target))
		} else if info.Mode().IsRegular() {
			file, err := os.Open(path)
			if err != nil {
				return result, err
			}
			_, copyErr := io.Copy(hash, contextReader{Context: ctx, Reader: file})
			file.Close()
			if copyErr != nil {
				return result, copyErr
			}
		} else {
			return result, fmt.Errorf("unsupported untracked file %q; inspect before handoff", string(name))
		}
		hash.Write([]byte{0})
	}
	result.head, result.branch = strings.TrimSpace(string(head)), strings.TrimSpace(string(branch))
	result.changes = strings.TrimSpace(string(status))
	if len(result.changes) > 8192 {
		result.changes = result.changes[:8192] + "\n[truncated]"
	}
	result.fingerprint = fmt.Sprintf("%x", hash.Sum(nil))
	return result, nil
}

// acceptedContentMismatch explains why the current checkout cannot stand in for
// an accepted handoff, or returns "" when it can: the task branch is unchanged,
// its HEAD only added commits on top of the handoff's base, and the visible
// content (submodules included) equals what was reviewed. Index, status and
// HEAD may differ, so committing the accepted edits keeps them valid while any
// unreviewed byte still fails closed.
func acceptedContentMismatch(ctx context.Context, task model.AgentTask, current taskRepositorySnapshot) string {
	repository := task.Repository
	switch {
	case repository.HandoffContent == "" || repository.BaseHEAD == "":
		return "the accepted handoff has no recorded content digest, so only its exact uncommitted state can be continued"
	case current.branch != repository.BaseBranch:
		return fmt.Sprintf("branch changed from %s to %s", repository.BaseBranch, current.branch)
	}
	if current.head != repository.BaseHEAD {
		if _, err := repositoryGit(ctx, repository.Root, "merge-base", "--is-ancestor", repository.BaseHEAD, current.head); err != nil {
			return fmt.Sprintf("HEAD %s does not descend from the accepted base %s", shortFingerprint(current.head), shortFingerprint(repository.BaseHEAD))
		}
	}
	content, err := taskRepositoryContent(ctx, repository.Root, repository.BaseHEAD)
	if err != nil {
		return "content could not be compared: " + err.Error()
	}
	if content != repository.HandoffContent {
		return fmt.Sprintf("content differs from the accepted handoff (accepted %s, found %s)", shortFingerprint(repository.HandoffContent), shortFingerprint(content))
	}
	return ""
}

// taskRepositoryContent digests what the checkout shows relative to base:
// every path whose working content differs from base, with the blob Git would
// record for it, plus untracked files. Changed submodule checkouts are
// digested recursively against the gitlink base pins, so committing their
// edits (or moving them to a branch) leaves the digest unchanged. It never
// writes objects or the index.
func taskRepositoryContent(ctx context.Context, root, base string) (string, error) {
	hash := sha256.New()
	if _, err := writeRepositoryContent(ctx, hash, root, base, 0); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func writeRepositoryContent(ctx context.Context, w io.Writer, root, base string, depth int) (int, error) {
	if depth > 4 {
		return 0, fmt.Errorf("submodules nest too deeply under %s", root)
	}
	raw, err := repositoryGit(ctx, root, "diff", base, "--raw", "-z", "--no-abbrev", "--no-renames", "--no-ext-diff", "--ignore-submodules=none")
	if err != nil {
		return 0, err
	}
	entries := map[string]string{}
	var hashPaths []string
	hashModes := map[string]string{}
	fields := bytes.Split(raw, []byte{0})
	for i := 0; i+1 < len(fields); i += 2 {
		meta, path := strings.Fields(strings.TrimPrefix(string(fields[i]), ":")), string(fields[i+1])
		if len(meta) != 5 {
			return 0, fmt.Errorf("unexpected diff record %q", fields[i])
		}
		oldMode, newMode, oldID, newID, status := meta[0], meta[1], meta[2], meta[3], meta[4]
		zero := strings.Trim(newID, "0") == ""
		switch {
		case status == "U":
			return 0, fmt.Errorf("unmerged path %s", path)
		case oldMode == "160000" || newMode == "160000":
			if oldMode != newMode {
				return 0, fmt.Errorf("submodule %s was added, removed or replaced", path)
			}
			record, err := submoduleContentRecord(ctx, filepath.Join(root, path), oldID, newID, zero, depth)
			if err != nil {
				return 0, err
			}
			if record != "" {
				entries[path] = record
			}
		case status == "D":
			entries[path] = "deleted"
		case newMode == "120000" && zero:
			id, err := symlinkBlobID(ctx, root, path)
			if err != nil {
				return 0, err
			}
			entries[path] = newMode + " " + id
		case zero:
			hashPaths, hashModes[path] = append(hashPaths, path), newMode
		default:
			entries[path] = newMode + " " + newID
		}
	}
	untracked, err := repositoryGit(ctx, root, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return 0, err
	}
	for _, name := range bytes.Split(untracked, []byte{0}) {
		path := string(name)
		if path == "" {
			continue
		}
		info, err := os.Lstat(filepath.Join(root, path))
		if err != nil {
			return 0, err
		}
		switch {
		case info.Mode()&os.ModeSymlink != 0:
			id, err := symlinkBlobID(ctx, root, path)
			if err != nil {
				return 0, err
			}
			entries[path] = "120000 " + id
		case info.Mode().IsRegular():
			mode := "100644"
			if info.Mode()&0o111 != 0 {
				mode = "100755"
			}
			hashPaths, hashModes[path] = append(hashPaths, path), mode
		default:
			return 0, fmt.Errorf("unsupported untracked path %q", path)
		}
	}
	if len(hashPaths) > 0 {
		// Applies the same clean filters as git add; without -w nothing is stored.
		out, err := repositoryGitInput(ctx, root, []byte(strings.Join(hashPaths, "\n")+"\n"), "hash-object", "--stdin-paths")
		if err != nil {
			return 0, err
		}
		ids := strings.Fields(string(out))
		if len(ids) != len(hashPaths) {
			return 0, fmt.Errorf("hash-object returned %d ids for %d paths", len(ids), len(hashPaths))
		}
		for i, path := range hashPaths {
			entries[path] = hashModes[path] + " " + ids[i]
		}
	}
	paths := make([]string, 0, len(entries))
	for path := range entries {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		fmt.Fprintf(w, "%s\x00%s\x00", path, entries[path])
	}
	return len(paths), nil
}

// submoduleContentRecord digests a changed submodule's checkout against the
// pin it had at base, or falls back to the recorded gitlink when the submodule
// is not checked out. An unchanged checked-out tree contributes nothing.
func submoduleContentRecord(ctx context.Context, path, baseID, newID string, zero bool, depth int) (string, error) {
	top, err := repositoryGit(ctx, path, "rev-parse", "--show-toplevel")
	if err != nil || canonicalRepositoryPath(strings.TrimSpace(string(top))) != canonicalRepositoryPath(path) {
		if zero {
			return "", fmt.Errorf("submodule %s changed but is not checked out", path)
		}
		return "gitlink " + newID, nil
	}
	nested := sha256.New()
	count, err := writeRepositoryContent(ctx, nested, path, baseID, depth+1)
	if err != nil {
		return "", fmt.Errorf("submodule %s: %w", path, err)
	}
	if count == 0 {
		return "", nil
	}
	return fmt.Sprintf("submodule %x", nested.Sum(nil)), nil
}

func symlinkBlobID(ctx context.Context, root, path string) (string, error) {
	target, err := os.Readlink(filepath.Join(root, path))
	if err != nil {
		return "", err
	}
	out, err := repositoryGitInput(ctx, root, []byte(target), "hash-object", "--stdin", "--no-filters")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
