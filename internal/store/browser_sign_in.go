package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
)

// A sign-in has exactly one durable block and one answering surface. The
// fingerprint binds the browser and page without saving a login token.
type BrowserSignIn struct {
	Block       model.HumanBlock
	Fingerprint string
}

func (s *Store) BrowserSignIn(ctx context.Context, id string) (BrowserSignIn, error) {
	var login BrowserSignIn
	b := &login.Block
	b.CardID = id
	err := s.db.QueryRowContext(ctx, `SELECT h.id,h.project,h.provider,h.session,h.owner,h.control_key,h.url,r.fingerprint
 FROM owner_card_browsers r JOIN owner_cards c ON c.id=r.card_id JOIN human_blocks h ON h.id=r.block_id
 JOIN engineer_session_bindings e ON e.project_path=h.project AND e.provider=h.provider AND e.control_session_key=h.control_key AND e.provider_session_id=h.session
 WHERE c.id=? AND c.closed_at=0 AND c.answered_at=0 AND h.resolved=0
 AND h.session=c.session_id AND h.provider=c.provider AND h.project=c.project_path`, id).Scan(&b.ID, &b.Project, &b.Provider, &b.SessionID, &b.Key, &b.ControlKey, &b.URL, &login.Fingerprint)
	if err != nil {
		return BrowserSignIn{}, ErrReviewConflict
	}
	ref := EngineerSessionRef{ProjectPath: b.Project, Provider: model.SessionSource(b.Provider), SessionID: b.SessionID}
	if dest, pending, err := s.ResolveEngineerSessionSuccessor(ctx, ref); err != nil || pending || dest != ref {
		return BrowserSignIn{}, ErrReviewConflict
	}
	return login, nil
}

// PostBrowserSignIn does no window or network work inside a DB transaction.
// show calls persist only after successfully raising and rechecking the page,
// while still holding the browser visibility and session locks.
func (s *Store) PostBrowserSignIn(ctx context.Context, b model.HumanBlock, key string, show func(string, func(string) error) error) (string, bool, error) {
	spec := ownerboard.Spec{Kind: "decision", BrowserSignIn: true, Key: key, Title: "Sign in to the managed browser", Detail: b.Message, Questions: []ownerboard.Question{{Text: "Were you able to sign in?", Options: []string{"Signed in", "Could not sign in"}}}}
	if err := spec.Validate(); err != nil {
		return "", false, err
	}
	if b.SessionID == "" || b.Key == "" || b.ControlKey == "" || b.Provider == "" || b.URL == "" || b.URL != model.HandoffURL(b.URL) || strings.TrimSpace(b.Message) == "" {
		return "", false, ErrReviewConflict
	}
	b.Request = "browser:" + b.Message
	b.PageURL = ""
	ref := EngineerSessionRef{ProjectPath: b.Project, Provider: model.SessionSource(b.Provider), SessionID: b.SessionID}
	if dest, pending, err := s.ResolveEngineerSessionSuccessor(ctx, ref); err != nil || pending || dest != ref {
		return "", false, ErrReviewConflict
	}
	p, err := s.GetProjectSummary(ctx, b.Project, false)
	if err != nil || !p.PresentOnDisk || p.WorktreePrivate || !p.InScope || p.Archived {
		return "", false, ErrReviewConflict
	}
	payload, _ := json.Marshal(spec)
	var id, body string
	err = s.db.QueryRowContext(ctx, "SELECT id,spec FROM owner_cards WHERE project_path=? AND card_key=?", b.Project, key).Scan(&id, &body)
	if err == nil {
		old, err := s.BrowserSignIn(ctx, id)
		if err != nil || string(payload) != body || old.Block.SessionID != b.SessionID || old.Block.Provider != b.Provider || old.Block.Key != b.Key || old.Block.ControlKey != b.ControlKey || old.Block.URL != b.URL {
			return "", false, ErrReviewConflict
		}
		return id, false, nil // Lost receipt. Never reopen, republish or re-notify.
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", false, err
	}
	id = "card_" + rand.Text()
	committed := false
	err = show(id, func(fingerprint string) error {
		if fingerprint == "" || committed {
			return ErrReviewConflict
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		b.Since = time.Now()
		res, err := tx.ExecContext(ctx, `INSERT INTO owner_cards(id,project_path,card_key,provider,session_id,spec,media,created_at)
 SELECT ?,?,?,?,?,?,'[]',? WHERE EXISTS(SELECT 1 FROM engineer_session_bindings WHERE project_path=? AND provider=? AND control_session_key=? AND provider_session_id=?)
 AND EXISTS(SELECT 1 FROM projects p WHERE p.path=? AND p.worktree_private=0 AND `+projectSummaryVisibilityConditions(false)+`)
 AND NOT EXISTS (SELECT 1 FROM human_blocks WHERE project=? AND provider=? AND (owner=? OR session=?) AND resolved=0 AND substr(request,1,8)='browser:')`,
			id, b.Project, key, b.Provider, b.SessionID, string(payload), b.Since.Unix(), b.Project, b.Provider, b.ControlKey, b.SessionID, b.Project, b.Project, b.Provider, b.Key, b.SessionID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return ErrReviewConflict
		}
		if dest, pending, err := resolveEngineerSuccessorQuery(ctx, tx, ref); err != nil || pending || dest != ref {
			return ErrReviewConflict
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM human_blocks WHERE project=? AND provider=? AND owner=? AND request=? AND resolved=1", b.Project, b.Provider, b.Key, b.Request); err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, humanBlockUpsert+"excluded.url RETURNING id", humanBlockValues(b)...).Scan(&b.ID); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO owner_card_browsers(card_id,block_id,fingerprint) VALUES(?,?,?)", id, b.ID, fingerprint); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		committed = true
		return nil
	})
	if err != nil || !committed {
		if err == nil {
			err = ErrReviewConflict
		}
		return "", false, err
	}
	return id, true, s.QueueHumanBlockNotices(ctx, b)
}

// Only the matching browser instance may relinquish a settled card's pin.
func (s *Store) SettledSignInKey(ctx context.Context, id string) string {
	var key string
	_ = s.db.QueryRowContext(ctx, "SELECT h.owner FROM owner_card_browsers r JOIN human_blocks h ON h.id=r.block_id WHERE r.card_id=? AND h.resolved=1", id).Scan(&key)
	return key
}
