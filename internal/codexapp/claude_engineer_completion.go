package codexapp

import (
	"context"
	"encoding/json"
	"strings"

	"lcroom/internal/model"
)

const claudeRuntimeMCPConfirmCompletionTool = "mcp__lcr_runtime__" + model.EngineerCompletionTool

// claudeEngineerCompletion follows one LCR-dispatched Claude Code turn on the
// live stream, the counterpart of Codex's turn-history check. The turn is
// routine only when the dispatch prompt opened it alone, its last tool call
// was a successful confirm_engineer_completion for that message with
// owner_attention none, and only assistant prose followed.
type claudeEngineerCompletion struct {
	messageID     string
	confirmToolID string
	confirmed     bool
	final         bool
	invalid       bool
}

func (c *claudeEngineerCompletion) observeToolUse(toolUseID, name string, input json.RawMessage) {
	if c.messageID == "" || c.invalid {
		return
	}
	// Further work after a declaration requires a fresh confirmation.
	c.confirmed, c.final, c.confirmToolID = false, false, ""
	server, tool := claudeMCPToolCallInfo(name)
	if server != "lcr_runtime" {
		return
	}
	switch tool {
	case "request_browser_attention":
		c.invalid = true
	case model.EngineerCompletionTool:
		var declared model.EngineerCompletionConfirmation
		toolUseID = strings.TrimSpace(toolUseID)
		if toolUseID == "" || json.Unmarshal(input, &declared) != nil ||
			declared.MessageID != c.messageID || declared.OwnerAttention != model.EngineerAttentionNone {
			c.invalid = true
			return
		}
		c.confirmToolID = toolUseID
	}
}

func (c *claudeEngineerCompletion) observeToolResult(toolUseID string, failed bool) {
	if c.confirmToolID == "" || strings.TrimSpace(toolUseID) != c.confirmToolID {
		return
	}
	c.confirmToolID = ""
	if failed {
		c.invalid = true
		return
	}
	c.confirmed = true
}

func (c *claudeEngineerCompletion) observeText() {
	c.final = c.confirmed
}

func (c claudeEngineerCompletion) routineMessageID() string {
	if c.invalid || !c.confirmed || !c.final || c.confirmToolID != "" {
		return ""
	}
	return c.messageID
}

// ConfirmedEngineerCompletion returns the dispatch message ID when the settled
// turn in snapshot declared a routine report. Any later input, error, pending
// interaction or transcript change opts out.
func (s *claudeCodeSession) ConfirmedEngineerCompletion(_ context.Context, snapshot Snapshot) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	messageID := s.engineerCompletion.routineMessageID()
	if messageID == "" || s.closed || s.busy || s.externalTurnActive || s.compacting || s.checkpointPending ||
		s.interruptPending || strings.TrimSpace(s.lastError) != "" || s.pendingApproval != nil || s.pendingToolInput != nil ||
		!s.latestTurnStateKnown || !s.latestTurnCompleted || s.runningBackgroundTaskCountLocked() > 0 ||
		snapshot.ThreadID == "" || snapshot.ThreadID != s.sessionID || snapshot.TranscriptRevision != s.transcriptRevision {
		return ""
	}
	return messageID
}
