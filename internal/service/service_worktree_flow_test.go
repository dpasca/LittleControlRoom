package service

import (
	"context"
	"database/sql"
	"errors"
	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/scanner"
	"lcroom/internal/store"
	"lcroom/internal/worktreeprep"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestAddTodoAndUpdateQueueWorktreeSuggestionsImmediately(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.AIBackend = config.AIBackendOpenAIAPI
	cfg.OpenAIAPIKey = "test-key"
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Create a cached worktree name when I add the TODO")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	suggestion, err := st.GetTodoWorktreeSuggestion(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetTodoWorktreeSuggestion() after add = %v", err)
	}
	if suggestion.Status != model.TodoWorktreeSuggestionQueued {
		t.Fatalf("suggestion.Status after add = %q, want %q", suggestion.Status, model.TodoWorktreeSuggestionQueued)
	}
	suggestion, err = st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, time.Hour, 0)
	if err != nil {
		t.Fatalf("claim immediately queued todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/cached-worktree-name"
	suggestion.WorktreeSuffix = "feat-cached-worktree-name"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates the worktree name before the launch dialog opens."
	suggestion.Confidence = 0.91
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	if err := svc.UpdateTodo(ctx, projectPath, item.ID, "Refresh the cached worktree name when the TODO changes"); err != nil {
		t.Fatalf("update todo: %v", err)
	}
	suggestion, err = st.GetTodoWorktreeSuggestion(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetTodoWorktreeSuggestion() after update = %v", err)
	}
	if suggestion.Status != model.TodoWorktreeSuggestionQueued {
		t.Fatalf("suggestion.Status after update = %q, want %q", suggestion.Status, model.TodoWorktreeSuggestionQueued)
	}
	if suggestion.BranchName != "" || suggestion.WorktreeSuffix != "" {
		t.Fatalf("suggestion names after update = (%q, %q), want cleared queued suggestion", suggestion.BranchName, suggestion.WorktreeSuffix)
	}
	if _, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, time.Hour, 0); err != nil {
		t.Fatalf("claim immediately requeued todo worktree suggestion: %v", err)
	}
}

func queueTodoWorktreeSuggestionForTest(t *testing.T, ctx context.Context, st *store.Store, todoID int64) {
	t.Helper()
	queued, err := st.QueueTodoWorktreeSuggestion(ctx, todoID)
	if err != nil {
		t.Fatalf("queue todo worktree suggestion: %v", err)
	}
	if queued {
		return
	}
	suggestion, err := st.GetTodoWorktreeSuggestion(ctx, todoID)
	if err != nil {
		t.Fatalf("get existing todo worktree suggestion: %v", err)
	}
	if suggestion.Status != model.TodoWorktreeSuggestionQueued {
		t.Fatalf("existing todo worktree suggestion status = %q, want %q", suggestion.Status, model.TodoWorktreeSuggestionQueued)
	}
}

func writeWorktreePrepConfig(t *testing.T, root, content string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(worktreeprep.ConfigRelPath))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir worktree prep config parent: %v", err)
	}
	if err := os.WriteFile(path, []byte(strings.TrimSpace(content)+"\n"), 0o644); err != nil {
		t.Fatalf("write worktree prep config: %v", err)
	}
}

func sameTestPath(t *testing.T, a, b string) bool {
	t.Helper()
	resolvedA, err := filepath.EvalSymlinks(a)
	if err == nil {
		a = resolvedA
	}
	resolvedB, err := filepath.EvalSymlinks(b)
	if err == nil {
		b = resolvedB
	}
	return filepath.Clean(a) == filepath.Clean(b)
}

func gitCommitExistsInRepo(repoPath, commit string) bool {
	cmd := exec.Command("git", "-C", repoPath, "cat-file", "-e", strings.TrimSpace(commit)+"^{commit}")
	return cmd.Run() == nil
}

func TestPurgeDoneTodosDeletesOnlyCompletedItems(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	openItem, err := svc.AddTodo(ctx, projectPath, "Keep this task")
	if err != nil {
		t.Fatalf("add open todo: %v", err)
	}
	doneItem, err := svc.AddTodo(ctx, projectPath, "Remove this completed task")
	if err != nil {
		t.Fatalf("add done todo: %v", err)
	}
	if err := svc.ToggleTodoDone(ctx, projectPath, doneItem.ID, true); err != nil {
		t.Fatalf("mark done: %v", err)
	}

	count, err := svc.PurgeDoneTodos(ctx, projectPath)
	if err != nil {
		t.Fatalf("PurgeDoneTodos() error = %v", err)
	}
	if count != 1 {
		t.Fatalf("PurgeDoneTodos() count = %d, want 1", count)
	}

	detail, err := st.GetProjectDetail(ctx, projectPath, 0)
	if err != nil {
		t.Fatalf("get project detail: %v", err)
	}
	if len(detail.Todos) != 1 {
		t.Fatalf("remaining todo count = %d, want 1", len(detail.Todos))
	}
	if detail.Todos[0].ID != openItem.ID {
		t.Fatalf("remaining todo = %#v, want open item %#v", detail.Todos[0], openItem)
	}
}

func TestAddTodoRefreshesProjectStatusAsync(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	const refreshedBranch = "async-refresh-branch"
	refreshStarted := make(chan struct{}, 1)
	releaseRefresh := make(chan struct{})
	svc.gitRepoStatusReader = func(context.Context, string) (scanner.GitRepoStatus, error) {
		select {
		case refreshStarted <- struct{}{}:
		default:
		}
		<-releaseRefresh
		return scanner.GitRepoStatus{Branch: refreshedBranch}, nil
	}

	addDone := make(chan error, 1)
	go func() {
		_, err := svc.AddTodo(ctx, projectPath, "Save should stay responsive")
		addDone <- err
	}()

	select {
	case <-refreshStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for background refresh to reach git status")
	}

	select {
	case err := <-addDone:
		if err != nil {
			t.Fatalf("AddTodo() error = %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("AddTodo() blocked on project refresh")
	}

	close(releaseRefresh)

	deadline := time.Now().Add(2 * time.Second)
	for {
		summary, err := st.GetProjectSummary(ctx, projectPath, false)
		if err == nil && summary.RepoBranch == refreshedBranch {
			break
		}
		if time.Now().After(deadline) {
			if err != nil {
				t.Fatalf("timed out waiting for async refresh summary update: %v", err)
			}
			t.Fatalf("repo branch after async refresh = %q, want %q", summary.RepoBranch, refreshedBranch)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestCreateTodoWorktreeCreatesTrackedSiblingProject(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Build the first worktree launch flow")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/worktree-launch"
	suggestion.WorktreeSuffix = "feat-worktree-launch"
	suggestion.Kind = "feature"
	suggestion.Reason = "Implements the first worktree launch flow."
	suggestion.Confidence = 0.93
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}
	expectedPath := filepath.Join(root, "repo--feat-worktree-launch")
	if result.WorktreePath != expectedPath {
		t.Fatalf("worktree path = %q, want %q", result.WorktreePath, expectedPath)
	}
	if result.BranchName != "feat/worktree-launch" {
		t.Fatalf("branch = %q, want %q", result.BranchName, "feat/worktree-launch")
	}
	rootStatus, err := scanner.ReadGitRepoStatus(ctx, projectPath)
	if err != nil {
		t.Fatalf("read git repo status for root: %v", err)
	}
	if result.ParentBranch != strings.TrimSpace(rootStatus.Branch) {
		t.Fatalf("parent branch = %q, want %q", result.ParentBranch, strings.TrimSpace(rootStatus.Branch))
	}
	status, err := scanner.ReadGitRepoStatus(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("read git repo status for worktree: %v", err)
	}
	if status.Branch != "feat/worktree-launch" {
		t.Fatalf("worktree branch = %q, want %q", status.Branch, "feat/worktree-launch")
	}

	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for worktree error = %v", err)
	}
	if detail.Summary.Path != result.WorktreePath {
		t.Fatalf("tracked worktree path = %q, want %q", detail.Summary.Path, result.WorktreePath)
	}
	if strings.TrimSpace(detail.Summary.RepoBranch) != "feat/worktree-launch" {
		t.Fatalf("tracked worktree branch = %q, want %q", detail.Summary.RepoBranch, "feat/worktree-launch")
	}
	if strings.TrimSpace(detail.Summary.WorktreeParentBranch) != strings.TrimSpace(rootStatus.Branch) {
		t.Fatalf("tracked worktree parent branch = %q, want %q", detail.Summary.WorktreeParentBranch, strings.TrimSpace(rootStatus.Branch))
	}
	if strings.TrimSpace(detail.Summary.WorktreeInitialBranch) != "feat/worktree-launch" {
		t.Fatalf("tracked worktree initial branch = %q, want %q", detail.Summary.WorktreeInitialBranch, "feat/worktree-launch")
	}
	if detail.Summary.WorktreeOriginTodoID != item.ID {
		t.Fatalf("tracked worktree origin TODO = %d, want %d", detail.Summary.WorktreeOriginTodoID, item.ID)
	}
}

func TestCreateTodoWorktreeKeepsMergeTargetSeparateFromRootHomeBranch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)
	runGit(t, projectPath, "git", "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/master")
	runGit(t, projectPath, "git", "switch", "-c", "feature/prebuilt-quick-descriptions")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}
	item, err := svc.AddTodo(ctx, projectPath, "Build the auto-review child branch")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath:    projectPath,
		TodoID:         item.ID,
		BranchName:     "feature/auto-review",
		WorktreeSuffix: "auto-review",
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}
	if result.ParentBranch != "feature/prebuilt-quick-descriptions" {
		t.Fatalf("merge target = %q, want feature/prebuilt-quick-descriptions", result.ParentBranch)
	}
	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 0)
	if err != nil {
		t.Fatalf("load created worktree: %v", err)
	}
	if detail.Summary.WorktreeParentBranch != "feature/prebuilt-quick-descriptions" {
		t.Fatalf("stored merge target = %q, want feature/prebuilt-quick-descriptions", detail.Summary.WorktreeParentBranch)
	}
	policy, err := st.GetRepositoryRootPolicy(ctx, projectPath)
	if err != nil {
		t.Fatalf("load root policy: %v", err)
	}
	if policy.ExpectedBranch != "master" || policy.ExpectedBranchSource != repositoryExpectedBranchRemoteDefault {
		t.Fatalf("root policy = %#v, want master from origin/HEAD", policy)
	}
}

func TestCreateTodoWorktreeRepairsStaleRootSubmoduleMetadataBeforeRecordingParent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	submoduleOriginPath := filepath.Join(root, "asset-origin")
	rootSubmodulePath := initGitRepoWithSubmodule(t, projectPath, submoduleOriginPath, "Assets")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Create worktree after stale submodule metadata")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}

	submoduleGitDir := strings.TrimSpace(gitOutput(t, rootSubmodulePath, "git", "rev-parse", "--absolute-git-dir"))
	staleSubmodulePath := filepath.Join(root, "repo--removed-worktree", "Assets")
	staleCoreWorktree, err := filepath.Rel(submoduleGitDir, staleSubmodulePath)
	if err != nil {
		t.Fatalf("resolve stale core.worktree: %v", err)
	}
	runGit(t, rootSubmodulePath, "git", "config", "--local", "core.worktree", staleCoreWorktree)
	if _, err := scanner.ReadGitRepoStatus(ctx, projectPath); err == nil {
		t.Fatal("root git status unexpectedly succeeded with stale submodule metadata")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath:    projectPath,
		TodoID:         item.ID,
		BranchName:     "fix/stale-submodule-parent",
		WorktreeSuffix: "fix-stale-submodule-parent",
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}
	if result.ParentBranch != "master" {
		t.Fatalf("parent branch = %q, want master", result.ParentBranch)
	}
	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 0)
	if err != nil {
		t.Fatalf("load created worktree: %v", err)
	}
	if detail.Summary.WorktreeParentBranch != "master" {
		t.Fatalf("stored parent branch = %q, want master", detail.Summary.WorktreeParentBranch)
	}
	if _, err := scanner.ReadGitRepoStatus(ctx, projectPath); err != nil {
		t.Fatalf("read repaired root git status: %v", err)
	}
}

func TestCreateTodoWorktreeInheritsProjectCategory(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	category, err := st.CreateProjectCategory(ctx, "Client")
	if err != nil {
		t.Fatalf("CreateProjectCategory() error = %v", err)
	}
	cfg := config.Default()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath:       root,
		Name:             "repo",
		CategoryID:       category.ID,
		CategoryExplicit: true,
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Keep worktrees in the same category")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath:    projectPath,
		TodoID:         item.ID,
		BranchName:     "fix/worktree-category",
		WorktreeSuffix: "fix-worktree-category",
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}

	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for worktree error = %v", err)
	}
	if detail.Summary.CategoryID != category.ID || detail.Summary.CategoryName != "Client" {
		t.Fatalf("category = %q/%q, want %q/Client", detail.Summary.CategoryID, detail.Summary.CategoryName, category.ID)
	}
}

func TestCreateTodoWorktreeInheritsRunCommand(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}
	if err := svc.SetRunCommand(ctx, projectPath, "pnpm dev"); err != nil {
		t.Fatalf("set root run command: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Keep the runtime command in the worktree")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath:    projectPath,
		TodoID:         item.ID,
		BranchName:     "feat/inherit-run-command",
		WorktreeSuffix: "feat-inherit-run-command",
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}

	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for worktree error = %v", err)
	}
	if got := detail.Summary.RunCommand; got != "pnpm dev" {
		t.Fatalf("worktree run command = %q, want inherited pnpm dev", got)
	}
}

func TestCreateTodoWorktreeWaitsForRootCreationLock(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Wait for another worktree creation")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}

	unlock := svc.worktreeCreateLocks.Lock(filepath.Clean(projectPath))
	defer unlock()

	// Cancel once the verified owner reaches the lock wait. Live Git
	// inspection must not race a short wall-clock budget before that stage.
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var progress CreateTodoWorktreeProgress
	_, err = svc.CreateTodoWorktree(waitCtx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
		Progress: func(update CreateTodoWorktreeProgress) {
			progress = update
			if update.WaitingForRepositoryOperations {
				cancel()
			}
		},
	})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("CreateTodoWorktree() error = %v, want cancellation while waiting for create lock", err)
	}
	if !progress.WaitingForRepositoryOperations || progress.RootProjectPath != projectPath {
		t.Fatalf("progress = %#v, want repository wait for %s", progress, projectPath)
	}
	unlock()
	_, err = svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
		Progress:    func(update CreateTodoWorktreeProgress) { progress = update },
	})
	if err != nil {
		t.Fatal(err)
	}
	if progress.WaitingForRepositoryOperations {
		t.Fatal("worktree progress should clear the wait after acquiring repository locks")
	}
}

func TestCreateTodoWorktreeAppliesConfiguredPrepProfile(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	submoduleOriginPath := filepath.Join(root, "asset-origin")
	initGitRepoWithSubmodule(t, projectPath, submoduleOriginPath, "Assets")
	writeWorktreePrepConfig(t, projectPath, `
default_profile = "assets"

[profiles.assets]
submodules = [
  { path = "Assets", mode = "checkout" },
]
`)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Create a worktree with prepared assets")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/prepared-assets"
	suggestion.WorktreeSuffix = "feat-prepared-assets"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates a prepared worktree."
	suggestion.Confidence = 0.92
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}
	if result.PrepProfile != "assets" {
		t.Fatalf("PrepProfile = %q, want assets", result.PrepProfile)
	}
	if len(result.PreparedPaths) != 1 || result.PreparedPaths[0] != "Assets" {
		t.Fatalf("PreparedPaths = %#v, want [Assets]", result.PreparedPaths)
	}
	if got := strings.TrimSpace(gitOutput(t, filepath.Join(result.WorktreePath, "Assets"), "git", "rev-parse", "--show-toplevel")); !sameTestPath(t, got, filepath.Join(result.WorktreePath, "Assets")) {
		t.Fatalf("prepared submodule top-level = %q", got)
	}
}

func TestCreateTodoWorktreePreparesSubmodulesByDefault(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	submoduleOriginPath := filepath.Join(root, "asset-origin")
	initGitRepoWithSubmodule(t, projectPath, submoduleOriginPath, "Assets")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Create a worktree with default prepared assets")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/default-prepared-assets"
	suggestion.WorktreeSuffix = "feat-default-prepared-assets"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates a prepared worktree with the default submodule preparation."
	suggestion.Confidence = 0.92
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}
	if result.PrepProfile != worktreeprep.AutoSubmodulesProfile {
		t.Fatalf("PrepProfile = %q, want %s", result.PrepProfile, worktreeprep.AutoSubmodulesProfile)
	}
	if len(result.PreparedPaths) != 1 || result.PreparedPaths[0] != "Assets" {
		t.Fatalf("PreparedPaths = %#v, want [Assets]", result.PreparedPaths)
	}
	if got := strings.TrimSpace(gitOutput(t, filepath.Join(result.WorktreePath, "Assets"), "git", "rev-parse", "--show-toplevel")); !sameTestPath(t, got, filepath.Join(result.WorktreePath, "Assets")) {
		t.Fatalf("prepared submodule top-level = %q", got)
	}
}

func TestCreateTodoWorktreeAutoSuffixOnConflict(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	// Pre-create a directory that collides with the default worktree path.
	conflictingPath := filepath.Join(root, "repo--feat-worktree-launch")
	if err := os.MkdirAll(conflictingPath, 0o755); err != nil {
		t.Fatalf("create conflicting directory: %v", err)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Auto-suffix on conflict")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/worktree-launch"
	suggestion.WorktreeSuffix = "feat-worktree-launch"
	suggestion.Kind = "feature"
	suggestion.Reason = "Auto-suffix test."
	suggestion.Confidence = 0.93
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}
	expectedPath := filepath.Join(root, "repo--feat-worktree-launch-2")
	if result.WorktreePath != expectedPath {
		t.Fatalf("worktree path = %q, want %q", result.WorktreePath, expectedPath)
	}
	if result.WorktreeSuffix != "feat-worktree-launch-2" {
		t.Fatalf("worktree suffix = %q, want %q", result.WorktreeSuffix, "feat-worktree-launch-2")
	}
	if result.BranchName != "feat/worktree-launch-2" {
		t.Fatalf("branch = %q, want %q", result.BranchName, "feat/worktree-launch-2")
	}
}

func TestCreateTodoWorktreeFallsBackToGeneratedNamesWhileSuggestionQueued(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Async todo launch")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}
	expectedPath := filepath.Join(root, "repo--todo-async-todo-launch")
	if result.WorktreePath != expectedPath {
		t.Fatalf("worktree path = %q, want %q", result.WorktreePath, expectedPath)
	}
	if result.WorktreeSuffix != "todo-async-todo-launch" {
		t.Fatalf("worktree suffix = %q, want %q", result.WorktreeSuffix, "todo-async-todo-launch")
	}
	if result.BranchName != "todo/async-todo-launch" {
		t.Fatalf("branch = %q, want %q", result.BranchName, "todo/async-todo-launch")
	}
}

func TestRemoveWorktreeRemovesTrackedLinkedWorktree(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Create a removable linked worktree")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/remove-worktree"
	suggestion.WorktreeSuffix = "feat-remove-worktree"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates a linked worktree for removal coverage."
	suggestion.Confidence = 0.92
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}

	if err := svc.RemoveWorktree(ctx, result.WorktreePath, false); err != nil {
		t.Fatalf("RemoveWorktree() error = %v", err)
	}
	if _, err := os.Stat(result.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("worktree path still exists after removal: stat err = %v", err)
	}
	worktrees, err := scanner.ListGitWorktrees(ctx, projectPath)
	if err != nil {
		t.Fatalf("ListGitWorktrees() error = %v", err)
	}
	for _, worktree := range worktrees {
		if filepath.Clean(strings.TrimSpace(worktree.Path)) == filepath.Clean(result.WorktreePath) {
			t.Fatalf("removed worktree %q still present in git worktree list", result.WorktreePath)
		}
	}
	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() after removal error = %v", err)
	}
	if !detail.Summary.Forgotten {
		t.Fatalf("removed worktree should be marked forgotten: %#v", detail.Summary)
	}
	if detail.Summary.PresentOnDisk {
		t.Fatalf("removed worktree should be marked missing on disk immediately: %#v", detail.Summary)
	}
}

func TestArchiveWorktreeFailsWhenGitRegistrationCannotBeVerifiedGone(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(
		t,
		ctx,
		svc,
		st,
		projectPath,
		"Create a worktree whose removal cannot be verified",
		"feat/unverifiable-removal",
		"feat-unverifiable-removal",
	)
	originalWorktreeListReader := svc.gitWorktreeListReader
	listCalls := 0
	svc.gitWorktreeListReader = func(ctx context.Context, path string) ([]scanner.GitWorktree, error) {
		listCalls++
		worktrees, err := originalWorktreeListReader(ctx, path)
		if err != nil || listCalls == 1 {
			return worktrees, err
		}
		return append(worktrees, scanner.GitWorktree{
			Path:   result.WorktreePath,
			Branch: result.BranchName,
		}), nil
	}

	err = svc.ArchiveWorktree(ctx, result.WorktreePath, false)
	if err == nil || !strings.Contains(err.Error(), "still registers") {
		t.Fatalf("RemoveWorktree() error = %v, want failed Git-registration postcondition", err)
	}
	detail, detailErr := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if detailErr != nil {
		t.Fatalf("GetProjectDetail() after failed verification error = %v", detailErr)
	}
	if detail.Summary.Forgotten {
		t.Fatalf("unverified removal was recorded as successful: %#v", detail.Summary)
	}
}

func TestArchiveWorktreeFailsWhenUnverifiedFilesReappearAtRemovedPath(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(
		t,
		ctx,
		svc,
		st,
		projectPath,
		"Create a worktree whose path is repopulated during removal",
		"feat/repopulated-removal",
		"feat-repopulated-removal",
	)
	originalWorktreeListReader := svc.gitWorktreeListReader
	listCalls := 0
	importantPath := filepath.Join(result.WorktreePath, "important.txt")
	svc.gitWorktreeListReader = func(ctx context.Context, path string) ([]scanner.GitWorktree, error) {
		listCalls++
		worktrees, err := originalWorktreeListReader(ctx, path)
		if err == nil && listCalls == 2 {
			if mkdirErr := os.MkdirAll(result.WorktreePath, 0o755); mkdirErr != nil {
				return nil, mkdirErr
			}
			if writeErr := os.WriteFile(importantPath, []byte("keep me"), 0o644); writeErr != nil {
				return nil, writeErr
			}
		}
		return worktrees, err
	}

	err = svc.ArchiveWorktree(ctx, result.WorktreePath, false)
	if err == nil || !strings.Contains(err.Error(), "could not verify the remaining folder") {
		t.Fatalf("RemoveWorktree() error = %v, want failed filesystem postcondition", err)
	}
	if content, readErr := os.ReadFile(importantPath); readErr != nil || string(content) != "keep me" {
		t.Fatalf("unverified file = %q, %v; want untouched", content, readErr)
	}
	detail, detailErr := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if detailErr != nil {
		t.Fatalf("GetProjectDetail() after failed verification error = %v", detailErr)
	}
	if !detail.Summary.Forgotten || !detail.Summary.PresentOnDisk {
		t.Fatalf("filesystem verification failure must remain visible as orphaned residue: %#v", detail.Summary)
	}
}

func TestRemoveWorktreeRemovesMissingTrackedLinkedWorktree(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	svc := New(cfg, st, events.NewBus(), nil)
	initGitRepo(t, projectPath)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Create a removable linked worktree that has already disappeared on disk")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/remove-missing-worktree"
	suggestion.WorktreeSuffix = "feat-remove-missing-worktree"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates a linked worktree that will be removed after its checkout disappears."
	suggestion.Confidence = 0.92
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}

	if err := os.RemoveAll(result.WorktreePath); err != nil {
		t.Fatalf("remove worktree path: %v", err)
	}
	if _, err := os.Stat(result.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("worktree path should be gone before removal: stat err = %v", err)
	}

	if err := svc.RemoveWorktree(ctx, result.WorktreePath, false); err != nil {
		t.Fatalf("RemoveWorktree() with missing checkout error = %v", err)
	}

	worktrees, err := scanner.ListGitWorktrees(ctx, projectPath)
	if err != nil {
		t.Fatalf("ListGitWorktrees() error = %v", err)
	}
	for _, worktree := range worktrees {
		if filepath.Clean(strings.TrimSpace(worktree.Path)) == filepath.Clean(result.WorktreePath) {
			t.Fatalf("removed missing worktree %q still present in git worktree list", result.WorktreePath)
		}
	}
	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() after removal error = %v", err)
	}
	if !detail.Summary.Forgotten {
		t.Fatalf("removed missing worktree should be marked forgotten: %#v", detail.Summary)
	}
	if detail.Summary.PresentOnDisk {
		t.Fatalf("removed missing worktree should stay marked missing on disk: %#v", detail.Summary)
	}
}

func TestArchiveWorktreePrunesMissingCheckoutWithoutDeletingNestedRepository(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.IncludePaths = []string{root}
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(
		t,
		ctx,
		svc,
		st,
		projectPath,
		"Remove a checkout whose old path now contains a nested repository",
		"feat/prunable-checkout",
		"feat-prunable-checkout",
	)
	if err := os.Remove(filepath.Join(result.WorktreePath, ".git")); err != nil {
		t.Fatalf("remove linked checkout git file: %v", err)
	}
	nestedRepositoryPath := filepath.Join(result.WorktreePath, "Apps", "Assets")
	initGitRepo(t, nestedRepositoryPath)

	worktrees, err := scanner.ListGitWorktrees(ctx, projectPath)
	if err != nil {
		t.Fatalf("ListGitWorktrees() before removal error = %v", err)
	}
	prunable := false
	for _, worktree := range worktrees {
		if samePath(worktree.Path, result.WorktreePath) && strings.TrimSpace(worktree.PrunableReason) != "" {
			prunable = true
			break
		}
	}
	if !prunable {
		t.Fatalf("worktrees before removal = %#v, want prunable entry for %s", worktrees, result.WorktreePath)
	}
	if err := svc.RefreshProjectStatus(ctx, result.WorktreePath); err != nil {
		t.Fatalf("RefreshProjectStatus() with prunable occupied checkout error = %v", err)
	}
	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() after prunable refresh error = %v", err)
	}
	if !detail.Summary.Forgotten || !detail.Summary.PresentOnDisk {
		t.Fatalf("refreshed prunable occupied checkout state = %#v, want visible residue", detail.Summary)
	}
	if _, err := svc.ScanOnce(ctx); err != nil {
		t.Fatalf("ScanOnce() with prunable occupied checkout error = %v", err)
	}
	detail, err = st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() after prunable scan error = %v", err)
	}
	if !detail.Summary.Forgotten || !detail.Summary.PresentOnDisk {
		t.Fatalf("prunable occupied checkout state = %#v, want visible residue", detail.Summary)
	}

	if err := svc.ArchiveWorktree(ctx, result.WorktreePath, false); err == nil || !strings.Contains(err.Error(), "removal incomplete") {
		t.Fatalf("RemoveWorktree() for occupied prunable checkout must report incomplete: %v", err)
	}
	if !projectIsGitRepo(nestedRepositoryPath) {
		t.Fatalf("nested repository was removed with stale outer checkout: %s", nestedRepositoryPath)
	}
	if !projectPathExists(result.WorktreePath) {
		t.Fatalf("occupied former checkout path was removed: %s", result.WorktreePath)
	}

	worktrees, err = scanner.ListGitWorktrees(ctx, projectPath)
	if err != nil {
		t.Fatalf("ListGitWorktrees() after removal error = %v", err)
	}
	for _, worktree := range worktrees {
		if samePath(worktree.Path, result.WorktreePath) {
			t.Fatalf("pruned worktree %q still present in git worktree list: %#v", result.WorktreePath, worktrees)
		}
	}
	detail, err = st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() after removal error = %v", err)
	}
	if !detail.Summary.Forgotten || !detail.Summary.PresentOnDisk {
		t.Fatalf("removed outer checkout state = %#v, want visible retained residue", detail.Summary)
	}

	if _, err := svc.ScanOnce(ctx); err != nil {
		t.Fatalf("ScanOnce() after removal error = %v", err)
	}
	detail, err = st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() after rescan error = %v", err)
	}
	if !detail.Summary.Forgotten || !detail.Summary.PresentOnDisk ||
		detail.Summary.WorktreeKind != model.WorktreeKindLinked ||
		!samePath(detail.Summary.WorktreeRootPath, projectPath) {
		t.Fatalf("rescanned outer checkout state = %#v, want visible retained linked-worktree history", detail.Summary)
	}
	visible, err := st.ListProjects(ctx, false)
	if err != nil {
		t.Fatalf("ListProjects() after rescan error = %v", err)
	}
	for _, project := range visible {
		if samePath(project.Path, result.WorktreePath) {
			t.Fatalf("missing outer checkout was revived after rescan: %#v", project)
		}
	}
}

func TestArchiveWorktreeFinishesIgnoredDSStoreResidue(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)
	if err := os.WriteFile(filepath.Join(projectPath, ".gitignore"), []byte(".DS_Store\n"), 0o644); err != nil {
		t.Fatalf("write .gitignore: %v", err)
	}
	runGit(t, projectPath, "git", "add", ".gitignore")
	runGit(t, projectPath, "git", "commit", "-m", "ignore Finder metadata")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}
	result := createSuggestedTodoWorktreeForTest(
		t,
		ctx,
		svc,
		st,
		projectPath,
		"Remove a worktree while Finder metadata exists",
		"feat/finder-metadata-removal",
		"feat-finder-metadata-removal",
	)
	if err := os.WriteFile(filepath.Join(result.WorktreePath, ".DS_Store"), []byte("finder metadata"), 0o644); err != nil {
		t.Fatalf("write worktree .DS_Store: %v", err)
	}
	status, err := scanner.ReadGitRepoStatus(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("ReadGitRepoStatus() error = %v", err)
	}
	if status.Dirty {
		t.Fatalf("ignored .DS_Store unexpectedly made worktree dirty: %#v", status)
	}

	if err := svc.ArchiveWorktree(ctx, result.WorktreePath, false); err != nil {
		t.Fatalf("RemoveWorktree() error = %v", err)
	}
	recovery, err := svc.ReviewWorktreeRecovery(ctx, result.WorktreePath)
	if err != nil || recovery == nil || !recovery.Verified {
		t.Fatalf("recovery lost across a parent path alias: %#v %v", recovery, err)
	}
	if err := svc.ArchiveWorktree(ctx, result.WorktreePath, false); err != nil {
		t.Fatalf("retry through path alias: %v", err)
	}
	if _, err := os.Lstat(result.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("worktree path still exists after safe residual cleanup: %v", err)
	}
	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 1)
	if err != nil {
		t.Fatalf("GetProjectDetail() after removal error = %v", err)
	}
	if detail.Summary.PresentOnDisk || !detail.Summary.Forgotten {
		t.Fatalf("removed worktree state = %#v, want missing and forgotten", detail.Summary)
	}
}

func TestFinishSafeWorktreeRemovalAfterGitErrorRequiresUnregisteredDSStoreOnlyResidue(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	removeErr := errors.New("git worktree remove failed")

	t.Run("clears safe residue", func(t *testing.T) {
		root := t.TempDir()
		rootPath := filepath.Join(root, "repo")
		residualPath := filepath.Join(root, "repo--finder-race")
		if err := os.MkdirAll(residualPath, 0o755); err != nil {
			t.Fatalf("mkdir residual path: %v", err)
		}
		if err := os.WriteFile(filepath.Join(residualPath, ".DS_Store"), []byte("finder metadata"), 0o644); err != nil {
			t.Fatalf("write residual .DS_Store: %v", err)
		}

		svc := &Service{
			gitWorktreeListReader: func(context.Context, string) ([]scanner.GitWorktree, error) {
				return []scanner.GitWorktree{{Path: rootPath}}, nil
			},
		}
		if err := svc.finishSafeWorktreeRemovalAfterGitError(ctx, rootPath, model.WorktreeKindLinked, residualPath, "", removeErr); err != nil {
			t.Fatalf("finishSafeWorktreeRemovalAfterGitError() error = %v", err)
		}
		if _, err := os.Lstat(residualPath); !os.IsNotExist(err) {
			t.Fatalf("safe residual path still exists: %v", err)
		}
	})

	t.Run("keeps registered worktree", func(t *testing.T) {
		root := t.TempDir()
		rootPath := filepath.Join(root, "repo")
		worktreePath := filepath.Join(root, "repo--still-registered")
		if err := os.MkdirAll(worktreePath, 0o755); err != nil {
			t.Fatalf("mkdir worktree path: %v", err)
		}
		dsStorePath := filepath.Join(worktreePath, ".DS_Store")
		if err := os.WriteFile(dsStorePath, []byte("finder metadata"), 0o644); err != nil {
			t.Fatalf("write worktree .DS_Store: %v", err)
		}

		svc := &Service{
			gitWorktreeListReader: func(context.Context, string) ([]scanner.GitWorktree, error) {
				return []scanner.GitWorktree{{Path: rootPath}, {Path: worktreePath}}, nil
			},
		}
		err := svc.finishSafeWorktreeRemovalAfterGitError(ctx, rootPath, model.WorktreeKindLinked, worktreePath, "", removeErr)
		if !errors.Is(err, removeErr) {
			t.Fatalf("finishSafeWorktreeRemovalAfterGitError() error = %v, want original removal error", err)
		}
		if content, err := os.ReadFile(dsStorePath); err != nil || string(content) != "finder metadata" {
			t.Fatalf("registered worktree .DS_Store = %q, %v; want untouched", content, err)
		}
	})

	t.Run("keeps residue containing project files", func(t *testing.T) {
		root := t.TempDir()
		rootPath := filepath.Join(root, "repo")
		residualPath := filepath.Join(root, "repo--project-files")
		if err := os.MkdirAll(residualPath, 0o755); err != nil {
			t.Fatalf("mkdir residual path: %v", err)
		}
		importantPath := filepath.Join(residualPath, "important.txt")
		if err := os.WriteFile(importantPath, []byte("keep me"), 0o644); err != nil {
			t.Fatalf("write important file: %v", err)
		}

		svc := &Service{
			gitWorktreeListReader: func(context.Context, string) ([]scanner.GitWorktree, error) {
				return []scanner.GitWorktree{{Path: rootPath}}, nil
			},
		}
		err := svc.finishSafeWorktreeRemovalAfterGitError(ctx, rootPath, model.WorktreeKindLinked, residualPath, "", removeErr)
		if !errors.Is(err, removeErr) || !strings.Contains(err.Error(), "left it untouched") {
			t.Fatalf("finishSafeWorktreeRemovalAfterGitError() error = %v, want guarded original error", err)
		}
		if content, err := os.ReadFile(importantPath); err != nil || string(content) != "keep me" {
			t.Fatalf("important file = %q, %v; want untouched", content, err)
		}
	})
}

func TestCleanupResidualWorktreeDirectoriesDeletesOnlyDSStoreOnlyFolders(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)
	safePath := filepath.Join(root, "repo--safe-residue")
	keptPath := filepath.Join(root, "repo--contains-project-files")
	for _, path := range []string{safePath, keptPath} {
		if err := os.MkdirAll(path, 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
		if err := os.WriteFile(filepath.Join(path, ".DS_Store"), []byte("finder metadata"), 0o644); err != nil {
			t.Fatalf("write %s/.DS_Store: %v", path, err)
		}
	}
	keptFile := filepath.Join(keptPath, "important.txt")
	if err := os.WriteFile(keptFile, []byte("keep me"), 0o644); err != nil {
		t.Fatalf("write kept project file: %v", err)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}
	for _, path := range []string{safePath, keptPath} {
		if err := st.UpsertProjectState(ctx, model.ProjectState{
			Path:             path,
			Name:             filepath.Base(path),
			Status:           model.StatusIdle,
			PresentOnDisk:    true,
			Forgotten:        true,
			InScope:          true,
			WorktreeRootPath: projectPath,
			WorktreeKind:     model.WorktreeKindLinked,
			UpdatedAt:        time.Now(),
		}); err != nil {
			t.Fatalf("seed orphaned worktree %s: %v", path, err)
		}
	}

	directories, err := svc.ListOrphanedWorktreeDirectories(ctx)
	if err != nil {
		t.Fatalf("ListOrphanedWorktreeDirectories() error = %v", err)
	}
	if directory := directories[safePath]; !directory.DSStoreOnly || directory.InspectionError != "" {
		t.Fatalf("safe residual directory = %#v, want .DS_Store-only", directory)
	}
	if directory := directories[keptPath]; directory.DSStoreOnly || directory.InspectionError != "" {
		t.Fatalf("non-empty orphaned directory = %#v, want not cleanup-safe", directory)
	}

	result, err := svc.CleanupResidualWorktreeDirectories(ctx, projectPath)
	if err != nil {
		t.Fatalf("CleanupResidualWorktreeDirectories() error = %v", err)
	}
	if len(result.RemovedPaths) != 1 || result.RemovedPaths[0] != safePath {
		t.Fatalf("RemovedPaths = %#v, want [%q]", result.RemovedPaths, safePath)
	}
	if len(result.KeptPaths) != 1 || result.KeptPaths[0] != keptPath {
		t.Fatalf("KeptPaths = %#v, want [%q]", result.KeptPaths, keptPath)
	}
	if _, err := os.Stat(safePath); !os.IsNotExist(err) {
		t.Fatalf("safe residual path still exists: %v", err)
	}
	if content, err := os.ReadFile(keptFile); err != nil || string(content) != "keep me" {
		t.Fatalf("kept project file = %q, %v", content, err)
	}
	safeDetail, err := st.GetProjectDetail(ctx, safePath, 1)
	if err != nil {
		t.Fatalf("GetProjectDetail(safe residual) error = %v", err)
	}
	if safeDetail.Summary.PresentOnDisk || !safeDetail.Summary.Forgotten {
		t.Fatalf("safe residual state = %#v, want missing and forgotten", safeDetail.Summary)
	}
	keptDetail, err := st.GetProjectDetail(ctx, keptPath, 1)
	if err != nil {
		t.Fatalf("GetProjectDetail(kept orphan) error = %v", err)
	}
	if !keptDetail.Summary.PresentOnDisk || !keptDetail.Summary.Forgotten {
		t.Fatalf("kept orphan state = %#v, want present and forgotten", keptDetail.Summary)
	}
}

func TestArchiveWorktreeRefusesUnregisteredFolderContainingProjectFiles(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)
	orphanPath := filepath.Join(root, "repo--orphaned")
	if err := os.MkdirAll(orphanPath, 0o755); err != nil {
		t.Fatalf("mkdir orphaned path: %v", err)
	}
	importantPath := filepath.Join(orphanPath, "important.txt")
	if err := os.WriteFile(importantPath, []byte("do not delete"), 0o644); err != nil {
		t.Fatalf("write important file: %v", err)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:             orphanPath,
		Name:             filepath.Base(orphanPath),
		Status:           model.StatusIdle,
		PresentOnDisk:    true,
		Forgotten:        true,
		InScope:          true,
		WorktreeRootPath: projectPath,
		WorktreeKind:     model.WorktreeKindLinked,
		UpdatedAt:        time.Now(),
	}); err != nil {
		t.Fatalf("seed orphaned worktree: %v", err)
	}

	svc := New(config.Default(), st, events.NewBus(), nil)
	err = svc.ArchiveWorktree(ctx, orphanPath, true)
	if err == nil || !strings.Contains(err.Error(), "left the folder untouched") {
		t.Fatalf("RemoveWorktree() error = %v, want guarded refusal", err)
	}
	if content, err := os.ReadFile(importantPath); err != nil || string(content) != "do not delete" {
		t.Fatalf("important file = %q, %v", content, err)
	}
}

func TestDirectoryContainsOnlyRegularDSStoreRejectsSymlink(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	residualPath := filepath.Join(root, "repo--symlink-residue")
	if err := os.MkdirAll(residualPath, 0o755); err != nil {
		t.Fatalf("mkdir residual path: %v", err)
	}
	targetPath := filepath.Join(root, "outside-metadata")
	if err := os.WriteFile(targetPath, []byte("outside"), 0o644); err != nil {
		t.Fatalf("write symlink target: %v", err)
	}
	if err := os.Symlink(targetPath, filepath.Join(residualPath, ".DS_Store")); err != nil {
		t.Fatalf("create .DS_Store symlink: %v", err)
	}

	onlyDSStore, err := directoryContainsOnlyRegularDSStore(residualPath)
	if err != nil {
		t.Fatalf("directoryContainsOnlyRegularDSStore() error = %v", err)
	}
	if onlyDSStore {
		t.Fatal("directoryContainsOnlyRegularDSStore() accepted a symlink")
	}
	if err := removeDSStoreOnlyDirectory(residualPath); err == nil {
		t.Fatal("removeDSStoreOnlyDirectory() accepted a symlink")
	}
	if content, err := os.ReadFile(targetPath); err != nil || string(content) != "outside" {
		t.Fatalf("symlink target = %q, %v; want untouched", content, err)
	}
}

func TestRemoveWorktreeRetriesWithForceForInitializedSubmodules(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	submoduleOriginPath := filepath.Join(root, "assets-origin")
	initGitRepoWithSubmodule(t, projectPath, submoduleOriginPath, "assets_src")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Create a removable linked worktree with initialized submodules")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/remove-worktree-submodule"
	suggestion.WorktreeSuffix = "feat-remove-worktree-submodule"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates a linked worktree with initialized submodules for removal coverage."
	suggestion.Confidence = 0.92
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}

	// CreateTodoWorktree already initializes this linked submodule. Running
	// submodule update again can rewrite its shared core.worktree setting.

	if err := gitWorktreeRemove(ctx, projectPath, result.WorktreePath, false); err == nil {
		t.Fatalf("plain gitWorktreeRemove() unexpectedly succeeded for initialized submodule worktree")
	} else if !isGitWorktreeSubmoduleRemoveError(err) {
		t.Fatalf("gitWorktreeRemove() error = %v, want submodule removal error", err)
	}

	if err := svc.RemoveWorktree(ctx, result.WorktreePath, false); err != nil {
		t.Fatalf("RemoveWorktree() error = %v", err)
	}
	if _, err := os.Stat(result.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("worktree path still exists after removal: stat err = %v", err)
	}
}

func TestRemoveWorktreeWaitsForScanAndStaysForgotten(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.IncludePaths = []string{root}
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Create a removable linked worktree")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/remove-during-scan"
	suggestion.WorktreeSuffix = "feat-remove-during-scan"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates a linked worktree for concurrent removal coverage."
	suggestion.Confidence = 0.92
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}

	originalFingerprintReader := svc.gitFingerprintReader
	if originalFingerprintReader == nil {
		t.Fatalf("gitFingerprintReader = nil")
	}

	scanBlocked := make(chan struct{})
	releaseScan := make(chan struct{})
	var blockOnce sync.Once
	svc.gitFingerprintReader = func(ctx context.Context, path string) (scanner.GitFingerprint, error) {
		if filepath.Clean(path) == filepath.Clean(result.WorktreePath) {
			blockOnce.Do(func() {
				close(scanBlocked)
				<-releaseScan
			})
		}
		return originalFingerprintReader(ctx, path)
	}

	scanDone := make(chan error, 1)
	go func() {
		_, err := svc.ScanOnce(ctx)
		scanDone <- err
	}()

	select {
	case <-scanBlocked:
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for scan to block on worktree fingerprint read")
	}

	removeDone := make(chan error, 1)
	go func() {
		removeDone <- svc.RemoveWorktree(ctx, result.WorktreePath, false)
	}()

	close(releaseScan)

	if err := <-scanDone; err != nil {
		t.Fatalf("ScanOnce() error = %v", err)
	}
	if err := <-removeDone; err != nil {
		t.Fatalf("RemoveWorktree() error = %v", err)
	}

	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() after concurrent removal error = %v", err)
	}
	if !detail.Summary.Forgotten {
		t.Fatalf("removed worktree should stay forgotten after a concurrent scan: %#v", detail.Summary)
	}
	if detail.Summary.PresentOnDisk {
		t.Fatalf("removed worktree should stay marked missing after a concurrent scan: %#v", detail.Summary)
	}
	if _, err := os.Stat(result.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("worktree path still exists after concurrent removal: stat err = %v", err)
	}
}

func TestRemoveWorktreeWinsOverStaleProjectStatusRefresh(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.IncludePaths = []string{root}
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(
		t,
		ctx,
		svc,
		st,
		projectPath,
		"Create a worktree removed during a targeted status refresh",
		"feat/remove-during-refresh",
		"feat-remove-during-refresh",
	)

	originalWorktreeListReader := svc.gitWorktreeListReader
	refreshSnapshotRead := make(chan struct{})
	releaseStaleRefresh := make(chan struct{})
	listCalls := 0
	var listCallsMu sync.Mutex
	svc.gitWorktreeListReader = func(ctx context.Context, path string) ([]scanner.GitWorktree, error) {
		worktrees, err := originalWorktreeListReader(ctx, path)
		listCallsMu.Lock()
		listCalls++
		blockThisRead := listCalls == 1
		listCallsMu.Unlock()
		if blockThisRead {
			close(refreshSnapshotRead)
			select {
			case <-releaseStaleRefresh:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return worktrees, err
	}

	refreshDone := make(chan error, 1)
	go func() {
		refreshDone <- svc.RefreshProjectStatus(ctx, result.WorktreePath)
	}()

	select {
	case <-refreshSnapshotRead:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for the targeted refresh to capture live worktree state")
	}
	if err := svc.RemoveWorktree(ctx, result.WorktreePath, false); err != nil {
		t.Fatalf("RemoveWorktree() error = %v", err)
	}
	close(releaseStaleRefresh)
	if err := <-refreshDone; err != nil {
		t.Fatalf("RefreshProjectStatus() error = %v", err)
	}

	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() after stale refresh error = %v", err)
	}
	if !detail.Summary.Forgotten || detail.Summary.PresentOnDisk {
		t.Fatalf("stale targeted refresh resurrected removed worktree: %#v", detail.Summary)
	}
	if _, err := os.Lstat(result.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("worktree path exists after removal and refresh: %v", err)
	}
	visible, err := st.ListProjects(ctx, false)
	if err != nil {
		t.Fatalf("ListProjects() after stale refresh error = %v", err)
	}
	for _, project := range visible {
		if samePath(project.Path, result.WorktreePath) {
			t.Fatalf("removed worktree resurfaced in visible projects: %#v", project)
		}
	}
}

func TestRemoveWorktreeHonorsContextWhileWaitingForGitLock(t *testing.T) {
	t.Parallel()

	f := newRemovalFixture(t, nil)
	unlock, err := f.svc.lockGitWrite(t.Context(), f.root)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()

	err = f.svc.RemoveWorktree(ctx, f.path, false)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("RemoveWorktree() error = %v, want context deadline exceeded", err)
	}
	if _, err := os.Stat(f.path); err != nil {
		t.Fatalf("waiting for repository lock changed the worktree: %v", err)
	}
}

func TestUpdateWorktreeFromParentMergesIntoLinkedWorktreeAndPreservesMergeBackFirstParent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(t, ctx, svc, st, projectPath, "Keep a growing linked worktree current", "feat/update-from-parent", "feat-update-from-parent")
	if err := os.WriteFile(filepath.Join(result.WorktreePath, "FEATURE.txt"), []byte("feature work\n"), 0o644); err != nil {
		t.Fatalf("write worktree feature: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "FEATURE.txt")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "add worktree feature")
	worktreeHeadBefore := strings.TrimSpace(gitOutput(t, result.WorktreePath, "git", "rev-parse", "HEAD"))

	if err := os.WriteFile(filepath.Join(projectPath, "ROOT.txt"), []byte("parent work\n"), 0o644); err != nil {
		t.Fatalf("write root change: %v", err)
	}
	runGit(t, projectPath, "git", "add", "ROOT.txt")
	runGit(t, projectPath, "git", "commit", "-m", "advance parent branch")
	rootHeadBefore := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "HEAD"))

	updated, err := svc.UpdateWorktreeFromParent(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("UpdateWorktreeFromParent() error = %v", err)
	}
	if updated.AlreadyCurrent {
		t.Fatalf("UpdateWorktreeFromParent() unexpectedly reported already current: %#v", updated)
	}
	if updated.WorktreeBranch != result.BranchName || updated.ParentBranch != result.ParentBranch || updated.ParentCommit != rootHeadBefore {
		t.Fatalf("UpdateWorktreeFromParent() result = %#v", updated)
	}
	if rootHeadAfterUpdate := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "HEAD")); rootHeadAfterUpdate != rootHeadBefore {
		t.Fatalf("worktree update changed root HEAD from %s to %s", rootHeadBefore, rootHeadAfterUpdate)
	}
	worktreeHeadAfterUpdate := strings.TrimSpace(gitOutput(t, result.WorktreePath, "git", "rev-parse", "HEAD"))
	updateParents := strings.Fields(gitOutput(t, result.WorktreePath, "git", "rev-list", "--parents", "-n1", "HEAD"))
	if len(updateParents) != 3 || updateParents[1] != worktreeHeadBefore || updateParents[2] != rootHeadBefore {
		t.Fatalf("worktree update parents = %q, want first=%s second=%s", updateParents, worktreeHeadBefore, rootHeadBefore)
	}
	for _, name := range []string{"FEATURE.txt", "ROOT.txt"} {
		if _, err := os.Stat(filepath.Join(result.WorktreePath, name)); err != nil {
			t.Fatalf("updated worktree missing %s: %v", name, err)
		}
	}
	worktreeStatus, err := scanner.ReadGitRepoStatus(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("read updated worktree status: %v", err)
	}
	if worktreeStatus.Dirty {
		t.Fatalf("updated worktree should be clean, got %#v", worktreeStatus)
	}

	if _, err := svc.MergeWorktreeBack(ctx, result.WorktreePath); err != nil {
		t.Fatalf("MergeWorktreeBack() after parent update error = %v", err)
	}
	rootHeadAfterMerge := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "HEAD"))
	if rootHeadAfterMerge == worktreeHeadAfterUpdate {
		t.Fatalf("merge-back fast-forwarded to the worktree-side merge commit %s", rootHeadAfterMerge)
	}
	mergeBackParents := strings.Fields(gitOutput(t, projectPath, "git", "rev-list", "--parents", "-n1", "HEAD"))
	if len(mergeBackParents) != 3 || mergeBackParents[1] != rootHeadBefore || mergeBackParents[2] != worktreeHeadAfterUpdate {
		t.Fatalf("merge-back parents = %q, want first=%s second=%s", mergeBackParents, rootHeadBefore, worktreeHeadAfterUpdate)
	}
}

func TestUpdateWorktreeFromParentPreservesNestedSubmoduleRootMetadata(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	submoduleOriginPath := filepath.Join(root, "assets-origin")
	initGitRepoWithSubmodule(t, projectPath, submoduleOriginPath, "Assets")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{ParentPath: root, Name: "repo"}); err != nil {
		t.Fatalf("track root project: %v", err)
	}
	result := createSuggestedTodoWorktreeForTest(t, ctx, svc, st, projectPath, "Keep nested assets current", "feat/nested-assets", "feat-nested-assets")
	rootSubmodulePath := filepath.Join(projectPath, "Assets")
	worktreeSubmodulePath := filepath.Join(result.WorktreePath, "Assets")
	rootCoreWorktree := strings.TrimSpace(gitOutput(t, rootSubmodulePath, "git", "config", "--local", "--get", "core.worktree"))
	if gitDir := strings.TrimSpace(gitOutput(t, worktreeSubmodulePath, "git", "rev-parse", "--absolute-git-dir")); !strings.Contains(filepath.ToSlash(gitDir), "/.git/modules/Assets/worktrees/") {
		t.Fatalf("worktree submodule git dir = %q, want nested linked worktree", gitDir)
	}

	if err := os.WriteFile(filepath.Join(projectPath, "ROOT.txt"), []byte("parent work\n"), 0o644); err != nil {
		t.Fatalf("write root change: %v", err)
	}
	runGit(t, projectPath, "git", "add", "ROOT.txt")
	runGit(t, projectPath, "git", "commit", "-m", "advance parent branch")

	if _, err := svc.UpdateWorktreeFromParent(ctx, result.WorktreePath); err != nil {
		t.Fatalf("UpdateWorktreeFromParent() error = %v", err)
	}
	if got := strings.TrimSpace(gitOutput(t, rootSubmodulePath, "git", "config", "--local", "--get", "core.worktree")); got != rootCoreWorktree {
		t.Fatalf("root submodule core.worktree = %q, want unchanged %q", got, rootCoreWorktree)
	}
	for _, repoPath := range []string{projectPath, result.WorktreePath} {
		status, err := scanner.ReadGitRepoStatus(ctx, repoPath)
		if err != nil {
			t.Fatalf("read repo status for %s after update: %v", repoPath, err)
		}
		if status.Dirty {
			t.Fatalf("repo %s should be clean after update, got %#v", repoPath, status)
		}
	}
}

func TestUpdateWorktreeFromParentReportsAlreadyCurrent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{ParentPath: root, Name: "repo"}); err != nil {
		t.Fatalf("track root project: %v", err)
	}
	result := createSuggestedTodoWorktreeForTest(t, ctx, svc, st, projectPath, "Check an already-current worktree", "feat/already-current", "feat-already-current")
	headBefore := strings.TrimSpace(gitOutput(t, result.WorktreePath, "git", "rev-parse", "HEAD"))

	updated, err := svc.UpdateWorktreeFromParent(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("UpdateWorktreeFromParent() error = %v", err)
	}
	if !updated.AlreadyCurrent {
		t.Fatalf("UpdateWorktreeFromParent() result = %#v, want already current", updated)
	}
	if headAfter := strings.TrimSpace(gitOutput(t, result.WorktreePath, "git", "rev-parse", "HEAD")); headAfter != headBefore {
		t.Fatalf("already-current update changed worktree HEAD from %s to %s", headBefore, headAfter)
	}
}

func TestUpdateWorktreeFromParentLeavesConflictInLinkedWorktree(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{ParentPath: root, Name: "repo"}); err != nil {
		t.Fatalf("track root project: %v", err)
	}
	result := createSuggestedTodoWorktreeForTest(t, ctx, svc, st, projectPath, "Conflict while updating from parent", "feat/update-conflict", "feat-update-conflict")

	if err := os.WriteFile(filepath.Join(projectPath, "README.md"), []byte("root version\n"), 0o644); err != nil {
		t.Fatalf("write root README: %v", err)
	}
	runGit(t, projectPath, "git", "add", "README.md")
	runGit(t, projectPath, "git", "commit", "-m", "edit README in parent")
	rootHeadBefore := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "HEAD"))

	if err := os.WriteFile(filepath.Join(result.WorktreePath, "README.md"), []byte("worktree version\n"), 0o644); err != nil {
		t.Fatalf("write worktree README: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "README.md")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "edit README in worktree")

	_, err = svc.UpdateWorktreeFromParent(ctx, result.WorktreePath)
	if err == nil {
		t.Fatal("UpdateWorktreeFromParent() error = nil, want conflict")
	}
	if !strings.Contains(err.Error(), "merge conflict while updating") || !strings.Contains(err.Error(), "linked worktree") || !strings.Contains(err.Error(), "README.md") {
		t.Fatalf("UpdateWorktreeFromParent() error = %q, want linked-worktree conflict guidance", err)
	}
	if rootHeadAfter := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "HEAD")); rootHeadAfter != rootHeadBefore {
		t.Fatalf("conflicted update changed root HEAD from %s to %s", rootHeadBefore, rootHeadAfter)
	}
	rootStatus, err := scanner.ReadGitRepoStatus(ctx, projectPath)
	if err != nil {
		t.Fatalf("read root status after conflict: %v", err)
	}
	if rootStatus.Dirty {
		t.Fatalf("root should remain clean after linked-worktree conflict, got %#v", rootStatus)
	}
	worktreeStatus, err := scanner.ReadGitRepoStatus(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("read worktree status after conflict: %v", err)
	}
	if len(conflictedPaths(worktreeStatus)) == 0 {
		t.Fatalf("linked worktree should retain conflict state, got %#v", worktreeStatus)
	}
	worktreeDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 0)
	if err != nil {
		t.Fatalf("read stored worktree detail after conflict: %v", err)
	}
	if !worktreeDetail.Summary.RepoConflict {
		t.Fatalf("stored linked worktree should report conflict, got %#v", worktreeDetail.Summary)
	}
}

func TestMergeWorktreeBackMergesIntoRecordedParentBranch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Implement merge back for linked worktrees")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/merge-worktree-back"
	suggestion.WorktreeSuffix = "feat-merge-worktree-back"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates a linked worktree so the merge-back flow can be tested."
	suggestion.Confidence = 0.95
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}

	initialWorktreeDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for worktree after create error = %v", err)
	}
	if initialWorktreeDetail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusMerged {
		t.Fatalf("new linked worktree should start merged with its parent branch, got %#v", initialWorktreeDetail.Summary)
	}
	if initialWorktreeDetail.Summary.WorktreeOriginTodoID != item.ID {
		t.Fatalf("new linked worktree should remember its origin todo id, got %#v", initialWorktreeDetail.Summary)
	}

	if err := os.WriteFile(filepath.Join(result.WorktreePath, "FEATURE.txt"), []byte("merged from linked worktree\n"), 0o644); err != nil {
		t.Fatalf("write FEATURE.txt in worktree: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "FEATURE.txt")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "add worktree feature")
	if err := svc.RefreshProjectStatus(ctx, result.WorktreePath); err != nil {
		t.Fatalf("RefreshProjectStatus() for worktree after commit error = %v", err)
	}

	divergedWorktreeDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for worktree after diverging error = %v", err)
	}
	if divergedWorktreeDetail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusNotMerged {
		t.Fatalf("diverged linked worktree should be marked not merged, got %#v", divergedWorktreeDetail.Summary)
	}

	mergeResult, err := svc.MergeWorktreeBack(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("MergeWorktreeBack() error = %v", err)
	}
	if mergeResult.RootProjectPath != projectPath {
		t.Fatalf("merge root path = %q, want %q", mergeResult.RootProjectPath, projectPath)
	}
	if mergeResult.SourceBranch != "feat/merge-worktree-back" {
		t.Fatalf("merge source branch = %q, want %q", mergeResult.SourceBranch, "feat/merge-worktree-back")
	}
	if strings.TrimSpace(mergeResult.TargetBranch) != strings.TrimSpace(result.ParentBranch) {
		t.Fatalf("merge target branch = %q, want %q", mergeResult.TargetBranch, result.ParentBranch)
	}
	if mergeResult.LinkedTodoID != item.ID || strings.TrimSpace(mergeResult.LinkedTodoText) != strings.TrimSpace(item.Text) || strings.TrimSpace(mergeResult.LinkedTodoPath) != strings.TrimSpace(item.ProjectPath) {
		t.Fatalf("merge linked todo = %#v, want todo id/text/path for %#v", mergeResult, item)
	}

	featurePath := filepath.Join(projectPath, "FEATURE.txt")
	if got, err := os.ReadFile(featurePath); err != nil {
		t.Fatalf("read merged file from root: %v", err)
	} else if strings.TrimSpace(string(got)) != "merged from linked worktree" {
		t.Fatalf("merged file contents = %q, want merged worktree content", string(got))
	}

	rootStatus, err := scanner.ReadGitRepoStatus(ctx, projectPath)
	if err != nil {
		t.Fatalf("read root git status after merge-back: %v", err)
	}
	if rootStatus.Dirty {
		t.Fatalf("root repo should be clean after merge-back, got %#v", rootStatus)
	}
	if strings.TrimSpace(rootStatus.Branch) != strings.TrimSpace(result.ParentBranch) {
		t.Fatalf("root branch after merge-back = %q, want %q", rootStatus.Branch, result.ParentBranch)
	}

	rootDetail, err := st.GetProjectDetail(ctx, projectPath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for root after merge-back error = %v", err)
	}
	if strings.TrimSpace(rootDetail.Summary.RepoBranch) != strings.TrimSpace(result.ParentBranch) {
		t.Fatalf("stored root branch after merge-back = %q, want %q", rootDetail.Summary.RepoBranch, result.ParentBranch)
	}

	worktreeDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for worktree after merge-back error = %v", err)
	}
	if strings.TrimSpace(worktreeDetail.Summary.WorktreeParentBranch) != strings.TrimSpace(result.ParentBranch) {
		t.Fatalf("stored worktree parent branch after merge-back = %q, want %q", worktreeDetail.Summary.WorktreeParentBranch, result.ParentBranch)
	}
	if worktreeDetail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusMerged {
		t.Fatalf("stored worktree merge status after merge-back = %q, want %q", worktreeDetail.Summary.WorktreeMergeStatus, model.WorktreeMergeStatusMerged)
	}
	if worktreeDetail.Summary.WorktreeOriginTodoID != item.ID {
		t.Fatalf("stored worktree origin todo after merge-back = %d, want %d", worktreeDetail.Summary.WorktreeOriginTodoID, item.ID)
	}

	alreadyMergedResult, err := svc.MergeWorktreeBack(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("second MergeWorktreeBack() error = %v", err)
	}
	if !alreadyMergedResult.AlreadyMerged {
		t.Fatalf("second MergeWorktreeBack() should report already merged, got %#v", alreadyMergedResult)
	}

	missingTodoID := item.ID + 1_000_000
	if err := st.SetWorktreeOriginTodoID(ctx, result.WorktreePath, missingTodoID); err != nil {
		t.Fatalf("replace worktree origin TODO with missing id: %v", err)
	}
	missingFinalized, err := svc.FinalizeMergedWorktree(ctx, result.WorktreePath, FinalizeMergedWorktreeOptions{
		MarkLinkedTodoDone: true,
	})
	if err != nil {
		t.Fatalf("FinalizeMergedWorktree() missing TODO error = %v", err)
	}
	if missingFinalized.LinkedTodoID != missingTodoID || !missingFinalized.LinkedTodoMissing || missingFinalized.LinkedTodoAlreadyDone || missingFinalized.LinkedTodoMarkedDone || missingFinalized.WorktreeRemoved {
		t.Fatalf("FinalizeMergedWorktree() missing TODO result = %#v", missingFinalized)
	}
	if _, err := os.Stat(result.WorktreePath); err != nil {
		t.Fatalf("TODO-only finalization should keep merged worktree: %v", err)
	}
	worktreeDetail, err = st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("get worktree after missing TODO repair: %v", err)
	}
	if worktreeDetail.Summary.WorktreeOriginTodoID != 0 {
		t.Fatalf("missing TODO link was not cleared: %#v", worktreeDetail.Summary)
	}
	missingFinalized, err = svc.FinalizeMergedWorktree(ctx, result.WorktreePath, FinalizeMergedWorktreeOptions{
		MarkLinkedTodoDone: true,
	})
	if err != nil {
		t.Fatalf("FinalizeMergedWorktree() cleared TODO link error = %v", err)
	}
	if missingFinalized.LinkedTodoID != 0 || !missingFinalized.LinkedTodoMissing {
		t.Fatalf("FinalizeMergedWorktree() cleared TODO link result = %#v", missingFinalized)
	}
	if err := st.SetWorktreeOriginTodoID(ctx, result.WorktreePath, item.ID); err != nil {
		t.Fatalf("restore worktree origin TODO: %v", err)
	}

	finalized, err := svc.FinalizeMergedWorktree(ctx, result.WorktreePath, FinalizeMergedWorktreeOptions{
		MarkLinkedTodoDone: true,
		RemoveWorktree:     true,
	})
	if err != nil {
		t.Fatalf("FinalizeMergedWorktree() error = %v", err)
	}
	if finalized.LinkedTodoID != item.ID || !finalized.LinkedTodoMarkedDone || finalized.LinkedTodoAlreadyDone || !finalized.WorktreeRemoved {
		t.Fatalf("FinalizeMergedWorktree() result = %#v", finalized)
	}
	completedTodo, err := st.GetTodo(ctx, item.ID)
	if err != nil {
		t.Fatalf("get finalized linked TODO: %v", err)
	}
	if !completedTodo.Done {
		t.Fatalf("finalized linked TODO remained open: %#v", completedTodo)
	}
	if _, err := os.Stat(result.WorktreePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("finalized worktree still exists: %v", err)
	}
}

func TestFinalizeWorktreeRemovalCompletesLinkedTodoBeforeRemovingUnmergedCheckout(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(
		t,
		ctx,
		svc,
		st,
		projectPath,
		"Close the TODO when its clean worktree is explicitly removed",
		"fix/clear-removed-worktree-todo",
		"fix-clear-removed-worktree-todo",
	)
	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 0)
	if err != nil {
		t.Fatalf("get linked worktree: %v", err)
	}
	todoID := detail.Summary.WorktreeOriginTodoID
	if todoID <= 0 {
		t.Fatalf("linked worktree origin TODO = %d, want positive id", todoID)
	}

	if err := os.WriteFile(filepath.Join(result.WorktreePath, "FIX.txt"), []byte("keep the branch commit\n"), 0o644); err != nil {
		t.Fatalf("write worktree change: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "FIX.txt")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "record unmerged fix")
	if err := svc.RefreshProjectStatus(ctx, result.WorktreePath); err != nil {
		t.Fatalf("refresh unmerged worktree: %v", err)
	}
	detail, err = st.GetProjectDetail(ctx, result.WorktreePath, 0)
	if err != nil {
		t.Fatalf("get refreshed worktree: %v", err)
	}
	if detail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusNotMerged || detail.Summary.RepoDirty {
		t.Fatalf("worktree state before removal = %#v, want clean and unmerged", detail.Summary)
	}

	finalized, err := svc.FinalizeWorktreeRemoval(ctx, result.WorktreePath, FinalizeWorktreeRemovalOptions{
		MarkLinkedTodoDone: true,
	})
	if err != nil {
		t.Fatalf("FinalizeWorktreeRemoval() error = %v", err)
	}
	if finalized.LinkedTodoID != todoID || !finalized.LinkedTodoMarkedDone || !finalized.WorktreeRemoved {
		t.Fatalf("FinalizeWorktreeRemoval() result = %#v", finalized)
	}
	todo, err := st.GetTodo(ctx, todoID)
	if err != nil {
		t.Fatalf("get completed TODO: %v", err)
	}
	if !todo.Done {
		t.Fatalf("removed worktree left its linked TODO open: %#v", todo)
	}
	if _, err := os.Stat(result.WorktreePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("finalized worktree still exists: %v", err)
	}
	branches, err := gitLocalBranchSet(ctx, projectPath)
	if err != nil {
		t.Fatalf("list retained branches: %v", err)
	}
	if !branches[result.BranchName] {
		t.Fatalf("removed worktree branch %q was not retained", result.BranchName)
	}
}

func TestFinalizeMergedWorktreeRemovesCheckoutWhenOriginTodoIsMissing(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(
		t,
		ctx,
		svc,
		st,
		projectPath,
		"Remove a merged worktree whose linked TODO was purged",
		"fix/missing-origin-todo",
		"fix-missing-origin-todo",
	)
	detail, err := st.GetProjectDetail(ctx, result.WorktreePath, 0)
	if err != nil {
		t.Fatalf("get linked worktree: %v", err)
	}
	originTodoID := detail.Summary.WorktreeOriginTodoID
	if originTodoID <= 0 {
		t.Fatalf("linked worktree origin TODO = %d, want positive id", originTodoID)
	}

	if err := os.WriteFile(filepath.Join(result.WorktreePath, "FIX.txt"), []byte("recover missing linked todo\n"), 0o644); err != nil {
		t.Fatalf("write worktree file: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "FIX.txt")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "add missing todo recovery fixture")
	if _, err := svc.MergeWorktreeBack(ctx, result.WorktreePath); err != nil {
		t.Fatalf("MergeWorktreeBack() error = %v", err)
	}

	if err := st.DeleteTodo(ctx, originTodoID); err != nil {
		t.Fatalf("delete origin TODO: %v", err)
	}
	// Recreate the legacy dangling reference that older delete/purge paths left.
	if err := st.SetWorktreeOriginTodoID(ctx, result.WorktreePath, originTodoID); err != nil {
		t.Fatalf("restore dangling origin TODO reference: %v", err)
	}

	finalized, err := svc.FinalizeMergedWorktree(ctx, result.WorktreePath, FinalizeMergedWorktreeOptions{
		MarkLinkedTodoDone: true,
		RemoveWorktree:     true,
	})
	if err != nil {
		t.Fatalf("FinalizeMergedWorktree() error = %v", err)
	}
	if finalized.LinkedTodoID != originTodoID || !finalized.LinkedTodoMissing || finalized.LinkedTodoAlreadyDone || finalized.LinkedTodoMarkedDone || !finalized.WorktreeRemoved {
		t.Fatalf("FinalizeMergedWorktree() result = %#v", finalized)
	}
	if _, err := os.Stat(result.WorktreePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("finalized worktree still exists: %v", err)
	}
	detail, err = st.GetProjectDetail(ctx, result.WorktreePath, 0)
	if err != nil {
		t.Fatalf("get removed worktree detail: %v", err)
	}
	if detail.Summary.WorktreeOriginTodoID != 0 {
		t.Fatalf("removed worktree kept dangling TODO link: %#v", detail.Summary)
	}
}

func TestWorktreeMergeStatusTreatsCherryPickedBranchAsMergedOnNonMasterParent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)
	runGit(t, projectPath, "git", "checkout", "-b", "master_mobnext")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(t, ctx, svc, st, projectPath, "Cherry-pick a linked worktree back", "feat/cherry-equivalent", "feat-cherry-equivalent")
	if result.ParentBranch != "master_mobnext" {
		t.Fatalf("parent branch = %q, want master_mobnext", result.ParentBranch)
	}

	if err := os.WriteFile(filepath.Join(result.WorktreePath, "FEATURE.txt"), []byte("cherry-picked from linked worktree\n"), 0o644); err != nil {
		t.Fatalf("write FEATURE.txt in worktree: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "FEATURE.txt")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "add cherry-equivalent worktree feature")
	if err := os.WriteFile(filepath.Join(projectPath, "ROOT.txt"), []byte("root moved before cherry-pick\n"), 0o644); err != nil {
		t.Fatalf("write ROOT.txt in root: %v", err)
	}
	runGit(t, projectPath, "git", "add", "ROOT.txt")
	runGit(t, projectPath, "git", "commit", "-m", "advance root before cherry-pick")
	runGit(t, projectPath, "git", "cherry-pick", "feat/cherry-equivalent")

	if ancestorMerged, err := gitBranchMergedIntoBranch(ctx, projectPath, "feat/cherry-equivalent", "master_mobnext"); err != nil {
		t.Fatalf("check ancestry merge status: %v", err)
	} else if ancestorMerged {
		t.Fatalf("test setup should use a patch-equivalent non-ancestor branch")
	}

	if err := svc.RefreshProjectStatus(ctx, result.WorktreePath); err != nil {
		t.Fatalf("RefreshProjectStatus() for cherry-picked worktree error = %v", err)
	}
	worktreeDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for cherry-picked worktree error = %v", err)
	}
	if worktreeDetail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusMerged {
		t.Fatalf("cherry-picked worktree should be marked merged, got %#v", worktreeDetail.Summary)
	}
	staleState := projectStateFromDetail(worktreeDetail)
	staleState.WorktreeMergeStatus = model.WorktreeMergeStatusNotMerged
	staleState.UpdatedAt = time.Now()
	if err := st.UpsertProjectState(ctx, staleState); err != nil {
		t.Fatalf("seed stale worktree merge status: %v", err)
	}

	rootHeadBefore := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "HEAD"))
	mergeResult, err := svc.MergeWorktreeBack(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("MergeWorktreeBack() after cherry-pick error = %v", err)
	}
	if !mergeResult.AlreadyMerged {
		t.Fatalf("MergeWorktreeBack() should report already merged for patch-equivalent worktree, got %#v", mergeResult)
	}
	rootHeadAfter := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "HEAD"))
	if rootHeadAfter != rootHeadBefore {
		t.Fatalf("already-merged patch-equivalent worktree changed root HEAD from %s to %s", rootHeadBefore, rootHeadAfter)
	}
	refreshedWorktreeDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() after already-merged result error = %v", err)
	}
	if refreshedWorktreeDetail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusMerged {
		t.Fatalf("already-merged result should refresh stored merge status, got %#v", refreshedWorktreeDetail.Summary)
	}
}

func TestWorktreeMergeStatusRecognizesConflictResolvedMergeOnNonMasterParent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)
	runGit(t, projectPath, "git", "checkout", "-b", "master_mobnext")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(t, ctx, svc, st, projectPath, "Resolve a linked worktree merge conflict", "feat/conflict-resolved", "feat-conflict-resolved")
	if result.ParentBranch != "master_mobnext" {
		t.Fatalf("parent branch = %q, want master_mobnext", result.ParentBranch)
	}

	if err := os.WriteFile(filepath.Join(projectPath, "README.md"), []byte("hello from root\n"), 0o644); err != nil {
		t.Fatalf("write README in root: %v", err)
	}
	runGit(t, projectPath, "git", "add", "README.md")
	runGit(t, projectPath, "git", "commit", "-m", "root edit before conflict")

	if err := os.WriteFile(filepath.Join(result.WorktreePath, "README.md"), []byte("hello from worktree\n"), 0o644); err != nil {
		t.Fatalf("write README in worktree: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "README.md")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "worktree edit before conflict")

	cmd := exec.Command("git", "-C", projectPath, "merge", "--no-ff", "feat/conflict-resolved")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("merge unexpectedly succeeded; output:\n%s", string(out))
	}
	if !strings.Contains(string(out), "CONFLICT") {
		t.Fatalf("merge output = %q, want conflict", string(out))
	}

	if err := os.WriteFile(filepath.Join(projectPath, "README.md"), []byte("hello from root\nhello from worktree\n"), 0o644); err != nil {
		t.Fatalf("write resolved README in root: %v", err)
	}
	runGit(t, projectPath, "git", "add", "README.md")

	if err := svc.RefreshProjectStatus(ctx, result.WorktreePath); err != nil {
		t.Fatalf("RefreshProjectStatus() for conflict-resolved worktree before merge commit error = %v", err)
	}
	inProgressDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for conflict-resolved worktree before merge commit error = %v", err)
	}
	if inProgressDetail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusMergeInProgress {
		t.Fatalf("conflict-resolved-but-uncommitted worktree merge status = %q, want %q", inProgressDetail.Summary.WorktreeMergeStatus, model.WorktreeMergeStatusMergeInProgress)
	}

	runGit(t, projectPath, "git", "commit", "-m", "merge conflict-resolved worktree")

	if ancestorMerged, err := gitBranchMergedIntoBranch(ctx, projectPath, "feat/conflict-resolved", "master_mobnext"); err != nil {
		t.Fatalf("check ancestry merge status: %v", err)
	} else if !ancestorMerged {
		t.Fatalf("conflict-resolved merge should make the source branch an ancestor")
	}

	if err := svc.RefreshProjectStatus(ctx, result.WorktreePath); err != nil {
		t.Fatalf("RefreshProjectStatus() for conflict-resolved worktree error = %v", err)
	}
	worktreeDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for conflict-resolved worktree error = %v", err)
	}
	if worktreeDetail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusMerged {
		t.Fatalf("conflict-resolved worktree should be marked merged, got %#v", worktreeDetail.Summary)
	}
}

func TestRefreshProjectStatusForRootUpdatesLinkedWorktreeMergeStatus(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(t, ctx, svc, st, projectPath, "Refresh linked merge status from root", "feat/root-refresh-status", "feat-root-refresh-status")
	if err := os.WriteFile(filepath.Join(result.WorktreePath, "FEATURE.txt"), []byte("merged by hand\n"), 0o644); err != nil {
		t.Fatalf("write FEATURE.txt in worktree: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "FEATURE.txt")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "add root-refresh feature")
	if err := svc.RefreshProjectStatus(ctx, result.WorktreePath); err != nil {
		t.Fatalf("RefreshProjectStatus() for diverged worktree error = %v", err)
	}
	divergedWorktreeDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for diverged worktree error = %v", err)
	}
	if divergedWorktreeDetail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusNotMerged {
		t.Fatalf("diverged worktree merge status = %q, want %q", divergedWorktreeDetail.Summary.WorktreeMergeStatus, model.WorktreeMergeStatusNotMerged)
	}

	runGit(t, projectPath, "git", "merge", "--no-ff", "feat/root-refresh-status", "-m", "merge root-refresh worktree")
	if err := svc.RefreshProjectStatus(ctx, projectPath); err != nil {
		t.Fatalf("RefreshProjectStatus() for root after manual merge error = %v", err)
	}
	worktreeDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for worktree after root refresh error = %v", err)
	}
	if worktreeDetail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusMerged {
		t.Fatalf("root refresh should update linked worktree merge status = %q, want %q", worktreeDetail.Summary.WorktreeMergeStatus, model.WorktreeMergeStatusMerged)
	}
}

func TestRefreshProjectStatusForRootSkipsForgottenMissingLinkedWorktrees(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	missingWorktreePath := filepath.Join(root, "repo--missing")
	initGitRepo(t, projectPath)

	dbPath := filepath.Join(t.TempDir(), "little-control-room.sqlite")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	oldUpdatedAt := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:          projectPath,
		Name:          "repo",
		Status:        model.StatusIdle,
		PresentOnDisk: true,
		InScope:       true,
		UpdatedAt:     oldUpdatedAt,
	}); err != nil {
		t.Fatalf("seed root project: %v", err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:             missingWorktreePath,
		Name:             "repo--missing",
		Status:           model.StatusIdle,
		PresentOnDisk:    false,
		WorktreeRootPath: projectPath,
		WorktreeKind:     model.WorktreeKindLinked,
		Forgotten:        true,
		InScope:          true,
		UpdatedAt:        oldUpdatedAt,
	}); err != nil {
		t.Fatalf("seed missing worktree project: %v", err)
	}

	cfg := config.Default()
	cfg.IncludePaths = nil
	svc := New(cfg, st, events.NewBus(), nil)
	if err := svc.RefreshProjectStatus(ctx, projectPath); err != nil {
		t.Fatalf("RefreshProjectStatus(root) error = %v", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open verification db: %v", err)
	}
	defer db.Close()

	var updatedAt int64
	if err := db.QueryRowContext(ctx, `SELECT updated_at FROM projects WHERE path = ?`, missingWorktreePath).Scan(&updatedAt); err != nil {
		t.Fatalf("read missing worktree updated_at: %v", err)
	}
	if updatedAt != oldUpdatedAt.Unix() {
		t.Fatalf("missing linked worktree updated_at = %d, want unchanged %d", updatedAt, oldUpdatedAt.Unix())
	}
}

func TestRefreshProjectStatusWithOptionsSkipsLinkedWorktreeCascade(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	linkedPath := filepath.Join(root, "repo--linked")
	initGitRepo(t, projectPath)
	initGitRepo(t, linkedPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC().Truncate(time.Second)
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:             projectPath,
		Name:             "repo",
		Status:           model.StatusIdle,
		PresentOnDisk:    true,
		WorktreeRootPath: projectPath,
		WorktreeKind:     model.WorktreeKindMain,
		InScope:          true,
		UpdatedAt:        now,
	}); err != nil {
		t.Fatalf("seed root project: %v", err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:             linkedPath,
		Name:             "repo--linked",
		Status:           model.StatusIdle,
		PresentOnDisk:    true,
		WorktreeRootPath: projectPath,
		WorktreeKind:     model.WorktreeKindLinked,
		InScope:          true,
		UpdatedAt:        now,
	}); err != nil {
		t.Fatalf("seed linked project: %v", err)
	}

	svc := New(config.Default(), st, events.NewBus(), nil)
	svc.gitRepoStatusReader = func(_ context.Context, path string) (scanner.GitRepoStatus, error) {
		if filepath.Clean(path) == linkedPath {
			t.Fatalf("linked worktree git status should not be read when cascade is skipped")
		}
		return scanner.GitRepoStatus{Branch: "master"}, nil
	}
	svc.gitWorktreeInfoReader = func(_ context.Context, path string) (scanner.GitWorktreeInfo, error) {
		if filepath.Clean(path) == linkedPath {
			t.Fatalf("linked worktree info should not be read when cascade is skipped")
		}
		return scanner.GitWorktreeInfo{
			RootPath:     projectPath,
			TopLevelPath: projectPath,
			Kind:         scanner.GitWorktreeKindMain,
		}, nil
	}
	svc.gitWorktreeListReader = func(context.Context, string) ([]scanner.GitWorktree, error) {
		t.Fatalf("linked worktree list should not be read when cascade is skipped")
		return nil, nil
	}

	if err := svc.RefreshProjectStatusWithOptions(ctx, projectPath, ScanOptions{SkipLinkedWorktreeStatusRefresh: true}); err != nil {
		t.Fatalf("RefreshProjectStatusWithOptions() error = %v", err)
	}
}

func TestScanPurgesExpiredMissingLinkedWorktrees(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	expiredPath := filepath.Join(t.TempDir(), "repo--expired")
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:             expiredPath,
		Name:             "repo--expired",
		Status:           model.StatusIdle,
		PresentOnDisk:    false,
		WorktreeRootPath: filepath.Dir(expiredPath),
		WorktreeKind:     model.WorktreeKindLinked,
		Forgotten:        true,
		InScope:          true,
		UpdatedAt:        time.Now().Add(-8 * 24 * time.Hour),
	}); err != nil {
		t.Fatalf("seed expired missing worktree: %v", err)
	}

	cfg := config.Default()
	cfg.IncludePaths = nil
	svc := New(cfg, st, events.NewBus(), nil)
	if _, err := svc.ScanOnce(ctx); err != nil {
		t.Fatalf("ScanOnce() error = %v", err)
	}
	if _, err := st.GetProjectDetail(ctx, expiredPath, 5); err == nil || !strings.Contains(err.Error(), "project not found") {
		t.Fatalf("expired missing worktree lookup error = %v, want project not found", err)
	}
}

func TestMergeWorktreeBackSyncsRootSubmoduleAfterMerge(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	submoduleRootPath := filepath.Join(root, "assets")
	submodulePath := initGitRepoWithPushableSubmodule(t, projectPath, submoduleRootPath, "assets_src")
	initialSubmoduleHead := strings.TrimSpace(gitOutput(t, submodulePath, "git", "rev-parse", "HEAD"))

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Merge back a worktree that bumps a submodule")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/merge-worktree-submodule"
	suggestion.WorktreeSuffix = "feat-merge-worktree-submodule"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates a linked worktree so merge-back can sync submodules in the root checkout."
	suggestion.Confidence = 0.95
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
		PrepProfile: worktreeprep.RecursiveSubmodulesProfile,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}

	runGit(t, result.WorktreePath, "git", "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive")

	worktreeSubmodulePath := filepath.Join(result.WorktreePath, "assets_src")
	runGit(t, worktreeSubmodulePath, "git", "checkout", "master")
	if err := os.WriteFile(filepath.Join(worktreeSubmodulePath, "README.md"), []byte("hello\nsubmodule edit\n"), 0o644); err != nil {
		t.Fatalf("write submodule README in worktree: %v", err)
	}
	runGit(t, worktreeSubmodulePath, "git", "add", "README.md")
	runGit(t, worktreeSubmodulePath, "git", "commit", "-m", "update submodule from worktree")
	runGit(t, worktreeSubmodulePath, "git", "push")
	updatedSubmoduleHead := strings.TrimSpace(gitOutput(t, worktreeSubmodulePath, "git", "rev-parse", "HEAD"))
	if updatedSubmoduleHead == initialSubmoduleHead {
		t.Fatalf("expected worktree submodule head to advance, still at %q", updatedSubmoduleHead)
	}

	runGit(t, result.WorktreePath, "git", "add", "assets_src")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "bump submodule pointer")

	mergeResult, err := svc.MergeWorktreeBack(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("MergeWorktreeBack() error = %v", err)
	}
	if mergeResult.RootProjectPath != projectPath {
		t.Fatalf("merge root path = %q, want %q", mergeResult.RootProjectPath, projectPath)
	}

	rootSubmoduleHead := strings.TrimSpace(gitOutput(t, submodulePath, "git", "rev-parse", "HEAD"))
	if rootSubmoduleHead != updatedSubmoduleHead {
		t.Fatalf("root submodule head after merge-back = %q, want %q", rootSubmoduleHead, updatedSubmoduleHead)
	}

	rootStatus, err := scanner.ReadGitRepoStatus(ctx, projectPath)
	if err != nil {
		t.Fatalf("read root git status after merge-back: %v", err)
	}
	if rootStatus.Dirty {
		t.Fatalf("root repo should be clean after merge-back with submodule sync, got %#v", rootStatus)
	}
}

func TestMergeWorktreeBackRepairsStaleNestedRootSubmoduleWorktreeMetadata(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	appOriginPath := filepath.Join(root, "app-origin")
	assetOriginPath := filepath.Join(root, "asset-origin")
	initGitRepoWithSubmodule(t, appOriginPath, assetOriginPath, "Assets")
	initGitRepo(t, projectPath)
	runGit(t, projectPath, "git", "-c", "protocol.file.allow=always", "submodule", "add", appOriginPath, "Apps/TheRun2")
	runGit(t, projectPath, "git", "commit", "-m", "add app submodule")
	runGit(t, projectPath, "git", "-c", "protocol.file.allow=always", "submodule", "update", "--init", "--recursive")
	rootSubmodulePath := filepath.Join(projectPath, "Apps", "TheRun2", "Assets")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}
	result := createSuggestedTodoWorktreeForTest(
		t,
		ctx,
		svc,
		st,
		projectPath,
		"Merge despite stale root submodule metadata",
		"feat/repair-stale-submodule",
		"feat-repair-stale-submodule",
	)
	if err := os.WriteFile(filepath.Join(result.WorktreePath, "FEATURE.txt"), []byte("ready to merge\n"), 0o644); err != nil {
		t.Fatalf("write feature: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "FEATURE.txt")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "add mergeable feature")

	submoduleGitDir := strings.TrimSpace(gitOutput(t, rootSubmodulePath, "git", "rev-parse", "--absolute-git-dir"))
	staleSubmodulePath := filepath.Join(root, "repo--removed-worktree", "Apps", "TheRun2", "Assets")
	staleCoreWorktree, err := filepath.Rel(submoduleGitDir, staleSubmodulePath)
	if err != nil {
		t.Fatalf("resolve stale core.worktree: %v", err)
	}
	runGit(t, rootSubmodulePath, "git", "config", "--local", "core.worktree", staleCoreWorktree)
	if _, err := scanner.ReadGitRepoStatus(ctx, projectPath); err == nil {
		t.Fatal("root git status unexpectedly succeeded with stale submodule metadata")
	}

	mergeResult, err := svc.MergeWorktreeBack(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("MergeWorktreeBack() error = %v", err)
	}
	if mergeResult.RootProjectPath != projectPath {
		t.Fatalf("merge root path = %q, want %q", mergeResult.RootProjectPath, projectPath)
	}
	if _, err := os.Stat(filepath.Join(projectPath, "FEATURE.txt")); err != nil {
		t.Fatalf("merged feature missing from root: %v", err)
	}
	rootStatus, err := scanner.ReadGitRepoStatus(ctx, projectPath)
	if err != nil {
		t.Fatalf("read repaired root git status: %v", err)
	}
	if rootStatus.Dirty {
		t.Fatalf("repaired root repo should be clean after merge-back, got %#v", rootStatus)
	}
}

func TestMergeWorktreeBackPublishesDetachedNestedSubmoduleCommitBeforeMerge(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	submoduleRootPath := filepath.Join(root, "assets")
	rootSubmodulePath := initGitRepoWithPushableSubmodule(t, projectPath, submoduleRootPath, "assets_src")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(t, ctx, svc, st, projectPath, "Merge detached nested submodule commit", "feat/detached-submodule-merge", "feat-detached-submodule-merge")
	worktreeSubmodulePath := filepath.Join(result.WorktreePath, "assets_src")
	if branch := strings.TrimSpace(gitOutput(t, worktreeSubmodulePath, "git", "rev-parse", "--abbrev-ref", "HEAD")); branch != "HEAD" {
		t.Fatalf("prepared nested submodule branch = %q, want detached HEAD", branch)
	}

	if err := os.WriteFile(filepath.Join(worktreeSubmodulePath, "README.md"), []byte("hello\ndetached nested update\n"), 0o644); err != nil {
		t.Fatalf("write nested submodule README: %v", err)
	}
	runGit(t, worktreeSubmodulePath, "git", "add", "README.md")
	runGit(t, worktreeSubmodulePath, "git", "commit", "-m", "update detached nested submodule")
	updatedSubmoduleHead := strings.TrimSpace(gitOutput(t, worktreeSubmodulePath, "git", "rev-parse", "HEAD"))
	if gitCommitExistsInRepo(filepath.Join(submoduleRootPath, "origin.git"), updatedSubmoduleHead) {
		t.Fatalf("remote unexpectedly already has detached submodule commit %s", updatedSubmoduleHead)
	}

	runGit(t, result.WorktreePath, "git", "add", "assets_src")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "record detached submodule pointer")

	mergeResult, err := svc.MergeWorktreeBack(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("MergeWorktreeBack() error = %v", err)
	}
	if mergeResult.RootProjectPath != projectPath {
		t.Fatalf("merge root path = %q, want %q", mergeResult.RootProjectPath, projectPath)
	}

	rootSubmoduleHead := strings.TrimSpace(gitOutput(t, rootSubmodulePath, "git", "rev-parse", "HEAD"))
	if rootSubmoduleHead != updatedSubmoduleHead {
		t.Fatalf("root submodule head after merge-back = %q, want %q", rootSubmoduleHead, updatedSubmoduleHead)
	}
	remoteBranches := gitOutput(t, filepath.Join(submoduleRootPath, "origin.git"), "git", "branch", "--contains", updatedSubmoduleHead)
	if !strings.Contains(remoteBranches, "lcroom/master/assets_src-") {
		t.Fatalf("remote branches containing %s = %q, want LCR submodule branch", updatedSubmoduleHead, remoteBranches)
	}
	rootStatus, err := scanner.ReadGitRepoStatus(ctx, projectPath)
	if err != nil {
		t.Fatalf("read root git status after merge-back: %v", err)
	}
	if rootStatus.Dirty {
		t.Fatalf("root repo should be clean after merge-back with detached submodule sync, got %#v", rootStatus)
	}
}

func TestMergeWorktreeBackUsesCollisionFreeBranchForDivergentLCRSubmoduleRef(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	submoduleRootPath := filepath.Join(root, "assets")
	rootSubmodulePath := initGitRepoWithPushableSubmodule(t, projectPath, submoduleRootPath, "assets_src")
	remotePath := filepath.Join(submoduleRootPath, "origin.git")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(t, ctx, svc, st, projectPath, "Merge detached submodule with a generated branch collision", "feat/submodule-branch-collision", "feat-submodule-branch-collision")
	worktreeSubmodulePath := filepath.Join(result.WorktreePath, "assets_src")
	if err := os.WriteFile(filepath.Join(worktreeSubmodulePath, "README.md"), []byte("hello\nintended linked-worktree update\n"), 0o644); err != nil {
		t.Fatalf("write intended submodule update: %v", err)
	}
	runGit(t, worktreeSubmodulePath, "git", "add", "README.md")
	runGit(t, worktreeSubmodulePath, "git", "commit", "-m", "intended linked-worktree update")
	intendedHead := strings.TrimSpace(gitOutput(t, worktreeSubmodulePath, "git", "rev-parse", "HEAD"))
	intendedShortHead := strings.TrimSpace(gitOutput(t, worktreeSubmodulePath, "git", "rev-parse", "--short", "HEAD"))
	runGit(t, result.WorktreePath, "git", "add", "assets_src")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "record intended submodule pointer")

	targetBranch := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "--abbrev-ref", "HEAD"))
	collidingBranch := submoduleResolutionBranchName(targetBranch, "assets_src", intendedShortHead)
	collisionClonePath := filepath.Join(root, "collision-clone")
	runGit(t, root, "git", "clone", remotePath, collisionClonePath)
	runGit(t, collisionClonePath, "git", "switch", "-c", collidingBranch)
	if err := os.WriteFile(filepath.Join(collisionClonePath, "REMOTE_ONLY.txt"), []byte("preserve this divergent remote work\n"), 0o644); err != nil {
		t.Fatalf("write divergent remote update: %v", err)
	}
	runGit(t, collisionClonePath, "git", "add", "REMOTE_ONLY.txt")
	runGit(t, collisionClonePath, "git", "commit", "-m", "divergent remote update")
	collisionHead := strings.TrimSpace(gitOutput(t, collisionClonePath, "git", "rev-parse", "HEAD"))
	runGit(t, collisionClonePath, "git", "push", "-u", "origin", collidingBranch)

	mergeResult, err := svc.MergeWorktreeBack(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("MergeWorktreeBack() error = %v", err)
	}
	if mergeResult.RootProjectPath != projectPath {
		t.Fatalf("merge root path = %q, want %q", mergeResult.RootProjectPath, projectPath)
	}

	remoteCollisionHead := strings.TrimSpace(gitOutput(t, remotePath, "git", "rev-parse", "refs/heads/"+collidingBranch))
	if remoteCollisionHead != collisionHead {
		t.Fatalf("colliding remote branch changed = %s, want preserved %s", remoteCollisionHead, collisionHead)
	}
	fallbackBranch := collidingBranch + "-" + intendedShortHead
	remoteFallbackHead := strings.TrimSpace(gitOutput(t, remotePath, "git", "rev-parse", "refs/heads/"+fallbackBranch))
	if remoteFallbackHead != intendedHead {
		t.Fatalf("fallback remote branch head = %s, want intended %s", remoteFallbackHead, intendedHead)
	}
	upstream := strings.TrimSpace(gitOutput(t, worktreeSubmodulePath, "git", "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"))
	if upstream != "origin/"+fallbackBranch {
		t.Fatalf("submodule upstream = %q, want %q", upstream, "origin/"+fallbackBranch)
	}
	rootGitlink := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "HEAD:assets_src"))
	if rootGitlink != intendedHead {
		t.Fatalf("root gitlink after merge = %s, want intended %s", rootGitlink, intendedHead)
	}
	rootSubmoduleHead := strings.TrimSpace(gitOutput(t, rootSubmodulePath, "git", "rev-parse", "HEAD"))
	if rootSubmoduleHead != intendedHead {
		t.Fatalf("root submodule checkout after merge = %s, want intended %s", rootSubmoduleHead, intendedHead)
	}
	rootStatus, err := scanner.ReadGitRepoStatus(ctx, projectPath)
	if err != nil {
		t.Fatalf("read root git status after collision-safe merge-back: %v", err)
	}
	if rootStatus.Dirty {
		t.Fatalf("root repo should be clean after collision-safe merge-back, got %#v", rootStatus)
	}
}

func TestPushSubmoduleDoesNotForkNonLCRBranchOnCollision(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	remotePath := filepath.Join(root, "origin.git")
	seedPath := filepath.Join(root, "seed")
	localPath := filepath.Join(root, "local")
	collisionPath := filepath.Join(root, "collision")
	initBareGitRepo(t, remotePath)
	initGitRepo(t, seedPath)
	runGit(t, seedPath, "git", "remote", "add", "origin", remotePath)
	runGit(t, seedPath, "git", "push", "-u", "origin", "master")
	runGit(t, root, "git", "clone", remotePath, localPath)
	runGit(t, root, "git", "clone", remotePath, collisionPath)

	const branch = "user/topic"
	runGit(t, localPath, "git", "switch", "-c", branch)
	if err := os.WriteFile(filepath.Join(localPath, "LOCAL_ONLY.txt"), []byte("local work\n"), 0o644); err != nil {
		t.Fatalf("write local branch update: %v", err)
	}
	runGit(t, localPath, "git", "add", "LOCAL_ONLY.txt")
	runGit(t, localPath, "git", "commit", "-m", "local topic work")

	runGit(t, collisionPath, "git", "switch", "-c", branch)
	if err := os.WriteFile(filepath.Join(collisionPath, "REMOTE_ONLY.txt"), []byte("remote work\n"), 0o644); err != nil {
		t.Fatalf("write remote branch update: %v", err)
	}
	runGit(t, collisionPath, "git", "add", "REMOTE_ONLY.txt")
	runGit(t, collisionPath, "git", "commit", "-m", "remote topic work")
	collisionHead := strings.TrimSpace(gitOutput(t, collisionPath, "git", "rev-parse", "HEAD"))
	runGit(t, collisionPath, "git", "push", "-u", "origin", branch)

	plan := submodulePushPlan{SetUpstream: true, Branch: branch, Remote: "origin"}
	result, err := pushSubmodule(ctx, localPath, plan)
	if err == nil {
		t.Fatal("pushSubmodule() error = nil, want non-LCR branch collision to remain blocked")
	}
	if result.Branch != branch {
		t.Fatalf("push plan branch = %q, want original user branch %q", result.Branch, branch)
	}
	remoteCollisionHead := strings.TrimSpace(gitOutput(t, remotePath, "git", "rev-parse", "refs/heads/"+branch))
	if remoteCollisionHead != collisionHead {
		t.Fatalf("remote user branch changed = %s, want preserved %s", remoteCollisionHead, collisionHead)
	}
	remoteBranches := gitOutput(t, remotePath, "git", "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if strings.Contains(remoteBranches, branch+"-") {
		t.Fatalf("non-LCR collision unexpectedly created a fallback branch: %q", remoteBranches)
	}
}

func TestMergeWorktreeBackReportsBlockedSubmodulePublishBeforeRootMerge(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	submoduleRootPath := filepath.Join(root, "assets")
	rootSubmodulePath := initGitRepoWithPushableSubmodule(t, projectPath, submoduleRootPath, "assets_src")
	initialRootSubmoduleHead := strings.TrimSpace(gitOutput(t, rootSubmodulePath, "git", "rev-parse", "HEAD"))

	hookPath := filepath.Join(submoduleRootPath, "origin.git", "hooks", "pre-receive")
	if err := os.WriteFile(hookPath, []byte("#!/bin/sh\necho 'Permission to litehtml/litehtml.git denied to dpasca.' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write rejecting submodule remote hook: %v", err)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(t, ctx, svc, st, projectPath, "Merge detached nested submodule with rejecting remote", "feat/rejected-submodule-merge", "feat-rejected-submodule-merge")
	worktreeSubmodulePath := filepath.Join(result.WorktreePath, "assets_src")
	if err := os.WriteFile(filepath.Join(worktreeSubmodulePath, "README.md"), []byte("hello\nrejected nested update\n"), 0o644); err != nil {
		t.Fatalf("write nested submodule README: %v", err)
	}
	runGit(t, worktreeSubmodulePath, "git", "add", "README.md")
	runGit(t, worktreeSubmodulePath, "git", "commit", "-m", "update rejected nested submodule")
	updatedSubmoduleHead := strings.TrimSpace(gitOutput(t, worktreeSubmodulePath, "git", "rev-parse", "HEAD"))

	runGit(t, result.WorktreePath, "git", "add", "assets_src")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "record rejected submodule pointer")
	rootHeadBefore := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "HEAD"))

	_, err = svc.MergeWorktreeBack(ctx, result.WorktreePath)
	if err == nil {
		t.Fatalf("MergeWorktreeBack() expected rejected submodule publish error")
	}
	var publishErr SubmodulePublishBlockedError
	if !errors.As(err, &publishErr) {
		t.Fatalf("MergeWorktreeBack() error = %v, want SubmodulePublishBlockedError", err)
	}
	if publishErr.SubmodulePath != "assets_src" {
		t.Fatalf("blocked submodule path = %q, want assets_src", publishErr.SubmodulePath)
	}
	if publishErr.WorktreePath != result.WorktreePath || publishErr.RootProjectPath != projectPath {
		t.Fatalf("publish error paths = (%q, %q), want (%q, %q)", publishErr.WorktreePath, publishErr.RootProjectPath, result.WorktreePath, projectPath)
	}
	if !strings.Contains(err.Error(), "Could not publish submodule assets_src automatically") {
		t.Fatalf("MergeWorktreeBack() error = %q, want handled publish guidance", err)
	}
	if strings.Contains(err.Error(), "exit status") || strings.Contains(err.Error(), "fatal:") || strings.Contains(err.Error(), "Permission to litehtml") {
		t.Fatalf("handled publish error should not expose raw git output in the headline: %q", err)
	}
	if publishErr.Cause == nil || !strings.Contains(publishErr.Cause.Error(), "Permission to litehtml") {
		t.Fatalf("publish error cause = %v, want original remote rejection retained", publishErr.Cause)
	}

	rootHeadAfter := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "HEAD"))
	if rootHeadAfter != rootHeadBefore {
		t.Fatalf("root HEAD changed despite blocked submodule publish: %s -> %s", rootHeadBefore, rootHeadAfter)
	}
	rootSubmoduleHead := strings.TrimSpace(gitOutput(t, projectPath, "git", "rev-parse", "HEAD:assets_src"))
	if rootSubmoduleHead != initialRootSubmoduleHead {
		t.Fatalf("root gitlink changed despite blocked submodule publish: %s -> %s", initialRootSubmoduleHead, rootSubmoduleHead)
	}
	if rootSubmoduleHead == updatedSubmoduleHead {
		t.Fatalf("root gitlink should not point at unpublished submodule commit %s", updatedSubmoduleHead)
	}
}

func TestCommitAndMergeWorktreeBackCommitsDirtyWorktreeAndRepairsStaleRootSubmoduleMetadata(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	submoduleRootPath := filepath.Join(root, "assets")
	rootSubmodulePath := initGitRepoWithPushableSubmodule(t, projectPath, submoduleRootPath, "assets_src")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Commit dirty worktree and merge it back")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/commit-and-merge-worktree"
	suggestion.WorktreeSuffix = "feat-commit-and-merge-worktree"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates a linked worktree so auto commit-and-merge can be tested."
	suggestion.Confidence = 0.95
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}

	worktreeFile := filepath.Join(result.WorktreePath, "FEATURE.txt")
	if err := os.WriteFile(worktreeFile, []byte("committed and merged from dirty worktree\n"), 0o644); err != nil {
		t.Fatalf("write FEATURE.txt in worktree: %v", err)
	}

	submoduleGitDir := strings.TrimSpace(gitOutput(t, rootSubmodulePath, "git", "rev-parse", "--absolute-git-dir"))
	staleSubmodulePath := filepath.Join(root, "repo--removed-worktree", "assets_src")
	staleCoreWorktree, err := filepath.Rel(submoduleGitDir, staleSubmodulePath)
	if err != nil {
		t.Fatalf("resolve stale core.worktree: %v", err)
	}
	runGit(t, rootSubmodulePath, "git", "config", "--local", "core.worktree", staleCoreWorktree)
	if _, err := scanner.ReadGitRepoStatus(ctx, projectPath); err == nil {
		t.Fatal("root git status unexpectedly succeeded with stale submodule metadata")
	}

	mergeResult, err := svc.CommitAndMergeWorktreeBack(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("CommitAndMergeWorktreeBack() error = %v", err)
	}
	if strings.TrimSpace(mergeResult.CommitHash) == "" {
		t.Fatalf("CommitAndMergeWorktreeBack() should report the created commit hash, got %#v", mergeResult)
	}
	if mergeResult.RootProjectPath != projectPath {
		t.Fatalf("merge root path = %q, want %q", mergeResult.RootProjectPath, projectPath)
	}
	if mergeResult.SourceBranch != "feat/commit-and-merge-worktree" {
		t.Fatalf("merge source branch = %q, want feat/commit-and-merge-worktree", mergeResult.SourceBranch)
	}
	if strings.TrimSpace(mergeResult.TargetBranch) != strings.TrimSpace(result.ParentBranch) {
		t.Fatalf("merge target branch = %q, want %q", mergeResult.TargetBranch, result.ParentBranch)
	}

	featurePath := filepath.Join(projectPath, "FEATURE.txt")
	if got, err := os.ReadFile(featurePath); err != nil {
		t.Fatalf("read merged file from root: %v", err)
	} else if strings.TrimSpace(string(got)) != "committed and merged from dirty worktree" {
		t.Fatalf("merged file contents = %q, want committed dirty-worktree content", string(got))
	}

	rootStatus, err := scanner.ReadGitRepoStatus(ctx, projectPath)
	if err != nil {
		t.Fatalf("read root git status after commit-and-merge: %v", err)
	}
	if rootStatus.Dirty {
		t.Fatalf("root repo should be clean after commit-and-merge, got %#v", rootStatus)
	}

	worktreeStatus, err := scanner.ReadGitRepoStatus(ctx, result.WorktreePath)
	if err != nil {
		t.Fatalf("read worktree git status after commit-and-merge: %v", err)
	}
	if worktreeStatus.Dirty {
		t.Fatalf("worktree should be clean after commit-and-merge, got %#v", worktreeStatus)
	}

	worktreeDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for worktree after commit-and-merge error = %v", err)
	}
	if worktreeDetail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusMerged {
		t.Fatalf("stored worktree merge status after commit-and-merge = %q, want %q", worktreeDetail.Summary.WorktreeMergeStatus, model.WorktreeMergeStatusMerged)
	}
}

func TestMergeWorktreeBackReportsConflictAndRefreshesStatus(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Create a worktree conflict")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/merge-worktree-conflict"
	suggestion.WorktreeSuffix = "feat-merge-worktree-conflict"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates a linked worktree so merge conflict handling can be tested."
	suggestion.Confidence = 0.95
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}

	if err := os.WriteFile(filepath.Join(projectPath, "README.md"), []byte("hello from root\n"), 0o644); err != nil {
		t.Fatalf("write README in root: %v", err)
	}
	runGit(t, projectPath, "git", "add", "README.md")
	runGit(t, projectPath, "git", "commit", "-m", "root change")

	if err := os.WriteFile(filepath.Join(result.WorktreePath, "README.md"), []byte("hello from worktree\n"), 0o644); err != nil {
		t.Fatalf("write README in worktree: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "README.md")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "worktree change")

	_, err = svc.MergeWorktreeBack(ctx, result.WorktreePath)
	if err == nil {
		t.Fatalf("MergeWorktreeBack() expected conflict error")
	}
	if !strings.Contains(err.Error(), "merge conflict while merging feat/merge-worktree-conflict") {
		t.Fatalf("merge conflict error = %q, want actionable conflict message", err)
	}
	if !strings.Contains(err.Error(), "Conflicted files:") {
		t.Fatalf("merge conflict error = %q, want conflicted-files section", err)
	}
	if !strings.Contains(err.Error(), "README.md") {
		t.Fatalf("merge conflict error = %q, want conflicted file name", err)
	}

	rootStatus, err := scanner.ReadGitRepoStatus(ctx, projectPath)
	if err != nil {
		t.Fatalf("read root git status after merge conflict: %v", err)
	}
	if !rootStatus.Dirty {
		t.Fatalf("root repo should be dirty after merge conflict, got %#v", rootStatus)
	}
	if conflicted := conflictedPaths(rootStatus); len(conflicted) == 0 || conflicted[0] != "README.md" {
		t.Fatalf("conflicted paths = %#v, want README.md", conflicted)
	}

	rootDetail, err := st.GetProjectDetail(ctx, projectPath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for root after merge conflict error = %v", err)
	}
	if !rootDetail.Summary.RepoDirty {
		t.Fatalf("stored root detail should refresh to dirty after merge conflict: %#v", rootDetail.Summary)
	}
	if !rootDetail.Summary.RepoConflict {
		t.Fatalf("stored root detail should refresh to conflict after merge conflict: %#v", rootDetail.Summary)
	}

	worktreeDetail, err := st.GetProjectDetail(ctx, result.WorktreePath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() for worktree after merge conflict error = %v", err)
	}
	if worktreeDetail.Summary.WorktreeMergeStatus != model.WorktreeMergeStatusMergeInProgress {
		t.Fatalf("stored worktree merge status after merge conflict = %q, want %q", worktreeDetail.Summary.WorktreeMergeStatus, model.WorktreeMergeStatusMergeInProgress)
	}
}

func TestMergeWorktreeBackReportsGitIndexLockActionably(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	initGitRepo(t, projectPath)

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	item, err := svc.AddTodo(ctx, projectPath, "Create a merge blocked by a stale git index lock")
	if err != nil {
		t.Fatalf("add todo: %v", err)
	}
	queueTodoWorktreeSuggestionForTest(t, ctx, st, item.ID)
	suggestion, err := st.ClaimNextQueuedTodoWorktreeSuggestion(ctx, 0, 0)
	if err != nil {
		t.Fatalf("claim todo worktree suggestion: %v", err)
	}
	suggestion.BranchName = "feat/merge-worktree-lock"
	suggestion.WorktreeSuffix = "feat-merge-worktree-lock"
	suggestion.Kind = "feature"
	suggestion.Reason = "Creates a linked worktree so git index.lock handling can be tested."
	suggestion.Confidence = 0.95
	suggestion.Model = "test"
	if completed, err := st.CompleteTodoWorktreeSuggestion(ctx, suggestion); err != nil {
		t.Fatalf("complete todo worktree suggestion: %v", err)
	} else if !completed {
		t.Fatalf("expected todo worktree suggestion to complete")
	}

	result, err := svc.CreateTodoWorktree(ctx, CreateTodoWorktreeRequest{
		ProjectPath: projectPath,
		TodoID:      item.ID,
	})
	if err != nil {
		t.Fatalf("CreateTodoWorktree() error = %v", err)
	}

	if err := os.WriteFile(filepath.Join(result.WorktreePath, "FEATURE.txt"), []byte("blocked by git lock\n"), 0o644); err != nil {
		t.Fatalf("write FEATURE.txt in worktree: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "FEATURE.txt")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "prepare merge blocked by lock")

	lockPath := filepath.Join(projectPath, ".git", "index.lock")
	if err := os.WriteFile(lockPath, []byte("locked\n"), 0o644); err != nil {
		t.Fatalf("write index.lock: %v", err)
	}

	_, err = svc.MergeWorktreeBack(ctx, result.WorktreePath)
	if err == nil {
		t.Fatalf("MergeWorktreeBack() expected index.lock error")
	}
	if !strings.Contains(err.Error(), "git index.lock already exists at ") || !strings.Contains(err.Error(), filepath.ToSlash(filepath.Join("repo", ".git", "index.lock"))) {
		t.Fatalf("merge-back error = %q, want lock-path guidance", err)
	}
	if !strings.Contains(err.Error(), "remove the stale lock") {
		t.Fatalf("merge-back error = %q, want stale-lock recovery guidance", err)
	}
}

func TestMergeWorktreeBackPreflightsSubmoduleIndexLockBeforeMerge(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	root := t.TempDir()
	projectPath := filepath.Join(root, "repo")
	submoduleOriginPath := filepath.Join(root, "assets-origin")
	initGitRepoWithSubmodule(t, projectPath, submoduleOriginPath, "assets_src")

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	svc := New(config.Default(), st, events.NewBus(), nil)
	if _, err := svc.CreateOrAttachProject(ctx, CreateOrAttachProjectRequest{
		ParentPath: root,
		Name:       "repo",
	}); err != nil {
		t.Fatalf("track root project: %v", err)
	}

	result := createSuggestedTodoWorktreeForTest(t, ctx, svc, st, projectPath, "Merge with submodule lock preflight", "feat/submodule-lock-preflight", "feat-submodule-lock-preflight")
	if err := os.WriteFile(filepath.Join(result.WorktreePath, "FEATURE.txt"), []byte("blocked by submodule lock\n"), 0o644); err != nil {
		t.Fatalf("write FEATURE.txt in worktree: %v", err)
	}
	runGit(t, result.WorktreePath, "git", "add", "FEATURE.txt")
	runGit(t, result.WorktreePath, "git", "commit", "-m", "prepare merge blocked by submodule lock")

	lockPath := filepath.Join(projectPath, ".git", "modules", "assets_src", "index.lock")
	if err := os.WriteFile(lockPath, []byte("locked\n"), 0o644); err != nil {
		t.Fatalf("write submodule index.lock: %v", err)
	}

	_, err = svc.MergeWorktreeBack(ctx, result.WorktreePath)
	if err == nil {
		t.Fatal("MergeWorktreeBack() error = nil, want submodule index.lock error")
	}
	if !strings.Contains(err.Error(), lockPath) || !strings.Contains(err.Error(), "preflight merge-back") {
		t.Fatalf("merge-back error = %q, want submodule lock preflight guidance", err)
	}
	if _, err := os.Stat(filepath.Join(projectPath, "FEATURE.txt")); !os.IsNotExist(err) {
		t.Fatalf("root FEATURE.txt stat error = %v, want file absent before merge starts", err)
	}
	integrated, err := gitBranchIntegratedIntoHEAD(ctx, projectPath, result.BranchName)
	if err != nil {
		t.Fatalf("gitBranchIntegratedIntoHEAD() error = %v", err)
	}
	if integrated {
		t.Fatal("worktree branch was merged despite submodule lock preflight")
	}
}

func TestPrivateWorktreeBlocksIntegrationBeforeGitWrites(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(filepath.Join(t.TempDir(), "lcr.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	svc := New(config.Default(), st, events.NewBus(), nil)
	path := t.TempDir()
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: path, WorktreeKind: model.WorktreeKindLinked, PresentOnDisk: true, InScope: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetWorktreePrivate(ctx, path, true); err != nil {
		t.Fatal(err)
	}
	_, mergeErr := svc.MergeWorktreeBack(ctx, path)
	_, commitMergeErr := svc.CommitAndMergeWorktreeBack(ctx, path)
	_, pushErr := svc.PushProject(ctx, path)
	_, finishErr := svc.ApplyCommit(ctx, CommitPreview{ProjectPath: path, Message: "test", CanPush: true}, true, nil)
	for i, err := range []error{mergeErr, commitMergeErr, pushErr, finishErr} {
		if !errors.Is(err, ErrPrivateWorktree) {
			t.Errorf("action %d: %v", i, err)
		}
	}
	p, err := st.GetTrackedProjectSummary(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, reason, ok := EvaluateStaleWorktreeCleanupCandidate(p, time.Now()); ok || !strings.Contains(reason, "private") {
		t.Fatal(reason)
	}
	if err := st.SetWorktreePrivate(ctx, path, false); err != nil {
		t.Fatal(err)
	}
	if err := svc.checkWorktreePush(ctx, path); err != nil {
		t.Fatal(err)
	}
}
