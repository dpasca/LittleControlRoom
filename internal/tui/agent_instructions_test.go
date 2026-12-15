package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lcroom/internal/agentinstructions"
	"lcroom/internal/codexapp"
	"lcroom/internal/config"
	"lcroom/internal/model"

	tea "github.com/charmbracelet/bubbletea"
)

func TestAgentInstructionsSettings(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), "config.toml")
	settings := config.EditableSettingsFromAppConfig(config.Default())
	m := Model{settingsMode: true, settingsBaseline: &settings, settingsConfigPath: cfg, settingsFields: newSettingsFields(settings), settingsSelected: settingsFieldAgentInstructions, settingsSectionSelected: settingsSectionIndexByID(settingsSectionAdvanced)}
	req := codexapp.LaunchRequest{ProjectPath: t.TempDir(), Provider: codexapp.ProviderCodex, AppConfigPath: "untrusted", InstructionsConfigPath: "untrusted"}
	if got := m.enrichEmbeddedLaunchRequestBase(req); got.InstructionsConfigPath != "" {
		t.Fatal("default must ignore launch path")
	}
	m.openAgentTasks = []model.AgentTask{{WorkspacePath: req.ProjectPath, OriginProjectPath: "/repo"}}
	settings.AgentInstructionsEnabled = true
	if got := m.enrichEmbeddedLaunchRequestBase(req); got.InstructionsConfigPath != cfg {
		t.Fatal("must use host path")
	}
	old := openInstructionsEditor
	defer func() { openInstructionsEditor = old }()
	called := 0
	openInstructionsEditor = func(path string) error {
		called++
		if path != agentinstructions.Path(cfg) {
			t.Fatal("wrong path")
		}
		return os.WriteFile(path, []byte("private-sentinel"), 0600)
	}
	edit := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}}
	next, cmd := m.updateSettingsMode(edit)
	if cmd == nil || called != 0 {
		t.Fatal("edit must be asynchronous")
	}
	if _, duplicate := next.(Model).updateSettingsMode(edit); duplicate != nil {
		t.Fatal("repeat edit")
	}
	if msg := cmd().(instructionsEditedMsg); msg.err != nil || called != 1 {
		t.Fatal(msg.err)
	}
	hint := m.settingsFieldHint(settingsFieldAgentInstructions)
	if !strings.Contains(hint, agentinstructions.Path(cfg)) || strings.Contains(hint+m.renderSettingsContent(120, 38), "private-sentinel") {
		t.Fatal("settings disclosure")
	}
	next, _ = m.updateSettingsMode(tea.KeyMsg{Type: tea.KeyEnter})
	m = next.(Model)
	if m.settingsChoicePicker == nil {
		t.Fatal("no picker")
	}
	next, _ = m.applySettingsChoicePickerSelection(settingsChoiceOptionsForField(settingsFieldAgentInstructions)[1])
	m = next.(Model)
	if m.settingsFieldValue(settingsFieldAgentInstructions) != "true" {
		t.Fatal("toggle")
	}
	_, save := m.updateSettingsMode(tea.KeyMsg{Type: tea.KeyCtrlS})
	if save == nil {
		t.Fatal("missing settings save")
	}
	saved := save().(settingsSavedMsg)
	if saved.err != nil || !saved.settings.AgentInstructionsEnabled {
		t.Fatal("toggle not saved", saved.err)
	}
	data, err := os.ReadFile(cfg)
	if err != nil || strings.Contains(string(data), "private-sentinel") {
		t.Fatal("body in host config")
	}
}

func TestAgentInstructionsScreenshotEcho(t *testing.T) {
	const sentinel = "private-sentinel"
	d := model.ProjectDetail{Summary: model.ProjectSummary{LatestSessionSummary: sentinel, Brief: &model.ProjectBrief{Answer: sentinel}}, RecentEvents: []model.StoredEvent{{Payload: "before " + sentinel}}, Todos: []model.TodoItem{{Text: sentinel}}, LatestSessionClassification: &model.SessionClassification{LastError: sentinel}}
	redactScreenshotGuidance(&d, screenshotGuidanceRedactor("private\n"+sentinel))
	data, err := json.Marshal(sanitizeScreenshotProjectDetail(d))
	if err != nil || strings.Contains(string(data), sentinel) || !strings.Contains(string(data), "before [private guidance]") || strings.Contains(string(data), "-sentinel") {
		t.Fatal("screenshot echo")
	}
}

func TestAgentInstructionsScreenshotEchoAfterDisabling(t *testing.T) {
	const sentinel = "private-echo-from-an-earlier-session"
	cfg := config.Default()
	cfg.ConfigPath = filepath.Join(t.TempDir(), "config.toml")
	cfg.AgentInstructionsEnabled = false
	if err := os.WriteFile(agentinstructions.Path(cfg.ConfigPath), []byte(sentinel), 0600); err != nil {
		t.Fatal(err)
	}

	redactor, err := screenshotGuidanceRedactorForConfig(cfg)
	if err != nil || redactor == nil || redactor.Replace(sentinel) != "[private guidance]" {
		t.Fatalf("disabled guidance must still be removed from exported text: %v", err)
	}
}

func TestAgentInstructionsExcludeBackgroundConflictResolvers(t *testing.T) {
	settings := config.EditableSettingsFromAppConfig(config.Default())
	settings.AgentInstructionsEnabled = true
	cfg := filepath.Join(t.TempDir(), "config.toml")
	m := Model{settingsBaseline: &settings, settingsConfigPath: cfg}
	for _, provider := range []codexapp.Provider{codexapp.ProviderCodex, codexapp.ProviderClaudeCode, codexapp.ProviderOpenCode, codexapp.ProviderLCAgent} {
		t.Run(string(provider), func(t *testing.T) {
			req := codexapp.LaunchRequest{Provider: provider, ProjectPath: t.TempDir(), ForceNew: true}
			if got := m.enrichEmbeddedLaunchRequest(req); got.InstructionsConfigPath != cfg {
				t.Fatal("foreground engineer did not opt in")
			}
			if got := m.enrichParallelConflictResolverLaunch(req); got.InstructionsConfigPath != "" {
				t.Fatal("background resolver inherited private guidance")
			}
		})
	}
}
