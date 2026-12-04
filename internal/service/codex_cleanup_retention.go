package service

import (
	"context"
	"errors"
	"log"
	"sort"

	"lcroom/internal/codexstate"
)

var errCodexRetentionUnderLimit = errors.New("Codex session storage is within the configured ceiling")

func (s *Service) reclaimCodexSessionStorage(ctx context.Context, audit CodexCleanupAudit, maxBytes int64, staleDays int, loadedThreadIDs func() []string) int64 {
	if audit.Storage.Partial {
		log.Print("Automatic Codex cleanup skipped: the session storage inventory was incomplete.")
		return 0
	}
	before := audit.Storage.SessionBytes
	if maxBytes <= 0 || before <= maxBytes {
		return 0
	}
	reclaimed, err := s.reclaimCodexAudit(ctx, audit, maxBytes, loadedThreadIDs)
	if err == nil && staleDays > 0 && before-reclaimed > maxBytes {
		var stale CodexCleanupAudit
		stale, err = s.AuditCodexSessionStorage(ctx, CodexCleanupAuditOptions{
			Category: CodexCleanupStale, InactiveDays: staleDays, LoadedThreadIDs: loadedThreadIDs(),
		})
		if err == nil && !stale.Storage.Partial {
			var staleReclaimed int64
			staleReclaimed, err = s.reclaimCodexAudit(ctx, stale, maxBytes, loadedThreadIDs)
			reclaimed += staleReclaimed
		} else if err == nil {
			err = errors.New("the stale session inventory was incomplete")
		}
	}
	if err != nil {
		log.Printf("Automatic Codex cleanup stopped after verifying %d logical bytes removed: %v", reclaimed, err)
	}
	if ctx.Err() != nil {
		return reclaimed
	}
	if reclaimed == 0 {
		log.Printf("Automatic Codex cleanup: no removal verified. Audited session bytes %d, ceiling %d.", before, maxBytes)
		return reclaimed
	}
	after := inspectCodexCleanupStorage(ctx, codexstate.ResolveHomeRoot(s.Config().CodexHome))
	if after.Partial {
		log.Printf("Automatic Codex cleanup: verified %d logical bytes removed. The remaining storage inventory is incomplete.", reclaimed)
		return reclaimed
	}
	log.Printf("Automatic Codex cleanup: verified %d logical bytes removed. Session bytes before %d, remaining %d, ceiling %d.", reclaimed, before, after.SessionBytes, maxBytes)
	return reclaimed
}

func (s *Service) reclaimCodexAudit(ctx context.Context, audit CodexCleanupAudit, maxBytes int64, loadedThreadIDs func() []string) (int64, error) {
	if audit.Storage.SessionBytes <= maxBytes {
		return 0, nil
	}
	groups := append([]CodexCleanupWorktreeGroup(nil), audit.Groups...)
	sort.SliceStable(groups, func(i, j int) bool {
		return groups[i].LastActivity.Before(groups[j].LastActivity)
	})
	var reclaimed int64
	for _, group := range groups {
		if err := ctx.Err(); err != nil {
			return reclaimed, err
		}
		if group.RecoverableBytes <= 0 {
			continue
		}
		ids := make([]string, 0, len(group.Threads))
		for _, tree := range group.Threads {
			ids = append(ids, tree.ID)
		}
		result, err := s.DeleteCodexCleanupWorktree(ctx, DeleteCodexCleanupWorktreeRequest{
			Category:               group.Category,
			InactiveDays:           group.InactiveDays,
			WorktreePath:           group.WorktreePath,
			RootProjectPath:        group.RootProjectPath,
			RootThreadIDs:          ids,
			Revision:               group.Revision,
			LoadedThreadIDs:        loadedThreadIDs(),
			CurrentLoadedThreadIDs: loadedThreadIDs,
			automaticMaxBytes:      maxBytes,
		})
		reclaimed += result.VerifiedReclaimedBytes
		if errors.Is(err, errCodexRetentionUnderLimit) {
			return reclaimed, nil
		}
		if err != nil {
			return reclaimed, err
		}
		log.Printf("Automatic Codex cleanup removed %d root sessions and %d descendants from %s (%d verified logical bytes).",
			result.DeletedRootThreads, result.DeletedDescendants, group.WorktreePath, result.VerifiedReclaimedBytes)
	}
	return reclaimed, nil
}
