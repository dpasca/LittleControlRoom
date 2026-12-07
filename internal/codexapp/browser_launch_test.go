package codexapp

import (
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"

	"lcroom/internal/browserctl"
	"lcroom/internal/codexcli"
	"lcroom/internal/projectrun"
	"lcroom/internal/todocapture"
)

func TestCodexPlaywrightMCPConfigOverridesManagedHeadless(t *testing.T) {
	t.Setenv("LCR_PLAYWRIGHT_MEDIA_BROWSER", "1")
	t.Setenv("LCR_PLAYWRIGHT_BROWSER_EXECUTABLE", "/tmp/browser with spaces")
	t.Setenv("LCR_PLAYWRIGHT_BROWSER_CHANNEL", "msedge")
	req := LaunchRequest{
		Provider:          ProviderCodex,
		ProjectPath:       "/tmp/demo",
		AppDataDir:        "/tmp/lcr-data",
		CLIExecutablePath: "/tmp/lcroom-test-bin",
		PlaywrightPolicy: browserctl.Policy{
			ManagementMode:     browserctl.ManagementModeManaged,
			DefaultBrowserMode: browserctl.BrowserModeHeadless,
			LoginMode:          browserctl.LoginModePromote,
			IsolationScope:     browserctl.IsolationScopeTask,
		},
		ManagedBrowserSessionKey: "session-demo",
	}

	got := codexPlaywrightMCPConfigOverrides(req)
	if len(got) != 5 {
		t.Fatalf("codexPlaywrightMCPConfigOverrides() len = %d, want 5", len(got))
	}
	if got[0] != `mcp_servers.playwright.command="/tmp/lcroom-test-bin"` {
		t.Fatalf("command override = %q, want configured lcroom executable path", got[0])
	}
	launchMode := string(browserctl.ManagedLaunchModeForPolicy(req.PlaywrightPolicy))
	for _, want := range []string{
		`"playwright-mcp"`,
		`"--project-path","/tmp/demo"`,
		`"--data-dir","/tmp/lcr-data"`,
		`"--session-key","session-demo"`,
		`"--launch-mode","` + launchMode + `"`,
		`"--profile-key","`,
	} {
		if !strings.Contains(got[1], want) {
			t.Fatalf("args override = %q, want substring %q", got[1], want)
		}
	}
	for _, want := range []string{
		`mcp_servers.playwright.env.LCR_PLAYWRIGHT_MEDIA_BROWSER="1"`,
		`mcp_servers.playwright.env.LCR_PLAYWRIGHT_BROWSER_EXECUTABLE="/tmp/browser with spaces"`,
		`mcp_servers.playwright.env.LCR_PLAYWRIGHT_BROWSER_CHANNEL="msedge"`,
	} {
		if !containsString(got[2:], want) {
			t.Fatalf("browser environment overrides = %#v, want %q", got[2:], want)
		}
	}
}

func TestCodexPlaywrightMCPConfigOverridesManagedHeaded(t *testing.T) {
	req := LaunchRequest{
		Provider:          ProviderCodex,
		ProjectPath:       "/tmp/demo",
		AppDataDir:        "/tmp/lcr-data",
		CLIExecutablePath: "/tmp/lcroom-test-bin",
		PlaywrightPolicy: browserctl.Policy{
			ManagementMode:     browserctl.ManagementModeManaged,
			DefaultBrowserMode: browserctl.BrowserModeHeaded,
			LoginMode:          browserctl.LoginModePromote,
			IsolationScope:     browserctl.IsolationScopeProject,
		},
		ManagedBrowserSessionKey: "session-demo",
	}

	got := codexPlaywrightMCPConfigOverrides(req)
	if len(got) < 2 {
		t.Fatalf("codexPlaywrightMCPConfigOverrides() len = %d, want at least 2", len(got))
	}
	if !strings.Contains(got[1], `--launch-mode","headed"`) {
		t.Fatalf("args override = %q, want headed launch mode", got[1])
	}
}

func TestCodexPlaywrightMCPConfigOverridesUsesCurrentExecutableByDefault(t *testing.T) {
	dataDir := t.TempDir()
	req := LaunchRequest{
		Provider:    ProviderCodex,
		ProjectPath: "/tmp/demo",
		AppDataDir:  dataDir,
		PlaywrightPolicy: browserctl.Policy{
			ManagementMode:     browserctl.ManagementModeManaged,
			DefaultBrowserMode: browserctl.BrowserModeHeadless,
			LoginMode:          browserctl.LoginModePromote,
			IsolationScope:     browserctl.IsolationScopeTask,
		},
		ManagedBrowserSessionKey: "session-demo",
	}

	got := codexPlaywrightMCPConfigOverrides(req)
	if len(got) < 2 {
		t.Fatalf("codexPlaywrightMCPConfigOverrides() len = %d, want at least 2", len(got))
	}
	executablePath, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable() error = %v", err)
	}
	wantExecutable, err := durableLCRCLIExecutablePath(executablePath, dataDir)
	if err != nil {
		t.Fatalf("durableLCRCLIExecutablePath() error = %v", err)
	}
	if got[0] != `mcp_servers.playwright.command="`+wantExecutable+`"` {
		t.Fatalf("command override = %q, want lcroom executable %q", got[0], wantExecutable)
	}
}

func TestCodexPlaywrightMCPConfigOverridesClassicBrowserBehavior(t *testing.T) {
	req := LaunchRequest{
		Provider:    ProviderCodex,
		ProjectPath: "/tmp/demo",
		PlaywrightPolicy: browserctl.Policy{
			ManagementMode:     browserctl.ManagementModeLegacy,
			DefaultBrowserMode: browserctl.BrowserModeHeaded,
			LoginMode:          browserctl.LoginModeManual,
			IsolationScope:     browserctl.IsolationScopeProject,
		},
	}

	if got := codexPlaywrightMCPConfigOverrides(req); got != nil {
		t.Fatalf("codexPlaywrightMCPConfigOverrides() = %#v, want nil", got)
	}
}

func TestOpenCodePlaywrightMCPOverrideManagedHeadless(t *testing.T) {
	req := LaunchRequest{
		Provider:          ProviderOpenCode,
		ProjectPath:       "/tmp/demo",
		AppDataDir:        "/tmp/lcr-data",
		CLIExecutablePath: "/tmp/lcroom-test-bin",
		PlaywrightPolicy: browserctl.Policy{
			ManagementMode:     browserctl.ManagementModeManaged,
			DefaultBrowserMode: browserctl.BrowserModeHeadless,
			LoginMode:          browserctl.LoginModePromote,
			IsolationScope:     browserctl.IsolationScopeTask,
		},
		ManagedBrowserSessionKey: "session-demo",
	}

	raw, ok, err := openCodePlaywrightMCPOverride(req)
	if err != nil {
		t.Fatalf("openCodePlaywrightMCPOverride() error = %v", err)
	}
	if !ok {
		t.Fatal("openCodePlaywrightMCPOverride() ok = false, want true")
	}

	var got struct {
		Type    string   `json:"type"`
		Command []string `json:"command"`
		Enabled bool     `json:"enabled"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal override: %v", err)
	}
	if got.Type != "local" {
		t.Fatalf("override type = %q, want local", got.Type)
	}
	if !got.Enabled {
		t.Fatal("override enabled = false, want true")
	}
	if len(got.Command) < 2 {
		t.Fatalf("override command = %#v, want executable plus args", got.Command)
	}
	if got.Command[0] != "/tmp/lcroom-test-bin" {
		t.Fatalf("override executable = %q, want configured lcroom executable", got.Command[0])
	}
	launchMode := string(browserctl.ManagedLaunchModeForPolicy(req.PlaywrightPolicy))
	for _, want := range []string{
		"playwright-mcp",
		"--provider", "opencode",
		"--project-path", "/tmp/demo",
		"--data-dir", "/tmp/lcr-data",
		"--session-key", "session-demo",
		"--launch-mode", launchMode,
	} {
		if !containsString(got.Command, want) {
			t.Fatalf("override command = %#v, want entry %q", got.Command, want)
		}
	}
}

func TestOpenCodePlaywrightMCPOverrideClassicBrowserBehavior(t *testing.T) {
	req := LaunchRequest{
		Provider:    ProviderOpenCode,
		ProjectPath: "/tmp/demo",
		PlaywrightPolicy: browserctl.Policy{
			ManagementMode:     browserctl.ManagementModeLegacy,
			DefaultBrowserMode: browserctl.BrowserModeHeaded,
			LoginMode:          browserctl.LoginModeManual,
			IsolationScope:     browserctl.IsolationScopeProject,
		},
	}

	if raw, ok, err := openCodePlaywrightMCPOverride(req); err != nil {
		t.Fatalf("openCodePlaywrightMCPOverride() error = %v", err)
	} else if ok || raw != nil {
		t.Fatalf("openCodePlaywrightMCPOverride() = (%q, %v), want nil,false", string(raw), ok)
	}
}

func TestManagedPlaywrightMCPCommandSupportsClaudeCode(t *testing.T) {
	req := LaunchRequest{
		Provider:                 ProviderClaudeCode,
		ProjectPath:              "/tmp/demo",
		AppDataDir:               "/tmp/lcr-data",
		CLIExecutablePath:        "/tmp/lcroom-test-bin",
		ManagedBrowserSessionKey: "claude-browser-session",
		PlaywrightPolicy:         browserctl.DefaultPolicy(),
	}

	executable, args, ok := managedPlaywrightMCPCommand(req)
	if !ok {
		t.Fatal("managedPlaywrightMCPCommand() ok = false, want Claude Code support")
	}
	if executable != "/tmp/lcroom-test-bin" {
		t.Fatalf("managedPlaywrightMCPCommand() executable = %q, want LCR binary", executable)
	}
	for _, want := range []string{
		"playwright-mcp",
		"--provider", string(ProviderClaudeCode),
		"--session-key", "claude-browser-session",
		"--project-path", "/tmp/demo",
	} {
		if !containsString(args, want) {
			t.Fatalf("managedPlaywrightMCPCommand() args = %#v, want %q", args, want)
		}
	}
}

func TestCodexRuntimeMCPConfigOverrides(t *testing.T) {
	manager := projectrun.NewManager()
	defer func() { _ = manager.CloseAll() }()
	req := LaunchRequest{
		Provider:                 ProviderCodex,
		ProjectPath:              "/tmp/demo",
		AppDataDir:               "/tmp/lcr-data",
		AppDBPath:                "/tmp/lcr-data/custom.sqlite",
		CLIExecutablePath:        "/tmp/lcroom-test-bin",
		ResumeID:                 "session-demo",
		ManagedBrowserSessionKey: "browser-session",
		TodoCaptureMode:          todocapture.ModeExplicit,
		TodoCaptureSessionKey:    "capture-session",
		RuntimeManager:           manager,
	}

	got := codexRuntimeMCPConfigOverrides(req)
	if len(got) != 2 {
		t.Fatalf("codexRuntimeMCPConfigOverrides() len = %d, want 2", len(got))
	}
	if got[0] != `mcp_servers.lcr_runtime.command="/tmp/lcroom-test-bin"` {
		t.Fatalf("runtime command override = %q, want configured lcroom executable", got[0])
	}
	for _, want := range []string{
		`"runtime-mcp"`,
		`"--provider","codex"`,
		`"--project-path","/tmp/demo"`,
		`"--control-scope","portfolio"`,
		`"--query-scope","portfolio"`,
		`"--data-dir","/tmp/lcr-data"`,
		`"--db-path","/tmp/lcr-data/custom.sqlite"`,
		`"--todo-capture-mode","explicit_only"`,
		`"--browser-session-key","browser-session"`,
		`"--session-key","capture-session"`,
	} {
		if !strings.Contains(got[1], want) {
			t.Fatalf("runtime args override = %q, want substring %q", got[1], want)
		}
	}
}

func TestEnsureTodoCaptureSessionKeyDoesNotReuseResumeIDForFreshThread(t *testing.T) {
	req := LaunchRequest{
		ResumeID: "previous-thread",
		ForceNew: true,
	}
	ensureTodoCaptureSessionKey(&req)
	if strings.TrimSpace(req.TodoCaptureSessionKey) == "" {
		t.Fatal("fresh thread TODO capture session key is empty")
	}
	if req.TodoCaptureSessionKey == req.ResumeID {
		t.Fatalf("fresh thread TODO capture session key reused old resume id %q", req.ResumeID)
	}
}

func TestEnsureTodoCaptureSessionKeyUsesResumeIDForReconnect(t *testing.T) {
	req := LaunchRequest{
		ResumeID: "existing-thread",
	}
	ensureTodoCaptureSessionKey(&req)
	if req.TodoCaptureSessionKey != req.ResumeID {
		t.Fatalf("reconnect TODO capture session key = %q, want resume id %q", req.TodoCaptureSessionKey, req.ResumeID)
	}
}

func TestOpenCodeRuntimeMCPOverride(t *testing.T) {
	manager := projectrun.NewManager()
	defer func() { _ = manager.CloseAll() }()
	req := LaunchRequest{
		Provider:                 ProviderOpenCode,
		ProjectPath:              "/tmp/demo",
		AppDataDir:               "/tmp/lcr-data",
		CLIExecutablePath:        "/tmp/lcroom-test-bin",
		ResumeID:                 "session-demo",
		ManagedBrowserSessionKey: "browser-session",
		RuntimeManager:           manager,
	}

	raw, ok, err := openCodeRuntimeMCPOverride(req)
	if err != nil {
		t.Fatalf("openCodeRuntimeMCPOverride() error = %v", err)
	}
	if !ok {
		t.Fatal("openCodeRuntimeMCPOverride() ok = false, want true")
	}
	var got struct {
		Type    string   `json:"type"`
		Command []string `json:"command"`
		Enabled bool     `json:"enabled"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal runtime override: %v", err)
	}
	if got.Type != "local" || !got.Enabled {
		t.Fatalf("runtime override type/enabled = %q/%t, want local/true", got.Type, got.Enabled)
	}
	for _, want := range []string{"/tmp/lcroom-test-bin", "runtime-mcp", "--provider", "opencode", "--project-path", "/tmp/demo", "--browser-session-key", "browser-session"} {
		if !containsString(got.Command, want) {
			t.Fatalf("runtime override command = %#v, want entry %q", got.Command, want)
		}
	}
}

func TestBuildOpenCodeServerCommandForLaunchAppliesDataHomeOverride(t *testing.T) {
	req := LaunchRequest{
		Provider:         ProviderOpenCode,
		ProjectPath:      "/tmp/demo",
		Preset:           codexcli.PresetSafe,
		OpenCodeDataHome: "/tmp/opencode-data-home",
	}

	cmd, err := buildOpenCodeServerCommandForLaunch(req, "/tmp/opencode-config-home")
	if err != nil {
		t.Fatalf("buildOpenCodeServerCommandForLaunch() error = %v", err)
	}

	if !containsString(cmd.Env, "XDG_CONFIG_HOME=/tmp/opencode-config-home") {
		t.Fatalf("cmd.Env = %#v, want XDG_CONFIG_HOME override", cmd.Env)
	}
	if !containsString(cmd.Env, "XDG_DATA_HOME=/tmp/opencode-data-home") {
		t.Fatalf("cmd.Env = %#v, want XDG_DATA_HOME override", cmd.Env)
	}
}

func TestApplyCodexPlaywrightMCPOverridesAppendsConfigArgs(t *testing.T) {
	cmd := exec.Command("codex", "app-server")
	applyCodexPlaywrightMCPOverrides(cmd, LaunchRequest{
		Provider:                 ProviderCodex,
		ProjectPath:              "/tmp/demo",
		AppDataDir:               "/tmp/lcr-data",
		ManagedBrowserSessionKey: "session-demo",
		CLIExecutablePath:        "/tmp/lcroom-test-bin",
		PlaywrightPolicy: browserctl.Policy{
			ManagementMode:     browserctl.ManagementModeManaged,
			DefaultBrowserMode: browserctl.BrowserModeHeadless,
			LoginMode:          browserctl.LoginModePromote,
			IsolationScope:     browserctl.IsolationScopeTask,
		},
	})

	if len(cmd.Args) < 6 {
		t.Fatalf("cmd.Args len = %d, want at least 6", len(cmd.Args))
	}
	if cmd.Args[0] != "codex" || cmd.Args[1] != "app-server" || cmd.Args[2] != "-c" || cmd.Args[4] != "-c" {
		t.Fatalf("cmd.Args prefix = %#v, want codex app-server -c ... -c ...", cmd.Args)
	}
	if !strings.Contains(cmd.Args[3], `mcp_servers.playwright.command=`) {
		t.Fatalf("command override = %q, want playwright command override", cmd.Args[3])
	}
	if !strings.Contains(cmd.Args[5], `"playwright-mcp"`) {
		t.Fatalf("args override = %q, want lcroom wrapper args", cmd.Args[5])
	}
}

func TestApplyCodexMCPOverridesAppendsPlaywrightAndRuntimeConfigArgs(t *testing.T) {
	cmd := exec.Command("codex", "app-server")
	manager := projectrun.NewManager()
	defer func() { _ = manager.CloseAll() }()
	applyCodexMCPOverrides(cmd, LaunchRequest{
		Provider:                 ProviderCodex,
		ProjectPath:              "/tmp/demo",
		AppDataDir:               "/tmp/lcr-data",
		ManagedBrowserSessionKey: "session-demo",
		CLIExecutablePath:        "/tmp/lcroom-test-bin",
		RuntimeManager:           manager,
		PlaywrightPolicy: browserctl.Policy{
			ManagementMode:     browserctl.ManagementModeManaged,
			DefaultBrowserMode: browserctl.BrowserModeHeadless,
			LoginMode:          browserctl.LoginModePromote,
			IsolationScope:     browserctl.IsolationScopeTask,
		},
	})

	if len(cmd.Args) < 10 {
		t.Fatalf("cmd.Args len = %d, want at least 10: %#v", len(cmd.Args), cmd.Args)
	}
	runtimeArgs := cmd.Args[len(cmd.Args)-4:]
	if !strings.Contains(cmd.Args[3], `mcp_servers.playwright.command=`) ||
		!strings.Contains(cmd.Args[5], `"playwright-mcp"`) ||
		!strings.Contains(runtimeArgs[1], `mcp_servers.lcr_runtime.command=`) ||
		!strings.Contains(runtimeArgs[3], `"runtime-mcp"`) {
		t.Fatalf("cmd.Args = %#v, want playwright and runtime MCP overrides", cmd.Args)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
