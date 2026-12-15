package config

import (
	"path/filepath"
	"testing"
)

func TestAgentInstructionsSettingsRoundTrip(t *testing.T) {
	cfg := Default()
	cfg.ConfigPath = filepath.Join(t.TempDir(), "config.toml")
	if cfg.AgentInstructionsEnabled {
		t.Fatal("default on")
	}
	for _, enabled := range []bool{true, false} {
		settings := EditableSettingsFromAppConfig(cfg)
		settings.AgentInstructionsEnabled = enabled
		if err := SaveEditableSettings(cfg.ConfigPath, settings); err != nil {
			t.Fatal(err)
		}
		if err := applyConfigFile(&cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.AgentInstructionsEnabled != enabled || EditableSettingsFromAppConfig(cfg).AgentInstructionsEnabled != enabled {
			t.Fatal("toggle did not persist")
		}
	}
}
