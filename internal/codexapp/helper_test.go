package codexapp

import (
	"context"
	"encoding/json"
	"testing"

	"lcroom/internal/browserctl"
	"lcroom/internal/codexcli"
)

func TestPromptHelperLaunchRequestDisablesManagedPlaywright(t *testing.T) {
	req := promptHelperLaunchRequest("/tmp/lcroom-codex-helper")

	if req.Provider != ProviderCodex {
		t.Fatalf("provider = %q, want codex", req.Provider)
	}
	if req.ProjectPath != "/tmp/lcroom-codex-helper" {
		t.Fatalf("project path = %q", req.ProjectPath)
	}
	if !req.ForceNew || !req.ephemeral {
		t.Fatal("a prompt helper must start a fresh ephemeral thread")
	}
	if req.Preset != codexcli.PresetSafe {
		t.Fatalf("preset = %q, want safe", req.Preset)
	}
	if got := req.PlaywrightPolicy.Normalize().ManagementMode; got != browserctl.ManagementModeLegacy {
		t.Fatalf("playwright management mode = %s, want legacy", got)
	}
	if got := codexPlaywrightMCPConfigOverrides(req); got != nil {
		t.Fatalf("prompt helper should not configure Playwright MCP, got %#v", got)
	}
	if got := codexRuntimeMCPConfigOverrides(req); got != nil {
		t.Fatalf("prompt helper should not configure runtime MCP, got %#v", got)
	}
}

func TestPromptHelperStartsEphemeralThreads(t *testing.T) {
	ctx := context.Background()
	session := &appServerSession{
		projectPath: "/tmp/prompt-helper",
		ephemeral:   true,
		notify:      func() {},
		rpcCallHook: func(_ context.Context, method string, params any) (json.RawMessage, error) {
			if method != "thread/start" || !params.(threadStartParams).Ephemeral {
				t.Fatalf("expected an ephemeral thread/start, got %s %#v", method, params)
			}
			return json.RawMessage(`{"thread":{"id":"ephemeral-helper"}}`), nil
		},
	}
	if _, err := session.startThread(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := startHelperThread(ctx, session, session.projectPath); err != nil {
		t.Fatal(err)
	}
}
