package runtimemcp

import (
	"encoding/json"
	"testing"

	"lcroom/internal/model"
)

func TestEngineerCompletionUsesStructuredCodexToolReceipt(t *testing.T) {
	s := &Server{provider: "codex", sessionKey: "managed", protocolVersion: structuredToolsProtocolVersion}
	found := false
	for _, tool := range s.tools() {
		if tool.Name == model.EngineerCompletionTool {
			found = true
		}
	}
	if !found {
		t.Fatal("managed Codex is missing the completion tool")
	}
	for _, args := range []string{
		`{"message_id":"dispatch","owner_attention":"none"}`,
		`{"message_id":"dispatch","owner_attention":"required"}`,
	} {
		raw := json.RawMessage(`{"name":"` + model.EngineerCompletionTool + `","arguments":` + args + `}`)
		result, err := s.handleToolCall(t.Context(), raw)
		var want model.EngineerCompletionConfirmation
		if err := json.Unmarshal([]byte(args), &want); err != nil {
			t.Fatal(err)
		}
		if err != nil || result.IsError || result.StructuredContent != want {
			t.Fatalf("tool receipt = %+v, %v", result, err)
		}
	}
	invalid, err := s.confirmEngineerCompletion(json.RawMessage(`{"message_id":"dispatch","owner_attention":"maybe"}`))
	if err != nil || !invalid.IsError || invalid.StructuredContent != nil {
		t.Fatalf("invalid declaration: %+v, %v", invalid, err)
	}
}

func TestEngineerCompletionToolReachesManagedClaudeCode(t *testing.T) {
	for _, tc := range []struct {
		name string
		s    *Server
		want bool
	}{
		{"claude legacy protocol", &Server{provider: "claude_code", sessionKey: "managed", protocolVersion: legacyProtocolVersion}, true},
		{"claude unmanaged", &Server{provider: "claude_code", protocolVersion: legacyProtocolVersion}, false},
		{"codex legacy protocol", &Server{provider: "codex", sessionKey: "managed", protocolVersion: legacyProtocolVersion}, false},
		{"opencode", &Server{provider: "opencode", sessionKey: "managed", protocolVersion: structuredToolsProtocolVersion}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found := false
			for _, tool := range tc.s.tools() {
				found = found || tool.Name == model.EngineerCompletionTool
			}
			if found != tc.want {
				t.Fatalf("completion tool listed=%t, want %t", found, tc.want)
			}
			raw := json.RawMessage(`{"name":"` + model.EngineerCompletionTool + `","arguments":{"message_id":"dispatch","owner_attention":"none"}}`)
			result, err := tc.s.handleToolCall(t.Context(), raw)
			if err != nil || result.IsError == tc.want || len(result.Content) != 1 {
				t.Fatalf("declaration = %+v, %v", result, err)
			}
		})
	}
}
