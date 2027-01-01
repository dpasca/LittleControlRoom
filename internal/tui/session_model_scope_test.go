package tui

import (
	"path/filepath"
	"strings"
	"testing"

	"lcroom/internal/codexapp"
	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/service"
	"lcroom/internal/sessionmodel"

	tea "github.com/charmbracelet/bubbletea"
)

func TestFollowModelOneSaveAndRestart(t *testing.T) {
	cfg := config.Default()
	cfg.ConfigPath = filepath.Join(t.TempDir(), "config.toml")
	cfg.EmbeddedClaudeModel = "chosen"
	cfg.EmbeddedClaudeReasoning = "high"
	cfg.EmbeddedCodexModel = "fresh"
	m := New(t.Context(), service.New(cfg, nil, events.NewBus(), nil))
	m.openSettingsMode()
	m.settingsSectionMenu = false
	m.settingsSectionSelected = settingsSectionIndexByID(settingsSectionAI)
	m.settingsSelected = settingsFieldEmbeddedClaudeModel
	toggle := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}, Alt: true}
	updated, cmd := m.Update(toggle)
	m = normalizeUpdateModel(updated)
	if cmd != nil || m.currentSettingsBaseline().EmbeddedTarget("claude_code").Follow || !strings.Contains(m.settingsFieldHint(m.settingsSelected), "all unpinned") {
		t.Fatalf("unconfirmed draft: %s", m.settingsFieldHint(m.settingsSelected))
	}
	_, save := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if save == nil {
		t.Fatal("no save")
	}
	saved := save().(settingsSavedMsg)
	if saved.err != nil {
		t.Fatal(saved.err)
	}
	restarted, err := config.Parse("tui", []string{"--config", cfg.ConfigPath})
	if err != nil {
		t.Fatal(err)
	}
	settings := config.EditableSettingsFromAppConfig(restarted)
	if chosen := settings.EmbeddedTarget("claude_code"); !chosen.Follow || chosen.Model != "chosen" || settings.EmbeddedTarget("codex").Follow {
		t.Fatalf("wrong scope %+v", chosen)
	}
	fields := newSettingsFields(settings)
	if !fields[settingsFieldEmbeddedClaudeModel].followModel {
		t.Fatal("toggle lost")
	}
	settings.EmbeddedClaudeModel = "unconfirmed"
	if settings.EmbeddedTarget("claude_code").Follow {
		t.Fatal("reused old confirmation")
	}
	m.settingsFields = fields
	updated, _ = m.updateSettingsMode(toggle)
	normalizeUpdateModel(updated).applySessionModelScope(&settings)
	if len(settings.EmbeddedFollowModels) != 0 {
		t.Fatal("could not disable")
	}
}

func TestFollowModelResumeRows(t *testing.T) {
	m := Model{codexPickerKind: codexPickerKindResume}
	for _, example := range []struct{ pin, want string }{{"", "differs from chosen"}, {"old", "pinned"}} {
		row := m.renderCodexPickerRow(codexSessionChoice{Provider: codexapp.ProviderClaudeCode, Title: "Historical", ModelStatus: sessionmodel.SessionModelStatus{Actual: "old", Chosen: "chosen", Pin: example.pin}}, false, 120)
		if !strings.Contains(row, "old") || !strings.Contains(row, example.want) || example.pin != "" && strings.Contains(row, "differs") {
			t.Fatalf("row=%s", row)
		}
	}
}
