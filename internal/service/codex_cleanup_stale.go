package service

import (
	"context"
	"fmt"
	"time"

	"lcroom/internal/codexstate"
)

// A broad audit can take time. Recheck selected index rows and file metadata at
// the deletion boundary so activity or pins changed during that audit fail closed.
func revalidateCodexCleanupFiles(ctx context.Context, home string, group CodexCleanupWorktreeGroup) error {
	threads, err := codexstate.ListThreadsIncludingUnknownCWD(ctx, home)
	if err != nil {
		return fmt.Errorf("recheck Codex session index: %w", err)
	}
	byID := make(map[string]codexstate.Thread, len(threads))
	count := 0
	for _, thread := range threads {
		byID[thread.ID] = thread
		if normalizeCleanupPath(thread.CWD) == group.WorktreePath {
			count++
		}
	}
	if count != group.TotalThreadCount {
		return fmt.Errorf("project session count changed during audit; refresh before deleting")
	}
	nativeParents, err := codexstate.ThreadSpawnParents(ctx, home)
	if err != nil {
		return fmt.Errorf("recheck Codex spawn edges: %w", err)
	}
	children := make(map[string][]string)
	for child, parent := range nativeParents {
		children[parent] = append(children[parent], child)
	}
	for _, thread := range threads {
		if parent := codexstate.ThreadSourceParentID(thread.Source); parent != "" && parent != nativeParents[thread.ID] {
			children[parent] = append(children[parent], thread.ID)
		}
	}
	if group.Category == codexCleanupConfirmedRemoval {
		if missing, err := cleanupPathMissing(group.WorktreePath); err != nil || !missing || group.InactiveDays != 0 {
			return fmt.Errorf("worktree removal could not be verified at the Codex deletion boundary")
		}
	} else if group.InactiveDays != 7 && group.InactiveDays != 14 && group.InactiveDays != 30 && group.InactiveDays != 90 {
		return fmt.Errorf("invalid Codex session inactivity threshold")
	}
	cutoff := time.Now().Add(-time.Duration(group.InactiveDays) * 24 * time.Hour)
	for _, tree := range group.Threads {
		if nativeParents[tree.ID] != "" || codexstate.ThreadSourceParentID(byID[tree.ID].Source) != "" ||
			!cleanupTreeCoversIndexedDescendants(tree.ID, tree.MemberIDs, children) {
			return fmt.Errorf("selected session descendants changed during audit; refresh before deleting")
		}
		if err := checkCodexCleanupRollouts(home, group.WorktreePath, tree, byID, cutoff); err != nil {
			return err
		}
	}
	return nil
}

func recheckCodexCleanupTree(ctx context.Context, home string, group CodexCleanupWorktreeGroup, tree CodexCleanupThread, currentLoaded func() []string) error {
	byID, err := codexstate.LookupThreads(ctx, home, tree.MemberIDs)
	if err != nil {
		return fmt.Errorf("recheck selected Codex sessions: %w", err)
	}
	cutoff := time.Now().Add(-time.Duration(group.InactiveDays) * 24 * time.Hour)
	if err := checkCodexCleanupRollouts(home, group.WorktreePath, tree, byID, cutoff); err != nil {
		return err
	}
	parents, err := codexstate.LookupThreadSpawnParents(ctx, home, tree.MemberIDs)
	if err != nil {
		return fmt.Errorf("recheck selected Codex descendants: %w", err)
	}
	if parents[tree.ID] != "" || codexstate.ThreadSourceParentID(byID[tree.ID].Source) != "" {
		return fmt.Errorf("selected conversation is no longer a root")
	}
	for child, parent := range parents {
		_, childReviewed := byID[child]
		_, parentReviewed := byID[parent]
		if !childReviewed || !parentReviewed {
			return fmt.Errorf("selected conversation tree changed during cleanup")
		}
	}
	if group.Category != CodexCleanupStale {
		if missing, err := cleanupPathMissing(group.WorktreePath); err != nil || !missing {
			return fmt.Errorf("the working folder reappeared or could not be checked")
		}
	}
	if currentLoaded != nil {
		for _, id := range currentLoaded() {
			if _, selected := byID[id]; selected {
				return fmt.Errorf("selected conversation was opened during cleanup")
			}
		}
	}
	return nil
}

func checkCodexCleanupRollouts(home, cwd string, tree CodexCleanupThread, byID map[string]codexstate.Thread, cutoff time.Time) error {
	for _, file := range tree.RolloutFiles {
		thread, exists := byID[file.ThreadID]
		activity := thread.CleanupActivityAt()
		if !exists || !thread.PinnedKnown || thread.Pinned ||
			normalizeCleanupPath(thread.CWD) != cwd || activity.IsZero() || activity.After(cutoff) {
			return fmt.Errorf("selected session changed during audit; refresh before deleting")
		}
		fresh, err := inspectCleanupRolloutFile(home, thread.ID, thread.RolloutPath)
		if err != nil || fresh.Path != file.Path || fresh.Size != file.Size || !fresh.ModTime.Equal(file.ModTime) {
			return fmt.Errorf("selected rollout changed during audit; refresh before deleting")
		}
	}
	return nil
}
