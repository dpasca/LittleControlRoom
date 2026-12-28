package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"lcroom/internal/brand"
	"lcroom/internal/browserctl"
	"lcroom/internal/claudecli"
	"lcroom/internal/codexcli"
	"lcroom/internal/todocapture"
)

func useTempHome(t *testing.T) string {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

func TestRoleSpecificReasoningEffortsRoundTripThroughConfig(t *testing.T) {
	useTempHome(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	settings := EditableSettingsFromAppConfig(Default())
	settings.BossHelmReasoning = "xhigh"
	settings.BossUtilityReasoning = "medium"
	settings.LCAgentUtilityReasoning = "low"
	settings.LCAgentVisionReasoning = "high"
	if err := SaveEditableSettings(path, settings); err != nil {
		t.Fatalf("SaveEditableSettings() error = %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", path})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if cfg.BossHelmReasoning != "xhigh" || cfg.BossUtilityReasoning != "medium" || cfg.LCAgentUtilityReasoning != "low" || cfg.LCAgentVisionReasoning != "high" {
		t.Fatalf("reasoning round trip = Chat %q/%q LCAgent %q/%q", cfg.BossHelmReasoning, cfg.BossUtilityReasoning, cfg.LCAgentUtilityReasoning, cfg.LCAgentVisionReasoning)
	}

	settings.BossHelmReasoning = ""
	settings.BossUtilityReasoning = ""
	if err := SaveEditableSettings(path, settings); err != nil {
		t.Fatalf("SaveEditableSettings(provider defaults) error = %v", err)
	}
	cfg, err = Parse("scan", []string{"--config", path})
	if err != nil {
		t.Fatalf("Parse(provider defaults) error = %v", err)
	}
	if cfg.BossHelmReasoning != "" || cfg.BossUtilityReasoning != "" {
		t.Fatalf("provider-default Chat reasoning round trip = %q/%q, want blank", cfg.BossHelmReasoning, cfg.BossUtilityReasoning)
	}
}

func TestParseLoadsIncludePathsFromConfigFile(t *testing.T) {
	useTempHome(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	content := "include_paths = [\"/tmp/a\", \"/tmp/b\"]\n"
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath})
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}

	wantIncludePaths := []string{"/tmp/a", "/tmp/b"}
	if !reflect.DeepEqual(cfg.IncludePaths, wantIncludePaths) {
		t.Fatalf("include paths = %v, want %v", cfg.IncludePaths, wantIncludePaths)
	}
	if !cfg.ConfigLoaded {
		t.Fatalf("expected config to be loaded")
	}
	if cfg.ConfigPath != configPath {
		t.Fatalf("config path = %s, want %s", cfg.ConfigPath, configPath)
	}
}

func TestDefaultUsesManagedPlaywrightPolicy(t *testing.T) {
	cfg := Default()

	if got, want := cfg.PlaywrightPolicy.ManagementMode, browserctl.ManagementModeManaged; got != want {
		t.Fatalf("default playwright management mode = %s, want %s", got, want)
	}
	if got, want := cfg.PlaywrightPolicy.DefaultBrowserMode, browserctl.BrowserModeHeadless; got != want {
		t.Fatalf("default playwright default browser mode = %s, want %s", got, want)
	}
	if got, want := cfg.PlaywrightPolicy.LoginMode, browserctl.LoginModePromote; got != want {
		t.Fatalf("default playwright login mode = %s, want %s", got, want)
	}
	if got, want := cfg.PlaywrightPolicy.IsolationScope, browserctl.IsolationScopeTask; got != want {
		t.Fatalf("default playwright isolation scope = %s, want %s", got, want)
	}
}

func TestDefaultUsesClaudeAutoPermissionMode(t *testing.T) {
	if got, want := Default().ClaudePermissionMode, claudecli.PermissionModeAuto; got != want {
		t.Fatalf("default Claude permission mode = %q, want %q", got, want)
	}
}

func TestDefaultUsesBoundedManagedPlaywrightStateRetention(t *testing.T) {
	policy := Default().PlaywrightCleanupPolicy
	if got, want := policy.RetentionPeriod, browserctl.DefaultManagedPlaywrightStateRetention; got != want {
		t.Fatalf("default Playwright retention = %s, want %s", got, want)
	}
	if got, want := policy.CleanupInterval, browserctl.DefaultManagedPlaywrightStateCleanupInterval; got != want {
		t.Fatalf("default Playwright cleanup interval = %s, want %s", got, want)
	}
	if got, want := policy.DiskUsageCeilingBytes, browserctl.DefaultManagedPlaywrightDiskUsageCeilingBytes; got != want {
		t.Fatalf("default Playwright disk ceiling = %d, want %d", got, want)
	}
}

func TestParseLoadsAndOverridesManagedPlaywrightCleanupPolicy(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	content := "playwright_state_retention = \"168h\"\n" +
		"playwright_state_cleanup_interval = \"30m\"\n" +
		"playwright_state_disk_ceiling_bytes = 123456\n"
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfg, err := Parse("scan", []string{
		"--config", configPath,
		"--playwright-state-retention", "240h",
		"--playwright-state-cleanup-interval", "45m",
		"--playwright-state-disk-ceiling-bytes", "654321",
	})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if got, want := cfg.PlaywrightCleanupPolicy.RetentionPeriod, 240*time.Hour; got != want {
		t.Fatalf("Playwright retention = %s, want %s", got, want)
	}
	if got, want := cfg.PlaywrightCleanupPolicy.CleanupInterval, 45*time.Minute; got != want {
		t.Fatalf("Playwright cleanup interval = %s, want %s", got, want)
	}
	if got, want := cfg.PlaywrightCleanupPolicy.DiskUsageCeilingBytes, int64(654321); got != want {
		t.Fatalf("Playwright disk ceiling = %d, want %d", got, want)
	}
}

func TestParseRejectsInvalidManagedPlaywrightCleanupPolicy(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, []byte("playwright_state_cleanup_interval = \"0s\"\n"), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	if _, err := Parse("scan", []string{"--config", configPath}); err == nil {
		t.Fatal("expected zero managed Playwright cleanup interval to be rejected")
	}
	if _, err := Parse("scan", []string{"--playwright-state-retention=-1h"}); err == nil {
		t.Fatal("expected negative managed Playwright retention to be rejected")
	}
}

func TestDefaultUsesExplicitOnlyEngineerTodoCapture(t *testing.T) {
	if got, want := Default().EngineerTodoCaptureMode, todocapture.ModeExplicit; got != want {
		t.Fatalf("default engineer TODO capture mode = %s, want %s", got, want)
	}
}

func TestDefaultUsesCodexConflictResolver(t *testing.T) {
	if got, want := Default().ConflictResolverProvider, ConflictResolverProviderCodex; got != want {
		t.Fatalf("default conflict resolver provider = %s, want %s", got, want)
	}
}

func TestParseLoadsAndOverridesConflictResolverProvider(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, []byte("conflict_resolver_provider = \"claude_code\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.ConflictResolverProvider, ConflictResolverProviderClaudeCode; got != want {
		t.Fatalf("config conflict resolver provider = %s, want %s", got, want)
	}

	cfg, err = Parse("scan", []string{"--config", configPath, "--conflict-resolver-provider", "opencode"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := cfg.ConflictResolverProvider, ConflictResolverProviderOpenCode; got != want {
		t.Fatalf("flag conflict resolver provider = %s, want %s", got, want)
	}
}

func TestParseRejectsInvalidConflictResolverProvider(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, []byte("conflict_resolver_provider = \"whoever-ran-last\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse("scan", []string{"--config", configPath}); err == nil {
		t.Fatal("expected invalid conflict resolver provider to be rejected")
	}
}

func TestParseLoadsEngineerTodoCaptureMode(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, []byte(`engineer_todo_capture_mode = "explicit_and_clear_deferrals"`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse("scan", []string{"--config", configPath})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EngineerTodoCaptureMode != todocapture.ModeExplicitAndClearDeferrals {
		t.Fatalf("capture mode = %s", cfg.EngineerTodoCaptureMode)
	}
}

func TestDefaultUsesTenMinuteLCAgentRequestTimeout(t *testing.T) {
	cfg := Default()

	if got, want := cfg.LCAgentRequestTimeout, 10*time.Minute; got != want {
		t.Fatalf("default lcagent request timeout = %s, want %s", got, want)
	}
}

func TestDefaultEnablesBossChatOllamaThinking(t *testing.T) {
	cfg := Default()

	if !cfg.BossChatOllamaThinking {
		t.Fatalf("default boss chat ollama thinking = false, want true")
	}
}

func TestDefaultEnablesLoopbackMobileClient(t *testing.T) {
	cfg := Default()
	if !cfg.MobileEnabled {
		t.Fatal("default mobile client should be enabled")
	}
	if cfg.MobileInputEnabled {
		t.Fatal("default mobile session input should be disabled")
	}
	if got, want := cfg.MobileListenAddress, DefaultMobileListenAddress; got != want {
		t.Fatalf("default mobile listen address = %q, want %q", got, want)
	}
	if !MobileListenAddressIsLoopback(cfg.MobileListenAddress) {
		t.Fatalf("default mobile listen address should be loopback: %q", cfg.MobileListenAddress)
	}
}

func TestParseIsolatesMobileDefaultsForNonUserConfig(t *testing.T) {
	useTempHome(t)
	primary, err := Parse("tui", []string{"--config", Default().ConfigPath})
	if err != nil {
		t.Fatalf("parse user config: %v", err)
	}
	if !primary.MobileEnabled || primary.MobileListenAddress != DefaultMobileListenAddress {
		t.Fatalf("user config mobile settings = %v, %q", primary.MobileEnabled, primary.MobileListenAddress)
	}

	for _, test := range []struct {
		name    string
		content string
		enabled bool
		address string
	}{
		{"validation", "", false, isolatedMobileListenAddress},
		{"copied settings", "mobile_enabled = true\nmobile_listen_address = \"0.0.0.0:7777\"\n", true, isolatedMobileListenAddress},
		{"explicit isolated port", "mobile_enabled = true\nmobile_listen_address = \"127.0.0.1:8787\"\n", true, "127.0.0.1:8787"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			if err := os.WriteFile(path, []byte(test.content), 0o600); err != nil {
				t.Fatalf("write config file: %v", err)
			}
			cfg, err := Parse("tui", []string{"--config", path})
			if err != nil {
				t.Fatalf("parse alternate config: %v", err)
			}
			if cfg.MobileEnabled != test.enabled || cfg.MobileListenAddress != test.address {
				t.Fatalf("mobile settings = %v, %q, want %v, %q", cfg.MobileEnabled, cfg.MobileListenAddress, test.enabled, test.address)
			}
		})
	}
	if _, err := Parse("tui", []string{"--config", filepath.Join(t.TempDir(), "validation.toml"), "--config", primary.ConfigPath}); err == nil {
		t.Fatal("accepted different paths for the loaded and reported config")
	}
}

func TestParseRejectsInvalidMobileListenAddress(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	content := "mobile_enabled = false\nmobile_listen_address = \"7777\"\n"
	if err := os.WriteFile(configPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}
	if _, err := Parse("scan", []string{"--config", configPath}); err == nil {
		t.Fatal("expected invalid mobile listen address to be rejected")
	}
}

func TestValidateMobileListenAddressRejectsInvalidPort(t *testing.T) {
	if err := ValidateMobileListenAddress("127.0.0.1:not-a-port"); err == nil {
		t.Fatal("expected non-numeric mobile port to be rejected")
	}
}

func TestParseLoadsEditableSettingsFromConfigFile(t *testing.T) {
	useTempHome(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	content := "" +
		"boss_chat_backend = \"openai_api\"\n" +
		"boss_chat_model = \"gpt-5.4-mini\"\n" +
		"boss_helm_model = \"gpt-5.5\"\n" +
		"boss_utility_model = \"gpt-5.4-mini\"\n" +
		"boss_chat_ollama_thinking = true\n" +
		"openai_api_key = \"sk-live-example\"\n" +
		"openrouter_api_key = \"or-live-example\"\n" +
		"openrouter_model = \"deepseek/deepseek-v4-flash\"\n" +
		"deepseek_api_key = \"ds-live-example\"\n" +
		"deepseek_model = \"deepseek-v4-flash\"\n" +
		"moonshot_api_key = \"mk-live-example\"\n" +
		"moonshot_model = \"kimi-k2.6\"\n" +
		"xiaomi_base_url = \"https://token-plan-sgp.xiaomimimo.com/v1\"\n" +
		"xiaomi_api_key = \"xm-live-example\"\n" +
		"xiaomi_model = \"mimo-v2.5-pro\"\n" +
		"zai_base_url = \"https://api.z.ai/api/coding/paas/v4\"\n" +
		"zai_api_key = \"zai-live-example\"\n" +
		"zai_model = \"glm-5.1\"\n" +
		"project_reasoning_effort = \"high\"\n" +
		"include_paths = [\"/tmp/a\", \"/tmp/b\"]\n" +
		"exclude_paths = [\"/tmp/skip\"]\n" +
		"exclude_project_patterns = [\"quickgame_*\", \"secret-demo\"]\n" +
		"claude_permission_mode = \"acceptEdits\"\n" +
		"codex_launch_preset = \"safe\"\n" +
		"playwright_management_mode = \"observe\"\n" +
		"playwright_default_browser_mode = \"headed\"\n" +
		"playwright_login_mode = \"promote\"\n" +
		"playwright_isolation_scope = \"project\"\n" +
		"lcagent_path = \"~/bin/lcagent\"\n" +
		"lcagent_env_file = \"~/dev/repos/ChatNext3/.env.server.development\"\n" +
		"lcagent_route_preset = \"quality\"\n" +
		"lcagent_provider = \"deepseek\"\n" +
		"lcagent_auto = \"medium\"\n" +
		"lcagent_admin_write = true\n" +
		"lcagent_tool_profile = \"generous\"\n" +
		"lcagent_context_profile = \"large\"\n" +
		"lcagent_request_timeout = \"10m\"\n" +
		"lcagent_web_search_backend = \"google\"\n" +
		"lcagent_web_search_api_key = \"google-key\"\n" +
		"lcagent_web_search_engine_id = \"engine-id\"\n" +
		"lcagent_web_search_url = \"http://127.0.0.1:8888\"\n" +
		"interval = \"45s\"\n" +
		"active-threshold = \"15m\"\n" +
		"stuck-threshold = \"3h\"\n"
	content += "mobile_enabled = false\n" +
		"mobile_input_enabled = true\n" +
		"mobile_listen_address = \"0.0.0.0:8787\"\n"
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath})
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}

	if got, want := cfg.ScanInterval, 45*time.Second; got != want {
		t.Fatalf("interval = %s, want %s", got, want)
	}
	if cfg.MobileEnabled {
		t.Fatal("mobile client should be disabled by loaded config")
	}
	if !cfg.MobileInputEnabled {
		t.Fatal("mobile session input should be enabled by loaded config")
	}
	if got, want := cfg.MobileListenAddress, "0.0.0.0:8787"; got != want {
		t.Fatalf("mobile listen address = %q, want %q", got, want)
	}
	if got, want := cfg.OpenAIAPIKey, "sk-live-example"; got != want {
		t.Fatalf("openai api key = %q, want %q", got, want)
	}
	if got, want := cfg.OpenRouterAPIKey, "or-live-example"; got != want {
		t.Fatalf("openrouter api key = %q, want %q", got, want)
	}
	if got, want := cfg.OpenRouterModel, "deepseek/deepseek-v4-flash"; got != want {
		t.Fatalf("openrouter model = %q, want %q", got, want)
	}
	if got, want := cfg.DeepSeekAPIKey, "ds-live-example"; got != want {
		t.Fatalf("deepseek api key = %q, want %q", got, want)
	}
	if got, want := cfg.DeepSeekModel, "deepseek-v4-flash"; got != want {
		t.Fatalf("deepseek model = %q, want %q", got, want)
	}
	if got, want := cfg.MoonshotAPIKey, "mk-live-example"; got != want {
		t.Fatalf("moonshot api key = %q, want %q", got, want)
	}
	if got, want := cfg.MoonshotModel, "kimi-k2.6"; got != want {
		t.Fatalf("moonshot model = %q, want %q", got, want)
	}
	if got, want := cfg.XiaomiAPIKey, "xm-live-example"; got != want {
		t.Fatalf("xiaomi api key = %q, want %q", got, want)
	}
	if got, want := cfg.XiaomiBaseURL, "https://token-plan-sgp.xiaomimimo.com/v1"; got != want {
		t.Fatalf("xiaomi base url = %q, want %q", got, want)
	}
	if got, want := cfg.XiaomiModel, "mimo-v2.5-pro"; got != want {
		t.Fatalf("xiaomi model = %q, want %q", got, want)
	}
	if got, want := cfg.ZaiAPIKey, "zai-live-example"; got != want {
		t.Fatalf("zai api key = %q, want %q", got, want)
	}
	if got, want := cfg.ZaiBaseURL, "https://api.z.ai/api/coding/paas/v4"; got != want {
		t.Fatalf("zai base url = %q, want %q", got, want)
	}
	if got, want := cfg.ZaiModel, "glm-5.1"; got != want {
		t.Fatalf("zai model = %q, want %q", got, want)
	}
	if got, want := cfg.ProjectReasoningEffort, "high"; got != want {
		t.Fatalf("project reasoning effort = %q, want %q", got, want)
	}
	if got, want := cfg.BossChatBackend, AIBackendOpenAIAPI; got != want {
		t.Fatalf("boss chat backend = %q, want %q", got, want)
	}
	if got, want := cfg.BossChatModel, "gpt-5.4-mini"; got != want {
		t.Fatalf("boss chat model = %q, want %q", got, want)
	}
	if got, want := cfg.BossHelmModel, "gpt-5.5"; got != want {
		t.Fatalf("boss helm model = %q, want %q", got, want)
	}
	if got, want := cfg.BossUtilityModel, "gpt-5.4-mini"; got != want {
		t.Fatalf("boss utility model = %q, want %q", got, want)
	}
	if !cfg.BossChatOllamaThinking {
		t.Fatalf("boss chat ollama thinking = false, want true")
	}
	if got, want := cfg.ExcludePaths, []string{"/tmp/skip"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("exclude paths = %v, want %v", got, want)
	}
	if got, want := cfg.ExcludeProjectPatterns, []string{"quickgame_*", "secret-demo"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("exclude project patterns = %v, want %v", got, want)
	}
	if got, want := cfg.CodexLaunchPreset, codexcli.PresetSafe; got != want {
		t.Fatalf("codex launch preset = %s, want %s", got, want)
	}
	if got, want := cfg.ClaudePermissionMode, claudecli.PermissionModeAcceptEdits; got != want {
		t.Fatalf("Claude permission mode = %s, want %s", got, want)
	}
	if got, want := cfg.PlaywrightPolicy.ManagementMode, browserctl.ManagementModeObserve; got != want {
		t.Fatalf("playwright management mode = %s, want %s", got, want)
	}
	if got, want := cfg.PlaywrightPolicy.DefaultBrowserMode, browserctl.BrowserModeHeaded; got != want {
		t.Fatalf("playwright default browser mode = %s, want %s", got, want)
	}
	if got, want := cfg.PlaywrightPolicy.LoginMode, browserctl.LoginModePromote; got != want {
		t.Fatalf("playwright login mode = %s, want %s", got, want)
	}
	if got, want := cfg.PlaywrightPolicy.IsolationScope, browserctl.IsolationScopeProject; got != want {
		t.Fatalf("playwright isolation scope = %s, want %s", got, want)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir() error = %v", err)
	}
	if got, want := cfg.LCAgentPath, filepath.Join(home, "bin", "lcagent"); got != want {
		t.Fatalf("lcagent path = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentEnvFile, filepath.Join(home, "dev", "repos", "ChatNext3", ".env.server.development"); got != want {
		t.Fatalf("lcagent env file = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentRoutePreset, "quality"; got != want {
		t.Fatalf("lcagent route preset = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentProvider, "deepseek"; got != want {
		t.Fatalf("lcagent provider = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentAuto, "medium"; got != want {
		t.Fatalf("lcagent auto = %q, want %q", got, want)
	}
	if !cfg.LCAgentAdminWrite {
		t.Fatalf("lcagent admin write = false, want true")
	}
	if got, want := cfg.LCAgentToolProfile, "generous"; got != want {
		t.Fatalf("lcagent tool profile = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentContextProfile, "large"; got != want {
		t.Fatalf("lcagent context profile = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentRequestTimeout, 10*time.Minute; got != want {
		t.Fatalf("lcagent request timeout = %s, want %s", got, want)
	}
	if got, want := cfg.LCAgentUtilityProvider, "main"; got != want {
		t.Fatalf("lcagent utility provider = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentUtilityModel, ""; got != want {
		t.Fatalf("lcagent utility model = %q, want blank", got)
	}
	if got, want := cfg.LCAgentWebSearchBackend, "google"; got != want {
		t.Fatalf("lcagent web search backend = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentWebSearchAPIKey, "google-key"; got != want {
		t.Fatalf("lcagent web search api key = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentWebSearchEngineID, "engine-id"; got != want {
		t.Fatalf("lcagent web search engine id = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentWebSearchURL, "http://127.0.0.1:8888"; got != want {
		t.Fatalf("lcagent web search url = %q, want %q", got, want)
	}
	if got, want := cfg.ActiveThreshold, 15*time.Minute; got != want {
		t.Fatalf("active-threshold = %s, want %s", got, want)
	}
	if got, want := cfg.StuckThreshold, 3*time.Hour; got != want {
		t.Fatalf("stuck-threshold = %s, want %s", got, want)
	}
}

func TestParseCanDisableDefaultBossChatOllamaThinking(t *testing.T) {
	useTempHome(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	content := "boss_chat_ollama_thinking = false\n"
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath})
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}

	if cfg.BossChatOllamaThinking {
		t.Fatalf("boss chat ollama thinking = true, want false")
	}
}

func TestParseLoadsEmbeddedModelPreferencesFromConfigFile(t *testing.T) {
	useTempHome(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	content := "" +
		"embedded_codex_model = \"gpt-5.4\"\n" +
		"embedded_codex_reasoning_effort = \"high\"\n" +
		"embedded_claude_model = \"sonnet\"\n" +
		"embedded_claude_reasoning_effort = \"max\"\n" +
		"embedded_opencode_model = \"openai/gpt-5.4\"\n" +
		"embedded_opencode_reasoning_effort = \"medium\"\n" +
		"embedded_lcagent_model = \"deepseek/deepseek-v4-pro\"\n" +
		"embedded_lcagent_reasoning_effort = \"low\"\n"
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath})
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}

	if got, want := cfg.EmbeddedCodexModel, "gpt-5.4"; got != want {
		t.Fatalf("embedded codex model = %q, want %q", got, want)
	}
	if got, want := cfg.EmbeddedCodexReasoning, "high"; got != want {
		t.Fatalf("embedded codex reasoning = %q, want %q", got, want)
	}
	if got, want := cfg.EmbeddedClaudeModel, "sonnet"; got != want {
		t.Fatalf("embedded claude model = %q, want %q", got, want)
	}
	if got, want := cfg.EmbeddedClaudeReasoning, "max"; got != want {
		t.Fatalf("embedded claude reasoning = %q, want %q", got, want)
	}
	if got, want := cfg.EmbeddedOpenCodeModel, "openai/gpt-5.4"; got != want {
		t.Fatalf("embedded opencode model = %q, want %q", got, want)
	}
	if got, want := cfg.EmbeddedOpenCodeReasoning, "medium"; got != want {
		t.Fatalf("embedded opencode reasoning = %q, want %q", got, want)
	}
	if got, want := cfg.EmbeddedLCAgentModel, "deepseek/deepseek-v4-pro"; got != want {
		t.Fatalf("embedded lcagent model = %q, want %q", got, want)
	}
	if got, want := cfg.EmbeddedLCAgentReasoning, "low"; got != want {
		t.Fatalf("embedded lcagent reasoning = %q, want %q", got, want)
	}
}

func TestParseIncludePathsFlagOverridesConfigFile(t *testing.T) {
	useTempHome(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	content := "include_paths = [\"/tmp/a\", \"/tmp/b\"]\n"
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath, "--include-paths", "/tmp/override"})
	if err != nil {
		t.Fatalf("parse config with override: %v", err)
	}

	wantIncludePaths := []string{"/tmp/override"}
	if !reflect.DeepEqual(cfg.IncludePaths, wantIncludePaths) {
		t.Fatalf("include paths = %v, want %v", cfg.IncludePaths, wantIncludePaths)
	}
}

func TestParseExcludeProjectPatternsFlagOverridesConfigFile(t *testing.T) {
	useTempHome(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	content := "exclude_project_patterns = [\"quickgame_*\"]\n"
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath, "--exclude-project-patterns", "secret-*,demo-*"})
	if err != nil {
		t.Fatalf("parse config with override: %v", err)
	}

	wantPatterns := []string{"secret-*", "demo-*"}
	if !reflect.DeepEqual(cfg.ExcludeProjectPatterns, wantPatterns) {
		t.Fatalf("exclude project patterns = %v, want %v", cfg.ExcludeProjectPatterns, wantPatterns)
	}
}

func TestParseCodexLaunchPresetFlagOverridesConfigFile(t *testing.T) {
	useTempHome(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	content := "codex_launch_preset = \"safe\"\n"
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath, "--codex-launch-preset", "full-auto"})
	if err != nil {
		t.Fatalf("parse config with override: %v", err)
	}

	if got, want := cfg.CodexLaunchPreset, codexcli.PresetFullAuto; got != want {
		t.Fatalf("codex launch preset = %s, want %s", got, want)
	}
}

func TestLegacyCodexYoloConfigDefaultsClaudePermissionModeToAuto(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	content := "codex_launch_preset = \"yolo\"\n"
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath})
	if err != nil {
		t.Fatalf("parse legacy config: %v", err)
	}

	if got, want := cfg.CodexLaunchPreset, codexcli.PresetYolo; got != want {
		t.Fatalf("Codex launch preset = %s, want %s", got, want)
	}
	if got, want := cfg.ClaudePermissionMode, claudecli.PermissionModeAuto; got != want {
		t.Fatalf("Claude permission mode = %s, want %s", got, want)
	}
}

func TestParseClaudePermissionModeFlagOverridesConfigFile(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	content := "claude_permission_mode = \"default\"\n"
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath, "--claude-permission-mode", "auto"})
	if err != nil {
		t.Fatalf("parse config with override: %v", err)
	}

	if got, want := cfg.ClaudePermissionMode, claudecli.PermissionModeAuto; got != want {
		t.Fatalf("Claude permission mode = %s, want %s", got, want)
	}
}

func TestParseFallsBackToDefaultRootForEmptyIncludePaths(t *testing.T) {
	home := useTempHome(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	content := "include_paths = []\nexclude_paths = [\"/tmp/skip\"]\n"
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath})
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}

	wantIncludePaths := []string{filepath.Join(home, "dev", "repos")}
	if !reflect.DeepEqual(cfg.IncludePaths, wantIncludePaths) {
		t.Fatalf("include paths = %v, want default roots %v", cfg.IncludePaths, wantIncludePaths)
	}
	if got, want := cfg.ExcludePaths, []string{"/tmp/skip"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("exclude paths = %v, want %v", got, want)
	}
}

func TestParseFailsWhenConfigFlagMissingValue(t *testing.T) {
	useTempHome(t)
	_, err := Parse("scan", []string{"--config"})
	if err == nil {
		t.Fatalf("expected parse error")
	}
	if !strings.Contains(err.Error(), "--config requires a value") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestParseRejectsJSONConfigFile(t *testing.T) {
	useTempHome(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.json")
	content := `{"include_paths":["/tmp/a","/tmp/b"]}`
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	if _, err := Parse("scan", []string{"--config", configPath}); err == nil {
		t.Fatalf("expected JSON config to be rejected")
	}
}

func TestParseDoctorScanFlag(t *testing.T) {
	useTempHome(t)
	cfg, err := Parse("doctor", []string{"--scan"})
	if err != nil {
		t.Fatalf("parse doctor config: %v", err)
	}
	if !cfg.DoctorScan {
		t.Fatalf("expected doctor scan flag to be enabled")
	}
}

func TestParseAllowMultipleInstancesFlag(t *testing.T) {
	useTempHome(t)

	cfg, err := Parse("tui", []string{"--allow-multiple-instances"})
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	if !cfg.AllowMultipleInstances {
		t.Fatalf("expected allow-multiple-instances to be enabled")
	}
}

func TestParseSnapshotFlags(t *testing.T) {
	useTempHome(t)

	cfg, err := Parse("snapshot", []string{
		"--limit", "5",
		"--project", "/tmp/demo",
		"--session-id", "ses_demo",
	})
	if err != nil {
		t.Fatalf("parse snapshot config: %v", err)
	}
	if cfg.SnapshotLimit != 5 {
		t.Fatalf("snapshot limit = %d, want 5", cfg.SnapshotLimit)
	}
	if cfg.SnapshotProject != "/tmp/demo" {
		t.Fatalf("snapshot project = %q, want /tmp/demo", cfg.SnapshotProject)
	}
	if cfg.SnapshotSessionID != "ses_demo" {
		t.Fatalf("snapshot session id = %q, want ses_demo", cfg.SnapshotSessionID)
	}
}

func TestParseSanitizeSummaryFlags(t *testing.T) {
	useTempHome(t)

	cfg, err := Parse("sanitize-summaries", []string{
		"--project", "/tmp/demo",
		"--session-id", "ses_demo",
		"--dry-run=false",
	})
	if err != nil {
		t.Fatalf("parse sanitize config: %v", err)
	}
	if cfg.SanitizeProject != "/tmp/demo" {
		t.Fatalf("sanitize project = %q, want /tmp/demo", cfg.SanitizeProject)
	}
	if cfg.SanitizeSessionID != "ses_demo" {
		t.Fatalf("sanitize session id = %q, want ses_demo", cfg.SanitizeSessionID)
	}
	if cfg.SanitizeDryRun {
		t.Fatalf("sanitize dry-run = %v, want false", cfg.SanitizeDryRun)
	}
}

func TestParseSanitizeSummaryApplyFlag(t *testing.T) {
	useTempHome(t)

	cfg, err := Parse("sanitize-summaries", []string{"--apply"})
	if err != nil {
		t.Fatalf("parse sanitize config: %v", err)
	}
	if !cfg.SanitizeApply {
		t.Fatalf("sanitize apply = %v, want true", cfg.SanitizeApply)
	}
	if !cfg.SanitizeDryRun {
		t.Fatalf("sanitize dry-run = %v, want true by default", cfg.SanitizeDryRun)
	}
}

func TestParseRejectsInvalidSnapshotLimit(t *testing.T) {
	useTempHome(t)

	if _, err := Parse("snapshot", []string{"--limit", "0"}); err == nil {
		t.Fatalf("expected snapshot limit validation error")
	}
}

func TestParseEditableSettings(t *testing.T) {
	useTempHome(t)

	settings, err := ParseEditableSettings(AIBackendOpenAIAPI, AIBackendOpenAIAPI, "sk-test-example", "sk-openrouter", "sk-deepseek", "sk-moonshot", "https://token-plan-sgp.xiaomimimo.com/v1", "sk-xiaomi", "mimo-v2.5-pro", "gpt-5.5", "gpt-5.4-mini", "true", "", "", "", "", "", "", "~/dev/repos,/tmp/other", "/tmp/skip", "quickgame_*,secret-demo", "medical,visa", "auto", "yolo", "observe", "headed", "promote", "project", "true", "false", "free", "~/bin/lcagent", "~/dev/repos/ChatNext3/.env.server.development", "quality", "deepseek", "medium", "true", "generous", "large", "10m", "openrouter", "deepseek/deepseek-v4-flash", "openai", "gpt-5.5", "off", "", "", "", "10m", "2h", "45s", "false", "true", "0.0.0.0:8787")
	if err != nil {
		t.Fatalf("ParseEditableSettings() error = %v", err)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatalf("UserHomeDir() error = %v", err)
	}
	wantIncludePaths := []string{filepath.Join(home, "dev", "repos"), "/tmp/other"}
	if !reflect.DeepEqual(settings.IncludePaths, wantIncludePaths) {
		t.Fatalf("include paths = %v, want %v", settings.IncludePaths, wantIncludePaths)
	}
	if got, want := settings.OpenAIAPIKey, "sk-test-example"; got != want {
		t.Fatalf("openai api key = %q, want %q", got, want)
	}
	if !settings.BossChatOllamaThinking {
		t.Fatalf("boss chat ollama thinking = false, want true")
	}
	if got, want := settings.OpenRouterAPIKey, "sk-openrouter"; got != want {
		t.Fatalf("openrouter api key = %q, want %q", got, want)
	}
	if got, want := settings.DeepSeekAPIKey, "sk-deepseek"; got != want {
		t.Fatalf("deepseek api key = %q, want %q", got, want)
	}
	if got, want := settings.MoonshotAPIKey, "sk-moonshot"; got != want {
		t.Fatalf("moonshot api key = %q, want %q", got, want)
	}
	if got, want := settings.XiaomiAPIKey, "sk-xiaomi"; got != want {
		t.Fatalf("xiaomi api key = %q, want %q", got, want)
	}
	if got, want := settings.XiaomiBaseURL, "https://token-plan-sgp.xiaomimimo.com/v1"; got != want {
		t.Fatalf("xiaomi base url = %q, want %q", got, want)
	}
	if got, want := settings.XiaomiModel, "mimo-v2.5-pro"; got != want {
		t.Fatalf("xiaomi model = %q, want %q", got, want)
	}
	if got, want := settings.BossChatBackend, AIBackendOpenAIAPI; got != want {
		t.Fatalf("boss chat backend = %q, want %q", got, want)
	}
	if got, want := settings.BossHelmModel, "gpt-5.5"; got != want {
		t.Fatalf("boss helm model = %q, want %q", got, want)
	}
	if got, want := settings.BossUtilityModel, "gpt-5.4-mini"; got != want {
		t.Fatalf("boss utility model = %q, want %q", got, want)
	}
	if settings.MobileEnabled {
		t.Fatal("mobile client should parse as disabled")
	}
	if !settings.MobileInputEnabled {
		t.Fatal("mobile session input should parse as enabled")
	}
	if got, want := settings.MobileListenAddress, "0.0.0.0:8787"; got != want {
		t.Fatalf("mobile listen address = %q, want %q", got, want)
	}
	if got, want := settings.LCAgentPath, filepath.Join(home, "bin", "lcagent"); got != want {
		t.Fatalf("lcagent path = %q, want %q", got, want)
	}
	if got, want := settings.LCAgentEnvFile, filepath.Join(home, "dev", "repos", "ChatNext3", ".env.server.development"); got != want {
		t.Fatalf("lcagent env file = %q, want %q", got, want)
	}
	if got, want := settings.LCAgentRoutePreset, "quality"; got != want {
		t.Fatalf("lcagent route preset = %q, want %q", got, want)
	}
	if got, want := settings.LCAgentProvider, "deepseek"; got != want {
		t.Fatalf("lcagent provider = %q, want %q", got, want)
	}
	if got, want := settings.LCAgentAuto, "medium"; got != want {
		t.Fatalf("lcagent auto = %q, want %q", got, want)
	}
	if !settings.LCAgentAdminWrite {
		t.Fatalf("lcagent admin write = false, want true")
	}
	if got, want := settings.LCAgentToolProfile, "generous"; got != want {
		t.Fatalf("lcagent tool profile = %q, want %q", got, want)
	}
	if got, want := settings.LCAgentContextProfile, "large"; got != want {
		t.Fatalf("lcagent context profile = %q, want %q", got, want)
	}
	if got, want := settings.LCAgentRequestTimeout, 10*time.Minute; got != want {
		t.Fatalf("lcagent request timeout = %s, want %s", got, want)
	}
	if got, want := settings.LCAgentUtilityProvider, "openrouter"; got != want {
		t.Fatalf("lcagent utility provider = %q, want %q", got, want)
	}
	if got, want := settings.LCAgentUtilityModel, "deepseek/deepseek-v4-flash"; got != want {
		t.Fatalf("lcagent utility model = %q, want %q", got, want)
	}
	if got, want := settings.LCAgentVisionProvider, "openai"; got != want {
		t.Fatalf("lcagent vision provider = %q, want %q", got, want)
	}
	if got, want := settings.LCAgentVisionModel, "gpt-5.5"; got != want {
		t.Fatalf("lcagent vision model = %q, want %q", got, want)
	}
	if got, want := settings.LCAgentWebSearchBackend, "off"; got != want {
		t.Fatalf("lcagent web search backend = %q, want %q", got, want)
	}
	if got, want := settings.ExcludePaths, []string{"/tmp/skip"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("exclude paths = %v, want %v", got, want)
	}
	if got, want := settings.ExcludeProjectPatterns, []string{"quickgame_*", "secret-demo"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("exclude project patterns = %v, want %v", got, want)
	}
	if got, want := settings.CodexLaunchPreset, codexcli.PresetYolo; got != want {
		t.Fatalf("codex launch preset = %s, want %s", got, want)
	}
	if got, want := settings.ClaudePermissionMode, claudecli.PermissionModeAuto; got != want {
		t.Fatalf("Claude permission mode = %s, want %s", got, want)
	}
	if got, want := settings.PlaywrightPolicy.ManagementMode, browserctl.ManagementModeObserve; got != want {
		t.Fatalf("playwright management mode = %s, want %s", got, want)
	}
	if got, want := settings.PlaywrightPolicy.DefaultBrowserMode, browserctl.BrowserModeHeaded; got != want {
		t.Fatalf("playwright default browser mode = %s, want %s", got, want)
	}
	if got, want := settings.PlaywrightPolicy.LoginMode, browserctl.LoginModePromote; got != want {
		t.Fatalf("playwright login mode = %s, want %s", got, want)
	}
	if got, want := settings.PlaywrightPolicy.IsolationScope, browserctl.IsolationScopeProject; got != want {
		t.Fatalf("playwright isolation scope = %s, want %s", got, want)
	}
	if got, want := settings.ActiveThreshold, 10*time.Minute; got != want {
		t.Fatalf("active-threshold = %s, want %s", got, want)
	}
	if got, want := settings.StuckThreshold, 2*time.Hour; got != want {
		t.Fatalf("stuck-threshold = %s, want %s", got, want)
	}
	if got, want := settings.ScanInterval, 45*time.Second; got != want {
		t.Fatalf("interval = %s, want %s", got, want)
	}
}

func TestParseNormalizesDirectLCAgentProviderModelPrefixes(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	content := "" +
		"lcagent_provider = \"deepseek\"\n" +
		"embedded_lcagent_model = \"deepseek/deepseek-v4-pro\"\n" +
		"lcagent_utility_provider = \"deepseek\"\n" +
		"lcagent_utility_model = \"deepseek/deepseek-v4-flash\"\n"
	if err := os.WriteFile(configPath, []byte(content), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	cfg, err := Parse("scan", []string{"--config", configPath})
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}
	if cfg.EmbeddedLCAgentModel != "deepseek-v4-pro" {
		t.Fatalf("embedded lcagent model = %q, want deepseek-v4-pro", cfg.EmbeddedLCAgentModel)
	}
	if cfg.LCAgentUtilityModel != "deepseek-v4-flash" {
		t.Fatalf("lcagent utility model = %q, want deepseek-v4-flash", cfg.LCAgentUtilityModel)
	}
}

func TestParseAcceptsOllamaLCAgentProviders(t *testing.T) {
	provider, err := parseLCAgentProvider("ollama")
	if err != nil {
		t.Fatalf("parseLCAgentProvider() error = %v", err)
	}
	if provider != "ollama" {
		t.Fatalf("parseLCAgentProvider() = %q, want ollama", provider)
	}
	utilityProvider, err := parseLCAgentUtilityProvider("ollama")
	if err != nil {
		t.Fatalf("parseLCAgentUtilityProvider() error = %v", err)
	}
	if utilityProvider != "ollama" {
		t.Fatalf("parseLCAgentUtilityProvider() = %q, want ollama", utilityProvider)
	}
	visionProvider, err := parseLCAgentVisionProvider("ollama")
	if err != nil {
		t.Fatalf("parseLCAgentVisionProvider() error = %v", err)
	}
	if visionProvider != "ollama" {
		t.Fatalf("parseLCAgentVisionProvider() = %q, want ollama", visionProvider)
	}
}

func TestAppConfigFromEditableSettingsCopiesSharedFields(t *testing.T) {
	settingsValue := reflect.ValueOf(&EditableSettings{}).Elem()
	settingsType := settingsValue.Type()
	for i := 0; i < settingsValue.NumField(); i++ {
		field := settingsType.Field(i)
		if _, ok := reflect.TypeOf(AppConfig{}).FieldByName(field.Name); !ok {
			continue
		}
		settingsValue.Field(i).Set(testEditableSettingsValue(t, field.Name, field.Type))
	}

	settings := settingsValue.Interface().(EditableSettings)
	cfg := AppConfigFromEditableSettings(Default(), settings)
	cfgValue := reflect.ValueOf(cfg)
	for i := 0; i < settingsValue.NumField(); i++ {
		field := settingsType.Field(i)
		cfgField := cfgValue.FieldByName(field.Name)
		if !cfgField.IsValid() {
			continue
		}
		want := settingsValue.Field(i).Interface()
		got := cfgField.Interface()
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s was not copied from EditableSettings to AppConfig: got %#v, want %#v", field.Name, got, want)
		}
	}
}

func testEditableSettingsValue(t *testing.T, fieldName string, typ reflect.Type) reflect.Value {
	t.Helper()
	switch typ {
	case reflect.TypeOf(AIBackend("")):
		return reflect.ValueOf(AIBackendDeepSeek)
	case reflect.TypeOf(codexcli.Preset("")):
		return reflect.ValueOf(codexcli.PresetYolo)
	case reflect.TypeOf(browserctl.Policy{}):
		return reflect.ValueOf(browserctl.Policy{
			ManagementMode:     browserctl.ManagementModeObserve,
			DefaultBrowserMode: browserctl.BrowserModeHeaded,
			LoginMode:          browserctl.LoginModePromote,
			IsolationScope:     browserctl.IsolationScopeProject,
		})
	case reflect.TypeOf(browserctl.ManagedPlaywrightCleanupPolicy{}):
		return reflect.ValueOf(browserctl.ManagedPlaywrightCleanupPolicy{
			RetentionPeriod:       48 * time.Hour,
			CleanupInterval:       2 * time.Hour,
			DiskUsageCeilingBytes: 123456,
		})
	case reflect.TypeOf(time.Duration(0)):
		return reflect.ValueOf(17 * time.Minute)
	case reflect.TypeOf([]LCAgentModelSelection{}):
		return reflect.ValueOf([]LCAgentModelSelection{{
			Provider:  "openai",
			Model:     "gpt-test",
			Reasoning: "high",
		}})
	}
	switch typ.Kind() {
	case reflect.String:
		return reflect.ValueOf("value-for-" + fieldName).Convert(typ)
	case reflect.Bool:
		return reflect.ValueOf(true).Convert(typ)
	case reflect.Slice:
		if typ.Elem().Kind() == reflect.String {
			return reflect.ValueOf([]string{"value-for-" + fieldName, "second-" + fieldName}).Convert(typ)
		}
	}
	t.Fatalf("no test value for %s (%s)", fieldName, typ)
	return reflect.Zero(typ)
}

func TestSaveEditableSettingsNormalizesDirectLCAgentProviderModelPrefixes(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	settings := EditableSettingsFromAppConfig(Default())
	settings.LCAgentProvider = "deepseek"
	settings.EmbeddedLCAgentModel = "deepseek/deepseek-v4-pro"
	settings.LCAgentUtilityProvider = "deepseek"
	settings.LCAgentUtilityModel = "deepseek/deepseek-v4-flash"
	settings.LCAgentVisionProvider = "deepseek"
	settings.LCAgentVisionModel = "deepseek/deepseek-v4-pro"

	if err := SaveEditableSettings(configPath, settings); err != nil {
		t.Fatalf("SaveEditableSettings() error = %v", err)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config file: %v", err)
	}
	text := string(raw)
	for _, want := range []string{
		"embedded_lcagent_model = \"deepseek-v4-pro\"",
		"lcagent_utility_model = \"deepseek-v4-flash\"",
		"lcagent_vision_model = \"deepseek-v4-pro\"",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved config missing %q: %q", want, text)
		}
	}
	if strings.Contains(text, "deepseek/deepseek") {
		t.Fatalf("saved config kept provider-prefixed DeepSeek model: %q", text)
	}
}

func TestSaveEditableSettingsRoundTripsRecentLCAgentSelections(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	settings := EditableSettingsFromAppConfig(Default())
	settings.RecentLCAgentSelections = []LCAgentModelSelection{
		{Provider: " OpenAI ", Model: "gpt-5.6", Reasoning: " HIGH "},
		{Provider: "deepseek", Model: "deepseek-v4-pro", Reasoning: "low"},
	}

	if err := SaveEditableSettings(configPath, settings); err != nil {
		t.Fatalf("SaveEditableSettings() error = %v", err)
	}
	cfg, err := Parse("scan", []string{"--config", configPath})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	want := []LCAgentModelSelection{
		{Provider: "openai", Model: "gpt-5.6", Reasoning: "high"},
		{Provider: "deepseek", Model: "deepseek-v4-pro", Reasoning: "low"},
	}
	if !reflect.DeepEqual(cfg.RecentLCAgentSelections, want) {
		t.Fatalf("recent LCAgent selections = %#v, want %#v", cfg.RecentLCAgentSelections, want)
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if !strings.Contains(string(raw), `recent_lcagent_selections = [`) ||
		!strings.Contains(string(raw), `{ provider = "openai", model = "gpt-5.6", reasoning = "high" }`) {
		t.Fatalf("saved config missing typed recent selection: %s", raw)
	}
}

func TestSaveEditableSettingsPersistsLCAgentMainVisionStamp(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	settings := EditableSettingsFromAppConfig(Default())
	settings.LCAgentProvider = "openai"
	settings.EmbeddedLCAgentModel = "gpt-5.4"
	settings.LCAgentVisionProvider = "auto"
	settings.LCAgentMainVisionProvider = "openai"
	settings.LCAgentMainVisionModel = "gpt-5.4"

	if err := SaveEditableSettings(configPath, settings); err != nil {
		t.Fatalf("SaveEditableSettings() error = %v", err)
	}
	cfg, err := Parse("scan", []string{"--config", configPath})
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if got, want := cfg.LCAgentVisionProvider, "auto"; got != want {
		t.Fatalf("lcagent vision provider = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentMainVisionProvider, "openai"; got != want {
		t.Fatalf("lcagent main vision provider = %q, want %q", got, want)
	}
	if got, want := cfg.LCAgentMainVisionModel, "gpt-5.4"; got != want {
		t.Fatalf("lcagent main vision model = %q, want %q", got, want)
	}
}

func TestParseEditableSettingsRejectsInvalidThresholds(t *testing.T) {
	useTempHome(t)

	if _, err := ParseEditableSettings(AIBackendOpenAIAPI, AIBackendOpenAIAPI, "sk-test-example", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "/tmp/a", "", "", "", "auto", "yolo", "legacy", "headless", "manual", "task", "false", "false", "", "", "", "", "", "", "", "", "", "10m", "openrouter", "", "off", "", "off", "", "", "", "20m", "10m", "60s", "true", "false", DefaultMobileListenAddress); err == nil {
		t.Fatalf("expected validation error")
	}
}

func TestParseEditableSettingsRejectsInvalidCodexPreset(t *testing.T) {
	useTempHome(t)

	if _, err := ParseEditableSettings(AIBackendOpenAIAPI, AIBackendOpenAIAPI, "sk-test-example", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "/tmp/a", "", "", "", "auto", "turbo", "legacy", "headless", "manual", "task", "false", "false", "", "", "", "", "", "", "", "", "", "10m", "openrouter", "", "off", "", "off", "", "", "", "20m", "2h", "60s", "true", "false", DefaultMobileListenAddress); err == nil {
		t.Fatalf("expected codex preset validation error")
	}
}

func TestParseEditableSettingsRejectsInvalidClaudePermissionMode(t *testing.T) {
	useTempHome(t)

	if _, err := ParseEditableSettings(AIBackendOpenAIAPI, AIBackendOpenAIAPI, "sk-test-example", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "/tmp/a", "", "", "", "reckless", "yolo", "legacy", "headless", "manual", "task", "false", "false", "", "", "", "", "", "", "", "", "", "10m", "openrouter", "", "off", "", "off", "", "", "", "20m", "2h", "60s", "true", "false", DefaultMobileListenAddress); err == nil {
		t.Fatalf("expected Claude permission mode validation error")
	}
}

func TestParseEditableSettingsAllowsMissingOpenAIAPIKeyForNonAPIBackends(t *testing.T) {
	useTempHome(t)

	settings, err := ParseEditableSettings(AIBackendCodex, AIBackendUnset, "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "", "/tmp/a", "", "", "", "auto", "yolo", "legacy", "headless", "manual", "task", "false", "false", "", "", "", "", "", "", "", "", "", "10m", "openrouter", "", "off", "", "off", "", "", "", "20m", "2h", "60s", "true", "false", DefaultMobileListenAddress)
	if err != nil {
		t.Fatalf("ParseEditableSettings() error = %v", err)
	}
	if settings.AIBackend != AIBackendCodex {
		t.Fatalf("ai backend = %s, want %s", settings.AIBackend, AIBackendCodex)
	}
}

func TestSaveEditableSettingsBacksUpExistingConfig(t *testing.T) {
	useTempHome(t)
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	oldConfig := "ai_backend = \"deepseek\"\ndeepseek_api_key = \"old-secret\"\n"
	if err := os.WriteFile(configPath, []byte(oldConfig), 0o600); err != nil {
		t.Fatalf("write old config: %v", err)
	}

	settings := EditableSettingsFromAppConfig(Default())
	settings.PrivacyMode = true
	if err := SaveEditableSettings(configPath, settings); err != nil {
		t.Fatalf("SaveEditableSettings() error = %v", err)
	}

	backups, err := filepath.Glob(configPath + ".*.bak")
	if err != nil {
		t.Fatalf("glob config backups: %v", err)
	}
	if len(backups) != 1 {
		t.Fatalf("backup count = %d, want 1", len(backups))
	}
	raw, err := os.ReadFile(backups[0])
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(raw) != oldConfig {
		t.Fatalf("backup did not preserve the previous config")
	}
	info, err := os.Stat(backups[0])
	if err != nil {
		t.Fatalf("stat backup: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("backup mode = %o, want 600", info.Mode().Perm())
	}
}

func TestSaveEditableSettingsKeepsFileOnlySettings(t *testing.T) {
	useTempHome(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	want := []string{"/work/one", "~/work/two"}
	raw := fmt.Sprintf("private_readers = [%q, %q]\n", want[0], want[1])
	boardPath := filepath.Join(t.TempDir(), "project")
	raw += fmt.Sprintf(`
[[owner_boards]]
id = "prototype"
title = "Steel Crisis"
project_path = %q
url = "http://127.0.0.1:8745/"
legacy_acceptance = true
director_provider = "codex"
director_session_id = "director-1"
`, boardPath)
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}

	settings := EditableSettingsFromAppConfig(Default())
	settings.PrivacyMode = true
	if err := SaveEditableSettings(path, settings); err != nil {
		t.Fatal(err)
	}
	saved, err := readPrivateReaderSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	if !saved.PrivacyMode || !reflect.DeepEqual(saved.Paths, want) {
		t.Fatalf("saved policy = %#v, want privacy mode on and paths %q", saved, want)
	}
	cfg, err := Parse("scan", []string{"--config", path})
	if err != nil {
		t.Fatal(err)
	}
	wantBoard := OwnerBoard{ID: "prototype", Title: "Steel Crisis", ProjectPath: boardPath, URL: "http://127.0.0.1:8745/",
		LegacyAcceptance: true, DirectorProvider: "codex", DirectorSessionID: "director-1"}
	if len(cfg.OwnerBoards) != 1 || cfg.OwnerBoards[0] != wantBoard {
		t.Fatalf("saved boards = %#v, want %#v", cfg.OwnerBoards, wantBoard)
	}
}

func TestCleanupEditableSettingsBackupsKeepsNewestBoundedSet(t *testing.T) {
	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.toml")
	baseTime := time.Now().Add(-time.Hour)
	for i := 0; i < editableSettingsBackupRetention+5; i++ {
		stamp := baseTime.Add(time.Duration(i) * time.Minute)
		path := fmt.Sprintf("%s.%s.bak", configPath, stamp.UTC().Format("20060102-150405.000000000"))
		if err := os.WriteFile(path, []byte(fmt.Sprintf("backup %d", i)), 0o600); err != nil {
			t.Fatalf("write backup %d: %v", i, err)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatalf("chtimes backup %d: %v", i, err)
		}
	}

	removed, err := CleanupEditableSettingsBackups(configPath)
	if err != nil {
		t.Fatalf("CleanupEditableSettingsBackups() error = %v", err)
	}
	if removed != 5 {
		t.Fatalf("removed = %d, want 5", removed)
	}
	backups, err := filepath.Glob(configPath + ".*.bak")
	if err != nil {
		t.Fatalf("glob retained backups: %v", err)
	}
	if len(backups) != editableSettingsBackupRetention {
		t.Fatalf("retained backups = %d, want %d", len(backups), editableSettingsBackupRetention)
	}
	oldBackup := fmt.Sprintf("%s.%s.bak", configPath, baseTime.Add(4*time.Minute).UTC().Format("20060102-150405.000000000"))
	if _, err := os.Stat(oldBackup); !os.IsNotExist(err) {
		t.Fatalf("old backup should be removed, stat err = %v", err)
	}
	retainedBackup := fmt.Sprintf("%s.%s.bak", configPath, baseTime.Add(5*time.Minute).UTC().Format("20060102-150405.000000000"))
	if _, err := os.Stat(retainedBackup); err != nil {
		t.Fatalf("newest retained range should start at backup 5: %v", err)
	}
	manualBackup := configPath + ".manual.bak"
	if err := os.WriteFile(manualBackup, []byte("manual"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := CleanupEditableSettingsBackups(configPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(manualBackup); err != nil {
		t.Fatalf("non-generated backup should be retained: %v", err)
	}
}

func TestSaveEditableSettingsWritesReadableTOML(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")

	err := SaveEditableSettings(configPath, EditableSettings{
		AIBackend:                 AIBackendOpenAIAPI,
		BossChatBackend:           AIBackendOpenAIAPI,
		BossHelmModel:             "gpt-5.5",
		BossUtilityModel:          "gpt-5.4-mini",
		BossChatOllamaThinking:    true,
		OpenAIAPIKey:              "sk-test-example",
		OpenRouterAPIKey:          "or-test-example",
		OpenRouterModel:           "deepseek/deepseek-v4-flash",
		DeepSeekAPIKey:            "ds-test-example",
		DeepSeekModel:             "deepseek-v4-pro",
		MoonshotAPIKey:            "mk-test-example",
		MoonshotModel:             "kimi-k2.6",
		XiaomiBaseURL:             "https://token-plan-sgp.xiaomimimo.com/v1",
		XiaomiAPIKey:              "xm-test-example",
		XiaomiModel:               "mimo-v2.5-pro",
		ProjectReasoningEffort:    "high",
		MLXBaseURL:                "http://127.0.0.1:8080/v1",
		MLXAPIKey:                 "mlx",
		MLXModel:                  "mlx-community/Qwen3.5-9B-MLX-4bit",
		OllamaBaseURL:             "http://127.0.0.1:11434/v1",
		OllamaAPIKey:              "ollama",
		OllamaModel:               "qwen3.5:latest",
		IncludePaths:              []string{"/tmp/a", "/tmp/b"},
		ExcludePaths:              []string{"/tmp/skip"},
		ExcludeProjectPatterns:    []string{"quickgame_*", "secret-demo"},
		EmbeddedCodexModel:        "gpt-5.4",
		EmbeddedCodexReasoning:    "high",
		EmbeddedClaudeModel:       "sonnet",
		EmbeddedClaudeReasoning:   "max",
		EmbeddedOpenCodeModel:     "openai/gpt-5.4",
		EmbeddedOpenCodeReasoning: "medium",
		EmbeddedLCAgentModel:      "deepseek/deepseek-v4-pro",
		EmbeddedLCAgentReasoning:  "low",
		LCAgentPath:               "/usr/local/bin/lcagent",
		LCAgentEnvFile:            "/tmp/openrouter.env",
		LCAgentRoutePreset:        "cheap-scout",
		LCAgentProvider:           "deepseek",
		LCAgentAuto:               "medium",
		LCAgentAdminWrite:         true,
		LCAgentToolProfile:        "generous",
		LCAgentContextProfile:     "large",
		LCAgentRequestTimeout:     10 * time.Minute,
		LCAgentUtilityProvider:    "openrouter",
		LCAgentUtilityModel:       "deepseek/deepseek-v4-flash",
		LCAgentVisionProvider:     "deepseek",
		LCAgentVisionModel:        "deepseek/deepseek-v4-pro",
		LCAgentWebSearchBackend:   "google",
		LCAgentWebSearchAPIKey:    "google-key",
		LCAgentWebSearchEngineID:  "engine-id",
		LCAgentWebSearchURL:       "http://127.0.0.1:8888",
		ClaudePermissionMode:      claudecli.PermissionModeAuto,
		CodexLaunchPreset:         codexcli.PresetFullAuto,
		ConflictResolverProvider:  ConflictResolverProviderClaudeCode,
		PlaywrightPolicy: browserctl.Policy{
			ManagementMode:     browserctl.ManagementModeObserve,
			DefaultBrowserMode: browserctl.BrowserModeHeaded,
			LoginMode:          browserctl.LoginModePromote,
			IsolationScope:     browserctl.IsolationScopeProject,
		},
		PlaywrightCleanupPolicy: browserctl.ManagedPlaywrightCleanupPolicy{
			RetentionPeriod:       168 * time.Hour,
			CleanupInterval:       30 * time.Minute,
			DiskUsageCeilingBytes: 123456,
		},
		EngineerTodoCaptureMode: todocapture.ModeExplicitAndClearDeferrals,
		ScanInterval:            45 * time.Second,
		ActiveThreshold:         15 * time.Minute,
		StuckThreshold:          3 * time.Hour,
		MobileEnabled:           false,
		MobileInputEnabled:      true,
		MobileListenAddress:     "0.0.0.0:8787",
	})
	if err != nil {
		t.Fatalf("SaveEditableSettings() error = %v", err)
	}

	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config file: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, "include_paths = [") {
		t.Fatalf("saved config should include include_paths array: %q", text)
	}
	if !strings.Contains(text, `engineer_todo_capture_mode = "explicit_and_clear_deferrals"`) {
		t.Fatalf("saved config should include engineer TODO capture mode: %q", text)
	}
	if !strings.Contains(text, `conflict_resolver_provider = "claude_code"`) {
		t.Fatalf("saved config should include conflict resolver provider: %q", text)
	}
	if !strings.Contains(text, "ai_backend = \"openai_api\"") {
		t.Fatalf("saved config should include ai_backend: %q", text)
	}
	if !strings.Contains(text, "boss_chat_backend = \"openai_api\"") {
		t.Fatalf("saved config should include boss_chat_backend: %q", text)
	}
	if !strings.Contains(text, "boss_helm_model = \"gpt-5.5\"") {
		t.Fatalf("saved config should include boss_helm_model: %q", text)
	}
	if !strings.Contains(text, "boss_utility_model = \"gpt-5.4-mini\"") {
		t.Fatalf("saved config should include boss_utility_model: %q", text)
	}
	if !strings.Contains(text, "openai_api_key = \"sk-test-example\"") {
		t.Fatalf("saved config should include openai api key: %q", text)
	}
	for _, want := range []string{
		"openrouter_api_key = \"or-test-example\"",
		"openrouter_model = \"deepseek/deepseek-v4-flash\"",
		"deepseek_api_key = \"ds-test-example\"",
		"deepseek_model = \"deepseek-v4-pro\"",
		"moonshot_api_key = \"mk-test-example\"",
		"moonshot_model = \"kimi-k2.6\"",
		"xiaomi_base_url = \"https://token-plan-sgp.xiaomimimo.com/v1\"",
		"xiaomi_api_key = \"xm-test-example\"",
		"xiaomi_model = \"mimo-v2.5-pro\"",
		"project_reasoning_effort = \"high\"",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved config should include %q: %q", want, text)
		}
	}
	for _, want := range []string{
		"mlx_base_url = \"http://127.0.0.1:8080/v1\"",
		"mlx_api_key = \"mlx\"",
		"mlx_model = \"mlx-community/Qwen3.5-9B-MLX-4bit\"",
		"ollama_base_url = \"http://127.0.0.1:11434/v1\"",
		"ollama_api_key = \"ollama\"",
		"ollama_model = \"qwen3.5:latest\"",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved config should include %q: %q", want, text)
		}
	}
	if !strings.Contains(text, "exclude_paths = [") {
		t.Fatalf("saved config should include exclude_paths array: %q", text)
	}
	if !strings.Contains(text, "exclude_project_patterns = [") {
		t.Fatalf("saved config should include exclude_project_patterns array: %q", text)
	}
	for _, want := range []string{
		"playwright_management_mode = \"observe\"",
		"playwright_default_browser_mode = \"headed\"",
		"playwright_login_mode = \"promote\"",
		"playwright_isolation_scope = \"project\"",
		"playwright_state_retention = \"168h\"",
		"playwright_state_cleanup_interval = \"30m\"",
		"playwright_state_disk_ceiling_bytes = 123456",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved config should include %q: %q", want, text)
		}
	}
	if !strings.Contains(text, "embedded_codex_model = \"gpt-5.4\"") {
		t.Fatalf("saved config should include embedded codex model: %q", text)
	}
	if !strings.Contains(text, "embedded_codex_reasoning_effort = \"high\"") {
		t.Fatalf("saved config should include embedded codex reasoning: %q", text)
	}
	if !strings.Contains(text, "embedded_claude_model = \"sonnet\"") {
		t.Fatalf("saved config should include embedded claude model: %q", text)
	}
	if !strings.Contains(text, "embedded_claude_reasoning_effort = \"max\"") {
		t.Fatalf("saved config should include embedded claude reasoning: %q", text)
	}
	if !strings.Contains(text, "embedded_opencode_model = \"openai/gpt-5.4\"") {
		t.Fatalf("saved config should include embedded opencode model: %q", text)
	}
	if !strings.Contains(text, "embedded_opencode_reasoning_effort = \"medium\"") {
		t.Fatalf("saved config should include embedded opencode reasoning: %q", text)
	}
	if !strings.Contains(text, "embedded_lcagent_model = \"deepseek-v4-pro\"") {
		t.Fatalf("saved config should include embedded lcagent model: %q", text)
	}
	if !strings.Contains(text, "embedded_lcagent_reasoning_effort = \"low\"") {
		t.Fatalf("saved config should include embedded lcagent reasoning: %q", text)
	}
	for _, want := range []string{
		"lcagent_path = \"/usr/local/bin/lcagent\"",
		"lcagent_env_file = \"/tmp/openrouter.env\"",
		"lcagent_route_preset = \"cheap-scout\"",
		"lcagent_provider = \"deepseek\"",
		"lcagent_auto = \"medium\"",
		"lcagent_admin_write = true",
		"lcagent_tool_profile = \"generous\"",
		"lcagent_context_profile = \"large\"",
		"lcagent_request_timeout = \"10m\"",
		"lcagent_utility_provider = \"openrouter\"",
		"lcagent_utility_model = \"deepseek/deepseek-v4-flash\"",
		"lcagent_web_search_backend = \"google\"",
		"lcagent_web_search_api_key = \"google-key\"",
		"lcagent_web_search_engine_id = \"engine-id\"",
		"lcagent_web_search_url = \"http://127.0.0.1:8888\"",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved config should include %q: %q", want, text)
		}
	}
	if !strings.Contains(text, "codex_launch_preset = \"full-auto\"") {
		t.Fatalf("saved config should include codex launch preset: %q", text)
	}
	if !strings.Contains(text, "claude_permission_mode = \"auto\"") {
		t.Fatalf("saved config should include Claude permission mode: %q", text)
	}
	if !strings.Contains(text, "interval = \"45s\"") {
		t.Fatalf("saved config should include interval: %q", text)
	}
	if !strings.Contains(text, "active-threshold = \"15m\"") {
		t.Fatalf("saved config should include active threshold: %q", text)
	}
	if !strings.Contains(text, "stuck-threshold = \"3h\"") {
		t.Fatalf("saved config should include stuck threshold: %q", text)
	}
	for _, want := range []string{
		"mobile_enabled = false",
		"mobile_input_enabled = true",
		"mobile_listen_address = \"0.0.0.0:8787\"",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("saved config should include %q: %q", want, text)
		}
	}
	info, err := os.Stat(configPath)
	if err != nil {
		t.Fatalf("stat config file: %v", err)
	}
	if got, want := info.Mode().Perm(), os.FileMode(0o600); got != want {
		t.Fatalf("config file mode = %o, want %o", got, want)
	}
}

func TestSaveEditableSettingsCanDisableDefaultBossChatOllamaThinking(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	settings := EditableSettingsFromAppConfig(Default())
	settings.BossChatOllamaThinking = false

	if err := SaveEditableSettings(configPath, settings); err != nil {
		t.Fatalf("SaveEditableSettings() error = %v", err)
	}

	raw, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatalf("read config file: %v", err)
	}
	if text := string(raw); !strings.Contains(text, "boss_chat_ollama_thinking = false") {
		t.Fatalf("saved config should persist disabled boss_chat_ollama_thinking: %q", text)
	}
}

func TestLoadExcludeProjectPatternsUsesFallbackWhenKeyMissing(t *testing.T) {
	useTempHome(t)
	configPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(configPath, []byte("include_paths = [\"/tmp/demo\"]\n"), 0o644); err != nil {
		t.Fatalf("write config file: %v", err)
	}

	got, err := LoadExcludeProjectPatterns(configPath, []string{"demo-*"})
	if err != nil {
		t.Fatalf("LoadExcludeProjectPatterns() error = %v", err)
	}
	if want := []string{"demo-*"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("exclude project patterns = %v, want %v", got, want)
	}
}

func TestProjectNameExcludedSupportsWildcardPatterns(t *testing.T) {
	tests := []struct {
		name     string
		patterns []string
		value    string
		want     bool
	}{
		{name: "prefix wildcard", patterns: []string{"quickgame_*"}, value: "quickgame_19", want: true},
		{name: "infix wildcard", patterns: []string{"*control*"}, value: "LittleControlRoom", want: true},
		{name: "exact match", patterns: []string{"SecretDemo"}, value: "secretdemo", want: true},
		{name: "no match", patterns: []string{"client-*"}, value: "server-api", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ProjectNameExcluded(tt.value, tt.patterns); got != tt.want {
				t.Fatalf("ProjectNameExcluded(%q, %v) = %v, want %v", tt.value, tt.patterns, got, tt.want)
			}
		})
	}
}

func TestParseLeavesLegacyStateUntouched(t *testing.T) {
	home := useTempHome(t)

	legacyDir := filepath.Join(home, ".batondeck")
	if err := os.MkdirAll(legacyDir, 0o755); err != nil {
		t.Fatalf("create legacy dir: %v", err)
	}

	legacyDB := filepath.Join(legacyDir, "batondeck.sqlite")
	if err := os.WriteFile(legacyDB, []byte("sqlite"), 0o644); err != nil {
		t.Fatalf("write legacy db: %v", err)
	}

	cfg, err := Parse("scan", nil)
	if err != nil {
		t.Fatalf("parse config: %v", err)
	}

	preferredDir := filepath.Join(home, brand.DataDirName)
	preferredConfig := filepath.Join(preferredDir, brand.ConfigFileName)
	preferredDB := filepath.Join(preferredDir, brand.DBFileName)

	if cfg.ConfigPath != preferredConfig {
		t.Fatalf("config path = %s, want %s", cfg.ConfigPath, preferredConfig)
	}
	if cfg.DBPath != preferredDB {
		t.Fatalf("db path = %s, want %s", cfg.DBPath, preferredDB)
	}
	if cfg.ConfigLoaded {
		t.Fatalf("expected config to remain unloaded without a TOML file")
	}
	wantIncludePaths := []string{filepath.Join(home, "dev", "repos")}
	if !reflect.DeepEqual(cfg.IncludePaths, wantIncludePaths) {
		t.Fatalf("include paths = %v, want %v", cfg.IncludePaths, wantIncludePaths)
	}
	if _, err := os.Stat(preferredConfig); !os.IsNotExist(err) {
		t.Fatalf("expected no TOML config file to be created, err=%v", err)
	}
	if _, err := os.Stat(preferredDB); !os.IsNotExist(err) {
		t.Fatalf("expected preferred db to remain absent, err=%v", err)
	}
	if _, err := os.Stat(legacyDB); err != nil {
		t.Fatalf("expected legacy db to remain untouched, err=%v", err)
	}
}

func TestParseMigratesRetiredLCAgentBalancedPreset(t *testing.T) {
	useTempHome(t)
	path := filepath.Join(t.TempDir(), "config.toml")
	original := []byte("lcagent_route_preset = \"balanced\"\nlcagent_provider = \"openrouter\"\n")
	if err := os.WriteFile(path, original, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse("scan", []string{"--config", path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LCAgentRoutePreset != "" || cfg.LCAgentProvider != "deepseek" || cfg.EmbeddedLCAgentModel != "deepseek-v4-pro" || cfg.EmbeddedLCAgentReasoning != "high" || cfg.LCAgentAuto != "low" {
		t.Fatalf("legacy setup did not become an explicit Pro selection: %+v", EditableSettingsFromAppConfig(cfg))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(original) {
		t.Fatal("loading must not rewrite user config")
	}
	if err := SaveEditableSettings(path, EditableSettingsFromAppConfig(cfg)); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Parse("scan", []string{"--config", path})
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.LCAgentRoutePreset != "" || reloaded.EmbeddedLCAgentModel != "deepseek-v4-pro" {
		t.Fatal("save/reload restored the retired preset")
	}
}

func TestSavedYoloReviewChoice(t *testing.T) {
	for _, choice := range []codexcli.Preset{codexcli.PresetYolo, codexcli.PresetApproveForMe} {
		t.Run(string(choice), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			const tail = " # saved\n[extra]\nname = 'preserved'\n"
			content := "codex_launch_preset = 'yolo'" + tail
			if choice == codexcli.PresetYolo {
				content = "codex_review_chosen = false\n" + content
			}
			if err := os.WriteFile(path, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			parse := func(extra ...string) AppConfig {
				cfg, err := Parse("tui", append([]string{"--config", path}, extra...))
				if err != nil {
					t.Fatal(err)
				}
				return cfg
			}
			if !parse().OfferCodexReview || parse("--codex-launch-preset", "yolo").OfferCodexReview {
				t.Fatal("expected prompt only without an override")
			}
			if err := SaveCodexReviewChoice(path, choice); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(path)
			if err != nil || !strings.HasSuffix(string(raw), tail) {
				t.Fatalf("unrelated settings changed: %q, %v", raw, err)
			}
			cfg := parse()
			if cfg.OfferCodexReview || cfg.CodexLaunchPreset != choice {
				t.Fatalf("unexpected choice %s, prompt %t", cfg.CodexLaunchPreset, cfg.OfferCodexReview)
			}
			if err := SaveEditableSettings(path, EditableSettingsFromAppConfig(cfg)); err != nil {
				t.Fatal(err)
			}
			if parse().OfferCodexReview {
				t.Fatal("settings save lost choice")
			}
		})
	}
}

func TestDeskUserNameFreshAndUpgrade(t *testing.T) {
	for _, previous := range []string{"", "privacy_mode = true\nmobile_enabled = false\n"} {
		cfg := Default()
		cfg.ConfigPath = filepath.Join(t.TempDir(), "config.toml")
		if previous != "" {
			if err := os.WriteFile(cfg.ConfigPath, []byte(previous), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := applyConfigFile(&cfg); err != nil {
			t.Fatal(err)
		}
		if cfg.UserName != "" || cfg.UserLabel() != "user" {
			t.Fatal("guessed a name")
		}
		for _, next := range []string{"Jo 李", ""} {
			settings := EditableSettingsFromAppConfig(cfg)
			settings.UserName = next
			if err := SaveEditableSettings(cfg.ConfigPath, settings); err != nil {
				t.Fatal(err)
			}
			if err := applyConfigFile(&cfg); err != nil {
				t.Fatal(err)
			}
			want := next
			if want == "" {
				want = "user"
			}
			if cfg.UserName != next || cfg.UserLabel() != want || (previous != "" && (!cfg.PrivacyMode || cfg.MobileEnabled)) {
				t.Fatal(cfg.UserLabel())
			}
		}
	}
}
