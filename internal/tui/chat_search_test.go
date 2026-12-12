package tui

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/commands"
	"lcroom/internal/model"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func seedChatSearchSession(t *testing.T, m Model, path, name, text string, at time.Time) {
	t.Helper()
	file := filepath.Join(t.TempDir(), name+".jsonl")
	line, _ := json.Marshal(map[string]any{
		"type":      "assistant",
		"message":   map[string]any{"role": "assistant", "content": []map[string]any{{"type": "text", "text": text}}},
		"timestamp": at.UTC().Format(time.RFC3339),
	})
	if err := os.WriteFile(file, append(line, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.svc.Store().UpsertProjectState(context.Background(), model.ProjectState{
		Path: path, Name: name, Status: model.StatusIdle, InScope: true, PresentOnDisk: true, UpdatedAt: at,
		Sessions: []model.SessionEvidence{{
			Source: model.SessionSourceClaudeCode, SessionID: "claude_code:" + name + "-session", RawSessionID: name + "-session",
			ProjectPath: path, DetectedProjectPath: path, SessionFile: file, Format: "claude_code", LastEventAt: at,
		}},
	}); err != nil {
		t.Fatal(err)
	}
}

func runChatSearchCmd(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	for _, msg := range collectCmdMsgs(cmd) {
		if _, ok := msg.(chatSearchResultsMsg); !ok {
			continue
		}
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	return m
}

func TestChatSearchGlobalKeyFindsHighlightedMessages(t *testing.T) {
	svc := newControlTestService(t)
	m := Model{ctx: context.Background(), svc: svc, width: 120, height: 40}
	now := time.Now()
	seedChatSearchSession(t, m, "/repos/mech", "mech", "Waiting on the Meshy partnership reply.", now.Add(-time.Hour))
	seedChatSearchSession(t, m, "/repos/other", "other", "Nothing relevant here.", now)

	next, _ := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}, Alt: true})
	m = next.(Model)
	if m.chatSearch == nil {
		t.Fatal("alt+/ did not open chat search")
	}
	for _, r := range "meshy" {
		next, _ = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m = next.(Model)
	}
	if got := m.chatSearch.Input.Value(); got != "meshy" {
		t.Fatalf("input = %q; typed keys must go to the dialog", got)
	}
	m = runChatSearchCmd(t, m, m.startChatSearch())
	hits := m.chatSearch.Response.Hits
	if len(hits) != 1 || hits[0].ProjectPath != "/repos/mech" || hits[0].RawSessionID != "mech-session" {
		t.Fatalf("hits = %+v err = %v", hits, m.chatSearch.Err)
	}
	view := ansi.Strip(m.View())
	for _, want := range []string{"Search chats", "last 14 days", "mech · Claude Code · mech-ses", "agent: Waiting on the Meshy partnership reply.", "open at message", "14 days / all"} {
		if !strings.Contains(view, want) {
			t.Fatalf("view missing %q:\n%s", want, view)
		}
	}

	next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyTab})
	m = next.(Model)
	if !m.chatSearch.AllTime || cmd == nil {
		t.Fatalf("Tab should switch to all sessions and search again")
	}
	m = runChatSearchCmd(t, m, cmd)
	if !strings.Contains(ansi.Strip(m.View()), "all sessions") || len(m.chatSearch.Response.Hits) != 1 {
		t.Fatalf("all-sessions view = %s", ansi.Strip(m.View()))
	}

	next, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m = next.(Model)
	if m.chatSearch != nil {
		t.Fatal("Esc did not close chat search")
	}
}

func TestChatSearchPrivacyModeHidesPrivateProjects(t *testing.T) {
	svc := newControlTestService(t)
	m := Model{ctx: context.Background(), svc: svc, width: 120, height: 40, privacyMode: true}
	now := time.Now()
	seedChatSearchSession(t, m, "/repos/secret", "secret", "meshy contract terms", now)
	seedChatSearchSession(t, m, "/repos/public", "public", "meshy reply pending", now)
	ctx := context.Background()
	category, err := svc.Store().CreateProjectCategory(ctx, "Hidden")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Store().SetProjectCategoryPrivate(ctx, "Hidden", true); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store().SetResourceCategory(ctx, model.CategoryResourceProject, "/repos/secret", category.ID); err != nil {
		t.Fatal(err)
	}
	cmd := m.openChatSearch("meshy")
	m = runChatSearchCmd(t, m, cmd)
	hits := m.chatSearch.Response.Hits
	if len(hits) != 1 || hits[0].ProjectPath != "/repos/public" {
		t.Fatalf("privacy hits = %+v", hits)
	}
}

func TestDispatchSearchCommandOpensDialogWithWords(t *testing.T) {
	inv, err := commands.Parse("/search meshy offer")
	if err != nil || inv.Kind != commands.KindSearch || inv.Filter != "meshy offer" {
		t.Fatalf("parse = %+v, %v", inv, err)
	}
	m := Model{width: 100, height: 30}
	next, cmd := m.dispatchCommand(inv)
	got := next.(Model)
	if got.chatSearch == nil || got.chatSearch.Input.Value() != "meshy offer" || cmd == nil {
		t.Fatalf("dialog = %+v", got.chatSearch)
	}
}

func TestChatSearchJumpLinePrefersPhraseThenCountsFromEnd(t *testing.T) {
	rendered := strings.Join([]string{
		"\x1b[1mYou\x1b[0m",
		"look at the Meshy offer please",
		"Agent",
		"Meshy reply is pending your sign-in.",
		"You",
		"what about meshy now",
		"Agent",
		"Meshymore is a different word; still waiting on meshy",
	}, "\n")
	if line, ok := chatSearchJumpLine(rendered, chatSearchJumpRequest{Term: "meshy", Phrase: "meshy reply is pending"}); !ok || line != 3 {
		t.Fatalf("phrase line = %d, %t", line, ok)
	}
	if line, ok := chatSearchJumpLine(rendered, chatSearchJumpRequest{Term: "meshy", LaterMatches: 2}); !ok || line != 3 {
		t.Fatalf("counted line = %d, %t", line, ok)
	}
	if line, ok := chatSearchJumpLine(rendered, chatSearchJumpRequest{Term: "meshy", LaterMatches: 99}); !ok || line != 1 {
		t.Fatalf("clamped line = %d, %t", line, ok)
	}
	if _, ok := chatSearchJumpLine(rendered, chatSearchJumpRequest{Term: "tripo"}); ok {
		t.Fatal("absent term reported a line")
	}
}

func TestChatSearchJumpPhraseUsesWordsAfterMatch(t *testing.T) {
	hit := model.ChatSearchHit{SnippetParts: []model.ChatSearchSnippetPart{
		{Text: "…waiting on the "}, {Text: "Meshy", Match: true}, {Text: " reply is pending your sign-in…"},
	}}
	if got := chatSearchJumpPhrase(hit); got != "meshy reply is pending" {
		t.Fatalf("phrase = %q", got)
	}
}
