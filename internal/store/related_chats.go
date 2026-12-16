package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"lcroom/internal/model"
)

// ListRelatedChats returns the conversations that exchanged work with ref,
// most recent contact first. Both directions are included, so a worker can
// find its caller. Handoffs are followed: contacts of a replaced conversation
// belong to its successor, and replaced peers resolve to their successor.
func (s *Store) ListRelatedChats(ctx context.Context, ref EngineerSessionRef) ([]model.RelatedChat, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store unavailable")
	}
	ref.ProjectPath = cleanSuccessionPath(ref.ProjectPath)
	ref.Provider = model.NormalizeSessionSource(ref.Provider)
	ref.SessionID = strings.TrimSpace(ref.SessionID)
	if ref.ProjectPath == "" || ref.SessionID == "" || ref.Provider == model.SessionSourceUnknown {
		return nil, nil
	}
	lineage, err := s.engineerSessionLineage(ctx, ref)
	if err != nil {
		return nil, err
	}
	self := make(map[EngineerSessionRef]bool, len(lineage))
	for _, member := range lineage {
		self[member] = true
	}
	byPeer := make(map[EngineerSessionRef]model.RelatedChat)
	for _, member := range lineage {
		contacts, err := s.relatedChatContacts(ctx, member)
		if err != nil {
			return nil, err
		}
		for _, chat := range contacts {
			peer, _, err := s.ResolveEngineerSessionSuccessor(ctx, EngineerSessionRef{ProjectPath: chat.ProjectPath, Provider: chat.Provider, SessionID: chat.SessionID})
			if err != nil {
				return nil, err
			}
			if self[peer] || peer.Provider == model.SessionSourceUnknown {
				continue
			}
			if chat.SessionID != peer.SessionID {
				chat.EarlierSessionIDs = []string{chat.SessionID}
			}
			chat.ProjectPath, chat.Provider, chat.SessionID = peer.ProjectPath, peer.Provider, peer.SessionID
			if known, ok := byPeer[peer]; ok {
				// Keep the latest exchange, and any label only an older one had.
				if known.LastContactAt.After(chat.LastContactAt) {
					known, chat = chat, known
				}
				chat.TodoText = firstNonEmptyString(chat.TodoText, known.TodoText)
				chat.AgentTaskTitle = firstNonEmptyString(chat.AgentTaskTitle, known.AgentTaskTitle)
				chat.AgentTaskID = firstNonEmptyString(chat.AgentTaskID, known.AgentTaskID)
				for _, id := range known.EarlierSessionIDs {
					if !slices.Contains(chat.EarlierSessionIDs, id) {
						chat.EarlierSessionIDs = append(chat.EarlierSessionIDs, id)
					}
				}
			}
			byPeer[peer] = chat
		}
	}
	chats := make([]model.RelatedChat, 0, len(byPeer))
	for _, chat := range byPeer {
		chats = append(chats, chat)
	}
	sort.Slice(chats, func(i, j int) bool {
		if !chats[i].LastContactAt.Equal(chats[j].LastContactAt) {
			return chats[i].LastContactAt.After(chats[j].LastContactAt)
		}
		if chats[i].ProjectPath != chats[j].ProjectPath {
			return chats[i].ProjectPath < chats[j].ProjectPath
		}
		return chats[i].SessionID < chats[j].SessionID
	})
	return chats, nil
}

// engineerSessionLineage returns ref and the conversations it replaced.
func (s *Store) engineerSessionLineage(ctx context.Context, ref EngineerSessionRef) ([]EngineerSessionRef, error) {
	lineage := []EngineerSessionRef{ref}
	seen := map[EngineerSessionRef]bool{ref: true}
	for i := 0; i < len(lineage) && len(lineage) < engineerSuccessionMaxHops; i++ {
		rows, err := s.db.QueryContext(ctx, engineerSuccessionSelect+`
			WHERE successor_project_path = ? AND successor_provider = ? AND successor_session_id = ?`,
			lineage[i].ProjectPath, string(lineage[i].Provider), lineage[i].SessionID)
		if err != nil {
			return nil, fmt.Errorf("list replaced engineer sessions: %w", err)
		}
		replaced, err := scanEngineerSuccessions(rows)
		if err != nil {
			return nil, err
		}
		for _, succession := range replaced {
			member := EngineerSessionRef{ProjectPath: succession.ProjectPath, Provider: succession.Provider, SessionID: succession.SessionID}
			if !seen[member] {
				seen[member] = true
				lineage = append(lineage, member)
			}
		}
	}
	return lineage, nil
}

// relatedChatContacts reads both sides of engineer dispatches and delegated
// agent tasks. Archived tasks are excluded because their workspaces are gone.
func (s *Store) relatedChatContacts(ctx context.Context, ref EngineerSessionRef) ([]model.RelatedChat, error) {
	path, provider, sessionID := ref.ProjectPath, string(ref.Provider), ref.SessionID
	rows, err := s.db.QueryContext(ctx, `
		WITH dispatches AS (
			SELECT worker_project_path, worker_provider, worker_session_id, caller_project_path, caller_provider,
				COALESCE(NULLIF(caller_session_id, ''), (
					SELECT provider_session_id FROM engineer_session_bindings b
					WHERE b.project_path = d.caller_project_path AND b.provider = d.caller_provider
						AND b.control_session_key = d.caller_session_key), '') AS caller_session_id,
				todo_text, updated_at
			FROM engineer_dispatches d
			WHERE (caller_project_path = ? AND caller_provider = ?) OR (worker_project_path = ? AND worker_provider = ?)
		), tasks AS (
			SELECT id, title, provider, session_id, workspace_path, origin_provider, origin_session_id,
				CASE WHEN origin_worktree_path != '' THEN origin_worktree_path ELSE origin_project_path END AS origin_path,
				last_touched_at
			FROM agent_tasks WHERE status != 'archived'
		), contacts AS (
			SELECT worker_project_path AS path, worker_provider AS provider, worker_session_id AS session_id,
				'worker' AS role, '' AS task_id, '' AS task_title, todo_text, updated_at AS contacted_at
			FROM dispatches WHERE caller_project_path = ? AND caller_provider = ? AND caller_session_id = ?
			UNION ALL
			SELECT caller_project_path, caller_provider, caller_session_id, 'caller', '', '', '', updated_at
			FROM dispatches WHERE worker_project_path = ? AND worker_provider = ? AND worker_session_id = ?
			UNION ALL
			SELECT workspace_path, provider, session_id, 'worker', id, title, '', last_touched_at
			FROM tasks WHERE origin_path = ? AND origin_provider = ? AND origin_session_id = ?
			UNION ALL
			SELECT origin_path, origin_provider, origin_session_id, 'caller', '', '', '', last_touched_at
			FROM tasks WHERE workspace_path = ? AND provider = ? AND session_id = ?
		)
		SELECT c.path, c.provider, c.session_id, c.role, c.task_id, c.task_title,
			COALESCE(NULLIF(c.todo_text, ''), (
				SELECT t.text FROM projects p JOIN project_todos t ON t.id = p.worktree_origin_todo_id
				WHERE p.path = c.path), ''),
			c.contacted_at
		FROM contacts c WHERE c.path != '' AND c.session_id != ''`,
		path, provider, path, provider,
		path, provider, sessionID,
		path, provider, sessionID,
		path, provider, sessionID,
		path, provider, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list related chats: %w", err)
	}
	defer rows.Close()
	var chats []model.RelatedChat
	for rows.Next() {
		var chat model.RelatedChat
		var source, role string
		var contactedAt int64
		if err := rows.Scan(&chat.ProjectPath, &source, &chat.SessionID, &role, &chat.AgentTaskID, &chat.AgentTaskTitle, &chat.TodoText, &contactedAt); err != nil {
			return nil, fmt.Errorf("scan related chat: %w", err)
		}
		chat.Provider = model.NormalizeSessionSource(model.SessionSource(source))
		chat.Role = model.RelatedChatRole(role)
		chat.LastContactAt = time.Unix(contactedAt, 0)
		chats = append(chats, chat)
	}
	return chats, rows.Err()
}
