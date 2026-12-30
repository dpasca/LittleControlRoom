package codexapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"lcroom/internal/claudecli"
	"lcroom/internal/codexcli"
)

func TestActiveWorkerCodexNeverFallsBackToStartingANewTurn(t *testing.T) {
	s := &appServerSession{}
	calls := 0
	s.rpcCallHook = func(_ context.Context, method string, args any) (json.RawMessage, error) {
		if method != "turn/steer" || args.(turnSteerParams).ExpectedTurnID != "first" {
			t.Fatalf("unexpected retarget or launch: %s", method)
		}
		calls++
		return nil, errors.New("no active turn to steer")
	}
	input := Submission{Text: "fixture", ActiveWorkerKey: "key", BeforeStart: func() error { return nil }}
	if err := s.submitBusyInput(t.Context(), "thread", "first", input, "", "", "", "", true); err == nil || calls != 1 {
		t.Fatal(err, calls)
	}
}

type fakeSession struct {
	projectPath    string
	snapshot       Snapshot
	submitted      []string
	closed         bool
	interrupted    bool
	waitClosedFn   func(*fakeSession, time.Duration) bool
	refreshCalls   int
	refreshFn      func(*fakeSession) error
	reconcileCalls int
	reconcileFn    func(*fakeSession) error
	stagedProvider string
	resumeIDs      map[string]struct{}
}

func (s *fakeSession) ProjectPath() string {
	return s.projectPath
}

func (s *fakeSession) Snapshot() Snapshot {
	snapshot := s.snapshot
	snapshot.ProjectPath = s.projectPath
	snapshot.Closed = s.closed || snapshot.Closed
	return snapshot
}

func (s *fakeSession) StateSnapshot() Snapshot {
	return s.Snapshot()
}

func (s *fakeSession) TryStateSnapshot() (Snapshot, bool) {
	return s.StateSnapshot(), true
}

func (s *fakeSession) TrySnapshot() (Snapshot, bool) {
	return s.Snapshot(), true
}

func (s *fakeSession) MatchesResumeID(resumeID string) bool {
	resumeID = strings.TrimSpace(resumeID)
	if resumeID == strings.TrimSpace(s.snapshot.ThreadID) {
		return true
	}
	_, ok := s.resumeIDs[resumeID]
	return ok
}

func (s *fakeSession) Submit(prompt string) error {
	s.submitted = append(s.submitted, prompt)
	return nil
}

func (s *fakeSession) SubmitInput(input Submission) error {
	s.submitted = append(s.submitted, input.TranscriptText())
	return nil
}

func (s *fakeSession) ShowStatus() error {
	return nil
}

func (s *fakeSession) ShowGoal() error {
	return nil
}

func (s *fakeSession) SetGoal(objective string, tokenBudget *int64) error {
	return nil
}

func (s *fakeSession) PauseGoal() error {
	return nil
}

func (s *fakeSession) ResumeGoal() error {
	return nil
}

func (s *fakeSession) ClearGoal() error {
	return nil
}

func (s *fakeSession) Compact() error {
	return nil
}

func (s *fakeSession) Review() error {
	return nil
}

func (s *fakeSession) ListModels() ([]ModelOption, error) {
	return nil, nil
}

func (s *fakeSession) StageModelOverride(model, reasoningEffort string) error {
	s.snapshot.PendingModel = model
	s.snapshot.PendingReasoning = reasoningEffort
	return nil
}

func (s *fakeSession) StageModelProviderOverride(provider, model, reasoningEffort string) error {
	s.stagedProvider = provider
	s.snapshot.PendingModel = model
	s.snapshot.PendingModelProvider = provider
	s.snapshot.PendingReasoning = reasoningEffort
	return nil
}

func (s *fakeSession) Interrupt() error {
	s.interrupted = true
	return nil
}

func (s *fakeSession) RespondApproval(decision ApprovalDecision) error {
	return nil
}

func (s *fakeSession) RespondToolInput(answers map[string][]string) error {
	return nil
}

func (s *fakeSession) RespondElicitation(decision ElicitationDecision, content json.RawMessage) error {
	return nil
}

func (s *fakeSession) Close() error {
	s.closed = true
	return nil
}

func (s *fakeSession) WaitClosed(timeout time.Duration) bool {
	if s.waitClosedFn != nil {
		return s.waitClosedFn(s, timeout)
	}
	return s.closed
}

func (s *fakeSession) RefreshBusyElsewhere() error {
	s.refreshCalls++
	if s.refreshFn != nil {
		return s.refreshFn(s)
	}
	return nil
}

func (s *fakeSession) ReconcileBusyState() error {
	s.reconcileCalls++
	if s.reconcileFn != nil {
		return s.reconcileFn(s)
	}
	return nil
}

func TestModelNamesEquivalent(t *testing.T) {
	tests := []struct {
		name     string
		provider Provider
		left     string
		right    string
		want     bool
	}{
		{
			name:     "exact Codex model",
			provider: ProviderCodex,
			left:     "gpt-5.6",
			right:    " GPT-5.6 ",
			want:     true,
		},
		{
			// Without Claude Code's catalog, "fable" may resolve to a newer version.
			name:     "Claude alias is not assumed to be a pinned version",
			provider: ProviderClaudeCode,
			left:     "claude-fable-5",
			right:    "fable",
			want:     false,
		},
		{
			name:     "Claude choices compare case-insensitively",
			provider: ProviderClaudeCode,
			left:     "OPUS",
			right:    "opus",
			want:     true,
		},
		{
			name:     "distinct Claude families",
			provider: ProviderClaudeCode,
			left:     "claude-fable-5",
			right:    "opus",
			want:     false,
		},
		{
			name:     "distinct concrete Claude versions",
			provider: ProviderClaudeCode,
			left:     "claude-sonnet-4-5",
			right:    "claude-sonnet-4-6",
			want:     false,
		},
		{
			name:     "Claude names under another provider",
			provider: ProviderOpenCode,
			left:     "claude-fable-5",
			right:    "fable",
			want:     false,
		},
		{
			name:     "blank names are unknown",
			provider: ProviderClaudeCode,
			left:     "",
			right:    "",
			want:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ModelNamesEquivalent(tt.provider, tt.left, tt.right); got != tt.want {
				t.Fatalf("ModelNamesEquivalent(%q, %q, %q) = %t, want %t", tt.provider, tt.left, tt.right, got, tt.want)
			}
		})
	}
}

func TestTokenUsageSnapshotEstimatedContextUsesLastTurnPromptAndVisibleOutput(t *testing.T) {
	usage := &TokenUsageSnapshot{
		Last: TokenUsageBreakdown{
			InputTokens:           10000,
			OutputTokens:          2345,
			ReasoningOutputTokens: 345,
			TotalTokens:           12345,
		},
		Total: TokenUsageBreakdown{
			InputTokens: 999999,
			TotalTokens: 999999,
		},
		ModelContextWindow: 200000,
	}

	if got := usage.EstimatedContextTokens(); got != 12000 {
		t.Fatalf("EstimatedContextTokens() = %d, want 12000", got)
	}
	if got := usage.ContextLeftTokens(); got != 188000 {
		t.Fatalf("ContextLeftTokens() = %d, want 188000", got)
	}
	if got := usage.ContextLeftPercent(); got != 94 {
		t.Fatalf("ContextLeftPercent() = %d, want 94", got)
	}
}

func TestTokenUsageSnapshotEstimatedContextFallsBackWhenLastTurnMissing(t *testing.T) {
	usage := &TokenUsageSnapshot{
		Total: TokenUsageBreakdown{
			InputTokens:           12000,
			OutputTokens:          2500,
			ReasoningOutputTokens: 500,
		},
		ModelContextWindow: 200000,
	}

	if got := usage.EstimatedContextTokens(); got != 14000 {
		t.Fatalf("EstimatedContextTokens() = %d, want 14000", got)
	}
	if got := usage.ContextLeftPercent(); got != 93 {
		t.Fatalf("ContextLeftPercent() = %d, want 93", got)
	}
}

func TestTokenUsageSnapshotPrefersProviderReportedContextTokens(t *testing.T) {
	usage := &TokenUsageSnapshot{
		Last: TokenUsageBreakdown{
			InputTokens:  100,
			OutputTokens: 20,
		},
		ContextTokens:      650914,
		ModelContextWindow: 1000000,
	}

	if got, want := usage.EstimatedContextTokens(), int64(650914); got != want {
		t.Fatalf("EstimatedContextTokens() = %d, want %d", got, want)
	}
	if got, want := usage.ContextLeftPercent(), 35; got != want {
		t.Fatalf("ContextLeftPercent() = %d, want %d", got, want)
	}
}

func TestManagerOpenReusesExistingSessionAndSubmitsPrompt(t *testing.T) {
	var created []*fakeSession

	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		session := &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Started: true,
				Preset:  req.Preset,
			},
		}
		created = append(created, session)
		return session, nil
	})

	first, reused, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	})
	if err != nil {
		t.Fatalf("first Open() error = %v", err)
	}
	if reused {
		t.Fatalf("first Open() reused = true, want false")
	}
	if provider, ok := manager.SessionProvider("/tmp/demo"); !ok || provider != ProviderCodex {
		t.Fatalf("SessionProvider() = (%q, %v), want Codex after first open", provider, ok)
	}

	second, reused, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
		Prompt:      "continue",
	})
	if err != nil {
		t.Fatalf("second Open() error = %v", err)
	}
	if !reused {
		t.Fatalf("second Open() reused = false, want true")
	}
	if first != second {
		t.Fatalf("Open() should reuse existing session")
	}
	if len(created) != 1 {
		t.Fatalf("factory create count = %d, want 1", len(created))
	}
	if got := created[0].submitted; len(got) != 1 || got[0] != "continue" {
		t.Fatalf("submitted prompts = %#v, want [\"continue\"]", got)
	}
}

func TestManagerOpenRefreshesBusyElsewhereSessionBeforeSubmittingPrompt(t *testing.T) {
	session := &fakeSession{
		projectPath: "/tmp/demo",
		snapshot: Snapshot{
			Started:      true,
			Preset:       codexcli.PresetYolo,
			Busy:         true,
			BusyExternal: true,
		},
		refreshFn: func(s *fakeSession) error {
			s.snapshot.Busy = false
			s.snapshot.BusyExternal = false
			s.snapshot.Status = "Embedded controls are live again"
			return nil
		},
	}

	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		return session, nil
	})

	if _, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	}); err != nil {
		t.Fatalf("first Open() error = %v", err)
	}

	if _, reused, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
		Prompt:      "continue",
	}); err != nil {
		t.Fatalf("second Open() error = %v", err)
	} else if !reused {
		t.Fatalf("second Open() reused = false, want true")
	}

	if session.refreshCalls != 1 {
		t.Fatalf("refresh calls = %d, want 1", session.refreshCalls)
	}
	if got := session.submitted; len(got) != 1 || got[0] != "continue" {
		t.Fatalf("submitted prompts = %#v, want [\"continue\"]", got)
	}
}

func TestManagerOpenSerializesConcurrentOpensForSameProject(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	created := []*fakeSession{}

	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		once.Do(func() { close(entered) })
		<-release
		session := &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Started: true,
				Preset:  req.Preset,
			},
		}
		created = append(created, session)
		return session, nil
	})

	type openResult struct {
		session Session
		reused  bool
		err     error
	}

	firstDone := make(chan openResult, 1)
	go func() {
		session, reused, err := manager.Open(LaunchRequest{
			ProjectPath: "/tmp/demo",
			Preset:      codexcli.PresetYolo,
		})
		firstDone <- openResult{session: session, reused: reused, err: err}
	}()

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first open never entered session creation")
	}

	secondDone := make(chan openResult, 1)
	go func() {
		session, reused, err := manager.Open(LaunchRequest{
			ProjectPath: "/tmp/demo",
			Preset:      codexcli.PresetYolo,
			Prompt:      "continue",
		})
		secondDone <- openResult{session: session, reused: reused, err: err}
	}()

	select {
	case result := <-secondDone:
		t.Fatalf("second open returned before the first finished creating the session: %+v", result)
	case <-time.After(150 * time.Millisecond):
	}

	close(release)

	var first openResult
	select {
	case first = <-firstDone:
	case <-time.After(2 * time.Second):
		t.Fatal("first open did not finish")
	}
	if first.err != nil {
		t.Fatalf("first Open() error = %v", first.err)
	}
	if first.reused {
		t.Fatal("first Open() reused = true, want false")
	}

	var second openResult
	select {
	case second = <-secondDone:
	case <-time.After(2 * time.Second):
		t.Fatal("second open did not finish")
	}
	if second.err != nil {
		t.Fatalf("second Open() error = %v", second.err)
	}
	if !second.reused {
		t.Fatal("second Open() reused = false, want true")
	}
	if first.session != second.session {
		t.Fatal("second open should reuse the session created by the first open")
	}
	if len(created) != 1 {
		t.Fatalf("factory create count = %d, want 1", len(created))
	}
	if got := created[0].submitted; len(got) != 1 || got[0] != "continue" {
		t.Fatalf("submitted prompts = %#v, want [\"continue\"]", got)
	}
}

func TestManagerOpenReusesExistingSessionAppliesPendingModelOverride(t *testing.T) {
	session := &fakeSession{
		projectPath: "/tmp/demo",
		snapshot: Snapshot{
			Started:         true,
			Preset:          codexcli.PresetYolo,
			Model:           "gpt-5",
			ReasoningEffort: "medium",
		},
	}

	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		return session, nil
	})

	if _, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	}); err != nil {
		t.Fatalf("first Open() error = %v", err)
	}

	if _, reused, err := manager.Open(LaunchRequest{
		ProjectPath:      "/tmp/demo",
		Preset:           codexcli.PresetYolo,
		PendingModel:     "gpt-5-codex",
		PendingReasoning: "high",
		Prompt:           "continue",
	}); err != nil {
		t.Fatalf("second Open() error = %v", err)
	} else if !reused {
		t.Fatalf("second Open() reused = false, want true")
	}

	if session.snapshot.PendingModel != "gpt-5-codex" || session.snapshot.PendingReasoning != "high" {
		t.Fatalf("pending override = (%q, %q), want (gpt-5-codex, high)", session.snapshot.PendingModel, session.snapshot.PendingReasoning)
	}
	if got := session.submitted; len(got) != 1 || got[0] != "continue" {
		t.Fatalf("submitted prompts = %#v, want [\"continue\"]", got)
	}
}

func TestManagerOpenReusesLCAgentSessionAppliesPendingModelProvider(t *testing.T) {
	session := &fakeSession{
		projectPath: "/tmp/demo-lcagent",
		snapshot: Snapshot{
			Provider:      ProviderLCAgent,
			Started:       true,
			Model:         "mimo-v2.5-pro",
			ModelProvider: "xiaomi",
		},
	}
	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		return session, nil
	})
	if _, _, err := manager.Open(LaunchRequest{
		Provider:        ProviderLCAgent,
		ProjectPath:     session.projectPath,
		LCAgentProvider: "xiaomi",
	}); err != nil {
		t.Fatalf("first Open() error = %v", err)
	}

	if _, reused, err := manager.Open(LaunchRequest{
		Provider:        ProviderLCAgent,
		ProjectPath:     session.projectPath,
		LCAgentProvider: "openrouter",
		PendingModel:    "moonshotai/kimi-k3",
		Prompt:          "continue",
	}); err != nil {
		t.Fatalf("second Open() error = %v", err)
	} else if !reused {
		t.Fatal("second Open() reused = false, want true")
	}

	if session.stagedProvider != "openrouter" ||
		session.snapshot.PendingModelProvider != "openrouter" ||
		session.snapshot.PendingModel != "moonshotai/kimi-k3" {
		t.Fatalf(
			"pending provider/model = %q/%q (staged %q), want openrouter/moonshotai/kimi-k3",
			session.snapshot.PendingModelProvider,
			session.snapshot.PendingModel,
			session.stagedProvider,
		)
	}
}

func TestManagerOpenForceNewReplacesExistingSession(t *testing.T) {
	var created []*fakeSession

	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		session := &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Started: true,
				Preset:  req.Preset,
			},
		}
		created = append(created, session)
		return session, nil
	})

	first, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	})
	if err != nil {
		t.Fatalf("first Open() error = %v", err)
	}

	second, reused, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
		ForceNew:    true,
	})
	if err != nil {
		t.Fatalf("second Open() error = %v", err)
	}
	if reused {
		t.Fatalf("second Open() reused = true, want false")
	}
	if first == second {
		t.Fatalf("Open() should replace the existing session on ForceNew")
	}
	if len(created) != 2 {
		t.Fatalf("factory create count = %d, want 2", len(created))
	}
	if !created[0].closed {
		t.Fatalf("original session should be closed when replaced")
	}
}

func TestManagerOpenParallelKeepsInteractiveSession(t *testing.T) {
	var created []*fakeSession

	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		session := &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Provider: req.Provider.Normalized(),
				Started:  true,
				Busy:     strings.TrimSpace(req.Prompt) != "",
				Preset:   req.Preset,
			},
		}
		created = append(created, session)
		return session, nil
	})

	interactive, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Provider:    ProviderCodex,
		Preset:      codexcli.PresetYolo,
	})
	if err != nil {
		t.Fatalf("interactive Open() error = %v", err)
	}

	background, reused, err := manager.OpenParallel(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Provider:    ProviderCodex,
		Preset:      codexcli.PresetYolo,
		ForceNew:    true,
		Prompt:      "resolve the conflicts",
	})
	if err != nil {
		t.Fatalf("OpenParallel() error = %v", err)
	}
	if reused {
		t.Fatal("OpenParallel() reused = true, want a fresh background session")
	}
	if background == interactive {
		t.Fatal("OpenParallel() returned the interactive session")
	}
	if interactive.Snapshot().Closed {
		t.Fatal("OpenParallel() closed the interactive session")
	}
	if got, ok := manager.Session("/tmp/demo"); !ok || got != interactive {
		t.Fatalf("Session() = (%#v, %v), want the original interactive session", got, ok)
	}
	if got, ok := manager.ParallelSession("/tmp/demo"); !ok || got != background {
		t.Fatalf("ParallelSession() = (%#v, %v), want the background session", got, ok)
	}
	if got := manager.Snapshots(); len(got) != 1 {
		t.Fatalf("Snapshots() count = %d, want only the interactive snapshot", len(got))
	}
	if got := manager.ParallelSnapshots(); len(got) != 1 {
		t.Fatalf("ParallelSnapshots() count = %d, want 1", len(got))
	}
}

func TestManagerOpenParallelReusesActiveBackgroundSession(t *testing.T) {
	var created []*fakeSession
	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		session := &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Provider: req.Provider.Normalized(),
				Started:  true,
				Busy:     true,
				Preset:   req.Preset,
			},
		}
		created = append(created, session)
		return session, nil
	})

	first, reused, err := manager.OpenParallel(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Provider:    ProviderCodex,
		ForceNew:    true,
		Prompt:      "resolve the conflicts",
	})
	if err != nil || reused {
		t.Fatalf("first OpenParallel() = (%#v, %v, %v), want fresh session", first, reused, err)
	}
	second, reused, err := manager.OpenParallel(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Provider:    ProviderCodex,
		ForceNew:    true,
		Prompt:      "resolve the conflicts again",
	})
	if err != nil {
		t.Fatalf("second OpenParallel() error = %v", err)
	}
	if !reused || second != first {
		t.Fatalf("second OpenParallel() = (%#v, %v), want the active first session", second, reused)
	}
	if len(created) != 1 {
		t.Fatalf("factory create count = %d, want 1", len(created))
	}
	if got := created[0].submitted; len(got) != 0 {
		t.Fatalf("active background session received duplicate prompts: %#v", got)
	}
}

func TestManagerOpenFailedReplacementKeepsClosedExistingSession(t *testing.T) {
	createCalls := 0

	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		createCalls++
		if createCalls == 1 {
			return &fakeSession{
				projectPath: req.ProjectPath,
				snapshot: Snapshot{
					Started: true,
					Preset:  req.Preset,
				},
			}, nil
		}
		return nil, fmt.Errorf("replacement failed")
	})

	first, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	})
	if err != nil {
		t.Fatalf("first Open() error = %v", err)
	}

	second, reused, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
		ForceNew:    true,
	})
	if err == nil {
		t.Fatalf("second Open() error = nil, want replacement failure")
	}
	if reused {
		t.Fatalf("second Open() reused = true, want false")
	}
	if second != nil {
		t.Fatalf("second Open() session = %#v, want nil on failure", second)
	}

	stored, ok := manager.Session("/tmp/demo")
	if !ok {
		t.Fatalf("manager.Session() lost the previous session after a failed replacement")
	}
	if stored != first {
		t.Fatalf("manager.Session() = %#v, want original session %#v", stored, first)
	}
	if !stored.Snapshot().Closed {
		t.Fatalf("stored snapshot should remain closed after the failed replacement")
	}
}

func TestManagerOpenReplacesSessionWhenResumeIDChanges(t *testing.T) {
	var created []*fakeSession

	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		session := &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Started:  true,
				Preset:   req.Preset,
				ThreadID: req.ResumeID,
			},
		}
		created = append(created, session)
		return session, nil
	})

	first, reused, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
		ResumeID:    "thread_a",
	})
	if err != nil {
		t.Fatalf("first Open() error = %v", err)
	}
	if reused {
		t.Fatalf("first Open() reused = true, want false")
	}

	second, reused, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
		ResumeID:    "thread_b",
	})
	if err != nil {
		t.Fatalf("second Open() error = %v", err)
	}
	if reused {
		t.Fatalf("second Open() reused = true, want false")
	}
	if first == second {
		t.Fatalf("Open() should replace the existing session when the resume target changes")
	}
	if len(created) != 2 {
		t.Fatalf("factory create count = %d, want 2", len(created))
	}
	if !created[0].closed {
		t.Fatalf("original session should be closed when the resume target changes")
	}
	if got := created[1].snapshot.ThreadID; got != "thread_b" {
		t.Fatalf("replacement thread id = %q, want %q", got, "thread_b")
	}
}

func TestManagerOpenExactResumeRefusesDifferentLiveSession(t *testing.T) {
	var created []*fakeSession
	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		session := &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Provider: ProviderCodex,
				Started:  true,
				ThreadID: req.ResumeID,
			},
		}
		created = append(created, session)
		return session, nil
	})

	first, _, err := manager.Open(LaunchRequest{
		Provider:    ProviderCodex,
		ProjectPath: "/tmp/demo",
		ResumeID:    "thread_a",
	})
	if err != nil {
		t.Fatalf("first Open() error = %v", err)
	}

	_, _, err = manager.Open(LaunchRequest{
		Provider:        ProviderCodex,
		ProjectPath:     "/tmp/demo",
		ResumeID:        "thread_b",
		RequireResumeID: true,
	})
	if !errors.Is(err, ErrSessionChanged) {
		t.Fatalf("exact Open() error = %v, want ErrSessionChanged", err)
	}
	if len(created) != 1 {
		t.Fatalf("factory create count = %d, want no replacement", len(created))
	}
	if created[0].closed {
		t.Fatal("exact resume closed the different live session")
	}
	stored, ok := manager.Session("/tmp/demo")
	if !ok || stored != first {
		t.Fatalf("stored session = %#v, %t; want original session", stored, ok)
	}
}

func TestManagerOpenExactResumeAcceptsLCAgentRunAlias(t *testing.T) {
	created := 0
	session := &fakeSession{
		projectPath: "/tmp/lcagent-alias",
		snapshot: Snapshot{
			Provider: ProviderLCAgent,
			Started:  true,
			ThreadID: "lca_thread",
		},
		resumeIDs: map[string]struct{}{"lca_run_old": {}},
	}
	manager := NewManagerWithFactory(func(LaunchRequest, func()) (Session, error) {
		created++
		return session, nil
	})
	if _, _, err := manager.Open(LaunchRequest{
		Provider:    ProviderLCAgent,
		ProjectPath: session.projectPath,
	}); err != nil {
		t.Fatal(err)
	}
	opened, reused, err := manager.Open(LaunchRequest{
		Provider:        ProviderLCAgent,
		ProjectPath:     session.projectPath,
		ResumeID:        "lca_run_old",
		RequireResumeID: true,
		Prompt:          "Continue the handoff.",
	})
	if err != nil || !reused || opened != session {
		t.Fatalf("exact alias open = %#v, reused=%t err=%v", opened, reused, err)
	}
	if created != 1 || len(session.submitted) != 1 || !strings.Contains(session.submitted[0], "Continue the handoff") {
		t.Fatalf("created=%d submissions=%#v", created, session.submitted)
	}
}

func TestManagerOpenExactResumeRejectsFactoryMismatch(t *testing.T) {
	created := &fakeSession{
		projectPath: "/tmp/demo",
		snapshot: Snapshot{
			Provider: ProviderCodex,
			Started:  true,
			ThreadID: "thread_other",
		},
	}
	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		return created, nil
	})

	_, _, err := manager.Open(LaunchRequest{
		Provider:        ProviderCodex,
		ProjectPath:     "/tmp/demo",
		ResumeID:        "thread_expected",
		RequireResumeID: true,
	})
	if !errors.Is(err, ErrSessionChanged) {
		t.Fatalf("exact Open() error = %v, want ErrSessionChanged", err)
	}
	if !created.closed {
		t.Fatal("mismatched factory session was not closed")
	}
	if _, ok := manager.Session("/tmp/demo"); ok {
		t.Fatal("mismatched factory session was installed")
	}
}

func TestManagerOpenReplacesSessionWhenProviderChanges(t *testing.T) {
	var created []*fakeSession

	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		session := &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Provider: ProviderCodex,
				Started:  true,
				Preset:   req.Preset,
			},
		}
		if req.Provider.Normalized() == ProviderOpenCode {
			session.snapshot.Provider = ProviderOpenCode
			session.snapshot.Preset = ""
		}
		created = append(created, session)
		return session, nil
	})

	first, reused, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Provider:    ProviderCodex,
		Preset:      codexcli.PresetYolo,
	})
	if err != nil {
		t.Fatalf("first Open() error = %v", err)
	}
	if reused {
		t.Fatalf("first Open() reused = true, want false")
	}

	second, reused, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Provider:    ProviderOpenCode,
		ResumeID:    "ses_open",
	})
	if err != nil {
		t.Fatalf("second Open() error = %v", err)
	}
	if reused {
		t.Fatalf("second Open() reused = true, want false")
	}
	if first == second {
		t.Fatalf("Open() should replace the existing session when the provider changes")
	}
	if len(created) != 2 {
		t.Fatalf("factory create count = %d, want 2", len(created))
	}
	if !created[0].closed {
		t.Fatalf("original session should be closed when the provider changes")
	}
	if got := created[1].snapshot.Provider; got != ProviderOpenCode {
		t.Fatalf("replacement provider = %q, want %q", got, ProviderOpenCode)
	}
	if provider, ok := manager.SessionProvider("/tmp/demo"); !ok || provider != ProviderOpenCode {
		t.Fatalf("SessionProvider() = (%q, %v), want OpenCode after replacement", provider, ok)
	}
	if err := manager.CloseProject("/tmp/demo"); err != nil {
		t.Fatalf("CloseProject() error = %v", err)
	}
	if provider, ok := manager.SessionProvider("/tmp/demo"); ok {
		t.Fatalf("SessionProvider() = (%q, true), want no provider after close", provider)
	}
}

func TestManagerOpenForceNewWaitsForExistingSessionShutdown(t *testing.T) {
	release := make(chan struct{})
	created := make(chan struct{}, 1)

	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		session := &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Started: true,
				Preset:  req.Preset,
			},
		}
		select {
		case created <- struct{}{}:
		default:
		}
		return session, nil
	})

	first, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	})
	if err != nil {
		t.Fatalf("first Open() error = %v", err)
	}
	session := first.(*fakeSession)
	session.waitClosedFn = func(_ *fakeSession, timeout time.Duration) bool {
		select {
		case <-release:
			return true
		case <-time.After(timeout):
			return false
		}
	}

	result := make(chan error, 1)
	go func() {
		_, _, err := manager.Open(LaunchRequest{
			ProjectPath: "/tmp/demo",
			Preset:      codexcli.PresetYolo,
			ForceNew:    true,
		})
		result <- err
	}()

	select {
	case <-created:
		// Consume the initial session creation event from the first open.
	case <-time.After(100 * time.Millisecond):
		t.Fatalf("first session creation was not recorded")
	}

	select {
	case <-created:
		t.Fatalf("replacement session should not start before the old session finishes shutting down")
	case <-time.After(100 * time.Millisecond):
	}

	close(release)

	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("second Open() error = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatalf("second Open() did not finish after allowing shutdown")
	}

	select {
	case <-created:
	case <-time.After(100 * time.Millisecond):
		t.Fatalf("replacement session was never created")
	}
}

func TestManagerOpenReplacesClosedSession(t *testing.T) {
	var created []*fakeSession

	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		session := &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Started: true,
				Preset:  req.Preset,
			},
		}
		created = append(created, session)
		return session, nil
	})

	first, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	})
	if err != nil {
		t.Fatalf("first Open() error = %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("first Close() error = %v", err)
	}

	second, reused, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	})
	if err != nil {
		t.Fatalf("second Open() error = %v", err)
	}
	if reused {
		t.Fatalf("second Open() reused = true, want false")
	}
	if first == second {
		t.Fatalf("Open() should replace a closed session")
	}
	if len(created) != 2 {
		t.Fatalf("factory create count = %d, want 2", len(created))
	}
}

func TestManagerReapIdleSessionsClosesInactiveSession(t *testing.T) {
	session := &fakeSession{
		projectPath: "/tmp/demo",
		snapshot: Snapshot{
			Started:        true,
			Preset:         codexcli.PresetYolo,
			LastActivityAt: time.Now().Add(-2 * time.Hour),
		},
	}
	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		return session, nil
	})
	manager.idleTimeout = time.Hour

	if _, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	manager.reapIdleSessions(time.Now())
	if !session.closed {
		t.Fatalf("idle session should be closed by the reaper")
	}
}

func TestManagerReapIdleSessionsSkipsIdleProtectedSession(t *testing.T) {
	session := &fakeSession{
		projectPath: "/tmp/demo",
		snapshot: Snapshot{
			Started:        true,
			Preset:         codexcli.PresetYolo,
			LastActivityAt: time.Now().Add(-2 * time.Hour),
		},
	}
	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		return session, nil
	})
	manager.idleTimeout = time.Hour

	if _, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	manager.SetIdleProtectedProject("/tmp/demo")
	manager.reapIdleSessions(time.Now())
	if session.closed {
		t.Fatalf("idle protected session should not be closed by the reaper")
	}

	manager.SetIdleProtectedProject("")
	manager.reapIdleSessions(time.Now())
	if !session.closed {
		t.Fatalf("idle session should close once idle protection clears")
	}
}

func TestManagerReconcileBusySessionsRechecksStaleBusySession(t *testing.T) {
	session := &fakeSession{
		projectPath: "/tmp/demo",
		snapshot: Snapshot{
			Started:        true,
			Preset:         codexcli.PresetYolo,
			Busy:           true,
			Phase:          SessionPhaseFinishing,
			LastActivityAt: time.Now().Add(-2 * time.Minute),
		},
	}
	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		return session, nil
	})
	manager.busyReconcileAfter = 30 * time.Second

	if _, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	manager.reconcileBusySessions(time.Now())
	if session.reconcileCalls != 1 {
		t.Fatalf("reconcile calls = %d, want 1", session.reconcileCalls)
	}
}

func TestManagerReconcileBusySessionsUsesBusyActivityTimestamp(t *testing.T) {
	session := &fakeSession{
		projectPath: "/tmp/demo",
		snapshot: Snapshot{
			Started:            true,
			Preset:             codexcli.PresetYolo,
			Busy:               true,
			Phase:              SessionPhaseFinishing,
			LastActivityAt:     time.Now(),
			LastBusyActivityAt: time.Now().Add(-2 * time.Minute),
		},
	}
	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		return session, nil
	})
	manager.busyReconcileAfter = 30 * time.Second

	if _, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	manager.reconcileBusySessions(time.Now())
	if session.reconcileCalls != 1 {
		t.Fatalf("reconcile calls = %d, want 1 when only generic activity is fresh", session.reconcileCalls)
	}
}

func TestManagerReconcileBusySessionsRechecksExternalOwnership(t *testing.T) {
	session := &fakeSession{
		projectPath: "/tmp/demo",
		snapshot: Snapshot{
			Started:        true,
			Preset:         codexcli.PresetYolo,
			BusyExternal:   true,
			Phase:          SessionPhaseIdle,
			LastActivityAt: time.Now(),
		},
	}
	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		return session, nil
	})

	if _, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	manager.reconcileBusySessions(time.Now())
	if session.refreshCalls != 1 {
		t.Fatalf("external refresh calls = %d, want 1", session.refreshCalls)
	}
	if session.reconcileCalls != 0 {
		t.Fatalf("busy reconcile calls = %d, want 0 for external ownership", session.reconcileCalls)
	}
}

func TestManagerCoalescesDuplicateUpdatesUntilAck(t *testing.T) {
	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		return &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Started: true,
				Preset:  req.Preset,
			},
		}, nil
	})

	if _, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	first := <-manager.Updates()
	if first != "/tmp/demo" {
		t.Fatalf("first update = %q, want /tmp/demo", first)
	}

	manager.notify("/tmp/demo")
	manager.notify("/tmp/demo")

	select {
	case duplicate := <-manager.Updates():
		t.Fatalf("duplicate update leaked before ack: %q", duplicate)
	default:
	}

	manager.AckUpdate("/tmp/demo")
	manager.notify("/tmp/demo")

	select {
	case next := <-manager.Updates():
		if next != "/tmp/demo" {
			t.Fatalf("next update = %q, want /tmp/demo", next)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatalf("expected an update after ack")
	}
}

func TestManagerReplaysDeferredUpdateAfterAck(t *testing.T) {
	manager := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		return &fakeSession{
			projectPath: req.ProjectPath,
			snapshot: Snapshot{
				Started: true,
				Preset:  req.Preset,
			},
		}, nil
	})

	if _, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/tmp/demo",
		Preset:      codexcli.PresetYolo,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	first := <-manager.Updates()
	if first != "/tmp/demo" {
		t.Fatalf("first update = %q, want /tmp/demo", first)
	}

	manager.notify("/tmp/demo")
	manager.notify("/tmp/demo")
	manager.AckUpdate("/tmp/demo")

	select {
	case next := <-manager.Updates():
		if next != "/tmp/demo" {
			t.Fatalf("next update = %q, want /tmp/demo", next)
		}
	case <-time.After(100 * time.Millisecond):
		t.Fatalf("expected a deferred update after ack")
	}
}

func TestPresetMappings(t *testing.T) {
	tests := []struct {
		name         string
		preset       codexcli.Preset
		wantApproval string
		wantSandbox  string
	}{
		{
			name:         "approve-for-me",
			preset:       codexcli.PresetApproveForMe,
			wantApproval: "on-request",
			wantSandbox:  "workspace-write",
		},
		{
			name:         "yolo",
			preset:       codexcli.PresetYolo,
			wantApproval: "never",
			wantSandbox:  "danger-full-access",
		},
		{
			name:         "full-auto",
			preset:       codexcli.PresetFullAuto,
			wantApproval: "on-request",
			wantSandbox:  "workspace-write",
		},
		{
			name:         "safe",
			preset:       codexcli.PresetSafe,
			wantApproval: "on-request",
			wantSandbox:  "read-only",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := approvalPolicyForPreset(tt.preset); got != tt.wantApproval {
				t.Fatalf("approvalPolicyForPreset(%q) = %q, want %q", tt.preset, got, tt.wantApproval)
			}
			if got := sandboxModeForPreset(tt.preset); got != tt.wantSandbox {
				t.Fatalf("sandboxModeForPreset(%q) = %q, want %q", tt.preset, got, tt.wantSandbox)
			}
		})
	}
}

func TestClaudeLaunchRequestValidatesPermissionMode(t *testing.T) {
	valid := LaunchRequest{
		Provider:             ProviderClaudeCode,
		ProjectPath:          "/tmp/demo",
		ClaudePermissionMode: claudecli.PermissionModeAuto,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("Auto launch request validation error = %v", err)
	}

	invalid := valid
	invalid.ClaudePermissionMode = "reckless"
	if err := invalid.Validate(); err == nil {
		t.Fatal("expected invalid Claude permission mode to fail validation")
	}
}

func TestLaunchRequestValidatesExactResume(t *testing.T) {
	valid := LaunchRequest{
		Provider:        ProviderCodex,
		ProjectPath:     "/tmp/demo",
		ResumeID:        "thread_exact",
		RequireResumeID: true,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("exact resume validation error = %v", err)
	}

	missingID := valid
	missingID.ResumeID = ""
	if err := missingID.Validate(); err == nil || !strings.Contains(err.Error(), "requires a session id") {
		t.Fatalf("missing exact resume id error = %v", err)
	}

	missingProvider := valid
	missingProvider.Provider = ""
	if err := missingProvider.Validate(); err == nil || !strings.Contains(err.Error(), "explicit provider") {
		t.Fatalf("missing exact resume provider error = %v", err)
	}

	for _, provider := range []Provider{ProviderCodex, ProviderOpenCode, ProviderClaudeCode, ProviderLCAgent} {
		providerRequest := valid
		providerRequest.Provider = provider
		if err := providerRequest.Validate(); err != nil {
			t.Fatalf("exact resume validation for %s error = %v", provider, err)
		}
	}
}

func TestApprovalRequestAllowsDecision(t *testing.T) {
	commandApproval := ApprovalRequest{Kind: ApprovalCommandExecution}
	if !commandApproval.AllowsDecision(DecisionAcceptForSession) {
		t.Fatalf("command approval should allow accept-for-session")
	}

	fileApproval := ApprovalRequest{Kind: ApprovalFileChange}
	if fileApproval.AllowsDecision(DecisionAcceptForSession) {
		t.Fatalf("file change approval should not allow accept-for-session")
	}
	if !fileApproval.AllowsDecision(DecisionAccept) {
		t.Fatalf("file change approval should allow a normal accept")
	}

	oneShotCommand := ApprovalRequest{Kind: ApprovalCommandExecution, OnceOnly: true}
	if oneShotCommand.AllowsDecision(DecisionAcceptForSession) {
		t.Fatalf("one-shot command approval should not allow accept-for-session")
	}
	oneShotFile := ApprovalRequest{
		Kind:      ApprovalFileChange,
		GrantRoot: "/tmp/demo.txt",
		OnceOnly:  true,
	}
	if got, want := oneShotFile.Summary(), "File change approval: /tmp/demo.txt"; got != want {
		t.Fatalf("one-shot file summary = %q, want %q", got, want)
	}
}

func TestSnapshotActiveSinceUsesEarliestBusySpanStart(t *testing.T) {
	busySince := time.Date(2026, 10, 3, 20, 29, 0, 0, time.UTC)
	turnStart := busySince.Add(21 * time.Minute)
	for name, tc := range map[string]struct {
		snapshot Snapshot
		want     time.Time
	}{
		"busy span covers later turn":       {Snapshot{BusySince: busySince, LatestTurnStartedAt: turnStart}, busySince},
		"reopened session predates busy":    {Snapshot{BusySince: turnStart, LatestTurnStartedAt: busySince}, busySince},
		"artifact turn only":                {Snapshot{LatestTurnStartedAt: turnStart}, turnStart},
		"live busy only":                    {Snapshot{BusySince: busySince}, busySince},
		"no running work has no start time": {Snapshot{}, time.Time{}},
	} {
		if got := tc.snapshot.ActiveSince(); !got.Equal(tc.want) {
			t.Errorf("%s: ActiveSince() = %v, want %v", name, got, tc.want)
		}
	}
}

func TestSnapshotBackgroundWaitSummary(t *testing.T) {
	shell := BackgroundTaskSnapshot{ID: "a", Source: "background_shell", Status: "running", Command: "until [ -f done ]; do sleep 20; done"}
	agent := BackgroundTaskSnapshot{ID: "b", Tool: "Agent", Status: "running", Description: "Review the diff"}
	unresolved := BackgroundTaskSnapshot{ID: "c", Source: "background_shell", Status: "unresolved"}
	for name, tc := range map[string]struct {
		snapshot Snapshot
		want     string
	}{
		"parent running": {Snapshot{BackgroundTasks: []BackgroundTaskSnapshot{shell}}, ""},
		"parent resumed before stale wait flag cleared": {Snapshot{ParentTurnActive: true, ParentAwaitingBackgroundTasks: true, BackgroundTasks: []BackgroundTaskSnapshot{shell}}, ""},
		"single command":    {Snapshot{ParentAwaitingBackgroundTasks: true, BackgroundTasks: []BackgroundTaskSnapshot{shell, unresolved}}, "Parent idle · 1 background command: until [ -f done ]; do sleep 20; done"},
		"single agent":      {Snapshot{ParentAwaitingBackgroundTasks: true, BackgroundTasks: []BackgroundTaskSnapshot{agent}}, "Parent idle · 1 background agent: Review the diff"},
		"same kind counted": {Snapshot{ParentAwaitingBackgroundTasks: true, BackgroundTasks: []BackgroundTaskSnapshot{shell, {ID: "d", Tool: "Bash", Status: "running"}}}, "Parent idle · 2 background commands"},
		"mixed kinds":       {Snapshot{ParentAwaitingBackgroundTasks: true, BackgroundTasks: []BackgroundTaskSnapshot{shell, agent}}, "Parent idle · 2 background tasks"},
		"only unresolved":   {Snapshot{ParentAwaitingBackgroundTasks: true, BackgroundTasks: []BackgroundTaskSnapshot{unresolved}}, ""},
	} {
		if got := tc.snapshot.BackgroundWaitSummary(); got != tc.want {
			t.Errorf("%s: BackgroundWaitSummary() = %q, want %q", name, got, tc.want)
		}
	}
}

func TestCodexAppServerApprovalSwitch(t *testing.T) {
	for preset, want := range map[codexcli.Preset]string{
		codexcli.DefaultPreset(): "codex --approve-for-me app-server",
		codexcli.PresetYolo:      "codex app-server",
		codexcli.PresetFullAuto:  "codex app-server",
		codexcli.PresetSafe:      "codex app-server",
	} {
		if got := strings.Join(codexAppServerCommand(preset).Args, " "); got != want {
			t.Errorf("preset %s: got %q, want %q", preset, got, want)
		}
	}
}
