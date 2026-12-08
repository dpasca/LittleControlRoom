package service

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"lcroom/internal/codexapp"
)

func TestCleanupRemovedWorktreeCodexHistoryUsesExactConfirmedRemoval(t *testing.T) {
	f := newCodexCleanupFixture(t)
	ctx := context.Background()
	now := time.Now().Add(-time.Minute)
	path := f.addDeletedWorktree(t, "just-removed", now, false)
	other := filepath.Join(f.worktreeBase, "other")
	rootFile := f.addThread(t, cleanupThreadFixture{ID: "worktree-root", CWD: path, LastActivity: now})
	childFile := f.addThread(t, cleanupThreadFixture{ID: "worktree-child", CWD: path, LastActivity: now, ParentID: "worktree-root", AgentRole: "worker"})
	pinnedFile := f.addThread(t, cleanupThreadFixture{ID: "pinned", CWD: path, LastActivity: now, Pinned: true})
	otherFile := f.addThread(t, cleanupThreadFixture{ID: "other", CWD: other, LastActivity: now})
	f.service.codexThreadDeleter = func(_ context.Context, _ string, ids []string, _ func(codexapp.ThreadDeleteProgress)) ([]string, error) {
		if !reflect.DeepEqual(ids, []string{"worktree-root"}) {
			t.Fatalf("delete requested %v", ids)
		}
		if _, err := f.codexDB.Exec("DELETE FROM threads WHERE id IN ('worktree-root', 'worktree-child')"); err != nil {
			t.Fatal(err)
		}
		for _, file := range []string{rootFile, childFile} {
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
		}
		return ids, nil
	}
	result, err := f.service.CleanupRemovedWorktreeCodexHistory(ctx, path, f.rootPath, nil)
	if result.DeletedSessions != 2 || result.KeptSessions != 1 || result.ReclaimedBytes <= 0 || err == nil {
		t.Fatalf("expected immediate verified removal with one protected session: %#v, %v", result, err)
	}
	for _, file := range []string{otherFile, pinnedFile} {
		if _, err := os.Stat(file); err != nil {
			t.Fatalf("protected file %s: %v", file, err)
		}
	}
	result, err = f.service.CleanupRemovedWorktreeCodexHistory(ctx, path, f.rootPath, nil)
	if result.DeletedSessions != 0 || result.KeptSessions != 1 || err == nil {
		t.Fatalf("retry must report only the remaining pinned session: %#v, %v", result, err)
	}
}

func TestCleanupRemovedWorktreeCodexHistoryRefusesRecreatedCheckout(t *testing.T) {
	f := newCodexCleanupFixture(t)
	path := f.addDeletedWorktree(t, "recreated", time.Now(), false)
	f.addThread(t, cleanupThreadFixture{ID: "old-thread", CWD: path})
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	_, err := f.service.CleanupRemovedWorktreeCodexHistory(context.Background(), path, f.rootPath, nil)
	if err == nil || !strings.Contains(err.Error(), "still absent") {
		t.Fatalf("expected recreation to block cleanup, got %v", err)
	}
}
