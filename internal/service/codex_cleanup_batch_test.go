package service

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"lcroom/internal/codexapp"
)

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
	}, func(_ context.Context, ids []string, _ func(codexapp.ThreadDeleteProgress)) ([]string, error) {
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
	}, func(deleteCtx context.Context, ids []string, _ func(codexapp.ThreadDeleteProgress)) ([]string, error) {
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
