package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const nextModelsFixture = "codex = { from = 'chosen-codex', to = 'chosen-codex' }\nclaude_code = { from = '', to = 'chosen-claude' }\n"

func stageFixtureModels(t *testing.T, settings, plan string) (AppConfig, string) {
	t.Helper()
	useTempHome(t)
	user := Default()
	if err := os.MkdirAll(user.DataDir, 0700); err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(user.DataDir, "next-start-models.toml")
	for path, content := range map[string]string{user.ConfigPath: settings, pending: plan} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := Parse("tui", nil)
	if err != nil {
		t.Fatal(err)
	}
	return cfg, pending
}

func knownFixtureModel(provider, model string) bool {
	return provider == "codex" && model == "chosen-codex" || provider == "claude_code" && model == "chosen-claude"
}

func TestNextStartModelsSurviveOldSaveWithoutChangingOtherSettings(t *testing.T) {
	cfg, pending := stageFixtureModels(t, "embedded_codex_model = 'chosen-codex'\n", nextModelsFixture)
	old := EditableSettingsFromAppConfig(cfg)
	old.EmbeddedCodexReasoning = "high"
	old.EmbeddedClaudeOutputStyle = "custom"
	if err := SaveEditableSettings(cfg.ConfigPath, old); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(cfg.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	raw = append([]byte("# keep comments\n"), raw...)
	if err := os.WriteFile(cfg.ConfigPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	start, err := Parse("tui", nil)
	if err != nil || len(start.EmbeddedFollowModels) != 0 || start.EmbeddedClaudeModel != "" {
		t.Fatalf("premature adoption: %v", err)
	}
	if err := start.AdoptNextStartModels(knownFixtureModel); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(cfg.ConfigPath)
	if err != nil || !strings.HasSuffix(string(after), string(raw)) {
		t.Fatal("old host save was not preserved")
	}
	again, err := Parse("tui", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, app := range []AppConfig{start, again} {
		settings := EditableSettingsFromAppConfig(app)
		if len(app.EmbeddedFollowModels) != 2 || app.EmbeddedCodexReasoning != "high" || app.EmbeddedClaudeOutputStyle != "custom" {
			t.Fatal("scope or unrelated preferences changed")
		}
		for _, provider := range []string{"codex", "claude_code"} {
			target := settings.EmbeddedTarget(provider)
			if !target.Follow || !knownFixtureModel(provider, target.Model) {
				t.Fatalf("missing %s at startup", provider)
			}
		}
	}
	if _, err := os.Lstat(pending); !os.IsNotExist(err) {
		t.Fatal("handoff remains armed")
	}
	// A subsequent opt-out must win.
	if err := SaveEditableSettings(cfg.ConfigPath, old); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AdoptNextStartModels(nil); err != nil || len(cfg.EmbeddedFollowModels) != 0 {
		t.Fatalf("replayed: %v", err)
	}
}

func TestNextStartModelsRejectConflicts(t *testing.T) {
	for _, tt := range []struct{ name, settings, plan string }{
		{"later model", "embedded_codex_model = 'chosen-codex'\nembedded_claude_model = 'later'", nextModelsFixture},
		{"cleared model", "", nextModelsFixture},
		{"new scope", "embedded_follow_models = []", nextModelsFixture},
		{"unknown model", "", "codex={to='chosen-codex'}\nclaude_code={to='unavailable'}"},
		{"unrelated field", "", "privacy_mode=false\n" + nextModelsFixture},
		{"invalid", "", "bad["},
		{"empty", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, pending := stageFixtureModels(t, tt.settings, tt.plan)
			orig := cfg.EmbeddedCodexModel
			if err := cfg.AdoptNextStartModels(knownFixtureModel); err == nil {
				t.Fatal("accepted conflicting plan")
			}
			raw, err := os.ReadFile(cfg.ConfigPath)
			if err != nil || string(raw) != tt.settings || cfg.EmbeddedCodexModel != orig {
				t.Fatal("partial change")
			}
			if _, err := os.Stat(pending + ".held"); err != nil {
				t.Fatal("conflict not held")
			}
			if err := cfg.AdoptNextStartModels(nil); err != nil {
				t.Fatalf("unexpected retry %v", err)
			}
		})
	}
}

func TestNextStartModelsOnlyAtPrivateExclusiveHome(t *testing.T) {
	cfg, path := stageFixtureModels(t, "", nextModelsFixture)
	for _, change := range []func(*AppConfig){
		func(c *AppConfig) { c.AllowMultipleInstances = true },
		func(c *AppConfig) { c.DBPath += ".test" },
		func(c *AppConfig) { c.ConfigPath += ".test" },
	} {
		other := cfg
		change(&other)
		if err := other.AdoptNextStartModels(nil); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AdoptNextStartModels(knownFixtureModel); err == nil {
		t.Fatal("accepted public file")
	}
	if err := os.Rename(path, path+".source"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".source", path); err != nil {
		t.Fatal(err)
	}
	if err := cfg.AdoptNextStartModels(knownFixtureModel); err == nil {
		t.Fatal("accepted symlink")
	}
}
