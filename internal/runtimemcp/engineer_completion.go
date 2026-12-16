package runtimemcp

import (
	"encoding/json"

	"lcroom/internal/model"
)

func (s *Server) engineerCompletionToolAvailable() bool {
	return s.supportsStructuredTools() && s.sessionKey != "" && model.NormalizeSessionSource(model.SessionSource(s.provider)) == model.SessionSourceCodex
}

func engineerCompletionTool() mcpTool {
	return mcpTool{
		Name:        model.EngineerCompletionTool,
		Description: "Declare owner-attention status for the automatic report on this engineer dispatch. Call this just before your final report with the message ID from the current LCR dispatch. Use none only when the final report has no owner question, approval, blocker, error or urgent risk. This annotation does not send the report, complete the task, or grant permission.",
		InputSchema: map[string]any{
			"type": "object", "additionalProperties": false,
			"properties": map[string]any{
				"message_id":      map[string]any{"type": "string", "minLength": 1},
				"owner_attention": map[string]any{"type": "string", "enum": []string{model.EngineerAttentionNone, model.EngineerAttentionRequired}},
			},
			"required": []string{"message_id", "owner_attention"},
		},
	}
}

func (s *Server) confirmEngineerCompletion(args json.RawMessage) (toolCallResult, error) {
	var confirmation model.EngineerCompletionConfirmation
	if !s.engineerCompletionToolAvailable() || decodeStrictToolArgs(args, &confirmation) != nil || !confirmation.Valid() {
		return s.jsonToolResult(map[string]any{"error": "A managed Codex dispatch requires its message ID and owner_attention of none or required."}, true)
	}
	// Codex records this structured receipt against the actual tool-call turn.
	// The host verifies that turn and the dispatch before using the annotation.
	return s.jsonToolResult(confirmation, false)
}
