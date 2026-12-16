package codexapp

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"lcroom/internal/model"
)

// Find the provider's exact input item after an acknowledged turn/start.
// Steered turns, partial histories and ambiguous user items stay expanded.
func (s *appServerSession) recordStartedTurnActivity(threadID, turnID string, record func(context.Context, string, string) (model.EngineerActivity, error)) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result, err := s.call(ctx, "thread/turns/list", threadTurnsListParams{
		ThreadID: threadID, Limit: 3, SortDirection: "desc", ItemsView: "full",
	})
	if err != nil {
		return
	}
	itemID := initialActivityItem(result, turnID)
	if itemID == "" {
		return
	}
	activity, err := record(ctx, threadID, itemID)
	if err != nil || activity.Status == "" {
		return
	}
	s.mu.Lock()
	if s.engineerActivity == nil {
		s.engineerActivity = make(map[string]model.EngineerActivity)
	}
	s.engineerActivity[itemID] = activity
	s.invalidateTranscriptCacheLocked()
	s.mu.Unlock()
	s.notify()
}

func initialActivityItem(result json.RawMessage, turnID string) string {
	var page threadTurnsPage
	if turnID == "" || json.Unmarshal(result, &page) != nil {
		return ""
	}
	for _, turn := range page.Data {
		if turn.ID != turnID || turn.ItemsView != "full" {
			continue
		}
		var itemID string
		users := 0
		for _, item := range turn.Items {
			if decodeRawString(item["type"]) == "userMessage" {
				users++
				itemID = strings.TrimSpace(decodeRawString(item["id"]))
			}
		}
		if users == 1 {
			return itemID
		}
		return ""
	}
	return ""
}

// ConfirmedEngineerCompletion uses a full provider turn to verify the tool
// receipt. Older providers, steered dispatches and incomplete histories opt out.
func (s *appServerSession) ConfirmedEngineerCompletion(ctx context.Context, snapshot Snapshot) string {
	s.mu.Lock()
	turnID, messageID := s.engineerDispatchTurnID, s.engineerDispatchMessageID
	current := s.matchesEngineerCompletionLocked(snapshot, turnID, messageID)
	s.mu.Unlock()
	if !current {
		return ""
	}

	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	result, err := s.call(ctx, "thread/turns/list", threadTurnsListParams{
		ThreadID: snapshot.ThreadID, Limit: 1, SortDirection: "desc", ItemsView: "full",
	})
	if err != nil || !confirmedEngineerTurn(result, turnID, messageID) {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.matchesEngineerCompletionLocked(snapshot, turnID, messageID) {
		return messageID
	}
	return ""
}

func (s *appServerSession) matchesEngineerCompletionLocked(snapshot Snapshot, turnID, messageID string) bool {
	return turnID != "" && messageID != "" && s.engineerDispatchTurnID == turnID && s.engineerDispatchMessageID == messageID &&
		s.latestTurnID == turnID && s.latestTurnStateKnown && s.latestTurnCompleted &&
		!s.busy && !s.closed && s.activeTurnID == "" && s.lastError == "" &&
		snapshot.ThreadID == s.threadID && snapshot.TranscriptRevision == s.transcriptRevision
}

func confirmedEngineerTurn(result json.RawMessage, turnID, messageID string) bool {
	var page threadTurnsPage
	if json.Unmarshal(result, &page) != nil || len(page.Data) != 1 {
		return false
	}
	turn := page.Data[0]
	if turn.ID != turnID || turn.ItemsView != "full" || turn.Error != nil || !isCompletedTurnStatus(turn.Status) {
		return false
	}
	users := 0
	confirmed, final := false, false
	for _, item := range turn.Items {
		switch decodeRawString(item["type"]) {
		case "userMessage":
			users++
			continue
		case "agentMessage":
			final = confirmed
			continue
		case "reasoning":
			continue
		}
		// Further work after a declaration requires a fresh confirmation.
		final = false
		if isManagedBrowserAttentionToolCall(item) {
			return false
		}
		server, tool := codexMCPToolCallInfo(item)
		if server != "lcr_runtime" || tool != model.EngineerCompletionTool {
			confirmed = false
			continue
		}
		var input model.EngineerCompletionConfirmation
		var result struct {
			Receipt model.EngineerCompletionConfirmation `json:"structuredContent"`
		}
		if decodeRawString(item["status"]) != "completed" || len(item["error"]) != 0 && string(item["error"]) != "null" ||
			json.Unmarshal(item["arguments"], &input) != nil || json.Unmarshal(item["result"], &result) != nil ||
			input != result.Receipt || input.MessageID != messageID || input.OwnerAttention != model.EngineerAttentionNone {
			return false
		}
		confirmed = true
	}
	return users == 1 && final
}
