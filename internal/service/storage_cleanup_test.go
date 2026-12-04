package service

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/projectrun"
	"lcroom/internal/sessionclassify"
	"lcroom/internal/store"
)

func TestStorageCleanupUnderPressure(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("live process verification needs lsof")
	}
	ctx := t.Context()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(dir, "repo")
	checkout := filepath.Join(dir, "worktree")
	initGitRepo(t, repo)
	writeTestFile(t, filepath.Join(repo, ".gitignore"), "/_artifacts/\n/clone/\n/tracked/\n", 0o600)
	writeTestFile(t, filepath.Join(repo, "tracked", "source"), "tracked work", 0o600)
	runGit(t, repo, "git", "add", ".gitignore")
	runGit(t, repo, "git", "add", "-f", "tracked/source")
	runGit(t, repo, "git", "commit", "-m", "ignore output and keep source")
	runGit(t, repo, "git", "worktree", "add", "-b", "finished", checkout)
	output := filepath.Join(checkout, "_artifacts", "old-build", "build.dat")
	notes := filepath.Join(checkout, "_artifacts", "keep", "personal.txt")
	nested := filepath.Join(checkout, "clone", ".git")
	tracked := filepath.Join(checkout, "tracked", "source")
	writeTestFile(t, output, "generated", 0o600)
	writeTestFile(t, notes, "keep", 0o600)
	writeTestFile(t, nested, "gitdir: /unknown", 0o600)
	if err := os.Symlink(notes, filepath.Join(filepath.Dir(output), "link")); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dir, "state.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	old := now.Add(-2 * time.Hour).Truncate(time.Second)
	state := model.ProjectState{
		Path: checkout, Name: "worktree", LastActivity: old, PresentOnDisk: true, InScope: true,
		WorktreeKind: model.WorktreeKindLinked, WorktreeRootPath: repo, WorktreeInitialBranch: "finished",
		WorktreeMergeStatus: model.WorktreeMergeStatusMerged, WorktreeParentBranch: "master", RepoBranch: "finished",
		UpdatedAt: old,
		Sessions: []model.SessionEvidence{{
			SessionID: "finished-session", ProjectPath: checkout, Format: "modern", SnapshotHash: "finished-hash",
			SessionFile: filepath.Join(dir, "finished-session.jsonl"),
			StartedAt:   old, LastEventAt: old, LatestTurnStateKnown: true, LatestTurnCompleted: true,
		}},
	}
	if err := st.UpsertProjectState(ctx, state); err != nil {
		t.Fatal(err)
	}
	classification, ok := sessionclassify.BuildClassificationRequest(state)
	if !ok {
		t.Fatal("could not build completion evidence")
	}
	if queued, err := st.QueueSessionClassification(ctx, classification, time.Minute); !queued || err != nil {
		t.Fatalf("queue completion: %v, %v", queued, err)
	}
	classification, err = st.ClaimNextPendingSessionClassification(ctx, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	classification.Category = model.SessionCategoryCompleted
	classification.Summary = "Finished work"
	if err := st.CompleteSessionClassification(ctx, classification); err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.DataDir = dir
	cfg.DBPath = filepath.Join(dir, "state.sqlite")
	cfg.IncludePaths = []string{dir}
	svc := New(cfg, st, events.NewBus(), nil)
	svc.SetSessionClassifier(nil)
	var engineers []codexapp.Snapshot
	svc.ConfigureAgentTaskRepositoryHost(func() []codexapp.Snapshot { return engineers }, func() []projectrun.Snapshot { return nil })
	active := make(map[uint64]bool)
	var available uint64 = 10 * gib
	space := func(string) (DiskSpace, error) {
		return DiskSpace{Available: available, Low: 40 * gib, Target: 60 * gib}, nil
	}
	assertExists := func(path string) {
		t.Helper()
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("expected to keep %s: %v", path, err)
		}
	}
	if issue := svc.reclaimWorktreeOutputs(ctx, active, space); !strings.Contains(issue, "No operator-approved") {
		t.Fatalf("without policy: %s", issue)
	}
	assertExists(output)
	repoJSON, err := json.Marshal(repo)
	if err != nil {
		t.Fatal(err)
	}
	policy := filepath.Join(dir, "storage-cleanup.toml")
	writeTestFile(t, policy, "[[worktree_outputs]]\nrepository = "+string(repoJSON)+"\ndirectories = [\"_artifacts/old-build\", \"clone\", \"tracked\"]\n", 0o600)
	available = 61 * gib
	if issue := svc.reclaimWorktreeOutputs(ctx, active, space); issue != "" {
		t.Fatalf("with free space: %s", issue)
	}
	assertExists(output)

	available = 10 * gib
	engineers = []codexapp.Snapshot{{ProjectPath: checkout, Busy: true}}
	if issue := svc.reclaimWorktreeOutputs(ctx, active, space); !strings.Contains(issue, "active engineer") {
		t.Fatalf("active engineer: %s", issue)
	}
	assertExists(output)
	engineers = nil

	runGit(t, repo, "git", "worktree", "lock", checkout)
	if issue := svc.reclaimWorktreeOutputs(ctx, active, space); !strings.Contains(issue, "registration is locked") {
		t.Fatalf("locked checkout: %s", issue)
	}
	assertExists(output)
	runGit(t, repo, "git", "worktree", "unlock", checkout)

	issue := svc.reclaimWorktreeOutputs(ctx, active, space)
	if !strings.Contains(issue, "protected Git metadata") || !strings.Contains(issue, "tracked paths") {
		t.Fatalf("expected details for protected outputs: %s", issue)
	}
	if _, err := os.Stat(filepath.Dir(output)); !os.IsNotExist(err) {
		t.Fatalf("approved output directory still present: %v", err)
	}
	assertExists(notes)
	assertExists(nested)
	assertExists(tracked)
	assertExists(filepath.Join(checkout, ".git"))
	if branch := strings.TrimSpace(gitOutput(t, checkout, "git", "branch", "--show-current")); branch != "finished" {
		t.Fatalf("branch changed: %q", branch)
	}
}

func TestStorageCleanupPolicyRejectsUnsafeDirectories(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"..", ".", ".Git", "build/../child", "build/.git/child", "/tmp", "build*"} {
		writeTestFile(t, filepath.Join(dir, "storage-cleanup.toml"), "[[worktree_outputs]]\nrepository = \"/home/dev/repo\"\ndirectories = [\""+name+"\"]\n", 0o600)
		if _, err := loadStorageCleanupPolicy(dir); err == nil {
			t.Fatalf("accepted %q as a disposable directory", name)
		}
	}
}
