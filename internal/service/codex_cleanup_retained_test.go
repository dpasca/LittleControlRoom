package service

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/codexstate"
	"lcroom/internal/store"
)

func TestCodexCleanupRetainedWithoutDeletionRecords(t *testing.T) {
	fixture := newCodexCleanupFixture(t)
	cwd := filepath.Join(fixture.worktreeBase, "kept-project")
	fixture.addThread(t, cleanupThreadFixture{ID: "kept", CWD: cwd, LastActivity: time.Now()})
	audit, err := fixture.service.AuditCodexSessionStorage(context.Background(), CodexCleanupAuditOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(audit.Groups) != 0 || audit.Storage.files != nil {
		t.Fatal("retained-only audit must release inventory and have no deletion candidates")
	}
	for _, group := range audit.Retained {
		if group.Path == cwd && group.Bytes > 0 && group.Files == 1 {
			return
		}
	}
	t.Fatalf("retained project absent without deletion records: %#v", audit.Retained)
}

func TestCodexCleanupRetainedAccountsForFilesOnce(t *testing.T) {
	home := t.TempDir()
	file := func(name string) string { return filepath.Join(home, "sessions", name) }
	audit := CodexCleanupAudit{
		Storage: CodexCleanupStorage{files: map[string]int64{
			file("eligible"): 100, file("kept"): 50, file("unknown"): 20,
			file("ambiguous"): 30, filepath.Join(home, "cache", "data"): 10,
		}},
		Groups: []CodexCleanupWorktreeGroup{{Threads: []CodexCleanupThread{{RolloutFiles: []CodexCleanupRolloutFile{{Path: file("eligible")}}}}}},
	}
	threads := []codexstate.Thread{
		{RolloutPath: file("eligible"), CWD: "/repo-old"},
		{RolloutPath: file("kept"), CWD: "/repo-old"},
		{RolloutPath: file("kept"), CWD: "/repo-old"},
		{RolloutPath: file("ambiguous"), CWD: "/a"},
		{RolloutPath: file("ambiguous"), CWD: "/b"},
	}
	groups := buildCodexCleanupRetained(audit, threads, map[string]store.DeletedWorktreeRecord{
		"/repo-old": {RootPath: "/repo"},
	}, home)
	var total int64
	var files int
	for _, group := range groups {
		total += group.Bytes
		files += group.Files
		if group.Path == "/repo-old" && (group.Bytes != 50 || group.Files != 1 || group.ProjectPath != "/repo") {
			t.Fatalf("bad project attribution: %#v", group)
		}
		if group.Name == "Unattributed session files" && (group.Bytes != 50 || group.Files != 2) {
			t.Fatalf("bad unknown ownership: %#v", group)
		}
	}
	if total != 110 || files != 4 || len(groups) != 3 || groups[len(groups)-1].Name != "cache" {
		t.Fatalf("retained accounting: %#v", groups)
	}
}

func TestCodexCleanupOverviewAccountsForAllModesAndKeptBytes(t *testing.T) {
	f := newCodexCleanupFixture(t)
	now := time.Now()
	old := now.Add(-45 * 24 * time.Hour)
	missing := filepath.Join(f.worktreeBase, "manual")
	recorded := f.addDeletedWorktree(t, "recorded", old, false)
	pinned := f.addDeletedWorktree(t, "pinned", old, true)
	unrelated := filepath.Join(f.worktreeBase, "unrelated")
	if err := os.Mkdir(unrelated, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, thread := range []cleanupThreadFixture{
		{ID: "manual", CWD: missing, LastActivity: old},
		{ID: "child", CWD: missing, ParentID: "manual", AgentRole: "worker", LastActivity: old},
		{ID: "loaded", CWD: missing, LastActivity: old},
		{ID: "loaded-child", CWD: missing, ParentID: "loaded", AgentRole: "worker", LastActivity: old},
		{ID: "recent", CWD: missing, LastActivity: now.Add(-14 * 24 * time.Hour)},
		{ID: "recorded", CWD: recorded, LastActivity: old},
		{ID: "pinned", CWD: pinned, LastActivity: old},
		{ID: "stale", CWD: f.rootPath, LastActivity: old},
		{ID: "newest", CWD: f.rootPath, LastActivity: now.Add(-time.Hour)},
		{ID: "external", CWD: "/Volumes/offline/workspace", LastActivity: old},
		{ID: "unverified-parent", CWD: filepath.Join(f.worktreeBase, "unverified", "workspace"), LastActivity: old},
		{ID: "dangling-child", CWD: unrelated, ParentID: "vanished-root", AgentRole: "worker", LastActivity: old},
	} {
		f.addThread(t, thread)
	}
	result, err := f.service.AuditCodexCleanupOverview(context.Background(), CodexCleanupAuditOptions{
		Now: now, InactiveDays: 30, LoadedThreadIDs: []string{"loaded-child"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[CodexCleanupCategory]string{
		CodexCleanupOrphaned: "recorded", CodexCleanupStale: "stale", CodexCleanupMissing: "manual",
	}
	var accounted int64
	for mode, id := range want {
		audit := result.Audits[mode]
		if len(audit.Groups) != 1 || len(audit.Groups[0].Threads) != 1 || audit.Groups[0].Threads[0].ID != id {
			t.Fatalf("%s: expected only %s, got %#v", mode.Label(), id, audit.Groups)
		}
		accounted += audit.RecoverableBytes
	}
	if got := result.Audits[CodexCleanupMissing].EligibleDescendants; got != 1 {
		t.Fatalf("missing descendants = %d, want 1", got)
	}
	reasons := make(map[string]int)
	for _, group := range result.Retained {
		accounted += group.Bytes
		reasons[group.Reason] += group.Files
	}
	for reason, count := range map[string]int{retainedPinned: 1, retainedRecent: 1, retainedLoaded: 2, retainedNewest: 1, retainedExternal: 1, retainedMissingParent: 1} {
		if reasons[reason] != count {
			t.Errorf("%s: got %d files, want %d (all reasons: %v)", reason, reasons[reason], count, reasons)
		}
	}
	if total := result.Audits[CodexCleanupOrphaned].Storage.TotalBytes; accounted != total {
		t.Fatalf("accounted bytes %d, inventory %d", accounted, total)
	}
}

func TestCodexCleanupOverviewMeasuresActivityFromIndexAndFile(t *testing.T) {
	f := newCodexCleanupFixture(t)
	now := time.Now().Truncate(time.Second)
	old := now.Add(-31 * 24 * time.Hour)
	week := now.Add(-7 * 24 * time.Hour)
	monthFile := f.addThread(t, cleanupThreadFixture{ID: "month", CWD: f.rootPath, LastActivity: old})
	weekFile := f.addThread(t, cleanupThreadFixture{ID: "week", CWD: f.rootPath, LastActivity: week})
	recentFile := f.addThread(t, cleanupThreadFixture{ID: "recent-file", CWD: f.rootPath, LastActivity: old})
	if err := os.Chtimes(recentFile, now, now); err != nil {
		t.Fatal(err)
	}
	unindexed := filepath.Join(f.codexHome, "sessions", "unindexed.jsonl")
	if err := os.WriteFile(unindexed, []byte("unknown activity"), 0o600); err != nil {
		t.Fatal(err)
	}
	monthInfo, err := os.Stat(monthFile)
	if err != nil {
		t.Fatal(err)
	}
	weekInfo, err := os.Stat(weekFile)
	if err != nil {
		t.Fatal(err)
	}
	overview, err := f.service.AuditCodexCleanupOverview(context.Background(), CodexCleanupAuditOptions{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	if overview.InactiveSessionBytes7Days != monthInfo.Size()+weekInfo.Size() ||
		overview.InactiveSessionBytes30Days != monthInfo.Size() ||
		overview.UnknownSessionActivityBytes != int64(len("unknown activity")) {
		t.Fatalf("activity totals: week=%d month=%d unknown=%d", overview.InactiveSessionBytes7Days, overview.InactiveSessionBytes30Days, overview.UnknownSessionActivityBytes)
	}
}

func TestCodexCleanupMissingDeletionRejectsRecreatedFolder(t *testing.T) {
	f := newCodexCleanupFixture(t)
	ctx := context.Background()
	cwd := filepath.Join(f.worktreeBase, "missing")
	f.addThread(t, cleanupThreadFixture{ID: "missing", CWD: cwd})
	audit, err := f.service.AuditCodexSessionStorage(ctx, CodexCleanupAuditOptions{Category: CodexCleanupMissing})
	if err != nil || len(audit.Groups) != 1 {
		t.Fatalf("missing preview: %#v, %v", audit.Groups, err)
	}
	if err := os.Mkdir(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	g := audit.Groups[0]
	f.service.codexThreadDeleter = func(context.Context, string, []string, func(codexapp.ThreadDeleteProgress)) ([]string, error) {
		t.Fatal("Codex delete must never be called")
		return nil, nil
	}
	_, err = f.service.DeleteCodexCleanupWorktree(ctx, DeleteCodexCleanupWorktreeRequest{
		Category: g.Category, InactiveDays: g.InactiveDays, WorktreePath: g.WorktreePath,
		RootProjectPath: g.RootProjectPath, Revision: g.Revision, RootThreadIDs: []string{"missing"},
	})
	if err == nil || !strings.Contains(err.Error(), "no longer eligible") {
		t.Fatalf("recreated folder deletion error: %v", err)
	}
}

func TestCodexCleanupMissingKeepsUnverifiedNativeDescendant(t *testing.T) {
	f := newCodexCleanupFixture(t)
	cwd := filepath.Join(f.worktreeBase, "missing")
	f.addThread(t, cleanupThreadFixture{ID: "known-root", CWD: cwd})
	f.addThread(t, cleanupThreadFixture{ID: "other-root", CWD: filepath.Join(f.worktreeBase, "other")})
	if _, err := f.codexDB.Exec(`
		CREATE TABLE thread_spawn_edges (child_thread_id TEXT PRIMARY KEY, parent_thread_id TEXT);
		INSERT INTO thread_spawn_edges VALUES ('unindexed-child', 'known-root');
	`); err != nil {
		t.Fatal(err)
	}
	audit, err := f.service.AuditCodexSessionStorage(context.Background(), CodexCleanupAuditOptions{Category: CodexCleanupMissing})
	if err != nil || len(audit.Groups) != 1 || audit.Groups[0].Threads[0].ID != "other-root" {
		t.Fatalf("unverified native edge should block only its own tree: %#v, %v", audit.Groups, err)
	}
}
