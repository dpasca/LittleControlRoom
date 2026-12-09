package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/codexstate"
)

const codexCleanupBatchGroupTimeout = 30 * time.Minute

type codexCleanupBatchUnavailable struct{ error }

func (e *codexCleanupBatchUnavailable) Unwrap() error { return e.error }

// DeleteCodexCleanupBatch runs a set of explicitly reviewed Codex groups in
// their supplied order. Each group is checked against fresh evidence while
// holding its repository lock. A refused or changed group gets its own
// receipt; cancellation or loss of the shared provider stops the queue.
func (s *Service) DeleteCodexCleanupBatch(ctx context.Context, requests []DeleteCodexCleanupWorktreeRequest, report func(DeleteCodexCleanupWorktreeRequest, DeleteCodexCleanupWorktreeResult, error)) error {
	if s == nil || s.store == nil {
		return fmt.Errorf("service unavailable")
	}
	home := codexstate.ResolveHomeRoot(s.Config().CodexHome)
	indexPath := filepath.Join(home, "state_5.sqlite")
	previousIndex, err := os.Stat(indexPath)
	if err != nil {
		return fmt.Errorf("inspect Codex index for batch cleanup: %w", err)
	}
	if !previousIndex.Mode().IsRegular() {
		return fmt.Errorf("Codex index is not a regular file")
	}
	return codexapp.WithThreadDeleteClient(home, func(deleteThreads codexapp.CheckedThreadDelete) error {
		indexUnchanged := func() bool {
			// An already-running app-server can still have the previous
			// database open after a restore replaces it on disk.
			currentIndex, err := os.Stat(indexPath)
			return err == nil && os.SameFile(previousIndex, currentIndex)
		}
		return s.deleteCodexCleanupBatch(ctx, home, requests, report, func(ctx context.Context, ids []string, check func(context.Context, string) error, progress func(codexapp.ThreadDeleteProgress)) ([]string, error) {
			if !indexUnchanged() {
				return nil, fmt.Errorf("Codex index was replaced or is unavailable")
			}
			return deleteThreads(ctx, ids, func(ctx context.Context, id string) error {
				if err := check(ctx, id); err != nil {
					return err
				}
				if !indexUnchanged() {
					return fmt.Errorf("Codex index was replaced or is unavailable")
				}
				return nil
			}, progress)
		})
	})
}

func (s *Service) deleteCodexCleanupBatch(ctx context.Context, home string, requests []DeleteCodexCleanupWorktreeRequest, report func(DeleteCodexCleanupWorktreeRequest, DeleteCodexCleanupWorktreeResult, error), deleteThreads codexapp.CheckedThreadDelete) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if len(requests) == 0 {
		return fmt.Errorf("explicit Codex cleanup selection is required")
	}
	paths := make(map[string]bool, len(requests))
	for _, request := range requests {
		switch request.Category {
		case CodexCleanupOrphaned, CodexCleanupStale, CodexCleanupMissing:
		default:
			return fmt.Errorf("unsupported Codex cleanup mode in batch")
		}
		path := normalizeCleanupPath(request.WorktreePath)
		if path == "" || paths[path] || request.automaticMaxBytes != 0 || request.confirmedWorktreeRemoval {
			return fmt.Errorf("invalid or duplicate Codex cleanup group in batch")
		}
		paths[path] = true
	}

	runDelete := func(ctx context.Context, ids []string, check func(context.Context, string) error, progress func(codexapp.ThreadDeleteProgress)) ([]string, error) {
		deleted, err := deleteThreads(ctx, ids, check, progress)
		if err != nil && !codexapp.IsThreadDeleteRejected(err) {
			return deleted, &codexCleanupBatchUnavailable{err}
		}
		return deleted, err
	}
	for _, request := range requests {
		if err := ctx.Err(); err != nil {
			return err
		}
		groupCtx, cancel := context.WithTimeout(ctx, codexCleanupBatchGroupTimeout)
		result, err := s.deleteCodexCleanupWorktree(groupCtx, home, request, runDelete, true)
		cancel()
		if report != nil {
			report(request, result, err)
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		var sharedErr *codexCleanupBatchUnavailable
		if errors.As(err, &sharedErr) {
			return fmt.Errorf("Codex cleanup batch stopped: %w", sharedErr)
		}
	}
	return nil
}
