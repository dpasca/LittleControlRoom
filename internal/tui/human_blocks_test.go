package tui

import (
	"bytes"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"io"
	"lcroom/internal/browserctl"
	"lcroom/internal/runtimemcp"
	"lcroom/internal/server"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"lcroom/internal/codexapp"
)

func TestHumanBlockProviderPrompts(t *testing.T) {
	for _, s := range []codexapp.Snapshot{
		{PendingApproval: &codexapp.ApprovalRequest{ID: "a", Reason: "Approve the command"}},
		{PendingToolInput: &codexapp.ToolInputRequest{ID: "i"}},
		{PendingElicitation: &codexapp.ElicitationRequest{ID: "e", Message: "Complete consent", URL: "https://user:secret@example.org/login?token=secret#secret"}},
	} {
		s.ThreadID = "test-worker"
		b, ok := snapshotHumanBlock("/test", s, time.Now())
		if !ok || b.SessionID != s.ThreadID || b.Message == "" || b.Request == "" {
			t.Fatalf("%+v", b)
		}
		if s.PendingElicitation != nil && b.URL != "https://example.org/login" {
			t.Fatal(b.URL)
		}
	}
}

func TestPersistedHandoffAfterWorkerCloseFromAnotherProject(t *testing.T) {
	ctx := t.Context()
	svc := newControlTestService(t)
	worker := t.TempDir()
	const session = "store-thread"
	const browser = "store-browser"
	const page = "https://example.test/review?submission=381"
	cfg := svc.Config()
	paths, err := browserctl.ManagedPlaywrightPathsFor(cfg.DataDir, "codex", worker, browser, "test-profile", browserctl.ManagedLaunchModeBackground)
	if err != nil {
		t.Fatal(err)
	}
	if err := browserctl.WriteManagedPlaywrightState(paths, browserctl.ManagedPlaywrightState{SessionKey: browser, ProfileKey: paths.ProfileKey, Provider: "codex", ProjectPath: worker, LaunchMode: browserctl.ManagedLaunchModeBackground, Policy: browserctl.DefaultPolicy(), MCPPID: 4100, BrowserPID: 4200, RevealSupported: true}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store().BindEngineerSession(ctx, worker, "codex", "store-control", session); err != nil {
		t.Fatal(err)
	}
	var reply bytes.Buffer
	request := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"request_browser_attention","arguments":{"message":"Sign in for expedited review","url":"` + page + `"}}}`
	if err := runtimemcp.Run(ctx, runtimemcp.Options{ProjectPath: worker, DataDir: cfg.DataDir, Provider: "codex", BrowserSessionKey: browser, SessionKey: "store-control", Store: svc.Store(), Input: strings.NewReader(request), Output: &reply}); err != nil {
		t.Fatal(err)
	}
	recorded, err := svc.Store().HumanBlocks(ctx)
	if err != nil || len(recorded) != 1 || recorded[0].PageURL != page || recorded[0].SessionID != session {
		t.Fatalf("handoff not persisted before the worker exits: %v, %v; MCP reply %s", recorded, err, reply.String())
	}
	m := New(ctx, svc)
	m.width = 100
	m.height = 36
	m.codexVisibleProject = t.TempDir()
	snapshot := browserAttentionDialogSnapshot(worker)
	snapshot.ThreadID = session
	snapshot.ManagedBrowserSessionKey = browser
	snapshot.BrowserActivity.AttentionMessage = "Sign in for expedited review"
	snapshot.CurrentBrowserPageURL = page
	snapshot.Busy = false
	snapshot.LatestTurnCompleted = true
	m.storeCodexSnapshot(worker, snapshot)
	poll := func() {
		t.Helper()
		loaded := m.pollHumanBlocks()().(humanBlocksLoaded)
		if loaded.err != nil {
			t.Fatal(loaded.err)
		}
		updated, _ := m.update(loaded)
		m = updated.(Model)
	}
	poll()
	snapshot.Closed = true
	m.storeCodexSnapshot(worker, snapshot)
	m.dropCodexSnapshot(worker)
	m.humanBlocks = nil // require a fresh database read after loss of the live cache
	poll()
	if len(m.humanBlocks) != 1 || !strings.Contains(ansi.Strip(m.View()), "alt+w · Needs action (1)") {
		t.Fatalf("missing persistent attention after close: %s", m.View())
	}
	press := func(key tea.KeyMsg) tea.Cmd { updated, cmd := m.update(key); m = updated.(Model); return cmd }
	review := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}, Alt: true}
	press(review)
	if !strings.Contains(ansi.Strip(m.View()), "Sign in for expedited review") || !strings.Contains(ansi.Strip(m.View()), "open saved page in default browser") {
		t.Fatal(m.View())
	}
	var opened string
	original := externalBrowserOpener
	externalBrowserOpener = func(url string) error { opened = url; return nil }
	defer func() { externalBrowserOpener = original }()
	cmd := press(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("missing open command")
	}
	cmd()
	if opened != page {
		t.Fatalf("opened %q, want %q", opened, page)
	}
	instance := httptest.NewServer(server.New(svc).Handler(ctx))
	defer instance.Close()
	read := func() string {
		t.Helper()
		res, err := instance.Client().Get(instance.URL + "/api/mobile/human-blocks")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		data, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 {
			t.Fatal(err, res.Status)
		}
		return string(data)
	}
	if body := read(); !strings.Contains(body, session) || strings.Contains(body, "submission=381") {
		t.Fatal(body)
	}
	press(review)
	resolve := press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'r'}})
	if resolve == nil {
		t.Fatal("missing resolve command")
	}
	updated, _ := m.update(resolve())
	m = updated.(Model)
	poll()
	if strings.Contains(m.View(), "Needs action") || len(m.humanBlocks) != 0 || strings.Contains(read(), session) {
		t.Fatal("resolved block still visible")
	}
}

// A sign-in handoff that the operator completed and acknowledged in a later
// turn must not linger, and while the session is open alt+w must never send
// the stripped sign-in page to the default browser.
func TestBrowserHandoffSettlesAfterOperatorReplies(t *testing.T) {
	ctx := t.Context()
	svc := newControlTestService(t)
	worker := t.TempDir()
	m := New(ctx, svc)
	m.width = 100
	m.height = 36
	m.codexVisibleProject = t.TempDir()
	requested := time.Now().Add(-time.Minute)
	snapshot := browserAttentionDialogSnapshot(worker)
	snapshot.BrowserActivity.LastEventAt = requested
	snapshot.LatestTurnStartedAt = requested.Add(-time.Minute)
	m.storeCodexSnapshot(worker, snapshot)
	poll := func() {
		t.Helper()
		loaded := m.pollHumanBlocks()().(humanBlocksLoaded)
		if loaded.err != nil {
			t.Fatal(loaded.err)
		}
		updated, _ := m.update(loaded)
		m = updated.(Model)
	}
	poll()
	if len(m.humanBlocks) != 1 {
		t.Fatalf("blocks = %+v", m.humanBlocks)
	}

	// The browser no longer reports waiting, but the operator has not replied.
	snapshot.BrowserActivity.State = browserctl.SessionActivityStateIdle
	m.storeCodexSnapshot(worker, snapshot)
	poll()
	if len(m.humanBlocks) != 1 {
		t.Fatal("block resolved before the operator replied")
	}
	opened := ""
	original := externalBrowserOpener
	externalBrowserOpener = func(url string) error { opened = url; return nil }
	defer func() { externalBrowserOpener = original }()
	press := func(key tea.KeyMsg) tea.Cmd { updated, cmd := m.update(key); m = updated.(Model); return cmd }
	press(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'w'}, Alt: true})
	if view := ansi.Strip(m.View()); !strings.Contains(view, "show managed browser") || strings.Contains(view, "Enter open saved page") {
		t.Fatal(view)
	}
	press(tea.KeyMsg{Type: tea.KeyEnter})
	if opened != "" {
		t.Fatalf("open session sent %q to the default browser", opened)
	}

	// The operator replies ("I'm in"), starting a later turn.
	snapshot.LatestTurnStartedAt = time.Now()
	m.storeCodexSnapshot(worker, snapshot)
	poll()
	if len(m.humanBlocks) != 0 || strings.Contains(ansi.Strip(m.View()), "Needs action") {
		t.Fatalf("stale sign-in handoff still pending: %+v", m.humanBlocks)
	}
}
