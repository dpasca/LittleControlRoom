package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"lcroom/internal/codexstate"
)

type RemovedWorktreeCodexHistory struct {
	DeletedSessions int
	KeptSessions    int
	ReclaimedBytes  int64
}

// CleanupRemovedWorktreeCodexHistory follows an explicit /clean confirmation
// and verified checkout removal. The exact deletion record allows immediate
// cleanup, while the session-tree and provider checks still apply.
func (s *Service) CleanupRemovedWorktreeCodexHistory(ctx context.Context, path, root string, loadedThreadIDs func() []string) (RemovedWorktreeCodexHistory, error) {
	result := RemovedWorktreeCodexHistory{}
	path, root = normalizeCleanupPath(path), normalizeCleanupPath(root)
	if !cleanupRootProjectCertain(root, path) || !filepath.IsAbs(path) {
		return result, fmt.Errorf("cannot verify the removed worktree and its repository")
	}
	if missing, err := cleanupPathMissing(path); err != nil || !missing {
		return result, fmt.Errorf("cannot verify that the selected worktree is still absent")
	}
	if s == nil || s.store == nil {
		return result, fmt.Errorf("service unavailable")
	}
	home := codexstate.ResolveHomeRoot(s.Config().CodexHome)
	if _, err := os.Stat(filepath.Join(home, "state_5.sqlite")); errors.Is(err, os.ErrNotExist) {
		if _, err := os.Stat(home); errors.Is(err, os.ErrNotExist) {
			return result, nil
		}
		for _, dir := range []string{"sessions", "archived_sessions"} {
			entries, err := os.ReadDir(filepath.Join(home, dir))
			if !errors.Is(err, os.ErrNotExist) && (err != nil || len(entries) > 0) {
				return result, fmt.Errorf("Codex index unavailable for existing session storage")
			}
		}
		return result, nil
	} else if err != nil {
		return result, fmt.Errorf("verify Codex index: %w", err)
	}

	s.publishWorktreeRemovalProgress(path, "Auditing Codex history for the removed worktree…")
	indexed, err := codexstate.IndexedWorkingDirectories(ctx, home)
	if err != nil {
		return result, fmt.Errorf("check the Codex index for the removed worktree: %w", err)
	}
	if !indexed[path] {
		return result, nil
	}
	input, err := s.readCodexCleanupInventory(ctx, false, false)
	if err != nil {
		return result, err
	}
	for _, thread := range input.threads {
		if normalizeCleanupPath(thread.CWD) == path {
			result.KeptSessions++
		}
	}
	if result.KeptSessions == 0 {
		return result, nil
	}
	record, found := input.records[path]
	if !found || normalizeCleanupPath(record.RootPath) != root {
		return result, fmt.Errorf("no matching LCR deletion record for the selected worktree")
	}
	options := CodexCleanupAuditOptions{Category: codexCleanupConfirmedRemoval, removedWorktreePath: path}
	if loadedThreadIDs != nil {
		options.LoadedThreadIDs = loadedThreadIDs()
	}
	audit, err := auditCodexCleanupInventory(ctx, options, input, false)
	if err != nil {
		return result, err
	}
	if len(audit.Groups) == 0 {
		return result, removedWorktreeHistoryRemaining(result.KeptSessions, audit.Excluded)
	}
	group := audit.Groups[0]
	ids := make([]string, 0, len(group.Threads))
	for _, tree := range group.Threads {
		ids = append(ids, tree.ID)
	}
	var lastProgress time.Time
	deleted, err := s.DeleteCodexCleanupWorktree(ctx, DeleteCodexCleanupWorktreeRequest{
		Category: codexCleanupConfirmedRemoval, confirmedWorktreeRemoval: true,
		WorktreePath: path, RootProjectPath: root, RootThreadIDs: ids, Revision: group.Revision,
		LoadedThreadIDs: options.LoadedThreadIDs, CurrentLoadedThreadIDs: loadedThreadIDs,
		Progress: func(progress CodexCleanupProgress) {
			if now := time.Now(); now.Sub(lastProgress) >= 500*time.Millisecond {
				lastProgress = now
				s.publishWorktreeRemovalProgress(path, fmt.Sprintf("Codex history · %s · %d/%d roots", progress.Phase, progress.CompletedRoots, progress.TotalRoots))
			}
		},
	})
	result.DeletedSessions = deleted.DeletedRootThreads + deleted.DeletedDescendants
	result.KeptSessions = max(0, result.KeptSessions-result.DeletedSessions)
	result.ReclaimedBytes = deleted.VerifiedReclaimedBytes
	if result.KeptSessions > 0 {
		err = errors.Join(err, removedWorktreeHistoryRemaining(result.KeptSessions, audit.Excluded))
	}
	return result, err
}

func removedWorktreeHistoryRemaining(kept int, excluded CodexCleanupExclusions) error {
	return fmt.Errorf("%d indexed Codex sessions remain (%d roots pinned, %d loaded, %d uncertain, %d external)",
		kept, excluded.Pinned, excluded.Loaded, excluded.Uncertain, excluded.ExternalVolume)
}
