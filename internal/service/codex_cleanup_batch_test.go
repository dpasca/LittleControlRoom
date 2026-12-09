package service

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/codexstate"
)

func TestCodexCleanupBatchDoesNotReuseLineageAfterRolloutReplacement(t *testing.T) {
	f := newCodexCleanupFixture(t)
	old := time.Now().Add(-45 * 24 * time.Hour)
	folder := f.addDeletedWorktree(t, "lineage", old, false)
	path := f.addThread(t, cleanupThreadFixture{ID: "child", CWD: folder, ParentID: "parent-one", LastActivity: old})
	input := codexCleanupInventory{
		rolloutScope: newCodexCleanupRolloutScope(f.codexHome, true),
		lineageCache: make(codexCleanupLineageCache),
	}
	thread := codexstate.Thread{ID: "child", RolloutPath: path}
	initial := input.inspectThread(thread)
	if initial.lineage.ParentID != "parent-one" || len(input.lineageCache) != 1 {
		t.Fatalf("expected cached lineage, got %+v", initial)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	replacement := path + ".new"
	if err := os.WriteFile(replacement, bytes.ReplaceAll(contents, []byte("parent-one"), []byte("parent-two")), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(replacement, initial.file.ModTime, initial.file.ModTime); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, path); err != nil {
		t.Fatal(err)
	}
	current := input.inspectThread(thread)
	if current.lineage.ParentID != "parent-two" || current.file.Size != initial.file.Size || !current.file.ModTime.Equal(initial.file.ModTime) {
		t.Fatalf("expected fresh lineage for same-size, same-mtime replacement, got %+v", current)
	}
}

func TestCodexCleanupBoundaryRejectsNewSourceChildInAnotherFolder(t *testing.T) {
	f := newCodexCleanupFixture(t)
	ctx := context.Background()
	old := time.Now().Add(-45 * 24 * time.Hour)
	folder := f.addDeletedWorktree(t, "selected", old, false)
	f.addThread(t, cleanupThreadFixture{ID: "selected", CWD: folder, LastActivity: old})
	audit, err := f.service.AuditCodexSessionStorage(ctx, CodexCleanupAuditOptions{})
	if err != nil || len(audit.Groups) != 1 {
		t.Fatalf("expected one reviewed folder, got %+v, %v", audit, err)
	}
	f.addThread(t, cleanupThreadFixture{ID: "new-child", CWD: filepath.Join(f.worktreeBase, "other"), ParentID: "selected", LastActivity: old})
	if err := revalidateCodexCleanupFiles(ctx, f.codexHome, audit.Groups[0]); err == nil || !strings.Contains(err.Error(), "descendants changed") {
		t.Fatalf("boundary must reject a foreign child from the live index, got %v", err)
	}
}

func TestDeleteCodexCleanupBatchReportsChangedGroupAndContinues(t *testing.T) {
	f := newCodexCleanupFixture(t)
	ctx := context.Background()
	older := time.Now().Add(-45 * 24 * time.Hour)
	first := f.addDeletedWorktree(t, "changed", older, false)
	second := filepath.Join(f.worktreeBase, "removed-without-record")
	firstFile := f.addThread(t, cleanupThreadFixture{ID: "changed", CWD: first, LastActivity: older})
	secondFile := f.addThread(t, cleanupThreadFixture{ID: "eligible", CWD: second, LastActivity: older})
	overview, err := f.service.AuditCodexCleanupOverview(ctx, CodexCleanupAuditOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var requests []DeleteCodexCleanupWorktreeRequest
	for _, category := range []CodexCleanupCategory{CodexCleanupOrphaned, CodexCleanupMissing} {
		audit := overview.Audits[category]
		if len(audit.Groups) != 1 {
			t.Fatalf("expected one %q group, got %#v", category, audit.Groups)
		}
		group := audit.Groups[0]
		requests = append(requests, DeleteCodexCleanupWorktreeRequest{
			Category: category, InactiveDays: group.InactiveDays,
			WorktreePath: group.WorktreePath, RootProjectPath: group.RootProjectPath,
			Revision: group.Revision, RootThreadIDs: []string{group.Threads[0].ID},
		})
	}
	if _, err := f.codexDB.Exec("UPDATE threads SET is_pinned=1 WHERE id='changed'"); err != nil {
		t.Fatal(err)
	}
	var results []DeleteCodexCleanupWorktreeResult
	var errorsByGroup []error
	err = f.service.deleteCodexCleanupBatch(ctx, f.codexHome, requests, func(_ DeleteCodexCleanupWorktreeRequest, result DeleteCodexCleanupWorktreeResult, err error) {
		results = append(results, result)
		errorsByGroup = append(errorsByGroup, err)
	}, func(_ context.Context, ids []string, _ func(context.Context, string) error, _ func(codexapp.ThreadDeleteProgress)) ([]string, error) {
		if !slices.Equal(ids, []string{"eligible"}) {
			t.Fatalf("provider received unexpected trees: %v", ids)
		}
		if _, err := f.codexDB.Exec("DELETE FROM threads WHERE id='eligible'"); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(secondFile); err != nil {
			t.Fatal(err)
		}
		return ids, nil
	})
	if err != nil || len(results) != 2 {
		t.Fatalf("batch error = %v, receipts = %#v", err, results)
	}
	if errorsByGroup[0] == nil || results[0].WorktreePath != first || results[0].VerifiedReclaimedBytes != 0 {
		t.Fatalf("changed group receipt = %#v, %v", results[0], errorsByGroup[0])
	}
	if errorsByGroup[1] != nil || results[1].WorktreePath != second || !results[1].Verified ||
		results[1].VerifiedReclaimedBytes != overview.Audits[CodexCleanupMissing].RecoverableBytes {
		t.Fatalf("successful group receipt = %#v, %v", results[1], errorsByGroup[1])
	}
	if _, err := os.Stat(firstFile); err != nil {
		t.Fatalf("pinned rollout was not retained: %v", err)
	}
}

func TestDeleteCodexCleanupBatchVerifiesInFlightGroupAfterCancel(t *testing.T) {
	f := newCodexCleanupFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	older := time.Now().Add(-45 * 24 * time.Hour)
	first := f.addDeletedWorktree(t, "in-flight", older, false)
	second := f.addDeletedWorktree(t, "queued", older, false)
	firstFile := f.addThread(t, cleanupThreadFixture{ID: "in-flight", CWD: first, LastActivity: older})
	secondFile := f.addThread(t, cleanupThreadFixture{ID: "queued", CWD: second, LastActivity: older})
	audit, err := f.service.AuditCodexSessionStorage(ctx, CodexCleanupAuditOptions{})
	if err != nil || len(audit.Groups) != 2 {
		t.Fatalf("audit = %#v, %v", audit, err)
	}
	var requests []DeleteCodexCleanupWorktreeRequest
	for _, group := range audit.Groups {
		requests = append(requests, DeleteCodexCleanupWorktreeRequest{
			WorktreePath: group.WorktreePath, RootProjectPath: group.RootProjectPath,
			Revision: group.Revision, RootThreadIDs: []string{group.Threads[0].ID},
		})
	}
	var results []DeleteCodexCleanupWorktreeResult
	err = f.service.deleteCodexCleanupBatch(ctx, f.codexHome, requests, func(_ DeleteCodexCleanupWorktreeRequest, result DeleteCodexCleanupWorktreeResult, _ error) {
		results = append(results, result)
	}, func(deleteCtx context.Context, ids []string, _ func(context.Context, string) error, _ func(codexapp.ThreadDeleteProgress)) ([]string, error) {
		if !slices.Equal(ids, []string{"in-flight"}) {
			t.Fatalf("provider received unexpected trees: %v", ids)
		}
		if _, err := f.codexDB.Exec("DELETE FROM threads WHERE id='in-flight'"); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(firstFile); err != nil {
			t.Fatal(err)
		}
		cancel()
		return nil, deleteCtx.Err()
	})
	if !errors.Is(err, context.Canceled) || len(results) != 1 || !results[0].Verified || results[0].VerifiedReclaimedBytes == 0 {
		t.Fatalf("cancel without provider reply = %#v, %v", results, err)
	}
	if _, err := os.Stat(secondFile); err != nil {
		t.Fatalf("queued rollout was not retained: %v", err)
	}
}

func TestDeleteCodexCleanupBatchRechecksWaitingConversations(t *testing.T) {
	f := newCodexCleanupFixture(t)
	ctx := context.Background()
	old := time.Now().Add(-45 * 24 * time.Hour)
	folder := f.addDeletedWorktree(t, "waiting", old, false)
	files := make(map[string]string)
	for _, id := range []string{"first", "opened", "updated", "new-child", "sibling"} {
		files[id] = f.addThread(t, cleanupThreadFixture{ID: id, CWD: folder, LastActivity: old})
	}
	// The largest root goes first, then LCR must recheck the rest of the folder.
	bigRollout, err := os.ReadFile(files["first"])
	if err != nil {
		t.Fatal(err)
	}
	event := fmt.Sprintf("{\"type\":\"event_msg\",\"payload\":{\"type\":\"user_message\",\"message\":%q}}\n", strings.Repeat("x", 1024))
	if err := os.WriteFile(files["first"], append(bigRollout, event...), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(files["first"], old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := f.codexDB.Exec("CREATE TABLE thread_spawn_edges (child_thread_id TEXT PRIMARY KEY, parent_thread_id TEXT)"); err != nil {
		t.Fatal(err)
	}
	audit, err := f.service.AuditCodexSessionStorage(ctx, CodexCleanupAuditOptions{})
	if err != nil || len(audit.Groups) != 1 || audit.Groups[0].RootThreadCount != len(files) {
		t.Fatalf("initial groups = %+v, error = %v", audit.Groups, err)
	}
	var loaded []string
	group := audit.Groups[0]
	request := DeleteCodexCleanupWorktreeRequest{
		Category: group.Category, InactiveDays: group.InactiveDays,
		WorktreePath: group.WorktreePath, RootProjectPath: group.RootProjectPath, Revision: group.Revision,
		RootThreadIDs:          []string{"first", "opened", "updated", "new-child", "sibling"},
		CurrentLoadedThreadIDs: func() []string { return loaded },
	}
	var receipt DeleteCodexCleanupWorktreeResult
	err = f.service.deleteCodexCleanupBatch(ctx, f.codexHome, []DeleteCodexCleanupWorktreeRequest{request}, func(_ DeleteCodexCleanupWorktreeRequest, result DeleteCodexCleanupWorktreeResult, _ error) {
		receipt = result
	}, func(ctx context.Context, ids []string, check func(context.Context, string) error, _ func(codexapp.ThreadDeleteProgress)) ([]string, error) {
		if ids[0] != "first" {
			t.Fatalf("largest root should be first, got %v", ids)
		}
		var deleted []string
		for _, id := range ids {
			if err := check(ctx, id); err != nil {
				continue
			}
			if id != "first" && id != "sibling" {
				t.Fatalf("%s should have been skipped", id)
			}
			if _, err := f.codexDB.Exec("DELETE FROM threads WHERE id = ?", id); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(files[id]); err != nil {
				t.Fatal(err)
			}
			deleted = append(deleted, id)
			if id == "first" {
				loaded = []string{"opened"}
				if _, err := f.codexDB.Exec("UPDATE threads SET updated_at = ? WHERE id = 'updated'", time.Now().Unix()); err != nil {
					t.Fatal(err)
				}
				f.addThread(t, cleanupThreadFixture{ID: "spawned-during-cleanup", CWD: folder, ParentID: "new-child", LastActivity: time.Now()})
				if _, err := f.codexDB.Exec("INSERT INTO thread_spawn_edges VALUES ('spawned-during-cleanup', 'new-child')"); err != nil {
					t.Fatal(err)
				}
			}
		}
		return deleted, nil
	})
	if err != nil || receipt.DeletedRootThreads != 2 || receipt.SafetySkippedRoots != 3 || receipt.VerifiedReclaimedBytes <= 0 {
		t.Fatalf("receipt = %+v, error = %v", receipt, err)
	}
}

func TestCodexCleanupScopedAuditOnlyOpensSelectedIndependentRollouts(t *testing.T) {
	f := newCodexCleanupFixture(t)
	ctx := context.Background()
	older := time.Now().Add(-45 * 24 * time.Hour)
	selected := f.addDeletedWorktree(t, "selected", older, false)
	f.addThread(t, cleanupThreadFixture{ID: "selected", CWD: selected, LastActivity: older})
	f.addThread(t, cleanupThreadFixture{ID: "child", CWD: selected, ParentID: "selected", AgentRole: "worker", LastActivity: older})
	for i := range 20 {
		id := fmt.Sprintf("other-%d", i)
		path := f.addDeletedWorktree(t, id, older, false)
		f.addThread(t, cleanupThreadFixture{ID: id, CWD: path, LastActivity: older})
	}
	input, err := f.service.readCodexCleanupInventory(ctx, false, false)
	if err != nil {
		t.Fatal(err)
	}
	input.inspected = make(map[string]codexCleanupInspection)
	scoped, err := auditCodexCleanupInventory(ctx, CodexCleanupAuditOptions{worktreePath: selected}, input, false)
	if err != nil || len(scoped.Groups) != 1 || scoped.Groups[0].DescendantCount != 1 || len(input.inspected) != 2 {
		t.Fatalf("scoped results = %#v, inspected %d rollouts, error %v", scoped.Groups, len(input.inspected), err)
	}
	whole, err := f.service.AuditCodexSessionStorage(ctx, CodexCleanupAuditOptions{})
	if err != nil || len(whole.Groups) != 21 {
		t.Fatalf("full audit returned %d groups, error %v", len(whole.Groups), err)
	}
	for _, group := range whole.Groups {
		if group.WorktreePath == selected {
			if group.Revision != scoped.Groups[0].Revision || group.RecoverableBytes != scoped.Groups[0].RecoverableBytes {
				t.Fatal("selected preview changed under scoped revalidation")
			}
			return
		}
	}
	t.Fatal("selected folder missing from broad audit")
}
