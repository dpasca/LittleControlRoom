package service

import (
	"context"
	"os"
	"reflect"
	"testing"
	"time"

	"lcroom/internal/codexapp"
)

func TestCodexRetentionStopsAtCeilingAndProtectsLoadedAndNewest(t *testing.T) {
	f := newCodexCleanupFixture(t)
	now := time.Now()
	orphan := f.addDeletedWorktree(t, "retention", now.Add(-20*24*time.Hour), false)
	old := now.Add(-100 * 24 * time.Hour)
	files := map[string]string{
		"orphan": f.addThread(t, cleanupThreadFixture{ID: "orphan", CWD: orphan, LastActivity: old}),
		"older":  f.addThread(t, cleanupThreadFixture{ID: "older", CWD: f.rootPath, LastActivity: old}),
		"loaded": f.addThread(t, cleanupThreadFixture{ID: "loaded", CWD: f.rootPath, LastActivity: old}),
		"newest": f.addThread(t, cleanupThreadFixture{ID: "newest", CWD: f.rootPath, LastActivity: old.Add(time.Hour)}),
	}
	loaded := func() []string { return []string{"loaded"} }
	audit := func() CodexCleanupAudit {
		t.Helper()
		result, err := f.service.AuditCodexSessionStorage(t.Context(), CodexCleanupAuditOptions{LoadedThreadIDs: loaded()})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	var deleted []string
	f.service.codexThreadDeleter = func(ctx context.Context, _ string, ids []string, _ func(codexapp.ThreadDeleteProgress)) ([]string, error) {
		for _, id := range ids {
			if _, err := f.codexDB.ExecContext(ctx, "DELETE FROM threads WHERE id = ?", id); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(files[id]); err != nil {
				t.Fatal(err)
			}
			deleted = append(deleted, id)
		}
		return ids, nil
	}

	firstAudit := audit()
	if removed := f.service.reclaimCodexSessionStorage(t.Context(), firstAudit, firstAudit.Storage.SessionBytes, 90, loaded); removed != 0 {
		t.Fatalf("within ceiling: removed %d", removed)
	}
	if removed := f.service.reclaimCodexSessionStorage(t.Context(), firstAudit, firstAudit.Storage.SessionBytes-1, 90, loaded); removed <= 0 {
		t.Fatal("above ceiling: no orphaned bytes removed")
	}
	if !reflect.DeepEqual(deleted, []string{"orphan"}) {
		t.Fatalf("only the orphaned group was needed: %v", deleted)
	}
	if removed := f.service.reclaimCodexSessionStorage(t.Context(), audit(), 1, 0, loaded); removed != 0 {
		t.Fatalf("stale removal requires a separate inactivity policy, removed %d", removed)
	}
	if removed := f.service.reclaimCodexSessionStorage(t.Context(), audit(), 1, 90, loaded); removed <= 0 {
		t.Fatal("stale retention did not remove an eligible old session")
	}
	if !reflect.DeepEqual(deleted, []string{"orphan", "older"}) {
		t.Fatalf("protected session was removed: %v", deleted)
	}
	for _, id := range []string{"newest", "loaded"} {
		if _, err := os.Stat(files[id]); err != nil {
			t.Fatalf("expected to retain %s: %v", id, err)
		}
	}
}
