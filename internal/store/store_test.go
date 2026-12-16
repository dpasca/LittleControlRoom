package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"lcroom/internal/model"
)

func TestListProjectsScopeFiltering(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/in-scope",
		Name:           "in-scope",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert in-scope project: %v", err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/historical",
		Name:           "historical",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        false,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert historical project: %v", err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/archived",
		Name:           "archived",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		Archived:       true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert archived project: %v", err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/forgotten",
		Name:           "forgotten",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		Forgotten:      true,
		InScope:        true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert forgotten project: %v", err)
	}

	currentOnly, err := st.ListProjects(ctx, false)
	if err != nil {
		t.Fatalf("list current-only projects: %v", err)
	}
	if len(currentOnly) != 1 {
		t.Fatalf("expected 1 current-scope project, got %d", len(currentOnly))
	}
	if currentOnly[0].Path != "/tmp/in-scope" {
		t.Fatalf("unexpected current-scope project path: %s", currentOnly[0].Path)
	}

	allProjects, err := st.ListProjects(ctx, true)
	if err != nil {
		t.Fatalf("list all projects: %v", err)
	}
	if len(allProjects) != 3 {
		t.Fatalf("expected 3 non-forgotten projects when including historical, got %d", len(allProjects))
	}
	archivedFound := false
	for _, project := range allProjects {
		if project.Path == "/tmp/archived" && project.Archived {
			archivedFound = true
		}
	}
	if !archivedFound {
		t.Fatalf("expected archived project in historical list, got %#v", allProjects)
	}
}

func TestListLinkedWorktreePathsForRoot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	rootPath := "/tmp/repo"
	states := []model.ProjectState{
		{Path: rootPath, Name: "repo", Status: model.StatusIdle, PresentOnDisk: true, WorktreeRootPath: rootPath, WorktreeKind: model.WorktreeKindMain, UpdatedAt: now},
		{Path: "/tmp/repo--active", Name: "active", Status: model.StatusIdle, PresentOnDisk: true, WorktreeRootPath: rootPath, WorktreeKind: model.WorktreeKindLinked, UpdatedAt: now},
		{Path: "/tmp/repo--legacy-root", Name: "legacy-root", Status: model.StatusIdle, PresentOnDisk: true, WorktreeRootPath: rootPath + "/./", WorktreeKind: model.WorktreeKindLinked, UpdatedAt: now},
		{Path: "/tmp/repo--forgotten-present", Name: "forgotten-present", Status: model.StatusIdle, PresentOnDisk: true, WorktreeRootPath: rootPath, WorktreeKind: model.WorktreeKindLinked, Forgotten: true, UpdatedAt: now},
		{Path: "/tmp/repo--forgotten-missing", Name: "forgotten-missing", Status: model.StatusIdle, PresentOnDisk: false, WorktreeRootPath: rootPath, WorktreeKind: model.WorktreeKindLinked, Forgotten: true, UpdatedAt: now},
		{Path: "/tmp/other--linked", Name: "other", Status: model.StatusIdle, PresentOnDisk: true, WorktreeRootPath: "/tmp/other", WorktreeKind: model.WorktreeKindLinked, UpdatedAt: now},
	}
	for _, state := range states {
		if err := st.UpsertProjectState(ctx, state); err != nil {
			t.Fatalf("upsert %s: %v", state.Path, err)
		}
	}

	got, err := st.ListLinkedWorktreePathsForRoot(ctx, rootPath)
	if err != nil {
		t.Fatalf("ListLinkedWorktreePathsForRoot() error = %v", err)
	}
	want := []string{"/tmp/repo--active", "/tmp/repo--forgotten-present", "/tmp/repo--legacy-root"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ListLinkedWorktreePathsForRoot() = %#v, want %#v", got, want)
	}
}

func TestOpenReconcilesLinkedWorktreeWithArchivedRoot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}

	now := time.Now()
	rootPath := "/tmp/archived-repo"
	worktreePath := "/tmp/archived-repo--feature"
	for _, state := range []model.ProjectState{
		{
			Path:             rootPath,
			Name:             "archived-repo",
			Status:           model.StatusIdle,
			PresentOnDisk:    true,
			WorktreeRootPath: rootPath,
			WorktreeKind:     model.WorktreeKindMain,
			InScope:          true,
			Archived:         true,
			UpdatedAt:        now,
		},
		{
			Path:             worktreePath,
			Name:             "archived-repo--feature",
			Status:           model.StatusIdle,
			PresentOnDisk:    true,
			WorktreeRootPath: rootPath + "/./",
			WorktreeKind:     model.WorktreeKindLinked,
			InScope:          true,
			Archived:         false,
			UpdatedAt:        now,
		},
	} {
		if err := st.UpsertProjectState(ctx, state); err != nil {
			_ = st.Close()
			t.Fatalf("seed %s: %v", state.Path, err)
		}
	}
	before, err := st.GetProjectSummary(ctx, worktreePath, true)
	if err != nil {
		_ = st.Close()
		t.Fatalf("get worktree before reopen: %v", err)
	}
	if before.Archived {
		_ = st.Close()
		t.Fatal("test setup should retain the legacy active worktree state before reopen")
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}

	st, err = Open(dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer st.Close()

	after, err := st.GetProjectSummary(ctx, worktreePath, true)
	if err != nil {
		t.Fatalf("get worktree after reopen: %v", err)
	}
	if !after.Archived {
		t.Fatalf("linked worktree archived = false after reopen, want inherited archived root state: %#v", after)
	}
	active, err := st.ListProjects(ctx, false)
	if err != nil {
		t.Fatalf("list active projects: %v", err)
	}
	if len(active) != 0 {
		t.Fatalf("archived repository family should not remain active after reconciliation: %#v", active)
	}
}

func TestProjectCategoryAssignmentAndDelete(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/category-demo"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:          projectPath,
		Name:          "category-demo",
		Status:        model.StatusIdle,
		PresentOnDisk: true,
		InScope:       true,
		UpdatedAt:     time.Now(),
	}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	category, err := st.CreateProjectCategory(ctx, "Client Work")
	if err != nil {
		t.Fatalf("CreateProjectCategory() error = %v", err)
	}
	if err := st.SetResourceCategory(ctx, model.CategoryResourceProject, projectPath, category.ID); err != nil {
		t.Fatalf("SetResourceCategory() error = %v", err)
	}
	summary, err := st.GetProjectSummary(ctx, projectPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary() error = %v", err)
	}
	if summary.CategoryID != category.ID || summary.CategoryName != "Client Work" {
		t.Fatalf("summary category = %q/%q, want %q/Client Work", summary.CategoryID, summary.CategoryName, category.ID)
	}
	if _, err := st.DeleteProjectCategory(ctx, "client work"); err != nil {
		t.Fatalf("DeleteProjectCategory() error = %v", err)
	}
	summary, err = st.GetProjectSummary(ctx, projectPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary() after delete error = %v", err)
	}
	if summary.CategoryID != "" || summary.CategoryName != "" {
		t.Fatalf("summary category after delete = %q/%q, want Main", summary.CategoryID, summary.CategoryName)
	}
}

func TestUpsertProjectStateKeepsManualProjectVisibleAgainstStaleSnapshot(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC()
	projectPath := "/tmp/portfolio"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:          projectPath,
		Name:          "portfolio",
		Status:        model.StatusIdle,
		PresentOnDisk: true,
		ManuallyAdded: true,
		InScope:       true,
		Archived:      false,
		UpdatedAt:     now,
	}); err != nil {
		t.Fatalf("seed manual project: %v", err)
	}

	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:          projectPath,
		Name:          "portfolio",
		Status:        model.StatusIdle,
		PresentOnDisk: true,
		ManuallyAdded: false,
		InScope:       false,
		Archived:      true,
		UpdatedAt:     now.Add(time.Second),
	}); err != nil {
		t.Fatalf("stale upsert: %v", err)
	}

	summary, err := st.GetProjectSummary(ctx, projectPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary() error = %v", err)
	}
	if !summary.ManuallyAdded || !summary.InScope || summary.Archived {
		t.Fatalf("manual visibility flags were not preserved: %#v", summary)
	}
}

func TestProjectPreferredSessionSourceSurvivesStateRefresh(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC()
	projectPath := "/tmp/provider-preference"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:          projectPath,
		Name:          "provider-preference",
		Status:        model.StatusIdle,
		PresentOnDisk: true,
		InScope:       true,
		UpdatedAt:     now,
	}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if err := st.SetProjectPreferredSessionSource(ctx, projectPath, model.SessionSourceLCAgent); err != nil {
		t.Fatalf("set preferred session source: %v", err)
	}

	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:          projectPath,
		Name:          "provider-preference",
		Status:        model.StatusIdle,
		PresentOnDisk: true,
		InScope:       true,
		UpdatedAt:     now.Add(time.Second),
	}); err != nil {
		t.Fatalf("refresh project state: %v", err)
	}

	summary, err := st.GetProjectSummary(ctx, projectPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary() error = %v", err)
	}
	if summary.PreferredSessionSource != model.SessionSourceLCAgent {
		t.Fatalf("preferred source = %q, want %q", summary.PreferredSessionSource, model.SessionSourceLCAgent)
	}
}

func TestOpenExistingReadsWhileHostHoldsWriteLock(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")

	host, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open host store: %v", err)
	}
	defer host.Close()
	if err := host.UpsertProjectState(ctx, model.ProjectState{Path: "/tmp/open-existing", Name: "open-existing", Status: model.StatusIdle, InScope: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	tx, err := host.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatalf("begin host write transaction: %v", err)
	}
	defer func() { _ = tx.Rollback() }()

	helper, err := OpenExisting(dbPath)
	if err != nil {
		t.Fatalf("OpenExisting() error = %v", err)
	}
	defer helper.Close()
	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	projects, err := helper.ListProjects(readCtx, true)
	if err != nil {
		t.Fatalf("ListProjects() while host holds the write lock error = %v", err)
	}
	if len(projects) != 1 {
		t.Fatalf("projects = %d, want 1", len(projects))
	}
}

func TestOpenExistingInitializesMissingDatabase(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	st, err := OpenExisting(filepath.Join(t.TempDir(), "nested", "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("OpenExisting() error = %v", err)
	}
	defer st.Close()
	if _, err := st.ListProjects(ctx, true); err != nil {
		t.Fatalf("ListProjects() on a fresh database error = %v", err)
	}
}

func TestProjectLastOpenedSessionSourceSurvivesRefreshAndMove(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC()
	oldPath := "/tmp/last-opened-old"
	newPath := "/tmp/last-opened-new"
	state := model.ProjectState{
		Path:          oldPath,
		Name:          "last-opened",
		Status:        model.StatusIdle,
		PresentOnDisk: true,
		InScope:       true,
		UpdatedAt:     now,
	}
	if err := st.UpsertProjectState(ctx, state); err != nil {
		t.Fatalf("seed project: %v", err)
	}
	if err := st.SetProjectLastOpenedSessionSource(ctx, oldPath, model.SessionSourceClaudeCode); err != nil {
		t.Fatalf("set last opened session source: %v", err)
	}
	state.UpdatedAt = now.Add(time.Second)
	if err := st.UpsertProjectState(ctx, state); err != nil {
		t.Fatalf("refresh project state: %v", err)
	}

	summary, err := st.GetProjectSummary(ctx, oldPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary() error = %v", err)
	}
	if summary.LastOpenedSessionSource != model.SessionSourceClaudeCode {
		t.Fatalf("last opened source = %q, want %q", summary.LastOpenedSessionSource, model.SessionSourceClaudeCode)
	}
	detail, err := st.GetProjectDetail(ctx, oldPath, 1)
	if err != nil {
		t.Fatalf("GetProjectDetail() error = %v", err)
	}
	if detail.Summary.LastOpenedSessionSource != model.SessionSourceClaudeCode {
		t.Fatalf("detail last opened source = %q, want %q", detail.Summary.LastOpenedSessionSource, model.SessionSourceClaudeCode)
	}

	if err := st.MoveProjectPath(ctx, oldPath, newPath, now); err != nil {
		t.Fatalf("MoveProjectPath() error = %v", err)
	}
	moved, err := st.GetProjectSummary(ctx, newPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary(moved) error = %v", err)
	}
	if moved.LastOpenedSessionSource != model.SessionSourceClaudeCode {
		t.Fatalf("moved last opened source = %q, want %q", moved.LastOpenedSessionSource, model.SessionSourceClaudeCode)
	}

	if err := st.SetProjectLastOpenedSessionSource(ctx, "/tmp/last-opened-missing", model.SessionSourceCodex); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("set on unknown project error = %v, want sql.ErrNoRows", err)
	}
}

func TestProjectMissingSincePersistsUntilRediscovered(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/repo--gone"
	missingAt := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	later := missingAt.Add(time.Hour)
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:             projectPath,
		Name:             "repo--gone",
		Status:           model.StatusIdle,
		PresentOnDisk:    false,
		WorktreeKind:     model.WorktreeKindLinked,
		WorktreeRootPath: "/tmp/repo",
		Forgotten:        true,
		InScope:          true,
		UpdatedAt:        missingAt,
	}); err != nil {
		t.Fatalf("upsert missing project: %v", err)
	}

	var missingSince sql.NullInt64
	if err := st.db.QueryRowContext(ctx, `SELECT missing_since FROM projects WHERE path = ?`, projectPath).Scan(&missingSince); err != nil {
		t.Fatalf("read missing_since: %v", err)
	}
	if !missingSince.Valid || missingSince.Int64 != missingAt.Unix() {
		t.Fatalf("missing_since = %#v, want %d", missingSince, missingAt.Unix())
	}

	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:             projectPath,
		Name:             "repo--gone",
		Status:           model.StatusIdle,
		PresentOnDisk:    false,
		WorktreeKind:     model.WorktreeKindLinked,
		WorktreeRootPath: "/tmp/repo",
		Forgotten:        true,
		InScope:          true,
		UpdatedAt:        later,
	}); err != nil {
		t.Fatalf("refresh missing project: %v", err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT missing_since FROM projects WHERE path = ?`, projectPath).Scan(&missingSince); err != nil {
		t.Fatalf("read refreshed missing_since: %v", err)
	}
	if !missingSince.Valid || missingSince.Int64 != missingAt.Unix() {
		t.Fatalf("refreshed missing_since = %#v, want original %d", missingSince, missingAt.Unix())
	}

	if err := st.SetProjectPresence(ctx, projectPath, true); err != nil {
		t.Fatalf("mark present: %v", err)
	}
	if err := st.db.QueryRowContext(ctx, `SELECT missing_since FROM projects WHERE path = ?`, projectPath).Scan(&missingSince); err != nil {
		t.Fatalf("read rediscovered missing_since: %v", err)
	}
	if missingSince.Valid {
		t.Fatalf("rediscovered missing_since = %#v, want NULL", missingSince)
	}
}

func TestDeleteExpiredMissingLinkedWorktreesKeepsProtectedRows(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	expiredAt := now.Add(-8 * 24 * time.Hour)
	recentAt := now.Add(-3 * 24 * time.Hour)
	seed := func(path string, updatedAt time.Time, pinned, withSession bool) {
		t.Helper()
		state := model.ProjectState{
			Path:             path,
			Name:             filepath.Base(path),
			Status:           model.StatusIdle,
			PresentOnDisk:    false,
			WorktreeKind:     model.WorktreeKindLinked,
			WorktreeRootPath: "/tmp/repo",
			Forgotten:        true,
			InScope:          true,
			Pinned:           pinned,
			UpdatedAt:        updatedAt,
		}
		if withSession {
			state.Sessions = []model.SessionEvidence{{
				SessionID:           "session-" + filepath.Base(path),
				ProjectPath:         path,
				DetectedProjectPath: path,
				SessionFile:         filepath.Join(t.TempDir(), "session.jsonl"),
				Format:              "modern",
				StartedAt:           updatedAt,
				LastEventAt:         updatedAt,
			}}
		}
		if err := st.UpsertProjectState(ctx, state); err != nil {
			t.Fatalf("seed %s: %v", path, err)
		}
	}

	expiredPath := "/tmp/repo--expired"
	recentPath := "/tmp/repo--recent"
	pinnedPath := "/tmp/repo--pinned"
	openTodoPath := "/tmp/repo--open-todo"
	resumablePath := "/tmp/repo--resumable-session"
	indexedPath := "/tmp/repo--codex-index-only"
	seed(expiredPath, expiredAt, false, false)
	seed(recentPath, recentAt, false, false)
	seed(pinnedPath, expiredAt, true, false)
	seed(openTodoPath, expiredAt, false, false)
	seed(resumablePath, expiredAt, false, true)
	seed(indexedPath, expiredAt, false, false)
	if _, err := st.AddTodo(ctx, openTodoPath, "Keep the tombstone while work is open"); err != nil {
		t.Fatalf("add open todo: %v", err)
	}
	if _, err := st.QueueSessionClassification(ctx, model.SessionClassification{
		SessionID:       "expired-classification",
		ProjectPath:     expiredPath,
		SessionFile:     "expired-session.jsonl",
		SessionFormat:   "modern",
		SnapshotHash:    "expired-hash",
		Status:          model.ClassificationPending,
		SourceUpdatedAt: expiredAt,
		CreatedAt:       expiredAt,
		UpdatedAt:       expiredAt,
	}, 0); err != nil {
		t.Fatalf("queue classification: %v", err)
	}

	count, err := st.DeleteExpiredMissingLinkedWorktrees(ctx, now, 7*24*time.Hour, map[string]bool{indexedPath: true})
	if err != nil {
		t.Fatalf("DeleteExpiredMissingLinkedWorktrees() error = %v", err)
	}
	if count != 1 {
		t.Fatalf("DeleteExpiredMissingLinkedWorktrees() count = %d, want 1", count)
	}
	if _, err := st.GetProjectDetail(ctx, expiredPath, 5); err == nil || !strings.Contains(err.Error(), "project not found") {
		t.Fatalf("expired project lookup error = %v, want project not found", err)
	}
	for _, path := range []string{recentPath, pinnedPath, openTodoPath, resumablePath, indexedPath} {
		if _, err := st.GetProjectDetail(ctx, path, 5); err != nil {
			t.Fatalf("protected project %s should remain: %v", path, err)
		}
	}
	var classificationCount int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_classifications WHERE project_path = ?`, expiredPath).Scan(&classificationCount); err != nil {
		t.Fatalf("count classification rows: %v", err)
	}
	if classificationCount != 0 {
		t.Fatalf("expired classification rows = %d, want 0", classificationCount)
	}
}

func TestSearchContextFindsProjectAssessmentSummaries(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	sessionFile := filepath.Join(t.TempDir(), "fcx-session.jsonl")
	if err := os.WriteFile(sessionFile, []byte(`{"type":"event_msg","payload":{"type":"user_message","message":"What should we do next?"}}`+"\n"), 0o644); err != nil {
		t.Fatalf("write session file: %v", err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/okmain",
		Name:           "okmain",
		Status:         model.StatusIdle,
		AttentionScore: 12,
		PresentOnDisk:  true,
		InScope:        true,
		UpdatedAt:      now,
		Sessions: []model.SessionEvidence{{
			SessionID:           "ses_fcx_summary",
			ProjectPath:         "/tmp/okmain",
			DetectedProjectPath: "/tmp/okmain",
			SessionFile:         sessionFile,
			Format:              "modern",
			SnapshotHash:        "hash-fcx-summary",
			LastEventAt:         now,
		}},
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	queued, err := st.QueueSessionClassification(ctx, model.SessionClassification{
		SessionID:         "ses_fcx_summary",
		ProjectPath:       "/tmp/okmain",
		SessionFile:       sessionFile,
		SessionFormat:     "modern",
		SnapshotHash:      "hash-fcx-summary",
		Model:             "gpt-test",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}, 15*time.Minute)
	if err != nil {
		t.Fatalf("queue classification: %v", err)
	}
	if !queued {
		t.Fatalf("classification was not queued")
	}
	claimed, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim classification: %v", err)
	}
	claimed.Category = model.SessionCategoryNeedsFollowUp
	claimed.Summary = "FCX is the code name for the game work in okmain."
	claimed.Confidence = 0.92
	if err := st.CompleteSessionClassification(ctx, claimed); err != nil {
		t.Fatalf("complete classification: %v", err)
	}

	results, err := st.SearchContext(ctx, model.ContextSearchRequest{Query: "FCX", Limit: 5})
	if err != nil {
		t.Fatalf("search context: %v", err)
	}
	if len(results) == 0 {
		t.Fatalf("SearchContext returned no results")
	}
	found := false
	for _, result := range results {
		if result.ProjectPath == "/tmp/okmain" && strings.Contains(strings.ToLower(result.Snippet), "fcx") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("SearchContext results did not include FCX assessment evidence: %#v", results)
	}
}

func TestSearchContextCachesSessionTranscriptWithoutToolOutput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	sessionFile := filepath.Join(t.TempDir(), "session.jsonl")
	transcript := strings.Join([]string{
		`{"type":"event_msg","payload":{"type":"user_message","message":"Can you explain FCX?"}}`,
		`{"type":"response_item","payload":{"type":"function_call_output","output":"zqxjtoolleak"}}`,
		`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"FCX is the internal game codename."}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(sessionFile, []byte(transcript), 0o644); err != nil {
		t.Fatalf("write session file: %v", err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/session-search",
		Name:           "session-search",
		Status:         model.StatusIdle,
		AttentionScore: 8,
		PresentOnDisk:  true,
		InScope:        true,
		UpdatedAt:      now,
		Sessions: []model.SessionEvidence{{
			SessionID:           "ses_transcript",
			ProjectPath:         "/tmp/session-search",
			DetectedProjectPath: "/tmp/session-search",
			SessionFile:         sessionFile,
			Format:              "modern",
			SnapshotHash:        "hash-transcript",
			LastEventAt:         now,
		}},
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	results, err := st.SearchContext(ctx, model.ContextSearchRequest{Query: "FCX", Limit: 5})
	if err != nil {
		t.Fatalf("search transcript context: %v", err)
	}
	foundSession := false
	for _, result := range results {
		if result.Source == "session" && result.SessionID == "codex:ses_transcript" && strings.Contains(strings.ToLower(result.Snippet), "fcx") {
			foundSession = true
			break
		}
	}
	if !foundSession {
		t.Fatalf("SearchContext did not return cached session transcript evidence: %#v", results)
	}

	toolResults, err := st.SearchContext(ctx, model.ContextSearchRequest{Query: "zqxjtoolleak", Limit: 5})
	if err != nil {
		t.Fatalf("search tool output context: %v", err)
	}
	if len(toolResults) != 0 {
		t.Fatalf("tool output should not be indexed, got %#v", toolResults)
	}
}

func TestSearchContextCachesLCAgentTranscriptWithoutToolOutput(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	sessionFile := filepath.Join(t.TempDir(), "lcagent-session.jsonl")
	transcript := strings.Join([]string{
		`{"type":"session_meta","id":"lca_transcript","cwd":"/tmp/lcagent-search","started_at":"2026-05-09T10:00:00Z"}`,
		`{"type":"user_message","session_id":"lca_transcript","message":"Please investigate FluxCacheVariant for FCX."}`,
		`{"type":"resume_context","session_id":"lca_transcript","source_session_id":"lca_previous_context","source_path":"/tmp/lcagent-search/previous.jsonl","source_cwd":"/tmp/lcagent-search","summary":"source lca_previous_context; summary: PreviousContextSignal"}`,
		`{"type":"tool_call","session_id":"lca_transcript","tool":"run_command","args":{"command":"cat secret-output.txt"}}`,
		`{"type":"tool_result","session_id":"lca_transcript","tool":"run_command","result":{"success":true,"command":"cat secret-output.txt","cwd":"/tmp/lcagent-search/frontend","output":"zqxjlcagenttoolleak","files_touched":["internal/fcx/cache.go"]}}`,
		`{"type":"plan_update","session_id":"lca_transcript","items":[{"step":"Inspect FluxCacheVariant","status":"completed"},{"step":"Patch cache docs","status":"in_progress"}]}`,
		`{"type":"files_touched","session_id":"lca_transcript","files":["internal/fcx/cache.go"]}`,
		`{"type":"patch_feedback","session_id":"lca_transcript","stage":"apply","path":"internal/fcx/cache.go","message":"Patch feedback: PatchRepairSignal failed during apply."}`,
		`{"type":"verification_check","session_id":"lca_transcript","argv":["go","test","./internal/fcx"],"cwd":"/tmp/lcagent-search/frontend","status":"passed","success":true}`,
		`{"type":"verification_summary","session_id":"lca_transcript","status":"verified","message":"Verification checks passed: go test ./internal/fcx"}`,
		`{"type":"assistant_message","session_id":"lca_transcript","message":"FluxCacheVariant now explains FCX cache behavior.","files_changed":["internal/fcx/cache.go"],"verification":["go test ./internal/fcx"]}`,
		`{"type":"turn_complete","session_id":"lca_transcript","summary":"FluxCacheVariant work complete.","files_changed":["internal/fcx/cache.go"],"verification":["go test ./internal/fcx"]}`,
	}, "\n") + "\n"
	if err := os.WriteFile(sessionFile, []byte(transcript), 0o644); err != nil {
		t.Fatalf("write session file: %v", err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/lcagent-search",
		Name:           "lcagent-search",
		Status:         model.StatusIdle,
		AttentionScore: 8,
		PresentOnDisk:  true,
		InScope:        true,
		UpdatedAt:      now,
		Sessions: []model.SessionEvidence{{
			Source:              model.SessionSourceLCAgent,
			SessionID:           "lca_transcript",
			ProjectPath:         "/tmp/lcagent-search",
			DetectedProjectPath: "/tmp/lcagent-search",
			SessionFile:         sessionFile,
			Format:              "lcagent_jsonl",
			SnapshotHash:        "hash-lcagent-transcript",
			LastEventAt:         now,
		}},
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	results, err := st.SearchContext(ctx, model.ContextSearchRequest{Query: "FluxCacheVariant", Limit: 5})
	if err != nil {
		t.Fatalf("search lcagent transcript context: %v", err)
	}
	foundSession := false
	for _, result := range results {
		if result.Source == "session" && result.SessionID == "lcagent:lca_transcript" && strings.Contains(strings.ToLower(result.Snippet), "fluxcachevariant") {
			foundSession = true
			break
		}
	}
	if !foundSession {
		t.Fatalf("SearchContext did not return cached lcagent transcript evidence: %#v", results)
	}

	toolResults, err := st.SearchContext(ctx, model.ContextSearchRequest{Query: "zqxjlcagenttoolleak", Limit: 5})
	if err != nil {
		t.Fatalf("search lcagent tool output context: %v", err)
	}
	if len(toolResults) != 0 {
		t.Fatalf("lcagent tool output should not be indexed, got %#v", toolResults)
	}

	qualityResults, err := st.SearchContext(ctx, model.ContextSearchRequest{Query: "PatchRepairSignal", Limit: 5})
	if err != nil {
		t.Fatalf("search lcagent patch feedback context: %v", err)
	}
	foundQualitySignal := false
	for _, result := range qualityResults {
		if result.Source == "session" && result.SessionID == "lcagent:lca_transcript" && strings.Contains(result.Snippet, "PatchRepairSignal") {
			foundQualitySignal = true
			break
		}
	}
	if !foundQualitySignal {
		t.Fatalf("SearchContext did not return lcagent trace-quality evidence: %#v", qualityResults)
	}

	resumeResults, err := st.SearchContext(ctx, model.ContextSearchRequest{Query: "PreviousContextSignal", Limit: 5})
	if err != nil {
		t.Fatalf("search lcagent resume context: %v", err)
	}
	foundResumeSignal := false
	for _, result := range resumeResults {
		if result.Source == "session" && result.SessionID == "lcagent:lca_transcript" && strings.Contains(result.Snippet, "PreviousContextSignal") {
			foundResumeSignal = true
			break
		}
	}
	if !foundResumeSignal {
		t.Fatalf("SearchContext did not return lcagent resume context evidence: %#v", resumeResults)
	}

	cwdResults, err := st.SearchContext(ctx, model.ContextSearchRequest{Query: "frontend", Limit: 5})
	if err != nil {
		t.Fatalf("search lcagent cwd context: %v", err)
	}
	foundCWDSignal := false
	for _, result := range cwdResults {
		if result.Source == "session" && result.SessionID == "lcagent:lca_transcript" && strings.Contains(result.Snippet, "cwd:") && strings.Contains(result.Snippet, "frontend") {
			foundCWDSignal = true
			break
		}
	}
	if !foundCWDSignal {
		t.Fatalf("SearchContext did not return lcagent cwd evidence: %#v", cwdResults)
	}

	excerpt, err := st.GetSessionContextExcerpt(ctx, model.SessionContextExcerptRequest{
		SessionID:   "lcagent:lca_transcript",
		Query:       "FluxCacheVariant",
		BeforeTurns: 3,
		AfterTurns:  1,
	})
	if err != nil {
		t.Fatalf("get lcagent session excerpt: %v", err)
	}
	if excerpt.Source != model.SessionSourceLCAgent || excerpt.SessionFormat != "lcagent_jsonl" || !excerpt.AnchorMatched {
		t.Fatalf("excerpt metadata = source:%s format:%s anchor:%v, want lcagent/lcagent_jsonl/matched", excerpt.Source, excerpt.SessionFormat, excerpt.AnchorMatched)
	}
	excerptText := ""
	for _, turn := range excerpt.Turns {
		excerptText += turn.Text + "\n"
	}
	if !strings.Contains(excerptText, "FluxCacheVariant") {
		t.Fatalf("excerpt missing lcagent transcript text:\n%s", excerptText)
	}
	if strings.Contains(excerptText, "zqxjlcagenttoolleak") {
		t.Fatalf("excerpt should not include lcagent tool output:\n%s", excerptText)
	}
}

func TestSearchContextRefreshesSessionCacheFromArtifactMTime(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	sessionFile := filepath.Join(t.TempDir(), "running-session.jsonl")
	initialTranscript := `{"type":"event_msg","payload":{"type":"user_message","message":"Initial FCX context"}}` + "\n"
	if err := os.WriteFile(sessionFile, []byte(initialTranscript), 0o644); err != nil {
		t.Fatalf("write initial session file: %v", err)
	}
	if err := os.Chtimes(sessionFile, now, now); err != nil {
		t.Fatalf("chtime initial session file: %v", err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/live-session",
		Name:           "live-session",
		Status:         model.StatusActive,
		AttentionScore: 14,
		PresentOnDisk:  true,
		InScope:        true,
		UpdatedAt:      now,
		Sessions: []model.SessionEvidence{{
			SessionID:            "ses_live",
			ProjectPath:          "/tmp/live-session",
			DetectedProjectPath:  "/tmp/live-session",
			SessionFile:          sessionFile,
			Format:               "modern",
			SnapshotHash:         "same-snapshot",
			LastEventAt:          now,
			LatestTurnStateKnown: true,
			LatestTurnCompleted:  false,
		}},
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}
	if _, err := st.SearchContext(ctx, model.ContextSearchRequest{Query: "initial", Limit: 5}); err != nil {
		t.Fatalf("prime context cache: %v", err)
	}

	freshAt := now.Add(5 * time.Minute)
	freshTranscript := initialTranscript + `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"FreshTuneVariant is being explored in the currently running FCX turn."}]}}` + "\n"
	if err := os.WriteFile(sessionFile, []byte(freshTranscript), 0o644); err != nil {
		t.Fatalf("write fresh session file: %v", err)
	}
	if err := os.Chtimes(sessionFile, freshAt, freshAt); err != nil {
		t.Fatalf("chtime fresh session file: %v", err)
	}

	results, err := st.SearchContext(ctx, model.ContextSearchRequest{Query: "FreshTuneVariant", Limit: 5})
	if err != nil {
		t.Fatalf("search fresh transcript context: %v", err)
	}
	if len(results) == 0 {
		t.Fatalf("SearchContext did not refresh stale session cache from session file mtime")
	}
	if got := results[0].UpdatedAt.Unix(); got != freshAt.Unix() {
		t.Fatalf("result updated_at = %d, want artifact mtime %d", got, freshAt.Unix())
	}
}

func TestSampleProjectSessionContextIncludesArtifactNewerThanCompletedScan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	scanAt := time.Now().Add(-10 * time.Minute).Truncate(time.Second)
	sessionFile := filepath.Join(t.TempDir(), "stale-completed-session.jsonl")
	initialTranscript := `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Previous completed FCX work."}]}}` + "\n"
	if err := os.WriteFile(sessionFile, []byte(initialTranscript), 0o644); err != nil {
		t.Fatalf("write initial session file: %v", err)
	}
	if err := os.Chtimes(sessionFile, scanAt, scanAt); err != nil {
		t.Fatalf("chtime initial session file: %v", err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:          "/tmp/live-session",
		Name:          "live-session",
		Status:        model.StatusActive,
		PresentOnDisk: true,
		InScope:       true,
		UpdatedAt:     scanAt,
		Sessions: []model.SessionEvidence{{
			SessionID:            "ses_stale_completed",
			ProjectPath:          "/tmp/live-session",
			DetectedProjectPath:  "/tmp/live-session",
			SessionFile:          sessionFile,
			Format:               "modern",
			SnapshotHash:         "same-snapshot",
			LastEventAt:          scanAt,
			LatestTurnStateKnown: true,
			LatestTurnCompleted:  true,
		}},
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	freshAt := scanAt.Add(5 * time.Minute)
	freshTranscript := initialTranscript + `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Currently checking the live FCX cloud restore path."}]}}` + "\n"
	if err := os.WriteFile(sessionFile, []byte(freshTranscript), 0o644); err != nil {
		t.Fatalf("write fresh session file: %v", err)
	}
	if err := os.Chtimes(sessionFile, freshAt, freshAt); err != nil {
		t.Fatalf("chtime fresh session file: %v", err)
	}

	samples, err := st.SampleProjectSessionContext(ctx, "/tmp/live-session", 1)
	if err != nil {
		t.Fatalf("sample project session context: %v", err)
	}
	if len(samples) != 1 {
		t.Fatalf("samples len = %d, want 1", len(samples))
	}
	sample := samples[0]
	if !sample.ArtifactUpdatedAfterScan {
		t.Fatalf("ArtifactUpdatedAfterScan = false, want true: %#v", sample)
	}
	if got := sample.UpdatedAt.Unix(); got != freshAt.Unix() {
		t.Fatalf("sample updated_at = %d, want artifact mtime %d", got, freshAt.Unix())
	}
	if !strings.Contains(sample.Text, "Currently checking the live FCX cloud restore path.") {
		t.Fatalf("sample text missing fresh live transcript:\n%s", sample.Text)
	}
}

func TestListProjectsHidesIgnoredProjectNames(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	for _, state := range []model.ProjectState{
		{
			Path:           "/tmp/projects_control_center",
			Name:           "projects_control_center",
			Status:         model.StatusIdle,
			AttentionScore: 10,
			InScope:        true,
			UpdatedAt:      now,
		},
		{
			Path:           "/tmp/worktrees/abcd/projects_control_center",
			Name:           "projects_control_center",
			Status:         model.StatusIdle,
			AttentionScore: 10,
			InScope:        true,
			UpdatedAt:      now,
		},
		{
			Path:           "/tmp/visible-demo",
			Name:           "visible-demo",
			Status:         model.StatusIdle,
			AttentionScore: 10,
			InScope:        true,
			UpdatedAt:      now,
		},
	} {
		if err := st.UpsertProjectState(ctx, state); err != nil {
			t.Fatalf("upsert project %s: %v", state.Path, err)
		}
	}

	if err := st.SetIgnoredProjectName(ctx, "projects_control_center", true); err != nil {
		t.Fatalf("ignore project name: %v", err)
	}

	projects, err := st.ListProjects(ctx, false)
	if err != nil {
		t.Fatalf("list projects: %v", err)
	}
	if len(projects) != 1 || projects[0].Name != "visible-demo" {
		t.Fatalf("visible projects = %#v, want only visible-demo", projects)
	}

	ignored, err := st.ListIgnoredProjectNames(ctx)
	if err != nil {
		t.Fatalf("list ignored project names: %v", err)
	}
	if len(ignored) != 1 || ignored[0].Name != "projects_control_center" {
		t.Fatalf("ignored project names = %#v, want projects_control_center", ignored)
	}
	if ignored[0].MatchedProjects != 2 {
		t.Fatalf("matched projects = %d, want 2", ignored[0].MatchedProjects)
	}
}

func TestListProjectsHidesIgnoredProjectPaths(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	for _, state := range []model.ProjectState{
		{
			Path:           "/tmp/projects_control_center",
			Name:           "projects_control_center",
			Status:         model.StatusIdle,
			AttentionScore: 20,
			InScope:        true,
			UpdatedAt:      now,
		},
		{
			Path:           "/tmp/worktrees/abcd/projects_control_center",
			Name:           "projects_control_center",
			Status:         model.StatusIdle,
			AttentionScore: 10,
			InScope:        true,
			UpdatedAt:      now,
		},
		{
			Path:           "/tmp/visible-demo",
			Name:           "visible-demo",
			Status:         model.StatusIdle,
			AttentionScore: 5,
			InScope:        true,
			UpdatedAt:      now,
		},
	} {
		if err := st.UpsertProjectState(ctx, state); err != nil {
			t.Fatalf("upsert project %s: %v", state.Path, err)
		}
	}

	if err := st.SetIgnoredProjectPath(ctx, "/tmp/projects_control_center", true); err != nil {
		t.Fatalf("ignore project path: %v", err)
	}

	projects, err := st.ListProjects(ctx, false)
	if err != nil {
		t.Fatalf("list projects: %v", err)
	}
	if len(projects) != 2 || projects[0].Path != "/tmp/worktrees/abcd/projects_control_center" || projects[1].Name != "visible-demo" {
		t.Fatalf("visible projects = %#v, want only exact ignored path hidden", projects)
	}

	ignored, err := st.ListIgnoredProjects(ctx)
	if err != nil {
		t.Fatalf("list ignored projects: %v", err)
	}
	if len(ignored) != 1 || ignored[0].Scope != model.ProjectIgnoreScopePath || ignored[0].Path != "/tmp/projects_control_center" {
		t.Fatalf("ignored projects = %#v, want exact path", ignored)
	}
	if ignored[0].MatchedProjects != 1 {
		t.Fatalf("matched projects = %d, want 1", ignored[0].MatchedProjects)
	}
}

func TestUpsertProjectStateKeepsMissingForgottenProjectForgotten(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/missing-demo"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           projectPath,
		Name:           "missing-demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		PresentOnDisk:  false,
		Forgotten:      true,
		InScope:        true,
		UpdatedAt:      time.Unix(100, 0),
	}); err != nil {
		t.Fatalf("seed forgotten missing project: %v", err)
	}

	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           projectPath,
		Name:           "missing-demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		PresentOnDisk:  false,
		Forgotten:      false,
		InScope:        true,
		UpdatedAt:      time.Unix(200, 0),
	}); err != nil {
		t.Fatalf("upsert stale missing project snapshot: %v", err)
	}

	detail, err := st.GetProjectDetail(ctx, projectPath, 1)
	if err != nil {
		t.Fatalf("get missing project detail: %v", err)
	}
	if !detail.Summary.Forgotten {
		t.Fatalf("missing forgotten project should stay forgotten, got %#v", detail.Summary)
	}
	if detail.Summary.PresentOnDisk {
		t.Fatalf("missing forgotten project should stay missing, got %#v", detail.Summary)
	}
}

func TestProjectSessionSeenAtPersistsAndSurvivesMove(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	oldPath := "/tmp/old"
	newPath := "/tmp/new"
	now := time.Date(2026, 4, 3, 10, 0, 0, 0, time.UTC)
	seenAt := now.Add(-15 * time.Minute)

	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           oldPath,
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}
	if err := st.SetProjectSessionSeenAt(ctx, oldPath, seenAt); err != nil {
		t.Fatalf("SetProjectSessionSeenAt() error = %v", err)
	}

	summary, err := st.GetProjectSummary(ctx, oldPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary() error = %v", err)
	}
	if !summary.LastSessionSeenAt.Equal(seenAt) {
		t.Fatalf("LastSessionSeenAt = %v, want %v", summary.LastSessionSeenAt, seenAt)
	}

	if err := st.MoveProjectPath(ctx, oldPath, newPath, now); err != nil {
		t.Fatalf("MoveProjectPath() error = %v", err)
	}

	moved, err := st.GetProjectSummary(ctx, newPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary(moved) error = %v", err)
	}
	if !moved.LastSessionSeenAt.Equal(seenAt) {
		t.Fatalf("moved LastSessionSeenAt = %v, want %v", moved.LastSessionSeenAt, seenAt)
	}
}

func TestClearProjectSessionSeenAtClearsSeenTimestamp(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/demo"
	now := time.Date(2026, 4, 3, 10, 0, 0, 0, time.UTC)
	seenAt := now.Add(-15 * time.Minute)

	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           projectPath,
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}
	if err := st.SetProjectSessionSeenAt(ctx, projectPath, seenAt); err != nil {
		t.Fatalf("SetProjectSessionSeenAt() error = %v", err)
	}
	if err := st.ClearProjectSessionSeenAt(ctx, projectPath); err != nil {
		t.Fatalf("ClearProjectSessionSeenAt() error = %v", err)
	}

	summary, err := st.GetProjectSummary(ctx, projectPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary() error = %v", err)
	}
	if !summary.LastSessionSeenAt.IsZero() {
		t.Fatalf("LastSessionSeenAt = %v, want zero", summary.LastSessionSeenAt)
	}
}

func TestGetProjectSummaryRespectsVisibilityFilters(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	state := model.ProjectState{
		Path:           "/tmp/historical-only",
		Name:           "historical-only",
		Status:         model.StatusIdle,
		AttentionScore: 5,
		InScope:        false,
		UpdatedAt:      now,
	}
	if err := st.UpsertProjectState(ctx, state); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	if _, err := st.GetProjectSummary(ctx, state.Path, false); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetProjectSummary(current only) err = %v, want sql.ErrNoRows", err)
	}

	summary, err := st.GetProjectSummary(ctx, state.Path, true)
	if err != nil {
		t.Fatalf("GetProjectSummary(include historical) err = %v", err)
	}
	if summary.Path != state.Path {
		t.Fatalf("summary path = %q, want %q", summary.Path, state.Path)
	}
}

func TestTodoWorktreeSuggestionLifecycleAppearsInTodoList(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/demo",
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	item, err := st.AddTodo(ctx, "/tmp/demo", "Fix TODO dialog spacing")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queued, err := st.QueueTodoWorktreeSuggestion(ctx, item.ID)
	if err != nil {
		t.Fatalf("queue todo worktree suggestion: %v", err)
	}
	if !queued {
		t.Fatalf("queued = false, want true")
	}

	suggestion, err := st.GetTodoWorktreeSuggestion(ctx, item.ID)
	if err != nil {
		t.Fatalf("get todo worktree suggestion: %v", err)
	}
	if suggestion.Status != model.TodoWorktreeSuggestionQueued {
		t.Fatalf("status = %q, want %q", suggestion.Status, model.TodoWorktreeSuggestionQueued)
	}

	claimed, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, time.Minute)
	if err != nil {
		t.Fatalf("claim queued todo worktree suggestion: %v", err)
	}
	if claimed.Status != model.TodoWorktreeSuggestionRunning {
		t.Fatalf("claimed status = %q, want %q", claimed.Status, model.TodoWorktreeSuggestionRunning)
	}

	claimed.BranchName = "fix/todo-dialog-spacing"
	claimed.WorktreeSuffix = "fix-todo-dialog-spacing"
	claimed.Kind = "bugfix"
	claimed.Reason = "Adjusting the existing TODO dialog layout is a bugfix task."
	claimed.Confidence = 0.9
	claimed.Model = "gpt-5.4-mini"
	completed, err := st.CompleteTodoWorktreeSuggestion(ctx, claimed)
	if err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	}
	if !completed {
		t.Fatalf("completed = false, want true")
	}

	detail, err := st.GetProjectDetail(ctx, "/tmp/demo", 0)
	if err != nil {
		t.Fatalf("get project detail: %v", err)
	}
	if len(detail.Todos) != 1 {
		t.Fatalf("todo count = %d, want 1", len(detail.Todos))
	}
	got := detail.Todos[0].WorktreeSuggestion
	if got == nil {
		t.Fatalf("todo worktree suggestion = nil, want ready suggestion")
	}
	if got.Status != model.TodoWorktreeSuggestionReady {
		t.Fatalf("ready status = %q, want %q", got.Status, model.TodoWorktreeSuggestionReady)
	}
	if got.BranchName != "fix/todo-dialog-spacing" {
		t.Fatalf("branch = %q, want %q", got.BranchName, "fix/todo-dialog-spacing")
	}
}

func TestDeleteDoneTodosRemovesOnlyCompletedItems(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/demo",
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	keepItem, err := st.AddTodo(ctx, "/tmp/demo", "Keep this open")
	if err != nil {
		t.Fatalf("add open todo: %v", err)
	}
	doneItem, err := st.AddTodo(ctx, "/tmp/demo", "Purge this completed todo")
	if err != nil {
		t.Fatalf("add done todo: %v", err)
	}
	if queued, err := st.QueueTodoWorktreeSuggestion(ctx, doneItem.ID); err != nil {
		t.Fatalf("queue todo worktree suggestion: %v", err)
	} else if !queued {
		t.Fatalf("expected todo worktree suggestion to queue")
	}
	if err := st.ToggleTodoDone(ctx, doneItem.ID, true); err != nil {
		t.Fatalf("toggle done todo: %v", err)
	}
	worktreePath := "/tmp/demo--purged-todo"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:                 worktreePath,
		Name:                 "demo--purged-todo",
		Status:               model.StatusIdle,
		PresentOnDisk:        true,
		WorktreeRootPath:     "/tmp/demo",
		WorktreeKind:         model.WorktreeKindLinked,
		WorktreeOriginTodoID: doneItem.ID,
		InScope:              true,
		UpdatedAt:            now,
	}); err != nil {
		t.Fatalf("upsert linked worktree: %v", err)
	}

	count, err := st.DeleteDoneTodos(ctx, "/tmp/demo")
	if err != nil {
		t.Fatalf("DeleteDoneTodos() error = %v", err)
	}
	if count != 1 {
		t.Fatalf("DeleteDoneTodos() count = %d, want 1", count)
	}

	detail, err := st.GetProjectDetail(ctx, "/tmp/demo", 0)
	if err != nil {
		t.Fatalf("get project detail: %v", err)
	}
	if len(detail.Todos) != 1 {
		t.Fatalf("remaining todo count = %d, want 1", len(detail.Todos))
	}
	if detail.Todos[0].ID != keepItem.ID {
		t.Fatalf("remaining todo = %#v, want keep item %#v", detail.Todos[0], keepItem)
	}
	if _, err := st.GetTodoWorktreeSuggestion(ctx, doneItem.ID); err != sql.ErrNoRows {
		t.Fatalf("GetTodoWorktreeSuggestion() after purge = %v, want sql.ErrNoRows", err)
	}
	worktreeDetail, err := st.GetProjectDetail(ctx, worktreePath, 0)
	if err != nil {
		t.Fatalf("get linked worktree after purge: %v", err)
	}
	if worktreeDetail.Summary.WorktreeOriginTodoID != 0 {
		t.Fatalf("purged TODO left a dangling worktree link: %#v", worktreeDetail.Summary)
	}
}

func TestDeleteTodoClearsWorktreeOriginLink(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	rootPath := "/tmp/demo"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:          rootPath,
		Name:          "demo",
		Status:        model.StatusIdle,
		PresentOnDisk: true,
		InScope:       true,
		UpdatedAt:     now,
	}); err != nil {
		t.Fatalf("upsert root project: %v", err)
	}
	item, err := st.AddTodo(ctx, rootPath, "Delete this linked TODO")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	worktreePath := "/tmp/demo--deleted-todo"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:                 worktreePath,
		Name:                 "demo--deleted-todo",
		Status:               model.StatusIdle,
		PresentOnDisk:        true,
		WorktreeRootPath:     rootPath,
		WorktreeKind:         model.WorktreeKindLinked,
		WorktreeOriginTodoID: item.ID,
		InScope:              true,
		UpdatedAt:            now,
	}); err != nil {
		t.Fatalf("upsert linked worktree: %v", err)
	}

	if err := st.DeleteTodo(ctx, item.ID); err != nil {
		t.Fatalf("DeleteTodo() error = %v", err)
	}
	if _, err := st.GetTodo(ctx, item.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("GetTodo() after delete = %v, want sql.ErrNoRows", err)
	}
	worktreeDetail, err := st.GetProjectDetail(ctx, worktreePath, 0)
	if err != nil {
		t.Fatalf("get linked worktree after delete: %v", err)
	}
	if worktreeDetail.Summary.WorktreeOriginTodoID != 0 {
		t.Fatalf("deleted TODO left a dangling worktree link: %#v", worktreeDetail.Summary)
	}
}

func TestTodoWorkSessionStateLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/demo"
	now := time.Now().UTC().Truncate(time.Second)
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           projectPath,
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	item, err := st.AddTodo(ctx, projectPath, "Track work state")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	claimedAt := now.Add(time.Minute)
	if err := st.AttachTodoWorkSession(ctx, item.ID, projectPath, model.SessionSourceCodex, "codex:thread-demo", model.TodoWorkStateWorking, claimedAt); err != nil {
		t.Fatalf("attach todo work session: %v", err)
	}

	got, err := st.GetTodo(ctx, item.ID)
	if err != nil {
		t.Fatalf("get todo: %v", err)
	}
	if got.WorkProvider != model.SessionSourceCodex || got.WorkProjectPath != projectPath || got.WorkSessionID != "codex:thread-demo" || got.WorkState != model.TodoWorkStateWorking {
		t.Fatalf("work state = provider:%q project:%q session:%q state:%q, want codex/%s/thread-demo/working", got.WorkProvider, got.WorkProjectPath, got.WorkSessionID, got.WorkState, projectPath)
	}
	if !got.WorkClaimedAt.Equal(claimedAt) || !got.WorkStateAt.Equal(claimedAt) {
		t.Fatalf("work timestamps = claimed:%v state:%v, want %v", got.WorkClaimedAt, got.WorkStateAt, claimedAt)
	}

	waitingAt := claimedAt.Add(2 * time.Minute)
	updated, err := st.UpdateTodoWorkStateForSession(ctx, projectPath, model.SessionSourceCodex, "codex:thread-demo", model.TodoWorkStateWaiting, waitingAt)
	if err != nil {
		t.Fatalf("update todo work state: %v", err)
	}
	if updated != 1 {
		t.Fatalf("updated rows = %d, want 1", updated)
	}
	got, err = st.GetTodo(ctx, item.ID)
	if err != nil {
		t.Fatalf("get updated todo: %v", err)
	}
	if got.WorkState != model.TodoWorkStateWaiting || !got.WorkStateAt.Equal(waitingAt) {
		t.Fatalf("updated work state = %q at %v, want waiting at %v", got.WorkState, got.WorkStateAt, waitingAt)
	}
	olderUpdates, err := st.UpdateTodoWorkStateForSession(ctx, projectPath, model.SessionSourceCodex, "codex:thread-demo", model.TodoWorkStateIdle, claimedAt)
	if err != nil {
		t.Fatalf("older update todo work state: %v", err)
	}
	if olderUpdates != 0 {
		t.Fatalf("older updated rows = %d, want 0", olderUpdates)
	}
	got, err = st.GetTodo(ctx, item.ID)
	if err != nil {
		t.Fatalf("get todo after older update: %v", err)
	}
	if got.WorkState != model.TodoWorkStateWaiting || !got.WorkStateAt.Equal(waitingAt) {
		t.Fatalf("older update changed work state = %q at %v, want waiting at %v", got.WorkState, got.WorkStateAt, waitingAt)
	}

	cleared, err := st.ClearTodoWorkForProjectPath(ctx, projectPath)
	if err != nil {
		t.Fatalf("clear todo work state: %v", err)
	}
	if cleared != 1 {
		t.Fatalf("cleared rows = %d, want 1", cleared)
	}
	got, err = st.GetTodo(ctx, item.ID)
	if err != nil {
		t.Fatalf("get todo after clear: %v", err)
	}
	if got.WorkProvider != "" || got.WorkProjectPath != "" || got.WorkSessionID != "" || got.WorkState != "" || !got.WorkClaimedAt.IsZero() || !got.WorkStateAt.IsZero() {
		t.Fatalf("cleared todo kept work metadata: %#v", got)
	}

	if err := st.AttachTodoWorkSession(ctx, item.ID, projectPath, model.SessionSourceCodex, "codex:thread-demo-2", model.TodoWorkStateWorking, waitingAt); err != nil {
		t.Fatalf("reattach todo work session: %v", err)
	}
	if err := st.ToggleTodoDone(ctx, item.ID, true); err != nil {
		t.Fatalf("toggle todo done: %v", err)
	}
	got, err = st.GetTodo(ctx, item.ID)
	if err != nil {
		t.Fatalf("get completed todo: %v", err)
	}
	if got.WorkProvider != "" || got.WorkProjectPath != "" || got.WorkSessionID != "" || got.WorkState != "" || !got.WorkClaimedAt.IsZero() || !got.WorkStateAt.IsZero() {
		t.Fatalf("completed todo kept work metadata: %#v", got)
	}
}

func TestAddTodoPreservesBlankLines(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/demo"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           projectPath,
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      time.Now(),
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	todoText := "line one\n\nline two\nline three\n"
	item, err := st.AddTodo(ctx, projectPath, todoText)
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	if item.Text != todoText {
		t.Fatalf("item.Text = %q, want %q", item.Text, todoText)
	}
}

func TestAddTodoStacksNewOpenItemsFirst(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/demo"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           projectPath,
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      time.Now(),
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	first, err := st.AddTodo(ctx, projectPath, "First open todo")
	if err != nil {
		t.Fatalf("add first todo: %v", err)
	}
	second, err := st.AddTodo(ctx, projectPath, "Second open todo")
	if err != nil {
		t.Fatalf("add second todo: %v", err)
	}
	done, err := st.AddTodo(ctx, projectPath, "Completed todo")
	if err != nil {
		t.Fatalf("add completed todo: %v", err)
	}
	if err := st.ToggleTodoDone(ctx, done.ID, true); err != nil {
		t.Fatalf("toggle completed todo: %v", err)
	}
	third, err := st.AddTodo(ctx, projectPath, "Third open todo")
	if err != nil {
		t.Fatalf("add third todo: %v", err)
	}

	detail, err := st.GetProjectDetail(ctx, projectPath, 0)
	if err != nil {
		t.Fatalf("get project detail: %v", err)
	}
	got := make([]int64, 0, len(detail.Todos))
	for _, item := range detail.Todos {
		got = append(got, item.ID)
	}
	want := []int64{third.ID, second.ID, first.ID, done.ID}
	if len(got) != len(want) {
		t.Fatalf("todo order length = %d, want %d: got %#v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("todo order = %#v, want %#v", got, want)
		}
	}
	if detail.Todos[0].Position != 0 {
		t.Fatalf("new open todo position = %d, want 0", detail.Todos[0].Position)
	}
}

func TestUpdateTodoPreservesBlankLines(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/demo"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           projectPath,
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      time.Now(),
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	item, err := st.AddTodo(ctx, projectPath, "initial todo")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}

	todoText := "patched\n\nwith more lines\n"
	if err := st.UpdateTodo(ctx, item.ID, todoText); err != nil {
		t.Fatalf("update todo: %v", err)
	}
	todo, err := st.GetTodo(ctx, item.ID)
	if err != nil {
		t.Fatalf("get todo: %v", err)
	}
	if todo.Text != todoText {
		t.Fatalf("updated todo.Text = %q, want %q", todo.Text, todoText)
	}
}

func TestTodoAttachmentsRoundTripAndReplace(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/demo"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           projectPath,
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      time.Now(),
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}

	item, err := st.AddTodoWithAttachments(ctx, projectPath, "inspect the attached screenshots", []model.TodoAttachment{
		{Kind: model.TodoAttachmentLocalImage, Path: "/tmp/first.png"},
		{Kind: model.TodoAttachmentLocalImage, Path: "/tmp/second.png"},
	})
	if err != nil {
		t.Fatalf("add todo with attachments: %v", err)
	}

	todo, err := st.GetTodo(ctx, item.ID)
	if err != nil {
		t.Fatalf("get todo: %v", err)
	}
	if got := attachmentPaths(todo.Attachments); !reflect.DeepEqual(got, []string{"/tmp/first.png", "/tmp/second.png"}) {
		t.Fatalf("get todo attachments = %#v", got)
	}

	detail, err := st.GetProjectDetail(ctx, projectPath, 0)
	if err != nil {
		t.Fatalf("get project detail: %v", err)
	}
	if len(detail.Todos) != 1 {
		t.Fatalf("detail todos = %d, want 1", len(detail.Todos))
	}
	if got := attachmentPaths(detail.Todos[0].Attachments); !reflect.DeepEqual(got, []string{"/tmp/first.png", "/tmp/second.png"}) {
		t.Fatalf("detail attachments = %#v", got)
	}

	if err := st.UpdateTodoWithAttachments(ctx, item.ID, "inspect the replacement screenshot", []model.TodoAttachment{
		{Kind: model.TodoAttachmentLocalImage, Path: "/tmp/replacement.png"},
	}); err != nil {
		t.Fatalf("update todo with attachments: %v", err)
	}
	todo, err = st.GetTodo(ctx, item.ID)
	if err != nil {
		t.Fatalf("get replaced todo: %v", err)
	}
	if got := attachmentPaths(todo.Attachments); !reflect.DeepEqual(got, []string{"/tmp/replacement.png"}) {
		t.Fatalf("replaced attachments = %#v", got)
	}
}

func attachmentPaths(attachments []model.TodoAttachment) []string {
	out := make([]string, 0, len(attachments))
	for _, attachment := range attachments {
		out = append(out, attachment.Path)
	}
	return out
}

func TestClaimNextQueuedTodoWorktreeSuggestionRespectsDebounce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/demo",
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}
	item, err := st.AddTodo(ctx, "/tmp/demo", "Write worktree spec")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	if _, err := st.QueueTodoWorktreeSuggestion(ctx, item.ID); err != nil {
		t.Fatalf("queue todo worktree suggestion: %v", err)
	}

	if _, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, time.Hour, time.Minute); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("claim with debounce err = %v, want sql.ErrNoRows", err)
	}
}

func TestForceQueueTodoWorktreeSuggestionBypassesDebounce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           "/tmp/demo",
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}
	item, err := st.AddTodo(ctx, "/tmp/demo", "Write worktree spec")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	if _, err := st.ForceQueueTodoWorktreeSuggestion(ctx, item.ID); err != nil {
		t.Fatalf("force queue todo worktree suggestion: %v", err)
	}

	claimed, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, time.Hour, time.Minute)
	if err != nil {
		t.Fatalf("claim forced queued todo worktree suggestion: %v", err)
	}
	if claimed.TodoID != item.ID {
		t.Fatalf("claimed todo id = %d, want %d", claimed.TodoID, item.ID)
	}
	if claimed.Status != model.TodoWorktreeSuggestionRunning {
		t.Fatalf("claimed status = %q, want %q", claimed.Status, model.TodoWorktreeSuggestionRunning)
	}
}

func TestOpenBackfillsWorktreeInitialBranchFromCreationEvent(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "worktree-branch-backfill.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	projectPath := "/tmp/repo--hud-radial-widgets"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:                 projectPath,
		Name:                 "repo--hud-radial-widgets",
		Status:               model.StatusIdle,
		PresentOnDisk:        true,
		InScope:              true,
		WorktreeRootPath:     "/tmp/repo",
		WorktreeKind:         model.WorktreeKindLinked,
		WorktreeParentBranch: "master",
		RepoBranch:           "hud/aim9-format",
		UpdatedAt:            time.Now(),
	}); err != nil {
		t.Fatalf("upsert linked worktree: %v", err)
	}
	if err := st.AddEvent(ctx, model.StoredEvent{
		ProjectPath: projectPath,
		Type:        "action_applied",
		Payload:     "create_worktree root=/tmp/repo branch=hud/radial-widgets",
	}); err != nil {
		t.Fatalf("record worktree creation event: %v", err)
	}
	// Emulate an older database which had no initial-branch identity.
	if _, err := st.db.ExecContext(ctx, `UPDATE projects SET worktree_initial_branch = '' WHERE path = ?`, projectPath); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store before migration: %v", err)
	}

	st, err = Open(dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer st.Close()
	summary, err := st.GetProjectSummary(ctx, projectPath, true)
	if err != nil {
		t.Fatalf("load backfilled worktree: %v", err)
	}
	if got, want := summary.WorktreeInitialBranch, "hud/radial-widgets"; got != want {
		t.Fatalf("backfilled initial branch = %q, want %q", got, want)
	}
	if !summary.WorktreeBranchChanged() {
		t.Fatalf("expected backfilled worktree to report a branch change: %#v", summary)
	}
}

func TestOpenBackfillsLCRCreatedWorktreeParentBranchFromRootPolicy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "worktree-parent-backfill.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	rootPath := "/tmp/repo"
	worktreePath := "/tmp/repo--pause-consistency"
	discoveredPath := "/tmp/repo--manually-discovered"
	now := time.Now()
	for _, projectPath := range []string{worktreePath, discoveredPath} {
		if err := st.UpsertProjectState(ctx, model.ProjectState{
			Path:                  projectPath,
			Name:                  filepath.Base(projectPath),
			Status:                model.StatusIdle,
			PresentOnDisk:         true,
			InScope:               true,
			WorktreeRootPath:      rootPath,
			WorktreeKind:          model.WorktreeKindLinked,
			WorktreeInitialBranch: strings.TrimPrefix(filepath.Base(projectPath), "repo--"),
			RepoBranch:            strings.TrimPrefix(filepath.Base(projectPath), "repo--"),
			UpdatedAt:             now,
		}); err != nil {
			t.Fatalf("upsert linked worktree %s: %v", projectPath, err)
		}
	}
	if err := st.AddEvent(ctx, model.StoredEvent{
		ProjectPath: worktreePath,
		Type:        "action_applied",
		Payload:     "create_worktree root=/tmp/repo branch=pause-consistency",
	}); err != nil {
		t.Fatalf("record worktree creation: %v", err)
	}
	if err := st.UpsertRepositoryRootPolicy(ctx, model.RepositoryRootPolicy{
		RootPath:             rootPath,
		ExpectedBranch:       "master",
		ExpectedBranchSource: "worktree_creation",
		Mode:                 model.RepositoryIntegrityModeWarn,
		UpdatedAt:            now,
	}); err != nil {
		t.Fatalf("record repository root policy: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close store before migration: %v", err)
	}

	st, err = Open(dbPath)
	if err != nil {
		t.Fatalf("reopen store: %v", err)
	}
	defer st.Close()
	summary, err := st.GetProjectSummary(ctx, worktreePath, true)
	if err != nil {
		t.Fatalf("load backfilled worktree: %v", err)
	}
	if got, want := summary.WorktreeParentBranch, "master"; got != want {
		t.Fatalf("backfilled parent branch = %q, want %q", got, want)
	}
	discovered, err := st.GetProjectSummary(ctx, discoveredPath, true)
	if err != nil {
		t.Fatalf("load discovered worktree: %v", err)
	}
	if discovered.WorktreeParentBranch != "" {
		t.Fatalf("manually discovered worktree parent branch = %q, want empty", discovered.WorktreeParentBranch)
	}
}

func TestOpenMigratesProjectsInScopeColumn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "legacy.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, `
		CREATE TABLE projects (
			path TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			last_activity INTEGER,
			status TEXT NOT NULL,
			attention_score INTEGER NOT NULL,
			pinned INTEGER NOT NULL DEFAULT 0,
			snoozed_until INTEGER,
			note TEXT NOT NULL DEFAULT '',
			updated_at INTEGER NOT NULL
		);
		INSERT INTO projects(path, name, status, attention_score, pinned, note, updated_at)
		VALUES ('/tmp/legacy', 'legacy', 'idle', 10, 0, '', 0);
	`)
	if err != nil {
		t.Fatalf("seed legacy schema: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	defer st.Close()

	projects, err := st.ListProjects(ctx, false)
	if err != nil {
		t.Fatalf("list migrated projects: %v", err)
	}
	if len(projects) != 1 {
		t.Fatalf("expected migrated project to remain visible, got %d projects", len(projects))
	}
	if !projects[0].InScope {
		t.Fatalf("expected migrated row to default to in_scope=true")
	}
	if projects[0].Archived {
		t.Fatalf("expected migrated row to default to archived=false")
	}
	if !projects[0].PresentOnDisk {
		t.Fatalf("expected migrated row to default to present_on_disk=true")
	}
	if projects[0].RepoDirty {
		t.Fatalf("expected migrated row to default to repo_dirty=false")
	}
	if projects[0].RepoConflict {
		t.Fatalf("expected migrated row to default to repo_conflict=false")
	}
	if projects[0].RepoSyncStatus != "" {
		t.Fatalf("expected migrated row to default to empty repo_sync_status")
	}
	if projects[0].RepoAheadCount != 0 || projects[0].RepoBehindCount != 0 {
		t.Fatalf("expected migrated row to default to zero ahead/behind counts")
	}
	if projects[0].RepoSubmoduleDirtyCount != 0 || projects[0].RepoSubmoduleUnpushedCount != 0 {
		t.Fatalf("expected migrated row to default to zero submodule attention counts")
	}
	if projects[0].Forgotten {
		t.Fatalf("expected migrated row to default to forgotten=false")
	}
}

func TestOpenConfiguresSQLitePragmas(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	var journalMode string
	if err := st.db.QueryRowContext(ctx, `PRAGMA journal_mode`).Scan(&journalMode); err != nil {
		t.Fatalf("query journal_mode: %v", err)
	}
	if journalMode != "wal" {
		t.Fatalf("journal_mode = %q, want wal", journalMode)
	}

	var synchronous int
	if err := st.db.QueryRowContext(ctx, `PRAGMA synchronous`).Scan(&synchronous); err != nil {
		t.Fatalf("query synchronous: %v", err)
	}
	if synchronous != 1 {
		t.Fatalf("synchronous = %d, want 1 (NORMAL)", synchronous)
	}

	var busyTimeout int
	if err := st.db.QueryRowContext(ctx, `PRAGMA busy_timeout`).Scan(&busyTimeout); err != nil {
		t.Fatalf("query busy_timeout: %v", err)
	}
	if busyTimeout != int(sqliteBusyTimeout/time.Millisecond) {
		t.Fatalf("busy_timeout = %d, want %d", busyTimeout, sqliteBusyTimeout/time.Millisecond)
	}

	var foreignKeys int
	if err := st.db.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatalf("query foreign_keys: %v", err)
	}
	if foreignKeys != 1 {
		t.Fatalf("foreign_keys = %d, want 1", foreignKeys)
	}

	if got := st.db.Stats().MaxOpenConnections; got != sqliteMaxOpenConns {
		t.Fatalf("max open connections = %d, want %d", got, sqliteMaxOpenConns)
	}
}

func TestOpenAllowsWriteWhileReadRowsAreOpen(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/held-read"
	now := time.Now()
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           projectPath,
		Name:           "held-read",
		Status:         model.StatusIdle,
		AttentionScore: 1,
		InScope:        true,
		PresentOnDisk:  true,
		CreatedAt:      now,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("seed project: %v", err)
	}

	rows, err := st.db.QueryContext(ctx, `SELECT path FROM projects`)
	if err != nil {
		t.Fatalf("open read rows: %v", err)
	}
	defer rows.Close()
	if !rows.Next() {
		t.Fatal("expected held read row")
	}

	writeCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	if err := st.SetProjectSessionSeenAt(writeCtx, projectPath, now.Add(time.Minute)); err != nil {
		t.Fatalf("write while read rows are open: %v", err)
	}
}

func TestSetRunCommandPersistsInProjectSummaryAndDetail(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	projectPath := "/tmp/run-project"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           projectPath,
		Name:           "run-project",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	if err := st.SetRunCommand(ctx, projectPath, "pnpm dev"); err != nil {
		t.Fatalf("set run command: %v", err)
	}

	projects, err := st.ListProjects(ctx, false)
	if err != nil {
		t.Fatalf("list projects: %v", err)
	}
	if len(projects) != 1 {
		t.Fatalf("expected 1 project, got %d", len(projects))
	}
	if projects[0].RunCommand != "pnpm dev" {
		t.Fatalf("run command = %q, want pnpm dev", projects[0].RunCommand)
	}

	detail, err := st.GetProjectDetail(ctx, projectPath, 5)
	if err != nil {
		t.Fatalf("get project detail: %v", err)
	}
	if detail.Summary.RunCommand != "pnpm dev" {
		t.Fatalf("detail run command = %q, want pnpm dev", detail.Summary.RunCommand)
	}
}

func TestSetProjectDisplayNameSurvivesRescanAndClears(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	path := "/tmp/repo--odd-name"
	state := model.ProjectState{Path: path, Name: "repo--odd-name", Status: model.StatusIdle, InScope: true, UpdatedAt: time.Now()}
	if err := st.SetProjectDisplayName(ctx, path, "Marketing"); err == nil {
		t.Fatal("expected an error for an unknown project")
	}
	if err := st.UpsertProjectState(ctx, state); err != nil {
		t.Fatalf("upsert: %v", err)
	}
	for _, want := range []string{"Marketing", ""} {
		if err := st.SetProjectDisplayName(ctx, path, want); err != nil {
			t.Fatalf("set display name: %v", err)
		}
		if err := st.UpsertProjectState(ctx, state); err != nil {
			t.Fatalf("rescan upsert: %v", err)
		}
		summary, err := st.GetProjectSummary(ctx, path, false)
		if err != nil {
			t.Fatalf("get summary: %v", err)
		}
		if summary.DisplayName != want || summary.Name != "repo--odd-name" {
			t.Fatalf("display name = %q, name = %q, want %q and the original name", summary.DisplayName, summary.Name, want)
		}
	}
}

func TestSetProjectPresencePersistsInProjectSummary(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	projectPath := "/tmp/presence-project"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           projectPath,
		Name:           "presence-project",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		PresentOnDisk:  true,
		UpdatedAt:      now,
	}); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	if err := st.SetProjectPresence(ctx, projectPath, false); err != nil {
		t.Fatalf("set project presence: %v", err)
	}

	detail, err := st.GetProjectDetail(ctx, projectPath, 5)
	if err != nil {
		t.Fatalf("get project detail: %v", err)
	}
	if detail.Summary.PresentOnDisk {
		t.Fatalf("present on disk = true, want false")
	}

	if err := st.SetProjectPresence(ctx, projectPath, true); err != nil {
		t.Fatalf("set project presence again: %v", err)
	}

	detail, err = st.GetProjectDetail(ctx, projectPath, 5)
	if err != nil {
		t.Fatalf("get project detail after present-on-disk restore: %v", err)
	}
	if !detail.Summary.PresentOnDisk {
		t.Fatalf("present on disk = false, want true")
	}
}

func TestSessionClassificationQueueAndDetail(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	turnStartedAt := now.Add(-3 * time.Minute)
	state := model.ProjectState{
		Path:           "/tmp/classified",
		Name:           "classified",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
		Sessions: []model.SessionEvidence{{
			SessionID:            "ses_1",
			ProjectPath:          "/tmp/classified",
			DetectedProjectPath:  "/tmp/classified",
			SessionFile:          "/tmp/session.jsonl",
			Format:               "modern",
			SnapshotHash:         "session-hash-1",
			LastEventAt:          now,
			LatestTurnStartedAt:  turnStartedAt,
			LatestTurnStateKnown: true,
			LatestTurnCompleted:  false,
		}},
	}
	if err := st.UpsertProjectState(ctx, state); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	queued, err := st.QueueSessionClassification(ctx, model.SessionClassification{
		SessionID:         "ses_1",
		ProjectPath:       "/tmp/classified",
		SessionFile:       "/tmp/session.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-1",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}, 15*time.Minute)
	if err != nil {
		t.Fatalf("queue classification: %v", err)
	}
	if !queued {
		t.Fatalf("expected initial queue to enqueue work")
	}
	queuedClassification, err := st.GetSessionClassification(ctx, "ses_1")
	if err != nil {
		t.Fatalf("get queued classification: %v", err)
	}
	if queuedClassification.Stage != model.ClassificationStageQueued {
		t.Fatalf("queued classification stage = %s, want %s", queuedClassification.Stage, model.ClassificationStageQueued)
	}
	if queuedClassification.StageStartedAt.IsZero() {
		t.Fatalf("expected queued classification stage timestamp")
	}

	queued, err = st.QueueSessionClassification(ctx, model.SessionClassification{
		SessionID:         "ses_1",
		ProjectPath:       "/tmp/classified",
		SessionFile:       "/tmp/session.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-1",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}, 15*time.Minute)
	if err != nil {
		t.Fatalf("requeue same snapshot: %v", err)
	}
	if queued {
		t.Fatalf("expected same snapshot to be skipped")
	}

	classification, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim pending classification: %v", err)
	}
	if classification.SessionID != "codex:ses_1" {
		t.Fatalf("claimed session_id = %s, want codex:ses_1", classification.SessionID)
	}
	if classification.Stage != model.ClassificationStagePreparingSnapshot {
		t.Fatalf("claimed classification stage = %s, want %s", classification.Stage, model.ClassificationStagePreparingSnapshot)
	}
	if classification.StageStartedAt.IsZero() {
		t.Fatalf("expected claimed classification stage timestamp")
	}
	if err := st.UpdateSessionClassificationStage(ctx, classification.SessionID, model.ClassificationStageWaitingForModel); err != nil {
		t.Fatalf("update classification stage: %v", err)
	}
	classification.Stage = model.ClassificationStageWaitingForModel

	classification.Category = model.SessionCategoryCompleted
	classification.Summary = "Work appears complete for now."
	classification.Confidence = 0.93
	classification.Model = "gpt-5-mini-2025-08-07"
	if err := st.CompleteSessionClassification(ctx, classification); err != nil {
		t.Fatalf("complete classification: %v", err)
	}

	detail, err := st.GetProjectDetail(ctx, "/tmp/classified", 5)
	if err != nil {
		t.Fatalf("get project detail: %v", err)
	}
	if detail.LatestSessionClassification == nil {
		t.Fatalf("expected latest session classification in detail")
	}
	if len(detail.Sessions) != 1 || detail.Sessions[0].SnapshotHash != "session-hash-1" {
		t.Fatalf("expected session snapshot hash to persist, got %#v", detail.Sessions)
	}
	if got := detail.Sessions[0].LatestTurnStartedAt; got.Unix() != turnStartedAt.Unix() {
		t.Fatalf("latest turn started at = %v, want %v", got, turnStartedAt)
	}
	if detail.LatestSessionClassification.Category != model.SessionCategoryCompleted {
		t.Fatalf("classification category = %s, want %s", detail.LatestSessionClassification.Category, model.SessionCategoryCompleted)
	}
	if detail.LatestSessionClassification.Stage != "" {
		t.Fatalf("completed classification stage = %q, want empty", detail.LatestSessionClassification.Stage)
	}

	projects, err := st.ListProjects(ctx, false)
	if err != nil {
		t.Fatalf("list projects with classification summary: %v", err)
	}
	if len(projects) != 1 {
		t.Fatalf("expected one project, got %d", len(projects))
	}
	if projects[0].LatestSessionFormat != "modern" {
		t.Fatalf("latest session format = %s, want modern", projects[0].LatestSessionFormat)
	}
	if projects[0].LatestSessionDetectedProjectPath != "/tmp/classified" {
		t.Fatalf("latest session detected path = %s, want /tmp/classified", projects[0].LatestSessionDetectedProjectPath)
	}
	if projects[0].LatestSessionClassification != model.ClassificationCompleted {
		t.Fatalf("latest session classification = %s, want completed", projects[0].LatestSessionClassification)
	}
	if projects[0].LatestSessionClassificationStage != "" {
		t.Fatalf("latest session classification stage = %q, want empty", projects[0].LatestSessionClassificationStage)
	}
	if projects[0].LatestSessionClassificationType != model.SessionCategoryCompleted {
		t.Fatalf("latest session classification type = %s, want completed", projects[0].LatestSessionClassificationType)
	}
	if projects[0].LatestSessionSummary != "Work appears complete for now." {
		t.Fatalf("latest session summary = %q, want completed summary", projects[0].LatestSessionSummary)
	}
	if projects[0].LatestCompletedSessionClassificationType != model.SessionCategoryCompleted {
		t.Fatalf("latest completed session classification type = %s, want completed", projects[0].LatestCompletedSessionClassificationType)
	}
	if projects[0].LatestCompletedSessionSummary != "Work appears complete for now." {
		t.Fatalf("latest completed session summary = %q, want completed summary", projects[0].LatestCompletedSessionSummary)
	}
	if got := projects[0].LatestTurnStartedAt; got.Unix() != turnStartedAt.Unix() {
		t.Fatalf("project latest turn started at = %v, want %v", got, turnStartedAt)
	}
	if !projects[0].LatestTurnStateKnown || projects[0].LatestTurnCompleted {
		t.Fatalf("project latest turn state = known:%v completed:%v, want known:true completed:false", projects[0].LatestTurnStateKnown, projects[0].LatestTurnCompleted)
	}

	refreshTime := now.Add(2 * time.Minute)
	state.UpdatedAt = refreshTime
	state.Sessions = []model.SessionEvidence{
		{
			SessionID:            "ses_1",
			ProjectPath:          "/tmp/classified",
			DetectedProjectPath:  "/tmp/classified",
			SessionFile:          "/tmp/session.jsonl",
			Format:               "modern",
			SnapshotHash:         "session-hash-1",
			LastEventAt:          now,
			LatestTurnStartedAt:  turnStartedAt,
			LatestTurnStateKnown: true,
			LatestTurnCompleted:  false,
		},
		{
			SessionID:            "ses_2",
			ProjectPath:          "/tmp/classified",
			DetectedProjectPath:  "/tmp/classified",
			SessionFile:          "/tmp/session-2.jsonl",
			Format:               "modern",
			SnapshotHash:         "session-hash-2",
			LastEventAt:          refreshTime,
			LatestTurnStartedAt:  refreshTime,
			LatestTurnStateKnown: true,
			LatestTurnCompleted:  false,
		},
	}
	if err := st.UpsertProjectState(ctx, state); err != nil {
		t.Fatalf("upsert refreshed project state: %v", err)
	}
	queued, err = st.QueueSessionClassification(ctx, model.SessionClassification{
		SessionID:         "ses_2",
		ProjectPath:       "/tmp/classified",
		SessionFile:       "/tmp/session-2.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-2",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   refreshTime,
	}, 15*time.Minute)
	if err != nil {
		t.Fatalf("queue refresh classification: %v", err)
	}
	if !queued {
		t.Fatalf("expected refreshed session to queue classification")
	}

	projects, err = st.ListProjects(ctx, false)
	if err != nil {
		t.Fatalf("list projects with queued refresh classification: %v", err)
	}
	if projects[0].LatestSessionClassification != model.ClassificationPending {
		t.Fatalf("latest session classification = %s, want pending", projects[0].LatestSessionClassification)
	}
	if projects[0].LatestCompletedSessionClassificationType != model.SessionCategoryCompleted {
		t.Fatalf("latest completed session classification type = %s, want completed", projects[0].LatestCompletedSessionClassificationType)
	}
	if projects[0].LatestCompletedSessionSummary != "Work appears complete for now." {
		t.Fatalf("latest completed session summary after refresh = %q, want completed summary", projects[0].LatestCompletedSessionSummary)
	}

	queued, err = st.QueueSessionClassification(ctx, model.SessionClassification{
		SessionID:         "ses_1",
		ProjectPath:       "/tmp/classified",
		SessionFile:       "/tmp/session.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-1",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}, 15*time.Minute)
	if err != nil {
		t.Fatalf("queue completed snapshot: %v", err)
	}
	if queued {
		t.Fatalf("expected completed snapshot to be skipped")
	}

	queued, err = st.QueueSessionClassification(ctx, model.SessionClassification{
		SessionID:         "ses_1",
		ProjectPath:       "/tmp/classified",
		SessionFile:       "/tmp/session.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-1",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}, 15*time.Minute)
	if err != nil {
		t.Fatalf("queue completed snapshot with alias model: %v", err)
	}
	if queued {
		t.Fatalf("expected versioned completed model to match configured alias")
	}

	queued, err = st.QueueSessionClassification(ctx, model.SessionClassification{
		SessionID:         "ses_1",
		ProjectPath:       "/tmp/classified",
		SessionFile:       "/tmp/session.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-2",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now.Add(time.Minute),
	}, 15*time.Minute)
	if err != nil {
		t.Fatalf("queue changed snapshot: %v", err)
	}
	if !queued {
		t.Fatalf("expected changed snapshot to requeue work")
	}
}

func TestListSessionClassificationsFiltersAndOrders(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	alphaState := model.ProjectState{
		Path:           "/tmp/alpha",
		Name:           "alpha",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
		Sessions: []model.SessionEvidence{
			{
				SessionID:           "ses_alpha",
				ProjectPath:         "/tmp/alpha",
				DetectedProjectPath: "/tmp/alpha",
				SessionFile:         "/tmp/alpha-session.jsonl",
				Format:              "modern",
				LastEventAt:         now,
			},
		},
	}
	betaState := model.ProjectState{
		Path:           "/tmp/beta",
		Name:           "beta",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
		Sessions: []model.SessionEvidence{
			{
				SessionID:           "ses_beta_b",
				ProjectPath:         "/tmp/beta",
				DetectedProjectPath: "/tmp/beta",
				SessionFile:         "/tmp/beta-session-b.jsonl",
				Format:              "modern",
				LastEventAt:         now.Add(-time.Minute),
			},
			{
				SessionID:           "ses_beta_a",
				ProjectPath:         "/tmp/beta",
				DetectedProjectPath: "/tmp/beta",
				SessionFile:         "/tmp/beta-session-a.jsonl",
				Format:              "modern",
				LastEventAt:         now,
			},
		},
	}
	if err := st.UpsertProjectState(ctx, alphaState); err != nil {
		t.Fatalf("upsert alpha state: %v", err)
	}
	if err := st.UpsertProjectState(ctx, betaState); err != nil {
		t.Fatalf("upsert beta state: %v", err)
	}

	for _, classification := range []model.SessionClassification{
		{
			SessionID:         "ses_alpha",
			ProjectPath:       "/tmp/alpha",
			SessionFile:       "/tmp/alpha-session.jsonl",
			SessionFormat:     "modern",
			SnapshotHash:      "hash-alpha",
			Model:             "gpt-5-mini",
			ClassifierVersion: "v1",
			SourceUpdatedAt:   now,
		},
		{
			SessionID:         "ses_beta_b",
			ProjectPath:       "/tmp/beta",
			SessionFile:       "/tmp/beta-session-b.jsonl",
			SessionFormat:     "modern",
			SnapshotHash:      "hash-beta-b",
			Model:             "gpt-5-mini",
			ClassifierVersion: "v1",
			SourceUpdatedAt:   now,
		},
		{
			SessionID:         "ses_beta_a",
			ProjectPath:       "/tmp/beta",
			SessionFile:       "/tmp/beta-session-a.jsonl",
			SessionFormat:     "modern",
			SnapshotHash:      "hash-beta-a",
			Model:             "gpt-5-mini",
			ClassifierVersion: "v1",
			SourceUpdatedAt:   now,
		},
	} {
		if _, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil {
			t.Fatalf("queue classification for %s: %v", classification.SessionID, err)
		}
	}

	got, err := st.ListSessionClassifications(ctx, "", "")
	if err != nil {
		t.Fatalf("list all classifications: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("ListSessionClassifications() len = %d, want 3", len(got))
	}
	if got[0].ProjectPath != "/tmp/alpha" || got[0].SessionID != "codex:ses_alpha" {
		t.Fatalf("first classification = %s/%s, want /tmp/alpha/codex:ses_alpha", got[0].ProjectPath, got[0].SessionID)
	}
	if got[1].ProjectPath != "/tmp/beta" || got[1].SessionID != "codex:ses_beta_a" {
		t.Fatalf("second classification = %s/%s, want /tmp/beta/codex:ses_beta_a", got[1].ProjectPath, got[1].SessionID)
	}
	if got[2].ProjectPath != "/tmp/beta" || got[2].SessionID != "codex:ses_beta_b" {
		t.Fatalf("third classification = %s/%s, want /tmp/beta/codex:ses_beta_b", got[2].ProjectPath, got[2].SessionID)
	}

	filteredByProject, err := st.ListSessionClassifications(ctx, "/tmp/beta", "")
	if err != nil {
		t.Fatalf("filter by project: %v", err)
	}
	if len(filteredByProject) != 2 {
		t.Fatalf("filtered by project len = %d, want 2", len(filteredByProject))
	}

	filteredBySession, err := st.ListSessionClassifications(ctx, "", "ses_alpha")
	if err != nil {
		t.Fatalf("filter by session id: %v", err)
	}
	if len(filteredBySession) != 1 {
		t.Fatalf("filtered by session id len = %d, want 1", len(filteredBySession))
	}
	if filteredBySession[0].SessionID != "codex:ses_alpha" {
		t.Fatalf("filtered by session id = %s, want codex:ses_alpha", filteredBySession[0].SessionID)
	}
}

func TestUpdateSessionClassificationSummaryUpdatesAndRejectsNoop(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	state := model.ProjectState{
		Path:           "/tmp/demo",
		Name:           "demo",
		Status:         model.StatusIdle,
		AttentionScore: 10,
		InScope:        true,
		UpdatedAt:      now,
		Sessions: []model.SessionEvidence{
			{
				SessionID:           "ses_summary",
				ProjectPath:         "/tmp/demo",
				DetectedProjectPath: "/tmp/demo",
				SessionFile:         "/tmp/demo-session.jsonl",
				Format:              "modern",
				LastEventAt:         now,
			},
		},
	}
	if err := st.UpsertProjectState(ctx, state); err != nil {
		t.Fatalf("upsert state: %v", err)
	}
	if _, err := st.QueueSessionClassification(ctx, model.SessionClassification{
		SessionID:         "ses_summary",
		ProjectPath:       "/tmp/demo",
		SessionFile:       "/tmp/demo-session.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-summary",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}, 15*time.Minute); err != nil {
		t.Fatalf("queue classification: %v", err)
	}

	updated, err := st.UpdateSessionClassificationSummary(ctx, "ses_summary", "Turn completed")
	if err != nil {
		t.Fatalf("update summary: %v", err)
	}
	if !updated {
		t.Fatalf("expected initial update to change summary")
	}

	unchanged, err := st.UpdateSessionClassificationSummary(ctx, "ses_summary", "Turn completed")
	if err != nil {
		t.Fatalf("update summary unchanged: %v", err)
	}
	if unchanged {
		t.Fatalf("expected no-op update to skip")
	}

	if _, err := st.UpdateSessionClassificationSummary(ctx, "", "No session"); err == nil {
		t.Fatalf("expected empty session id to fail")
	}
}

func TestSessionClassificationAttemptGuardsIgnoreStaleWorker(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	state := model.ProjectState{
		Path:         "/tmp/guarded",
		Name:         "guarded",
		LastActivity: now,
		Status:       model.StatusIdle,
		InScope:      true,
		UpdatedAt:    now,
		Sessions: []model.SessionEvidence{{
			SessionID:   "ses_guarded",
			ProjectPath: "/tmp/guarded",
			SessionFile: "/tmp/guarded/session.jsonl",
			Format:      "modern",
			LastEventAt: now,
		}},
	}
	if err := st.UpsertProjectState(ctx, state); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	base := model.SessionClassification{
		SessionID:         "ses_guarded",
		ProjectPath:       state.Path,
		SessionFile:       state.Sessions[0].SessionFile,
		SessionFormat:     state.Sessions[0].Format,
		SnapshotHash:      "hash-1",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}
	if queued, err := st.QueueSessionClassification(ctx, base, 15*time.Minute); err != nil || !queued {
		t.Fatalf("initial queue: queued=%v err=%v", queued, err)
	}
	claimed, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim first attempt: %v", err)
	}
	advanced, err := st.AdvanceSessionClassificationStage(ctx, &claimed, model.ClassificationStageWaitingForModel)
	if err != nil {
		t.Fatalf("advance first attempt: %v", err)
	}
	if !advanced {
		t.Fatalf("expected first attempt stage advance to succeed")
	}
	staleAttempt := claimed

	requeued := base
	requeued.SnapshotHash = "hash-2"
	requeued.SourceUpdatedAt = now.Add(time.Minute)
	if queued, err := st.QueueSessionClassification(ctx, requeued, 15*time.Minute); err != nil || !queued {
		t.Fatalf("requeue changed snapshot: queued=%v err=%v", queued, err)
	}
	current, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim second attempt: %v", err)
	}
	if current.SnapshotHash != "hash-2" {
		t.Fatalf("second attempt snapshot hash = %q, want hash-2", current.SnapshotHash)
	}

	staleAttempt.Category = model.SessionCategoryCompleted
	staleAttempt.Summary = "stale completion"
	staleAttempt.Confidence = 0.2
	completed, err := st.CompleteSessionClassificationAttempt(ctx, &staleAttempt)
	if err != nil {
		t.Fatalf("complete stale attempt: %v", err)
	}
	if completed {
		t.Fatalf("expected stale attempt completion to be ignored")
	}

	current.Category = model.SessionCategoryCompleted
	current.Summary = "current completion"
	current.Confidence = 0.9
	completed, err = st.CompleteSessionClassificationAttempt(ctx, &current)
	if err != nil {
		t.Fatalf("complete current attempt: %v", err)
	}
	if !completed {
		t.Fatalf("expected current attempt completion to succeed")
	}

	stored, err := st.GetSessionClassification(ctx, base.SessionID)
	if err != nil {
		t.Fatalf("get stored classification: %v", err)
	}
	if stored.Status != model.ClassificationCompleted {
		t.Fatalf("stored status = %s, want completed", stored.Status)
	}
	if stored.Stage != "" {
		t.Fatalf("stored stage = %q, want empty", stored.Stage)
	}
	if stored.Summary != "current completion" {
		t.Fatalf("stored summary = %q, want current completion", stored.Summary)
	}
}

func TestOpenRepairsTerminalSessionClassificationStages(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "repair.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, `
		CREATE TABLE session_classifications (
			session_id TEXT PRIMARY KEY,
			project_path TEXT NOT NULL,
			session_file TEXT NOT NULL,
			session_format TEXT NOT NULL,
			snapshot_hash TEXT NOT NULL,
			status TEXT NOT NULL,
			stage TEXT NOT NULL DEFAULT '',
			category TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '',
			confidence REAL NOT NULL DEFAULT 0,
			model TEXT NOT NULL DEFAULT '',
			classifier_version TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			source_updated_at INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			stage_started_at INTEGER,
			updated_at INTEGER NOT NULL,
			completed_at INTEGER
		);
		INSERT INTO session_classifications(
			session_id, project_path, session_file, session_format, snapshot_hash,
			status, stage, category, summary, confidence, model, classifier_version,
			last_error, source_updated_at, created_at, stage_started_at, updated_at, completed_at
		) VALUES (
			'ses_repair', '/tmp/repair', '/tmp/repair/session.jsonl', 'modern', 'hash-repair',
			'completed', 'waiting_for_model', 'completed', 'done', 1, 'gpt-5-mini', 'v1',
			'', 1, 1, 123, 2, 2
		);
	`)
	if err != nil {
		t.Fatalf("seed legacy terminal row: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close sqlite: %v", err)
	}

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open repaired store: %v", err)
	}
	defer st.Close()

	stored, err := st.GetSessionClassification(ctx, "ses_repair")
	if err != nil {
		t.Fatalf("get repaired classification: %v", err)
	}
	if stored.Status != model.ClassificationCompleted {
		t.Fatalf("status = %s, want completed", stored.Status)
	}
	if stored.Stage != "" {
		t.Fatalf("stage = %q, want empty", stored.Stage)
	}
	if !stored.StageStartedAt.IsZero() {
		t.Fatalf("expected repaired stage timestamp to be zero, got %v", stored.StageStartedAt)
	}
}

func TestOpenMergesSessionClassificationIdentityCollisions(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "repair-duplicates.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	_, err = db.ExecContext(ctx, `
		CREATE TABLE session_classifications (
			session_id TEXT PRIMARY KEY,
			project_path TEXT NOT NULL,
			session_file TEXT NOT NULL,
			session_format TEXT NOT NULL,
			snapshot_hash TEXT NOT NULL,
			status TEXT NOT NULL,
			stage TEXT NOT NULL DEFAULT '',
			category TEXT NOT NULL DEFAULT '',
			summary TEXT NOT NULL DEFAULT '',
			confidence REAL NOT NULL DEFAULT 0,
			model TEXT NOT NULL DEFAULT '',
			classifier_version TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			source_updated_at INTEGER NOT NULL,
			created_at INTEGER NOT NULL,
			stage_started_at INTEGER,
			updated_at INTEGER NOT NULL,
			completed_at INTEGER,
			source TEXT NOT NULL DEFAULT '',
			raw_session_id TEXT NOT NULL DEFAULT ''
		);
		INSERT INTO session_classifications(
			session_id, project_path, session_file, session_format, snapshot_hash,
			status, stage, category, summary, confidence, model, classifier_version,
			last_error, source_updated_at, created_at, stage_started_at, updated_at, completed_at, source, raw_session_id
		) VALUES (
			'ses_dup', '/tmp/repair', '/tmp/repair/session.jsonl', 'modern', 'hash-dup',
			'completed', '', 'completed', 'legacy summary', 1, 'gpt-5-mini', 'v1',
			'', 100, 50, NULL, 150, 150, '', ''
		);
		INSERT INTO session_classifications(
			session_id, project_path, session_file, session_format, snapshot_hash,
			status, stage, category, summary, confidence, model, classifier_version,
			last_error, source_updated_at, created_at, stage_started_at, updated_at, completed_at, source, raw_session_id
		) VALUES (
			'codex:ses_dup', '/tmp/repair', '/tmp/repair/session.jsonl', 'modern', 'hash-dup',
			'completed', '', 'completed', '', 0, 'gpt-5-mini', 'v1',
			'', 120, 60, NULL, 200, 200, 'codex', 'ses_dup'
		);
	`)
	if err != nil {
		t.Fatalf("seed duplicate identities: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close sqlite: %v", err)
	}

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open repaired store: %v", err)
	}
	defer st.Close()

	got, err := st.GetSessionClassification(ctx, "ses_dup")
	if err != nil {
		t.Fatalf("get repaired classification by raw id: %v", err)
	}
	if got.SessionID != "codex:ses_dup" {
		t.Fatalf("session_id = %q, want %q", got.SessionID, "codex:ses_dup")
	}
	if got.RawSessionID != "ses_dup" {
		t.Fatalf("raw_session_id = %q, want %q", got.RawSessionID, "ses_dup")
	}
	if got.Source != model.SessionSourceCodex {
		t.Fatalf("source = %q, want %q", got.Source, model.SessionSourceCodex)
	}
	if got.Summary != "legacy summary" {
		t.Fatalf("summary = %q, want %q", got.Summary, "legacy summary")
	}

	all, err := st.ListSessionClassifications(ctx, "/tmp/repair", "")
	if err != nil {
		t.Fatalf("list repaired classifications: %v", err)
	}
	if len(all) != 1 {
		t.Fatalf("classification count = %d, want 1", len(all))
	}
}

func TestGetSessionClassificationPrefersCanonicalDuplicateOverRawExactMatch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	if _, err := st.db.ExecContext(ctx, `
		INSERT INTO session_classifications(
			session_id, project_path, session_file, session_format, snapshot_hash,
			status, stage, category, summary, confidence, model, classifier_version,
			last_error, source_updated_at, created_at, stage_started_at, updated_at, completed_at, source, raw_session_id
		) VALUES
			('ses_dup_lookup', '/tmp/lookup', '/tmp/lookup/session.jsonl', 'modern', 'hash-raw',
			 'pending', 'queued', '', '', 0, 'gpt-5-mini', 'v1',
			 '', ?, ?, ?, ?, NULL, '', ''),
			('codex:ses_dup_lookup', '/tmp/lookup', '/tmp/lookup/session.jsonl', 'modern', 'hash-canonical',
			 'completed', '', 'completed', 'canonical summary', 0.9, 'gpt-5-mini', 'v1',
			 '', ?, ?, NULL, ?, ?, 'codex', 'ses_dup_lookup')
	`, now.Unix(), now.Unix(), now.Unix(), now.Unix(), now.Unix(), now.Unix(), now.Add(time.Second).Unix(), now.Add(time.Second).Unix()); err != nil {
		t.Fatalf("seed duplicate lookup rows: %v", err)
	}

	got, err := st.GetSessionClassification(ctx, "ses_dup_lookup")
	if err != nil {
		t.Fatalf("get classification by raw id: %v", err)
	}
	if got.SessionID != "codex:ses_dup_lookup" {
		t.Fatalf("session_id = %q, want %q", got.SessionID, "codex:ses_dup_lookup")
	}
	if got.Status != model.ClassificationCompleted {
		t.Fatalf("status = %s, want completed", got.Status)
	}
	if got.Summary != "canonical summary" {
		t.Fatalf("summary = %q, want canonical summary", got.Summary)
	}
}

func TestClaimNextPendingSessionClassificationSkipsRawDuplicateWhenCanonicalExists(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:         "/tmp/claim-skip",
		Name:         "claim-skip",
		LastActivity: now,
		Status:       model.StatusIdle,
		InScope:      true,
		UpdatedAt:    now,
	}); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	if _, err := st.db.ExecContext(ctx, `
		INSERT INTO session_classifications(
			session_id, project_path, session_file, session_format, snapshot_hash,
			status, stage, category, summary, confidence, model, classifier_version,
			last_error, source_updated_at, created_at, stage_started_at, updated_at, completed_at, source, raw_session_id
		) VALUES
			('ses_dup_claim', '/tmp/claim-skip', '/tmp/claim-skip/session.jsonl', 'modern', 'hash-raw',
			 'pending', 'queued', '', '', 0, 'gpt-5-mini', 'v1',
			 '', ?, ?, ?, ?, NULL, '', ''),
			('codex:ses_dup_claim', '/tmp/claim-skip', '/tmp/claim-skip/session.jsonl', 'modern', 'hash-canonical',
			 'completed', '', 'completed', 'done', 0.9, 'gpt-5-mini', 'v1',
			 '', ?, ?, NULL, ?, ?, 'codex', 'ses_dup_claim')
	`, now.Unix(), now.Unix(), now.Unix(), now.Unix(), now.Unix(), now.Unix(), now.Add(time.Second).Unix(), now.Add(time.Second).Unix()); err != nil {
		t.Fatalf("seed duplicate claim rows: %v", err)
	}

	if _, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("claim pending duplicate = %v, want sql.ErrNoRows", err)
	}
}

func TestGetProjectSummaryPrefersCanonicalLatestClassificationForRawSessionID(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:         "/tmp/summary-canonical",
		Name:         "summary-canonical",
		LastActivity: now,
		Status:       model.StatusActive,
		InScope:      true,
		UpdatedAt:    now,
	}); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	if _, err := st.db.ExecContext(ctx, `DELETE FROM project_sessions WHERE project_path = ?`, "/tmp/summary-canonical"); err != nil {
		t.Fatalf("clear project sessions: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `
		INSERT INTO project_sessions(
			session_id, source, raw_session_id, project_path, detected_project_path, session_file, format, snapshot_hash,
			started_at, last_event_at, error_count, latest_turn_started_at, latest_turn_state_known, latest_turn_completed, updated_at
		) VALUES (
			'ses_summary_dup', '', '', '/tmp/summary-canonical', '/tmp/summary-canonical', '/tmp/summary-canonical/session.jsonl', 'modern', 'hash-summary',
			?, ?, 0, NULL, 1, 1, ?
		)
	`, now.Unix(), now.Unix(), now.Unix()); err != nil {
		t.Fatalf("insert raw latest project session: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `
		INSERT INTO session_classifications(
			session_id, project_path, session_file, session_format, snapshot_hash,
			status, stage, category, summary, confidence, model, classifier_version,
			last_error, source_updated_at, created_at, stage_started_at, updated_at, completed_at, source, raw_session_id
		) VALUES
			('ses_summary_dup', '/tmp/summary-canonical', '/tmp/summary-canonical/session.jsonl', 'modern', 'hash-summary',
			 'pending', 'queued', '', '', 0, 'gpt-5-mini', 'v1',
			 '', ?, ?, ?, ?, NULL, '', ''),
			('codex:ses_summary_dup', '/tmp/summary-canonical', '/tmp/summary-canonical/session.jsonl', 'modern', 'hash-summary',
			 'completed', '', 'completed', 'canonical summary', 0.9, 'gpt-5-mini', 'v1',
			 '', ?, ?, NULL, ?, ?, 'codex', 'ses_summary_dup')
	`, now.Unix(), now.Unix(), now.Unix(), now.Unix(), now.Unix(), now.Unix(), now.Add(time.Second).Unix(), now.Add(time.Second).Unix()); err != nil {
		t.Fatalf("seed summary duplicate rows: %v", err)
	}

	summary, err := st.GetProjectSummary(ctx, "/tmp/summary-canonical", true)
	if err != nil {
		t.Fatalf("get project summary: %v", err)
	}
	if summary.LatestSessionClassification != model.ClassificationCompleted {
		t.Fatalf("latest session classification = %s, want completed", summary.LatestSessionClassification)
	}
	if summary.LatestSessionSummary != "canonical summary" {
		t.Fatalf("latest session summary = %q, want canonical summary", summary.LatestSessionSummary)
	}
}

func TestQueueSessionClassificationFailedSameSnapshotCanRetryImmediatelyWhenForced(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	classification := model.SessionClassification{
		SessionID:         "ses_force_retry",
		ProjectPath:       "/tmp/force-retry",
		SessionFile:       "/tmp/force-retry/session.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-force-retry",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}
	classification = model.NormalizeSessionClassificationIdentity(classification)
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:         classification.ProjectPath,
		Name:         "force-retry",
		LastActivity: now,
		Status:       model.StatusIdle,
		InScope:      true,
		UpdatedAt:    now,
		Sessions: []model.SessionEvidence{{
			SessionID:   classification.SessionID,
			ProjectPath: classification.ProjectPath,
			SessionFile: classification.SessionFile,
			Format:      classification.SessionFormat,
			LastEventAt: now,
		}},
	}); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil || !queued {
		t.Fatalf("initial queue: queued=%v err=%v", queued, err)
	}
	claimed, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim classification: %v", err)
	}
	if err := st.FailSessionClassification(ctx, claimed.SessionID, "network offline"); err != nil {
		t.Fatalf("fail classification: %v", err)
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil {
		t.Fatalf("normal retry queue: %v", err)
	} else if queued {
		t.Fatalf("expected retry window to block same-snapshot failed classification")
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 0); err != nil {
		t.Fatalf("forced retry queue: %v", err)
	} else if !queued {
		t.Fatalf("expected forced retry to requeue failed classification immediately")
	}

	requeued, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim requeued classification: %v", err)
	}
	if requeued.SessionID != classification.SessionID {
		t.Fatalf("requeued session_id = %s, want %s", requeued.SessionID, classification.SessionID)
	}
}

func TestQueueSessionClassificationRetriesStaleLCAgentUnsupportedFormatFailure(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	classification := model.NormalizeSessionClassificationIdentity(model.SessionClassification{
		Source:            model.SessionSourceLCAgent,
		SessionID:         "lca_old_unsupported",
		ProjectPath:       "/tmp/lcagent-unsupported-retry",
		SessionFile:       "/tmp/lcagent-unsupported-retry/session.jsonl",
		SessionFormat:     "lcagent_jsonl",
		SnapshotHash:      "hash-lcagent-unsupported-retry",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	})
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:         classification.ProjectPath,
		Name:         "lcagent-unsupported-retry",
		LastActivity: now,
		Status:       model.StatusIdle,
		InScope:      true,
		UpdatedAt:    now,
		Sessions: []model.SessionEvidence{{
			Source:      model.SessionSourceLCAgent,
			SessionID:   classification.SessionID,
			ProjectPath: classification.ProjectPath,
			SessionFile: classification.SessionFile,
			Format:      classification.SessionFormat,
			LastEventAt: now,
		}},
	}); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil || !queued {
		t.Fatalf("initial queue: queued=%v err=%v", queued, err)
	}
	claimed, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim classification: %v", err)
	}
	if err := st.FailSessionClassification(ctx, claimed.SessionID, "unsupported session format: lcagent_jsonl"); err != nil {
		t.Fatalf("fail classification: %v", err)
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil {
		t.Fatalf("retry unsupported format failure: %v", err)
	} else if !queued {
		t.Fatalf("expected stale unsupported LCAgent format failure to requeue immediately")
	}
}

func TestQueueSessionClassificationNewSnapshotCarriesCurrentAssessmentDisplay(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	classification := model.NormalizeSessionClassificationIdentity(model.SessionClassification{
		SessionID:         "ses_clear_stale_payload",
		ProjectPath:       "/tmp/clear-stale-payload",
		SessionFile:       "/tmp/clear-stale-payload/session.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-old",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	})
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:         classification.ProjectPath,
		Name:         "clear-stale-payload",
		LastActivity: now,
		Status:       model.StatusIdle,
		InScope:      true,
		UpdatedAt:    now,
		Sessions: []model.SessionEvidence{{
			SessionID:   classification.SessionID,
			ProjectPath: classification.ProjectPath,
			SessionFile: classification.SessionFile,
			Format:      classification.SessionFormat,
			LastEventAt: now,
		}},
	}); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil || !queued {
		t.Fatalf("initial queue: queued=%v err=%v", queued, err)
	}
	classification.Category = model.SessionCategoryCompleted
	classification.Summary = "Old completed assessment should not leak into a new attempt."
	classification.Confidence = 0.91
	classification.CompletedAt = now
	if err := st.CompleteSessionClassification(ctx, classification); err != nil {
		t.Fatalf("complete classification: %v", err)
	}

	classification.SnapshotHash = "hash-new"
	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil {
		t.Fatalf("queue new snapshot: %v", err)
	} else if !queued {
		t.Fatalf("expected new snapshot to queue")
	}
	requeued, err := st.GetSessionClassification(ctx, classification.SessionID)
	if err != nil {
		t.Fatalf("get requeued classification: %v", err)
	}
	if requeued.Status != model.ClassificationPending {
		t.Fatalf("status = %s, want pending", requeued.Status)
	}
	if requeued.Category != model.SessionCategoryCompleted {
		t.Fatalf("category = %s, want carried completed category", requeued.Category)
	}
	if requeued.Summary != classification.Summary {
		t.Fatalf("summary = %q, want carried current assessment", requeued.Summary)
	}
	if requeued.Confidence != 0 {
		t.Fatalf("confidence = %v, want 0 while refresh is pending", requeued.Confidence)
	}
	project, err := st.GetProjectSummary(ctx, classification.ProjectPath, false)
	if err != nil {
		t.Fatalf("get project summary during refresh: %v", err)
	}
	if project.LatestSessionSummary != classification.Summary {
		t.Fatalf("project latest summary = %q, want carried current assessment", project.LatestSessionSummary)
	}
	if project.LatestSessionClassificationType != model.SessionCategoryCompleted {
		t.Fatalf("project latest assessment = %s, want carried completed category", project.LatestSessionClassificationType)
	}

	claimed, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim requeued classification: %v", err)
	}
	if claimed.Category != model.SessionCategoryCompleted || claimed.Summary != classification.Summary {
		t.Fatalf("claimed assessment display = %s/%q, want carried current assessment", claimed.Category, claimed.Summary)
	}
	if err := st.FailSessionClassification(ctx, claimed.SessionID, "model unavailable"); err != nil {
		t.Fatalf("fail classification: %v", err)
	}
	failed, err := st.GetSessionClassification(ctx, classification.SessionID)
	if err != nil {
		t.Fatalf("get failed classification: %v", err)
	}
	if failed.Category != model.SessionCategoryCompleted {
		t.Fatalf("failed category = %s, want carried completed category", failed.Category)
	}
	if failed.Summary != classification.Summary {
		t.Fatalf("failed summary = %q, want carried current assessment", failed.Summary)
	}
	if failed.Confidence != 0 {
		t.Fatalf("failed confidence = %v, want 0", failed.Confidence)
	}
}

func TestQueueSessionClassificationCompletedSameSnapshotWithBlankSummaryRequeues(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	classification := model.SessionClassification{
		SessionID:         "ses_blank_summary_retry",
		ProjectPath:       "/tmp/blank-summary-retry",
		SessionFile:       "/tmp/blank-summary-retry/session.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-blank-summary-retry",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           classification.ProjectPath,
		Name:           "blank-summary-retry",
		Status:         model.StatusIdle,
		AttentionScore: 12,
		PresentOnDisk:  true,
		InScope:        true,
		UpdatedAt:      now,
		Sessions: []model.SessionEvidence{{
			SessionID:    classification.SessionID,
			ProjectPath:  classification.ProjectPath,
			SessionFile:  classification.SessionFile,
			Format:       classification.SessionFormat,
			LastEventAt:  now,
			SnapshotHash: classification.SnapshotHash,
		}},
	}); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil || !queued {
		t.Fatalf("initial queue: queued=%v err=%v", queued, err)
	}
	claimed, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim classification: %v", err)
	}
	claimed.Category = model.SessionCategoryUnknown
	claimed.Summary = ""
	claimed.Confidence = 0
	if err := st.CompleteSessionClassification(ctx, claimed); err != nil {
		t.Fatalf("complete blank-summary classification: %v", err)
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil {
		t.Fatalf("requeue blank-summary completion: %v", err)
	} else if !queued {
		t.Fatalf("expected blank-summary completed classification to requeue")
	}

	stored, err := st.GetSessionClassification(ctx, classification.SessionID)
	if err != nil {
		t.Fatalf("get classification: %v", err)
	}
	if stored.Status != model.ClassificationPending {
		t.Fatalf("status = %s, want pending after requeue", stored.Status)
	}
	if stored.Stage != model.ClassificationStageQueued {
		t.Fatalf("stage = %s, want queued after requeue", stored.Stage)
	}
}

func TestQueueSessionClassificationCompletedSameSnapshotNewClassifierVersionRequeues(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	classification := model.SessionClassification{
		SessionID:         "ses_version_retry",
		ProjectPath:       "/tmp/version-retry",
		SessionFile:       "/tmp/version-retry/session.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-version-retry",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:           classification.ProjectPath,
		Name:           "version-retry",
		Status:         model.StatusIdle,
		AttentionScore: 12,
		PresentOnDisk:  true,
		InScope:        true,
		UpdatedAt:      now,
		Sessions: []model.SessionEvidence{{
			SessionID:    classification.SessionID,
			ProjectPath:  classification.ProjectPath,
			SessionFile:  classification.SessionFile,
			Format:       classification.SessionFormat,
			LastEventAt:  now,
			SnapshotHash: classification.SnapshotHash,
		}},
	}); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil || !queued {
		t.Fatalf("initial queue: queued=%v err=%v", queued, err)
	}
	claimed, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim classification: %v", err)
	}
	claimed.Category = model.SessionCategoryCompleted
	claimed.Summary = "Old completed assessment."
	claimed.Confidence = 0.9
	if err := st.CompleteSessionClassification(ctx, claimed); err != nil {
		t.Fatalf("complete classification: %v", err)
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil {
		t.Fatalf("requeue same version: %v", err)
	} else if queued {
		t.Fatalf("expected same snapshot and classifier version to stay skipped")
	}

	classification.ClassifierVersion = "v2"
	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil {
		t.Fatalf("requeue new classifier version: %v", err)
	} else if !queued {
		t.Fatalf("expected same snapshot with new classifier version to requeue")
	}

	stored, err := st.GetSessionClassification(ctx, classification.SessionID)
	if err != nil {
		t.Fatalf("get classification: %v", err)
	}
	if stored.Status != model.ClassificationPending {
		t.Fatalf("status = %s, want pending after version requeue", stored.Status)
	}
	if stored.ClassifierVersion != "v2" {
		t.Fatalf("classifier version = %q, want v2", stored.ClassifierVersion)
	}
	if stored.Category != model.SessionCategoryCompleted || stored.Summary != claimed.Summary {
		t.Fatalf("carried assessment = %s/%q, want %s/%q", stored.Category, stored.Summary, model.SessionCategoryCompleted, claimed.Summary)
	}
	if stored.Confidence != 0 {
		t.Fatalf("confidence = %v, want 0 while version refresh is pending", stored.Confidence)
	}
}

func TestQueueSessionClassificationRunningSameSnapshotDoesNotRetryImmediately(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	classification := model.SessionClassification{
		SessionID:         "ses_running_retry",
		ProjectPath:       "/tmp/running-retry",
		SessionFile:       "/tmp/running-retry/session.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-running-retry",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:         classification.ProjectPath,
		Name:         "running-retry",
		LastActivity: now,
		Status:       model.StatusIdle,
		InScope:      true,
		UpdatedAt:    now,
		Sessions: []model.SessionEvidence{{
			SessionID:   classification.SessionID,
			ProjectPath: classification.ProjectPath,
			SessionFile: classification.SessionFile,
			Format:      classification.SessionFormat,
			LastEventAt: now,
		}},
	}); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 15*time.Minute); err != nil || !queued {
		t.Fatalf("initial queue: queued=%v err=%v", queued, err)
	}
	if _, err := st.ClaimNextPendingSessionClassification(ctx, time.Minute); err != nil {
		t.Fatalf("claim classification: %v", err)
	}

	if queued, err := st.QueueSessionClassification(ctx, classification, 0); err != nil {
		t.Fatalf("forced retry queue while running: %v", err)
	} else if queued {
		t.Fatalf("expected running same-snapshot classification to stay blocked")
	}

	stored, err := st.GetSessionClassification(ctx, classification.SessionID)
	if err != nil {
		t.Fatalf("get classification: %v", err)
	}
	if stored.Status != model.ClassificationRunning {
		t.Fatalf("status = %s, want running", stored.Status)
	}
}

func TestPathAliasesAndFingerprintsRoundTrip(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	if err := st.UpsertPathAlias(ctx, model.PathAlias{
		OldPath:   "/tmp/old-path",
		NewPath:   "/tmp/new-path",
		Reason:    "git_recent_hash_match",
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("upsert path alias: %v", err)
	}
	if err := st.UpsertProjectGitFingerprint(ctx, model.ProjectGitFingerprint{
		ProjectPath:  "/tmp/new-path",
		HeadHash:     "abc123",
		RecentHashes: []string{"abc123", "def456", "789xyz"},
		UpdatedAt:    now,
	}); err != nil {
		t.Fatalf("upsert git fingerprint: %v", err)
	}

	aliases, err := st.GetPathAliases(ctx)
	if err != nil {
		t.Fatalf("get path aliases: %v", err)
	}
	alias, ok := aliases["/tmp/old-path"]
	if !ok {
		t.Fatalf("expected stored alias for old path")
	}
	if alias.NewPath != "/tmp/new-path" || alias.Reason != "git_recent_hash_match" {
		t.Fatalf("unexpected alias: %#v", alias)
	}

	fingerprints, err := st.GetProjectGitFingerprints(ctx)
	if err != nil {
		t.Fatalf("get git fingerprints: %v", err)
	}
	fingerprint, ok := fingerprints["/tmp/new-path"]
	if !ok {
		t.Fatalf("expected stored git fingerprint")
	}
	if fingerprint.HeadHash != "abc123" {
		t.Fatalf("head hash = %s, want abc123", fingerprint.HeadHash)
	}
	if len(fingerprint.RecentHashes) != 3 || fingerprint.RecentHashes[1] != "def456" {
		t.Fatalf("unexpected recent hashes: %#v", fingerprint.RecentHashes)
	}
}

func TestMoveProjectPathCollisionsReleaseConnections(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now()
	oldPath, newPath := "/tmp/move-source", "/tmp/move-target"
	for _, path := range []string{oldPath, newPath} {
		if err := st.UpsertProjectState(ctx, model.ProjectState{
			Path:      path,
			Name:      filepath.Base(path),
			Status:    model.StatusIdle,
			InScope:   true,
			UpdatedAt: now,
		}); err != nil {
			t.Fatalf("create project %s: %v", path, err)
		}
	}

	for attempt := 0; attempt < sqliteMaxOpenConns*2; attempt++ {
		if err := st.MoveProjectPath(ctx, oldPath, newPath, now); !errors.Is(err, ErrProjectPathExists) {
			t.Fatalf("collision %d: got %v, want ErrProjectPathExists", attempt+1, err)
		}
		if inUse := st.db.Stats().InUse; inUse != 0 {
			t.Fatalf("collision %d left %d connections in use", attempt+1, inUse)
		}
	}

	for _, path := range []string{oldPath, newPath} {
		if _, err := st.GetProjectSummary(ctx, path, false); err != nil {
			t.Fatalf("read project after collisions: %v", err)
		}
	}
	if err := st.MoveProjectPath(ctx, oldPath, "/tmp/move-success", now); err != nil {
		t.Fatalf("move after collisions: %v", err)
	}
}

func TestMoveProjectPathPreservesData(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().Add(-30 * time.Minute).UTC().Truncate(time.Second)
	oldPath := "/tmp/old-project"
	newPath := "/tmp/new-project"

	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:                oldPath,
		Name:                "old-project",
		LastActivity:        now,
		Status:              model.StatusIdle,
		AttentionScore:      12,
		RepoBranch:          "master",
		WorktreeMergeStatus: model.WorktreeMergeStatusNotMerged,
		RepoDirty:           true,
		RepoConflict:        true,
		RepoSyncStatus:      model.RepoSyncAhead,
		RepoAheadCount:      2,
		InScope:             true,
		Pinned:              true,
		AttentionReason: []model.AttentionReason{{
			Code:   "idle",
			Text:   "Idle for a while",
			Weight: 10,
		}},
		Sessions: []model.SessionEvidence{{
			SessionID:           "ses_move",
			ProjectPath:         oldPath,
			DetectedProjectPath: oldPath,
			SessionFile:         "/tmp/ses_move.jsonl",
			Format:              "modern",
			StartedAt:           now.Add(-10 * time.Minute),
			LastEventAt:         now,
			ErrorCount:          1,
		}},
		Artifacts: []model.ArtifactEvidence{{
			Path:      "/tmp/out.txt",
			Kind:      "file",
			UpdatedAt: now,
			Note:      "artifact",
		}},
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("upsert project state: %v", err)
	}
	item, err := st.AddTodo(ctx, oldPath, "Move the linked worktree cleanup flow")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	if err := st.SetWorktreeOriginTodoID(ctx, oldPath, item.ID); err != nil {
		t.Fatalf("set worktree origin todo id: %v", err)
	}
	if err := st.SetRunCommand(ctx, oldPath, "pnpm dev"); err != nil {
		t.Fatalf("set run command: %v", err)
	}
	if err := st.SetProjectDisplayName(ctx, oldPath, "Friendly name"); err != nil {
		t.Fatalf("set display name: %v", err)
	}
	if err := st.AddEvent(ctx, model.StoredEvent{
		At:          now,
		ProjectPath: oldPath,
		Type:        "project_changed",
		Payload:     "status=idle score=12",
	}); err != nil {
		t.Fatalf("add event: %v", err)
	}
	if queued, err := st.QueueSessionClassification(ctx, model.SessionClassification{
		SessionID:         "ses_move",
		ProjectPath:       oldPath,
		SessionFile:       "/tmp/ses_move.jsonl",
		SessionFormat:     "modern",
		SnapshotHash:      "hash-move-1",
		Model:             "gpt-5-mini",
		ClassifierVersion: "v1",
		SourceUpdatedAt:   now,
	}, time.Minute); err != nil || !queued {
		t.Fatalf("queue classification: queued=%v err=%v", queued, err)
	}

	movedAt := time.Now().UTC().Truncate(time.Second)
	if err := st.MoveProjectPath(ctx, oldPath, newPath, movedAt); err != nil {
		t.Fatalf("move project path: %v", err)
	}

	if _, err := st.GetProjectDetail(ctx, oldPath, 5); err == nil {
		t.Fatalf("expected old project path to be gone after move")
	}

	detail, err := st.GetProjectDetail(ctx, newPath, 5)
	if err != nil {
		t.Fatalf("get moved project detail: %v", err)
	}
	if detail.Summary.Path != newPath {
		t.Fatalf("summary path = %s, want %s", detail.Summary.Path, newPath)
	}
	if detail.Summary.MovedFromPath != oldPath {
		t.Fatalf("moved_from_path = %s, want %s", detail.Summary.MovedFromPath, oldPath)
	}
	if detail.Summary.MovedAt.Unix() != movedAt.Unix() {
		t.Fatalf("moved_at = %s, want %s", detail.Summary.MovedAt, movedAt)
	}
	if !detail.Summary.RepoDirty {
		t.Fatalf("expected repo_dirty to survive move: %#v", detail.Summary)
	}
	if !detail.Summary.RepoConflict {
		t.Fatalf("expected repo_conflict to survive move: %#v", detail.Summary)
	}
	if detail.Summary.RepoBranch != "master" {
		t.Fatalf("expected repo_branch to survive move: %#v", detail.Summary)
	}
	if detail.Summary.RepoSyncStatus != model.RepoSyncAhead || detail.Summary.RepoAheadCount != 2 || detail.Summary.RepoBehindCount != 0 {
		t.Fatalf("expected repo sync data to survive move: %#v", detail.Summary)
	}
	if detail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusNotMerged {
		t.Fatalf("expected worktree_merge_status to survive move: %#v", detail.Summary)
	}
	if detail.Summary.WorktreeOriginTodoID != item.ID {
		t.Fatalf("expected worktree origin todo id to survive move: %#v", detail.Summary)
	}
	if !detail.Summary.Pinned || detail.Summary.RunCommand != "pnpm dev" {
		t.Fatalf("expected pin/run command to survive move: %#v", detail.Summary)
	}
	if detail.Summary.DisplayName != "Friendly name" {
		t.Fatalf("expected display name to survive move: %#v", detail.Summary)
	}
	if len(detail.Reasons) != 1 || detail.Reasons[0].Code != "idle" {
		t.Fatalf("expected reasons to survive move, got %#v", detail.Reasons)
	}
	if len(detail.Sessions) != 1 || detail.Sessions[0].ProjectPath != newPath {
		t.Fatalf("expected sessions to move paths, got %#v", detail.Sessions)
	}
	if detail.Sessions[0].DetectedProjectPath != oldPath {
		t.Fatalf("expected detected path to preserve origin, got %#v", detail.Sessions)
	}
	if len(detail.Artifacts) != 1 {
		t.Fatalf("expected artifacts to survive move, got %#v", detail.Artifacts)
	}
	if len(detail.RecentEvents) != 1 || detail.RecentEvents[0].ProjectPath != newPath {
		t.Fatalf("expected events to move paths, got %#v", detail.RecentEvents)
	}

	classification, err := st.GetSessionClassification(ctx, "ses_move")
	if err != nil {
		t.Fatalf("get moved classification: %v", err)
	}
	if classification.ProjectPath != newPath {
		t.Fatalf("classification project path = %s, want %s", classification.ProjectPath, newPath)
	}
}

func TestRememberRecentProjectParentPathKeepsNewestUniquePaths(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	for _, path := range []string{"/tmp/one", "/tmp/two", "/tmp/three", "/tmp/two", "/tmp/four"} {
		if err := st.RememberRecentProjectParentPath(ctx, path, 3); err != nil {
			t.Fatalf("remember recent parent path %q: %v", path, err)
		}
	}

	got, err := st.ListRecentProjectParentPaths(ctx, 5)
	if err != nil {
		t.Fatalf("list recent parent paths: %v", err)
	}
	want := []string{"/tmp/four", "/tmp/two", "/tmp/three"}
	if len(got) != len(want) {
		t.Fatalf("recent parent path count = %d, want %d (%v)", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("recent parent path %d = %q, want %q (all=%v)", i, got[i], want[i], got)
		}
	}
}

func TestCommitTodoCheckAutomaticallyRetriesAfterBackoff(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/retry-commit-todo"
	headHash := "future-head"
	queued, err := st.QueueCommitTodoCheck(ctx, model.CommitTodoCheck{
		ProjectPath: projectPath,
		BaseHash:    "base",
		HeadHash:    headHash,
		UpdatedAt:   time.Now(),
	})
	if err != nil || !queued {
		t.Fatalf("QueueCommitTodoCheck() = %v, %v; want queued", queued, err)
	}

	claimed, err := st.ClaimNextQueuedCommitTodoCheck(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim first attempt: %v", err)
	}
	if !claimed.AutoRetry || claimed.AttemptCount != 1 {
		t.Fatalf("first claim retry state = auto:%v attempt:%d, want true/1", claimed.AutoRetry, claimed.AttemptCount)
	}
	claimed.Model = "test-model"
	claimed.CompletedTodoIDs = []int64{41}
	claimed.DecisionJSON = `[{"id":41,"confidence":0.91}]`
	claimed.EvidenceJSON = `{"strategy":"focused_model_selection"}`
	if updated, err := st.FailCommitTodoCheck(ctx, claimed, "temporary model failure", time.Hour); err != nil || !updated {
		t.Fatalf("FailCommitTodoCheck() = %v, %v; want updated", updated, err)
	}

	failed, err := st.GetCommitTodoCheck(ctx, projectPath, headHash)
	if err != nil {
		t.Fatalf("get failed check: %v", err)
	}
	if failed.Status != model.CommitTodoCheckFailed || failed.LastError != "temporary model failure" {
		t.Fatalf("failed check = %#v", failed)
	}
	if !failed.NextAttemptAt.After(time.Now().Add(50 * time.Minute)) {
		t.Fatalf("next attempt = %s, want roughly one hour in the future", failed.NextAttemptAt)
	}
	if failed.DecisionJSON != claimed.DecisionJSON || failed.EvidenceJSON != claimed.EvidenceJSON || !reflect.DeepEqual(failed.CompletedTodoIDs, []int64{41}) {
		t.Fatalf("failed diagnostics were not preserved: %#v", failed)
	}
	if _, err := st.ClaimNextQueuedCommitTodoCheck(ctx, time.Minute); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("claim before retry deadline error = %v, want sql.ErrNoRows", err)
	}

	if _, err := st.db.ExecContext(ctx, `
		UPDATE commit_todo_checks SET next_attempt_at = ?
		WHERE project_path = ? AND head_hash = ?
	`, time.Now().Add(-time.Minute).Unix(), projectPath, headHash); err != nil {
		t.Fatalf("make retry due: %v", err)
	}
	retried, err := st.ClaimNextQueuedCommitTodoCheck(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim retry: %v", err)
	}
	if retried.AttemptCount != 2 || !retried.AutoRetry {
		t.Fatalf("retry claim = %#v, want attempt 2 with automatic retry", retried)
	}
	if retried.DecisionJSON != claimed.DecisionJSON || retried.EvidenceJSON != claimed.EvidenceJSON || !reflect.DeepEqual(retried.CompletedTodoIDs, []int64{41}) {
		t.Fatalf("retry lost prior progress or diagnostics: %#v", retried)
	}
}

func TestCommitTodoCheckClaimIsAtomicAcrossConcurrentWorkers(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/atomic-commit-todo-claim"
	headHash := "only-head"
	if queued, err := st.QueueCommitTodoCheck(ctx, model.CommitTodoCheck{
		ProjectPath: projectPath,
		HeadHash:    headHash,
		UpdatedAt:   time.Now(),
	}); err != nil || !queued {
		t.Fatalf("queue commit TODO check = %v, %v", queued, err)
	}

	type claimResult struct {
		check model.CommitTodoCheck
		err   error
	}
	start := make(chan struct{})
	results := make(chan claimResult, 2)
	for range 2 {
		go func() {
			<-start
			check, err := st.ClaimNextQueuedCommitTodoCheck(ctx, time.Hour)
			results <- claimResult{check: check, err: err}
		}()
	}
	close(start)

	claimed := 0
	noRows := 0
	for range 2 {
		result := <-results
		switch {
		case result.err == nil:
			claimed++
			if result.check.HeadHash != headHash || result.check.AttemptCount != 1 {
				t.Fatalf("claimed check = %#v", result.check)
			}
		case errors.Is(result.err, sql.ErrNoRows):
			noRows++
		default:
			t.Fatalf("concurrent claim error = %v", result.err)
		}
	}
	if claimed != 1 || noRows != 1 {
		t.Fatalf("concurrent claims = success:%d no_rows:%d, want 1/1", claimed, noRows)
	}
	stored, err := st.GetCommitTodoCheck(ctx, projectPath, headHash)
	if err != nil {
		t.Fatalf("get claimed check: %v", err)
	}
	if stored.Status != model.CommitTodoCheckRunning || stored.AttemptCount != 1 {
		t.Fatalf("stored claim = %#v, want one running attempt", stored)
	}
}

func TestCommitTodoCheckMigrationLeavesHistoricalFailuresManual(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy-commit-todo.sqlite")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	_, err = db.ExecContext(ctx, `
		CREATE TABLE commit_todo_checks (
			project_path TEXT NOT NULL,
			head_hash TEXT NOT NULL,
			base_hash TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			model TEXT NOT NULL DEFAULT '',
			completed_todo_ids TEXT NOT NULL DEFAULT '',
			last_error TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL,
			PRIMARY KEY(project_path, head_hash)
		);
		INSERT INTO commit_todo_checks(
			project_path, head_hash, base_hash, status, model,
			completed_todo_ids, last_error, created_at, updated_at
		) VALUES (
			'/tmp/legacy-commit-todo', 'legacy-head', 'legacy-base', 'failed',
			'legacy-model', '', 'old failure', 1, 1
		);
		INSERT INTO commit_todo_checks(
			project_path, head_hash, base_hash, status, model,
			completed_todo_ids, last_error, created_at, updated_at
		) VALUES (
			'/tmp/legacy-queued-commit-todo', 'queued-head', 'queued-base', 'queued',
			'', '', '', 2, 2
		);
	`)
	if err != nil {
		_ = db.Close()
		t.Fatalf("seed legacy commit TODO schema: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close legacy sqlite: %v", err)
	}

	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	defer st.Close()

	legacy, err := st.GetCommitTodoCheck(ctx, "/tmp/legacy-commit-todo", "legacy-head")
	if err != nil {
		t.Fatalf("get migrated check: %v", err)
	}
	if legacy.AutoRetry || legacy.AttemptCount != 0 || !legacy.NextAttemptAt.IsZero() {
		t.Fatalf("historical failure unexpectedly opted into automatic retry: %#v", legacy)
	}
	queuedAtUpgrade, err := st.GetCommitTodoCheck(ctx, "/tmp/legacy-queued-commit-todo", "queued-head")
	if err != nil {
		t.Fatalf("get migrated queued check: %v", err)
	}
	if !queuedAtUpgrade.AutoRetry {
		t.Fatalf("queued check did not gain future retry behavior: %#v", queuedAtUpgrade)
	}
	activeCheck, err := st.ClaimNextQueuedCommitTodoCheck(ctx, time.Minute)
	if err != nil {
		t.Fatalf("claim migrated queued check: %v", err)
	}
	if activeCheck.HeadHash != "queued-head" || !activeCheck.AutoRetry {
		t.Fatalf("migrated active check = %#v", activeCheck)
	}
	if updated, err := st.CompleteCommitTodoCheck(ctx, activeCheck); err != nil || !updated {
		t.Fatalf("complete migrated queued check = %v, %v", updated, err)
	}
	if _, err := st.ClaimNextQueuedCommitTodoCheck(ctx, time.Minute); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("historical failure claim error = %v, want sql.ErrNoRows", err)
	}

	requeued, err := st.RequeueRetryableFailedCommitTodoChecks(ctx, "/tmp/legacy-commit-todo")
	if err != nil || requeued != 0 {
		t.Fatalf("RequeueRetryableFailedCommitTodoChecks() = %d, %v; want 0 for historical failure", requeued, err)
	}
	legacyAfterRefresh, err := st.GetCommitTodoCheck(ctx, "/tmp/legacy-commit-todo", "legacy-head")
	if err != nil {
		t.Fatalf("get historical failure after refresh: %v", err)
	}
	if legacyAfterRefresh.Status != model.CommitTodoCheckFailed || legacyAfterRefresh.AutoRetry {
		t.Fatalf("historical failure changed during future-only refresh: %#v", legacyAfterRefresh)
	}
}
