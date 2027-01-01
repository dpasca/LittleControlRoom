package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"lcroom/internal/browserctl"
	"lcroom/internal/claudecli"
	"lcroom/internal/codexcli"
	"lcroom/internal/todocapture"
)

const editableSettingsBackupRetention = 10

type EditableSettings struct {
	AIBackend                 AIBackend
	BossChatBackend           AIBackend
	BossChatModel             string
	BossHelmModel             string
	BossHelmReasoning         string
	BossUtilityModel          string
	BossUtilityReasoning      string
	BossChatOllamaThinking    bool
	OpenAIAPIKey              string
	OpenRouterAPIKey          string
	OpenRouterModel           string
	DeepSeekAPIKey            string
	DeepSeekModel             string
	MoonshotAPIKey            string
	MoonshotModel             string
	XiaomiBaseURL             string
	XiaomiAPIKey              string
	XiaomiModel               string
	ZaiBaseURL                string
	ZaiAPIKey                 string
	ZaiModel                  string
	ProjectReasoningEffort    string
	MLXBaseURL                string
	MLXAPIKey                 string
	MLXModel                  string
	OllamaBaseURL             string
	OllamaAPIKey              string
	OllamaModel               string
	IncludePaths              []string
	ExcludePaths              []string
	ExcludeProjectPatterns    []string
	PrivacyPatterns           []string
	EmbeddedCodexModel        string
	EmbeddedCodexReasoning    string
	EmbeddedClaudeModel       string
	EmbeddedClaudeReasoning   string
	EmbeddedClaudeOutputStyle string
	EmbeddedOpenCodeModel     string
	EmbeddedOpenCodeReasoning string
	EmbeddedLCAgentModel      string
	EmbeddedLCAgentReasoning  string
	OpenCodeModelTier         string
	EmbeddedFollowModels      []string
	RecentCodexModels         []string
	RecentClaudeModels        []string
	RecentOpenCodeModels      []string
	RecentLCAgentModels       []string
	RecentLCAgentSelections   []LCAgentModelSelection
	LCAgentPath               string
	LCAgentEnvFile            string
	LCAgentRoutePreset        string
	LCAgentProvider           string
	LCAgentAuto               string
	LCAgentAdminWrite         bool
	LCAgentToolProfile        string
	LCAgentContextProfile     string
	LCAgentRequestTimeout     time.Duration
	LCAgentUtilityProvider    string
	LCAgentUtilityModel       string
	LCAgentUtilityReasoning   string
	LCAgentVisionProvider     string
	LCAgentVisionModel        string
	LCAgentVisionReasoning    string
	LCAgentMainVisionProvider string
	LCAgentMainVisionModel    string
	LCAgentWebSearchBackend   string
	LCAgentWebSearchAPIKey    string
	LCAgentWebSearchEngineID  string
	LCAgentWebSearchURL       string
	ClaudePermissionMode      claudecli.PermissionMode
	CodexLaunchPreset         codexcli.Preset
	ConflictResolverProvider  ConflictResolverProvider
	PlaywrightPolicy          browserctl.Policy
	PlaywrightCleanupPolicy   browserctl.ManagedPlaywrightCleanupPolicy
	AgentInstructionsEnabled  bool
	EngineerTodoCaptureMode   todocapture.CaptureMode
	ScanInterval              time.Duration
	ActiveThreshold           time.Duration
	StuckThreshold            time.Duration
	MobileEnabled             bool
	MobileInputEnabled        bool
	MobileListenAddress       string
	HideReasoningSections     bool
	UserName                  string
	PrivacyMode               bool
}

func EditableSettingsFromAppConfig(cfg AppConfig) EditableSettings {
	return EditableSettings{
		AIBackend:                 cfg.EffectiveAIBackend(),
		BossChatBackend:           cfg.EffectiveBossChatBackend(),
		BossChatModel:             cfg.BossChatModel,
		BossHelmModel:             firstNonEmptyTrimmed(cfg.BossHelmModel, cfg.BossChatModel),
		BossHelmReasoning:         cfg.BossHelmReasoning,
		BossUtilityModel:          cfg.BossUtilityModel,
		BossUtilityReasoning:      cfg.BossUtilityReasoning,
		BossChatOllamaThinking:    cfg.BossChatOllamaThinking,
		OpenAIAPIKey:              cfg.OpenAIAPIKey,
		OpenRouterAPIKey:          cfg.OpenRouterAPIKey,
		OpenRouterModel:           cfg.OpenRouterModel,
		DeepSeekAPIKey:            cfg.DeepSeekAPIKey,
		DeepSeekModel:             cfg.DeepSeekModel,
		MoonshotAPIKey:            cfg.MoonshotAPIKey,
		MoonshotModel:             cfg.MoonshotModel,
		XiaomiBaseURL:             cfg.XiaomiBaseURL,
		XiaomiAPIKey:              cfg.XiaomiAPIKey,
		XiaomiModel:               cfg.XiaomiModel,
		ZaiBaseURL:                cfg.ZaiBaseURL,
		ZaiAPIKey:                 cfg.ZaiAPIKey,
		ZaiModel:                  cfg.ZaiModel,
		ProjectReasoningEffort:    cfg.ProjectReasoningEffort,
		MLXBaseURL:                cfg.MLXBaseURL,
		MLXAPIKey:                 cfg.MLXAPIKey,
		MLXModel:                  cfg.MLXModel,
		OllamaBaseURL:             cfg.OllamaBaseURL,
		OllamaAPIKey:              cfg.OllamaAPIKey,
		OllamaModel:               cfg.OllamaModel,
		IncludePaths:              append([]string(nil), cfg.IncludePaths...),
		ExcludePaths:              append([]string(nil), cfg.ExcludePaths...),
		ExcludeProjectPatterns:    append([]string(nil), cfg.ExcludeProjectPatterns...),
		EmbeddedCodexModel:        cfg.EmbeddedCodexModel,
		EmbeddedCodexReasoning:    cfg.EmbeddedCodexReasoning,
		EmbeddedClaudeModel:       cfg.EmbeddedClaudeModel,
		EmbeddedClaudeReasoning:   cfg.EmbeddedClaudeReasoning,
		EmbeddedClaudeOutputStyle: cfg.EmbeddedClaudeOutputStyle,
		EmbeddedOpenCodeModel:     cfg.EmbeddedOpenCodeModel,
		EmbeddedOpenCodeReasoning: cfg.EmbeddedOpenCodeReasoning,
		EmbeddedLCAgentModel:      cfg.EmbeddedLCAgentModel,
		EmbeddedLCAgentReasoning:  cfg.EmbeddedLCAgentReasoning,
		OpenCodeModelTier:         cfg.OpenCodeModelTier,
		EmbeddedFollowModels:      append([]string(nil), cfg.EmbeddedFollowModels...),
		RecentCodexModels:         append([]string(nil), cfg.RecentCodexModels...),
		RecentClaudeModels:        append([]string(nil), cfg.RecentClaudeModels...),
		RecentOpenCodeModels:      append([]string(nil), cfg.RecentOpenCodeModels...),
		RecentLCAgentModels:       append([]string(nil), cfg.RecentLCAgentModels...),
		RecentLCAgentSelections:   append([]LCAgentModelSelection(nil), cfg.RecentLCAgentSelections...),
		LCAgentPath:               cfg.LCAgentPath,
		LCAgentEnvFile:            cfg.LCAgentEnvFile,
		LCAgentRoutePreset:        cfg.LCAgentRoutePreset,
		LCAgentProvider:           cfg.LCAgentProvider,
		LCAgentAuto:               cfg.LCAgentAuto,
		LCAgentAdminWrite:         cfg.LCAgentAdminWrite,
		LCAgentToolProfile:        cfg.LCAgentToolProfile,
		LCAgentContextProfile:     cfg.LCAgentContextProfile,
		LCAgentRequestTimeout:     cfg.LCAgentRequestTimeout,
		LCAgentUtilityProvider:    cfg.LCAgentUtilityProvider,
		LCAgentUtilityModel:       cfg.LCAgentUtilityModel,
		LCAgentUtilityReasoning:   cfg.LCAgentUtilityReasoning,
		LCAgentVisionProvider:     cfg.LCAgentVisionProvider,
		LCAgentVisionModel:        cfg.LCAgentVisionModel,
		LCAgentVisionReasoning:    cfg.LCAgentVisionReasoning,
		LCAgentMainVisionProvider: cfg.LCAgentMainVisionProvider,
		LCAgentMainVisionModel:    cfg.LCAgentMainVisionModel,
		LCAgentWebSearchBackend:   cfg.LCAgentWebSearchBackend,
		LCAgentWebSearchAPIKey:    cfg.LCAgentWebSearchAPIKey,
		LCAgentWebSearchEngineID:  cfg.LCAgentWebSearchEngineID,
		LCAgentWebSearchURL:       cfg.LCAgentWebSearchURL,
		ClaudePermissionMode:      cfg.ClaudePermissionMode,
		CodexLaunchPreset:         cfg.CodexLaunchPreset,
		ConflictResolverProvider:  NormalizeConflictResolverProvider(cfg.ConflictResolverProvider),
		PlaywrightPolicy:          cfg.PlaywrightPolicy.Normalize(),
		PlaywrightCleanupPolicy:   cfg.PlaywrightCleanupPolicy,
		AgentInstructionsEnabled:  cfg.AgentInstructionsEnabled,
		EngineerTodoCaptureMode:   todocapture.NormalizeCaptureMode(cfg.EngineerTodoCaptureMode),
		ScanInterval:              cfg.ScanInterval,
		ActiveThreshold:           cfg.ActiveThreshold,
		StuckThreshold:            cfg.StuckThreshold,
		MobileEnabled:             cfg.MobileEnabled,
		MobileInputEnabled:        cfg.MobileInputEnabled,
		MobileListenAddress:       cfg.MobileListenAddress,
		HideReasoningSections:     cfg.HideReasoningSections,
		PrivacyMode:               cfg.PrivacyMode, UserName: cfg.UserName,
	}
}

func AppConfigFromEditableSettings(base AppConfig, settings EditableSettings) AppConfig {
	cfg := base
	settingsValue := reflect.ValueOf(settings)
	cfgValue := reflect.ValueOf(&cfg).Elem()
	settingsType := settingsValue.Type()
	for i := 0; i < settingsValue.NumField(); i++ {
		settingsField := settingsType.Field(i)
		cfgField := cfgValue.FieldByName(settingsField.Name)
		if !cfgField.IsValid() || !cfgField.CanSet() {
			continue
		}
		value := settingsValue.Field(i)
		if value.Type().AssignableTo(cfgField.Type()) {
			cfgField.Set(value)
		}
	}
	return cfg
}

func (s EditableSettings) OpenAICompatibleModel(backend AIBackend) string {
	switch backend {
	case AIBackendOpenAIAPI:
		return backend.DefaultProjectModel()
	case AIBackendOpenRouter:
		return trimmedOrDefault(s.OpenRouterModel, backend.DefaultProjectModel())
	case AIBackendDeepSeek:
		return trimmedOrDefault(s.DeepSeekModel, backend.DefaultProjectModel())
	case AIBackendMoonshot:
		return trimmedOrDefault(s.MoonshotModel, backend.DefaultProjectModel())
	case AIBackendXiaomi:
		return trimmedOrDefault(s.XiaomiModel, backend.DefaultProjectModel())
	case AIBackendZai:
		return trimmedOrDefault(s.ZaiModel, backend.DefaultProjectModel())
	case AIBackendMLX:
		return strings.TrimSpace(s.MLXModel)
	case AIBackendOllama:
		return strings.TrimSpace(s.OllamaModel)
	default:
		return ""
	}
}

func (s *EditableSettings) SetOpenAICompatibleModel(backend AIBackend, model string) {
	if s == nil {
		return
	}
	model = strings.TrimSpace(model)
	switch backend {
	case AIBackendOpenRouter:
		s.OpenRouterModel = model
	case AIBackendDeepSeek:
		s.DeepSeekModel = model
	case AIBackendMoonshot:
		s.MoonshotModel = model
	case AIBackendXiaomi:
		s.XiaomiModel = model
	case AIBackendZai:
		s.ZaiModel = model
	case AIBackendMLX:
		s.MLXModel = model
	case AIBackendOllama:
		s.OllamaModel = model
	}
}

func firstNonEmptyTrimmed(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func NormalizeEditableSettings(settings EditableSettings) EditableSettings {
	migrateLCAgentBalancedPreset(&settings.LCAgentRoutePreset, &settings.LCAgentProvider, &settings.EmbeddedLCAgentModel, &settings.EmbeddedLCAgentReasoning, &settings.LCAgentAuto)
	if len(settings.IncludePaths) == 0 {
		settings.IncludePaths = append([]string(nil), Default().IncludePaths...)
	}
	settings.ProjectReasoningEffort = strings.TrimSpace(settings.ProjectReasoningEffort)
	settings.BossHelmReasoning = strings.ToLower(strings.TrimSpace(settings.BossHelmReasoning))
	settings.BossUtilityReasoning = strings.ToLower(strings.TrimSpace(settings.BossUtilityReasoning))
	settings.LCAgentUtilityReasoning = strings.ToLower(strings.TrimSpace(settings.LCAgentUtilityReasoning))
	settings.LCAgentVisionReasoning = strings.ToLower(strings.TrimSpace(settings.LCAgentVisionReasoning))
	if mode, err := claudecli.ParsePermissionMode(string(settings.ClaudePermissionMode)); err == nil {
		settings.ClaudePermissionMode = mode
	}
	settings.ConflictResolverProvider = NormalizeConflictResolverProvider(settings.ConflictResolverProvider)
	settings.EngineerTodoCaptureMode = todocapture.NormalizeCaptureMode(settings.EngineerTodoCaptureMode)
	if settings.PlaywrightCleanupPolicy == (browserctl.ManagedPlaywrightCleanupPolicy{}) {
		settings.PlaywrightCleanupPolicy = browserctl.DefaultManagedPlaywrightCleanupPolicy()
	}
	settings.UserName = strings.TrimSpace(settings.UserName)
	settings.MobileListenAddress = strings.TrimSpace(settings.MobileListenAddress)
	if settings.MobileListenAddress == "" {
		settings.MobileListenAddress = DefaultMobileListenAddress
	}
	bossBackend := ResolveBossChatBackend(settings.BossChatBackend, settings.OpenAIAPIKey)
	settings.BossChatModel = NormalizeModelForBackend(bossBackend, settings.BossChatModel)
	settings.BossHelmModel = NormalizeModelForBackend(bossBackend, settings.BossHelmModel)
	settings.BossUtilityModel = NormalizeModelForBackend(bossBackend, settings.BossUtilityModel)
	settings.DeepSeekModel = NormalizeModelForProvider("deepseek", settings.DeepSeekModel)
	settings.MoonshotModel = NormalizeModelForProvider("moonshot", settings.MoonshotModel)
	settings.XiaomiModel = NormalizeModelForProvider("xiaomi", settings.XiaomiModel)
	settings.EmbeddedLCAgentModel = normalizeLCAgentModelForProvider(lcagentEffectiveMainProvider(settings.LCAgentRoutePreset, settings.LCAgentProvider), settings.EmbeddedLCAgentModel)
	settings.RecentLCAgentSelections = normalizeRecentLCAgentSelections(settings.RecentLCAgentSelections)
	settings.LCAgentUtilityModel = normalizeLCAgentModelForProvider(lcagentEffectiveUtilityProvider(settings.LCAgentRoutePreset, settings.LCAgentProvider, settings.LCAgentUtilityProvider), settings.LCAgentUtilityModel)
	settings.LCAgentVisionModel = normalizeLCAgentModelForProvider(lcagentEffectiveVisionProvider(settings.LCAgentRoutePreset, settings.LCAgentProvider, settings.LCAgentVisionProvider), settings.LCAgentVisionModel)
	return settings
}

func normalizeRecentLCAgentSelections(values []LCAgentModelSelection) []LCAgentModelSelection {
	const limit = 5
	out := make([]LCAgentModelSelection, 0, min(len(values), limit))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value.Provider = strings.ToLower(strings.TrimSpace(value.Provider))
		value.Model = normalizeLCAgentModelForProvider(value.Provider, value.Model)
		value.Reasoning = strings.ToLower(strings.TrimSpace(value.Reasoning))
		if value.Provider == "" || value.Model == "" {
			continue
		}
		key := value.Provider + "\x00" + strings.ToLower(value.Model) + "\x00" + value.Reasoning
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, value)
		if len(out) >= limit {
			break
		}
	}
	return out
}

func lcagentEffectiveMainProvider(routePreset, provider string) string {
	return firstNonEmptyTrimmed(lcagentRoutePresetProvider(routePreset), provider, "openrouter")
}

func lcagentEffectiveUtilityProvider(routePreset, mainProvider, utilityProvider string) string {
	value, err := parseLCAgentUtilityProvider(utilityProvider)
	if err != nil || value == "main" {
		return lcagentEffectiveMainProvider(routePreset, mainProvider)
	}
	return value
}

func lcagentEffectiveVisionProvider(routePreset, mainProvider, visionProvider string) string {
	value, err := parseLCAgentVisionProvider(visionProvider)
	if err != nil {
		return ""
	}
	if value == "main" {
		return lcagentEffectiveMainProvider(routePreset, mainProvider)
	}
	if value == "off" {
		return ""
	}
	return value
}

func lcagentRoutePresetProvider(preset string) string {
	switch strings.ToLower(strings.TrimSpace(preset)) {
	case "quality":
		return "openai"
	case "balanced", "cheap-scout", "cheap", "scout":
		return "deepseek"
	case "mimo-2.5-pro", "mimo-2.5-pro-low", "mimo-2.5-pro-high", "mimo-2.5-pro-max", "mimo", "mimo-pro", "mimo25pro", "mimo-25-pro", "xiaomi", "xiaomi-mimo":
		return "xiaomi"
	default:
		return ""
	}
}

func normalizeLCAgentModelForProvider(provider, model string) string {
	return NormalizeModelForProvider(provider, model)
}

func ParseEditableSettings(aiBackend AIBackend, bossChatBackend AIBackend, openAIAPIKeyRaw, openRouterAPIKeyRaw, deepSeekAPIKeyRaw, moonshotAPIKeyRaw, xiaomiBaseURLRaw, xiaomiAPIKeyRaw, xiaomiModelRaw, bossHelmModelRaw, bossUtilityModelRaw, bossChatOllamaThinkingRaw, mlxBaseURLRaw, mlxAPIKeyRaw, mlxModelRaw, ollamaBaseURLRaw, ollamaAPIKeyRaw, ollamaModelRaw, includeRaw, excludeRaw, excludeProjectPatternsRaw, privacyPatternsRaw, claudePermissionModeRaw, codexLaunchPresetRaw, playwrightManagementModeRaw, playwrightDefaultBrowserRaw, playwrightLoginModeRaw, playwrightIsolationScopeRaw, hideReasoningSectionsRaw, privacyModeRaw, openCodeModelTierRaw, lcagentPathRaw, lcagentEnvFileRaw, lcagentRoutePresetRaw, lcagentProviderRaw, lcagentAutoRaw, lcagentAdminWriteRaw, lcagentToolProfileRaw, lcagentContextProfileRaw, lcagentRequestTimeoutRaw, lcagentUtilityProviderRaw, lcagentUtilityModelRaw, lcagentVisionProviderRaw, lcagentVisionModelRaw, lcagentWebSearchBackendRaw, lcagentWebSearchAPIKeyRaw, lcagentWebSearchEngineIDRaw, lcagentWebSearchURLRaw, activeRaw, stuckRaw, intervalRaw, mobileEnabledRaw, mobileInputEnabledRaw, mobileListenAddressRaw string) (EditableSettings, error) {
	parsedBackend, err := ParseAIBackend(string(aiBackend))
	if err != nil {
		return EditableSettings{}, err
	}
	parsedBossChatBackend, err := ParseBossChatBackend(string(bossChatBackend))
	if err != nil {
		return EditableSettings{}, err
	}
	openAIAPIKey := strings.TrimSpace(openAIAPIKeyRaw)
	openRouterAPIKey := strings.TrimSpace(openRouterAPIKeyRaw)
	deepSeekAPIKey := strings.TrimSpace(deepSeekAPIKeyRaw)
	moonshotAPIKey := strings.TrimSpace(moonshotAPIKeyRaw)
	xiaomiBaseURL := strings.TrimSpace(xiaomiBaseURLRaw)
	xiaomiAPIKey := strings.TrimSpace(xiaomiAPIKeyRaw)
	xiaomiModel := strings.TrimSpace(xiaomiModelRaw)
	bossHelmModel := strings.TrimSpace(bossHelmModelRaw)
	bossUtilityModel := strings.TrimSpace(bossUtilityModelRaw)
	bossChatOllamaThinking := Default().BossChatOllamaThinking
	if strings.TrimSpace(bossChatOllamaThinkingRaw) != "" {
		var err error
		bossChatOllamaThinking, err = parseOptionalConfigBool(bossChatOllamaThinkingRaw, "boss_chat_ollama_thinking")
		if err != nil {
			return EditableSettings{}, err
		}
	}
	mlxBaseURL := strings.TrimSpace(mlxBaseURLRaw)
	mlxAPIKey := strings.TrimSpace(mlxAPIKeyRaw)
	mlxModel := strings.TrimSpace(mlxModelRaw)
	ollamaBaseURL := strings.TrimSpace(ollamaBaseURLRaw)
	ollamaAPIKey := strings.TrimSpace(ollamaAPIKeyRaw)
	ollamaModel := strings.TrimSpace(ollamaModelRaw)
	lcagentPath, err := expandHome(strings.TrimSpace(lcagentPathRaw))
	if err != nil {
		return EditableSettings{}, fmt.Errorf("lcagent path: %w", err)
	}
	lcagentEnvFile, err := expandHome(strings.TrimSpace(lcagentEnvFileRaw))
	if err != nil {
		return EditableSettings{}, fmt.Errorf("lcagent env file: %w", err)
	}
	lcagentRoutePreset, err := parseLCAgentRoutePreset(lcagentRoutePresetRaw)
	if err != nil {
		return EditableSettings{}, err
	}
	lcagentProvider, err := parseLCAgentProvider(lcagentProviderRaw)
	if err != nil {
		return EditableSettings{}, err
	}
	lcagentAuto, err := parseLCAgentAuto(lcagentAutoRaw)
	if err != nil {
		return EditableSettings{}, err
	}
	lcagentAdminWrite, err := parseOptionalConfigBool(lcagentAdminWriteRaw, "lcagent_admin_write")
	if err != nil {
		return EditableSettings{}, err
	}
	lcagentToolProfile, err := parseLCAgentToolProfile(lcagentToolProfileRaw)
	if err != nil {
		return EditableSettings{}, err
	}
	lcagentContextProfile, err := parseLCAgentContextProfile(lcagentContextProfileRaw)
	if err != nil {
		return EditableSettings{}, err
	}
	lcagentRequestTimeout, err := parseConfigDuration(strings.TrimSpace(lcagentRequestTimeoutRaw), "lcagent_request_timeout")
	if err != nil {
		return EditableSettings{}, err
	}
	lcagentUtilityProvider, err := parseLCAgentUtilityProvider(lcagentUtilityProviderRaw)
	if err != nil {
		return EditableSettings{}, err
	}
	lcagentVisionProvider, err := parseLCAgentVisionProvider(lcagentVisionProviderRaw)
	if err != nil {
		return EditableSettings{}, err
	}
	lcagentWebSearchBackend, err := parseLCAgentWebSearchBackend(lcagentWebSearchBackendRaw)
	if err != nil {
		return EditableSettings{}, err
	}

	includePaths, err := expandAndSplitPaths(includeRaw)
	if err != nil {
		return EditableSettings{}, fmt.Errorf("include paths: %w", err)
	}
	excludePaths, err := expandAndSplitPaths(excludeRaw)
	if err != nil {
		return EditableSettings{}, fmt.Errorf("exclude paths: %w", err)
	}
	excludeProjectPatterns := normalizeProjectPatterns(strings.Split(excludeProjectPatternsRaw, ","))
	claudePermissionMode, err := claudecli.ParsePermissionMode(claudePermissionModeRaw)
	if err != nil {
		return EditableSettings{}, fmt.Errorf("Claude permission mode: %w", err)
	}
	codexLaunchPreset, err := codexcli.ParsePreset(codexLaunchPresetRaw)
	if err != nil {
		return EditableSettings{}, fmt.Errorf("codex launch preset: %w", err)
	}
	playwrightManagementMode, err := browserctl.ParseManagementMode(playwrightManagementModeRaw)
	if err != nil {
		return EditableSettings{}, err
	}
	playwrightDefaultBrowser, err := browserctl.ParseBrowserMode(playwrightDefaultBrowserRaw)
	if err != nil {
		return EditableSettings{}, err
	}
	playwrightLoginMode, err := browserctl.ParseLoginMode(playwrightLoginModeRaw)
	if err != nil {
		return EditableSettings{}, err
	}
	playwrightIsolationScope, err := browserctl.ParseIsolationScope(playwrightIsolationScopeRaw)
	if err != nil {
		return EditableSettings{}, err
	}

	hideReasoningSections := strings.EqualFold(strings.TrimSpace(hideReasoningSectionsRaw), "true")
	privacyMode := strings.EqualFold(strings.TrimSpace(privacyModeRaw), "true")

	active, err := parseConfigDuration(strings.TrimSpace(activeRaw), "active-threshold")
	if err != nil {
		return EditableSettings{}, err
	}

	stuck, err := parseConfigDuration(strings.TrimSpace(stuckRaw), "stuck-threshold")
	if err != nil {
		return EditableSettings{}, err
	}

	interval, err := parseConfigDuration(strings.TrimSpace(intervalRaw), "interval")
	if err != nil {
		return EditableSettings{}, err
	}
	mobileEnabled := Default().MobileEnabled
	if strings.TrimSpace(mobileEnabledRaw) != "" {
		mobileEnabled, err = parseOptionalConfigBool(mobileEnabledRaw, "mobile_enabled")
		if err != nil {
			return EditableSettings{}, err
		}
	}
	mobileInputEnabled := Default().MobileInputEnabled
	if strings.TrimSpace(mobileInputEnabledRaw) != "" {
		mobileInputEnabled, err = parseOptionalConfigBool(mobileInputEnabledRaw, "mobile_input_enabled")
		if err != nil {
			return EditableSettings{}, err
		}
	}
	mobileListenAddress := strings.TrimSpace(mobileListenAddressRaw)
	if mobileListenAddress == "" {
		mobileListenAddress = DefaultMobileListenAddress
	}

	settings := EditableSettings{
		AIBackend:              parsedBackend,
		BossChatBackend:        parsedBossChatBackend,
		BossHelmModel:          bossHelmModel,
		BossUtilityModel:       bossUtilityModel,
		BossChatOllamaThinking: bossChatOllamaThinking,
		OpenAIAPIKey:           openAIAPIKey,
		OpenRouterAPIKey:       openRouterAPIKey,
		DeepSeekAPIKey:         deepSeekAPIKey,
		MoonshotAPIKey:         moonshotAPIKey,
		XiaomiBaseURL:          xiaomiBaseURL,
		XiaomiAPIKey:           xiaomiAPIKey,
		XiaomiModel:            xiaomiModel,
		MLXBaseURL:             mlxBaseURL,
		MLXAPIKey:              mlxAPIKey,
		MLXModel:               mlxModel,
		OllamaBaseURL:          ollamaBaseURL,
		OllamaAPIKey:           ollamaAPIKey,
		OllamaModel:            ollamaModel,
		IncludePaths:           includePaths,
		ExcludePaths:           excludePaths,
		ExcludeProjectPatterns: excludeProjectPatterns,
		ClaudePermissionMode:   claudePermissionMode,
		CodexLaunchPreset:      codexLaunchPreset,
		PlaywrightPolicy: browserctl.Policy{
			ManagementMode:     playwrightManagementMode,
			DefaultBrowserMode: playwrightDefaultBrowser,
			LoginMode:          playwrightLoginMode,
			IsolationScope:     playwrightIsolationScope,
		},
		PlaywrightCleanupPolicy:  browserctl.DefaultManagedPlaywrightCleanupPolicy(),
		EngineerTodoCaptureMode:  Default().EngineerTodoCaptureMode,
		OpenCodeModelTier:        strings.TrimSpace(openCodeModelTierRaw),
		LCAgentPath:              lcagentPath,
		LCAgentEnvFile:           lcagentEnvFile,
		LCAgentRoutePreset:       lcagentRoutePreset,
		LCAgentProvider:          lcagentProvider,
		LCAgentAuto:              lcagentAuto,
		LCAgentAdminWrite:        lcagentAdminWrite,
		LCAgentToolProfile:       lcagentToolProfile,
		LCAgentContextProfile:    lcagentContextProfile,
		LCAgentRequestTimeout:    lcagentRequestTimeout,
		LCAgentUtilityProvider:   lcagentUtilityProvider,
		LCAgentUtilityModel:      strings.TrimSpace(lcagentUtilityModelRaw),
		LCAgentVisionProvider:    lcagentVisionProvider,
		LCAgentVisionModel:       strings.TrimSpace(lcagentVisionModelRaw),
		LCAgentWebSearchBackend:  lcagentWebSearchBackend,
		LCAgentWebSearchAPIKey:   strings.TrimSpace(lcagentWebSearchAPIKeyRaw),
		LCAgentWebSearchEngineID: strings.TrimSpace(lcagentWebSearchEngineIDRaw),
		LCAgentWebSearchURL:      strings.TrimSpace(lcagentWebSearchURLRaw),
		HideReasoningSections:    hideReasoningSections,
		PrivacyMode:              privacyMode,
		ScanInterval:             interval,
		ActiveThreshold:          active,
		StuckThreshold:           stuck,
		MobileEnabled:            mobileEnabled,
		MobileInputEnabled:       mobileInputEnabled,
		MobileListenAddress:      mobileListenAddress,
	}
	if err := validateEditableSettings(settings); err != nil {
		return EditableSettings{}, err
	}
	return NormalizeEditableSettings(settings), nil
}

func SaveEditableSettings(path string, settings EditableSettings) error {
	settings = NormalizeEditableSettings(settings)
	if err := validateEditableSettings(settings); err != nil {
		return err
	}
	if err := checkEditableSettingsModelPairs(settings); err != nil {
		return err
	}
	if path == "" {
		return fmt.Errorf("config path is required")
	}
	var fileOnly struct {
		CodexReviewChosen bool         `toml:"codex_review_chosen,omitempty"`
		PrivateReaders    *[]string    `toml:"private_readers,omitempty"`
		OwnerBoards       []OwnerBoard `toml:"owner_boards,omitempty"`
	}
	if err := readOptionalConfigFields(path, &fileOnly); err != nil {
		return err
	}
	encoded, err := toml.Marshal(fileOnly)
	if err != nil {
		return fmt.Errorf("encode file-only settings: %w", err)
	}
	content := renderEditableSettings(settings) + string(encoded)
	return installSettings(path, content)
}

func installSettings(path, content string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}

	tempFile, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp config file: %w", err)
	}
	tempPath := tempFile.Name()
	defer func() {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
	}()

	if _, err := tempFile.WriteString(content); err != nil {
		return fmt.Errorf("write temp config file: %w", err)
	}
	if err := tempFile.Chmod(0o600); err != nil {
		return fmt.Errorf("chmod temp config file: %w", err)
	}
	if err := tempFile.Close(); err != nil {
		return fmt.Errorf("close temp config file: %w", err)
	}
	if err := backupExistingEditableSettings(path); err != nil {
		return fmt.Errorf("backup existing config file: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("install config file: %w", err)
	}
	return nil
}

func backupExistingEditableSettings(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	backupPath := fmt.Sprintf("%s.%s.bak", path, time.Now().UTC().Format("20060102-150405.000000000"))
	if err := os.WriteFile(backupPath, raw, 0o600); err != nil {
		return err
	}
	_, err = CleanupEditableSettingsBackups(path)
	return err
}

// CleanupEditableSettingsBackups retains a small recovery set for one exact
// config path instead of allowing timestamped backups to grow without bound.
func CleanupEditableSettingsBackups(path string) (int, error) {
	path = filepath.Clean(strings.TrimSpace(path))
	if path == "" || path == "." {
		return 0, nil
	}
	dir := filepath.Dir(path)
	base := filepath.Base(path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, fmt.Errorf("read config backup directory: %w", err)
	}
	type backupFile struct {
		path    string
		name    string
		modTime time.Time
	}
	backups := []backupFile{}
	prefix := base + "."
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".bak") {
			continue
		}
		timestamp := strings.TrimSuffix(strings.TrimPrefix(name, prefix), ".bak")
		if _, err := time.Parse("20060102-150405.000000000", timestamp); err != nil {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return 0, fmt.Errorf("inspect config backup %s: %w", name, err)
		}
		backups = append(backups, backupFile{
			path:    filepath.Join(dir, name),
			name:    name,
			modTime: info.ModTime(),
		})
	}
	if len(backups) <= editableSettingsBackupRetention {
		return 0, nil
	}
	sort.Slice(backups, func(i, j int) bool {
		if backups[i].modTime.Equal(backups[j].modTime) {
			return backups[i].name < backups[j].name
		}
		return backups[i].modTime.Before(backups[j].modTime)
	})
	removeCount := len(backups) - editableSettingsBackupRetention
	for i := 0; i < removeCount; i++ {
		if err := os.Remove(backups[i].path); err != nil && !os.IsNotExist(err) {
			return i, fmt.Errorf("remove old config backup %s: %w", backups[i].name, err)
		}
	}
	return removeCount, nil
}

func validateEditableSettings(settings EditableSettings) error {
	cfg := AppConfigFromEditableSettings(Default(), settings)
	cfg.BossChatModel = strings.TrimSpace(settings.BossChatModel)
	cfg.BossHelmModel = strings.TrimSpace(settings.BossHelmModel)
	cfg.BossHelmReasoning = strings.TrimSpace(settings.BossHelmReasoning)
	cfg.BossUtilityModel = strings.TrimSpace(settings.BossUtilityModel)
	cfg.BossUtilityReasoning = strings.TrimSpace(settings.BossUtilityReasoning)
	cfg.OpenRouterModel = strings.TrimSpace(settings.OpenRouterModel)
	cfg.DeepSeekModel = strings.TrimSpace(settings.DeepSeekModel)
	cfg.MoonshotModel = strings.TrimSpace(settings.MoonshotModel)
	cfg.XiaomiBaseURL = strings.TrimSpace(settings.XiaomiBaseURL)
	cfg.XiaomiModel = strings.TrimSpace(settings.XiaomiModel)
	cfg.ProjectReasoningEffort = strings.TrimSpace(settings.ProjectReasoningEffort)
	cfg.EmbeddedCodexModel = strings.TrimSpace(settings.EmbeddedCodexModel)
	cfg.EmbeddedCodexReasoning = strings.TrimSpace(settings.EmbeddedCodexReasoning)
	cfg.EmbeddedClaudeModel = strings.TrimSpace(settings.EmbeddedClaudeModel)
	cfg.EmbeddedClaudeReasoning = strings.TrimSpace(settings.EmbeddedClaudeReasoning)
	cfg.EmbeddedClaudeOutputStyle = strings.TrimSpace(settings.EmbeddedClaudeOutputStyle)
	cfg.EmbeddedOpenCodeModel = strings.TrimSpace(settings.EmbeddedOpenCodeModel)
	cfg.EmbeddedOpenCodeReasoning = strings.TrimSpace(settings.EmbeddedOpenCodeReasoning)
	cfg.EmbeddedLCAgentModel = strings.TrimSpace(settings.EmbeddedLCAgentModel)
	cfg.EmbeddedLCAgentReasoning = strings.TrimSpace(settings.EmbeddedLCAgentReasoning)
	cfg.OpenCodeModelTier = strings.TrimSpace(settings.OpenCodeModelTier)
	cfg.LCAgentPath = strings.TrimSpace(settings.LCAgentPath)
	cfg.LCAgentEnvFile = strings.TrimSpace(settings.LCAgentEnvFile)
	cfg.LCAgentRoutePreset = strings.TrimSpace(settings.LCAgentRoutePreset)
	cfg.LCAgentProvider = strings.TrimSpace(settings.LCAgentProvider)
	cfg.LCAgentAuto = strings.TrimSpace(settings.LCAgentAuto)
	cfg.LCAgentAdminWrite = settings.LCAgentAdminWrite
	cfg.LCAgentToolProfile = strings.TrimSpace(settings.LCAgentToolProfile)
	cfg.LCAgentContextProfile = strings.TrimSpace(settings.LCAgentContextProfile)
	cfg.LCAgentRequestTimeout = settings.LCAgentRequestTimeout
	if cfg.LCAgentRequestTimeout <= 0 {
		cfg.LCAgentRequestTimeout = Default().LCAgentRequestTimeout
	}
	cfg.LCAgentUtilityProvider = strings.TrimSpace(settings.LCAgentUtilityProvider)
	cfg.LCAgentUtilityModel = strings.TrimSpace(settings.LCAgentUtilityModel)
	cfg.LCAgentUtilityReasoning = strings.TrimSpace(settings.LCAgentUtilityReasoning)
	cfg.LCAgentVisionProvider = strings.TrimSpace(settings.LCAgentVisionProvider)
	cfg.LCAgentVisionModel = strings.TrimSpace(settings.LCAgentVisionModel)
	cfg.LCAgentVisionReasoning = strings.TrimSpace(settings.LCAgentVisionReasoning)
	cfg.LCAgentWebSearchBackend = strings.TrimSpace(settings.LCAgentWebSearchBackend)
	cfg.LCAgentWebSearchAPIKey = strings.TrimSpace(settings.LCAgentWebSearchAPIKey)
	cfg.LCAgentWebSearchEngineID = strings.TrimSpace(settings.LCAgentWebSearchEngineID)
	cfg.LCAgentWebSearchURL = strings.TrimSpace(settings.LCAgentWebSearchURL)
	cfg.MobileListenAddress = strings.TrimSpace(settings.MobileListenAddress)
	if cfg.MobileListenAddress == "" {
		cfg.MobileListenAddress = DefaultMobileListenAddress
	}
	cfg.PlaywrightPolicy = settings.PlaywrightPolicy.Normalize()
	cfg.ConflictResolverProvider = NormalizeConflictResolverProvider(settings.ConflictResolverProvider)
	cfg.AgentInstructionsEnabled = settings.AgentInstructionsEnabled
	cfg.EngineerTodoCaptureMode = todocapture.NormalizeCaptureMode(settings.EngineerTodoCaptureMode)
	return validate(cfg)
}

// checkEditableSettingsModelPairs refuses a provider/model divergence at the
// point of writing.
//
// It deliberately lives on the write path rather than in
// validateEditableSettings, which also runs during parse: the settings UI has
// its own mismatch check with copy written for that dialog, and failing the
// parse would pre-empt it with a blunter message. This is the backstop for
// every path that does not go through that dialog.
func checkEditableSettingsModelPairs(settings EditableSettings) error {
	if mismatches := settings.ModelMismatches(); len(mismatches) > 0 {
		return errors.New(mismatches[0].Detail())
	}
	return nil
}

// ModelMismatches reports provider/model divergences in an in-flight settings
// value, so the UI can show a live health indicator without going through a save.
func (s EditableSettings) ModelMismatches() []ModelMismatch {
	cfg := AppConfigFromEditableSettings(Default(), s)
	cfg.BossChatModel = strings.TrimSpace(s.BossChatModel)
	cfg.BossHelmModel = strings.TrimSpace(s.BossHelmModel)
	cfg.BossUtilityModel = strings.TrimSpace(s.BossUtilityModel)
	return cfg.ModelMismatches()
}

func parseConfigDuration(raw, label string) (time.Duration, error) {
	if raw == "" {
		return 0, fmt.Errorf("%s is required", label)
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", label, err)
	}
	return d, nil
}

func parseOptionalConfigBool(raw, label string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "":
		return false, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, fmt.Errorf("%s must be true or false", label)
	}
}

func renderEditableSettings(settings EditableSettings) string {
	lines := []string{}
	if settings.AIBackend != AIBackendUnset {
		lines = append(lines, fmt.Sprintf("ai_backend = %s", strconv.Quote(string(settings.AIBackend))), "")
	}
	if settings.BossChatBackend != AIBackendUnset {
		lines = append(lines, fmt.Sprintf("boss_chat_backend = %s", strconv.Quote(string(settings.BossChatBackend))))
	}
	if value := strings.TrimSpace(firstNonEmptyTrimmed(settings.BossHelmModel, settings.BossChatModel)); value != "" {
		lines = append(lines, fmt.Sprintf("boss_helm_model = %s", strconv.Quote(value)))
	}
	lines = append(lines, fmt.Sprintf("boss_helm_reasoning_effort = %s", strconv.Quote(strings.TrimSpace(settings.BossHelmReasoning))))
	if value := strings.TrimSpace(settings.BossUtilityModel); value != "" {
		lines = append(lines, fmt.Sprintf("boss_utility_model = %s", strconv.Quote(value)))
	}
	lines = append(lines, fmt.Sprintf("boss_utility_reasoning_effort = %s", strconv.Quote(strings.TrimSpace(settings.BossUtilityReasoning))))
	bossChatOllamaThinkingDiffersFromDefault := settings.BossChatOllamaThinking != Default().BossChatOllamaThinking
	if settings.BossChatBackend == AIBackendOllama || bossChatOllamaThinkingDiffersFromDefault {
		lines = append(lines, fmt.Sprintf("boss_chat_ollama_thinking = %t", settings.BossChatOllamaThinking))
	}
	lines = append(lines, "")
	if settings.OpenAIAPIKey != "" {
		lines = append(lines, fmt.Sprintf("openai_api_key = %s", strconv.Quote(settings.OpenAIAPIKey)))
	}
	if settings.OpenRouterAPIKey != "" {
		lines = append(lines, fmt.Sprintf("openrouter_api_key = %s", strconv.Quote(settings.OpenRouterAPIKey)))
	}
	if value := strings.TrimSpace(settings.OpenRouterModel); value != "" {
		lines = append(lines, fmt.Sprintf("openrouter_model = %s", strconv.Quote(value)))
	}
	if settings.DeepSeekAPIKey != "" {
		lines = append(lines, fmt.Sprintf("deepseek_api_key = %s", strconv.Quote(settings.DeepSeekAPIKey)))
	}
	if value := strings.TrimSpace(settings.DeepSeekModel); value != "" {
		lines = append(lines, fmt.Sprintf("deepseek_model = %s", strconv.Quote(value)))
	}
	if settings.MoonshotAPIKey != "" {
		lines = append(lines, fmt.Sprintf("moonshot_api_key = %s", strconv.Quote(settings.MoonshotAPIKey)))
	}
	if value := strings.TrimSpace(settings.MoonshotModel); value != "" {
		lines = append(lines, fmt.Sprintf("moonshot_model = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.XiaomiBaseURL); value != "" {
		lines = append(lines, fmt.Sprintf("xiaomi_base_url = %s", strconv.Quote(value)))
	}
	if settings.XiaomiAPIKey != "" {
		lines = append(lines, fmt.Sprintf("xiaomi_api_key = %s", strconv.Quote(settings.XiaomiAPIKey)))
	}
	if value := strings.TrimSpace(settings.XiaomiModel); value != "" {
		lines = append(lines, fmt.Sprintf("xiaomi_model = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.ZaiBaseURL); value != "" {
		lines = append(lines, fmt.Sprintf("zai_base_url = %s", strconv.Quote(value)))
	}
	if settings.ZaiAPIKey != "" {
		lines = append(lines, fmt.Sprintf("zai_api_key = %s", strconv.Quote(settings.ZaiAPIKey)))
	}
	if value := strings.TrimSpace(settings.ZaiModel); value != "" {
		lines = append(lines, fmt.Sprintf("zai_model = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.ProjectReasoningEffort); value != "" {
		lines = append(lines, fmt.Sprintf("project_reasoning_effort = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.MLXBaseURL); value != "" {
		lines = append(lines, fmt.Sprintf("mlx_base_url = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.MLXAPIKey); value != "" {
		lines = append(lines, fmt.Sprintf("mlx_api_key = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.MLXModel); value != "" {
		lines = append(lines, fmt.Sprintf("mlx_model = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.OllamaBaseURL); value != "" {
		lines = append(lines, fmt.Sprintf("ollama_base_url = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.OllamaAPIKey); value != "" {
		lines = append(lines, fmt.Sprintf("ollama_api_key = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.OllamaModel); value != "" {
		lines = append(lines, fmt.Sprintf("ollama_model = %s", strconv.Quote(value)))
	}
	if settings.OpenAIAPIKey != "" ||
		strings.TrimSpace(settings.OpenRouterAPIKey) != "" ||
		strings.TrimSpace(settings.OpenRouterModel) != "" ||
		strings.TrimSpace(settings.DeepSeekAPIKey) != "" ||
		strings.TrimSpace(settings.DeepSeekModel) != "" ||
		strings.TrimSpace(settings.MoonshotAPIKey) != "" ||
		strings.TrimSpace(settings.MoonshotModel) != "" ||
		strings.TrimSpace(settings.XiaomiBaseURL) != "" ||
		strings.TrimSpace(settings.XiaomiAPIKey) != "" ||
		strings.TrimSpace(settings.XiaomiModel) != "" ||
		strings.TrimSpace(settings.ZaiBaseURL) != "" ||
		strings.TrimSpace(settings.ZaiAPIKey) != "" ||
		strings.TrimSpace(settings.ZaiModel) != "" ||
		strings.TrimSpace(settings.ProjectReasoningEffort) != "" ||
		strings.TrimSpace(settings.MLXBaseURL) != "" ||
		strings.TrimSpace(settings.MLXAPIKey) != "" ||
		strings.TrimSpace(settings.MLXModel) != "" ||
		strings.TrimSpace(settings.OllamaBaseURL) != "" ||
		strings.TrimSpace(settings.OllamaAPIKey) != "" ||
		strings.TrimSpace(settings.OllamaModel) != "" {
		lines = append(lines, "")
	}
	lines = append(lines, "include_paths = [")
	for _, path := range settings.IncludePaths {
		lines = append(lines, fmt.Sprintf("  %s,", strconv.Quote(path)))
	}
	lines = append(lines, "]")
	lines = append(lines, "")
	lines = append(lines, "exclude_paths = [")
	for _, path := range settings.ExcludePaths {
		lines = append(lines, fmt.Sprintf("  %s,", strconv.Quote(path)))
	}
	lines = append(lines, "]")
	lines = append(lines, "")
	lines = append(lines, "exclude_project_patterns = [")
	for _, pattern := range settings.ExcludeProjectPatterns {
		lines = append(lines, fmt.Sprintf("  %s,", strconv.Quote(pattern)))
	}
	lines = append(lines, "]")
	lines = append(lines, "")
	if keys := settings.ConfirmedModelKeys(); len(keys) > 0 {
		lines = append(lines, "embedded_follow_models = [")
		for _, key := range keys {
			lines = append(lines, "  "+strconv.Quote(key)+",")
		}
		lines = append(lines, "]")
	}
	if value := strings.TrimSpace(settings.EmbeddedCodexModel); value != "" {
		lines = append(lines, fmt.Sprintf("embedded_codex_model = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.EmbeddedCodexReasoning); value != "" {
		lines = append(lines, fmt.Sprintf("embedded_codex_reasoning_effort = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.EmbeddedClaudeModel); value != "" {
		lines = append(lines, fmt.Sprintf("embedded_claude_model = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.EmbeddedClaudeReasoning); value != "" {
		lines = append(lines, fmt.Sprintf("embedded_claude_reasoning_effort = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.EmbeddedClaudeOutputStyle); value != "" {
		lines = append(lines, fmt.Sprintf("embedded_claude_output_style = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.EmbeddedOpenCodeModel); value != "" {
		lines = append(lines, fmt.Sprintf("embedded_opencode_model = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.EmbeddedOpenCodeReasoning); value != "" {
		lines = append(lines, fmt.Sprintf("embedded_opencode_reasoning_effort = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.EmbeddedLCAgentModel); value != "" {
		lines = append(lines, fmt.Sprintf("embedded_lcagent_model = %s", strconv.Quote(value)))
	}
	if value := strings.TrimSpace(settings.EmbeddedLCAgentReasoning); value != "" {
		lines = append(lines, fmt.Sprintf("embedded_lcagent_reasoning_effort = %s", strconv.Quote(value)))
	}
	if strings.TrimSpace(settings.EmbeddedCodexModel) != "" ||
		strings.TrimSpace(settings.EmbeddedCodexReasoning) != "" ||
		strings.TrimSpace(settings.EmbeddedClaudeModel) != "" ||
		strings.TrimSpace(settings.EmbeddedClaudeReasoning) != "" ||
		strings.TrimSpace(settings.EmbeddedClaudeOutputStyle) != "" ||
		strings.TrimSpace(settings.EmbeddedOpenCodeModel) != "" ||
		strings.TrimSpace(settings.EmbeddedOpenCodeReasoning) != "" ||
		strings.TrimSpace(settings.EmbeddedLCAgentModel) != "" ||
		strings.TrimSpace(settings.EmbeddedLCAgentReasoning) != "" {
		lines = append(lines, "")
	}
	wroteLCAgentConfig := false
	if value := strings.TrimSpace(settings.LCAgentPath); value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_path = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value := strings.TrimSpace(settings.LCAgentEnvFile); value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_env_file = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value, err := parseLCAgentRoutePreset(settings.LCAgentRoutePreset); err == nil && value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_route_preset = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value, err := parseLCAgentProvider(settings.LCAgentProvider); err == nil && value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_provider = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value, err := parseLCAgentAuto(settings.LCAgentAuto); err == nil && value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_auto = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if settings.LCAgentAdminWrite {
		lines = append(lines, "lcagent_admin_write = true")
		wroteLCAgentConfig = true
	}
	if value, err := parseLCAgentToolProfile(settings.LCAgentToolProfile); err == nil && value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_tool_profile = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value, err := parseLCAgentContextProfile(settings.LCAgentContextProfile); err == nil && value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_context_profile = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if settings.LCAgentRequestTimeout > 0 {
		lines = append(lines, fmt.Sprintf("lcagent_request_timeout = %s", strconv.Quote(formatConfigDuration(settings.LCAgentRequestTimeout))))
		wroteLCAgentConfig = true
	}
	if value, err := parseLCAgentUtilityProvider(settings.LCAgentUtilityProvider); err == nil && value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_utility_provider = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value := strings.TrimSpace(settings.LCAgentUtilityModel); value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_utility_model = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value := strings.TrimSpace(settings.LCAgentUtilityReasoning); value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_utility_reasoning_effort = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value, err := parseLCAgentVisionProvider(settings.LCAgentVisionProvider); err == nil && value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_vision_provider = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value := strings.TrimSpace(settings.LCAgentVisionModel); value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_vision_model = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value := strings.TrimSpace(settings.LCAgentVisionReasoning); value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_vision_reasoning_effort = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value := strings.TrimSpace(settings.LCAgentMainVisionProvider); value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_main_vision_provider = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value := strings.TrimSpace(settings.LCAgentMainVisionModel); value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_main_vision_model = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value, err := parseLCAgentWebSearchBackend(settings.LCAgentWebSearchBackend); err == nil && value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_web_search_backend = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value := strings.TrimSpace(settings.LCAgentWebSearchAPIKey); value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_web_search_api_key = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value := strings.TrimSpace(settings.LCAgentWebSearchEngineID); value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_web_search_engine_id = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if value := strings.TrimSpace(settings.LCAgentWebSearchURL); value != "" {
		lines = append(lines, fmt.Sprintf("lcagent_web_search_url = %s", strconv.Quote(value)))
		wroteLCAgentConfig = true
	}
	if wroteLCAgentConfig {
		lines = append(lines, "")
	}
	if value := strings.TrimSpace(settings.OpenCodeModelTier); value != "" {
		lines = append(lines, fmt.Sprintf("opencode_model_tier = %s", strconv.Quote(value)))
	}
	if len(settings.RecentCodexModels) > 0 {
		lines = append(lines, "recent_codex_models = [")
		for _, model := range settings.RecentCodexModels {
			lines = append(lines, fmt.Sprintf("  %s,", strconv.Quote(model)))
		}
		lines = append(lines, "]")
		lines = append(lines, "")
	}
	if len(settings.RecentClaudeModels) > 0 {
		lines = append(lines, "recent_claude_models = [")
		for _, model := range settings.RecentClaudeModels {
			lines = append(lines, fmt.Sprintf("  %s,", strconv.Quote(model)))
		}
		lines = append(lines, "]")
		lines = append(lines, "")
	}
	if len(settings.RecentOpenCodeModels) > 0 {
		lines = append(lines, "recent_opencode_models = [")
		for _, model := range settings.RecentOpenCodeModels {
			lines = append(lines, fmt.Sprintf("  %s,", strconv.Quote(model)))
		}
		lines = append(lines, "]")
		lines = append(lines, "")
	}
	if len(settings.RecentLCAgentModels) > 0 {
		lines = append(lines, "recent_lcagent_models = [")
		for _, model := range settings.RecentLCAgentModels {
			lines = append(lines, fmt.Sprintf("  %s,", strconv.Quote(model)))
		}
		lines = append(lines, "]")
		lines = append(lines, "")
	}
	if len(settings.RecentLCAgentSelections) > 0 {
		lines = append(lines, "recent_lcagent_selections = [")
		for _, selection := range settings.RecentLCAgentSelections {
			fields := []string{
				"provider = " + strconv.Quote(selection.Provider),
				"model = " + strconv.Quote(selection.Model),
			}
			if strings.TrimSpace(selection.Reasoning) != "" {
				fields = append(fields, "reasoning = "+strconv.Quote(selection.Reasoning))
			}
			lines = append(lines, "  { "+strings.Join(fields, ", ")+" },")
		}
		lines = append(lines, "]")
		lines = append(lines, "")
	}
	lines = append(lines, fmt.Sprintf("claude_permission_mode = %s", strconv.Quote(string(settings.ClaudePermissionMode))))
	lines = append(lines, fmt.Sprintf("codex_launch_preset = %s", strconv.Quote(string(settings.CodexLaunchPreset))))
	lines = append(lines, fmt.Sprintf("conflict_resolver_provider = %s", strconv.Quote(string(NormalizeConflictResolverProvider(settings.ConflictResolverProvider)))))
	lines = append(lines, "")
	normalizedPolicy := settings.PlaywrightPolicy.Normalize()
	lines = append(lines, fmt.Sprintf("playwright_management_mode = %s", strconv.Quote(string(normalizedPolicy.ManagementMode))))
	lines = append(lines, fmt.Sprintf("playwright_default_browser_mode = %s", strconv.Quote(string(normalizedPolicy.DefaultBrowserMode))))
	lines = append(lines, fmt.Sprintf("playwright_login_mode = %s", strconv.Quote(string(normalizedPolicy.LoginMode))))
	lines = append(lines, fmt.Sprintf("playwright_isolation_scope = %s", strconv.Quote(string(normalizedPolicy.IsolationScope))))
	lines = append(lines, fmt.Sprintf("playwright_state_retention = %s", strconv.Quote(formatConfigDuration(settings.PlaywrightCleanupPolicy.RetentionPeriod))))
	lines = append(lines, fmt.Sprintf("playwright_state_cleanup_interval = %s", strconv.Quote(formatConfigDuration(settings.PlaywrightCleanupPolicy.CleanupInterval))))
	lines = append(lines, fmt.Sprintf("playwright_state_disk_ceiling_bytes = %d", settings.PlaywrightCleanupPolicy.DiskUsageCeilingBytes))
	lines = append(lines, "")
	lines = append(lines, fmt.Sprintf("agent_instructions_enabled = %t", settings.AgentInstructionsEnabled))
	lines = append(lines, fmt.Sprintf("engineer_todo_capture_mode = %s", strconv.Quote(string(todocapture.NormalizeCaptureMode(settings.EngineerTodoCaptureMode)))))
	lines = append(lines, "")
	lines = append(lines, fmt.Sprintf("hide_reasoning_sections = %t", settings.HideReasoningSections))
	lines = append(lines, "")
	lines = append(lines, fmt.Sprintf("user_name = %q", settings.UserName))
	lines = append(lines, fmt.Sprintf("privacy_mode = %t", settings.PrivacyMode))
	lines = append(lines, "")
	lines = append(lines, fmt.Sprintf("mobile_enabled = %t", settings.MobileEnabled))
	lines = append(lines, fmt.Sprintf("mobile_input_enabled = %t", settings.MobileInputEnabled))
	lines = append(lines, fmt.Sprintf("mobile_listen_address = %s", strconv.Quote(settings.MobileListenAddress)))
	lines = append(lines, "")
	lines = append(lines, fmt.Sprintf("interval = %s", strconv.Quote(formatConfigDuration(settings.ScanInterval))))
	lines = append(lines, fmt.Sprintf("active-threshold = %s", strconv.Quote(formatConfigDuration(settings.ActiveThreshold))))
	lines = append(lines, fmt.Sprintf("stuck-threshold = %s", strconv.Quote(formatConfigDuration(settings.StuckThreshold))))
	lines = append(lines, "")
	return strings.Join(lines, "\n")
}

func formatConfigDuration(d time.Duration) string {
	switch {
	case d == 0:
		return "0s"
	case d%(24*time.Hour) == 0:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d%time.Second == 0:
		return fmt.Sprintf("%ds", int(d/time.Second))
	default:
		return d.String()
	}
}
