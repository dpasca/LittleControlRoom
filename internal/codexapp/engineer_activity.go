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
