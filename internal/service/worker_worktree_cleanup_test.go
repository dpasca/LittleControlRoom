package service

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/projectrun"
)

func TestWorkerWorktreeCleanupRevalidatesBeforeRemoving(t *testing.T) {
	if _, err := exec.LookPath("lsof"); err != nil {
		t.Skip("live process verification needs lsof")
	}
	f := newRemovalFixture(t, nil)
	f.svc.ConfigureAgentTaskRepositoryHost(func() []codexapp.Snapshot { return nil }, func() []projectrun.Snapshot { return nil })
	now := time.Now().Add(48 * time.Hour)
	task, err := f.st.CreateAgentTask(t.Context(), model.CreateAgentTaskInput{
		Title: "accepted fixture", Kind: model.AgentTaskKindAgent, Status: model.AgentTaskStatusCompleted,
		WorkspacePath: f.other, OriginProjectPath: f.root,
		Repository: model.AgentTaskRepository{Isolated: true, Root: f.other, State: "released", BaseBranch: "live"},
		Workflow: model.AgentTaskWorkflow{Enabled: true, Phase: "completed",
			Result: &model.AgentTaskResult{Revision: 1},
			Review: &model.AgentTaskReview{Revision: 1, Decision: "accept"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	audit, err := f.svc.AuditWorkerWorktreeCleanup(t.Context(), now)
	if err != nil || len(audit.Candidates) != 1 || audit.Candidates[0].SkipReason != "" {
		t.Fatalf("worker audit: %+v, %v", audit, err)
	}
	reviewed := audit.Candidates[0]
	assertSkip := func(item StaleWorktreeCleanupCandidate, loaded bool, reason string) {
		t.Helper()
		err := f.svc.RemoveReviewedWorkerWorktree(t.Context(), item, now, func() bool { return loaded })
		var skipped *WorkerCleanupSkippedError
		if !errors.As(err, &skipped) || !strings.Contains(skipped.Reason, reason) {
			t.Fatalf("wanted skip containing %q, got %v", reason, err)
		}
		if _, err := os.Stat(f.other); err != nil {
			t.Fatalf("protected checkout: %v", err)
		}
	}
	evidence := filepath.Join(f.other, "_artifacts", "keep.txt")
	writeTestFile(t, evidence, "ignored evidence", 0600)
	assertSkip(reviewed, false, "ignored")
	if err := os.Remove(evidence); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(evidence)); err != nil {
		t.Fatal(err)
	}
	assertSkip(reviewed, true, "loaded")
	stale := reviewed
	stale.WorkerRevision++
	assertSkip(stale, false, "identity changed")

	// A separately proposed deletion must stay pending, even after an earlier
	// batch review. It cannot borrow that review's authority.
	args, err := json.Marshal(control.WorktreeRemoveInput{WorktreePath: f.other})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.st.CreateControlOperation(t.Context(), control.Operation{
		ID: "fixture-remove", ProjectPath: f.root,
		Invocation: control.Invocation{Capability: control.CapabilityWorktreeRemove, Args: args},
	})
	if err != nil {
		t.Fatal(err)
	}
	assertSkip(reviewed, false, "pending")

	followUp, err := f.st.GetAgentTask(t.Context(), task.ID)
	if err != nil || followUp.Status != model.AgentTaskStatusCompleted {
		t.Fatalf("task changed on skipped cleanup: %+v, %v", followUp, err)
	}
	if _, err := f.st.UpdateControlOperationStatus(t.Context(), "fixture-remove", control.OperationCanceled, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RemoveReviewedWorkerWorktree(t.Context(), reviewed, now, func() bool { return false }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.other); !os.IsNotExist(err) {
		t.Fatalf("fixture checkout still present: %v", err)
	}
	if got := strings.TrimSpace(gitOutput(t, f.root, "git", "rev-parse", "refs/heads/live")); got != reviewed.WorkerHead {
		t.Fatalf("worker branch changed: %s", got)
	}
	if _, err := os.Stat(f.path); err != nil {
		t.Fatalf("unselected fixture checkout: %v", err)
	}
}

func TestWorkerWorktreeCleanupRejectsIndependentTipAndSubmodules(t *testing.T) {
	f := newRemovalFixture(t, nil)
	f.svc.ConfigureAgentTaskRepositoryHost(func() []codexapp.Snapshot { return nil }, func() []projectrun.Snapshot { return nil })
	now := time.Now().Add(48 * time.Hour)
	worker := model.AgentTask{
		ID: "fixture", Kind: model.AgentTaskKindAgent, Status: model.AgentTaskStatusCompleted,
		LastTouchedAt: now.Add(-48 * time.Hour), WorkspacePath: f.other,
		Repository: model.AgentTaskRepository{Isolated: true, Root: f.other, State: "released", BaseBranch: "live"},
		Workflow: model.AgentTaskWorkflow{Enabled: true, Phase: "completed",
			Result: &model.AgentTaskResult{Revision: 1},
			Review: &model.AgentTaskReview{Revision: 1, Decision: "accept"}},
	}
	runGit(t, f.other, "git", "commit", "--allow-empty", "-m", "independent work")
	if got := f.svc.inspectWorkerWorktreeCleanup(t.Context(), worker, nil, now); !strings.Contains(got.SkipReason, "not verified as integrated") {
		t.Fatalf("independent tip: %+v", got)
	}
	runGit(t, f.other, "git", "update-index", "--add", "--cacheinfo", "160000,"+f.commit+",module")
	if got := workerCleanupGitContents(t.Context(), f.other); !strings.Contains(got, "submodule") {
		t.Fatalf("gitlink skip: %q", got)
	}
}
