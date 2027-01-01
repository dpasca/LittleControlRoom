package codexapp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"lcroom/internal/config"
	"lcroom/internal/model"
	"lcroom/internal/store"
)

func followTestSettings() config.EditableSettings {
	s := config.EditableSettings{EmbeddedCodexModel: "new", EmbeddedClaudeModel: "new-claude", EmbeddedOpenCodeModel: "route/new-open", LCAgentProvider: "ollama", EmbeddedLCAgentModel: "new-local"}
	for _, p := range []string{"codex", "claude_code", "opencode", "lcagent"} {
		s.EmbeddedFollowModels = append(s.EmbeddedFollowModels, s.EmbeddedTarget(p).Key(p))
	}
	return s
}

func TestFollowModelBusySteerAndNextFreshTurn(t *testing.T) {
	m := &Manager{}
	m.ConfigureSessionModels(nil, config.EditableSettings{EmbeddedCodexModel: "fresh-only"})
	req := LaunchRequest{Provider: ProviderCodex, ProjectPath: t.TempDir()}
	m.bindSessionModel(&req)
	if name, _, _ := req.binding.selection(); name != "" {
		t.Fatal("migrated without confirmation")
	}
	var methods []string
	s := &appServerSession{sessionModelBinding: req.binding, projectPath: req.ProjectPath, threadID: "thread", activeTurnID: "old-turn", model: "old", reasoningEffort: "medium", busy: true, entryIndex: make(map[string]int), notify: func() {},
		rpcCallHook: func(_ context.Context, method string, params any) (json.RawMessage, error) {
			methods = append(methods, method)
			switch method {
			case "turn/steer":
				return json.RawMessage(`{"turnId":"old-turn"}`), nil
			case "turn/start":
				p := params.(turnStartParams)
				if p.Model != "new" || p.Effort != "medium" || p.ThreadID != "thread" {
					t.Fatalf("new turn = %+v", p)
				}
				return json.RawMessage(`{"turn":{"id":"next"}}`), nil
			}
			return nil, fmt.Errorf("unexpected method %s", method)
		}}
	m.UpdateSessionModels(followTestSettings())
	if err := s.Submit("steer"); err != nil {
		t.Fatal(err)
	}
	if s.model != "old" || s.pendingModel != "" {
		t.Fatal("active turn changed")
	}
	s.busy = false
	s.activeTurnID = ""
	if err := s.Submit("next"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(methods, ",") != "turn/steer,turn/start" || s.model != "new" || s.reasoningEffort != "medium" {
		t.Fatalf("methods=%v model=%s effort=%s", methods, s.model, s.reasoningEffort)
	}
}

func TestFollowModelClaudeColdResumeAfterRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell helper requires Unix")
	}
	root := t.TempDir()
	path := filepath.Join(root, "config.toml")
	s := followTestSettings()
	if err := os.WriteFile(path, []byte(fmt.Sprintf("embedded_claude_model = %q\nembedded_follow_models = [%q]\n", s.EmbeddedClaudeModel, s.EmbeddedTarget("claude_code").Key("claude_code"))), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "old.jsonl")
	if err := os.WriteFile(file, []byte(`{"type":"assistant","effort":"medium","message":{"model":"old-claude","stop_reason":"end_turn","content":[{"type":"text","text":"old"}]}}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(root, "launched")
	t.Setenv("LCR_FIXTURE_MODEL_ARGS", out)
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := os.WriteFile(filepath.Join(root, "claude"), []byte(`#!/bin/sh
read -r line
echo "$@" > "$LCR_FIXTURE_MODEL_ARGS"
echo '{"type":"result","subtype":"success"}'
`), 0700); err != nil {
		t.Fatal(err)
	}
	reloaded, err := config.EmbeddedModelSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	var launched *claudeCodeSession
	m := NewManagerWithFactory(func(req LaunchRequest, notify func()) (Session, error) {
		if req.Prompt != "" {
			t.Fatal("sent before exact wake check")
		}
		c, _ := managedClaudeTestSession()
		c.sessionModelBinding = req.binding
		c.cmd, c.stdin, c.busy, c.pendingSubmissions, c.messageDeliveries = nil, nil, false, 0, nil
		c.managedStream = false
		c.projectPath, c.claudeHome, c.safetySettings = root, root, "{}"
		c.sessionID, c.sessionFile = req.ResumeID, file
		c.checkAuthentication = func(context.Context) error { return nil }
		if err := c.loadTranscriptLocked(); err != nil {
			return nil, err
		}
		if c.modelChoice != "old-claude" || c.reasoningEffort != "medium" {
			t.Fatal("did not restore the old session")
		}
		launched = c
		return c, nil
	})
	m.ConfigureSessionModels(nil, reloaded)
	checks := 0
	_, _, err = m.Open(LaunchRequest{Provider: ProviderClaudeCode, ProjectPath: root, ResumeID: "same-thread", RequireResumeID: true, RequireLiveIdle: true, RequireExactIdleThread: true, SubmissionCheck: func() error { checks++; return nil }, Prompt: "scheduled check"})
	if err != nil {
		t.Fatal(err)
	}
	defer launched.WaitClosed(time.Second)
	defer m.CloseAll()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		raw, _ := os.ReadFile(out)
		if len(raw) == 0 {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		if checks == 0 || !strings.Contains(string(raw), "--resume same-thread --model new-claude --effort medium") {
			t.Fatalf("wrong invocation %q", raw)
		}
		return
	}
	t.Fatal("no resume")
}

func TestFollowModelOpenCodePrompt(t *testing.T) {
	m := &Manager{}
	m.ConfigureSessionModels(nil, followTestSettings())
	req := LaunchRequest{Provider: ProviderOpenCode}
	m.bindSessionModel(&req)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p openCodePromptRequest
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil || p.Model == nil || p.Model.ProviderID != "route" || p.Model.ModelID != "new-open" || p.Variant != "high" {
			t.Errorf("prompt=%+v err=%v", p, err)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	s := &openCodeSession{sessionModelBinding: req.binding, model: "route/old", reasoningEffort: "high", sessionID: "session", baseURL: server.URL, http: server.Client(), notify: func() {}}
	if err := s.Submit("continue"); err != nil {
		t.Fatal(err)
	}
}

func TestFollowModelLCAgentResume(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell helper requires Unix")
	}
	root, dataDir := t.TempDir(), t.TempDir()
	exe, args := filepath.Join(root, "fixture"), filepath.Join(root, "args")
	t.Setenv("LCR_FIXTURE_MODEL_ARGS", args)
	if err := os.WriteFile(exe, []byte(`#!/bin/sh
echo "$@" > "$LCR_FIXTURE_MODEL_ARGS"
echo '{"type":"session_meta","id":"fixture","thread_id":"thread"}'
echo '{"type":"assistant_message","message":"done"}'
`), 0700); err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC().Add(-time.Hour)
	id := "lca_fixture"
	writeLCAgentReplayArtifact(t, dataDir, started, id, []map[string]any{
		{"type": "session_meta", "id": id, "cwd": root, "started_at": started.Format(time.RFC3339Nano), "provider": "deepseek", "model": "old", "reasoning_effort": "high"},
		{"type": "assistant_message", "session_id": id, "timestamp": started.Add(time.Second).Format(time.RFC3339Nano), "message": "history"},
	})
	m := NewManager()
	defer m.CloseAll()
	s := config.EditableSettings{EmbeddedLCAgentModel: "next", LCAgentProvider: "deepseek", EmbeddedLCAgentReasoning: "low"}
	s.EmbeddedFollowModels = []string{s.EmbeddedTarget("lcagent").Key("lcagent")}
	path := filepath.Join(dataDir, "test.sqlite")
	req := LaunchRequest{Provider: ProviderLCAgent, ProjectPath: root, AppDataDir: dataDir, ResumeID: id, RequireResumeID: true, LCAgentPath: exe, LCAgentProvider: "deepseek"}
	first := NewManager()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	first.ConfigureSessionModels(db, config.EditableSettings{})
	original, _, err := first.Open(req)
	if err != nil {
		t.Fatal(err)
	}
	pin := model.AgentTaskModelSelection{Provider: model.SessionSourceLCAgent, ModelProvider: "deepseek", Model: "old", ReasoningEffort: "high"}
	if err := SetSessionModelPin(original, &pin); err != nil {
		t.Fatal(err)
	}
	first.CloseAll()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m.ConfigureSessionModels(db, s)
	req.PendingModel, req.PendingReasoning = "next", "low"
	session, _, err := m.Open(req)
	if err != nil {
		t.Fatal(err)
	}
	if got := session.Snapshot().PinnedModel; got != "old" {
		t.Fatalf("restored pin = %q", got)
	}
	if err := SetSessionModelPin(session, nil); err != nil {
		t.Fatal(err)
	}
	if err := session.Submit("continue"); err != nil {
		t.Fatal(err)
	}
	waitForLCAgentIdleSnapshot(t, session, nil)
	body, err := os.ReadFile(args)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"--model next", "--provider deepseek", "--reasoning-effort high", id} {
		if !strings.Contains(string(body), part) {
			t.Fatalf("missing %s in %q", part, body)
		}
	}
}

func TestFollowModelDelegationAndUnpin(t *testing.T) {
	for _, p := range []Provider{ProviderClaudeCode, ProviderCodex, ProviderOpenCode, ProviderLCAgent} {
		m := &Manager{}
		m.ConfigureSessionModels(nil, followTestSettings())
		req := LaunchRequest{Provider: p, PinModel: true, PendingModel: "worker", PendingReasoning: "low"}
		m.bindSessionModel(&req)
		if name, _, effort := req.binding.selection(); name != "worker" || effort != "low" {
			t.Fatal("lost worker selection", p)
		}
		s := &appServerSession{sessionModelBinding: req.binding, threadID: "id"}
		if err := SetSessionModelPin(s, &model.AgentTaskModelSelection{Provider: model.SessionSource(p), Model: "manual"}); err != nil {
			t.Fatal(err)
		}
		if name, _, _ := req.binding.selection(); name != "manual" {
			t.Fatal("manual pin", p)
		}
		if err := SetSessionModelPin(s, nil); err != nil {
			t.Fatal(err)
		}
		name, route, _ := req.binding.selection()
		if name == "" || name == "worker" || name == "manual" || (p == ProviderLCAgent && route != "ollama") {
			t.Fatal("did not return to selected model", p)
		}
	}
}
