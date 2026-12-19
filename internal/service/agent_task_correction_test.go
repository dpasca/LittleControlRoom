package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lcroom/internal/codexapp"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/projectrun"
)

// correctionFixture drives one structured worker run to a released handoff so
// tests can exercise reacquisition over the exact reviewed dirty checkout.
type correctionFixture struct {
	svc      *Service
	task     model.AgentTask
	root     string
	snapshot codexapp.Snapshot
}

func newCorrectionFixture(t *testing.T) *correctionFixture {
	t.Helper()
	return newCorrectionFixtureWith(t, nil)
}

// newCorrectionFixtureWith lets a test commit extra caller state (for example a
// submodule) before the task worktree is created from the caller's HEAD.
func newCorrectionFixtureWith(t *testing.T, prepare func(root string)) *correctionFixture {
	t.Helper()
	svc, _, root := repositoryTestFixture(t)
	if prepare != nil {
		prepare(root)
	}
	ctx := t.Context()
	task, err := svc.CreateAgentTask(ctx, model.CreateAgentTaskInput{Title: "typed worker", Provider: model.SessionSourceCodex, OriginProjectPath: root, OriginProvider: model.SessionSourceCodex, OriginSessionKey: "caller", OriginSessionID: "caller-thread", Repository: model.AgentTaskRepository{Write: true}, Workflow: model.AgentTaskWorkflow{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	fixture := &correctionFixture{svc: svc, task: task, root: root}
	fixture.snapshot = codexapp.Snapshot{ProjectPath: task.WorkspacePath, ThreadID: "worker-thread"}
	svc.ConfigureAgentTaskRepositoryHost(func() []codexapp.Snapshot { return []codexapp.Snapshot{fixture.snapshot} }, func() []projectrun.Snapshot { return nil })
	return fixture
}

// runWorker takes ownership, applies edits and submits one result revision.
func (f *correctionFixture) runWorker(t *testing.T, revision int64, edit func(), payload model.AgentTaskResultPayload) {
	t.Helper()
	ctx := t.Context()
	startRepositoryTurn(t, f.svc, f.task, "worker")
	task, err := f.svc.AttachAgentTaskEngineerSession(ctx, f.task.ID, model.SessionSourceCodex, "worker-thread")
	if err != nil {
		t.Fatal(err)
	}
	edit()
	actor := model.AgentTaskActor{ProjectPath: task.WorkspacePath, Provider: task.Provider, SessionKey: "worker"}
	task, err = f.svc.store.SubmitAgentTaskResult(ctx, actor, control.AgentTaskSubmitResultInput{TaskID: task.ID, RunID: revision, AgentTaskResultPayload: payload})
	if err != nil {
		t.Fatal(err)
	}
	if task, err = f.svc.settleStructuredTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	f.task = task
}

func (f *correctionFixture) review(t *testing.T, decision string) {
	t.Helper()
	actor := model.AgentTaskActor{ProjectPath: f.root, Provider: model.SessionSourceCodex, SessionKey: "caller"}
	task, err := f.svc.store.ReviewAgentTaskResult(t.Context(), actor, control.AgentTaskReviewResultInput{TaskID: f.task.ID, Revision: f.task.Workflow.RunID, Decision: decision, Summary: "reviewed independently"})
	if err != nil {
		t.Fatal(err)
	}
	f.task = task
}

func (f *correctionFixture) reload(t *testing.T) model.AgentTask {
	t.Helper()
	task, err := f.svc.GetAgentTask(t.Context(), f.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	f.task = task
	return task
}

func ready(summary string) model.AgentTaskResultPayload {
	return model.AgentTaskResultPayload{Outcome: "ready_for_review", Summary: summary}
}

func TestOperatorFollowUpContinuesIsolatedTaskAwaitingReview(t *testing.T) {
	f := newCorrectionFixture(t)
	file := filepath.Join(f.task.Repository.Root, "worker.txt")
	f.runWorker(t, 1, func() {
		if err := os.WriteFile(file, []byte("ready to test"), 0600); err != nil {
			t.Fatal(err)
		}
	}, ready("Ready for operator testing"))
	if f.task.Workflow.Phase != "awaiting_review" {
		t.Fatalf("expected pending review: %+v", f.task.Workflow)
	}
	// The operator can continue with staged edits and later manual fixes too.
	repositoryTestGit(t, f.task.Repository.Root, "add", "worker.txt")
	if err := os.WriteFile(file, []byte("manual adjustment"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := inspectTaskRepository(t.Context(), f.task.Repository.Root)
	if err != nil {
		t.Fatal(err)
	}
	// Ordinary agent messages must still respect the review boundary.
	if unlock, err := f.svc.BeginRepositoryTurn(f.task.WorkspacePath, "worker"); err == nil {
		unlock()
		t.Fatal("automated message bypassed review")
	}
	// A direct operator message may also come from a reopened conversation.
	unlock, err := f.svc.BeginOperatorRepositoryTurn(f.task.WorkspacePath, "reopened-worker")
	if err != nil {
		t.Fatal(err)
	}
	unlock()
	current := f.reload(t)
	if current.Repository.State != "held" || current.Repository.Error != "" ||
		current.Workflow.RunID != 2 || current.Workflow.Phase != "working" ||
		current.Workflow.WorkerKey != "reopened-worker" || current.Workflow.Result != nil || current.Workflow.Review != nil {
		t.Fatalf("follow-up did not start a fresh run: %+v", current)
	}
	if _, err := f.svc.GetAgentTaskResult(t.Context(), current.ID, 1); err != nil {
		t.Fatalf("lost previous result revision: %v", err)
	}
	after, err := inspectTaskRepository(t.Context(), f.task.Repository.Root)
	if err != nil || after.fingerprint != before.fingerprint {
		t.Fatalf("follow-up modified the checkout: before %+v, after %+v, err %v", before, after, err)
	}
}

func TestOperatorTaskHandoffPreservesEditsAndTransfersWorker(t *testing.T) {
	for _, held := range []bool{false, true} {
		t.Run(map[bool]string{false: "awaiting-review", true: "held"}[held], func(t *testing.T) {
			f := newCorrectionFixture(t)
			edit := func() {
				if err := os.WriteFile(filepath.Join(f.task.Repository.Root, "worker.txt"), []byte("keep this work"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if held {
				startRepositoryTurn(t, f.svc, f.task, "worker")
				if _, err := f.svc.AttachAgentTaskEngineerSession(t.Context(), f.task.ID, model.SessionSourceCodex, "worker-thread"); err != nil {
					t.Fatal(err)
				}
				edit()
			} else {
				f.runWorker(t, 1, edit, ready("Ready for testing"))
			}
			before, err := inspectTaskRepository(t.Context(), f.task.Repository.Root)
			if err != nil {
				t.Fatal(err)
			}
			source := codexapp.Snapshot{Provider: codexapp.ProviderCodex, ThreadID: "worker-thread", ControlSessionKey: "worker"}
			stale := source
			stale.ThreadID = "another-thread"
			if unlock, err := f.svc.BeginOperatorTaskHandoff(f.task.WorkspacePath, stale, model.SessionSourceClaudeCode, "replacement"); err == nil {
				unlock()
				t.Fatal("handoff accepted a stale source")
			}
			f.snapshot.Busy = true
			if unlock, err := f.svc.BeginOperatorTaskHandoff(f.task.WorkspacePath, source, model.SessionSourceClaudeCode, "replacement"); err == nil {
				unlock()
				t.Fatal("handoff replaced an active writer")
			}
			f.snapshot.Busy = false
			unlock, err := f.svc.BeginOperatorTaskHandoff(f.task.WorkspacePath, source, model.SessionSourceClaudeCode, "replacement")
			if err != nil {
				t.Fatal(err)
			}
			unlock()
			current := f.reload(t)
			if current.Provider != model.SessionSourceClaudeCode || current.SessionID != "" || current.Repository.SessionKey != "replacement" ||
				current.Repository.State != "held" || current.Workflow.WorkerKey != "replacement" || current.Workflow.RunID != 2 {
				t.Fatalf("worker binding did not transfer: %+v", current)
			}
			current, err = f.svc.AttachAgentTaskEngineerSession(t.Context(), current.ID, model.SessionSourceClaudeCode, "replacement-thread")
			if err != nil || current.SessionID != "replacement-thread" {
				t.Fatalf("replacement did not attach: %+v, %v", current, err)
			}
			after, err := inspectTaskRepository(t.Context(), current.Repository.Root)
			if err != nil || after.fingerprint != before.fingerprint {
				t.Fatalf("handoff changed checkout: %+v, %v", after, err)
			}
			if !held {
				if _, err := f.svc.GetAgentTaskResult(t.Context(), current.ID, 1); err != nil {
					t.Fatalf("previous result was lost: %v", err)
				}
			}
		})
	}
}

func TestUnfinishedWorkerResumesItsRecordedCheckout(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		t.Run(map[bool]string{false: "unclassified", true: "canceled"}[stopped], func(t *testing.T) {
			f := newCorrectionFixture(t)
			ctx := t.Context()
			startRepositoryTurn(t, f.svc, f.task, "worker")
			task, err := f.svc.AttachAgentTaskEngineerSession(ctx, f.task.ID, model.SessionSourceCodex, "worker-thread")
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(task.Repository.Root, "worker.txt")
			if err := os.WriteFile(file, []byte("unfinished work"), 0600); err != nil {
				t.Fatal(err)
			}
			if stopped {
				if err := f.svc.store.StopStructuredTask(ctx, task, false); err != nil {
					t.Fatal(err)
				}
				task, err = f.svc.GetAgentTask(ctx, task.ID)
				if err != nil {
					t.Fatal(err)
				}
			}
			task, err = f.svc.settleStructuredTask(ctx, task)
			if err != nil || !task.Workflow.Handoff || task.Repository.HandoffFingerprint == "" {
				t.Fatalf("unfinished handoff: %+v %v", task, err)
			}
			// A different worker must not adopt this task's unfinished edits.
			if unlock, err := f.svc.BeginRepositoryTurn(task.WorkspacePath, "other-worker"); err == nil {
				unlock()
				t.Fatal("another worker adopted unfinished edits")
			}
			// A changed file must not be silently incorporated into the handoff.
			if err := os.WriteFile(file, []byte("intervening edit"), 0600); err != nil {
				t.Fatal(err)
			}
			if unlock, err := f.svc.BeginRepositoryTurn(task.WorkspacePath, "worker"); err == nil {
				unlock()
				t.Fatal("accepted an altered handoff")
			}
			if err := os.WriteFile(file, []byte("unfinished work"), 0600); err != nil {
				t.Fatal(err)
			}
			startRepositoryTurn(t, f.svc, task, "worker")
			current := f.reload(t)
			if current.Repository.State != "held" || current.Workflow.RunID != 2 || current.Workflow.Phase != "working" {
				t.Fatalf("unfinished task did not resume: %+v", current)
			}
			if stopped && !current.Workflow.SupervisionRevoked {
				t.Fatal("resume restored revoked automatic supervision")
			}
			if data, err := os.ReadFile(file); err != nil || string(data) != "unfinished work" {
				t.Fatalf("worker edits changed: %q %v", data, err)
			}
		})
	}
}

func TestUnfinishedWorkerRequiresHandoffEvidence(t *testing.T) {
	task := model.AgentTask{Workflow: model.AgentTaskWorkflow{Enabled: true, Handoff: true, Phase: "canceled", WorkerKey: "worker"}}
	if err := dirtyTaskBoundary(task, "worker", "observed"); err == nil {
		t.Fatal("accepted an unfinished run without a handoff fingerprint")
	}
	task.Repository.HandoffFingerprint = "observed"
	task.Workflow.Handoff = false
	if err := dirtyTaskBoundary(task, "worker", "observed"); err == nil {
		t.Fatal("accepted an unfinished run without a completed handoff")
	}
}

func TestHeldTaskReopensOnlyItsExactWorkerIdentity(t *testing.T) {
	f := newCorrectionFixture(t)
	ctx := t.Context()
	startRepositoryTurn(t, f.svc, f.task, "original-control-key")
	task, err := f.svc.AttachAgentTaskEngineerSession(ctx, f.task.ID, model.SessionSourceCodex, "worker-thread")
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(task.Repository.Root, "worker.txt")
	if err := os.WriteFile(file, []byte("unfinished"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path     string
		provider model.SessionSource
		thread   string
		want     string
	}{
		{task.WorkspacePath, model.SessionSourceCodex, "worker-thread", "original-control-key"},
		{task.WorkspacePath, model.SessionSourceCodex, "other-thread", ""},
		{task.WorkspacePath, model.SessionSourceClaudeCode, "worker-thread", ""},
		{f.root, model.SessionSourceCodex, "worker-thread", ""},
	} {
		key, err := f.svc.TaskResumeControlKey(ctx, tc.path, tc.provider, tc.thread)
		if err != nil || key != tc.want {
			t.Fatalf("resume key for %q/%q/%q = %q, %v; want %q", tc.path, tc.provider, tc.thread, key, err, tc.want)
		}
	}
	f.snapshot.Busy = true
	if unlock, err := f.svc.BeginRepositoryTurn(task.WorkspacePath, "worker-thread"); err == nil {
		unlock()
		t.Fatal("unbound new key adopted the active worker's held lease")
	}
	f.snapshot.Busy = false
	startRepositoryTurn(t, f.svc, task, "original-control-key")
	current := f.reload(t)
	if current.Repository.SessionKey != "original-control-key" || current.Repository.Error != "" || current.Workflow.RunID != 2 || current.Workflow.WorkerKey != "original-control-key" {
		t.Fatalf("reopened worker lost its lease or run identity: %+v", current)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "unfinished" {
		t.Fatalf("reopening changed the edits: %q %v", data, err)
	}
}

// The loop the product needs: a rejected result is corrected in place, on the
// exact edits the caller reviewed, and the next revision is accepted.
func TestCorrectionRunContinuesOnReviewedDirtyCheckout(t *testing.T) {
	f := newCorrectionFixture(t)
	ctx := t.Context()
	worker := filepath.Join(f.task.Repository.Root, "worker.txt")
	f.runWorker(t, 1, func() {
		if err := os.WriteFile(worker, []byte("incomplete"), 0600); err != nil {
			t.Fatal(err)
		}
	}, ready("Added worker.txt"))
	if f.task.Workflow.Phase != "awaiting_review" || f.task.Repository.HandoffFingerprint == "" {
		t.Fatalf("bad handoff: %+v %+v", f.task.Workflow, f.task.Repository)
	}
	f.review(t, "changes_requested")
	if f.task.Workflow.Phase != "changes_requested" {
		t.Fatalf("review phase: %+v", f.task.Workflow)
	}

	f.runWorker(t, 2, func() {
		data, err := os.ReadFile(worker)
		if err != nil || string(data) != "incomplete" {
			t.Fatalf("correction lost the reviewed edits: %q %v", data, err)
		}
		if err := os.WriteFile(worker, []byte("incomplete, then corrected"), 0600); err != nil {
			t.Fatal(err)
		}
	}, ready("Corrected worker.txt"))

	if f.task.Workflow.RunID != 2 || f.task.Workflow.Phase != "awaiting_review" {
		t.Fatalf("correction did not open revision 2: %+v", f.task.Workflow)
	}
	if f.task.Repository.State == "held" {
		t.Fatalf("correction did not release ownership: %+v", f.task.Repository)
	}
	f.review(t, "accept")
	if f.task.Workflow.Phase != "completed" || f.task.Status != model.AgentTaskStatusCompleted {
		t.Fatalf("acceptance: %+v %s", f.task.Workflow, f.task.Status)
	}
	history, err := f.svc.GetAgentTaskResult(ctx, f.task.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if history["caller_review"].(model.AgentTaskReview).Decision != "changes_requested" {
		t.Fatal("lost the rejected revision")
	}
	data, _ := os.ReadFile(worker)
	if string(data) != "incomplete, then corrected" {
		t.Fatalf("final content: %q", data)
	}
}

func TestCorrectionRunContinuesWithLargeUntrackedFile(t *testing.T) {
	f := newCorrectionFixture(t)
	const assetSize = 41 << 20
	asset := filepath.Join(f.task.Repository.Root, "asset.bin")
	f.runWorker(t, 1, func() {
		file, err := os.Create(asset)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if err := file.Truncate(assetSize); err != nil {
			t.Fatal(err)
		}
	}, ready("Added asset.bin"))
	first := f.task.Repository.HandoffFingerprint
	if first == "" || f.task.Repository.Error != "" {
		t.Fatalf("large asset handoff failed: %+v", f.task.Repository)
	}
	f.review(t, "changes_requested")

	f.runWorker(t, 2, func() {
		file, err := os.OpenFile(asset, os.O_WRONLY, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer file.Close()
		if _, err := file.WriteAt([]byte{1}, assetSize-1); err != nil {
			t.Fatal(err)
		}
	}, ready("Corrected asset.bin"))
	second := f.task.Repository.HandoffFingerprint
	if second == "" || second == first || f.task.Repository.Error != "" {
		t.Fatalf("correction did not fingerprint the changed last byte: %+v", f.task.Repository)
	}
}

// An edit that arrives between review and correction is not silently adopted.
func TestCorrectionRejectsUnreviewedInterveningChanges(t *testing.T) {
	f := newCorrectionFixture(t)
	f.runWorker(t, 1, func() {
		os.WriteFile(filepath.Join(f.task.Repository.Root, "worker.txt"), []byte("incomplete"), 0600)
	}, ready("Added worker.txt"))
	f.review(t, "changes_requested")

	stray := filepath.Join(f.task.Repository.Root, "elsewhere.txt")
	if err := os.WriteFile(stray, []byte("unrelated human edit"), 0600); err != nil {
		t.Fatal(err)
	}
	if unlock, err := f.svc.BeginRepositoryTurn(f.task.WorkspacePath, "worker"); err == nil {
		unlock()
		t.Fatal("adopted an unreviewed dirty baseline")
	}
	current := f.reload(t)
	if current.Repository.State != "blocked" || current.Repository.Error == "" {
		t.Fatalf("failure not visible: %+v", current.Repository)
	}
	if data, _ := os.ReadFile(stray); string(data) != "unrelated human edit" {
		t.Fatalf("intervening edit was not preserved: %q", data)
	}
	if data, _ := os.ReadFile(filepath.Join(f.task.Repository.Root, "worker.txt")); string(data) != "incomplete" {
		t.Fatalf("worker edit was not preserved: %q", data)
	}
	leases, err := f.svc.Store().AgentTaskRepositoryLeases(t.Context())
	if err != nil || len(leases) != 0 {
		t.Fatalf("unexpected leases: %+v %v", leases, err)
	}
}

// The caller's own fixes become a boundary only through an explicit capture.
func TestCaptureCorrectionBaselineAdmitsCallerFixes(t *testing.T) {
	f := newCorrectionFixture(t)
	ctx := t.Context()
	f.runWorker(t, 1, func() {
		os.WriteFile(filepath.Join(f.task.Repository.Root, "worker.txt"), []byte("incomplete"), 0600)
	}, ready("Added worker.txt"))

	if _, err := f.svc.CaptureAgentTaskCorrectionBaseline(ctx, f.task.ID); err == nil {
		t.Fatal("captured a boundary before any changes_requested review")
	}
	f.review(t, "changes_requested")

	fix := filepath.Join(f.task.Repository.Root, "caller_fix.txt")
	if err := os.WriteFile(fix, []byte("caller fix"), 0600); err != nil {
		t.Fatal(err)
	}
	if unlock, err := f.svc.BeginRepositoryTurn(f.task.WorkspacePath, "worker"); err == nil {
		unlock()
		t.Fatal("adopted caller fixes without a capture")
	}
	task, err := f.svc.CaptureAgentTaskCorrectionBaseline(ctx, f.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if task.Repository.CorrectionBaseline == "" || task.Repository.CorrectionRevision != 1 {
		t.Fatalf("baseline not recorded: %+v", task.Repository)
	}
	f.task = task
	if data, _ := os.ReadFile(fix); string(data) != "caller fix" {
		t.Fatal("capture modified the checkout")
	}
	f.runWorker(t, 2, func() {}, ready("Reviewed caller fix"))
	if f.task.Workflow.RunID != 2 {
		t.Fatalf("correction did not run: %+v", f.task.Workflow)
	}
}

// A boundary cannot be replayed once its run has moved on.
func TestCorrectionBaselineDoesNotSurviveItsRevision(t *testing.T) {
	f := newCorrectionFixture(t)
	ctx := t.Context()
	f.runWorker(t, 1, func() {
		os.WriteFile(filepath.Join(f.task.Repository.Root, "worker.txt"), []byte("incomplete"), 0600)
	}, ready("Added worker.txt"))
	f.review(t, "changes_requested")
	if _, err := f.svc.CaptureAgentTaskCorrectionBaseline(ctx, f.task.ID); err != nil {
		t.Fatal(err)
	}
	f.reload(t)
	captured := f.task.Repository.CorrectionBaseline

	f.runWorker(t, 2, func() {
		os.WriteFile(filepath.Join(f.task.Repository.Root, "worker.txt"), []byte("still incomplete"), 0600)
	}, ready("Second attempt"))
	current := f.reload(t)
	if current.Repository.CorrectionBaseline != captured || current.Repository.CorrectionRevision != 1 {
		t.Fatalf("stale boundary was rewritten: %+v", current.Repository)
	}
	// Revision 2 is awaiting review, so no correction is authorized at all.
	if unlock, err := f.svc.BeginRepositoryTurn(f.task.WorkspacePath, "worker"); err == nil {
		unlock()
		t.Fatal("replayed a stale correction boundary")
	}
}

// Acceptance is terminal for ownership: it never authorizes another dirty run.
func TestAcceptedResultDoesNotAuthorizeCorrection(t *testing.T) {
	f := newCorrectionFixture(t)
	f.runWorker(t, 1, func() {
		os.WriteFile(filepath.Join(f.task.Repository.Root, "worker.txt"), []byte("good enough"), 0600)
	}, ready("Added worker.txt"))
	f.review(t, "accept")
	if _, err := f.svc.CaptureAgentTaskCorrectionBaseline(t.Context(), f.task.ID); err == nil {
		t.Fatal("captured a boundary for an accepted result")
	}
	if unlock, err := f.svc.BeginRepositoryTurn(f.task.WorkspacePath, "worker"); err == nil {
		unlock()
		t.Fatal("accepted result authorized a dirty run")
	}
}

// Capture is a read; it must not race a worker that still owns the checkout.
func TestCaptureCorrectionBaselineRefusesHeldOwnershipAndBusyWriters(t *testing.T) {
	f := newCorrectionFixture(t)
	ctx := t.Context()
	f.runWorker(t, 1, func() {
		os.WriteFile(filepath.Join(f.task.Repository.Root, "worker.txt"), []byte("incomplete"), 0600)
	}, ready("Added worker.txt"))
	f.review(t, "changes_requested")

	f.snapshot.Busy = true
	if _, err := f.svc.CaptureAgentTaskCorrectionBaseline(ctx, f.task.ID); err == nil {
		t.Fatal("captured a baseline under an active writer")
	}
	f.snapshot.Busy = false

	startRepositoryTurn(t, f.svc, f.task, "worker")
	if _, err := f.svc.CaptureAgentTaskCorrectionBaseline(ctx, f.task.ID); err == nil {
		t.Fatal("captured a baseline while ownership was held")
	}
	if current := f.reload(t); current.Repository.State != "held" {
		t.Fatalf("capture disturbed ownership: %+v", current.Repository)
	}
}

func TestSubmittedTaskExplainsItIsAwaitingReviewInsteadOfDirtyCheckout(t *testing.T) {
	task := model.AgentTask{ID: "agt_review", Workflow: model.AgentTaskWorkflow{Enabled: true, Handoff: true, RunID: 3, Phase: "awaiting_review", WorkerKey: "worker",
		Result: &model.AgentTaskResult{AgentTaskResultPayload: model.AgentTaskResultPayload{Outcome: "ready_for_review"}}}}
	err := dirtyTaskBoundary(task, "worker", "observed")
	if err == nil || !strings.Contains(err.Error(), "awaiting review") || !strings.Contains(err.Error(), "agent_task.review_result") || !strings.Contains(err.Error(), "agent_task.continue") {
		t.Fatalf("unhelpful preflight error: %v", err)
	}
	task.Workflow.Review = &model.AgentTaskReview{Revision: 3, Decision: "accept"}
	if err := dirtyTaskBoundary(task, "worker", "observed"); err == nil || !strings.Contains(err.Error(), "accepted") {
		t.Fatalf("accepted task not explained: %v", err)
	}
}

func TestReviewedCorrectionAdmissionsUseTheReviewedGitBoundary(t *testing.T) {
	for _, cleanBeforeLaunch := range []bool{false, true} {
		name := "one-confirmation-for-three-runs"
		if cleanBeforeLaunch {
			name = "cleaned-checkout-is-refused"
		}
		t.Run(name, func(t *testing.T) {
			f := newCorrectionFixture(t)
			ctx := t.Context()
			st := f.svc.Store()
			saved := model.AgentTaskModelSelection{Provider: model.SessionSourceCodex, Model: "fixture-model", ReasoningEffort: "medium"}
			if _, err := st.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: f.task.ID, ModelSelection: &saved}); err != nil {
				t.Fatal(err)
			}
			f.reload(t)
			path := filepath.Join(f.task.WorkspacePath, "reviewed.txt")
			f.runWorker(t, 1, func() {
				if err := os.WriteFile(path, []byte("keep the reviewed edits"), 0600); err != nil {
					t.Fatal(err)
				}
			}, ready("Initial work"))
			f.review(t, "changes_requested")
			for n, id := range []string{"lcrop_reviewed_first", "lcrop_reviewed_second", "lcrop_reviewed_third"} {
				args, err := json.Marshal(control.AgentTaskContinueInput{TaskID: f.task.ID, Provider: control.ProviderCodex,
					SessionMode: control.SessionModeResumeOrNew, Prompt: "Address the recorded review"})
				if err != nil {
					t.Fatal(err)
				}
				_, err = st.CreateControlOperation(ctx, control.Operation{ID: id, ProjectPath: f.root, Provider: "codex",
					SessionKey: "caller", Source: "mcp", Invocation: control.Invocation{Capability: control.CapabilityAgentTaskContinue, Args: args}})
				if err != nil {
					t.Fatal(err)
				}
				op, ok, err := st.ClaimNextControlOperation(ctx)
				if err != nil || !ok || op.ID != id {
					t.Fatalf("claim: %s %v %v", op.ID, ok, err)
				}
				if n == 0 {
					preview, previewErr := st.ReviewedCorrectionPreview(ctx, op)
					if previewErr != nil || preview == "" {
						t.Fatalf("preview: %q %v", preview, previewErr)
					}
					op, err = st.ApproveReviewedCorrection(ctx, id, preview)
				} else {
					op, ok, err = st.ConfirmDelegationSupervision(ctx, id)
					if !ok {
						t.Fatalf("round %d asked again: %v", n, err)
					}
				}
				if err != nil || op.ConfirmationBy != control.ConfirmationReviewedCorrection {
					t.Fatalf("authorize: %v %s", err, op.ConfirmationBy)
				}
				if cleanBeforeLaunch {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				}
				unlock, err := f.svc.BeginConfirmedTaskTurn(f.reload(t), "worker", true, id)
				if cleanBeforeLaunch {
					if unlock != nil {
						unlock()
					}
					if err == nil || !strings.Contains(err.Error(), "no longer matches the approved correction baseline") {
						t.Fatalf("cleaned checkout admission: %v", err)
					}
					return
				}
				if err != nil {
					t.Fatal(err)
				}
				unlock()
				actor := model.AgentTaskActor{ProjectPath: f.task.WorkspacePath, Provider: f.task.Provider, SessionKey: "worker"}
				task, err := st.SubmitAgentTaskResult(ctx, actor, control.AgentTaskSubmitResultInput{
					TaskID: f.task.ID, RunID: int64(n + 2), AgentTaskResultPayload: ready("Completed one correction"),
				})
				if err != nil {
					t.Fatal(err)
				}
				f.task, err = f.svc.settleStructuredTask(ctx, task)
				if err != nil {
					t.Fatal(err)
				}
				f.review(t, "changes_requested")
			}
		})
	}
}

func TestAcceptedFollowUpBatchRejectsChangedGitAtAdmission(t *testing.T) {
	f := newCorrectionFixture(t)
	ctx := t.Context()
	svc, st := f.svc, f.svc.Store()
	second, err := svc.CreateAgentTask(ctx, model.CreateAgentTaskInput{Title: "second fixture", Provider: model.SessionSourceCodex,
		OriginProjectPath: f.root, OriginProvider: model.SessionSourceCodex, OriginSessionKey: "caller",
		Repository: model.AgentTaskRepository{Write: true}, Workflow: model.AgentTaskWorkflow{Enabled: true}})
	if err != nil {
		t.Fatal(err)
	}
	other := &correctionFixture{svc: svc, task: second, root: f.root,
		snapshot: codexapp.Snapshot{ProjectPath: second.WorkspacePath, ThreadID: "worker-thread"}}
	svc.ConfigureAgentTaskRepositoryHost(func() []codexapp.Snapshot { return []codexapp.Snapshot{f.snapshot, other.snapshot} },
		func() []projectrun.Snapshot { return nil })
	saved := model.AgentTaskModelSelection{Provider: model.SessionSourceCodex, Model: "fixture-model"}
	for _, fixture := range []*correctionFixture{f, other} {
		if _, err := st.UpdateAgentTask(ctx, model.UpdateAgentTaskInput{ID: fixture.task.ID, ModelSelection: &saved}); err != nil {
			t.Fatal(err)
		}
		fixture.reload(t)
		path := filepath.Join(fixture.task.WorkspacePath, "accepted.txt")
		fixture.runWorker(t, 1, func() {
			if err := os.WriteFile(path, []byte("accepted content"), 0600); err != nil {
				t.Fatal(err)
			}
		}, ready("Ready"))
		fixture.review(t, "accept")
	}
	const first = "lcrop_accepted_batch_a"
	const later = "lcrop_accepted_batch_b"
	for i, fixture := range []*correctionFixture{f, other} {
		payload, err := json.Marshal(control.AgentTaskContinueInput{TaskID: fixture.task.ID, Provider: control.ProviderCodex,
			SessionMode: control.SessionModeResumeOrNew, Prompt: "Work on the next local test for this worker"})
		if err != nil {
			t.Fatal(err)
		}
		id := []string{first, later}[i]
		if _, err := st.CreateControlOperation(ctx, control.Operation{ID: id, Source: "mcp", Provider: "codex",
			SessionKey: "caller", ProjectPath: f.root, Invocation: control.Invocation{Capability: control.CapabilityAgentTaskContinue, Args: payload}}); err != nil {
			t.Fatal(err)
		}
	}
	op, found, err := st.ClaimNextControlOperation(ctx)
	if err != nil || !found || op.ID != first {
		t.Fatalf("claim first: %s %v %v", op.ID, found, err)
	}
	preview, err := st.AcceptedFollowUpPreview(ctx, op)
	if err != nil || len(preview) != 2 {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	if err := st.ApproveAcceptedFollowUpPlan(ctx, first, preview); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := st.ConfirmAcceptedFollowUp(ctx, first); err != nil || !ok {
		t.Fatalf("first authorization: %v %v", ok, err)
	}
	unlock, err := svc.BeginConfirmedTaskTurn(f.reload(t), "worker", true, first)
	if err != nil {
		t.Fatal(err)
	}
	unlock()

	op, found, err = st.ClaimNextControlOperation(ctx)
	if err != nil || !found || op.ID != later {
		t.Fatalf("claim second: %s %v %v", op.ID, found, err)
	}
	if _, ok, err := st.ConfirmAcceptedFollowUp(ctx, later); err != nil || !ok {
		t.Fatalf("second authorization: %v %v", ok, err)
	}
	if err := os.Remove(filepath.Join(other.task.WorkspacePath, "accepted.txt")); err != nil {
		t.Fatal(err)
	}
	unlock, err = svc.BeginConfirmedTaskTurn(other.reload(t), "worker", true, later)
	if unlock != nil {
		unlock()
	}
	if err == nil || !strings.Contains(err.Error(), "no longer matches") {
		t.Fatalf("admission accepted changed Git state: %v", err)
	}
}
