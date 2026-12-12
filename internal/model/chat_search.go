package model

import "time"

// DefaultChatSearchWindowDays is the default session-activity window for
// cross-session chat search. Zero days means every indexed session.
const DefaultChatSearchWindowDays = 14

// ChatSearchRequest searches the persisted user/assistant message index of
// every session LCR knows. Visibility rules are applied by the store so every
// surface (TUI, mobile HTTP, agent queries) shares the same filter.
type ChatSearchRequest struct {
	Query string
	// ActiveSince keeps sessions whose latest activity is at or after this
	// time. The zero value searches all indexed sessions.
	ActiveSince time.Time
	// Limit bounds returned hits; PerSessionLimit bounds hits from one session
	// so a long conversation cannot crowd out other sessions.
	Limit           int
	PerSessionLimit int
	// HidePrivate hides projects and agent tasks in private categories,
	// including worktrees whose repository root is private.
	HidePrivate bool
	// PrivateExceptionPath keeps this exact project visible even when
	// HidePrivate is set (an embedded agent's own originating project).
	PrivateExceptionPath string
	// ExcludeProject reports configured project-name exclusions for a hit's
	// project name and path. Nil excludes nothing.
	ExcludeProject func(name, path string) bool
}

type ChatSearchSnippetPart struct {
	Text  string `json:"text"`
	Match bool   `json:"match,omitempty"`
}

type ChatSearchHit struct {
	ProjectPath         string                  `json:"project_path"`
	ProjectName         string                  `json:"project_name"`
	ProjectKind         ProjectKind             `json:"project_kind,omitempty"`
	WorktreeRootPath    string                  `json:"worktree_root_path,omitempty"`
	AgentTaskID         string                  `json:"agent_task_id,omitempty"`
	AgentTaskTitle      string                  `json:"agent_task_title,omitempty"`
	Source              SessionSource           `json:"provider"`
	SessionID           string                  `json:"session_id"`
	RawSessionID        string                  `json:"raw_session_id"`
	SessionFormat       string                  `json:"session_format"`
	SessionLastActivity time.Time               `json:"session_last_activity"`
	MessageID           int64                   `json:"message_id"`
	Ordinal             int                     `json:"message_ordinal"`
	Role                string                  `json:"role"`
	At                  time.Time               `json:"at"`
	Snippet             string                  `json:"snippet"`
	SnippetParts        []ChatSearchSnippetPart `json:"snippet_parts"`
	// MatchTerm is the first query term found in the snippet; LaterMatches is
	// the number of newer matching messages in the same session. The TUI uses
	// both to scroll an opened transcript to this message.
	MatchTerm         string `json:"match_term,omitempty"`
	LaterMatches      int    `json:"later_matches_in_session"`
	SessionMatchCount int    `json:"session_match_count"`
}

type ChatSearchIndexStatus struct {
	KnownSessions   int       `json:"known_sessions"`
	IndexedSessions int       `json:"indexed_sessions"`
	PendingSessions int       `json:"pending_sessions"`
	IndexedMessages int       `json:"indexed_messages"`
	LastIndexedAt   time.Time `json:"last_indexed_at,omitempty"`
}

type ChatSearchResponse struct {
	Query     string                `json:"query"`
	Terms     []string              `json:"terms"`
	Hits      []ChatSearchHit       `json:"hits"`
	Truncated bool                  `json:"truncated"`
	Index     ChatSearchIndexStatus `json:"index"`
}

// ChatSearchIndexReport describes one incremental indexing pass.
type ChatSearchIndexReport struct {
	Candidates      int
	Indexed         int
	Reset           int
	Skipped         int
	Failed          int
	Pending         int
	MessagesAdded   int
	BytesRead       int64
	Removed         int
	Duration        time.Duration
	BudgetExhausted bool
}
