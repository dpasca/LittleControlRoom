package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"lcroom/internal/browserctl"
	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
)

func TestSignInRoutesToCardOnly(t *testing.T) {
	m := Model{width: 120, height: 36, reviewHumanBlock: 1, humanBlocks: []model.HumanBlock{{
		ID: 1, CardID: "card_test", Request: "browser:login", URL: "https://login.example.test/account", Message: "Complete sign-in",
	}}}
	panel := m.renderHumanBlockAttention(strings.Repeat(strings.Repeat(" ", m.width)+"\n", m.height))
	if !strings.Contains(panel, "open sign-in card") || strings.Contains(panel, "mark resolved") || strings.Contains(panel, "default browser") {
		t.Fatal("wrong sign-in actions", panel)
	}
	for _, shortcut := range []string{"r", "u", "s", "d"} {
		next, cmd, ok := m.updateHumanBlockAttention(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(shortcut)})
		if !ok || cmd != nil || next.(Model).reviewHumanBlock != 1 {
			t.Fatal("legacy action handled a linked sign-in", shortcut)
		}
	}
	enter := tea.KeyMsg{Type: tea.KeyEnter}
	if next, cmd, ok := m.updateHumanBlockAttention(enter); !ok || cmd != nil || !strings.Contains(next.(Model).status, "desk unavailable") {
		t.Fatal("should explain missing desk without opening a different page")
	}
	m.mobileServerStatus.DeskURL = "http://127.0.0.1:7777/boards"
	if next, cmd, ok := m.updateHumanBlockAttention(enter); !ok || cmd == nil || next.(Model).reviewHumanBlock != 0 {
		t.Fatal("did not offer the desk destination")
	}
}

func TestSignInSurvivesUnrelatedTurn(t *testing.T) {
	ctx := t.Context()
	svc := newControlTestService(t)
	st := svc.Store()
	p := t.TempDir()
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: p, Name: "studio", InScope: true, PresentOnDisk: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(ctx, p, "claude_code", "caller", "thread"); err != nil {
		t.Fatal(err)
	}
	b := model.HumanBlock{Project: p, Provider: "claude_code", ControlKey: "caller", Key: "managed", SessionID: "thread", URL: "https://login.example.test/account", Message: "Complete sign-in"}
	id, _, err := st.PostBrowserSignIn(ctx, b, "sign-in", func(id string, save func(string) error) error { return save("fingerprint") })
	if err != nil {
		t.Fatal(err)
	}
	m := New(ctx, svc)
	snap := browserAttentionDialogSnapshot(p)
	snap.Started = true
	snap.ThreadID = "thread"
	snap.Provider = "claude_code"
	snap.ManagedBrowserSessionKey = b.Key
	snap.BrowserActivity.AttentionMessage = b.Message
	snap.ControlSessionKey = b.ControlKey
	snap.CurrentBrowserPageURL = b.URL
	poll := func(want int) {
		t.Helper()
		m.storeCodexSnapshot(p, snap)
		loaded := m.pollHumanBlocks()().(humanBlocksLoaded)
		if loaded.err != nil || len(loaded.blocks) != want || want > 0 && loaded.blocks[0].CardID != id {
			t.Fatal(loaded.err, loaded.blocks)
		}
	}
	poll(1)
	// A queued answer to a different card began a turn nine seconds later.
	snap.LatestTurnStartedAt = time.Now().Add(9 * time.Second)
	snap.BrowserActivity = browserctl.SessionActivity{State: browserctl.SessionActivityStateIdle}
	snap.PendingElicitation = nil
	poll(1)
	m = New(ctx, svc)
	poll(1)
	if err = st.AnswerOwnerCard(ctx, id, ownerboard.Answer{Choices: []string{"Could not sign in"}}); err != nil {
		t.Fatal(err)
	}
	poll(0)
}
