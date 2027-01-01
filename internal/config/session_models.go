package config

import (
	"slices"
	"strings"
)

// EmbeddedModelTarget separates a fresh-session default from a confirmed
// migration. A remembered launch choice cannot implicitly migrate sessions.
type EmbeddedModelTarget struct {
	Model, Route string
	Follow       bool
}

func (s EditableSettings) EmbeddedTarget(source string) EmbeddedModelTarget {
	var t EmbeddedModelTarget
	switch source {
	case "codex":
		t.Model = s.EmbeddedCodexModel
	case "claude_code":
		t.Model = s.EmbeddedClaudeModel
	case "opencode":
		t.Model = s.EmbeddedOpenCodeModel
	case "lcagent":
		if LCAgentHasBundledRoute(s.LCAgentRoutePreset) {
			return t
		}
		t.Model, t.Route = s.EmbeddedLCAgentModel, strings.TrimSpace(s.LCAgentProvider)
	}
	t.Model = strings.TrimSpace(t.Model)
	t.Follow = t.Model != "" && slices.Contains(s.EmbeddedFollowModels, t.Key(source))
	return t
}

func (t EmbeddedModelTarget) Key(source string) string {
	return source + "=" + t.Route + "/" + t.Model
}

func (s EditableSettings) ConfirmedModelKeys() []string {
	var keys []string
	for _, source := range []string{"codex", "claude_code", "opencode", "lcagent"} {
		if t := s.EmbeddedTarget(source); t.Follow {
			keys = append(keys, t.Key(source))
		}
	}
	return keys
}

// Read only host configuration, never project or provider preferences.
func EmbeddedModelSettings(path string) (EditableSettings, error) {
	var fields struct {
		Codex    string   `toml:"embedded_codex_model"`
		Claude   string   `toml:"embedded_claude_model"`
		OpenCode string   `toml:"embedded_opencode_model"`
		LCAgent  string   `toml:"embedded_lcagent_model"`
		Provider string   `toml:"lcagent_provider"`
		Route    string   `toml:"lcagent_route_preset"`
		Follow   []string `toml:"embedded_follow_models"`
	}
	if err := readOptionalConfigFields(path, &fields); err != nil {
		return EditableSettings{}, err
	}
	return EditableSettings{EmbeddedCodexModel: fields.Codex, EmbeddedClaudeModel: fields.Claude, EmbeddedOpenCodeModel: fields.OpenCode,
		EmbeddedLCAgentModel: fields.LCAgent, LCAgentRoutePreset: fields.Route, LCAgentProvider: fields.Provider, EmbeddedFollowModels: fields.Follow}, nil
}
