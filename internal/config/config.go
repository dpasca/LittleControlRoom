package config

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"lcroom/internal/brand"
	"lcroom/internal/browserctl"
	"lcroom/internal/claudecli"
	"lcroom/internal/codexcli"
	"lcroom/internal/todocapture"

	toml "github.com/pelletier/go-toml/v2"
)

type AppConfig struct {
	OfferCodexReview          bool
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
	ScratchRoot               string
	CodexHome                 string
	OpenCodeHome              string
	ClaudeCodeHome            string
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
	DataDir                   string
	DBPath                    string
	ConfigPath                string
	ConfigLoaded              bool
	DoctorScan                bool
	SnapshotLimit             int
	SnapshotProject           string
	SnapshotSessionID         string
	ScanInterval              time.Duration
	ActiveThreshold           time.Duration
	StuckThreshold            time.Duration
	MobileEnabled             bool
	MobileInputEnabled        bool
	MobileListenAddress       string
	OwnerBoards               []OwnerBoard
	AllowMultipleInstances    bool
	SanitizeApply             bool
	SanitizeDryRun            bool
	SanitizeProject           string
	SanitizeSessionID         string
	HideReasoningSections     bool
	UserName                  string
	PrivacyMode               bool
}

type LCAgentModelSelection struct {
	Provider  string `toml:"provider"`
	Model     string `toml:"model"`
	Reasoning string `toml:"reasoning"`
}

const (
	DefaultOpenAIProjectModel  = "gpt-5.6-luna"
	DefaultCodexProjectModel   = "gpt-6-luna"
	DefaultBossHelmModel       = "gpt-5.6"
	DefaultBossUtilityModel    = DefaultOpenAIProjectModel
	DefaultOpenRouterModel     = "deepseek/deepseek-v4-pro"
	DefaultDeepSeekModel       = "deepseek-v4-flash"
	DefaultDeepSeekProModel    = "deepseek-v4-pro"
	DefaultMoonshotModel       = "kimi-k2.7-code"
	DefaultXiaomiModel         = "mimo-v2.5-pro"
	DefaultXiaomiProModel      = "mimo-v2.5-pro"
	DefaultZaiModel            = "glm-5.1"
	DefaultZaiProModel         = "glm-5.3"
	DefaultMobileListenAddress = "127.0.0.1:7777"
)

const isolatedMobileListenAddress = "127.0.0.1:0"

func (c AppConfig) EffectiveAIBackend() AIBackend {
	return ResolveAIBackend(c.AIBackend, c.OpenAIAPIKey)
}

func (c AppConfig) EffectiveBossChatBackend() AIBackend {
	return ResolveBossChatBackend(c.BossChatBackend, c.OpenAIAPIKey)
}

func (c AppConfig) OpenAICompatibleBaseURL(backend AIBackend) string {
	switch backend {
	case AIBackendOpenRouter, AIBackendDeepSeek, AIBackendMoonshot:
		return backend.DefaultOpenAICompatibleBaseURL()
	case AIBackendXiaomi:
		return trimmedOrDefault(c.XiaomiBaseURL, backend.DefaultOpenAICompatibleBaseURL())
	case AIBackendZai:
		return trimmedOrDefault(c.ZaiBaseURL, backend.DefaultOpenAICompatibleBaseURL())
	case AIBackendMLX:
		return trimmedOrDefault(c.MLXBaseURL, backend.DefaultOpenAICompatibleBaseURL())
	case AIBackendOllama:
		return trimmedOrDefault(c.OllamaBaseURL, backend.DefaultOpenAICompatibleBaseURL())
	default:
		return ""
	}
}

func (c AppConfig) OpenAICompatibleAPIKey(backend AIBackend) string {
	switch backend {
	case AIBackendOpenRouter:
		return strings.TrimSpace(c.OpenRouterAPIKey)
	case AIBackendDeepSeek:
		return strings.TrimSpace(c.DeepSeekAPIKey)
	case AIBackendMoonshot:
		return strings.TrimSpace(c.MoonshotAPIKey)
	case AIBackendXiaomi:
		return strings.TrimSpace(c.XiaomiAPIKey)
	case AIBackendZai:
		return strings.TrimSpace(c.ZaiAPIKey)
	case AIBackendMLX:
		return trimmedOrDefault(c.MLXAPIKey, backend.DefaultOpenAICompatibleAPIKey())
	case AIBackendOllama:
		return trimmedOrDefault(c.OllamaAPIKey, backend.DefaultOpenAICompatibleAPIKey())
	default:
		return ""
	}
}

func (c AppConfig) OpenAICompatibleModel(backend AIBackend) string {
	switch backend {
	case AIBackendOpenAIAPI:
		return backend.DefaultProjectModel()
	case AIBackendOpenRouter:
		return trimmedOrDefault(c.OpenRouterModel, backend.DefaultProjectModel())
	case AIBackendDeepSeek:
		return trimmedOrDefault(c.DeepSeekModel, backend.DefaultProjectModel())
	case AIBackendMoonshot:
		return trimmedOrDefault(c.MoonshotModel, backend.DefaultProjectModel())
	case AIBackendXiaomi:
		return trimmedOrDefault(c.XiaomiModel, backend.DefaultProjectModel())
	case AIBackendZai:
		return trimmedOrDefault(c.ZaiModel, backend.DefaultProjectModel())
	case AIBackendMLX:
		return strings.TrimSpace(c.MLXModel)
	case AIBackendOllama:
		return strings.TrimSpace(c.OllamaModel)
	default:
		return ""
	}
}

type fileConfig struct {
	CodexReviewChosen         bool                     `toml:"codex_review_chosen"`
	AIBackend                 string                   `toml:"ai_backend"`
	BossChatBackend           string                   `toml:"boss_chat_backend"`
	BossChatModel             *string                  `toml:"boss_chat_model"`
	BossHelmModel             *string                  `toml:"boss_helm_model"`
	BossHelmReasoning         *string                  `toml:"boss_helm_reasoning_effort"`
	BossUtilityModel          *string                  `toml:"boss_utility_model"`
	BossUtilityReasoning      *string                  `toml:"boss_utility_reasoning_effort"`
	BossChatOllamaThinking    *bool                    `toml:"boss_chat_ollama_thinking"`
	OpenAIAPIKey              *string                  `toml:"openai_api_key"`
	OpenRouterAPIKey          *string                  `toml:"openrouter_api_key"`
	OpenRouterModel           *string                  `toml:"openrouter_model"`
	DeepSeekAPIKey            *string                  `toml:"deepseek_api_key"`
	DeepSeekModel             *string                  `toml:"deepseek_model"`
	MoonshotAPIKey            *string                  `toml:"moonshot_api_key"`
	MoonshotModel             *string                  `toml:"moonshot_model"`
	XiaomiBaseURL             *string                  `toml:"xiaomi_base_url"`
	XiaomiAPIKey              *string                  `toml:"xiaomi_api_key"`
	XiaomiModel               *string                  `toml:"xiaomi_model"`
	ZaiBaseURL                *string                  `toml:"zai_base_url"`
	ZaiAPIKey                 *string                  `toml:"zai_api_key"`
	ZaiModel                  *string                  `toml:"zai_model"`
	ProjectReasoningEffort    *string                  `toml:"project_reasoning_effort"`
	MLXBaseURL                *string                  `toml:"mlx_base_url"`
	MLXAPIKey                 *string                  `toml:"mlx_api_key"`
	MLXModel                  *string                  `toml:"mlx_model"`
	OllamaBaseURL             *string                  `toml:"ollama_base_url"`
	OllamaAPIKey              *string                  `toml:"ollama_api_key"`
	OllamaModel               *string                  `toml:"ollama_model"`
	IncludePaths              *[]string                `toml:"include_paths"`
	ExcludePaths              *[]string                `toml:"exclude_paths"`
	ExcludeProjectPatterns    *[]string                `toml:"exclude_project_patterns"`
	PrivacyPatterns           *[]string                `toml:"privacy_patterns"`
	EmbeddedCodexModel        *string                  `toml:"embedded_codex_model"`
	EmbeddedCodexReasoning    *string                  `toml:"embedded_codex_reasoning_effort"`
	EmbeddedClaudeModel       *string                  `toml:"embedded_claude_model"`
	EmbeddedClaudeReasoning   *string                  `toml:"embedded_claude_reasoning_effort"`
	EmbeddedClaudeOutputStyle *string                  `toml:"embedded_claude_output_style"`
	EmbeddedOpenCodeModel     *string                  `toml:"embedded_opencode_model"`
	EmbeddedOpenCodeReasoning *string                  `toml:"embedded_opencode_reasoning_effort"`
	EmbeddedLCAgentModel      *string                  `toml:"embedded_lcagent_model"`
	EmbeddedLCAgentReasoning  *string                  `toml:"embedded_lcagent_reasoning_effort"`
	OpenCodeModelTier         *string                  `toml:"opencode_model_tier"`
	EmbeddedFollowModels      *[]string                `toml:"embedded_follow_models"`
	RecentCodexModels         *[]string                `toml:"recent_codex_models"`
	RecentClaudeModels        *[]string                `toml:"recent_claude_models"`
	RecentOpenCodeModels      *[]string                `toml:"recent_opencode_models"`
	RecentLCAgentModels       *[]string                `toml:"recent_lcagent_models"`
	RecentLCAgentSelections   *[]LCAgentModelSelection `toml:"recent_lcagent_selections"`
	LCAgentPath               *string                  `toml:"lcagent_path"`
	LCAgentEnvFile            *string                  `toml:"lcagent_env_file"`
	LCAgentRoutePreset        *string                  `toml:"lcagent_route_preset"`
	LCAgentProvider           *string                  `toml:"lcagent_provider"`
	LCAgentAuto               *string                  `toml:"lcagent_auto"`
	LCAgentAdminWrite         *bool                    `toml:"lcagent_admin_write"`
	LCAgentToolProfile        *string                  `toml:"lcagent_tool_profile"`
	LCAgentContextProfile     *string                  `toml:"lcagent_context_profile"`
	LCAgentRequestTimeout     *string                  `toml:"lcagent_request_timeout"`
	LCAgentUtilityProvider    *string                  `toml:"lcagent_utility_provider"`
	LCAgentUtilityModel       *string                  `toml:"lcagent_utility_model"`
	LCAgentUtilityReasoning   *string                  `toml:"lcagent_utility_reasoning_effort"`
	LCAgentVisionProvider     *string                  `toml:"lcagent_vision_provider"`
	LCAgentVisionModel        *string                  `toml:"lcagent_vision_model"`
	LCAgentVisionReasoning    *string                  `toml:"lcagent_vision_reasoning_effort"`
	LCAgentMainVisionProvider *string                  `toml:"lcagent_main_vision_provider"`
	LCAgentMainVisionModel    *string                  `toml:"lcagent_main_vision_model"`
	LCAgentWebSearchBackend   *string                  `toml:"lcagent_web_search_backend"`
	LCAgentWebSearchAPIKey    *string                  `toml:"lcagent_web_search_api_key"`
	LCAgentWebSearchEngineID  *string                  `toml:"lcagent_web_search_engine_id"`
	LCAgentWebSearchURL       *string                  `toml:"lcagent_web_search_url"`
	ClaudePermissionMode      string                   `toml:"claude_permission_mode"`
	CodexLaunchPreset         string                   `toml:"codex_launch_preset"`
	ConflictResolverProvider  *string                  `toml:"conflict_resolver_provider"`
	PlaywrightManagementMode  *string                  `toml:"playwright_management_mode"`
	PlaywrightDefaultBrowser  *string                  `toml:"playwright_default_browser_mode"`
	PlaywrightLoginMode       *string                  `toml:"playwright_login_mode"`
	PlaywrightIsolationScope  *string                  `toml:"playwright_isolation_scope"`
	PlaywrightStateRetention  string                   `toml:"playwright_state_retention"`
	PlaywrightCleanupInterval string                   `toml:"playwright_state_cleanup_interval"`
	PlaywrightDiskCeiling     *int64                   `toml:"playwright_state_disk_ceiling_bytes"`
	AgentInstructionsEnabled  bool                     `toml:"agent_instructions_enabled"`
	EngineerTodoCaptureMode   *string                  `toml:"engineer_todo_capture_mode"`
	ScanInterval              string                   `toml:"interval"`
	ActiveThreshold           string                   `toml:"active-threshold"`
	StuckThreshold            string                   `toml:"stuck-threshold"`
	MobileEnabled             *bool                    `toml:"mobile_enabled"`
	MobileInputEnabled        *bool                    `toml:"mobile_input_enabled"`
	MobileListenAddress       *string                  `toml:"mobile_listen_address"`
	OwnerBoards               []OwnerBoard             `toml:"owner_boards"`
	HideReasoningSections     *bool                    `toml:"hide_reasoning_sections"`
	UserName                  *string                  `toml:"user_name"`
	PrivacyMode               *bool                    `toml:"privacy_mode"`
}

func Default() AppConfig {
	home, _ := os.UserHomeDir()
	dataDir := filepath.Join(home, brand.DataDirName)
	return AppConfig{
		IncludePaths:             []string{filepath.Join(home, "dev", "repos")},
		ScratchRoot:              filepath.Join(home, "LittleControlRoom", "tasks"),
		CodexHome:                filepath.Join(home, ".codex"),
		OpenCodeHome:             filepath.Join(home, ".local", "share", "opencode"),
		ClaudeCodeHome:           filepath.Join(home, ".claude"),
		LCAgentProvider:          "openrouter",
		LCAgentAuto:              "low",
		LCAgentToolProfile:       "balanced",
		LCAgentContextProfile:    "balanced",
		LCAgentRequestTimeout:    10 * time.Minute,
		LCAgentUtilityProvider:   "main",
		LCAgentVisionProvider:    "auto",
		BossHelmReasoning:        "high",
		BossUtilityReasoning:     "low",
		LCAgentWebSearchBackend:  "off",
		BossChatOllamaThinking:   true,
		ClaudePermissionMode:     claudecli.DefaultPermissionMode(),
		CodexLaunchPreset:        codexcli.DefaultPreset(),
		ConflictResolverProvider: ConflictResolverProviderCodex,
		PlaywrightPolicy:         browserctl.DefaultPolicy(),
		PlaywrightCleanupPolicy:  browserctl.DefaultManagedPlaywrightCleanupPolicy(),
		EngineerTodoCaptureMode:  todocapture.ModeExplicit,
		DataDir:                  dataDir,
		DBPath:                   filepath.Join(dataDir, brand.DBFileName),
		ConfigPath:               filepath.Join(dataDir, brand.ConfigFileName),
		SnapshotLimit:            3,
		ScanInterval:             60 * time.Second,
		ActiveThreshold:          20 * time.Minute,
		StuckThreshold:           4 * time.Hour,
		MobileEnabled:            true,
		MobileInputEnabled:       false,
		MobileListenAddress:      DefaultMobileListenAddress,
		HideReasoningSections:    true,
		PrivacyMode:              false,
	}
}

func Parse(subcmd string, args []string) (AppConfig, error) {
	cfg := Default()
	userConfigPath := cfg.ConfigPath
	configPathHint, err := extractPathFlagArg(args, "--config", cfg.ConfigPath)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.ConfigPath, err = resolveConfigPath(configPathHint)
	if err != nil {
		return AppConfig{}, err
	}
	isolatedConfig := cfg.ConfigPath != userConfigPath
	if isolatedConfig {
		cfg.MobileEnabled = false
		cfg.MobileListenAddress = isolatedMobileListenAddress
	}
	dbPathHint, err := extractPathFlagArg(args, "--db", cfg.DBPath)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.DBPath, err = expandHome(dbPathHint)
	if err != nil {
		return AppConfig{}, err
	}
	if err := applyConfigFile(&cfg); err != nil {
		return AppConfig{}, err
	}
	if isolatedConfig {
		// A copied config can contain the usual mobile port explicitly.
		_, port, _ := net.SplitHostPort(cfg.MobileListenAddress)
		_, defaultPort, _ := net.SplitHostPort(DefaultMobileListenAddress)
		portNumber, _ := strconv.Atoi(port)
		defaultPortNumber, _ := strconv.Atoi(defaultPort)
		if portNumber == defaultPortNumber {
			cfg.MobileListenAddress = isolatedMobileListenAddress
		}
	}

	fs := flag.NewFlagSet(subcmd, flag.ContinueOnError)
	configPath := fs.String("config", cfg.ConfigPath, fmt.Sprintf("Path to %s config TOML file", brand.Name))
	includePaths := fs.String("include-paths", strings.Join(cfg.IncludePaths, ","), "Comma-separated included project path prefixes")
	excludePaths := fs.String("exclude-paths", strings.Join(cfg.ExcludePaths, ","), "Comma-separated excluded project path prefixes")
	excludeProjectPatterns := fs.String("exclude-project-patterns", strings.Join(cfg.ExcludeProjectPatterns, ","), "Comma-separated project-name exclude patterns (supports '*' wildcard)")
	codexHome := fs.String("codex-home", cfg.CodexHome, "Path to Codex home directory")
	opencodeHome := fs.String("opencode-home", cfg.OpenCodeHome, "Path to OpenCode data directory")
	claudeCodeHome := fs.String("claude-code-home", cfg.ClaudeCodeHome, "Path to Claude Code home directory")
	lcagentPath := fs.String("lcagent-path", cfg.LCAgentPath, "Path to lcagent executable")
	lcagentEnvFile := fs.String("lcagent-env-file", cfg.LCAgentEnvFile, "Path to lcagent env file containing provider credentials")
	lcagentRoutePreset := fs.String("lcagent-route-preset", cfg.LCAgentRoutePreset, "LCAgent model setup: single-model, blank (custom), quality, mimo-2.5-pro-low, mimo-2.5-pro-high, mimo-2.5-pro-max, glm-5.1, or cheap-scout")
	lcagentProvider := fs.String("lcagent-provider", cfg.LCAgentProvider, "LCAgent provider: openrouter, openai, deepseek, moonshot, xiaomi, zai, or ollama")
	lcagentAuto := fs.String("lcagent-auto", cfg.LCAgentAuto, "LCAgent permission level: off, low, or medium")
	lcagentAdminWrite := fs.Bool("lcagent-admin-write", cfg.LCAgentAdminWrite, "Allow LCAgent write tools to edit absolute paths outside the workspace")
	lcagentToolProfile := fs.String("lcagent-tool-profile", cfg.LCAgentToolProfile, "LCAgent file tool budget profile: balanced or generous")
	lcagentContextProfile := fs.String("lcagent-context-profile", cfg.LCAgentContextProfile, "LCAgent provider loop context profile: balanced or large; known model windows adapt packing budgets and unknown hosted models assume a 250k window")
	lcagentRequestTimeout := fs.Duration("lcagent-request-timeout", cfg.LCAgentRequestTimeout, "LCAgent provider HTTP request timeout")
	lcagentUtilityProvider := fs.String("lcagent-utility-provider", cfg.LCAgentUtilityProvider, "LCAgent utility provider for oversized search refinement: main, off, openrouter, openai, deepseek, moonshot, xiaomi, zai, or ollama")
	lcagentUtilityModel := fs.String("lcagent-utility-model", cfg.LCAgentUtilityModel, "LCAgent utility model for oversized search refinement; blank with provider main uses the main model")
	lcagentUtilityReasoning := fs.String("lcagent-utility-reasoning-effort", cfg.LCAgentUtilityReasoning, "Optional reasoning effort for the LCAgent utility model")
	lcagentVisionProvider := fs.String("lcagent-vision-provider", cfg.LCAgentVisionProvider, "LCAgent image-analysis provider: auto, off, main, openrouter, openai, deepseek, moonshot, xiaomi, zai, or ollama")
	lcagentVisionModel := fs.String("lcagent-vision-model", cfg.LCAgentVisionModel, "LCAgent image-analysis model; blank with provider main uses the main model")
	lcagentVisionReasoning := fs.String("lcagent-vision-reasoning-effort", cfg.LCAgentVisionReasoning, "Optional reasoning effort for the LCAgent vision model")
	lcagentWebSearchBackend := fs.String("lcagent-web-search-backend", cfg.LCAgentWebSearchBackend, "LCAgent web search backend: off, exa, google, searxng, or browser")
	lcagentWebSearchAPIKey := fs.String("lcagent-web-search-api-key", cfg.LCAgentWebSearchAPIKey, "LCAgent web search API key for Exa or Google")
	lcagentWebSearchEngineID := fs.String("lcagent-web-search-engine-id", cfg.LCAgentWebSearchEngineID, "LCAgent Google Programmable Search engine ID")
	lcagentWebSearchURL := fs.String("lcagent-web-search-url", cfg.LCAgentWebSearchURL, "LCAgent web search endpoint URL, used by SearXNG")
	claudePermissionMode := fs.String("claude-permission-mode", string(cfg.ClaudePermissionMode), "Claude Code permission mode: auto, bypassPermissions, acceptEdits, manual, dontAsk, or plan")
	codexLaunchPreset := fs.String("codex-launch-preset", string(cfg.CodexLaunchPreset), "Codex launch preset: approve-for-me, yolo, full-auto, or safe")
	conflictResolverProvider := fs.String("conflict-resolver-provider", string(cfg.ConflictResolverProvider), "Provider for /resolve conflict repair: codex, opencode, claude_code, or lcagent")
	playwrightStateRetention := fs.Duration("playwright-state-retention", cfg.PlaywrightCleanupPolicy.RetentionPeriod, "Retention period for inactive managed Playwright state; 0 disables age-based expiry")
	playwrightCleanupInterval := fs.Duration("playwright-state-cleanup-interval", cfg.PlaywrightCleanupPolicy.CleanupInterval, "Cleanup interval for managed Playwright state")
	playwrightDiskCeiling := fs.Int64("playwright-state-disk-ceiling-bytes", cfg.PlaywrightCleanupPolicy.DiskUsageCeilingBytes, "Disk usage ceiling in bytes for managed Playwright state; 0 disables ceiling eviction")
	engineerTodoCaptureMode := fs.String("engineer-todo-capture-mode", string(cfg.EngineerTodoCaptureMode), "Embedded engineer TODO capture: off, explicit_only, or explicit_and_clear_deferrals")
	dbPath := fs.String("db", cfg.DBPath, fmt.Sprintf("Path to %s SQLite database", brand.Name))
	scanInterval := fs.Duration("interval", cfg.ScanInterval, "Scan interval")
	active := fs.Duration("active-threshold", cfg.ActiveThreshold, "Active status threshold")
	stuck := fs.Duration("stuck-threshold", cfg.StuckThreshold, "Possibly stuck status threshold")
	allowMultipleInstances := fs.Bool("allow-multiple-instances", cfg.AllowMultipleInstances, "Allow multiple long-lived lcroom runtimes to share the same DB")
	var doctorScan *bool
	var snapshotLimit *int
	var snapshotProject *string
	var snapshotSessionID *string
	if subcmd == "doctor" {
		doctorScan = fs.Bool("scan", false, "Refresh state before printing the doctor report")
	}
	if subcmd == "snapshot" {
		snapshotLimit = fs.Int("limit", cfg.SnapshotLimit, "Maximum number of recent OpenCode snapshots to dump")
		snapshotProject = fs.String("project", cfg.SnapshotProject, "Only dump snapshots for this project path")
		snapshotSessionID = fs.String("session-id", cfg.SnapshotSessionID, "Only dump this session ID")
	}

	var sanitizeProject *string
	var sanitizeSessionID *string
	var sanitizeApply *bool
	var sanitizeDryRun *bool
	if subcmd == "sanitize-summaries" {
		sanitizeProject = fs.String("project", cfg.SanitizeProject, "Only sanitize summaries for this project path")
		sanitizeSessionID = fs.String("session-id", cfg.SanitizeSessionID, "Only sanitize this session ID")
		sanitizeApply = fs.Bool("apply", false, "Apply updated summaries instead of reporting")
		sanitizeDryRun = fs.Bool("dry-run", true, "Only report changes (default)")
	}

	if err := fs.Parse(args); err != nil {
		return AppConfig{}, err
	}

	fs.Visit(func(f *flag.Flag) {
		if f.Name == "codex-launch-preset" {
			cfg.OfferCodexReview = false
		}
	})
	parsedConfigPath, err := resolveConfigPath(*configPath)
	if err != nil {
		return AppConfig{}, err
	}
	if parsedConfigPath != cfg.ConfigPath {
		return AppConfig{}, fmt.Errorf("--config must identify a single config file")
	}

	expandedIncludePaths, err := expandAndSplitPaths(*includePaths)
	if err != nil {
		return AppConfig{}, err
	}
	if len(expandedIncludePaths) == 0 {
		expandedIncludePaths = append([]string(nil), Default().IncludePaths...)
	}
	cfg.IncludePaths = expandedIncludePaths
	expandedExcludePaths, err := expandAndSplitPaths(*excludePaths)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.ExcludePaths = expandedExcludePaths
	cfg.ExcludeProjectPatterns = normalizeProjectPatterns(strings.Split(*excludeProjectPatterns, ","))
	cfg.CodexHome, err = expandHome(*codexHome)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.OpenCodeHome, err = expandHome(*opencodeHome)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.ClaudeCodeHome, err = expandHome(*claudeCodeHome)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.LCAgentPath, err = expandHome(strings.TrimSpace(*lcagentPath))
	if err != nil {
		return AppConfig{}, err
	}
	cfg.LCAgentEnvFile, err = expandHome(strings.TrimSpace(*lcagentEnvFile))
	if err != nil {
		return AppConfig{}, err
	}
	cfg.LCAgentRoutePreset, err = parseLCAgentRoutePreset(*lcagentRoutePreset)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.LCAgentProvider, err = parseLCAgentProvider(*lcagentProvider)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.LCAgentAuto, err = parseLCAgentAuto(*lcagentAuto)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.LCAgentAdminWrite = *lcagentAdminWrite
	cfg.LCAgentToolProfile, err = parseLCAgentToolProfile(*lcagentToolProfile)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.LCAgentContextProfile, err = parseLCAgentContextProfile(*lcagentContextProfile)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.LCAgentRequestTimeout = *lcagentRequestTimeout
	cfg.LCAgentUtilityProvider, err = parseLCAgentUtilityProvider(*lcagentUtilityProvider)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.LCAgentUtilityModel = strings.TrimSpace(*lcagentUtilityModel)
	cfg.LCAgentUtilityReasoning = strings.TrimSpace(*lcagentUtilityReasoning)
	cfg.LCAgentVisionProvider, err = parseLCAgentVisionProvider(*lcagentVisionProvider)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.LCAgentVisionModel = strings.TrimSpace(*lcagentVisionModel)
	cfg.LCAgentVisionReasoning = strings.TrimSpace(*lcagentVisionReasoning)
	cfg.LCAgentVisionModel = normalizeLCAgentModelForProvider(lcagentEffectiveVisionProvider(cfg.LCAgentRoutePreset, cfg.LCAgentProvider, cfg.LCAgentVisionProvider), cfg.LCAgentVisionModel)
	cfg.LCAgentWebSearchBackend, err = parseLCAgentWebSearchBackend(*lcagentWebSearchBackend)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.LCAgentWebSearchAPIKey = strings.TrimSpace(*lcagentWebSearchAPIKey)
	cfg.LCAgentWebSearchEngineID = strings.TrimSpace(*lcagentWebSearchEngineID)
	cfg.LCAgentWebSearchURL = strings.TrimSpace(*lcagentWebSearchURL)
	cfg.ClaudePermissionMode, err = claudecli.ParsePermissionMode(*claudePermissionMode)
	if err != nil {
		return AppConfig{}, fmt.Errorf("claude-permission-mode: %w", err)
	}
	cfg.CodexLaunchPreset, err = codexcli.ParsePreset(*codexLaunchPreset)
	if err != nil {
		return AppConfig{}, fmt.Errorf("codex-launch-preset: %w", err)
	}
	cfg.ConflictResolverProvider, err = ParseConflictResolverProvider(*conflictResolverProvider)
	if err != nil {
		return AppConfig{}, fmt.Errorf("conflict-resolver-provider: %w", err)
	}
	cfg.PlaywrightCleanupPolicy = browserctl.ManagedPlaywrightCleanupPolicy{
		RetentionPeriod:       *playwrightStateRetention,
		CleanupInterval:       *playwrightCleanupInterval,
		DiskUsageCeilingBytes: *playwrightDiskCeiling,
	}
	cfg.EngineerTodoCaptureMode, err = todocapture.ParseCaptureMode(*engineerTodoCaptureMode)
	if err != nil {
		return AppConfig{}, fmt.Errorf("engineer-todo-capture-mode: %w", err)
	}
	cfg.DBPath, err = expandHome(*dbPath)
	if err != nil {
		return AppConfig{}, err
	}
	cfg.DataDir = filepath.Dir(cfg.DBPath)
	cfg.ScanInterval = *scanInterval
	cfg.ActiveThreshold = *active
	cfg.StuckThreshold = *stuck
	cfg.AllowMultipleInstances = *allowMultipleInstances
	if doctorScan != nil {
		cfg.DoctorScan = *doctorScan
	}
	if snapshotLimit != nil {
		cfg.SnapshotLimit = *snapshotLimit
	}
	if snapshotProject != nil {
		cfg.SnapshotProject = strings.TrimSpace(*snapshotProject)
	}
	if snapshotSessionID != nil {
		cfg.SnapshotSessionID = strings.TrimSpace(*snapshotSessionID)
	}
	if sanitizeProject != nil {
		cfg.SanitizeProject = strings.TrimSpace(*sanitizeProject)
	}
	if sanitizeSessionID != nil {
		cfg.SanitizeSessionID = strings.TrimSpace(*sanitizeSessionID)
	}
	if sanitizeApply != nil {
		cfg.SanitizeApply = *sanitizeApply
	}
	if sanitizeDryRun != nil {
		cfg.SanitizeDryRun = *sanitizeDryRun
	}

	migrateLCAgentBalancedPreset(&cfg.LCAgentRoutePreset, &cfg.LCAgentProvider, &cfg.EmbeddedLCAgentModel, &cfg.EmbeddedLCAgentReasoning, &cfg.LCAgentAuto)

	if err := validate(cfg); err != nil {
		return AppConfig{}, err
	}

	return cfg, nil
}

func expandAndSplitPaths(raw string) ([]string, error) {
	return normalizePaths(strings.Split(raw, ","))
}

func normalizePaths(parts []string) ([]string, error) {
	out := make([]string, 0, len(parts))
	seen := map[string]struct{}{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		expanded, err := expandHome(p)
		if err != nil {
			return nil, err
		}
		clean := filepath.Clean(expanded)
		if _, ok := seen[clean]; ok {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out, nil
}

func extractPathFlagArg(args []string, flagName, fallback string) (string, error) {
	singleDashFlag := strings.TrimPrefix(flagName, "-")
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if arg == singleDashFlag || strings.HasPrefix(arg, singleDashFlag+"=") {
			arg = "-" + arg
		}
		prefix := flagName + "="
		if strings.HasPrefix(arg, prefix) {
			v := strings.TrimSpace(strings.TrimPrefix(arg, prefix))
			if v == "" {
				return "", fmt.Errorf("%s requires a value", flagName)
			}
			return v, nil
		}
		if arg == flagName {
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s requires a value", flagName)
			}
			v := strings.TrimSpace(args[i+1])
			if v == "" {
				return "", fmt.Errorf("%s requires a value", flagName)
			}
			return v, nil
		}
	}
	return fallback, nil
}

func resolveConfigPath(path string) (string, error) {
	expanded, err := expandHome(path)
	if err != nil || expanded == "" {
		return expanded, err
	}
	path, err = filepath.Abs(expanded)
	if err != nil {
		return "", fmt.Errorf("resolve config path: %w", err)
	}
	return path, nil
}

func applyConfigFile(cfg *AppConfig) error {
	if cfg.ConfigPath == "" {
		return nil
	}
	raw, err := os.ReadFile(cfg.ConfigPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg.ConfigLoaded = false
			return nil
		}
		return fmt.Errorf("read config file %s: %w", cfg.ConfigPath, err)
	}

	var fc fileConfig
	if err := toml.Unmarshal(raw, &fc); err != nil {
		return fmt.Errorf("parse config file %s: %w", cfg.ConfigPath, err)
	}
	if fc.IncludePaths != nil {
		includePaths, err := normalizePaths(*fc.IncludePaths)
		if err != nil {
			return fmt.Errorf("config include_paths: %w", err)
		}
		cfg.IncludePaths = includePaths
	}
	if strings.TrimSpace(fc.AIBackend) != "" {
		backend, err := ParseAIBackend(fc.AIBackend)
		if err != nil {
			return fmt.Errorf("config ai_backend: %w", err)
		}
		cfg.AIBackend = backend
	}
	if strings.TrimSpace(fc.BossChatBackend) != "" {
		backend, err := ParseBossChatBackend(fc.BossChatBackend)
		if err != nil {
			return fmt.Errorf("config boss_chat_backend: %w", err)
		}
		cfg.BossChatBackend = backend
	}
	applyOptionalTrimmedString(&cfg.BossChatModel, fc.BossChatModel)
	applyOptionalTrimmedString(&cfg.BossHelmModel, fc.BossHelmModel)
	applyOptionalTrimmedString(&cfg.BossHelmReasoning, fc.BossHelmReasoning)
	applyOptionalTrimmedString(&cfg.BossUtilityModel, fc.BossUtilityModel)
	applyOptionalTrimmedString(&cfg.BossUtilityReasoning, fc.BossUtilityReasoning)
	if fc.BossChatOllamaThinking != nil {
		cfg.BossChatOllamaThinking = *fc.BossChatOllamaThinking
	}
	applyOptionalTrimmedString(&cfg.OpenAIAPIKey, fc.OpenAIAPIKey)
	applyOptionalTrimmedString(&cfg.OpenRouterAPIKey, fc.OpenRouterAPIKey)
	applyOptionalTrimmedString(&cfg.OpenRouterModel, fc.OpenRouterModel)
	applyOptionalTrimmedString(&cfg.DeepSeekAPIKey, fc.DeepSeekAPIKey)
	applyOptionalTrimmedString(&cfg.DeepSeekModel, fc.DeepSeekModel)
	applyOptionalTrimmedString(&cfg.MoonshotAPIKey, fc.MoonshotAPIKey)
	applyOptionalTrimmedString(&cfg.MoonshotModel, fc.MoonshotModel)
	applyOptionalTrimmedString(&cfg.XiaomiBaseURL, fc.XiaomiBaseURL)
	applyOptionalTrimmedString(&cfg.XiaomiAPIKey, fc.XiaomiAPIKey)
	applyOptionalTrimmedString(&cfg.XiaomiModel, fc.XiaomiModel)
	applyOptionalTrimmedString(&cfg.ZaiBaseURL, fc.ZaiBaseURL)
	applyOptionalTrimmedString(&cfg.ZaiAPIKey, fc.ZaiAPIKey)
	applyOptionalTrimmedString(&cfg.ZaiModel, fc.ZaiModel)
	applyOptionalTrimmedString(&cfg.ProjectReasoningEffort, fc.ProjectReasoningEffort)
	applyOptionalTrimmedString(&cfg.MLXBaseURL, fc.MLXBaseURL)
	applyOptionalTrimmedString(&cfg.MLXAPIKey, fc.MLXAPIKey)
	applyOptionalTrimmedString(&cfg.MLXModel, fc.MLXModel)
	applyOptionalTrimmedString(&cfg.OllamaBaseURL, fc.OllamaBaseURL)
	applyOptionalTrimmedString(&cfg.OllamaAPIKey, fc.OllamaAPIKey)
	applyOptionalTrimmedString(&cfg.OllamaModel, fc.OllamaModel)
	if fc.ExcludePaths != nil {
		excludePaths, err := normalizePaths(*fc.ExcludePaths)
		if err != nil {
			return fmt.Errorf("config exclude_paths: %w", err)
		}
		cfg.ExcludePaths = excludePaths
	}
	if fc.ExcludeProjectPatterns != nil {
		cfg.ExcludeProjectPatterns = normalizeProjectPatterns(*fc.ExcludeProjectPatterns)
	}
	if fc.PrivacyPatterns != nil {
		cfg.PrivacyPatterns = normalizeProjectPatterns(*fc.PrivacyPatterns)
	}
	applyOptionalTrimmedString(&cfg.EmbeddedCodexModel, fc.EmbeddedCodexModel)
	applyOptionalTrimmedString(&cfg.EmbeddedCodexReasoning, fc.EmbeddedCodexReasoning)
	applyOptionalTrimmedString(&cfg.EmbeddedClaudeModel, fc.EmbeddedClaudeModel)
	applyOptionalTrimmedString(&cfg.EmbeddedClaudeReasoning, fc.EmbeddedClaudeReasoning)
	applyOptionalTrimmedString(&cfg.EmbeddedClaudeOutputStyle, fc.EmbeddedClaudeOutputStyle)
	applyOptionalTrimmedString(&cfg.EmbeddedOpenCodeModel, fc.EmbeddedOpenCodeModel)
	applyOptionalTrimmedString(&cfg.EmbeddedOpenCodeReasoning, fc.EmbeddedOpenCodeReasoning)
	applyOptionalTrimmedString(&cfg.EmbeddedLCAgentModel, fc.EmbeddedLCAgentModel)
	applyOptionalTrimmedString(&cfg.EmbeddedLCAgentReasoning, fc.EmbeddedLCAgentReasoning)
	applyOptionalTrimmedString(&cfg.OpenCodeModelTier, fc.OpenCodeModelTier)
	if fc.EmbeddedFollowModels != nil {
		cfg.EmbeddedFollowModels = trimStrings(*fc.EmbeddedFollowModels)
	}
	if fc.RecentCodexModels != nil {
		cfg.RecentCodexModels = trimStrings(*fc.RecentCodexModels)
	}
	if fc.RecentClaudeModels != nil {
		cfg.RecentClaudeModels = trimStrings(*fc.RecentClaudeModels)
	}
	if fc.RecentOpenCodeModels != nil {
		cfg.RecentOpenCodeModels = trimStrings(*fc.RecentOpenCodeModels)
	}
	if fc.RecentLCAgentModels != nil {
		cfg.RecentLCAgentModels = trimStrings(*fc.RecentLCAgentModels)
	}
	if fc.RecentLCAgentSelections != nil {
		cfg.RecentLCAgentSelections = normalizeRecentLCAgentSelections(*fc.RecentLCAgentSelections)
	}
	if fc.LCAgentPath != nil {
		value, err := expandHome(strings.TrimSpace(*fc.LCAgentPath))
		if err != nil {
			return fmt.Errorf("config lcagent_path: %w", err)
		}
		cfg.LCAgentPath = value
	}
	if fc.LCAgentEnvFile != nil {
		value, err := expandHome(strings.TrimSpace(*fc.LCAgentEnvFile))
		if err != nil {
			return fmt.Errorf("config lcagent_env_file: %w", err)
		}
		cfg.LCAgentEnvFile = value
	}
	if fc.LCAgentRoutePreset != nil {
		value, err := parseLCAgentRoutePreset(*fc.LCAgentRoutePreset)
		if err != nil {
			return fmt.Errorf("config lcagent_route_preset: %w", err)
		}
		cfg.LCAgentRoutePreset = value
	}
	if fc.LCAgentProvider != nil {
		value, err := parseLCAgentProvider(*fc.LCAgentProvider)
		if err != nil {
			return fmt.Errorf("config lcagent_provider: %w", err)
		}
		cfg.LCAgentProvider = value
	}
	if fc.LCAgentAuto != nil {
		value, err := parseLCAgentAuto(*fc.LCAgentAuto)
		if err != nil {
			return fmt.Errorf("config lcagent_auto: %w", err)
		}
		cfg.LCAgentAuto = value
	}
	if fc.LCAgentAdminWrite != nil {
		cfg.LCAgentAdminWrite = *fc.LCAgentAdminWrite
	}
	if fc.LCAgentToolProfile != nil {
		value, err := parseLCAgentToolProfile(*fc.LCAgentToolProfile)
		if err != nil {
			return fmt.Errorf("config lcagent_tool_profile: %w", err)
		}
		cfg.LCAgentToolProfile = value
	}
	if fc.LCAgentContextProfile != nil {
		value, err := parseLCAgentContextProfile(*fc.LCAgentContextProfile)
		if err != nil {
			return fmt.Errorf("config lcagent_context_profile: %w", err)
		}
		cfg.LCAgentContextProfile = value
	}
	if fc.LCAgentRequestTimeout != nil {
		value, err := parseConfigDuration(strings.TrimSpace(*fc.LCAgentRequestTimeout), "lcagent_request_timeout")
		if err != nil {
			return fmt.Errorf("config lcagent_request_timeout: %w", err)
		}
		cfg.LCAgentRequestTimeout = value
	}
	if fc.LCAgentUtilityProvider != nil {
		value, err := parseLCAgentUtilityProvider(*fc.LCAgentUtilityProvider)
		if err != nil {
			return fmt.Errorf("config lcagent_utility_provider: %w", err)
		}
		cfg.LCAgentUtilityProvider = value
	}
	applyOptionalTrimmedString(&cfg.LCAgentUtilityModel, fc.LCAgentUtilityModel)
	applyOptionalTrimmedString(&cfg.LCAgentUtilityReasoning, fc.LCAgentUtilityReasoning)
	if fc.LCAgentVisionProvider != nil {
		value, err := parseLCAgentVisionProvider(*fc.LCAgentVisionProvider)
		if err != nil {
			return fmt.Errorf("config lcagent_vision_provider: %w", err)
		}
		cfg.LCAgentVisionProvider = value
	}
	applyOptionalTrimmedString(&cfg.LCAgentVisionModel, fc.LCAgentVisionModel)
	applyOptionalTrimmedString(&cfg.LCAgentVisionReasoning, fc.LCAgentVisionReasoning)
	applyOptionalTrimmedString(&cfg.LCAgentMainVisionProvider, fc.LCAgentMainVisionProvider)
	applyOptionalTrimmedString(&cfg.LCAgentMainVisionModel, fc.LCAgentMainVisionModel)
	cfg.EmbeddedLCAgentModel = normalizeLCAgentModelForProvider(lcagentEffectiveMainProvider(cfg.LCAgentRoutePreset, cfg.LCAgentProvider), cfg.EmbeddedLCAgentModel)
	cfg.LCAgentUtilityModel = normalizeLCAgentModelForProvider(lcagentEffectiveUtilityProvider(cfg.LCAgentRoutePreset, cfg.LCAgentProvider, cfg.LCAgentUtilityProvider), cfg.LCAgentUtilityModel)
	cfg.LCAgentVisionModel = normalizeLCAgentModelForProvider(lcagentEffectiveVisionProvider(cfg.LCAgentRoutePreset, cfg.LCAgentProvider, cfg.LCAgentVisionProvider), cfg.LCAgentVisionModel)
	if fc.LCAgentWebSearchBackend != nil {
		value, err := parseLCAgentWebSearchBackend(*fc.LCAgentWebSearchBackend)
		if err != nil {
			return fmt.Errorf("config lcagent_web_search_backend: %w", err)
		}
		cfg.LCAgentWebSearchBackend = value
	}
	applyOptionalTrimmedString(&cfg.LCAgentWebSearchAPIKey, fc.LCAgentWebSearchAPIKey)
	applyOptionalTrimmedString(&cfg.LCAgentWebSearchEngineID, fc.LCAgentWebSearchEngineID)
	applyOptionalTrimmedString(&cfg.LCAgentWebSearchURL, fc.LCAgentWebSearchURL)
	if strings.TrimSpace(fc.ClaudePermissionMode) != "" {
		mode, err := claudecli.ParsePermissionMode(fc.ClaudePermissionMode)
		if err != nil {
			return fmt.Errorf("config claude_permission_mode: %w", err)
		}
		cfg.ClaudePermissionMode = mode
	}
	if strings.TrimSpace(fc.CodexLaunchPreset) != "" {
		preset, err := codexcli.ParsePreset(fc.CodexLaunchPreset)
		if err != nil {
			return fmt.Errorf("config codex_launch_preset: %w", err)
		}
		cfg.CodexLaunchPreset = preset
		cfg.OfferCodexReview = preset == codexcli.PresetYolo && !fc.CodexReviewChosen
	}
	if fc.ConflictResolverProvider != nil {
		provider, err := ParseConflictResolverProvider(*fc.ConflictResolverProvider)
		if err != nil {
			return fmt.Errorf("config conflict_resolver_provider: %w", err)
		}
		cfg.ConflictResolverProvider = provider
	}
	if fc.PlaywrightManagementMode != nil {
		value, err := browserctl.ParseManagementMode(*fc.PlaywrightManagementMode)
		if err != nil {
			return fmt.Errorf("config playwright_management_mode: %w", err)
		}
		cfg.PlaywrightPolicy.ManagementMode = value
	}
	if fc.PlaywrightDefaultBrowser != nil {
		value, err := browserctl.ParseBrowserMode(*fc.PlaywrightDefaultBrowser)
		if err != nil {
			return fmt.Errorf("config playwright_default_browser_mode: %w", err)
		}
		cfg.PlaywrightPolicy.DefaultBrowserMode = value
	}
	if fc.PlaywrightLoginMode != nil {
		value, err := browserctl.ParseLoginMode(*fc.PlaywrightLoginMode)
		if err != nil {
			return fmt.Errorf("config playwright_login_mode: %w", err)
		}
		cfg.PlaywrightPolicy.LoginMode = value
	}
	if fc.PlaywrightIsolationScope != nil {
		value, err := browserctl.ParseIsolationScope(*fc.PlaywrightIsolationScope)
		if err != nil {
			return fmt.Errorf("config playwright_isolation_scope: %w", err)
		}
		cfg.PlaywrightPolicy.IsolationScope = value
	}
	if err := applyOptionalConfigDuration(&cfg.PlaywrightCleanupPolicy.RetentionPeriod, fc.PlaywrightStateRetention, "playwright_state_retention"); err != nil {
		return err
	}
	if err := applyOptionalConfigDuration(&cfg.PlaywrightCleanupPolicy.CleanupInterval, fc.PlaywrightCleanupInterval, "playwright_state_cleanup_interval"); err != nil {
		return err
	}
	if fc.PlaywrightDiskCeiling != nil {
		cfg.PlaywrightCleanupPolicy.DiskUsageCeilingBytes = *fc.PlaywrightDiskCeiling
	}
	cfg.AgentInstructionsEnabled = fc.AgentInstructionsEnabled
	if fc.EngineerTodoCaptureMode != nil {
		value, err := todocapture.ParseCaptureMode(*fc.EngineerTodoCaptureMode)
		if err != nil {
			return fmt.Errorf("config engineer_todo_capture_mode: %w", err)
		}
		cfg.EngineerTodoCaptureMode = value
	}
	if err := applyOptionalConfigDuration(&cfg.ScanInterval, fc.ScanInterval, "interval"); err != nil {
		return err
	}
	if err := applyOptionalConfigDuration(&cfg.ActiveThreshold, fc.ActiveThreshold, "active-threshold"); err != nil {
		return err
	}
	if err := applyOptionalConfigDuration(&cfg.StuckThreshold, fc.StuckThreshold, "stuck-threshold"); err != nil {
		return err
	}
	if fc.MobileEnabled != nil {
		cfg.MobileEnabled = *fc.MobileEnabled
	}
	if fc.MobileInputEnabled != nil {
		cfg.MobileInputEnabled = *fc.MobileInputEnabled
	}
	if fc.MobileListenAddress != nil {
		if value := strings.TrimSpace(*fc.MobileListenAddress); value != "" {
			cfg.MobileListenAddress = value
		}
	}
	if err := normalizeOwnerBoards(fc.OwnerBoards); err != nil {
		return err
	}
	cfg.OwnerBoards = fc.OwnerBoards
	if fc.HideReasoningSections != nil {
		cfg.HideReasoningSections = *fc.HideReasoningSections
	}
	if fc.UserName != nil {
		cfg.UserName = strings.TrimSpace(*fc.UserName)
	}
	if fc.PrivacyMode != nil {
		cfg.PrivacyMode = *fc.PrivacyMode
	}
	cfg.ConfigLoaded = true
	return nil
}

func validate(cfg AppConfig) error {
	if cfg.ActiveThreshold <= 0 {
		return errors.New("active-threshold must be > 0")
	}
	if cfg.StuckThreshold <= cfg.ActiveThreshold {
		return errors.New("stuck-threshold must be greater than active-threshold")
	}
	if cfg.SnapshotLimit <= 0 {
		return errors.New("snapshot limit must be > 0")
	}
	if err := ValidateMobileListenAddress(cfg.MobileListenAddress); err != nil {
		return err
	}
	if _, err := codexcli.ParsePreset(string(cfg.CodexLaunchPreset)); err != nil {
		return err
	}
	if _, err := claudecli.ParsePermissionMode(string(cfg.ClaudePermissionMode)); err != nil {
		return err
	}
	if _, err := ParseConflictResolverProvider(string(cfg.ConflictResolverProvider)); err != nil {
		return err
	}
	if err := cfg.PlaywrightPolicy.Validate(); err != nil {
		return err
	}
	if err := cfg.PlaywrightCleanupPolicy.Validate(); err != nil {
		return err
	}
	if _, err := todocapture.ParseCaptureMode(string(cfg.EngineerTodoCaptureMode)); err != nil {
		return err
	}
	if _, err := ParseAIBackend(string(cfg.AIBackend)); err != nil {
		return err
	}
	if _, err := ParseBossChatBackend(string(cfg.BossChatBackend)); err != nil {
		return err
	}
	if _, err := parseLCAgentProvider(cfg.LCAgentProvider); err != nil {
		return err
	}
	if _, err := parseLCAgentRoutePreset(cfg.LCAgentRoutePreset); err != nil {
		return err
	}
	if _, err := parseLCAgentAuto(cfg.LCAgentAuto); err != nil {
		return err
	}
	if _, err := parseLCAgentToolProfile(cfg.LCAgentToolProfile); err != nil {
		return err
	}
	if _, err := parseLCAgentContextProfile(cfg.LCAgentContextProfile); err != nil {
		return err
	}
	if cfg.LCAgentRequestTimeout <= 0 {
		return errors.New("lcagent-request-timeout must be > 0")
	}
	if _, err := parseLCAgentUtilityProvider(cfg.LCAgentUtilityProvider); err != nil {
		return err
	}
	if _, err := parseLCAgentVisionProvider(cfg.LCAgentVisionProvider); err != nil {
		return err
	}
	if _, err := parseLCAgentWebSearchBackend(cfg.LCAgentWebSearchBackend); err != nil {
		return err
	}
	return nil
}

func ValidateMobileListenAddress(addr string) error {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return fmt.Errorf("mobile listen address is required")
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("mobile listen address must use host:port form: %w", err)
	}
	if strings.TrimSpace(port) == "" {
		return fmt.Errorf("mobile listen address must include a port")
	}
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 0 || portNumber > 65535 {
		return fmt.Errorf("mobile listen address port must be a number from 0 to 65535")
	}
	return nil
}

func MobileListenAddressIsLoopback(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	host = strings.TrimSpace(host)
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func parseLCAgentRoutePreset(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	value = strings.ReplaceAll(value, "_", "-")
	switch value {
	case "":
		return "", nil
	case "scout", "cheap", "cheapscout":
		return "cheap-scout", nil
	case "mimo", "mimo-pro", "mimo25pro", "mimo-25-pro", "mimo-2.5-pro", "xiaomi", "xiaomi-mimo":
		return "mimo-2.5-pro-low", nil
	case "glm", "glm-5", "glm51", "zai", "zai-glm":
		return "glm-5.1", nil
	case "single-model", "balanced", "quality", "mimo-2.5-pro-low", "mimo-2.5-pro-high", "mimo-2.5-pro-max", "glm-5.1", "cheap-scout":
		return value, nil
	default:
		return "", fmt.Errorf("lcagent-route-preset must be blank or one of: single-model, balanced, quality, mimo-2.5-pro-low, mimo-2.5-pro-high, mimo-2.5-pro-max, glm-5.1, cheap-scout")
	}
}

func parseLCAgentProvider(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "openrouter", nil
	}
	switch value {
	case "openrouter", "openai", "deepseek", "moonshot", "xiaomi", "ollama":
		return value, nil
	case "zai", "z-ai", "z.ai":
		return "zai", nil
	default:
		return "", fmt.Errorf("lcagent-provider must be one of: openrouter, openai, deepseek, moonshot, xiaomi, zai, ollama")
	}
}

func parseLCAgentAuto(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "low", nil
	}
	switch value {
	case "off", "low", "medium":
		return value, nil
	default:
		return "", fmt.Errorf("lcagent-auto must be one of: off, low, medium")
	}
}

func parseLCAgentToolProfile(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "balanced", nil
	}
	switch value {
	case "balanced", "generous":
		return value, nil
	default:
		return "", fmt.Errorf("lcagent-tool-profile must be one of: balanced, generous")
	}
}

func parseLCAgentContextProfile(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "balanced", nil
	}
	switch value {
	case "balanced", "large":
		return value, nil
	default:
		return "", fmt.Errorf("lcagent-context-profile must be one of: balanced, large")
	}
}

func parseLCAgentUtilityProvider(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	value = strings.ReplaceAll(value, "_", "-")
	if value == "" {
		return "main", nil
	}
	switch value {
	case "main", "same", "same-as-main":
		return "main", nil
	case "off", "openrouter", "openai", "deepseek", "moonshot", "xiaomi", "ollama":
		return value, nil
	case "zai", "z-ai", "z.ai":
		return "zai", nil
	default:
		return "", fmt.Errorf("lcagent-utility-provider must be one of: main, off, openrouter, openai, deepseek, moonshot, xiaomi, zai, ollama")
	}
}

func parseLCAgentVisionProvider(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	value = strings.ReplaceAll(value, "_", "-")
	if value == "" {
		return "auto", nil
	}
	switch value {
	case "main", "same", "same-as-main":
		return "main", nil
	case "auto", "off", "openrouter", "openai", "deepseek", "moonshot", "xiaomi", "ollama":
		return value, nil
	case "zai", "z-ai", "z.ai":
		return "zai", nil
	default:
		return "", fmt.Errorf("lcagent-vision-provider must be one of: auto, off, main, openrouter, openai, deepseek, moonshot, xiaomi, zai, ollama")
	}
}

func parseLCAgentWebSearchBackend(raw string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return "off", nil
	}
	switch value {
	case "off", "exa", "google", "searxng", "browser":
		return value, nil
	default:
		return "", fmt.Errorf("lcagent-web-search-backend must be one of: off, exa, google, searxng, browser")
	}
}

func expandHome(path string) (string, error) {
	if path == "" {
		return path, nil
	}
	if path == "~" || strings.HasPrefix(path, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("resolve home directory: %w", err)
		}
		if path == "~" {
			return home, nil
		}
		return filepath.Join(home, strings.TrimPrefix(path, "~/")), nil
	}
	return path, nil
}

func applyOptionalTrimmedString(dst, src *string) {
	if dst == nil || src == nil {
		return
	}
	*dst = strings.TrimSpace(*src)
}

func applyOptionalConfigDuration(dst *time.Duration, raw, label string) error {
	if dst == nil {
		return nil
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	d, err := parseConfigDuration(trimmed, label)
	if err != nil {
		return fmt.Errorf("config %w", err)
	}
	*dst = d
	return nil
}

func trimStrings(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func trimmedOrDefault(value, fallback string) string {
	if trimmed := strings.TrimSpace(value); trimmed != "" {
		return trimmed
	}
	return strings.TrimSpace(fallback)
}

func (cfg AppConfig) UserLabel() string {
	if name := strings.TrimSpace(cfg.UserName); name != "" {
		return name
	}
	return "user"
}
