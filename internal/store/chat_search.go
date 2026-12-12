package store

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"lcroom/internal/model"
	"lcroom/internal/opencodesqlite"
)

// Cross-session chat search keeps one row per user/assistant message in
// chat_search_messages and an external-content FTS5 index over its text.
// JSONL transcripts are append-only, so each session remembers the byte offset
// of the last complete line it indexed and later passes only read the tail.
// OpenCode sessions live in a shared SQLite database and are re-read whole when
// their persisted session evidence changes.

const (
	chatSearchDefaultLimit      = 30
	chatSearchMaxLimit          = 100
	chatSearchDefaultPerSession = 3
	chatSearchMaxPerSession     = 20
	chatSearchMaxTerms          = 8
	chatSearchMaxMessageBytes   = 64 << 10
	chatSearchMaxLineBytes      = 64 << 20
	chatSearchReadBufferBytes   = 256 << 10
	chatSearchFlushMessages     = 400
	chatSearchFlushTextBytes    = 4 << 20
	chatSearchMaxScanRows       = 50000
	chatSearchSnippetBefore     = 70
	chatSearchSnippetAfter      = 170
	chatSearchRecentHashes      = 4
)

var chatSearchFormats = []string{"modern", "legacy", "claude_code", "lcagent_jsonl", "opencode_db"}

func chatSearchSchemaStatements() []string {
	return []string{
		`CREATE TABLE IF NOT EXISTS chat_search_sessions (
			session_id TEXT PRIMARY KEY,
			session_file TEXT NOT NULL,
			session_format TEXT NOT NULL,
			change_key TEXT NOT NULL DEFAULT '',
			indexed_offset INTEGER NOT NULL DEFAULT 0,
			next_ordinal INTEGER NOT NULL DEFAULT 0,
			recent_hashes TEXT NOT NULL DEFAULT '',
			last_message_at INTEGER NOT NULL DEFAULT 0,
			message_count INTEGER NOT NULL DEFAULT 0,
			ps_last_event_at INTEGER NOT NULL DEFAULT 0,
			complete INTEGER NOT NULL DEFAULT 0,
			indexed_at INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT ''
		);`,
		`CREATE TABLE IF NOT EXISTS chat_search_messages (
			id INTEGER PRIMARY KEY,
			session_id TEXT NOT NULL,
			ordinal INTEGER NOT NULL,
			role TEXT NOT NULL,
			at INTEGER NOT NULL,
			text TEXT NOT NULL
		);`,
		`CREATE INDEX IF NOT EXISTS idx_chat_search_messages_session ON chat_search_messages(session_id, ordinal);`,
		`CREATE VIRTUAL TABLE IF NOT EXISTS chat_search_fts USING fts5(
			text,
			content = 'chat_search_messages',
			content_rowid = 'id',
			tokenize = 'unicode61 remove_diacritics 2'
		);`,
		`CREATE TRIGGER IF NOT EXISTS chat_search_messages_ai AFTER INSERT ON chat_search_messages BEGIN
			INSERT INTO chat_search_fts(rowid, text) VALUES (new.id, new.text);
		END;`,
		`CREATE TRIGGER IF NOT EXISTS chat_search_messages_ad AFTER DELETE ON chat_search_messages BEGIN
			INSERT INTO chat_search_fts(chat_search_fts, rowid, text) VALUES ('delete', old.id, old.text);
		END;`,
	}
}

// ChatSearchRefreshOptions bounds one incremental indexing pass.
type ChatSearchRefreshOptions struct {
	// ActiveSince limits the pass to sessions active at or after this time.
	// The zero value covers every known session, newest first.
	ActiveSince time.Time
	// Budget stops the pass after roughly this long; unfinished sessions keep
	// their progress and resume on the next pass. Zero means no budget.
	Budget time.Duration
}

type chatSearchCandidate struct {
	SessionID      string
	SessionFile    string
	Format         string
	LastEventAt    int64
	StartedAt      int64
	SnapshotHash   string
	Indexed        bool
	IndexedFile    string
	IndexedFormat  string
	ChangeKey      string
	Offset         int64
	NextOrdinal    int
	RecentHashes   []uint64
	LastMessageAt  int64
	MessageCount   int
	Complete       bool
	PSLastEventAt  int64
	pendingChanges bool
}

type chatSearchPendingMessage struct {
	Ordinal int
	Role    string
	At      int64
	Text    string
}

func (s *Store) RefreshChatSearchIndex(ctx context.Context, opts ChatSearchRefreshOptions) (report model.ChatSearchIndexReport, err error) {
	started := time.Now()
	var deadline time.Time
	if opts.Budget > 0 {
		deadline = started.Add(opts.Budget)
	}
	defer func() { report.Duration = time.Since(started) }()

	if opts.ActiveSince.IsZero() {
		removed, err := s.removeOrphanChatSearchSessions(ctx)
		if err != nil {
			return report, err
		}
		report.Removed = removed
	}

	candidates, err := s.chatSearchCandidates(ctx, opts.ActiveSince)
	if err != nil {
		return report, err
	}
	report.Candidates = len(candidates)
	openCode := map[string]*sql.DB{}
	defer func() {
		for _, db := range openCode {
			_ = db.Close()
		}
	}()

	for i := range candidates {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		c := &candidates[i]
		if !deadline.IsZero() && time.Now().After(deadline) {
			report.BudgetExhausted = true
			report.Pending += s.countChatSearchPending(candidates[i:])
			break
		}
		changeKey, missing := chatSearchChangeKey(c)
		if missing {
			if !c.Indexed || c.ChangeKey != "missing" || c.PSLastEventAt < c.LastEventAt || c.IndexedFile != c.SessionFile {
				if err := s.resetChatSearchSession(ctx, c, "missing"); err != nil {
					return report, err
				}
				if c.Indexed {
					report.Reset++
				}
			}
			report.Skipped++
			continue
		}
		if c.Indexed && c.Complete && c.ChangeKey == changeKey && c.IndexedFile == c.SessionFile && c.IndexedFormat == c.Format {
			if c.PSLastEventAt < c.LastEventAt {
				if _, err := s.db.ExecContext(ctx, `UPDATE chat_search_sessions SET ps_last_event_at = ? WHERE session_id = ?`, c.LastEventAt, c.SessionID); err != nil {
					return report, err
				}
			}
			report.Skipped++
			continue
		}
		var (
			done bool
			err  error
		)
		if c.Format == "opencode_db" {
			done, err = s.indexChatSearchOpenCode(ctx, c, changeKey, openCode, &report)
		} else {
			done, err = s.indexChatSearchJSONL(ctx, c, changeKey, deadline, &report)
		}
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return report, ctxErr
			}
			report.Failed++
			_, _ = s.db.ExecContext(ctx, `
				INSERT INTO chat_search_sessions(session_id, session_file, session_format, change_key, complete, ps_last_event_at, indexed_at, last_error)
				VALUES (?, ?, ?, ?, 1, ?, ?, ?)
				ON CONFLICT(session_id) DO UPDATE SET change_key = excluded.change_key, complete = 1,
					ps_last_event_at = excluded.ps_last_event_at, indexed_at = excluded.indexed_at, last_error = excluded.last_error
			`, c.SessionID, c.SessionFile, c.Format, changeKey, c.LastEventAt, time.Now().Unix(), clipChatSearchBytes(err.Error(), 400))
			continue
		}
		report.Indexed++
		if !done {
			report.BudgetExhausted = true
			report.Pending += 1 + s.countChatSearchPending(candidates[i+1:])
			break
		}
	}
	return report, nil
}

func (s *Store) countChatSearchPending(candidates []chatSearchCandidate) int {
	pending := 0
	for _, c := range candidates {
		if !c.Indexed || !c.Complete || c.PSLastEventAt < c.LastEventAt || c.IndexedFile != c.SessionFile {
			pending++
		}
	}
	return pending
}

func (s *Store) chatSearchCandidates(ctx context.Context, since time.Time) ([]chatSearchCandidate, error) {
	query := `
		SELECT
			ps.session_id, ps.session_file, ps.format, ps.last_event_at, COALESCE(ps.started_at, 0), COALESCE(ps.snapshot_hash, ''),
			cs.session_id IS NOT NULL,
			COALESCE(cs.session_file, ''), COALESCE(cs.session_format, ''), COALESCE(cs.change_key, ''),
			COALESCE(cs.indexed_offset, 0), COALESCE(cs.next_ordinal, 0), COALESCE(cs.recent_hashes, ''),
			COALESCE(cs.last_message_at, 0), COALESCE(cs.message_count, 0), COALESCE(cs.complete, 0), COALESCE(cs.ps_last_event_at, 0)
		FROM project_sessions ps
		JOIN projects p ON p.path = ps.project_path
		LEFT JOIN chat_search_sessions cs ON cs.session_id = ps.session_id
		WHERE ps.session_file != ''
			AND ps.format IN (` + chatSearchFormatList() + `)
			AND ` + projectSummaryVisibilityConditions(true) + `
			AND ps.last_event_at >= ?
		ORDER BY ps.last_event_at DESC
	`
	rows, err := s.db.QueryContext(ctx, query, unixOrZero(since))
	if err != nil {
		return nil, fmt.Errorf("list chat search candidates: %w", err)
	}
	defer rows.Close()
	out := []chatSearchCandidate{}
	for rows.Next() {
		var (
			c                 chatSearchCandidate
			indexed, complete int
			hashes            string
		)
		if err := rows.Scan(&c.SessionID, &c.SessionFile, &c.Format, &c.LastEventAt, &c.StartedAt, &c.SnapshotHash,
			&indexed, &c.IndexedFile, &c.IndexedFormat, &c.ChangeKey, &c.Offset, &c.NextOrdinal, &hashes,
			&c.LastMessageAt, &c.MessageCount, &complete, &c.PSLastEventAt); err != nil {
			return nil, err
		}
		c.Indexed = indexed != 0
		c.Complete = complete != 0
		c.RecentHashes = decodeChatSearchHashes(hashes)
		out = append(out, c)
	}
	return out, rows.Err()
}

func chatSearchFormatList() string {
	quoted := make([]string, 0, len(chatSearchFormats))
	for _, format := range chatSearchFormats {
		quoted = append(quoted, "'"+format+"'")
	}
	return strings.Join(quoted, ", ")
}

func chatSearchChangeKey(c *chatSearchCandidate) (string, bool) {
	if c.Format == "opencode_db" {
		dbPath, _, err := parseContextOpenCodeSessionRef(c.SessionFile)
		if err != nil {
			return "", true
		}
		if _, err := os.Stat(dbPath); err != nil {
			return "", true
		}
		return "oc:" + strconv.FormatInt(c.LastEventAt, 10) + ":" + c.SnapshotHash, false
	}
	info, err := os.Stat(c.SessionFile)
	if err != nil || !info.Mode().IsRegular() {
		return "", true
	}
	return strconv.FormatInt(info.Size(), 10) + ":" + strconv.FormatInt(info.ModTime().UnixNano(), 10), false
}

func (s *Store) removeOrphanChatSearchSessions(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT cs.session_id FROM chat_search_sessions cs
		WHERE NOT EXISTS (
			SELECT 1 FROM project_sessions ps
			JOIN projects p ON p.path = ps.project_path
			WHERE ps.session_id = cs.session_id AND `+projectSummaryVisibilityConditions(true)+`
		)
	`)
	if err != nil {
		return 0, fmt.Errorf("list orphan chat search sessions: %w", err)
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	for _, id := range ids {
		if err := s.deleteChatSearchSession(ctx, id); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

func (s *Store) deleteChatSearchSession(ctx context.Context, sessionID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM chat_search_messages WHERE session_id = ?`, sessionID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM chat_search_sessions WHERE session_id = ?`, sessionID); err != nil {
		return err
	}
	return tx.Commit()
}

// resetChatSearchSession drops a session's indexed messages and records the
// given change key; "missing" marks a transcript that no longer exists.
func (s *Store) resetChatSearchSession(ctx context.Context, c *chatSearchCandidate, changeKey string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM chat_search_messages WHERE session_id = ?`, c.SessionID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO chat_search_sessions(session_id, session_file, session_format, change_key, complete, ps_last_event_at, indexed_at)
		VALUES (?, ?, ?, ?, 1, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET session_file = excluded.session_file, session_format = excluded.session_format,
			change_key = excluded.change_key, indexed_offset = 0, next_ordinal = 0, recent_hashes = '', last_message_at = 0,
			message_count = 0, complete = 1, ps_last_event_at = excluded.ps_last_event_at, indexed_at = excluded.indexed_at, last_error = ''
	`, c.SessionID, c.SessionFile, c.Format, changeKey, c.LastEventAt, time.Now().Unix()); err != nil {
		return err
	}
	return tx.Commit()
}

type chatSearchWriter struct {
	s         *Store
	c         *chatSearchCandidate
	pending   []chatSearchPendingMessage
	textBytes int
	reset     bool
	report    *model.ChatSearchIndexReport
}

func (w *chatSearchWriter) add(role, text string, at int64) {
	text = clipChatSearchBytes(contextNormalizeTranscriptText(text), chatSearchMaxMessageBytes)
	if text == "" {
		return
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(role))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strings.Join(strings.Fields(text), " ")))
	sum := h.Sum64()
	for _, recent := range w.c.RecentHashes {
		if recent == sum {
			return
		}
	}
	w.c.RecentHashes = append(w.c.RecentHashes, sum)
	if len(w.c.RecentHashes) > chatSearchRecentHashes {
		w.c.RecentHashes = w.c.RecentHashes[len(w.c.RecentHashes)-chatSearchRecentHashes:]
	}
	if at <= 0 {
		at = w.c.LastMessageAt
	}
	if at <= 0 {
		at = w.c.StartedAt
	}
	if at <= 0 {
		at = w.c.LastEventAt
	}
	if at > w.c.LastMessageAt {
		w.c.LastMessageAt = at
	}
	w.pending = append(w.pending, chatSearchPendingMessage{Ordinal: w.c.NextOrdinal, Role: role, At: at, Text: text})
	w.c.NextOrdinal++
	w.textBytes += len(text)
}

func (w *chatSearchWriter) full() bool {
	return len(w.pending) >= chatSearchFlushMessages || w.textBytes >= chatSearchFlushTextBytes
}

// flush commits pending messages together with the session cursor, so a
// crash or budget stop never leaves messages without their offset or the
// reverse.
func (w *chatSearchWriter) flush(ctx context.Context, offset int64, changeKey string, complete bool) error {
	tx, err := w.s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if w.reset {
		if _, err := tx.ExecContext(ctx, `DELETE FROM chat_search_messages WHERE session_id = ?`, w.c.SessionID); err != nil {
			return fmt.Errorf("reset chat search session: %w", err)
		}
	}
	if len(w.pending) > 0 {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO chat_search_messages(session_id, ordinal, role, at, text) VALUES (?, ?, ?, ?, ?)`)
		if err != nil {
			return err
		}
		for _, msg := range w.pending {
			if _, err := stmt.ExecContext(ctx, w.c.SessionID, msg.Ordinal, msg.Role, msg.At, msg.Text); err != nil {
				stmt.Close()
				return fmt.Errorf("insert chat search message: %w", err)
			}
		}
		stmt.Close()
	}
	key := ""
	if complete {
		key = changeKey
	}
	w.c.MessageCount += len(w.pending)
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO chat_search_sessions(session_id, session_file, session_format, change_key, indexed_offset, next_ordinal, recent_hashes,
			last_message_at, message_count, ps_last_event_at, complete, indexed_at, last_error)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '')
		ON CONFLICT(session_id) DO UPDATE SET session_file = excluded.session_file, session_format = excluded.session_format,
			change_key = excluded.change_key, indexed_offset = excluded.indexed_offset, next_ordinal = excluded.next_ordinal,
			recent_hashes = excluded.recent_hashes, last_message_at = excluded.last_message_at, message_count = excluded.message_count,
			ps_last_event_at = excluded.ps_last_event_at, complete = excluded.complete, indexed_at = excluded.indexed_at, last_error = ''
	`, w.c.SessionID, w.c.SessionFile, w.c.Format, key, offset, w.c.NextOrdinal, encodeChatSearchHashes(w.c.RecentHashes),
		w.c.LastMessageAt, w.c.MessageCount, chatSearchProgressEventAt(w.c, complete), boolToInt(complete), time.Now().Unix()); err != nil {
		return fmt.Errorf("update chat search session: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if w.report != nil {
		w.report.MessagesAdded += len(w.pending)
	}
	w.c.Indexed = true
	w.c.IndexedFile = w.c.SessionFile
	w.c.IndexedFormat = w.c.Format
	w.c.ChangeKey = key
	w.c.Offset = offset
	w.reset = false
	w.pending = w.pending[:0]
	w.textBytes = 0
	return nil
}

func chatSearchProgressEventAt(c *chatSearchCandidate, complete bool) int64 {
	if complete {
		return c.LastEventAt
	}
	return c.PSLastEventAt
}

func (s *Store) indexChatSearchJSONL(ctx context.Context, c *chatSearchCandidate, changeKey string, deadline time.Time, report *model.ChatSearchIndexReport) (bool, error) {
	extract := chatSearchJSONLExtractor(c.Format)
	if extract == nil {
		return true, nil
	}
	file, err := os.Open(c.SessionFile)
	if err != nil {
		return false, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return false, err
	}

	w := &chatSearchWriter{s: s, c: c, report: report}
	if !c.Indexed || c.IndexedFile != c.SessionFile || c.IndexedFormat != c.Format || info.Size() < c.Offset {
		if c.Indexed {
			report.Reset++
		}
		w.reset = true
		c.Offset = 0
		c.NextOrdinal = 0
		c.RecentHashes = nil
		c.LastMessageAt = 0
		c.MessageCount = 0
		c.Complete = false
	}
	if c.Offset > 0 {
		if _, err := file.Seek(c.Offset, io.SeekStart); err != nil {
			return false, err
		}
	}

	reader := bufio.NewReaderSize(file, chatSearchReadBufferBytes)
	pos := c.Offset
	var (
		line      []byte
		lineBytes int64
		oversized bool
	)
	for {
		chunk, readErr := reader.ReadSlice('\n')
		if len(chunk) > 0 {
			lineBytes += int64(len(chunk))
			if !oversized {
				if len(line)+len(chunk) > chatSearchMaxLineBytes {
					oversized = true
					line = line[:0]
				} else {
					line = append(line, chunk...)
				}
			}
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(readErr, io.EOF) {
			// A trailing line without a newline may still be being written;
			// leave it for the next pass.
			break
		}
		if readErr != nil {
			return false, readErr
		}
		pos += lineBytes
		report.BytesRead += lineBytes
		if !oversized {
			if role, text, at, ok := extract(bytes.TrimRight(line, "\r\n")); ok {
				w.add(role, text, at)
			}
		}
		line = line[:0]
		lineBytes = 0
		oversized = false
		if cap(line) > 4<<20 {
			line = nil
		}
		if w.full() {
			if err := w.flush(ctx, pos, changeKey, false); err != nil {
				return false, err
			}
			if err := ctx.Err(); err != nil {
				return false, err
			}
			if !deadline.IsZero() && time.Now().After(deadline) {
				return false, nil
			}
		}
	}
	if err := w.flush(ctx, pos, changeKey, true); err != nil {
		return false, err
	}
	c.Complete = true
	return true, nil
}

type chatSearchLineExtractor func(line []byte) (role, text string, at int64, ok bool)

func chatSearchJSONLExtractor(format string) chatSearchLineExtractor {
	var (
		prefilter func([]byte) bool
		extract   func(string) (contextTranscriptItem, bool)
	)
	switch format {
	case "modern", "legacy":
		prefilter = chatSearchCodexLineMayHaveMessage
		extract = extractContextCodexTranscriptItem
	case "claude_code":
		prefilter = chatSearchClaudeLineMayHaveMessage
		extract = extractContextClaudeTranscriptItem
	case "lcagent_jsonl":
		prefilter = chatSearchLCAgentLineMayHaveMessage
		extract = extractContextLCAgentTranscriptItem
	default:
		return nil
	}
	return func(line []byte) (string, string, int64, bool) {
		if len(line) == 0 || !prefilter(line) {
			return "", "", 0, false
		}
		item, ok := extract(string(line))
		if !ok {
			return "", "", 0, false
		}
		return item.Role, item.Text, chatSearchLineTimestamp(line), true
	}
}

// The prefilters only skip lines that cannot carry a user or assistant
// message, so transcripts full of tool output do not each pay a JSON decode.
func chatSearchCodexLineMayHaveMessage(line []byte) bool {
	head := line[:min(len(line), 512)]
	return bytes.Contains(head, []byte(`"user_message"`)) ||
		bytes.Contains(head, []byte(`"agent_message"`)) ||
		bytes.Contains(head, []byte(`"task_complete"`)) ||
		bytes.Contains(head, []byte(`"type":"message"`)) ||
		bytes.Contains(head, []byte(`"type": "message"`)) ||
		(bytes.Contains(head, []byte(`"role"`)) && !bytes.Contains(head, []byte(`"payload"`)))
}

func chatSearchClaudeLineMayHaveMessage(line []byte) bool {
	return bytes.Contains(line, []byte(`"type":"user"`)) || bytes.Contains(line, []byte(`"type":"assistant"`))
}

func chatSearchLCAgentLineMayHaveMessage(line []byte) bool {
	return bytes.Contains(line, []byte(`"type":"user_message"`)) || bytes.Contains(line, []byte(`"type":"assistant_message"`))
}

func chatSearchLineTimestamp(line []byte) int64 {
	marker := []byte(`"timestamp":"`)
	index := bytes.Index(line, marker)
	if index < 0 {
		return 0
	}
	rest := line[index+len(marker):]
	end := bytes.IndexByte(rest, '"')
	if end <= 0 || end > 64 {
		return 0
	}
	at, err := time.Parse(time.RFC3339Nano, string(rest[:end]))
	if err != nil {
		return 0
	}
	return at.Unix()
}

func (s *Store) indexChatSearchOpenCode(ctx context.Context, c *chatSearchCandidate, changeKey string, dbs map[string]*sql.DB, report *model.ChatSearchIndexReport) (bool, error) {
	dbPath, sessionID, err := parseContextOpenCodeSessionRef(c.SessionFile)
	if err != nil {
		return false, err
	}
	db := dbs[dbPath]
	if db == nil {
		db, err = opencodesqlite.Open(dbPath)
		if err != nil {
			return false, err
		}
		dbs[dbPath] = db
	}
	rows, err := db.QueryContext(ctx, `
		SELECT m.id, m.time_created, m.data, p.data
		FROM message m
		LEFT JOIN part p ON p.message_id = m.id
		WHERE m.session_id = ?
		ORDER BY m.time_created ASC, m.id ASC, p.time_created ASC
	`, sessionID)
	if err != nil {
		return false, err
	}
	type entry struct {
		role  string
		at    int64
		parts []string
	}
	order := []string{}
	entries := map[string]*entry{}
	for rows.Next() {
		var (
			id, messageData string
			createdAt       int64
			partData        sql.NullString
		)
		if err := rows.Scan(&id, &createdAt, &messageData, &partData); err != nil {
			rows.Close()
			return false, err
		}
		e := entries[id]
		if e == nil {
			e = &entry{role: strings.ToLower(strings.TrimSpace(parseContextOpenCodeRole(messageData))), at: createdAt / 1000}
			entries[id] = e
			order = append(order, id)
		}
		if partData.Valid {
			if text := parseContextOpenCodeTextPart(partData.String); text != "" {
				e.parts = append(e.parts, text)
			}
		}
	}
	if err := rows.Close(); err != nil {
		return false, err
	}

	if c.Indexed {
		report.Reset++
	}
	c.NextOrdinal = 0
	c.RecentHashes = nil
	c.LastMessageAt = 0
	c.MessageCount = 0
	w := &chatSearchWriter{s: s, c: c, report: report, reset: true}
	for _, id := range order {
		e := entries[id]
		if !contextAllowedTranscriptRole(e.role) {
			continue
		}
		w.add(e.role, strings.Join(e.parts, "\n\n"), e.at)
	}
	if err := w.flush(ctx, 0, changeKey, true); err != nil {
		return false, err
	}
	c.Complete = true
	return true, nil
}

// ChatSearchIndexStatus reports index coverage for sessions active at or
// after since (zero means all known sessions).
func (s *Store) ChatSearchIndexStatus(ctx context.Context, since time.Time) (model.ChatSearchIndexStatus, error) {
	var (
		status     model.ChatSearchIndexStatus
		indexed    sql.NullInt64
		messages   sql.NullInt64
		lastUpdate sql.NullInt64
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT
			COUNT(*),
			SUM(CASE WHEN cs.complete = 1 AND cs.ps_last_event_at >= ps.last_event_at AND cs.session_file = ps.session_file THEN 1 ELSE 0 END),
			SUM(COALESCE(cs.message_count, 0)),
			MAX(cs.indexed_at)
		FROM project_sessions ps
		JOIN projects p ON p.path = ps.project_path
		LEFT JOIN chat_search_sessions cs ON cs.session_id = ps.session_id
		WHERE ps.session_file != ''
			AND ps.format IN (`+chatSearchFormatList()+`)
			AND `+projectSummaryVisibilityConditions(true)+`
			AND ps.last_event_at >= ?
	`, unixOrZero(since)).Scan(&status.KnownSessions, &indexed, &messages, &lastUpdate)
	if err != nil {
		return status, fmt.Errorf("chat search index status: %w", err)
	}
	status.IndexedSessions = int(indexed.Int64)
	status.IndexedMessages = int(messages.Int64)
	status.PendingSessions = max(0, status.KnownSessions-status.IndexedSessions)
	if lastUpdate.Valid && lastUpdate.Int64 > 0 {
		status.LastIndexedAt = time.Unix(lastUpdate.Int64, 0)
	}
	return status, nil
}

type chatSearchSessionMeta struct {
	SessionID        string
	RawSessionID     string
	Source           model.SessionSource
	Format           string
	ProjectPath      string
	ProjectName      string
	ProjectKind      model.ProjectKind
	WorktreeRootPath string
	TaskID           string
	TaskTitle        string
	LastActivity     int64
}

type chatSearchRow struct {
	ID        int64
	SessionID string
	Ordinal   int
	Role      string
	At        int64
}

// SearchChats finds user and assistant messages across indexed sessions,
// newest message first, after applying the request's visibility rules.
func (s *Store) SearchChats(ctx context.Context, req model.ChatSearchRequest) (model.ChatSearchResponse, error) {
	query := parseChatSearchQuery(req.Query)
	response := model.ChatSearchResponse{Query: strings.TrimSpace(req.Query), Terms: query.highlight, Hits: []model.ChatSearchHit{}}
	status, err := s.ChatSearchIndexStatus(ctx, req.ActiveSince)
	if err != nil {
		return response, err
	}
	response.Index = status
	if query.empty() {
		return response, nil
	}
	limit := req.Limit
	if limit <= 0 {
		limit = chatSearchDefaultLimit
	}
	limit = min(limit, chatSearchMaxLimit)
	perSession := req.PerSessionLimit
	if perSession <= 0 {
		perSession = chatSearchDefaultPerSession
	}
	perSession = min(perSession, chatSearchMaxPerSession)

	sessions, err := s.chatSearchSessionMeta(ctx, req.ActiveSince)
	if err != nil {
		return response, err
	}
	var private map[string]bool
	if req.HidePrivate {
		if private, err = s.chatSearchPrivatePaths(ctx); err != nil {
			return response, err
		}
	}
	exception := cleanChatSearchPath(req.PrivateExceptionPath)
	visible := map[string]bool{}
	projectVisible := func(meta chatSearchSessionMeta) bool {
		if v, ok := visible[meta.ProjectPath]; ok {
			return v
		}
		v := true
		if req.HidePrivate && private[meta.ProjectPath] && meta.ProjectPath != exception {
			v = false
		}
		if v && req.ExcludeProject != nil && req.ExcludeProject(meta.ProjectName, meta.ProjectPath) {
			v = false
		}
		visible[meta.ProjectPath] = v
		return v
	}

	sqlText, args := query.sql(req.ActiveSince)
	rows, err := s.db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return response, fmt.Errorf("search chats: %w", err)
	}
	counts := map[string]int{}
	selected := map[string]int{}
	type pick struct {
		row  chatSearchRow
		meta chatSearchSessionMeta
		hit  int
	}
	picks := []pick{}
	scanned := 0
	for rows.Next() {
		var row chatSearchRow
		if err := rows.Scan(&row.ID, &row.SessionID, &row.Ordinal, &row.Role, &row.At); err != nil {
			rows.Close()
			return response, err
		}
		scanned++
		meta, ok := sessions[row.SessionID]
		if !ok || !projectVisible(meta) {
			continue
		}
		later := counts[row.SessionID]
		counts[row.SessionID]++
		if selected[row.SessionID] >= perSession {
			continue
		}
		if len(picks) >= limit {
			response.Truncated = true
			continue
		}
		selected[row.SessionID]++
		picks = append(picks, pick{row: row, meta: meta, hit: later})
	}
	if err := rows.Close(); err != nil {
		return response, err
	}
	if scanned >= chatSearchMaxScanRows {
		response.Truncated = true
	}

	ids := make([]int64, 0, len(picks))
	for _, p := range picks {
		ids = append(ids, p.row.ID)
	}
	texts, err := s.chatSearchMessageTexts(ctx, ids)
	if err != nil {
		return response, err
	}
	for _, p := range picks {
		snippet, parts, term := chatSearchSnippet(texts[p.row.ID], query)
		response.Hits = append(response.Hits, model.ChatSearchHit{
			ProjectPath:         p.meta.ProjectPath,
			ProjectName:         p.meta.ProjectName,
			ProjectKind:         p.meta.ProjectKind,
			WorktreeRootPath:    p.meta.WorktreeRootPath,
			AgentTaskID:         p.meta.TaskID,
			AgentTaskTitle:      p.meta.TaskTitle,
			Source:              p.meta.Source,
			SessionID:           p.meta.SessionID,
			RawSessionID:        p.meta.RawSessionID,
			SessionFormat:       p.meta.Format,
			SessionLastActivity: time.Unix(p.meta.LastActivity, 0),
			MessageID:           p.row.ID,
			Ordinal:             p.row.Ordinal,
			Role:                p.row.Role,
			At:                  time.Unix(p.row.At, 0),
			Snippet:             snippet,
			SnippetParts:        parts,
			MatchTerm:           term,
			LaterMatches:        p.hit,
			SessionMatchCount:   counts[p.row.SessionID],
		})
	}
	return response, nil
}

func (s *Store) chatSearchSessionMeta(ctx context.Context, since time.Time) (map[string]chatSearchSessionMeta, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			ps.session_id, COALESCE(ps.raw_session_id, ''), COALESCE(ps.source, ''), ps.format,
			p.path, p.name, p.kind, COALESCE(p.worktree_root_path, ''),
			COALESCE((SELECT at.id FROM agent_tasks at WHERE at.workspace_path = p.path ORDER BY at.created_at DESC LIMIT 1), ''),
			COALESCE((SELECT at.title FROM agent_tasks at WHERE at.workspace_path = p.path ORDER BY at.created_at DESC LIMIT 1), ''),
			MAX(ps.last_event_at, cs.last_message_at)
		FROM project_sessions ps
		JOIN projects p ON p.path = ps.project_path
		JOIN chat_search_sessions cs ON cs.session_id = ps.session_id
		WHERE `+projectSummaryVisibilityConditions(true)+`
			AND MAX(ps.last_event_at, cs.last_message_at) >= ?
	`, unixOrZero(since))
	if err != nil {
		return nil, fmt.Errorf("load chat search sessions: %w", err)
	}
	defer rows.Close()
	out := map[string]chatSearchSessionMeta{}
	for rows.Next() {
		var (
			meta   chatSearchSessionMeta
			source string
			kind   string
		)
		if err := rows.Scan(&meta.SessionID, &meta.RawSessionID, &source, &meta.Format, &meta.ProjectPath, &meta.ProjectName, &kind,
			&meta.WorktreeRootPath, &meta.TaskID, &meta.TaskTitle, &meta.LastActivity); err != nil {
			return nil, err
		}
		meta.Source, meta.SessionID, meta.RawSessionID = model.NormalizeSessionIdentity(model.SessionSource(source), meta.Format, meta.SessionID, meta.RawSessionID)
		if meta.SessionID == "" {
			continue
		}
		meta.ProjectKind = model.NormalizeProjectKind(model.ProjectKind(kind))
		meta.ProjectName = contextProjectName(meta.ProjectPath, meta.ProjectName)
		if cleanChatSearchPath(meta.WorktreeRootPath) == cleanChatSearchPath(meta.ProjectPath) {
			meta.WorktreeRootPath = ""
		}
		out[meta.SessionID] = meta
	}
	return out, rows.Err()
}

// chatSearchPrivatePaths lists project paths hidden by privacy mode: projects
// in a private category, linked worktrees whose repository root is private,
// and agent-task workspaces whose task or originating project is private.
func (s *Store) chatSearchPrivatePaths(ctx context.Context) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.path FROM projects p
		WHERE EXISTS (
			SELECT 1 FROM category_assignments ca
			JOIN project_categories pc ON pc.id = ca.category_id
			WHERE pc.private = 1 AND ca.resource_kind = 'project'
				AND (ca.resource_id = p.path OR (p.worktree_root_path != '' AND ca.resource_id = p.worktree_root_path))
		) OR EXISTS (
			SELECT 1 FROM agent_tasks at
			JOIN category_assignments ca ON (ca.resource_kind = 'agent_task' AND ca.resource_id = at.id)
				OR (ca.resource_kind = 'project' AND ca.resource_id != '' AND ca.resource_id IN (at.origin_project_path, at.origin_worktree_path))
			JOIN project_categories pc ON pc.id = ca.category_id
			WHERE pc.private = 1 AND at.workspace_path = p.path
		)
	`)
	if err != nil {
		return nil, fmt.Errorf("list private chat search projects: %w", err)
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err != nil {
			return nil, err
		}
		out[path] = true
	}
	return out, rows.Err()
}

func (s *Store) chatSearchMessageTexts(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids))
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, text FROM chat_search_messages WHERE id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			id   int64
			text string
		)
		if err := rows.Scan(&id, &text); err != nil {
			return nil, err
		}
		out[id] = text
	}
	return out, rows.Err()
}

type chatSearchTerm struct {
	runes  []rune
	prefix bool // match at a word start; false means anywhere (substring)
}

type chatSearchQuery struct {
	match     string   // FTS5 expression; empty with like terms means substring mode
	like      []string // substring terms for scripts unicode61 cannot split into words
	terms     []chatSearchTerm
	highlight []string
}

func (q chatSearchQuery) empty() bool {
	return q.match == "" && len(q.like) == 0
}

func (q chatSearchQuery) sql(since time.Time) (string, []any) {
	window := `
		JOIN project_sessions ps ON ps.session_id = m.session_id
		JOIN chat_search_sessions cs ON cs.session_id = m.session_id
	`
	if q.match != "" {
		return `
			SELECT m.id, m.session_id, m.ordinal, m.role, m.at
			FROM chat_search_fts
			JOIN chat_search_messages m ON m.id = chat_search_fts.rowid
			` + window + `
			WHERE chat_search_fts MATCH ? AND MAX(ps.last_event_at, cs.last_message_at) >= ?
			ORDER BY m.at DESC, m.id DESC
			LIMIT ` + strconv.Itoa(chatSearchMaxScanRows), []any{q.match, unixOrZero(since)}
	}
	conditions := make([]string, 0, len(q.like))
	args := make([]any, 0, len(q.like)+1)
	for _, term := range q.like {
		conditions = append(conditions, `m.text LIKE ? ESCAPE '\'`)
		args = append(args, "%"+escapeChatSearchLike(term)+"%")
	}
	args = append(args, unixOrZero(since))
	return `
		SELECT m.id, m.session_id, m.ordinal, m.role, m.at
		FROM chat_search_messages m
		` + window + `
		WHERE ` + strings.Join(conditions, " AND ") + ` AND MAX(ps.last_event_at, cs.last_message_at) >= ?
		ORDER BY m.at DESC, m.id DESC
		LIMIT ` + strconv.Itoa(chatSearchMaxScanRows), args
}

func escapeChatSearchLike(term string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(term)
}

// parseChatSearchQuery turns user words into an FTS5 expression: every word
// must appear (prefix match, so "mesh" finds "meshy"), and "quoted words"
// must appear as a phrase. Text in scripts written without spaces (CJK)
// switches to case-insensitive substring matching instead.
func parseChatSearchQuery(raw string) chatSearchQuery {
	raw = strings.TrimSpace(raw)
	q := chatSearchQuery{}
	if raw == "" {
		return q
	}
	if chatSearchNeedsSubstring(raw) {
		seen := map[string]bool{}
		for _, field := range strings.Fields(strings.ReplaceAll(raw, `"`, " ")) {
			field = strings.ToLower(field)
			if seen[field] || len(q.like) >= chatSearchMaxTerms {
				continue
			}
			seen[field] = true
			q.like = append(q.like, field)
			q.terms = append(q.terms, chatSearchTerm{runes: []rune(field)})
			q.highlight = append(q.highlight, field)
		}
		return q
	}
	parts := []string{}
	seen := map[string]bool{}
	addTerm := func(word string) {
		if seen[word] {
			return
		}
		seen[word] = true
		q.terms = append(q.terms, chatSearchTerm{runes: []rune(word), prefix: true})
		q.highlight = append(q.highlight, word)
	}
	segments := strings.Split(raw, `"`)
	for i, segment := range segments {
		words := chatSearchWords(segment)
		if len(words) == 0 {
			continue
		}
		if i%2 == 1 && len(words) > 1 {
			parts = append(parts, `"`+strings.Join(words, " ")+`"`)
			for _, word := range words {
				addTerm(word)
			}
			continue
		}
		for _, word := range words {
			if seen[word] {
				continue
			}
			parts = append(parts, `"`+word+`"*`)
			addTerm(word)
		}
		if len(parts) >= chatSearchMaxTerms {
			break
		}
	}
	if len(parts) > chatSearchMaxTerms {
		parts = parts[:chatSearchMaxTerms]
	}
	q.match = strings.Join(parts, " AND ")
	return q
}

func chatSearchWords(text string) []string {
	fields := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		word := strings.ToLower(field)
		if utf8.RuneCountInString(word) < 2 && !unicode.IsDigit([]rune(word)[0]) {
			continue
		}
		if utf8.RuneCountInString(word) > 64 {
			word = string([]rune(word)[:64])
		}
		out = append(out, word)
	}
	return out
}

func chatSearchNeedsSubstring(text string) bool {
	for _, r := range text {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai) {
			return true
		}
	}
	return false
}

// chatSearchSnippet returns a one-line excerpt around the first match, split
// into matched and unmatched parts, and the term that matched first.
func chatSearchSnippet(text string, q chatSearchQuery) (string, []model.ChatSearchSnippetPart, string) {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) == 0 {
		return "", []model.ChatSearchSnippetPart{}, ""
	}
	lower := make([]rune, len(runes))
	for i, r := range runes {
		lower[i] = unicode.ToLower(r)
	}
	type span struct{ start, end int }
	matches := []span{}
	firstTerm := ""
	first := -1
	for _, term := range q.terms {
		n := len(term.runes)
		if n == 0 {
			continue
		}
		for i := 0; i+n <= len(lower); i++ {
			if term.prefix && i > 0 && (unicode.IsLetter(lower[i-1]) || unicode.IsDigit(lower[i-1])) {
				continue
			}
			if !runesEqual(lower[i:i+n], term.runes) {
				continue
			}
			end := i + n
			if term.prefix {
				for end < len(lower) && (unicode.IsLetter(lower[end]) || unicode.IsDigit(lower[end])) {
					end++
				}
			}
			matches = append(matches, span{i, end})
			if first < 0 || i < first {
				first = i
				firstTerm = string(term.runes)
			}
			i = end - 1
		}
	}
	start, end := 0, len(runes)
	if first >= 0 {
		start = max(0, first-chatSearchSnippetBefore)
		end = min(len(runes), first+chatSearchSnippetAfter)
	} else {
		end = min(len(runes), chatSearchSnippetBefore+chatSearchSnippetAfter)
	}
	if start > 0 {
		for start < first && runes[start-1] != ' ' {
			start++
		}
	}
	if end < len(runes) {
		for end > first+1 && runes[end] != ' ' {
			end--
		}
	}
	inMatch := make([]bool, end-start)
	for _, m := range matches {
		for i := max(m.start, start); i < min(m.end, end); i++ {
			inMatch[i-start] = true
		}
	}
	parts := []model.ChatSearchSnippetPart{}
	if start > 0 {
		parts = append(parts, model.ChatSearchSnippetPart{Text: "…"})
	}
	for i := 0; i < len(inMatch); {
		j := i
		for j < len(inMatch) && inMatch[j] == inMatch[i] {
			j++
		}
		text := string(runes[start+i : start+j])
		if len(parts) > 0 && !inMatch[i] && !parts[len(parts)-1].Match {
			parts[len(parts)-1].Text += text
		} else {
			parts = append(parts, model.ChatSearchSnippetPart{Text: text, Match: inMatch[i]})
		}
		i = j
	}
	if end < len(runes) {
		if len(parts) > 0 && !parts[len(parts)-1].Match {
			parts[len(parts)-1].Text += "…"
		} else {
			parts = append(parts, model.ChatSearchSnippetPart{Text: "…"})
		}
	}
	var b strings.Builder
	for _, part := range parts {
		b.WriteString(part.Text)
	}
	return b.String(), parts, firstTerm
}

func runesEqual(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func encodeChatSearchHashes(hashes []uint64) string {
	parts := make([]string, 0, len(hashes))
	for _, h := range hashes {
		parts = append(parts, strconv.FormatUint(h, 16))
	}
	return strings.Join(parts, ",")
}

func decodeChatSearchHashes(value string) []uint64 {
	out := []uint64{}
	for _, part := range strings.Split(value, ",") {
		if h, err := strconv.ParseUint(strings.TrimSpace(part), 16, 64); err == nil {
			out = append(out, h)
		}
	}
	return out
}

func clipChatSearchBytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}

func cleanChatSearchPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	return filepath.Clean(path)
}
