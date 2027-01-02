package runtimemcp

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/browserctl"
	"lcroom/internal/model"
	"lcroom/internal/store"
)

func TestVerifiedSignInRequest(t *testing.T) {
	ctx := t.Context()
	dir, p := t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "test.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { st.Close() }()
	if err = st.UpsertProjectState(ctx, model.ProjectState{Path: p, Name: "studio", InScope: true, PresentOnDisk: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err = st.BindEngineerSession(ctx, p, "claude_code", "caller", "thread"); err != nil {
		t.Fatal(err)
	}
	paths, err := browserctl.ManagedPlaywrightPathsFor(dir, "claude_code", p, "managed", "profile", browserctl.ManagedLaunchModeBackground)
	if err != nil {
		t.Fatal(err)
	}
	state := browserctl.ManagedPlaywrightState{SessionKey: "managed", Provider: "claude_code", ProjectPath: p, ProfileKey: "profile", BrowserPID: 88, MCPPID: 77, Policy: browserctl.DefaultPolicy(), LaunchMode: browserctl.ManagedLaunchModeBackground, Hidden: true}
	if err = browserctl.WriteManagedPlaywrightState(paths, state); err != nil {
		t.Fatal(err)
	}
	s, err := New(Options{ProjectPath: p, Provider: "claude_code", SessionKey: "caller", BrowserSessionKey: "managed", DataDir: dir, Store: st})
	if err != nil {
		t.Fatal(err)
	}
	defer s.manager.CloseAll()
	if !strings.Contains(mustJSON(t, s.tools()), "sign_in_key") {
		t.Fatal("missing tool schema")
	}
	key := "login-1"
	args := requestBrowserAttentionArgs{URL: "https://example.test/auth?token=private", Message: "Sign in on the requested page", SignInKey: &key}
	old := showSignIn
	defer func() { showSignIn = old }()
	showSignIn = func(context.Context, string, model.HumanBlock, string, func(string) error) error {
		return errors.New("hidden")
	}
	if _, fail := s.requestBrowserAttention(ctx, args); !fail {
		t.Fatal("posted without verified reveal")
	}
	if blocks, err := st.HumanBlocks(ctx); err != nil || len(blocks) > 0 {
		t.Fatal(blocks, err)
	}
	calls := 0
	showSignIn = func(_ context.Context, data string, b model.HumanBlock, fp string, save func(string) error) error {
		calls++
		if data != dir || b.CardID == "" || b.SessionID != "thread" || b.Key != "managed" || b.URL != "https://example.test/auth" || fp != "" {
			t.Fatal(b)
		}
		return save("fingerprint")
	}
	report, failed := s.requestBrowserAttention(ctx, args)
	if failed || report["shown"] != true {
		t.Fatal(report)
	}
	id := report["id"].(string)
	if err = st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	s.stateStore = st
	login, err := st.BrowserSignIn(ctx, id)
	if err != nil || login.Fingerprint != "fingerprint" || login.Block.URL != "https://example.test/auth" {
		t.Fatal(login, err)
	}
	if repeat, failed := s.requestBrowserAttention(ctx, args); failed || repeat["id"] != id || repeat["shown"] != false || calls != 1 {
		t.Fatal("double reveal", repeat)
	}
	if err = st.BindEngineerSession(ctx, p, "claude_code", "caller", "different"); err == nil {
		t.Fatal("allowed rebinding")
	}
	if _, err = st.RecordEngineerSessionSuccession(ctx, store.EngineerSessionSuccession{ProjectPath: p, Provider: "claude_code", SessionID: "thread", SessionKey: "caller", SuccessorProvider: "codex", SuccessorSessionKey: "new", Reason: "handoff"}); err != nil {
		t.Fatal(err)
	}
	if _, err = st.BrowserSignIn(ctx, id); err == nil {
		t.Fatal("replaced session")
	}
}
