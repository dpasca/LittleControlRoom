package codexapp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"lcroom/internal/agentinstructions"
)

const privateSentinel = "fake-private-guidance"

func instructionFixture(t *testing.T) string {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "host.toml")
	if err := os.WriteFile(agentinstructions.Path(cfg), []byte(privateSentinel), 0600); err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestAgentInstructionsCodexContext(t *testing.T) {
	guidance, err := agentinstructions.Snapshot(instructionFixture(t))
	if err != nil {
		t.Fatal(err)
	}
	s := &appServerSession{localGuidance: guidance, reportContract: true, notify: func() {}}
	s.rpcCallHook = func(_ context.Context, method string, raw any) (json.RawMessage, error) {
		params := raw.(turnStartParams)
		entry := params.AdditionalContext["little-control-room/agent-instructions"]
		if entry.Kind != applicationContextKind || entry.Value != guidance || len(params.AdditionalContext) != 2 || len(params.Input) != 1 || params.Input[0].Text != "hello" {
			t.Fatal("unexpected turn context or visible prose")
		}
		return json.RawMessage(`{"turn":{"id":"turn_1"}}`), nil
	}
	if err := s.startTurnWithInput(context.Background(), "thread", Submission{Text: "hello"}, "", "", "gpt-5", "high"); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(s.Snapshot().Transcript, privateSentinel) {
		t.Fatal("visible guidance")
	}
}

func TestAgentInstructionsClaudeAppend(t *testing.T) {
	for _, config := range []string{"", "{}"} {
		cfg := instructionFixture(t)
		opts := claudeMCPOptions{Config: config, Prompt: "native-mcp", ReportContract: "native-contract"}
		if err := opts.stageGuidance(cfg); err != nil {
			t.Fatal(err)
		}
		defer agentinstructions.Remove(opts.AppendFile)
		if err := os.WriteFile(agentinstructions.Path(cfg), []byte("edited"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, resume := range []string{"", "same-conversation"} {
			args := claudeTurnArgsWithMCP(resume, "", "", "", opts, "safety")
			i := slices.Index(args, "--append-system-prompt-file")
			if i < 0 || slices.Contains(args, "--append-system-prompt") || strings.Contains(strings.Join(args, " "), privateSentinel) {
				t.Fatal("unsafe args")
			}
			data, err := os.ReadFile(args[i+1])
			if err != nil || strings.Count(string(data), privateSentinel) != 1 || !strings.Contains(string(data), "native-contract") || strings.Contains(string(data), "native-mcp") != (config != "") {
				t.Fatal("combined prompt")
			}
		}
		s := &claudeCodeSession{mcpOptions: opts, closedCh: make(chan struct{})}
		s.closeClosedCh()
		if _, err := os.Stat(opts.AppendFile); !os.IsNotExist(err) {
			t.Fatal("snapshot not removed")
		}
	}
}

func TestAgentInstructionsOpenCode(t *testing.T) {
	t.Setenv("OPENCODE_CONFIG_CONTENT", `{"instructions":["global.md","project.md"]}`)
	req := LaunchRequest{InstructionsConfigPath: instructionFixture(t), ProjectPath: t.TempDir(), Provider: ProviderOpenCode, ResumeID: "old"}
	s := &openCodeSession{exitCh: make(chan struct{})}
	defer s.closeExitCh()
	if err := s.stageGuidance(&req); err != nil || req.instructionFile != "" {
		t.Fatal("injected into resume")
	}
	req.ForceNew = true
	if err := s.stageGuidance(&req); err != nil {
		t.Fatal(err)
	}
	cmd, err := buildOpenCodeServerCommandForLaunch(req, "")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(cmd.Env, " ")+strings.Join(cmd.Args, " "), privateSentinel) {
		t.Fatal("body in process metadata")
	}
	var config openCodeConfigOverride
	for _, e := range cmd.Env {
		if raw, ok := strings.CutPrefix(e, "OPENCODE_CONFIG_CONTENT="); ok {
			if err := json.Unmarshal([]byte(raw), &config); err != nil || strings.Contains(raw, `"system"`) {
				t.Fatal("system override")
			}
		}
	}
	if !slices.Equal(config.Instructions, []string{"global.md", "project.md", s.instructionFile}) {
		t.Fatal("instructions replaced")
	}
	if err := os.WriteFile(agentinstructions.Path(req.InstructionsConfigPath), []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	if body, err := agentinstructions.ReadStaged(s.instructionFile); err != nil || strings.Count(body, privateSentinel) != 1 {
		t.Fatal("snapshot changed")
	}
	s.closeExitCh()
	if _, err := os.Stat(s.instructionFile); !os.IsNotExist(err) {
		t.Fatal("snapshot not removed")
	}
}

func TestAgentInstructionsLCAgent(t *testing.T) {
	cfg := instructionFixture(t)
	root := t.TempDir()
	exe := filepath.Join(root, "fake-lcagent")
	script := `#!/bin/sh
printf '%s\n' "$@" > "$CAPTURE.args"
while [ "$#" -gt 1 ]; do
 if [ "$1" = "--lcr-guidance-file" ]; then cat "$2" > "$CAPTURE.body"; break; fi
 shift
done
printf '%s\n' '{"type":"session_meta","id":"lca_fake","cwd":"/tmp/demo"}' '{"type":"assistant_message","message":"done"}' '{"type":"turn_complete"}'
`
	if err := os.WriteFile(exe, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CAPTURE", exe)
	req := LaunchRequest{InstructionsConfigPath: cfg, Provider: ProviderLCAgent, ProjectPath: root, AppDataDir: t.TempDir(), ForceNew: true, LCAgentPath: exe}
	notify := make(chan struct{}, 20)
	s, err := newLCAgentSession(req, func() {
		select {
		case notify <- struct{}{}:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := os.WriteFile(agentinstructions.Path(cfg), []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.Submit("hello"); err != nil {
		t.Fatal(err)
	}
	snap := waitForLCAgentIdleSnapshot(t, s, notify)
	body, err := os.ReadFile(exe + ".body")
	if err != nil || strings.Count(string(body), privateSentinel) != 1 {
		t.Fatal("missing live snapshot", err)
	}
	args, err := os.ReadFile(exe + ".args")
	if err != nil || strings.Contains(string(args)+snap.Transcript, privateSentinel) {
		t.Fatal("body in argv or transcript")
	}
	fresh, err := newLCAgentSession(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if !strings.Contains(fresh.(*lcagentSession).localGuidance, "edited") {
		t.Fatal("missing update")
	}
	req.ForceNew = false
	req.ResumeID = "lca_replay"
	now := time.Now()
	writeLCAgentReplayArtifact(t, req.AppDataDir, now, req.ResumeID, []map[string]any{{"type": "session_meta", "id": req.ResumeID, "cwd": root, "started_at": now.Format(time.RFC3339Nano)}, {"type": "assistant_message", "session_id": req.ResumeID, "message": "old"}})
	resumed, err := newLCAgentSession(req, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resumed.Close()
	if !resumed.Snapshot().Started || resumed.(*lcagentSession).localGuidance != "" {
		t.Fatal("injected into replay")
	}
}

func TestAgentInstructionsOpenCodeFailedLaunch(t *testing.T) {
	cfg := instructionFixture(t)
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	t.Setenv("PATH", dir)
	t.Setenv("OPENCODE_CONFIG_CONTENT", "")
	t.Setenv("HOME", dir)
	// Record only the server config and stop before startup.
	script := `#!/bin/sh
printf '%s' "$OPENCODE_CONFIG_CONTENT" > "$HOME/override.json"
exit 1
`
	if err := os.WriteFile(filepath.Join(dir, "opencode"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := newOpenCodeSession(LaunchRequest{Provider: ProviderOpenCode, ProjectPath: dir, AppDataDir: dir, InstructionsConfigPath: cfg, ForceNew: true}, func() {})
	if err == nil || strings.Contains(err.Error(), privateSentinel) {
		t.Fatal("missing or unsafe launch error")
	}
	data, err := os.ReadFile(filepath.Join(dir, "override.json"))
	var override openCodeConfigOverride
	if err != nil || json.Unmarshal(data, &override) != nil || len(override.Instructions) != 1 || strings.Contains(string(data), privateSentinel) {
		t.Fatal("server did not get private file reference", err)
	}
	if _, err := os.Stat(filepath.Dir(override.Instructions[0])); !os.IsNotExist(err) {
		t.Fatal("failed launch left guidance behind")
	}
}

func TestAgentInstructionsClaudeFailedLaunch(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "lcr-c.")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv("TMPDIR", dir)
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}

	refused := errors.New("host refused the initial turn")
	var stagedDir string
	req := LaunchRequest{
		Provider:               ProviderClaudeCode,
		ProjectPath:            t.TempDir(),
		AppDataDir:             t.TempDir(),
		ForceNew:               true,
		InstructionsConfigPath: instructionFixture(t),
		Prompt:                 "hello",
		SubmissionAdmission: func(_, _ string) (func(), error) {
			paths, err := filepath.Glob(filepath.Join(dir, "lcroom-guidance-*"))
			if err != nil || len(paths) != 1 {
				t.Fatalf("expected one staged file directory before initial submission, got %v, %v", paths, err)
			}
			stagedDir = paths[0]
			return nil, refused
		},
	}
	session, err := newClaudeCodeSession(req, func() {})
	if session != nil || !errors.Is(err, refused) {
		t.Fatalf("launch = %v, %v, want refusal", session, err)
	}
	if _, err := os.Stat(stagedDir); !os.IsNotExist(err) {
		t.Fatalf("failed Claude launch left its guidance directory: %v", err)
	}
}
