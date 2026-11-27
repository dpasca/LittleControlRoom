package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"lcroom/internal/browserctl"
	"lcroom/internal/codexapp"
	"lcroom/internal/model"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func browsersDialogTestModel() Model {
	project := model.ProjectSummary{Name: "social_manager", Path: "/repos/social_manager", PresentOnDisk: true}
	return Model{
		projects:    []model.ProjectSummary{project},
		allProjects: []model.ProjectSummary{project},
		codexSnapshots: map[string]codexapp.Snapshot{
			project.Path: {
				ProjectPath:              project.Path,
				Provider:                 codexapp.ProviderClaudeCode,
				ThreadID:                 "13311cdd-9c2a-40c8-a058-ff444c41fbd6",
				ManagedBrowserSessionKey: "live-session-key",
			},
		},
	}
}

func browsersDialogTestItems() []browserctl.ManagedBrowserInstance {
	return []browserctl.ManagedBrowserInstance{
		{
			PID: 86114, PPID: 1, PGID: 86114, Age: 6*time.Hour + 5*time.Minute, ProcessCount: 12,
			ProfileKey: "d0edeb60c31147ddab18df1c", ProfileDir: "/data/browser/playwright/profiles/d0edeb60c31147ddab18df1c",
			SessionKey: "dn485qr9clo8-20a1da5f8ce77c42", Provider: "claude_code", ProjectPath: "/repos/social_manager",
			LaunchMode: browserctl.ManagedLaunchModeBackground, Hidden: true,
			Owner: browserctl.ManagedBrowserOwnerOrphaned, OwnerReason: "its MCP server or worker exited; the browser was reparented to PID 1",
		},
		{
			PID: 398, PPID: 11676, PGID: 398, Age: 25 * time.Hour, ProcessCount: 9, DebugPort: 57656,
			SessionKey: "live-session-key", Provider: "claude_code", ProjectPath: "/repos/social_manager",
			Owner: browserctl.ManagedBrowserOwnerAttached,
		},
	}
}

func TestBrowsersDialogListsBrowsersWithProjectSessionAgeAndOwner(t *testing.T) {
	m := browsersDialogTestModel()
	cmd := m.openBrowsersDialog()
	if cmd == nil || m.browsersDialog == nil || !m.browsersDialog.Loading {
		t.Fatalf("/browsers should open in a loading state and queue a scan")
	}
	updated, _ := m.applyManagedBrowsersListedMsg(managedBrowsersListedMsg{items: browsersDialogTestItems(), scannedAt: time.Now()})
	m = updated.(Model)

	rendered := ansi.Strip(m.renderBrowsersDialogContent(112, 40))
	for _, want := range []string{
		"Managed Browsers",
		"2 running browsers (1 orphaned)",
		"PID 86114",
		"social_manager",
		"Claude Code dn485qr9",
		"6h05m",
		"orphaned",
		"Claude Code 13311cdd", // the live session is named by its thread
		"1d01h",
		"attached",
		"orphaned: its MCP server or worker exited",
		"12 processes",
		"close browser",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("rendered dialog missing %q:\n%s", want, rendered)
		}
	}
}

func TestBrowsersDialogClosesOrphanImmediatelyAndConfirmsAttachedBrowser(t *testing.T) {
	original := managedBrowserCloseFunc
	t.Cleanup(func() { managedBrowserCloseFunc = original })
	var closed []int
	managedBrowserCloseFunc = func(_ string, pid int) (browserctl.ManagedBrowserTermination, error) {
		closed = append(closed, pid)
		return browserctl.ManagedBrowserTermination{PID: pid, Graceful: true}, nil
	}

	m := browsersDialogTestModel()
	m.browsersDialog = &browsersDialogState{Items: browsersDialogTestItems()}
	press := func(key string) tea.Cmd {
		t.Helper()
		updated, cmd := m.updateBrowsersDialogMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		m = updated.(Model)
		return cmd
	}

	cmd := press("x")
	if cmd == nil || m.browsersDialog.ClosingPID != 86114 {
		t.Fatalf("orphan close should start immediately: closing=%d", m.browsersDialog.ClosingPID)
	}
	if again := press("x"); again != nil || !strings.Contains(m.status, "Already closing") {
		t.Fatalf("repeat x while closing should be ignored; status=%q", m.status)
	}
	updated, refresh := m.applyManagedBrowserClosedMsg(cmd().(managedBrowserClosedMsg))
	m = updated.(Model)
	if refresh == nil || m.browsersDialog.ClosingPID != 0 || !strings.Contains(m.status, "Closed browser PID 86114 (social_manager) gracefully") {
		t.Fatalf("close outcome: status=%q closing=%d refresh=%v", m.status, m.browsersDialog.ClosingPID, refresh != nil)
	}

	m.browsersDialog.Loading = false
	press("j")
	if cmd := press("x"); cmd != nil || m.browsersDialog.ConfirmPID != 398 || !strings.Contains(m.status, "press x again") {
		t.Fatalf("attached browser should ask for confirmation; status=%q", m.status)
	}
	if !strings.Contains(ansi.Strip(m.renderBrowsersDialogContent(112, 40)), "confirm close") {
		t.Fatal("confirmation state is not visible in the action row")
	}
	cmd = press("x")
	if cmd == nil {
		t.Fatal("second x should close the attached browser")
	}
	cmd()
	if len(closed) != 2 || closed[1] != 398 {
		t.Fatalf("closed = %#v", closed)
	}
}

func TestBrowsersDialogReportsScanAndCloseFailures(t *testing.T) {
	m := browsersDialogTestModel()
	m.browsersDialog = &browsersDialogState{Loading: true}
	updated, _ := m.applyManagedBrowsersListedMsg(managedBrowsersListedMsg{err: errors.New("ps: permission denied")})
	m = updated.(Model)
	rendered := ansi.Strip(m.renderBrowsersDialogContent(100, 30))
	if m.browsersDialog.Loading || !strings.Contains(rendered, "Managed browser scan failed") || !strings.Contains(rendered, "permission denied") {
		t.Fatalf("scan failure not explicit:\n%s", rendered)
	}

	m.browsersDialog = &browsersDialogState{Items: browsersDialogTestItems(), ClosingPID: 86114}
	updated, _ = m.applyManagedBrowserClosedMsg(managedBrowserClosedMsg{pid: 86114, err: errors.New("browser 86114 did not exit after SIGKILL")})
	m = updated.(Model)
	if m.browsersDialog.ClosingPID != 0 || !m.browsersDialog.NoticeErr || !strings.Contains(m.browsersDialog.Notice, "did not exit") {
		t.Fatalf("close failure not explicit: %#v", m.browsersDialog)
	}
}

func TestBrowsersCommandOpensDialog(t *testing.T) {
	original := managedBrowserListFunc
	t.Cleanup(func() { managedBrowserListFunc = original })
	managedBrowserListFunc = func(string) ([]browserctl.ManagedBrowserInstance, error) { return nil, nil }

	m := browsersDialogTestModel()
	updated, cmd := m.updateBrowsersDialogMode(tea.KeyMsg{Type: tea.KeyEsc})
	if cmd != nil || updated.(Model).browsersDialog != nil {
		t.Fatal("Esc without a dialog should be a no-op")
	}
	cmd = m.openBrowsersDialog()
	msg, ok := cmd().(managedBrowsersListedMsg)
	if !ok {
		t.Fatalf("scan command returned %T", cmd())
	}
	updated, _ = m.applyManagedBrowsersListedMsg(msg)
	m = updated.(Model)
	if !strings.Contains(ansi.Strip(m.renderBrowsersDialogContent(100, 30)), "No managed browsers are running.") {
		t.Fatal("empty state missing")
	}
	if got := formatManagedBrowserAge(45 * time.Second); got != "45s" {
		t.Fatalf("age = %q", got)
	}
}
