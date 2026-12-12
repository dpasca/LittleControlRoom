package agentquery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"lcroom/internal/model"
)

// ChatSearchReader is implemented by readers that expose the persisted
// cross-session chat search index (the LCR store).
type ChatSearchReader interface {
	SearchChats(context.Context, model.ChatSearchRequest) (model.ChatSearchResponse, error)
}

type chatSearchArgs struct {
	Query           string `json:"query"`
	Days            *int   `json:"days"`
	Limit           int    `json:"limit"`
	PerSessionLimit int    `json:"per_session_limit"`
}

func (e *Executor) chatSearch(ctx context.Context, raw json.RawMessage) (map[string]any, error) {
	var args chatSearchArgs
	if err := decodeStrict(raw, &args); err != nil {
		return nil, err
	}
	query := strings.TrimSpace(args.Query)
	if query == "" {
		return nil, errors.New("query is required")
	}
	if len(query) > 512 {
		return nil, errors.New("query is too long")
	}
	days := model.DefaultChatSearchWindowDays
	if args.Days != nil {
		if *args.Days < 0 || *args.Days > 3650 {
			return nil, errors.New("days must be between 0 and 3650")
		}
		days = *args.Days
	}
	limit, err := boundedLimit(args.Limit, defaultPageLimit, maximumPageLimit)
	if err != nil {
		return nil, fmt.Errorf("limit: %w", err)
	}
	perSession, err := boundedLimit(args.PerSessionLimit, 3, 20)
	if err != nil {
		return nil, fmt.Errorf("per_session_limit: %w", err)
	}
	searcher, ok := e.reader.(ChatSearchReader)
	if !ok {
		return nil, errors.New("chat search is unavailable from this LCR reader")
	}
	req := model.ChatSearchRequest{
		Query:           query,
		Limit:           limit,
		PerSessionLimit: perSession,
	}
	if days > 0 {
		req.ActiveSince = e.nowFn().AddDate(0, 0, -days)
	}
	switch e.disclosure {
	case DisclosureHost:
	case DisclosureHidePrivate:
		req.HidePrivate = true
	default:
		req.HidePrivate = true
		req.PrivateExceptionPath = e.originProjectPath
	}
	response, err := searcher.SearchChats(ctx, req)
	if err != nil {
		return nil, err
	}
	hits := make([]map[string]any, 0, len(response.Hits))
	for _, hit := range response.Hits {
		record := map[string]any{
			"project_path":          hit.ProjectPath,
			"project_name":          hit.ProjectName,
			"provider":              hit.Source,
			"session_id":            model.ExternalSessionID(hit.Source, hit.SessionFormat, hit.SessionID, hit.RawSessionID),
			"lcr_session_id":        hit.SessionID,
			"session_last_activity": formatTime(hit.SessionLastActivity),
			"role":                  hit.Role,
			"at":                    formatTime(hit.At),
			"snippet":               hit.Snippet,
			"session_match_count":   hit.SessionMatchCount,
		}
		if hit.WorktreeRootPath != "" {
			record["worktree_root_path"] = hit.WorktreeRootPath
		}
		if hit.AgentTaskID != "" {
			record["agent_task_id"] = hit.AgentTaskID
			record["agent_task_title"] = hit.AgentTaskTitle
		}
		hits = append(hits, record)
	}
	return map[string]any{
		"search_query": query,
		"days":         days,
		"terms":        response.Terms,
		"hits":         hits,
		"truncated":    response.Truncated,
		"index": map[string]any{
			"known_sessions":   response.Index.KnownSessions,
			"indexed_sessions": response.Index.IndexedSessions,
			"pending_sessions": response.Index.PendingSessions,
			"indexed_messages": response.Index.IndexedMessages,
			"last_indexed_at":  formatTime(response.Index.LastIndexedAt),
		},
	}, nil
}
