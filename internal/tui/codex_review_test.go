package tui

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"lcroom/internal/codexcli"
)

func TestCodexReviewRequiresExplicitChoice(t *testing.T) {
	m := codexReviewPrompt{}
	for _, key := range []tea.KeyMsg{{Type: tea.KeyEnter}, {Type: tea.KeyEsc}, {Type: tea.KeyRunes, Runes: []rune("y")}, {Type: tea.KeyRunes, Runes: []rune("a"), Paste: true}} {
		if next, cmd := m.Update(key); cmd != nil || next.(codexReviewPrompt).choice != "" {
			t.Fatalf("accepted %v", key)
		}
	}
	for key, want := range map[string]codexcli.Preset{"a": codexcli.PresetApproveForMe, "Y": codexcli.PresetYolo} {
		next, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
		if cmd == nil || next.(codexReviewPrompt).choice != want {
			t.Fatalf("choice for %s = %v", key, next)
		}
	}
}
