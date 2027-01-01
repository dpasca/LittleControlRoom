package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"lcroom/internal/codexapp"
	"lcroom/internal/control"
	"lcroom/internal/fuzzyfilter"
	"lcroom/internal/lcagent/modeladapter"
	"lcroom/internal/model"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type codexModelPickerFocus string

const (
	codexModelPickerFocusFilter  codexModelPickerFocus = "filter"
	codexModelPickerFocusRecent  codexModelPickerFocus = "recent"
	codexModelPickerFocusModels  codexModelPickerFocus = "models"
	codexModelPickerFocusEfforts codexModelPickerFocus = "efforts"
)

type codexModelPickerTarget string

const (
	codexModelPickerTargetControl          codexModelPickerTarget = "control"
	codexModelPickerTargetLeader           codexModelPickerTarget = ""
	codexModelPickerTargetHandoff          codexModelPickerTarget = "handoff"
	codexModelPickerTargetSettings         codexModelPickerTarget = "settings"
	codexModelPickerTargetNewTask          codexModelPickerTarget = "new_task"
	codexModelPickerTargetWorktreeRecovery codexModelPickerTarget = "worktree_recovery"
)

func (target codexModelPickerTarget) prelaunch() bool {
	return target == codexModelPickerTargetControl || target == codexModelPickerTargetHandoff ||
		target == codexModelPickerTargetSettings || target == codexModelPickerTargetNewTask ||
		target == codexModelPickerTargetWorktreeRecovery
}

type codexModelPickerState struct {
	ControlInvocation     *control.Invocation
	Models                []codexapp.ModelOption
	FilteredModels        []codexapp.ModelOption
	RecentModels          []codexapp.ModelOption
	FilterText            string
	SelectedModel         string
	SelectedModelProvider string
	ModelIndex            int
	RecentIndex           int
	EffortIndex           int
	Focus                 codexModelPickerFocus
	Target                codexModelPickerTarget
	Provider              codexapp.Provider
	Loading               bool
	ListOpID              int64
}

func (m Model) codexModelPickerVisible() bool {
	return m.codexModelPicker != nil
}

func (m *Model) openCodexModelPickerCmd() tea.Cmd {
	projectPath := strings.TrimSpace(m.codexVisibleProject)
	if m.codexManager == nil || projectPath == "" {
		return nil
	}
	perfOpID := m.beginAILatencyOp("Model list", projectPath, m.currentEmbeddedSessionLabel())
	manager := m.codexManager
	target := codexModelPickerTargetLeader
	provider := m.currentEmbeddedSessionProvider()
	if state := m.codexModelPicker; state != nil {
		target = state.Target
		provider = m.codexModelPickerProvider()
	}
	return func() tea.Msg {
		startedAt := time.Now()
		session, ok := manager.Session(projectPath)
		if !ok {
			return codexModelListMsg{
				projectPath:  projectPath,
				target:       target,
				provider:     provider,
				perfOpID:     perfOpID,
				perfDuration: time.Since(startedAt),
				err:          errors.New("embedded session unavailable"),
			}
		}
		models, err := session.ListModels()
		if err == nil {
			m.saveEngineerCatalog(context.Background(), provider, models, engineerCatalogSource(provider))
		}
		return codexModelListMsg{
			projectPath:  projectPath,
			target:       target,
			provider:     provider,
			models:       models,
			perfOpID:     perfOpID,
			perfDuration: time.Since(startedAt),
			err:          err,
		}
	}
}

func (m *Model) openPrelaunchCodexModelPickerCmd(provider codexapp.Provider, target codexModelPickerTarget) tea.Cmd {
	provider = provider.Normalized()
	if provider == "" {
		provider = codexapp.ProviderCodex
	}
	perfOpID := m.beginAILatencyOp("Model list", "", provider.Label())
	if state := m.codexModelPicker; state != nil {
		state.ListOpID = perfOpID
	}
	model := *m
	projectPath := ""
	switch target {
	case codexModelPickerTargetHandoff:
		if m.codexHandoffDialog != nil {
			projectPath = m.codexHandoffDialog.Source.ProjectPath
		}
	case codexModelPickerTargetWorktreeRecovery:
		if m.worktreeMergeRecoveryDialog != nil {
			projectPath = m.worktreeMergeRecoveryDialog.Confirm.ProjectPath
		}
	}
	return func() tea.Msg {
		startedAt := time.Now()
		ctx := model.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		models, err := model.prelaunchEmbeddedModelOptions(ctx, provider, true)
		if provider == codexapp.ProviderClaudeCode {
			models = claudePrelaunchModelOptions(models)
		} else if provider == codexapp.ProviderCodex && target != codexModelPickerTargetControl {
			value := loadCodexLaunchDefault(ctx, model.codexHome(), projectPath)
			models = codexPrelaunchModelOptions(models, value)
		} else if target == codexModelPickerTargetHandoff || target == codexModelPickerTargetSettings {
			models = mergePrelaunchModelOptions([]codexapp.ModelOption{providerDefaultModelOption(provider)}, models)
		}
		return codexModelListMsg{
			target:       target,
			provider:     provider,
			models:       models,
			perfOpID:     perfOpID,
			perfDuration: time.Since(startedAt),
			err:          err,
		}
	}
}

func codexPrelaunchModelOptions(listed []codexapp.ModelOption, value codexapp.CodexLaunchDefault) []codexapp.ModelOption {
	option := providerDefaultModelOption(codexapp.ProviderCodex)
	if value.Model != "" {
		option.DisplayName += " · " + value.Model
		if value.ConfiguredModel {
			option.Description = "Use the model set in Codex config."
		} else {
			option.Description = "Follow the model recommended by Codex at launch."
		}
	}
	options := []codexapp.ModelOption{option}
	for _, model := range listed {
		if model.Model != "" {
			model.IsDefault = false
			options = append(options, model)
		}
	}
	return options
}

func (m Model) prelaunchEmbeddedModelOptions(ctx context.Context, provider codexapp.Provider, refreshCodexCatalog bool) ([]codexapp.ModelOption, error) {
	provider = provider.Normalized()
	if provider == "" {
		provider = codexapp.ProviderCodex
	}
	if session, _, ok := m.liveEmbeddedSessionForProvider(provider); ok {
		models, err := session.ListModels()
		if err == nil && len(models) > 0 {
			m.saveEngineerCatalog(ctx, provider, models, engineerCatalogSource(provider))
			return models, nil
		}
	}
	if provider == codexapp.ProviderCodex && refreshCodexCatalog {
		listCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		listed, err := codexapp.CodexModelCatalog(listCtx, m.codexHome())
		cancel()
		if err == nil && len(listed) > 0 {
			return mergePrelaunchModelOptions([]codexapp.ModelOption{providerDefaultModelOption(provider)}, listed), nil
		}
	}
	if provider == codexapp.ProviderClaudeCode && m.codexManager != nil {
		// The installed CLI knows what its aliases resolve to; prefer it over a
		// stored catalog that may predate a model release.
		if listed, err := m.codexManager.ClaudeCodeModelCatalog(ctx); err == nil && len(listed) > 0 {
			m.saveEngineerCatalog(ctx, provider, listed, engineerCatalogSource(provider))
			return mergePrelaunchModelOptions(listed, m.recentPrelaunchModelOptions(provider)), nil
		}
	}
	if m.svc != nil && m.svc.Store() != nil {
		catalog, err := m.svc.Store().EngineerModelCatalog(ctx, controlProviderFromCodexProvider(provider))
		if err == nil && len(catalog.Models) > 0 {
			models := []codexapp.ModelOption{providerDefaultModelOption(provider)}
			for _, item := range catalog.Models {
				option := codexapp.ModelOption{ID: item.Model, Model: item.Model, ResolvedModel: item.ResolvedModel, ModelProvider: item.ModelProvider, DisplayName: item.DisplayName, IsDefault: item.IsDefault, DefaultReasoningEffort: item.DefaultReasoningEffort}
				for _, effort := range item.ReasoningEfforts {
					option.SupportedReasoningEfforts = append(option.SupportedReasoningEfforts, codexapp.ReasoningEffortOption{ReasoningEffort: effort})
				}
				models = append(models, option)
			}
			return models, nil
		}
	}
	return m.fallbackPrelaunchEmbeddedModelOptions(ctx, provider), nil
}

// claudePrelaunchModelOptions folds Claude Code's own "default" choice into
// the provider-default row: launching without --model has the same effect.
func claudePrelaunchModelOptions(listed []codexapp.ModelOption) []codexapp.ModelOption {
	options := []codexapp.ModelOption{providerDefaultModelOption(codexapp.ProviderClaudeCode)}
	for _, option := range listed {
		if option.Model == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(option.Model), "default") {
			if label := strings.TrimSpace(option.DisplayName); label != "" {
				options[0].DisplayName += " · " + label
			}
			if description := strings.TrimSpace(option.Description); description != "" {
				options[0].Description += " Currently " + description + "."
			}
			continue
		}
		options = append(options, option)
	}
	return options
}

func (m Model) liveEmbeddedSessionForProvider(provider codexapp.Provider) (codexapp.Session, codexapp.Snapshot, bool) {
	if m.codexManager == nil {
		return nil, codexapp.Snapshot{}, false
	}
	provider = provider.Normalized()
	if provider == "" {
		provider = codexapp.ProviderCodex
	}
	for _, snapshot := range m.codexManager.Snapshots() {
		if snapshot.Closed || embeddedProvider(snapshot) != provider || strings.TrimSpace(snapshot.ProjectPath) == "" {
			continue
		}
		if session, ok := m.codexManager.Session(snapshot.ProjectPath); ok {
			return session, snapshot, true
		}
	}
	return nil, codexapp.Snapshot{}, false
}

func (m Model) fallbackPrelaunchEmbeddedModelOptions(ctx context.Context, provider codexapp.Provider) []codexapp.ModelOption {
	switch provider.Normalized() {
	case codexapp.ProviderClaudeCode:
		return mergePrelaunchModelOptions(
			[]codexapp.ModelOption{providerDefaultModelOption(provider)},
			codexapp.ClaudeCodeModelOptions(),
			m.recentPrelaunchModelOptions(provider),
		)
	case codexapp.ProviderLCAgent:
		settings := m.currentSettingsBaseline()
		cfg := codexapp.LCAgentModelListConfig{
			Provider:         settingsLCAgentMainProvider(settings),
			Model:            settingsLCAgentMainModel(settings),
			IncludeAvailable: true,
			EnvFile:          strings.TrimSpace(settings.LCAgentEnvFile),
			OpenAIAPIKey:     strings.TrimSpace(settings.OpenAIAPIKey),
			OpenRouterAPIKey: strings.TrimSpace(settings.OpenRouterAPIKey),
			DeepSeekAPIKey:   strings.TrimSpace(settings.DeepSeekAPIKey),
			MoonshotAPIKey:   strings.TrimSpace(settings.MoonshotAPIKey),
			XiaomiAPIKey:     strings.TrimSpace(settings.XiaomiAPIKey),
			XiaomiBaseURL:    strings.TrimSpace(settings.XiaomiBaseURL),
			ZaiAPIKey:        strings.TrimSpace(settings.ZaiAPIKey),
			ZaiBaseURL:       strings.TrimSpace(settings.ZaiBaseURL),
			OllamaAPIKey:     strings.TrimSpace(settings.OllamaAPIKey),
			OllamaBaseURL:    strings.TrimSpace(settings.OllamaBaseURL),
			OllamaModel:      strings.TrimSpace(settings.OllamaModel),
			RequestTimeout:   settings.LCAgentRequestTimeout,
		}
		models, err := codexapp.LCAgentModelOptions(ctx, cfg)
		if len(models) > 0 {
			return mergePrelaunchModelOptions([]codexapp.ModelOption{providerDefaultModelOption(provider)}, models)
		}
		if err == nil {
			return mergePrelaunchModelOptions([]codexapp.ModelOption{providerDefaultModelOption(provider)}, m.recentPrelaunchModelOptions(provider))
		}
		return mergePrelaunchModelOptions([]codexapp.ModelOption{providerDefaultModelOption(provider)}, m.recentPrelaunchModelOptions(provider))
	case codexapp.ProviderOpenCode:
		return mergePrelaunchModelOptions(
			[]codexapp.ModelOption{providerDefaultModelOption(provider)},
			m.recentPrelaunchModelOptions(provider),
		)
	default:
		return mergePrelaunchModelOptions(
			[]codexapp.ModelOption{providerDefaultModelOption(provider)},
			codexFallbackModelOptions(),
			m.recentPrelaunchModelOptions(provider),
		)
	}
}

func (m Model) recentPrelaunchModelOptions(provider codexapp.Provider) []codexapp.ModelOption {
	provider = provider.Normalized()
	seen := map[string]struct{}{}
	var ids []string
	if pref, ok := m.embeddedModelPreference(provider); ok && strings.TrimSpace(pref.Model) != "" {
		ids = append(ids, strings.TrimSpace(pref.Model))
	}
	switch provider {
	case codexapp.ProviderClaudeCode:
		ids = append(ids, m.recentClaudeModels...)
	case codexapp.ProviderOpenCode:
		ids = append(ids, m.recentOpenCodeModels...)
	case codexapp.ProviderLCAgent:
		ids = append(ids, m.recentLCAgentModels...)
	default:
		ids = append(ids, m.recentCodexModels...)
	}
	options := make([]codexapp.ModelOption, 0, len(ids))
	for _, id := range ids {
		modelProvider := ""
		modelID := strings.TrimSpace(id)
		if provider == codexapp.ProviderLCAgent {
			modelProvider, modelID = parseLCAgentRecentModelID(id)
		}
		if modelID == "" {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(modelProvider) + "\x00" + modelID)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		option := codexapp.ModelOption{
			ID:            modelID,
			Model:         modelID,
			ModelProvider: strings.TrimSpace(modelProvider),
			DisplayName:   codexapp.ModelDisplayName(provider, modelID),
			Description:   "Recently used " + provider.Label() + " model.",
		}
		if provider == codexapp.ProviderCodex {
			option.SupportedReasoningEfforts = embeddedCodexReasoningOptions(modelID)
			option.DefaultReasoningEffort = "medium"
		}
		options = append(options, option)
	}
	return options
}

func providerDefaultModelOption(provider codexapp.Provider) codexapp.ModelOption {
	provider = provider.Normalized()
	if provider == "" {
		provider = codexapp.ProviderCodex
	}
	return codexapp.ModelOption{
		ID:          "provider-default",
		DisplayName: provider.Label() + " default",
		Description: "Use the provider's configured model and reasoning.",
		IsDefault:   true,
	}
}

func codexFallbackModelOptions() []codexapp.ModelOption {
	return []codexapp.ModelOption{
		{
			ID:                        "gpt-5",
			Model:                     "gpt-5",
			DisplayName:               "GPT-5",
			Description:               "General Codex coding model.",
			SupportedReasoningEfforts: genericEmbeddedReasoningOptions(),
			DefaultReasoningEffort:    "medium",
		},
		{
			ID:                        "gpt-5-codex",
			Model:                     "gpt-5-codex",
			DisplayName:               "GPT-5 Codex",
			Description:               "Codex-optimized coding model.",
			SupportedReasoningEfforts: genericEmbeddedReasoningOptions(),
			DefaultReasoningEffort:    "medium",
		},
	}
}

func genericEmbeddedReasoningOptions() []codexapp.ReasoningEffortOption {
	return []codexapp.ReasoningEffortOption{
		{ReasoningEffort: "low", Description: "Fastest response"},
		{ReasoningEffort: "medium", Description: "Balanced"},
		{ReasoningEffort: "high", Description: "More deliberate"},
	}
}

// embeddedCodexReasoningOptions is the offline guess used only when neither a
// live app-server nor a stored catalog can answer. A live Codex session reports
// supportedReasoningEfforts per model and that passthrough always wins; this
// exists so a recently used GPT-5.6 model is not silently capped at "high"
// while the picker has no better source.
func embeddedCodexReasoningOptions(model string) []codexapp.ReasoningEffortOption {
	options := genericEmbeddedReasoningOptions()
	if !modeladapter.OpenAISupportsMaxReasoningEffort(model) {
		return options
	}
	return append(options,
		codexapp.ReasoningEffortOption{ReasoningEffort: "xhigh", Description: "Extra deliberate"},
		codexapp.ReasoningEffortOption{ReasoningEffort: "max", Description: "Most thorough"},
	)
}

func mergePrelaunchModelOptions(groups ...[]codexapp.ModelOption) []codexapp.ModelOption {
	var out []codexapp.ModelOption
	seen := map[string]struct{}{}
	for _, group := range groups {
		for _, option := range group {
			key := strings.ToLower(strings.TrimSpace(option.ModelProvider) + "\x00" + codexModelOptionKey(option))
			if key == "\x00" {
				continue
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, option)
		}
	}
	return out
}

func (m Model) currentEmbeddedSessionLabel() string {
	if snapshot, ok := m.currentCodexSnapshot(); ok {
		return embeddedProvider(snapshot).Label()
	}
	return "Codex"
}

func (m Model) currentEmbeddedSessionProvider() codexapp.Provider {
	if snapshot, ok := m.currentCodexSnapshot(); ok {
		return embeddedProvider(snapshot)
	}
	return codexapp.ProviderCodex
}

func (m Model) codexModelPickerProvider() codexapp.Provider {
	// An unset provider means "the visible session"; Normalized would turn it
	// into Codex.
	if state := m.codexModelPicker; state != nil && strings.TrimSpace(string(state.Provider)) != "" {
		if provider := state.Provider.Normalized(); provider != "" {
			return provider
		}
	}
	return m.currentEmbeddedSessionProvider()
}

func (m Model) codexModelPickerTitleLabel() string {
	provider := m.codexModelPickerProvider()
	if state := m.codexModelPicker; state != nil {
		switch state.Target {
		case codexModelPickerTargetHandoff:
			return "Handoff / " + provider.Label()
		case codexModelPickerTargetSettings:
			return provider.Label() + " Launch Default"
		case codexModelPickerTargetNewTask:
			return "New Task / " + provider.Label()
		case codexModelPickerTargetWorktreeRecovery:
			return "Merge Recovery / " + provider.Label()
		}
	}
	return provider.Label()
}

func (m Model) codexModelPickerTargetLabel() string {
	if state := m.codexModelPicker; state != nil && state.Target == codexModelPickerTargetHandoff {
		return "handoff"
	}
	return "model"
}

func (m *Model) openCodexModelPickerLoading() {
	m.openCodexModelPickerLoadingFor(codexModelPickerTargetLeader)
}

func (m *Model) openCodexModelPickerLoadingFor(target codexModelPickerTarget) {
	provider := codexapp.Provider("")
	if target == codexModelPickerTargetNewTask && m.newTaskDialog != nil {
		provider = m.newTaskDialog.Provider.Normalized()
	}
	m.openCodexModelPickerLoadingForProvider(target, provider)
}

func (m *Model) openCodexModelPickerLoadingForProvider(target codexModelPickerTarget, provider codexapp.Provider) {
	if strings.TrimSpace(string(provider)) != "" {
		provider = provider.Normalized()
	}
	m.codexModelPicker = &codexModelPickerState{
		Loading:  true,
		Focus:    codexModelPickerFocusFilter,
		Target:   target,
		Provider: provider,
	}
}

func (m *Model) openLoadedCodexModelPicker(models []codexapp.ModelOption) {
	label := m.codexModelPickerProvider().Label()
	if len(models) == 0 {
		m.codexModelPicker = nil
		m.status = "No embedded " + label + " models are available"
		return
	}
	state := &codexModelPickerState{
		Models:         append([]codexapp.ModelOption(nil), models...),
		FilteredModels: append([]codexapp.ModelOption(nil), models...),
		Focus:          codexModelPickerFocusFilter,
	}
	if existing := m.codexModelPicker; existing != nil {
		state.ControlInvocation = existing.ControlInvocation
		state.Target = existing.Target
		if strings.TrimSpace(string(existing.Provider)) != "" {
			state.Provider = existing.Provider.Normalized()
		}
	}

	recentModelIDs := m.recentCodexModels
	switch m.codexModelPickerProvider() {
	case codexapp.ProviderClaudeCode:
		recentModelIDs = m.recentClaudeModels
	case codexapp.ProviderOpenCode:
		recentModelIDs = m.recentOpenCodeModels
	case codexapp.ProviderLCAgent:
		recentModelIDs = m.recentLCAgentModels
	}
	state.RecentModels = codexBuildRecentModels(models, recentModelIDs, 5)

	desiredModel := ""
	desiredModelProvider := ""
	desiredReasoning := ""
	if state.Target == codexModelPickerTargetSettings {
		_, effortField := settingsEmbeddedModelField(m.settingsSelected)
		desiredModel = m.settingsFieldValue(m.settingsSelected)
		desiredReasoning = m.settingsFieldValue(effortField)
	} else if state.Target.prelaunch() {
		if pref, ok := m.embeddedModelPreference(m.codexModelPickerProvider()); ok {
			desiredModel = pref.Model
			desiredModelProvider = pref.ModelProvider
			desiredReasoning = pref.Reasoning
		}
	} else if snapshot, ok := m.currentCodexSnapshot(); ok {
		desiredModel = firstNonEmptyTrimmed(snapshot.PendingModel, snapshot.Model)
		desiredModelProvider = firstNonEmptyTrimmed(snapshot.PendingModelProvider, snapshot.ModelProvider)
		desiredReasoning = firstNonEmptyTrimmed(snapshot.PendingReasoning, snapshot.ReasoningEffort)
	}

	state.ModelIndex = codexModelOptionIndexForProvider(state.FilteredModels, desiredModel, desiredModelProvider)
	if state.ModelIndex < 0 {
		state.ModelIndex = codexDefaultModelOptionIndex(state.FilteredModels)
	}

	if len(state.FilteredModels) > 0 && state.ModelIndex >= 0 && state.ModelIndex < len(state.FilteredModels) {
		selected := state.FilteredModels[state.ModelIndex]
		state.SelectedModel = codexModelOptionKey(selected)
		state.SelectedModelProvider = strings.TrimSpace(selected.ModelProvider)
	}
	if state.RecentIndex < 0 {
		state.RecentIndex = codexModelOptionIndexForProvider(state.RecentModels, state.SelectedModel, state.SelectedModelProvider)
		if state.RecentIndex < 0 {
			state.RecentIndex = 0
		}
	}

	m.codexModelPicker = state
	m.syncCodexModelPickerSelectionWithReasoning(desiredReasoning)
	m.status = "Embedded " + m.codexModelPickerTargetLabel() + " model picker open"
}

func (m *Model) closeCodexModelPicker(status string) {
	m.codexModelPicker = nil
	m.codexLCAgentProviderSetup = nil
	if status != "" {
		m.status = status
	}
}

func (m *Model) closeCodexModelPickerAndReturnToTodo(status string) {
	m.closeCodexModelPicker(status)
	m.defaultTodoProviderAfterCanceledModelPicker()
	m.returnToTodoFromModelPicker()
}

func (m *Model) defaultTodoProviderAfterCanceledModelPicker() {
	launch := m.todoModelPickerLaunch
	m.todoModelPickerLaunch = nil
	if launch == nil {
		return
	}
	projectPath := firstNonEmptyTrimmed(launch.sourceProjectPath, launch.projectPath)
	if projectPath == "" {
		return
	}
	m.setEmbeddedLaunchProviderOverride(projectPath, codexapp.ProviderCodex)
}

func (m *Model) syncCodexModelPickerSelection() {
	m.syncCodexModelPickerSelectionWithReasoning("")
}

func (m *Model) syncCodexModelPickerSelectionWithReasoning(preferredReasoning string) {
	state := m.codexModelPicker
	if state == nil {
		return
	}
	if len(state.FilteredModels) == 0 && len(state.RecentModels) == 0 && len(state.Models) == 0 {
		state.ModelIndex = 0
		state.EffortIndex = 0
		state.SelectedModel = ""
		state.SelectedModelProvider = ""
		return
	}
	if len(state.FilteredModels) > 0 {
		if state.ModelIndex < 0 {
			state.ModelIndex = 0
		}
		if state.ModelIndex >= len(state.FilteredModels) {
			state.ModelIndex = len(state.FilteredModels) - 1
		}
	} else {
		state.ModelIndex = 0
	}
	if len(state.RecentModels) > 0 {
		if state.RecentIndex < 0 {
			state.RecentIndex = 0
		}
		if state.RecentIndex >= len(state.RecentModels) {
			state.RecentIndex = len(state.RecentModels) - 1
		}
	} else {
		state.RecentIndex = 0
	}

	if strings.TrimSpace(preferredReasoning) == "" {
		if selectedEffort, ok := m.currentCodexReasoningOption(); ok {
			preferredReasoning = strings.TrimSpace(selectedEffort.ReasoningEffort)
		}
	}

	selectedModel, ok := m.selectedCodexModelOption()
	if !ok {
		selectedModel, ok = m.codexFallbackModelOption()
	}
	if !ok {
		state.SelectedModel = ""
		state.SelectedModelProvider = ""
		state.EffortIndex = 0
		return
	}
	m.setCodexModelPickerModel(selectedModel, preferredReasoning)
}

func (m Model) currentCodexModelOption() (codexapp.ModelOption, bool) {
	if selected, ok := m.selectedCodexModelOption(); ok {
		return selected, true
	}
	return m.codexFallbackModelOption()
}

func (m Model) selectedCodexModelOption() (codexapp.ModelOption, bool) {
	state := m.codexModelPicker
	if state == nil {
		return codexapp.ModelOption{}, false
	}
	selectedModel := strings.TrimSpace(state.SelectedModel)
	if selectedModel == "" {
		return codexapp.ModelOption{}, false
	}
	if index := codexModelOptionIndexForProvider(state.Models, selectedModel, state.SelectedModelProvider); index >= 0 {
		return state.Models[index], true
	}
	return codexapp.ModelOption{}, false
}

func (m Model) codexFallbackModelOption() (codexapp.ModelOption, bool) {
	state := m.codexModelPicker
	if state == nil {
		return codexapp.ModelOption{}, false
	}
	if state.Focus == codexModelPickerFocusRecent && len(state.RecentModels) > 0 {
		index := state.RecentIndex
		if index < 0 {
			index = 0
		}
		if index >= len(state.RecentModels) {
			index = len(state.RecentModels) - 1
		}
		return state.RecentModels[index], true
	}
	if len(state.FilteredModels) == 0 {
		return codexapp.ModelOption{}, false
	}
	index := state.ModelIndex
	if index < 0 {
		index = 0
	}
	if index >= len(state.FilteredModels) {
		index = len(state.FilteredModels) - 1
	}
	return state.FilteredModels[index], true
}

func (m *Model) setCodexModelPickerModel(option codexapp.ModelOption, preferredReasoning string) {
	state := m.codexModelPicker
	if state == nil {
		return
	}
	key := codexModelOptionKey(option)
	if key == "" {
		return
	}
	state.SelectedModel = key
	state.SelectedModelProvider = strings.TrimSpace(option.ModelProvider)
	if index := codexModelOptionIndexForProvider(state.FilteredModels, key, state.SelectedModelProvider); index >= 0 {
		state.ModelIndex = index
	}
	if index := codexModelOptionIndexForProvider(state.RecentModels, key, state.SelectedModelProvider); index >= 0 {
		state.RecentIndex = index
	}
	efforts := m.codexReasoningOptionsForModel(option)
	if len(efforts) == 0 {
		state.EffortIndex = 0
		return
	}
	if index := codexReasoningOptionIndex(efforts, preferredReasoning); index >= 0 {
		state.EffortIndex = index
		return
	}
	state.EffortIndex = codexDefaultReasoningOptionIndex(option, efforts)
}

func (m Model) currentCodexReasoningOptions() []codexapp.ReasoningEffortOption {
	modelOption, ok := m.currentCodexModelOption()
	if !ok {
		return nil
	}
	return m.codexReasoningOptionsForModel(modelOption)
}

func (m Model) currentCodexReasoningOption() (codexapp.ReasoningEffortOption, bool) {
	options := m.currentCodexReasoningOptions()
	if len(options) == 0 {
		return codexapp.ReasoningEffortOption{}, false
	}
	index := 0
	if state := m.codexModelPicker; state != nil {
		index = state.EffortIndex
	}
	if index < 0 {
		index = 0
	}
	if index >= len(options) {
		index = len(options) - 1
	}
	return options[index], true
}

func (m Model) updateCodexModelPickerMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	state := m.codexModelPicker
	if state == nil {
		return m, nil
	}
	if state.Target == codexModelPickerTargetLeader && state.ControlInvocation == nil && msg.String() == "alt+f" {
		path, manager := m.codexVisibleProject, m.codexManager
		snapshot, ok := m.currentCodexSnapshot()
		if !ok || manager == nil {
			return m, nil
		}
		if task, found := m.agentTaskForProjectPath(path); found && task.ModelSelection.Model != "" {
			m.status = "The delegated task controls this model"
			return m, nil
		}
		m.closeCodexModelPicker("Removing session model pin…")
		return m, func() tea.Msg {
			session, ok := manager.Session(path)
			if !ok {
				return codexActionMsg{projectPath: path, err: codexapp.ErrSessionChanged}
			}
			if current := session.Snapshot(); current.ThreadID != snapshot.ThreadID || embeddedProvider(current) != embeddedProvider(snapshot) {
				return codexActionMsg{projectPath: path, err: codexapp.ErrSessionChanged}
			}
			if err := codexapp.SetSessionModelPin(session, nil); err != nil {
				return codexActionMsg{projectPath: path, err: err}
			}
			return codexActionMsg{projectPath: path, status: "Session unpinned. Saved model scope applies next turn."}
		}
	}
	if state.ControlInvocation != nil && (msg.String() == "esc" || (!state.Loading && len(state.Models) == 0)) {
		return m.cancelControlModelPicker(errControlModelPickerCanceled)
	}
	if state.Target == codexModelPickerTargetHandoff && (msg.String() == "esc" || msg.String() == "ctrl+c") {
		if m.codexHandoffDialog != nil && m.codexHandoffDialog.Direct {
			m.codexHandoffDialog = nil
			m.closeCodexModelPicker("Handoff canceled")
		} else {
			m.closeCodexModelPicker("Choose an agent for the handoff")
		}
		return m, nil
	}

	if state.Loading {
		switch msg.String() {
		case "esc":
			m.closeCodexModelPickerAndReturnToTodo("Embedded " + m.codexModelPickerTargetLabel() + " model picker canceled")
		}
		return m, nil
	}
	if len(state.Models) == 0 {
		m.closeCodexModelPickerAndReturnToTodo("No embedded " + m.codexModelPickerTargetLabel() + " models are available")
		return m, nil
	}

	if state.Focus == codexModelPickerFocusFilter {
		return m.updateCodexModelPickerFilterMode(msg)
	}

	if m.pendingG {
		m.pendingG = false
		if msg.String() == "g" {
			if state.Focus == codexModelPickerFocusEfforts {
				state.EffortIndex = 0
			} else if state.Focus == codexModelPickerFocusRecent {
				state.RecentIndex = 0
			} else {
				state.ModelIndex = 0
			}
			m.syncCodexModelPickerSelection()
			return m, nil
		}
	}

	switch msg.String() {
	case "esc":
		m.closeCodexModelPickerAndReturnToTodo("Embedded " + m.codexModelPickerTargetLabel() + " model picker canceled")
		return m, nil
	case "tab":
		m.codexModelPickerFocusNext()
		return m, nil
	case "shift+tab":
		m.codexModelPickerFocusPrev()
		return m, nil
	case "right", "l":
		if state.Focus == codexModelPickerFocusModels && len(m.currentCodexReasoningOptions()) > 0 {
			state.Focus = codexModelPickerFocusEfforts
			m.status = "Choosing embedded reasoning effort"
		}
		return m, nil
	case "left", "h":
		if state.Focus == codexModelPickerFocusEfforts {
			state.Focus = codexModelPickerFocusModels
			if len(state.FilteredModels) > 0 {
				m.setCodexModelPickerModel(state.FilteredModels[state.ModelIndex], "")
			}
			m.status = "Choosing embedded model"
		}
		return m, nil
	case "up", "k":
		m.moveCodexModelPickerSelection(-1)
		return m, nil
	case "down", "j":
		m.moveCodexModelPickerSelection(1)
		return m, nil
	case "pgup", "ctrl+u":
		m.moveCodexModelPickerSelection(-5)
		return m, nil
	case "pgdown", "ctrl+d":
		m.moveCodexModelPickerSelection(5)
		return m, nil
	case "home":
		if state.Focus == codexModelPickerFocusEfforts {
			state.EffortIndex = 0
		} else if state.Focus == codexModelPickerFocusRecent {
			state.RecentIndex = 0
		} else {
			state.ModelIndex = 0
		}
		m.syncCodexModelPickerSelection()
		return m, nil
	case "end", "G":
		if state.Focus == codexModelPickerFocusEfforts {
			options := m.currentCodexReasoningOptions()
			state.EffortIndex = max(0, len(options)-1)
		} else if state.Focus == codexModelPickerFocusRecent {
			state.RecentIndex = max(0, len(state.RecentModels)-1)
		} else {
			state.ModelIndex = max(0, len(state.FilteredModels)-1)
		}
		m.syncCodexModelPickerSelection()
		return m, nil
	case "g":
		m.pendingG = true
		return m, nil
	case "enter":
		if state.Focus == codexModelPickerFocusRecent && len(state.RecentModels) > 0 {
			if len(m.currentCodexReasoningOptions()) > 0 {
				state.Focus = codexModelPickerFocusEfforts
				m.status = "Choose reasoning effort, then press Enter to apply"
				return m, nil
			}
			return m.applyCodexModelPickerSelection()
		}
		if state.Focus == codexModelPickerFocusModels && len(m.currentCodexReasoningOptions()) > 0 {
			state.Focus = codexModelPickerFocusEfforts
			m.status = "Choose reasoning effort, then press Enter to apply"
			return m, nil
		}
		return m.applyCodexModelPickerSelection()
	case "backspace":
		state.Focus = codexModelPickerFocusFilter
		m.status = "Filter models"
		return m, nil
	}

	return m, nil
}

func (m Model) updateCodexModelPickerFilterMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	state := m.codexModelPicker
	if state == nil {
		return m, nil
	}

	switch msg.String() {
	case "esc":
		m.closeCodexModelPickerAndReturnToTodo("Embedded model picker canceled")
		return m, nil
	case "enter":
		m.focusCodexModelPickerListFromFilter()
		return m, nil
	case "tab":
		m.focusCodexModelPickerListFromFilter()
		return m, nil
	case "pgup", "pageup", "ctrl+u":
		if m.focusCodexModelPickerModelsFromFilter() {
			m.moveCodexModelPickerSelection(-5)
		}
		return m, nil
	case "pgdown", "pagedown", "ctrl+d":
		if m.focusCodexModelPickerModelsFromFilter() {
			m.moveCodexModelPickerSelection(5)
		}
		return m, nil
	case "down", "home", "end":
		if !m.focusCodexModelPickerListFromFilter() {
			return m, nil
		}
		if msg.String() == "end" {
			state = m.codexModelPicker
			if state == nil {
				return m, nil
			}
			if state.Focus == codexModelPickerFocusRecent {
				state.RecentIndex = max(0, len(state.RecentModels)-1)
			} else if state.Focus == codexModelPickerFocusModels {
				state.ModelIndex = max(0, len(state.FilteredModels)-1)
			}
			m.syncCodexModelPickerSelection()
		}
		return m, nil
	case "backspace":
		if len(state.FilterText) > 0 {
			_, size := utf8.DecodeLastRuneInString(state.FilterText)
			state.FilterText = state.FilterText[:len(state.FilterText)-size]
			m.applyCodexModelPickerFilter()
		}
		return m, nil
	case " ":
		state.FilterText += " "
		m.applyCodexModelPickerFilter()
		return m, nil
	default:
		if msg.Type == tea.KeyRunes && !msg.Alt {
			state.FilterText += string(msg.Runes)
			m.applyCodexModelPickerFilter()
			return m, nil
		}
	}

	return m, nil
}

func (m *Model) focusCodexModelPickerModelsFromFilter() bool {
	state := m.codexModelPicker
	if state == nil {
		return false
	}
	if len(state.FilteredModels) > 0 {
		if state.ModelIndex < 0 {
			state.ModelIndex = 0
		}
		if state.ModelIndex >= len(state.FilteredModels) {
			state.ModelIndex = len(state.FilteredModels) - 1
		}
		state.Focus = codexModelPickerFocusModels
		m.setCodexModelPickerModel(state.FilteredModels[state.ModelIndex], "")
		m.status = "Choosing embedded model"
		return true
	}
	if len(state.RecentModels) > 0 {
		if state.RecentIndex < 0 {
			state.RecentIndex = 0
		}
		if state.RecentIndex >= len(state.RecentModels) {
			state.RecentIndex = len(state.RecentModels) - 1
		}
		state.Focus = codexModelPickerFocusRecent
		m.setCodexModelPickerModel(state.RecentModels[state.RecentIndex], "")
		m.status = "Choosing from recent models"
		return true
	}
	return false
}

func (m *Model) focusCodexModelPickerListFromFilter() bool {
	state := m.codexModelPicker
	if state == nil {
		return false
	}
	if (state.Target == codexModelPickerTargetHandoff || state.Target == codexModelPickerTargetSettings || state.Target == codexModelPickerTargetControl) && len(state.FilteredModels) > 0 {
		state.Focus = codexModelPickerFocusModels
		m.status = "Choosing embedded model"
		return true
	}
	if len(state.RecentModels) > 0 {
		state.Focus = codexModelPickerFocusRecent
		m.setCodexModelPickerModel(state.RecentModels[state.RecentIndex], "")
		m.status = "Choosing from recent models"
		return true
	}
	if len(state.FilteredModels) > 0 {
		state.Focus = codexModelPickerFocusModels
		m.setCodexModelPickerModel(state.FilteredModels[state.ModelIndex], "")
		m.status = "Choosing embedded model"
		return true
	}
	return false
}

func (m *Model) applyCodexModelPickerFilter() {
	state := m.codexModelPicker
	if state == nil {
		return
	}
	preferredReasoning := ""
	if selectedEffort, ok := m.currentCodexReasoningOption(); ok {
		preferredReasoning = strings.TrimSpace(selectedEffort.ReasoningEffort)
	}
	state.FilteredModels = codexFilterModels(state.Models, state.FilterText)
	state.ModelIndex = 0
	if len(state.FilteredModels) > 0 {
		m.setCodexModelPickerModel(state.FilteredModels[state.ModelIndex], preferredReasoning)
	} else {
		state.EffortIndex = 0
	}
}

func (m *Model) codexModelPickerFocusNext() {
	state := m.codexModelPicker
	if state == nil {
		return
	}
	switch state.Focus {
	case codexModelPickerFocusFilter:
		if len(state.RecentModels) > 0 {
			state.Focus = codexModelPickerFocusRecent
			m.setCodexModelPickerModel(state.RecentModels[state.RecentIndex], "")
			m.status = "Choosing from recent models"
		} else if len(state.FilteredModels) > 0 {
			state.Focus = codexModelPickerFocusModels
			m.setCodexModelPickerModel(state.FilteredModels[state.ModelIndex], "")
			m.status = "Choosing embedded model"
		}
	case codexModelPickerFocusRecent:
		if len(state.FilteredModels) > 0 {
			state.Focus = codexModelPickerFocusModels
			m.setCodexModelPickerModel(state.FilteredModels[state.ModelIndex], "")
			m.status = "Choosing embedded model"
		} else if len(m.currentCodexReasoningOptions()) > 0 {
			state.Focus = codexModelPickerFocusEfforts
			m.status = "Choosing embedded reasoning effort"
		}
	case codexModelPickerFocusModels:
		if len(m.currentCodexReasoningOptions()) > 0 {
			state.Focus = codexModelPickerFocusEfforts
			m.status = "Choosing embedded reasoning effort"
		}
	case codexModelPickerFocusEfforts:
		state.Focus = codexModelPickerFocusFilter
		m.status = "Filter models"
	}
}

func (m *Model) codexModelPickerFocusPrev() {
	state := m.codexModelPicker
	if state == nil {
		return
	}
	switch state.Focus {
	case codexModelPickerFocusFilter:
		if len(m.currentCodexReasoningOptions()) > 0 {
			state.Focus = codexModelPickerFocusEfforts
			m.status = "Choosing embedded reasoning effort"
		} else if len(state.FilteredModels) > 0 {
			state.Focus = codexModelPickerFocusModels
			m.setCodexModelPickerModel(state.FilteredModels[state.ModelIndex], "")
			m.status = "Choosing embedded model"
		} else if len(state.RecentModels) > 0 {
			state.Focus = codexModelPickerFocusRecent
			m.setCodexModelPickerModel(state.RecentModels[state.RecentIndex], "")
			m.status = "Choosing from recent models"
		}
	case codexModelPickerFocusRecent:
		state.Focus = codexModelPickerFocusFilter
		m.status = "Filter models"
	case codexModelPickerFocusModels:
		if len(state.RecentModels) > 0 {
			state.Focus = codexModelPickerFocusRecent
			m.setCodexModelPickerModel(state.RecentModels[state.RecentIndex], "")
			m.status = "Choosing from recent models"
		} else {
			state.Focus = codexModelPickerFocusFilter
			m.status = "Filter models"
		}
	case codexModelPickerFocusEfforts:
		state.Focus = codexModelPickerFocusModels
		if len(state.FilteredModels) > 0 {
			m.setCodexModelPickerModel(state.FilteredModels[state.ModelIndex], "")
		}
		m.status = "Choosing embedded model"
	}
}

func (m *Model) moveCodexModelPickerSelection(delta int) {
	state := m.codexModelPicker
	if state == nil || delta == 0 {
		return
	}
	switch state.Focus {
	case codexModelPickerFocusEfforts:
		options := m.currentCodexReasoningOptions()
		if len(options) == 0 {
			return
		}
		state.EffortIndex += delta
		if state.EffortIndex < 0 {
			state.EffortIndex = 0
		}
		if state.EffortIndex >= len(options) {
			state.EffortIndex = len(options) - 1
		}
	case codexModelPickerFocusRecent:
		if len(state.RecentModels) == 0 {
			return
		}
		preferredReasoning := ""
		if selectedEffort, ok := m.currentCodexReasoningOption(); ok {
			preferredReasoning = strings.TrimSpace(selectedEffort.ReasoningEffort)
		}
		state.RecentIndex += delta
		if state.RecentIndex < 0 {
			state.RecentIndex = 0
		}
		if state.RecentIndex >= len(state.RecentModels) {
			state.RecentIndex = len(state.RecentModels) - 1
		}
		m.setCodexModelPickerModel(state.RecentModels[state.RecentIndex], preferredReasoning)
	default:
		if len(state.FilteredModels) == 0 {
			return
		}
		preferredReasoning := ""
		if selectedEffort, ok := m.currentCodexReasoningOption(); ok {
			preferredReasoning = strings.TrimSpace(selectedEffort.ReasoningEffort)
		}
		state.ModelIndex += delta
		if state.ModelIndex < 0 {
			state.ModelIndex = 0
		}
		if state.ModelIndex >= len(state.FilteredModels) {
			state.ModelIndex = len(state.FilteredModels) - 1
		}
		m.setCodexModelPickerModel(state.FilteredModels[state.ModelIndex], preferredReasoning)
	}
	m.syncCodexModelPickerSelection()
}

func (m Model) applyCodexModelPickerSelection() (tea.Model, tea.Cmd) {
	modelOption, ok := m.currentCodexModelOption()
	if !ok {
		m.closeCodexModelPickerAndReturnToTodo("No embedded " + m.codexModelPickerTargetLabel() + " choices are available")
		return m, nil
	}
	effort := ""
	reasoningOptions := m.codexReasoningOptionsForModel(modelOption)
	if len(reasoningOptions) > 0 {
		effort = strings.TrimSpace(modelOption.DefaultReasoningEffort)
		if selectedEffort, ok := m.currentCodexReasoningOption(); ok {
			effort = strings.TrimSpace(selectedEffort.ReasoningEffort)
		}
	}
	if state := m.codexModelPicker; state != nil {
		switch state.Target {
		case codexModelPickerTargetControl:
			return m.applyControlModelPickerSelection(modelOption, effort)
		case codexModelPickerTargetHandoff:
			return m.applyCodexHandoffModelPickerSelection(modelOption, effort)
		case codexModelPickerTargetSettings:
			_, effortField := settingsEmbeddedModelField(m.settingsSelected)
			if effortField < 0 || effortField >= len(m.settingsFields) {
				m.closeCodexModelPicker("Launch model settings expired")
				return m, nil
			}
			m.settingsFields[m.settingsSelected].input.SetValue(strings.TrimSpace(modelOption.Model))
			m.settingsFields[effortField].input.SetValue(effort)
			m.closeCodexModelPicker("alt+a toggles all unpinned sessions · ctrl+s confirms the launch default")
			return m, nil
		case codexModelPickerTargetNewTask:
			return m.applyNewTaskModelPickerSelection(modelOption, effort)
		case codexModelPickerTargetWorktreeRecovery:
			return m.applyWorktreeMergeRecoveryModelPickerSelection(modelOption, effort)
		}
	}
	modelName := strings.TrimSpace(modelOption.Model)
	modelProvider := strings.TrimSpace(modelOption.ModelProvider)
	projectPath := strings.TrimSpace(m.codexVisibleProject)
	snapshot, _ := m.currentCodexSnapshot()
	provider := embeddedProvider(snapshot)
	if provider.Normalized() == "" {
		provider = codexapp.ProviderCodex
	}
	if provider == codexapp.ProviderLCAgent && modelProvider != "" && !m.lcagentModelProviderReady(modelProvider) {
		return m.openCodexLCAgentProviderSetup(modelOption, effort)
	}
	m.todoModelPickerLaunch = nil
	perfOpID := m.beginAILatencyOp("Model apply", projectPath, strings.TrimSpace(provider.Label()+" "+modelName+" "+effort))
	m.closeCodexModelPicker("")
	modelLabel := codexapp.ModelDisplayName(provider, modelName)
	m.status = "Staging " + modelLabel + "..."
	manager := m.codexManager
	return m, func() tea.Msg {
		startedAt := time.Now()
		if manager == nil {
			return codexActionMsg{
				projectPath:  projectPath,
				perfOpID:     perfOpID,
				perfDuration: time.Since(startedAt),
				err:          errors.New("embedded session unavailable"),
			}
		}
		session, ok := manager.Session(projectPath)
		if !ok {
			return codexActionMsg{
				projectPath:  projectPath,
				perfOpID:     perfOpID,
				perfDuration: time.Since(startedAt),
				err:          errors.New("embedded session unavailable"),
			}
		}
		if current := session.Snapshot(); current.ThreadID != snapshot.ThreadID || embeddedProvider(current) != provider {
			return codexActionMsg{projectPath: projectPath, perfOpID: perfOpID, perfDuration: time.Since(startedAt), err: codexapp.ErrSessionChanged}
		}
		if provider == codexapp.ProviderLCAgent && modelProvider != "" {
			if staged, ok := session.(interface {
				StageModelProviderOverride(string, string, string) error
			}); ok {
				err := staged.StageModelProviderOverride(modelProvider, modelName, effort)
				if err != nil {
					return codexActionMsg{
						projectPath:  projectPath,
						perfOpID:     perfOpID,
						perfDuration: time.Since(startedAt),
						err:          err,
					}
				}
			} else if err := session.StageModelOverride(modelName, effort); err != nil {
				return codexActionMsg{
					projectPath:  projectPath,
					perfOpID:     perfOpID,
					perfDuration: time.Since(startedAt),
					err:          err,
				}
			}
		} else if err := session.StageModelOverride(modelName, effort); err != nil {
			return codexActionMsg{
				projectPath:  projectPath,
				perfOpID:     perfOpID,
				perfDuration: time.Since(startedAt),
				err:          err,
			}
		}
		if modelName != "" {
			pin := model.AgentTaskModelSelection{Provider: modelSessionSourceFromCodexProvider(provider), Model: modelName, ModelProvider: modelProvider, ReasoningEffort: effort}
			if err := codexapp.SetSessionModelPin(session, &pin); err != nil {
				return codexActionMsg{projectPath: projectPath, err: err}
			}
		}
		status := "Embedded model set to " + modelLabel
		if effort != "" {
			status += " with " + effort + " reasoning for the next prompt"
		} else {
			status += " for the next prompt"
		}
		awaitSettle := true
		if snapshot.Busy {
			status = "Embedded model change to " + modelLabel
			if effort != "" {
				status += " (" + effort + ")"
			}
			status += " is staged for the next fresh prompt"
		}
		if strings.EqualFold(strings.TrimSpace(snapshot.Model), modelName) &&
			(modelProvider == "" || strings.EqualFold(strings.TrimSpace(snapshot.ModelProvider), modelProvider)) &&
			strings.EqualFold(strings.TrimSpace(snapshot.ReasoningEffort), effort) &&
			strings.TrimSpace(snapshot.PendingModel) == "" &&
			strings.TrimSpace(snapshot.PendingModelProvider) == "" &&
			strings.TrimSpace(snapshot.PendingReasoning) == "" {
			status = "Embedded model remains " + modelLabel
			if effort != "" {
				status += " with " + effort + " reasoning"
			}
			awaitSettle = false
		}
		return codexActionMsg{
			projectPath:   projectPath,
			status:        status,
			provider:      provider,
			model:         modelName,
			modelProvider: modelProvider,
			reasoning:     effort,
			awaitSettle:   awaitSettle,
			perfOpID:      perfOpID,
			perfDuration:  time.Since(startedAt),
		}
	}
}

func (m Model) applyNewTaskModelPickerSelection(modelOption codexapp.ModelOption, effort string) (tea.Model, tea.Cmd) {
	provider := m.codexModelPickerProvider()
	if dialog := m.newTaskDialog; dialog != nil {
		dialog.Provider = provider
		dialog.ProviderDefaultLabel = ""
	}
	return m.applyPrelaunchModelPickerSelection(modelOption, effort, "New Task")
}

func (m Model) applyWorktreeMergeRecoveryModelPickerSelection(modelOption codexapp.ModelOption, effort string) (tea.Model, tea.Cmd) {
	provider := m.codexModelPickerProvider()
	if dialog := m.worktreeMergeRecoveryDialog; dialog != nil {
		dialog.Provider = provider
	}
	return m.applyPrelaunchModelPickerSelection(modelOption, effort, "Worktree recovery")
}

func (m Model) applyPrelaunchModelPickerSelection(modelOption codexapp.ModelOption, effort, launchLabel string) (tea.Model, tea.Cmd) {
	provider := m.codexModelPickerProvider()
	modelName := strings.TrimSpace(modelOption.Model)
	modelProvider := strings.TrimSpace(modelOption.ModelProvider)
	if provider == codexapp.ProviderLCAgent && modelName != "" && modelProvider != "" && !m.lcagentModelProviderReady(modelProvider) {
		return m.openCodexLCAgentProviderSetup(modelOption, effort)
	}
	// This picker edits the launch default. Changing a confirmed provider-wide
	// target needs an explicit scope review in Settings.
	if t := m.currentSettingsBaseline().EmbeddedTarget(string(provider)); t.Follow && (t.Model != modelName || t.Route != modelProvider && provider == codexapp.ProviderLCAgent) {
		m.closeCodexModelPicker("Model unchanged. Change the shared model in Settings → Providers & Models, or pin a session with /model.")
		return m, nil
	}
	m.closeCodexModelPicker("")
	if modelName == "" {
		m.clearEmbeddedModelPreference(provider)
		m.status = launchLabel + " will use the " + provider.Label() + " default model"
		return m, m.saveEmbeddedModelPreferencesCmd()
	}
	m.rememberEmbeddedModelPreference(provider, modelName, effort, modelProvider)
	m.recordRecentModel(provider, modelName, modelProvider)
	m.status = launchLabel + " " + provider.Label() + " model set to " + codexapp.ModelDisplayName(provider, modelName)
	if effort != "" {
		m.status += " with " + effort + " reasoning"
	}
	return m, m.saveEmbeddedModelPreferencesCmd()
}

func (m Model) renderCodexModelPickerOverlay(body string, bodyW, bodyH int) string {
	panel := m.renderCodexModelPicker(bodyW, bodyH)
	panelWidth := lipgloss.Width(panel)
	panelHeight := lipgloss.Height(panel)
	left := max(0, (bodyW-panelWidth)/2)
	top := max(0, (bodyH-panelHeight)/4)
	return overlayBlock(body, panel, bodyW, bodyH, left, top)
}

func (m Model) renderCodexModelPicker(bodyW, bodyH int) string {
	maxHeight := bodyH - 8
	if maxHeight < 20 {
		maxHeight = 20
	}
	panelWidth := min(bodyW, min(max(72, bodyW-10), 108))
	panelInnerWidth := max(36, panelWidth-4)
	content := m.renderCodexModelPickerContent(panelInnerWidth, maxHeight)
	return renderDialogPanel(panelWidth, panelInnerWidth, content)
}

func (m Model) renderCodexModelPickerContent(width, maxHeight int) string {
	state := m.codexModelPicker
	targetLabel := m.codexModelPickerTargetLabel()
	titleLabel := m.codexModelPickerTitleLabel()
	header := []string{
		commandPaletteTitleStyle.Render("Embedded Model Picker (" + titleLabel + ")"),
		renderDialogAction("Enter", "apply", commitActionKeyStyle, commitActionTextStyle) + "   " +
			renderDialogAction("Tab", "focus", navigateActionKeyStyle, navigateActionTextStyle) + "   " +
			renderDialogAction("PgUp/PgDn", "page", navigateActionKeyStyle, navigateActionTextStyle) + "   " +
			renderDialogAction("Esc", "close", cancelActionKeyStyle, cancelActionTextStyle),
		"",
	}

	if state == nil || state.Loading {
		header = append(header, commandPaletteHintStyle.Render(spinnerFrames[m.spinnerFrame%len(spinnerFrames)]+" Loading available embedded "+targetLabel+" choices..."))
		return strings.Join(header, "\n")
	}
	if len(state.Models) == 0 {
		header = append(header, commandPaletteHintStyle.Render("No embedded "+targetLabel+" choices are available."))
		return strings.Join(header, "\n")
	}

	if state.Target == codexModelPickerTargetLeader {
		header = append(header, commandPaletteHintStyle.Render("Enter pins this session · alt+f removes a user pin"))
	}
	if state.Target.prelaunch() && state.Target != codexModelPickerTargetSettings {
		current := m.embeddedModelLabelForProject("", m.codexModelPickerProvider())
		if current != "" {
			header = append(header, detailValueStyle.Render("Current preference: "+current))
			header = append(header, "")
		}
	} else if snapshot, ok := m.currentCodexSnapshot(); ok && state.Target != codexModelPickerTargetSettings {
		current := codexapp.ModelDisplayName(embeddedProvider(snapshot), firstNonEmptyTrimmed(snapshot.PendingModel, snapshot.Model))
		currentReasoning := firstNonEmptyTrimmed(snapshot.PendingReasoning, snapshot.ReasoningEffort)
		currentLabel := "Current"
		currentReasoningOption := ""
		if options := m.currentCodexReasoningOptions(); len(options) > 0 {
			currentReasoningOption = firstNonEmptyTrimmed(currentReasoning)
		}
		if current != "" {
			parts := []string{currentLabel + ": " + current}
			if currentReasoningOption != "" {
				parts = append(parts, "Reasoning: "+currentReasoningOption)
			}
			header = append(header, detailValueStyle.Render(strings.Join(parts, "  ")))
			header = append(header, "")
		}
	}

	// Column widths: left gets 60%, right gets the rest, with a separator gap.
	const sepWidth = 3 // " │ "
	leftWidth := max(24, (width*60)/100)
	rightWidth := max(20, width-leftWidth-sepWidth)

	// ── Left column: filter + recent + models ──
	leftLines := []string{}

	filterLabel := "Filter: "
	filterValue := state.FilterText
	if state.Focus == codexModelPickerFocusFilter {
		filterValue += "█"
	}
	filterLine := filterLabel + filterValue
	if len(filterLine) > leftWidth {
		filterLine = filterLine[:leftWidth]
	}
	leftLines = append(leftLines, commandPaletteRowStyle.Render(filterLine))
	leftLines = append(leftLines, "")

	if len(state.RecentModels) > 0 {
		leftLines = append(leftLines, commandPaletteTitleStyle.Render("Recent"))
		start, end := codexPickerWindowFor(state.RecentIndex, len(state.RecentModels), 5)
		selectedModel, _ := m.currentCodexModelOption()
		for i := start; i < end; i++ {
			leftLines = append(leftLines, m.renderCodexModelPickerRow(state.RecentModels[i], codexSameModelOption(state.RecentModels[i], selectedModel), leftWidth, state.Focus == codexModelPickerFocusRecent))
		}
		leftLines = append(leftLines, "")
	}

	leftLines = append(leftLines, commandPaletteTitleStyle.Render("Models"))
	if len(state.FilteredModels) == 0 {
		leftLines = append(leftLines, commandPaletteHintStyle.Render("No models match filter."))
	} else {
		headerRows := len(header) + len(leftLines)
		modelLimit := maxHeight - headerRows - 4
		if modelLimit < 5 {
			modelLimit = 5
		}
		if modelLimit > 12 {
			modelLimit = 12
		}
		start, end := codexPickerWindowFor(state.ModelIndex, len(state.FilteredModels), modelLimit)
		if start > 0 {
			leftLines = append(leftLines, commandPaletteHintStyle.Render(fmt.Sprintf("↑ %d more", start)))
		}
		selectedModel, _ := m.currentCodexModelOption()
		for i := start; i < end; i++ {
			leftLines = append(leftLines, m.renderCodexModelPickerRow(state.FilteredModels[i], codexSameModelOption(state.FilteredModels[i], selectedModel), leftWidth, state.Focus == codexModelPickerFocusModels))
		}
		if end < len(state.FilteredModels) {
			leftLines = append(leftLines, commandPaletteHintStyle.Render(fmt.Sprintf("↓ %d more", len(state.FilteredModels)-end)))
		}
	}

	rightLines := []string{}

	selectedModel, _ := m.currentCodexModelOption()
	if selected := codexModelPickerSelectedStatus(selectedModel); selected != "" {
		rightLines = append(rightLines, commandPaletteTitleStyle.Render("Selected"))
		rightLines = append(rightLines, commandPaletteHintStyle.Render(selected))
	}

	options := m.currentCodexReasoningOptions()
	if len(options) > 0 {
		if len(rightLines) > 0 {
			rightLines = append(rightLines, "")
		}
		rightLines = append(rightLines, commandPaletteTitleStyle.Render("Reasoning"))
		for i, option := range options {
			rightLines = append(rightLines, m.renderCodexReasoningPickerRow(option, i == state.EffortIndex, rightWidth))
		}
	}

	if description := strings.TrimSpace(selectedModel.Description); description != "" {
		rightLines = append(rightLines, "")
		rightLines = append(rightLines, commandPaletteTitleStyle.Render("About"))
		rightLines = append(rightLines, commandPaletteHintStyle.Render(description))
	}
	if m.codexModelPickerProvider() == codexapp.ProviderLCAgent {
		if provider := strings.TrimSpace(selectedModel.ModelProvider); provider != "" {
			state, style, detail := lcagentCredentialSmokeCheckForProvider(m.currentSettingsBaseline(), provider)
			if detail != "" {
				rightLines = append(rightLines, "")
				rightLines = append(rightLines, commandPaletteTitleStyle.Render("Connection"))
				rightLines = append(rightLines, style.Render(state+" - "+detail))
			}
		}
	}

	// Pad columns to equal height, then join side-by-side.
	leftCol := strings.Join(leftLines, "\n")
	rightCol := strings.Join(rightLines, "\n")
	leftH := lipgloss.Height(leftCol)
	rightH := lipgloss.Height(rightCol)
	targetH := max(leftH, rightH)
	if leftH < targetH {
		leftCol += strings.Repeat("\n", targetH-leftH)
	}
	if rightH < targetH {
		rightCol += strings.Repeat("\n", targetH-rightH)
	}

	leftRendered := lipgloss.NewStyle().Width(leftWidth).Render(leftCol)
	rightRendered := lipgloss.NewStyle().Width(rightWidth).Render(rightCol)
	sep := lipgloss.NewStyle().
		Foreground(dialogPanelBorderColor).
		Render(strings.Repeat("│\n", targetH-1) + "│")
	columns := lipgloss.JoinHorizontal(lipgloss.Top, leftRendered, " ", sep, " ", rightRendered)

	header = append(header, columns)
	return strings.Join(header, "\n")
}

func (m Model) renderCodexModelPickerRow(option codexapp.ModelOption, selected bool, width int, focused bool) string {
	parts := []string{}
	label := strings.TrimSpace(option.DisplayName)
	if label == "" {
		label = strings.TrimSpace(option.Model)
	}
	parts = append(parts, label)
	if modelName := strings.TrimSpace(option.Model); modelName != "" && !strings.EqualFold(modelName, label) {
		parts = append(parts, modelName)
	}
	// Claude Code's own "default" choice already names itself.
	if option.IsDefault && option.Model != "" && !strings.EqualFold(strings.TrimSpace(option.Model), "default") {
		parts = append(parts, "default")
	}
	if m.codexModelPickerProvider() == codexapp.ProviderLCAgent {
		if provider := strings.TrimSpace(option.ModelProvider); provider != "" {
			parts = append(parts, settingsLCAgentProviderOptionLabel(provider))
			if !m.lcagentModelProviderReady(provider) {
				parts = append(parts, "setup")
			}
		}
	}
	row := strings.Join(parts, "  ")
	if selected {
		prefix := "> "
		if focused {
			prefix = "> "
		} else {
			prefix = "* "
		}
		return commandPaletteSelectStyle.Width(width).Render(prefix + truncateText(row, max(12, width-2)))
	}
	return commandPaletteRowStyle.Width(width).Render("  " + truncateText(row, max(12, width-2)))
}

func (m Model) renderCodexReasoningPickerRow(option codexapp.ReasoningEffortOption, selected bool, width int) string {
	row := strings.TrimSpace(option.ReasoningEffort)
	if desc := strings.TrimSpace(option.Description); desc != "" {
		row += "  " + desc
	}
	if selected {
		prefix := "> "
		if m.codexModelPicker != nil && m.codexModelPicker.Focus == codexModelPickerFocusEfforts {
			prefix = "> "
		} else {
			prefix = "* "
		}
		return commandPaletteSelectStyle.Width(width).Render(prefix + truncateText(row, max(12, width-2)))
	}
	return commandPaletteRowStyle.Width(width).Render("  " + truncateText(row, max(12, width-2)))
}

func codexModelOptionIndexForProvider(models []codexapp.ModelOption, desired, desiredProvider string) int {
	desired = strings.TrimSpace(desired)
	if desired == "" {
		return -1
	}
	desiredProvider = strings.ToLower(strings.TrimSpace(desiredProvider))
	for i, option := range models {
		if desiredProvider != "" && strings.ToLower(strings.TrimSpace(option.ModelProvider)) != desiredProvider {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(option.Model), desired) || strings.EqualFold(strings.TrimSpace(option.DisplayName), desired) {
			return i
		}
	}
	if desiredProvider != "" {
		return codexModelOptionIndexForProvider(models, desired, "")
	}
	return -1
}

func codexModelOptionKey(option codexapp.ModelOption) string {
	return firstNonEmptyTrimmed(option.Model, option.DisplayName, option.ID)
}

func codexSameModelOption(left, right codexapp.ModelOption) bool {
	leftKey := codexModelOptionKey(left)
	rightKey := codexModelOptionKey(right)
	if leftKey == "" || rightKey == "" || !strings.EqualFold(leftKey, rightKey) {
		return false
	}
	leftProvider := strings.TrimSpace(left.ModelProvider)
	rightProvider := strings.TrimSpace(right.ModelProvider)
	return leftProvider == "" || rightProvider == "" || strings.EqualFold(leftProvider, rightProvider)
}

func codexDefaultModelOptionIndex(models []codexapp.ModelOption) int {
	for i, option := range models {
		if option.IsDefault {
			return i
		}
	}
	return 0
}

func codexReasoningOptionsFor(option codexapp.ModelOption) []codexapp.ReasoningEffortOption {
	if len(option.SupportedReasoningEfforts) == 0 {
		if effort := strings.TrimSpace(option.DefaultReasoningEffort); effort != "" {
			return []codexapp.ReasoningEffortOption{{
				ReasoningEffort: effort,
				Description:     "Default reasoning effort",
			}}
		}
		return nil
	}
	return append([]codexapp.ReasoningEffortOption(nil), option.SupportedReasoningEfforts...)
}

func (m Model) codexReasoningOptionsForModel(option codexapp.ModelOption) []codexapp.ReasoningEffortOption {
	if len(option.SupportedReasoningEfforts) == 0 &&
		strings.TrimSpace(option.DefaultReasoningEffort) != "" {
		if efforts := codexapp.LCAgentReasoningEffortOptionsForModel(option.ModelProvider, option.Model); len(efforts) > 0 {
			return efforts
		}
	}
	return codexReasoningOptionsFor(option)
}

func codexReasoningOptionIndex(options []codexapp.ReasoningEffortOption, desired string) int {
	desired = strings.TrimSpace(desired)
	if desired == "" {
		return -1
	}
	for i, option := range options {
		if strings.EqualFold(strings.TrimSpace(option.ReasoningEffort), desired) {
			return i
		}
	}
	return -1
}

func codexDefaultReasoningOptionIndex(modelOption codexapp.ModelOption, options []codexapp.ReasoningEffortOption) int {
	if len(options) == 0 {
		return 0
	}
	if index := codexReasoningOptionIndex(options, modelOption.DefaultReasoningEffort); index >= 0 {
		return index
	}
	return 0
}

func codexPickerWindowFor(selected, total, limit int) (int, int) {
	if total <= 0 {
		return 0, 0
	}
	if limit <= 0 || limit > total {
		limit = total
	}
	start := 0
	if selected >= limit {
		start = selected - limit + 1
	}
	maxStart := total - limit
	if start > maxStart {
		start = maxStart
	}
	if start < 0 {
		start = 0
	}
	return start, start + limit
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func codexBuildRecentModels(models []codexapp.ModelOption, recentIDs []string, maxRecent int) []codexapp.ModelOption {
	if len(recentIDs) == 0 || len(models) == 0 || maxRecent <= 0 {
		return nil
	}
	var recent []codexapp.ModelOption
	for _, id := range recentIDs {
		provider, modelID := parseLCAgentRecentModelID(id)
		modelID = strings.TrimSpace(modelID)
		if modelID == "" {
			continue
		}
		if model, ok := codexFindRecentModelOption(models, provider, modelID); ok {
			recent = append(recent, model)
			if len(recent) >= maxRecent {
				break
			}
		}
	}
	return recent
}

func codexFindRecentModelOption(models []codexapp.ModelOption, provider, modelID string) (codexapp.ModelOption, bool) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	modelID = strings.TrimSpace(modelID)
	for _, model := range models {
		if provider != "" && strings.ToLower(strings.TrimSpace(model.ModelProvider)) != provider {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(model.Model), modelID) {
			return model, true
		}
	}
	if provider != "" {
		return codexFindRecentModelOption(models, "", modelID)
	}
	return codexapp.ModelOption{}, false
}

func codexFilterModels(models []codexapp.ModelOption, filter string) []codexapp.ModelOption {
	filter = strings.TrimSpace(filter)
	if filter == "" {
		return models
	}
	var filtered []codexapp.ModelOption
	for _, model := range models {
		if fuzzyfilter.Match(filter, codexModelOptionSearchCandidates(model)...) {
			filtered = append(filtered, model)
		}
	}
	return filtered
}

func codexModelOptionSearchCandidates(option codexapp.ModelOption) []string {
	provider := strings.TrimSpace(option.ModelProvider)
	candidates := []string{
		option.DisplayName,
		option.Model,
		option.ID,
		option.Description,
		provider,
	}
	if provider != "" {
		candidates = append(candidates, settingsLCAgentProviderOptionLabel(provider))
	}
	return candidates
}

func codexModelPickerSelectedStatus(option codexapp.ModelOption) string {
	model := firstNonEmptyTrimmed(option.Model, option.DisplayName, option.ID)
	if model == "" {
		return ""
	}
	label := firstNonEmptyTrimmed(option.DisplayName, option.Model, option.ID)
	parts := []string{}
	if provider := strings.TrimSpace(option.ModelProvider); provider != "" {
		parts = append(parts, settingsLCAgentProviderOptionLabel(provider))
	}
	if !strings.EqualFold(label, model) {
		parts = append(parts, label)
	}
	parts = append(parts, model)
	if option.IsDefault {
		parts = append(parts, "default")
	}
	if effort := strings.TrimSpace(option.DefaultReasoningEffort); effort != "" {
		parts = append(parts, "default reasoning: "+effort)
	}
	return strings.Join(parts, " / ")
}
