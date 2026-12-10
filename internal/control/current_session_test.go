package control

import (
	"encoding/json"
	"testing"
)

func TestCurrentSessionAddressingValidationAndPermission(t *testing.T) {
	base := EngineerSendPromptInput{ProjectPath: "/target", Provider: ProviderCodex, SessionMode: SessionModeResumeOrNew, FollowCurrentSession: true, Prompt: "Project checkpoint"}
	for _, tc := range []struct {
		name  string
		edit  func(*EngineerSendPromptInput)
		valid bool
	}{
		{"current", func(*EngineerSendPromptInput) {}, true},
		{"exact and current", func(i *EngineerSendPromptInput) { i.TargetSessionID = "old-thread" }, false},
		{"new", func(i *EngineerSendPromptInput) { i.SessionMode = SessionModeNew }, false},
		{"auto provider", func(i *EngineerSendPromptInput) { i.Provider = ProviderAuto }, false},
		{"model", func(i *EngineerSendPromptInput) { i.Model = "changed" }, false},
		{"todo", func(i *EngineerSendPromptInput) { i.TodoID = 1 }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := base
			tc.edit(&input)
			_, err := NormalizeEngineerSendPromptInput(input)
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v error=%v", tc.valid, err)
			}
		})
	}
	permission := func(input EngineerSendPromptInput) ControlPermission {
		t.Helper()
		args, _ := json.Marshal(input)
		p, ok := PermissionForOperation(Operation{ProjectPath: "/caller", Provider: "codex", SessionKey: "caller-key", Invocation: Invocation{Capability: CapabilityEngineerSendPrompt, Args: args}})
		if !ok {
			t.Fatal("message did not qualify for a scoped permission")
		}
		return p
	}
	current := permission(base)
	base.FollowCurrentSession = false
	base.TargetSessionID = "exact"
	exact := permission(base)
	if current.Constraints == exact.Constraints {
		t.Fatal("current-session addressing silently widened an existing exact-session permission")
	}
}

func TestStartIfClosedUsesSeparateLaunchPermission(t *testing.T) {
	op := Operation{ProjectPath: "/caller", Provider: "codex", SessionKey: "caller-key", Capability: CapabilityEngineerSendPrompt}
	input := EngineerSendPromptInput{ProjectPath: "/target", Provider: ProviderClaudeCode, SessionMode: SessionModeStartIfClosed, Prompt: "A new assignment"}
	setInput := func(input EngineerSendPromptInput) {
		t.Helper()
		args, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		op.Invocation = Invocation{Capability: op.Capability, Args: args}
	}
	setInput(input)
	launch, ok := PermissionForOperation(op)
	if !ok || launch.Target != "/target" {
		t.Fatalf("launch permission = %+v, eligible = %v", launch, ok)
	}
	if _, ok := CollaborationForOperation(op); ok {
		t.Fatal("a messaging grant would authorize a launch")
	}
	input.SessionMode = SessionModeResumeOrNew
	input.FollowCurrentSession = true
	setInput(input)
	message, ok := PermissionForOperation(op)
	if !ok || message.Constraints == launch.Constraints {
		t.Fatalf("message permission = %+v, eligible = %v", message, ok)
	}
	input.SessionMode = SessionModeStartIfClosed
	if _, err := NormalizeEngineerSendPromptInput(input); err == nil {
		t.Fatal("accepted two conflicting delivery modes")
	}
}
