package service

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"lcroom/internal/model"
	"lcroom/internal/scanner"
)

// AuditWorkerWorktreeCleanup finds isolated worker checkouts even when they
// are intentionally absent from the tracked-project list.
func (s *Service) AuditWorkerWorktreeCleanup(ctx context.Context, now time.Time) (StaleWorktreeCleanupAudit, error) {
	tasks, err := s.store.ListAgentTasks(ctx, model.AgentTaskFilter{IncludeArchived: true})
	if err != nil {
		return StaleWorktreeCleanupAudit{}, err
	}
	audit := StaleWorktreeCleanupAudit{AuditedAt: now}
	for _, task := range tasks {
		if err := ctx.Err(); err != nil {
			return StaleWorktreeCleanupAudit{}, err
		}
		if task.WorkspacePath == "" || task.Kind != model.AgentTaskKindAgent || task.Status == model.AgentTaskStatusArchived {
			continue
		}
		if _, err := os.Lstat(task.WorkspacePath); os.IsNotExist(err) {
			continue
		}
		audit.ScannedLinkedWorktrees++
		if task.CategoryPrivate || s.workerCleanupPrivate(ctx, task) {
			audit.PrivateExcluded++
			continue
		}
		audit.Candidates = append(audit.Candidates, s.inspectWorkerWorktreeCleanup(ctx, task, tasks, now))
	}
	return audit, nil
}

func (s *Service) workerCleanupPrivate(ctx context.Context, task model.AgentTask) bool {
	for _, path := range []string{task.WorkspacePath, task.OriginWorktreePath, task.OriginProjectPath} {
		if path == "" {
			continue
		}
		summary, err := s.store.GetTrackedProjectSummary(ctx, path)
		if err != nil && !errors.Is(err, sql.ErrNoRows) || summary.WorktreePrivate || summary.CategoryPrivate || summary.WorktreeOwner.CategoryPrivate {
			return true
		}
	}
	return false
}

func (s *Service) inspectWorkerWorktreeCleanup(ctx context.Context, task model.AgentTask, tasks []model.AgentTask, now time.Time) StaleWorktreeCleanupCandidate {
	item := StaleWorktreeCleanupCandidate{
		ProjectPath: task.WorkspacePath, ProjectName: task.ID, WorkerTaskID: task.ID,
		LastActivity: task.LastTouchedAt,
	}
	item.SkipReason = s.workerWorktreeCleanupBlock(ctx, task, tasks, now, &item)
	return item
}

func (s *Service) workerWorktreeCleanupBlock(ctx context.Context, task model.AgentTask, tasks []model.AgentTask, now time.Time, item *StaleWorktreeCleanupCandidate) string {
	w := task.Workflow
	if task.Status != model.AgentTaskStatusCompleted || !w.Enabled || w.Phase != "completed" ||
		w.Result == nil || w.Result.Revision <= 0 || w.Review == nil || w.Review.Decision != "accept" || w.Review.Revision != w.Result.Revision {
		return "worker does not have a completed, accepted current result"
	}
	if w.CallerStopped || w.SerialFollowUpsRemaining(now) > 0 {
		return "worker is stopped or reserved for follow-up"
	}
	item.WorkerRevision = w.Result.Revision
	if !task.Repository.Isolated || task.Repository.State != "released" ||
		!filepath.IsAbs(task.WorkspacePath) || !samePath(task.WorkspacePath, task.Repository.Root) {
		return "exact isolated, released checkout is unverified"
	}
	if task.LastTouchedAt.IsZero() || !task.LastTouchedAt.Before(now.Add(-StaleWorktreeCleanupWindow)) {
		return "worker activity is recent or unknown"
	}
	canonicalPath := canonicalRepositoryPath(task.WorkspacePath)
	for _, other := range tasks {
		if other.ID != task.ID && agentTaskMatchesCanonicalRemovedWorktree(other, canonicalPath) {
			return "another task owns or depends on this checkout"
		}
	}
	busy, err := s.store.WorkerCleanupHasPendingActivity(ctx, task)
	if err != nil || busy {
		return "pending approval, operation, delivery or owner action is present or could not be checked"
	}
	if err := s.repositoryWritersIdle(ctx, task.WorkspacePath); err != nil {
		return "active engineer or runtime, or live state is unavailable"
	}
	if summary, err := s.store.GetTrackedProjectSummary(ctx, task.WorkspacePath); err == nil {
		if summary.Pinned || summary.Forgotten {
			return "worktree is pinned or explicitly forgotten"
		}
		if summary.WorktreeOriginTodoID > 0 {
			todo, err := s.store.GetTodo(ctx, summary.WorktreeOriginTodoID)
			if err != nil || !todo.Done {
				return "linked TODO is unfinished or unavailable"
			}
		}
	} else if !errors.Is(err, sql.ErrNoRows) {
		return "tracked worktree state is unavailable"
	}
	info, err := scanner.ReadGitWorktreeInfo(ctx, task.WorkspacePath)
	if err != nil || info.Kind != scanner.GitWorktreeKindLinked || info.IsSubmodule || !samePath(info.TopLevelPath, task.WorkspacePath) {
		return "Git cannot verify the exact linked checkout"
	}
	item.RootProjectPath = info.RootPath
	if info.LastActivity.IsZero() || !info.LastActivity.Before(now.Add(-StaleWorktreeCleanupWindow)) {
		return "Git activity is recent or unknown"
	}
	rows, err := scanner.ListGitWorktrees(ctx, info.RootPath)
	if err != nil {
		return "Git worktree registrations are unavailable"
	}
	for _, row := range rows {
		switch {
		case row.IsMain && samePath(row.Path, info.RootPath) && !row.Detached:
			item.ParentBranch = row.Branch
		case samePath(row.Path, task.WorkspacePath) && !row.Detached && row.PrunableReason == "" && row.LockedReason == "":
			item.Branch, item.WorkerHead = row.Branch, row.Head
		}
	}
	if item.Branch == "" || item.ParentBranch == "" || item.Branch == item.ParentBranch || item.WorkerHead == "" ||
		item.Branch != task.Repository.BaseBranch {
		return "worker or primary branch identity is unverified"
	}
	merged, err := gitBranchMergedIntoBranch(ctx, info.RootPath, item.WorkerHead, "refs/heads/"+item.ParentBranch)
	if err != nil || !merged {
		return "worker tip is not verified as integrated into the primary branch"
	}
	return workerCleanupGitContents(ctx, task.WorkspacePath)
}

func workerCleanupGitContents(ctx context.Context, path string) string {
	git := func(args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "-C", path, "-c", "core.fsmonitor=false"}, args...)...)
		return cmd.Output()
	}
	admin, err := git("rev-parse", "--absolute-git-dir")
	if err != nil || !filepath.IsAbs(strings.TrimSpace(string(admin))) {
		return "Git administration directory is unverified"
	}
	for _, marker := range []string{"locked", "index.lock", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-apply", "rebase-merge", "sequencer", "BISECT_START"} {
		if _, err := os.Lstat(filepath.Join(strings.TrimSpace(string(admin)), marker)); !os.IsNotExist(err) {
			return "Git worktree is locked or has an operation in progress"
		}
	}
	index, err := git("ls-files", "--stage", "-v", "-z")
	if err != nil {
		return "Git index could not be verified"
	}
	for _, entry := range strings.Split(string(index), "\x00") {
		if strings.HasPrefix(entry, "H 100644 ") || strings.HasPrefix(entry, "H 100755 ") || strings.HasPrefix(entry, "H 120000 ") || entry == "" {
			continue
		}
		return "submodule or special index entry requires individual review"
	}
	status, err := git("status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignored=matching", "--ignore-submodules=none")
	if err != nil || len(status) != 0 {
		return "dirty, untracked or ignored contents, or Git status is unavailable"
	}
	return ""
}

type WorkerCleanupSkippedError struct{ Reason string }

func (e *WorkerCleanupSkippedError) Error() string { return e.Reason }

// RemoveReviewedWorkerWorktree checks the reviewed identity under the Git
// write lock, immediately before the existing deletion boundary executes.
func (s *Service) RemoveReviewedWorkerWorktree(ctx context.Context, reviewed StaleWorktreeCleanupCandidate, now time.Time, loaded func() bool) error {
	return s.deleteWorktreeGuarded(ctx, reviewed.ProjectPath, false, func(root string) error {
		tasks, err := s.store.ListAgentTasks(ctx, model.AgentTaskFilter{IncludeArchived: true})
		if err != nil {
			return err
		}
		for _, task := range tasks {
			if task.ID != reviewed.WorkerTaskID {
				continue
			}
			if task.CategoryPrivate || s.workerCleanupPrivate(ctx, task) || !samePath(task.WorkspacePath, reviewed.ProjectPath) {
				break
			}
			current := s.inspectWorkerWorktreeCleanup(ctx, task, tasks, now)
			if current.SkipReason != "" {
				return &WorkerCleanupSkippedError{current.SkipReason}
			}
			if !samePath(root, reviewed.RootProjectPath) || !samePath(root, current.RootProjectPath) ||
				current.WorkerRevision != reviewed.WorkerRevision || current.WorkerHead != reviewed.WorkerHead ||
				current.Branch != reviewed.Branch || current.ParentBranch != reviewed.ParentBranch {
				break
			}
			if loaded == nil || loaded() {
				return &WorkerCleanupSkippedError{"an engineer session is loaded or its state is unavailable"}
			}
			return nil
		}
		return &WorkerCleanupSkippedError{"reviewed worker or checkout identity changed"}
	})
}
