package server

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"lcroom/internal/model"
	"lcroom/internal/service"
)

const chatSearchRequestTimeout = 10 * time.Second

type chatSearchResult struct {
	ProjectPath         string                        `json:"project_path"`
	ProjectName         string                        `json:"project_name"`
	ProjectKind         model.ProjectKind             `json:"project_kind,omitempty"`
	WorktreeRootPath    string                        `json:"worktree_root_path,omitempty"`
	AgentTaskID         string                        `json:"agent_task_id,omitempty"`
	AgentTaskTitle      string                        `json:"agent_task_title,omitempty"`
	Provider            model.SessionSource           `json:"provider"`
	SessionID           string                        `json:"session_id"`
	LCRSessionID        string                        `json:"lcr_session_id"`
	SessionLastActivity time.Time                     `json:"session_last_activity"`
	Role                string                        `json:"role"`
	At                  time.Time                     `json:"at"`
	Snippet             string                        `json:"snippet"`
	SnippetParts        []model.ChatSearchSnippetPart `json:"snippet_parts"`
	SessionMatchCount   int                           `json:"session_match_count"`
}

type chatSearchPayload struct {
	Query         string                      `json:"query"`
	Days          int                         `json:"days"`
	Terms         []string                    `json:"terms"`
	Results       []chatSearchResult          `json:"results"`
	Truncated     bool                        `json:"truncated"`
	Index         model.ChatSearchIndexStatus `json:"index"`
	PrivacyFilter string                      `json:"privacy_filter"`
}

// handleChatSearch serves GET /api/mobile/search?q=words&days=14&limit=30.
// days=0 (or all) searches every indexed session. It is read-only and uses
// the same mobile authentication and privacy filtering as the dashboard.
func (s *Server) handleChatSearch(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	values := r.URL.Query()
	query := strings.TrimSpace(values.Get("q"))
	if query == "" {
		http.Error(w, "missing q query param", http.StatusBadRequest)
		return
	}
	if len(query) > 512 {
		http.Error(w, "q is too long", http.StatusBadRequest)
		return
	}
	days := model.DefaultChatSearchWindowDays
	if raw := strings.ToLower(strings.TrimSpace(values.Get("days"))); raw != "" {
		if raw == "all" {
			days = 0
		} else if n, err := strconv.Atoi(raw); err == nil && n >= 0 && n <= 3650 {
			days = n
		} else {
			http.Error(w, "days must be 0-3650 or all", http.StatusBadRequest)
			return
		}
	}
	limit, ok := chatSearchIntParam(w, values.Get("limit"), "limit", 30, 100)
	if !ok {
		return
	}
	perSession, ok := chatSearchIntParam(w, values.Get("per_session"), "per_session", 3, 20)
	if !ok {
		return
	}

	cfg := s.svc.Config()
	ctx, cancel := context.WithTimeout(r.Context(), chatSearchRequestTimeout)
	defer cancel()
	response, err := s.svc.SearchChats(ctx, model.ChatSearchRequest{
		Query:           query,
		ActiveSince:     service.ChatSearchActiveSince(time.Now(), days),
		Limit:           limit,
		PerSessionLimit: perSession,
		HidePrivate:     cfg.PrivacyMode,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	payload := chatSearchPayload{
		Query:         response.Query,
		Days:          days,
		Terms:         response.Terms,
		Results:       make([]chatSearchResult, 0, len(response.Hits)),
		Truncated:     response.Truncated,
		Index:         response.Index,
		PrivacyFilter: "private_categories_included",
	}
	if cfg.PrivacyMode {
		payload.PrivacyFilter = "private_categories_hidden"
	}
	for _, hit := range response.Hits {
		payload.Results = append(payload.Results, chatSearchResult{
			ProjectPath:         hit.ProjectPath,
			ProjectName:         hit.ProjectName,
			ProjectKind:         hit.ProjectKind,
			WorktreeRootPath:    hit.WorktreeRootPath,
			AgentTaskID:         hit.AgentTaskID,
			AgentTaskTitle:      hit.AgentTaskTitle,
			Provider:            hit.Source,
			SessionID:           model.ExternalSessionID(hit.Source, hit.SessionFormat, hit.SessionID, hit.RawSessionID),
			LCRSessionID:        hit.SessionID,
			SessionLastActivity: hit.SessionLastActivity,
			Role:                hit.Role,
			At:                  hit.At,
			Snippet:             hit.Snippet,
			SnippetParts:        hit.SnippetParts,
			SessionMatchCount:   hit.SessionMatchCount,
		})
	}
	writeJSON(w, payload)
}

func chatSearchIntParam(w http.ResponseWriter, raw, name string, fallback, maximum int) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, true
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > maximum {
		http.Error(w, name+" must be 1-"+strconv.Itoa(maximum), http.StatusBadRequest)
		return 0, false
	}
	return n, true
}
