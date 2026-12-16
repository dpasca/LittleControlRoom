package tui

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/model"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type relatedChatsFixture struct {
	organizer, director, engineer string
	opened                        []codexapp.LaunchRequest
}

// newRelatedChatsModel shows an organizer chat that messaged a director, whose
// session is live, and an engineer, whose session is closed.
func newRelatedChatsModel(t *testing.T) (Model, *relatedChatsFixture) {
	t.Helper()
	root := t.TempDir()
	fixture := &relatedChatsFixture{organizer: t.TempDir(), director: t.TempDir(), engineer: t.TempDir()}
	gone := filepath.Join(root, "removed-worktree")
	m := testEmbeddedSidebarModel(fixture.organizer)
	m.ctx = context.Background()
	m.svc = newControlTestService(t)
	m.nowFn = time.Now
	m.codexManager = codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, _ func()) (codexapp.Session, error) {
		fixture.opened = append(fixture.opened, req)
		return &fakeCodexSession{projectPath: req.ProjectPath, snapshot: codexapp.Snapshot{
			Provider: req.Provider, ProjectPath: req.ProjectPath, ThreadID: req.ResumeID, Started: true,
		}}, nil
	})
	for path, request := range map[string]codexapp.LaunchRequest{
		fixture.organizer: {Provider: codexapp.ProviderCodex, ProjectPath: fixture.organizer, ResumeID: "thread-sidebar"},
		fixture.director:  {Provider: codexapp.ProviderClaudeCode, ProjectPath: fixture.director, ResumeID: "director-thread"},
	} {
		if _, _, err := m.codexManager.Open(request); err != nil {
			t.Fatalf("open %s: %v", path, err)
		}
	}
	fixture.opened = nil
	m.codexSnapshots[fixture.director] = codexapp.Snapshot{
		Provider: codexapp.ProviderClaudeCode, ProjectPath: fixture.director, ThreadID: "director-thread", Started: true, Busy: true,
	}
	m.allProjects = []model.ProjectSummary{
		{Path: fixture.organizer, Name: "pa"},
		{Path: fixture.director, Name: "game--store"},
		{Path: fixture.engineer, Name: "tool"},
	}
	for i, worker := range []struct {
		path, session, todo string
		provider            model.SessionSource
	}{
		{gone, "gone-thread", "", model.SessionSourceCodex},
		{fixture.engineer, "engineer-thread", "", model.SessionSourceCodex},
		{fixture.director, "director-thread", "Run the store page", model.SessionSourceClaudeCode},
	} {
		if _, err := m.svc.Store().CreateEngineerDispatch(m.ctx, model.EngineerDispatch{
			OriginOperationID: "lcrop_" + worker.session, TodoText: worker.todo,
			WorkerProjectPath: worker.path, WorkerProvider: worker.provider, WorkerSessionID: worker.session,
			CallerProjectPath: fixture.organizer, CallerProvider: model.SessionSourceCodex,
			CallerSessionKey: "organizer-key", CallerSessionID: "thread-sidebar",
		}); err != nil {
			t.Fatalf("dispatch %d: %v", i, err)
		}
	}
	return m, fixture
}

func pressKey(t *testing.T, m Model, key tea.KeyMsg) (Model, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(key)
	return next.(Model), cmd
}

func loadRelatedChats(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	found := false
	for _, msg := range collectCmdMsgs(cmd) {
		if loaded, ok := msg.(relatedChatsLoadedMsg); ok {
			found = true
			next, _ := m.Update(loaded)
			m = next.(Model)
		}
	}
	if !found {
		t.Fatal("related chats were not loaded")
	}
	return m
}

var altJ = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}, Alt: true}

// selectRelatedChat moves the picker to the given session.
func selectRelatedChat(t *testing.T, m Model, sessionID string) Model {
	t.Helper()
	for range m.displayableRelatedChats() {
		if chat, ok := m.selectedRelatedChat(); ok && chat.SessionID == sessionID {
			return m
		}
		m, _ = pressKey(t, m, tea.KeyMsg{Type: tea.KeyDown})
	}
	t.Fatalf("session %s is not in the picker: %+v", sessionID, m.relatedChats.chats)
	return m
}

func TestRelatedChatPickerJumpsToLiveChatAndBack(t *testing.T) {
	m, fixture := newRelatedChatsModel(t)
	if banner := ansi.Strip(m.renderCodexBanner(m.codexSnapshots[fixture.organizer], 118)); strings.Contains(banner, "alt+j") {
		t.Fatalf("banner advertises chats before any are known: %q", banner)
	}
	m = loadRelatedChats(t, m, m.requestRelatedChatsCmd(false))
	if m.requestRelatedChatsCmd(false) != nil {
		t.Fatal("the tick refresh must be throttled")
	}
	if banner := ansi.Strip(m.renderCodexBanner(m.codexSnapshots[fixture.organizer], 118)); !strings.Contains(banner, "alt+j chats") {
		t.Fatalf("banner is missing the shortcut: %q", banner)
	}

	m, cmd := pressKey(t, m, altJ)
	m = loadRelatedChats(t, m, cmd)
	m = selectRelatedChat(t, m, "director-thread")
	view := ansi.Strip(m.View())
	for _, want := range []string{"Related chats", "game--store · Run the store page", "Claude Code · working · now", "Codex · not open", "1 more chat is in removed folders", "Enter/alt+j  open"} {
		if !strings.Contains(view, want) {
			t.Fatalf("picker is missing %q:\n%s", want, view)
		}
	}

	m, _ = pressKey(t, m, altJ)
	if m.codexVisibleProject != fixture.director || m.relatedChatPicker != nil {
		t.Fatalf("visible project = %q, picker = %+v", m.codexVisibleProject, m.relatedChatPicker)
	}
	if len(fixture.opened) != 0 {
		t.Fatalf("a live chat must be shown, not reopened: %+v", fixture.opened)
	}
	if m.hasRelatedChats() {
		t.Fatal("the previous session's chats leaked into the new one")
	}

	m, cmd = pressKey(t, m, altJ)
	m = loadRelatedChats(t, m, cmd)
	if chat, ok := m.selectedRelatedChat(); !ok || chat.SessionID != "thread-sidebar" || chat.Role != model.RelatedChatCaller {
		t.Fatalf("return chat = %+v, %t", chat, ok)
	}
	m, _ = pressKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.codexVisibleProject != fixture.organizer {
		t.Fatalf("return jump landed on %q", m.codexVisibleProject)
	}
}

func TestRelatedChatPickerResumesExactClosedSession(t *testing.T) {
	m, fixture := newRelatedChatsModel(t)
	m, cmd := pressKey(t, m, altJ)
	m = loadRelatedChats(t, m, cmd)
	m = selectRelatedChat(t, m, "engineer-thread")
	m, cmd = pressKey(t, m, tea.KeyMsg{Type: tea.KeyEnter})
	if m.codexPendingOpenProject() != fixture.engineer {
		t.Fatalf("pending open = %q, status %q", m.codexPendingOpenProject(), m.status)
	}
	collectCmdMsgs(cmd)
	if len(fixture.opened) != 1 || fixture.opened[0].ResumeID != "engineer-thread" || fixture.opened[0].ProjectPath != fixture.engineer {
		t.Fatalf("opened = %+v", fixture.opened)
	}
}

func TestRelatedChatPickerStatesAndClose(t *testing.T) {
	m, _ := newRelatedChatsModel(t)
	m.codexInput.SetValue("draft")
	m, cmd := pressKey(t, m, altJ)
	if view := ansi.Strip(m.View()); !strings.Contains(view, "Loading...") {
		t.Fatalf("picker should show loading:\n%s", view)
	}
	// Nothing is selected yet, so a fast second press must not jump or close.
	m, _ = pressKey(t, m, altJ)
	if m.relatedChatPicker == nil {
		t.Fatal("picker closed while loading")
	}
	failed := relatedChatsLoadedMsg{session: m.relatedChats.session, seq: m.relatedChats.seq, err: errors.New("database is locked")}
	next, _ := m.Update(failed)
	if view := ansi.Strip(next.(Model).View()); !strings.Contains(view, "database is locked") || strings.Contains(view, "Loading...") {
		t.Fatalf("picker hides the failure:\n%s", view)
	}
	m = loadRelatedChats(t, m, cmd)
	m, _ = pressKey(t, m, tea.KeyMsg{Type: tea.KeyEsc})
	if m.relatedChatPicker != nil || !m.codexVisible() || m.codexInput.Value() != "draft" {
		t.Fatalf("esc must close only the picker: visible=%t draft=%q", m.codexVisible(), m.codexInput.Value())
	}
}

func TestRelatedChatPickerNeverShowsAnotherSessionsChats(t *testing.T) {
	m, fixture := newRelatedChatsModel(t)
	m = loadRelatedChats(t, m, m.requestRelatedChatsCmd(false))
	m.codexVisibleProject = fixture.director
	m.svc = nil
	m, _ = pressKey(t, m, altJ)
	if view := ansi.Strip(m.View()); !strings.Contains(view, "Related chats are unavailable.") || strings.Contains(view, "tool") {
		t.Fatalf("picker shows the previous session's chats:\n%s", view)
	}
}

func TestRelatedChatsHidePrivateProjectsInPrivacyMode(t *testing.T) {
	m, fixture := newRelatedChatsModel(t)
	m = loadRelatedChats(t, m, m.requestRelatedChatsCmd(false))
	m.allProjects[1].CategoryPrivate = true
	m.relatedChatPicker = &relatedChatPickerState{session: m.relatedChats.session}
	if !m.DemoRecordingPrivate() {
		t.Fatal("recording must mask a picker that names a private project")
	}
	m.privacyMode = true
	chats := m.displayableRelatedChats()
	if len(chats) != 1 || chats[0].ProjectPath != fixture.engineer {
		t.Fatalf("privacy mode chats = %+v", chats)
	}
	if view := ansi.Strip(m.View()); strings.Contains(view, "store page") {
		t.Fatalf("picker shows a private project:\n%s", view)
	}
}
