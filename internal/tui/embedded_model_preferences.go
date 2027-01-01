package tui

import (
	"context"
	"strings"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/config"

	tea "github.com/charmbracelet/bubbletea"
)

type codexLaunchDefaultPreview struct {
	projectPath string
	loading     bool
	value       codexapp.CodexLaunchDefault
}

type codexLaunchDefaultMsg struct {
	request *codexLaunchDefaultPreview
	value   codexapp.CodexLaunchDefault
}

func (m *Model) refreshCodexLaunchDefaultCmd(projectPath string) tea.Cmd {
	projectPath = normalizeProjectPath(projectPath)
	if current := m.codexLaunchDefault; current != nil && current.loading && current.projectPath == projectPath {
		return nil
	}
	request := &codexLaunchDefaultPreview{projectPath: projectPath, loading: true}
	m.codexLaunchDefault = request
	ctx, home := m.ctx, m.codexHome()
	return func() tea.Msg {
		return codexLaunchDefaultMsg{request: request, value: loadCodexLaunchDefault(ctx, home, projectPath)}
	}
}

func loadCodexLaunchDefault(ctx context.Context, home, projectPath string) codexapp.CodexLaunchDefault {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	value, _ := codexapp.ResolveCodexLaunchDefault(ctx, home, projectPath)
	return value
}

func (m Model) codexLaunchModelLabel(projectPath string) (string, string) {
	preview := m.codexLaunchDefault
	if preview == nil || preview.projectPath != normalizeProjectPath(projectPath) || preview.value.Model == "" {
		return "Codex default", ""
	}
	label := preview.value.Model + " (default)"
	if preview.value.ConfiguredModel {
		label = preview.value.Model + " (Codex config)"
	}
	return label, preview.value.ReasoningEffort
}

type embeddedModelPreference struct {
	Model         string
	ModelProvider string
	Reasoning     string
}

func embeddedModelPreferencesFromSettings(settings config.EditableSettings) map[codexapp.Provider]embeddedModelPreference {
	prefs := map[codexapp.Provider]embeddedModelPreference{}
	if model := strings.TrimSpace(settings.EmbeddedCodexModel); model != "" || strings.TrimSpace(settings.EmbeddedCodexReasoning) != "" {
		prefs[codexapp.ProviderCodex] = embeddedModelPreference{
			Model:     model,
			Reasoning: strings.TrimSpace(settings.EmbeddedCodexReasoning),
		}
	}
	if model := strings.TrimSpace(settings.EmbeddedClaudeModel); model != "" || strings.TrimSpace(settings.EmbeddedClaudeReasoning) != "" {
		prefs[codexapp.ProviderClaudeCode] = embeddedModelPreference{
			Model:     model,
			Reasoning: strings.TrimSpace(settings.EmbeddedClaudeReasoning),
		}
	}
	if model := strings.TrimSpace(settings.EmbeddedOpenCodeModel); model != "" || strings.TrimSpace(settings.EmbeddedOpenCodeReasoning) != "" {
		prefs[codexapp.ProviderOpenCode] = embeddedModelPreference{
			Model:     model,
			Reasoning: strings.TrimSpace(settings.EmbeddedOpenCodeReasoning),
		}
	}
	if !config.LCAgentHasBundledRoute(settings.LCAgentRoutePreset) {
		model := strings.TrimSpace(settings.EmbeddedLCAgentModel)
		reasoning := strings.TrimSpace(settings.EmbeddedLCAgentReasoning)
		if model != "" || reasoning != "" {
			prefs[codexapp.ProviderLCAgent] = embeddedModelPreference{
				Model:         model,
				ModelProvider: strings.TrimSpace(settings.LCAgentProvider),
				Reasoning:     reasoning,
			}
		}
	}
	if len(prefs) == 0 {
		return nil
	}
	return prefs
}

func applyEmbeddedModelPreferencesToSettings(settings *config.EditableSettings, prefs map[codexapp.Provider]embeddedModelPreference) {
	if settings == nil {
		return
	}
	settings.EmbeddedCodexModel = ""
	settings.EmbeddedCodexReasoning = ""
	settings.EmbeddedClaudeModel = ""
	settings.EmbeddedClaudeReasoning = ""
	settings.EmbeddedOpenCodeModel = ""
	settings.EmbeddedOpenCodeReasoning = ""
	settings.EmbeddedLCAgentModel = ""
	settings.EmbeddedLCAgentReasoning = ""
	if pref, ok := prefs[codexapp.ProviderCodex]; ok {
		settings.EmbeddedCodexModel = strings.TrimSpace(pref.Model)
		settings.EmbeddedCodexReasoning = strings.TrimSpace(pref.Reasoning)
	}
	if pref, ok := prefs[codexapp.ProviderClaudeCode]; ok {
		settings.EmbeddedClaudeModel = strings.TrimSpace(pref.Model)
		settings.EmbeddedClaudeReasoning = strings.TrimSpace(pref.Reasoning)
	}
	if pref, ok := prefs[codexapp.ProviderOpenCode]; ok {
		settings.EmbeddedOpenCodeModel = strings.TrimSpace(pref.Model)
		settings.EmbeddedOpenCodeReasoning = strings.TrimSpace(pref.Reasoning)
	}
	if pref, ok := prefs[codexapp.ProviderLCAgent]; ok {
		settings.EmbeddedLCAgentModel = strings.TrimSpace(pref.Model)
		settings.EmbeddedLCAgentReasoning = strings.TrimSpace(pref.Reasoning)
		if provider := strings.TrimSpace(pref.ModelProvider); provider != "" {
			if !config.LCAgentUsesSingleModel(settings.LCAgentRoutePreset) {
				settings.LCAgentRoutePreset = ""
			}
			settings.LCAgentProvider = provider
		}
	}
}

func (m Model) embeddedModelPreference(provider codexapp.Provider) (embeddedModelPreference, bool) {
	provider = provider.Normalized()
	if provider == "" || m.embeddedModelPrefs == nil {
		return embeddedModelPreference{}, false
	}
	pref, ok := m.embeddedModelPrefs[provider]
	if !ok {
		return embeddedModelPreference{}, false
	}
	pref.Model = strings.TrimSpace(pref.Model)
	pref.Reasoning = strings.TrimSpace(pref.Reasoning)
	if pref.Model == "" && pref.Reasoning == "" {
		return embeddedModelPreference{}, false
	}
	return pref, true
}

func (m *Model) rememberEmbeddedModelPreference(provider codexapp.Provider, model, reasoning string, modelProvider ...string) {
	provider = provider.Normalized()
	model = strings.TrimSpace(model)
	reasoning = strings.TrimSpace(reasoning)
	if provider == "" || (model == "" && reasoning == "") {
		return
	}
	if m.embeddedModelPrefs == nil {
		m.embeddedModelPrefs = make(map[codexapp.Provider]embeddedModelPreference)
	}
	m.embeddedModelPrefs[provider] = embeddedModelPreference{
		Model:         model,
		ModelProvider: firstNonEmptyTrimmed(modelProvider...),
		Reasoning:     reasoning,
	}
}

func (m *Model) clearEmbeddedModelPreference(provider codexapp.Provider) {
	provider = provider.Normalized()
	if provider == "" || m.embeddedModelPrefs == nil {
		return
	}
	delete(m.embeddedModelPrefs, provider)
	if len(m.embeddedModelPrefs) == 0 {
		m.embeddedModelPrefs = nil
	}
}

func (m Model) applyEmbeddedModelPreference(req codexapp.LaunchRequest) codexapp.LaunchRequest {
	if req.PendingModel != "" || req.PendingReasoning != "" {
		return req
	}
	// A resume restores its own effort. Confirmed model changes are resolved
	// at the provider turn boundary, including already-open sessions.
	if !req.ForceNew && strings.TrimSpace(req.ResumeID) != "" {
		return req
	}
	if pref, ok := m.embeddedModelPreference(req.Provider); ok {
		req.PendingModel = pref.Model
		req.PendingReasoning = pref.Reasoning
		if req.Provider.Normalized() == codexapp.ProviderLCAgent && strings.TrimSpace(pref.ModelProvider) != "" {
			if !config.LCAgentUsesSingleModel(req.LCAgentRoutePreset) {
				req.LCAgentRoutePreset = ""
			}
			req.LCAgentProvider = strings.TrimSpace(pref.ModelProvider)
		}
	}
	return req
}

func (m *Model) recordRecentModel(provider codexapp.Provider, model string, modelProvider ...string) {
	provider = provider.Normalized()
	model = strings.TrimSpace(model)
	if provider == "" || model == "" {
		return
	}
	recentID := model
	if provider == codexapp.ProviderLCAgent {
		recentID = formatLCAgentRecentModelID(firstNonEmptyTrimmed(modelProvider...), model)
	}
	maxRecent := 5
	var recent *[]string
	switch provider {
	case codexapp.ProviderCodex:
		recent = &m.recentCodexModels
	case codexapp.ProviderClaudeCode:
		recent = &m.recentClaudeModels
	case codexapp.ProviderOpenCode:
		recent = &m.recentOpenCodeModels
	case codexapp.ProviderLCAgent:
		recent = &m.recentLCAgentModels
	default:
		return
	}
	filtered := make([]string, 0, len(*recent)+1)
	for _, existing := range *recent {
		if strings.EqualFold(strings.TrimSpace(existing), recentID) {
			continue
		}
		filtered = append(filtered, existing)
	}
	filtered = append([]string{recentID}, filtered...)
	if len(filtered) > maxRecent {
		filtered = filtered[:maxRecent]
	}
	*recent = filtered
}

func formatLCAgentRecentModelID(provider, model string) string {
	model = strings.TrimSpace(model)
	provider = strings.ToLower(strings.TrimSpace(provider))
	if model == "" || provider == "" {
		return model
	}
	return provider + ":" + model
}

func parseLCAgentRecentModelID(raw string) (string, string) {
	raw = strings.TrimSpace(raw)
	for _, provider := range []string{"openrouter", "openai", "deepseek", "moonshot", "xiaomi", "zai", "ollama"} {
		prefix := provider + ":"
		if strings.HasPrefix(strings.ToLower(raw), prefix) {
			return provider, strings.TrimSpace(raw[len(prefix):])
		}
	}
	return "", raw
}

func appendRecentLCAgentSelection(values []config.LCAgentModelSelection, provider, model, reasoning string, limit int) []config.LCAgentModelSelection {
	provider = strings.ToLower(strings.TrimSpace(provider))
	model = strings.TrimSpace(model)
	reasoning = strings.ToLower(strings.TrimSpace(reasoning))
	if provider == "" || model == "" || limit <= 0 {
		return append([]config.LCAgentModelSelection(nil), values...)
	}
	selection := config.LCAgentModelSelection{
		Provider:  provider,
		Model:     model,
		Reasoning: reasoning,
	}
	out := make([]config.LCAgentModelSelection, 0, min(len(values)+1, limit))
	out = append(out, selection)
	for _, existing := range values {
		if strings.EqualFold(strings.TrimSpace(existing.Provider), provider) &&
			strings.EqualFold(strings.TrimSpace(existing.Model), model) &&
			strings.EqualFold(strings.TrimSpace(existing.Reasoning), reasoning) {
			continue
		}
		existing.Provider = strings.ToLower(strings.TrimSpace(existing.Provider))
		existing.Model = strings.TrimSpace(existing.Model)
		existing.Reasoning = strings.ToLower(strings.TrimSpace(existing.Reasoning))
		if existing.Provider == "" || existing.Model == "" {
			continue
		}
		out = append(out, existing)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func embeddedModelSettingsEqual(left, right config.EditableSettings) bool {
	return strings.TrimSpace(left.EmbeddedCodexModel) == strings.TrimSpace(right.EmbeddedCodexModel) &&
		strings.TrimSpace(left.EmbeddedCodexReasoning) == strings.TrimSpace(right.EmbeddedCodexReasoning) &&
		strings.TrimSpace(left.EmbeddedClaudeModel) == strings.TrimSpace(right.EmbeddedClaudeModel) &&
		strings.TrimSpace(left.EmbeddedClaudeReasoning) == strings.TrimSpace(right.EmbeddedClaudeReasoning) &&
		strings.TrimSpace(left.EmbeddedOpenCodeModel) == strings.TrimSpace(right.EmbeddedOpenCodeModel) &&
		strings.TrimSpace(left.EmbeddedOpenCodeReasoning) == strings.TrimSpace(right.EmbeddedOpenCodeReasoning) &&
		strings.TrimSpace(left.EmbeddedLCAgentModel) == strings.TrimSpace(right.EmbeddedLCAgentModel) &&
		strings.TrimSpace(left.EmbeddedLCAgentReasoning) == strings.TrimSpace(right.EmbeddedLCAgentReasoning) &&
		strings.TrimSpace(left.LCAgentRoutePreset) == strings.TrimSpace(right.LCAgentRoutePreset) &&
		strings.TrimSpace(left.LCAgentProvider) == strings.TrimSpace(right.LCAgentProvider) &&
		trimmedStringSlicesEqual(left.RecentCodexModels, right.RecentCodexModels) &&
		trimmedStringSlicesEqual(left.RecentClaudeModels, right.RecentClaudeModels) &&
		trimmedStringSlicesEqual(left.RecentOpenCodeModels, right.RecentOpenCodeModels) &&
		trimmedStringSlicesEqual(left.RecentLCAgentModels, right.RecentLCAgentModels) &&
		lcagentModelSelectionsEqual(left.RecentLCAgentSelections, right.RecentLCAgentSelections)
}

func trimmedStringSlicesEqual(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if strings.TrimSpace(left[i]) != strings.TrimSpace(right[i]) {
			return false
		}
	}
	return true
}

func lcagentModelSelectionsEqual(left, right []config.LCAgentModelSelection) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if !strings.EqualFold(strings.TrimSpace(left[i].Provider), strings.TrimSpace(right[i].Provider)) ||
			!strings.EqualFold(strings.TrimSpace(left[i].Model), strings.TrimSpace(right[i].Model)) ||
			!strings.EqualFold(strings.TrimSpace(left[i].Reasoning), strings.TrimSpace(right[i].Reasoning)) {
			return false
		}
	}
	return true
}
