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
