package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
)

var ErrReviewConflict = errors.New("review is no longer available or has changed. Refresh the board")

const reviewSelect = `SELECT c.id,c.project_path,c.provider,c.session_id,c.spec,c.media,c.created_at,c.answer,c.answered_at,
	coalesce(m.state,''),coalesce(m.delivered_at,0),c.closed_at,c.outcome,r.card_id IS NOT NULL,coalesce(r.seen_at=0,0),
 (SELECT json_group_array(json_object('comment',n.comment,'created',n.created_at,'delivery',coalesce(d.state,'')) ORDER BY n.seq)
 FROM owner_card_notes n LEFT JOIN engineer_messages d ON n.message_id=d.id WHERE n.card_id=c.id)
 FROM owner_cards c LEFT JOIN engineer_messages m ON c.message_id=m.id
 LEFT JOIN owner_card_replies r ON r.card_id=c.id `

func scanReview(row interface{ Scan(...any) error }) (ownerboard.Entry, EngineerSessionRef, error) {
	var e ownerboard.Entry
	var ref EngineerSessionRef
	var created, answered, delivered, closed int64
	var spec, media, answer, notes string
	err := row.Scan(&e.ID, &ref.ProjectPath, &ref.Provider, &ref.SessionID, &spec, &media, &created, &answer, &answered, &e.Delivery, &delivered, &closed, &e.Outcome, &e.Reply, &e.UnreadReply, &notes)
	if err != nil {
		return e, ref, err
	}
	e.Project = ref.ProjectPath
	e.AuthorProvider, e.AuthorSessionID = ref.Provider, ref.SessionID
	e.Delivered = unixTime(delivered)
	e.Created, e.Answered, e.Closed = unixTime(created), unixTime(answered), unixTime(closed)
	if err = json.Unmarshal([]byte(spec), &e.Spec); err != nil {
		return e, ref, err
	}
	if err = json.Unmarshal([]byte(media), &e.Media); err != nil {
		return e, ref, err
	}
	if err = json.Unmarshal([]byte(notes), &e.Notes); err != nil {
		return e, ref, err
	}
	if answer != "" {
		err = json.Unmarshal([]byte(answer), &e.Answer)
	}
	return e, ref, err
}

func (s *Store) OwnerCards(ctx context.Context, paths []string) ([]ownerboard.Entry, error) {
	return s.ownerCards(ctx, paths, "")
}

const openReview = "c.answered_at=0 AND c.closed_at=0 AND json_extract(c.spec,'$.kind')!='upcoming'"

func (s *Store) OpenOwnerCards(ctx context.Context, paths []string) ([]ownerboard.Entry, error) {
	return s.ownerCards(ctx, paths, " AND "+openReview)
}

// DeskOwnerCards reads pending decisions and unread replies in one snapshot.
// OpenOwnerCards remains the source for decision counts.
func (s *Store) DeskOwnerCards(ctx context.Context, paths []string) ([]ownerboard.Entry, error) {
	return s.ownerCards(ctx, paths, " AND (("+openReview+") OR (c.closed_at>0 AND r.seen_at=0))")
}

func (s *Store) ownerCards(ctx context.Context, paths []string, filter string) ([]ownerboard.Entry, error) {
	allowed, err := json.Marshal(paths)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, reviewSelect+`WHERE c.project_path IN (SELECT value FROM json_each(?))`+filter+`
		ORDER BY (c.closed_at=0 AND c.answered_at=0) DESC, max(c.created_at,c.answered_at,c.closed_at) DESC,c.id`, string(allowed))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	cards := []ownerboard.Entry{}
	for rows.Next() {
		e, _, err := scanReview(rows)
		if err != nil {
			return nil, err
		}
		cards = append(cards, e)
	}
	return cards, rows.Err()
}

func (s *Store) OwnerCard(ctx context.Context, id string) (ownerboard.Entry, error) {
	e, _, err := scanReview(s.db.QueryRowContext(ctx, reviewSelect+"WHERE c.id=?", id))
	return e, err
}

// ManageOwnerCard is the managed-session surface. A project or target
// identity cannot be supplied in the tool arguments.
func (s *Store) ManageOwnerCard(ctx context.Context, project string, provider model.SessionSource, key string, req ownerboard.Request, portfolio bool) (map[string]any, error) {
	id, err := s.ResolveEngineerSession(ctx, project, provider, key)
	if err != nil || id == "" {
		return nil, errors.New("a host-bound conversation is required")
	}
	ref := EngineerSessionRef{ProjectPath: project, Provider: provider, SessionID: id}
	current, pending, err := s.ResolveEngineerSessionSuccessor(ctx, ref)
	if err != nil || pending || current != ref {
		return nil, errors.New("this conversation was replaced")
	}
	p, err := s.GetProjectSummary(ctx, project, false)
	if err != nil || !p.PresentOnDisk || p.WorktreePrivate {
		return nil, errors.New("a current tracked project is required")
	}
	if req.Reply && req.Action != "close" {
		return nil, errors.New("reply is only available when closing an answered card")
	}
	var e ownerboard.Entry
	switch req.Action {
	case "post":
		if req.Card == nil || req.ID != "" || req.Outcome != "" {
			return nil, errors.New("post requires only card")
		}
		if req.Card.BrowserSignIn || req.Card.Kind == "sign_in" {
			return nil, errors.New("use request_browser_attention with sign_in_key for a verified sign-in")
		}
		if err := req.Card.Validate(); err != nil {
			return nil, err
		}
		media, err := req.Card.Inspect(project)
		if err != nil {
			return nil, err
		}
		body, _ := json.Marshal(req.Card)
		hashes, _ := json.Marshal(media)
		_, err = s.db.ExecContext(ctx, `INSERT INTO owner_cards(id,project_path,card_key,provider,session_id,spec,media,created_at)
			VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(project_path,card_key) DO NOTHING`,
			"card_"+rand.Text(), project, req.Card.Key, provider, id, string(body), string(hashes), time.Now().Unix())
		if err != nil {
			return nil, err
		}
		var owner EngineerSessionRef
		e, owner, err = scanReview(s.db.QueryRowContext(ctx, reviewSelect+"WHERE c.project_path=? AND c.card_key=?", project, req.Card.Key))
		if err != nil {
			return nil, err
		}
		saved, _ := json.Marshal(e.Spec)
		dest, waiting, err := s.ResolveEngineerSessionSuccessor(ctx, owner)
		if err != nil || waiting || dest != ref || string(saved) != string(body) || !slices.Equal(media, e.Media) {
			return nil, errors.New("this project key is already in use. Keep the original card or choose a new version")
		}
	case "get", "close", "withdraw":
		if req.Card != nil || req.ID == "" {
			return nil, errors.New("use the card id without a card payload")
		}
		var owner EngineerSessionRef
		e, owner, err = scanReview(s.db.QueryRowContext(ctx, reviewSelect+"WHERE c.id=?", req.ID))
		if err != nil {
			return nil, sql.ErrNoRows
		}
		dest, waiting, err := s.ResolveEngineerSessionSuccessor(ctx, owner)
		if err != nil || waiting || dest != ref {
			return nil, sql.ErrNoRows
		}
		if req.Action != "get" {
			if strings.TrimSpace(req.Outcome) == "" || utf8.RuneCountInString(req.Outcome) > 800 {
				return nil, errors.New("provide an outcome of up to 800 characters")
			}
			if (req.Action == "withdraw") != (e.Answer == nil && e.Kind != "upcoming") {
				return nil, errors.New("withdraw an unanswered review or close after reading its answer")
			}
			if req.Reply && (e.Answer == nil || (strings.TrimSpace(e.Answer.Comment) == "" && len(e.Notes) == 0)) {
				return nil, errors.New("a reply requires an answered card with a comment or note")
			}
			if err := s.closeOwnerCard(ctx, e, req, owner, ref); err != nil {
				return nil, err
			}
			e, err = s.OwnerCard(ctx, e.ID)
			if err != nil {
				return nil, err
			}
		}
	default:
		return nil, errors.New("use post, get, close or withdraw")
	}
	result := map[string]any{"id": e.ID, "state": e.State(), "url": "/boards#" + e.ID}
	if e.Reply {
		result["reply"] = true
	}
	if req.Action == "get" {
		result["card"] = e
		// A reference can reveal progress, never another director's notes,
		// decisions, title or identity. Private projects remain undiscoverable.
		if portfolio && e.DependsOn != "" {
			if dep, err := s.OwnerCard(ctx, e.DependsOn); err == nil {
				if other, err := s.GetProjectSummary(ctx, dep.Project, false); err == nil && !other.CategoryPrivate && !other.WorktreePrivate {
					result["dependency_state"] = dep.State()
				}
			}
		}
	}
	return result, nil
}

// Save the immutable outcome and its optional reply marker together. The
// author can flag an existing outcome verbatim. Retrying never resets seen_at.
func (s *Store) closeOwnerCard(ctx context.Context, e ownerboard.Entry, req ownerboard.Request, author, caller EngineerSessionRef) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	dest, pending, err := resolveEngineerSuccessorQuery(ctx, tx, author)
	if err != nil || pending || dest != caller {
		return sql.ErrNoRows
	}
	res, err := tx.ExecContext(ctx, `UPDATE owner_cards SET closed_at=?,outcome=? WHERE id=? AND closed_at=0 AND answered_at=?`,
		time.Now().Unix(), req.Outcome, e.ID, unixOrZero(e.Answered))
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		var saved string
		if err := tx.QueryRowContext(ctx, "SELECT outcome FROM owner_cards WHERE id=? AND closed_at>0 AND answered_at=?", e.ID, unixOrZero(e.Answered)).Scan(&saved); err != nil || saved != req.Outcome {
			return ErrReviewConflict
		}
	}
	if req.Reply {
		if _, err := tx.ExecContext(ctx, "INSERT INTO owner_card_replies(card_id) VALUES(?) ON CONFLICT(card_id) DO NOTHING", e.ID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// MarkOwnerReplySeen only records the desk user's acknowledgement. A card has
// one immutable outcome, so its ID also identifies the exact reply.
func (s *Store) MarkOwnerReplySeen(ctx context.Context, id string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE owner_card_replies SET seen_at=CASE WHEN seen_at=0 THEN ? ELSE seen_at END
 WHERE card_id=? AND EXISTS (SELECT 1 FROM owner_cards c JOIN projects p ON p.path=c.project_path
 WHERE c.id=owner_card_replies.card_id AND c.closed_at>0 AND p.worktree_private=0 AND `+projectSummaryVisibilityConditions(false)+`)`, time.Now().Unix(), id)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return ErrReviewConflict
	}
	return nil
}

// AnswerOwnerCard commits the reply and the exact-session mailbox item
// together. No owner text or agent-supplied label is copied into the wake.
func (s *Store) AnswerOwnerCard(ctx context.Context, id string, answer ownerboard.Answer) error {
	e, err := s.OwnerCard(ctx, id)
	if err != nil {
		return ErrReviewConflict
	}
	if err = e.ValidateAnswer(answer); err != nil {
		return err
	}
	if !e.Closed.IsZero() {
		return ErrReviewConflict
	}
	if e.Answer == nil {
		media, err := e.Inspect(e.Project)
		if err != nil || !slices.Equal(media, e.Media) {
			if repairErr := s.RequestMediaRepair(ctx, e); repairErr != nil {
				return fmt.Errorf("preview unavailable, could not notify author: %w", repairErr)
			}
			return errors.New("review media changed or is missing. The author has been notified")
		}
	}
	raw, _ := json.Marshal(answer)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now()
	mid, err := control.NewEngineerMessageID()
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE owner_cards SET answer=?,answered_at=?,message_id=?
	WHERE id=? AND answer='' AND closed_at=0 AND (SELECT count(*) FROM owner_card_notes WHERE card_id=owner_cards.id)=? AND EXISTS (SELECT 1 FROM projects p WHERE p.path=owner_cards.project_path AND `+projectSummaryVisibilityConditions(false)+` AND p.worktree_private=0)`, string(raw), now.Unix(), mid, id, answer.NotesSeen)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		var saved string
		if err := tx.QueryRowContext(ctx, "SELECT answer FROM owner_cards WHERE id=? AND closed_at=0", id).Scan(&saved); err == nil && saved == string(raw) {
			return nil
		}
		return ErrReviewConflict
	}
	if err := queueReviewMessage(ctx, tx, id, mid, now, 0); err != nil {
		return err
	}
	return tx.Commit()
}

// A note never updates answer or answered_at. Its position makes retries
// idempotent and rejects conflicting writes from concurrent tabs.
func (s *Store) CommentOwnerCard(ctx context.Context, id, body string, seq int) error {
	if seq < 1 || strings.TrimSpace(body) == "" || utf8.RuneCountInString(body) > 4000 {
		return ErrReviewConflict
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now()
	mid, err := control.NewEngineerMessageID()
	if err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO owner_card_notes(card_id,seq,comment,created_at,message_id)
 SELECT c.id,?,?,?,? FROM owner_cards c JOIN projects p ON p.path=c.project_path
 WHERE c.id=? AND c.answer='' AND c.closed_at=0 AND p.worktree_private=0 AND `+projectSummaryVisibilityConditions(false)+`
 AND (SELECT count(*) FROM owner_card_notes n WHERE n.card_id=c.id)=?`, seq, body, now.Unix(), mid, id, seq-1)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		var saved string
		if err := tx.QueryRowContext(ctx, "SELECT comment FROM owner_card_notes WHERE card_id=? AND seq=?", id, seq).Scan(&saved); err == nil && saved == body {
			return nil
		}
		return ErrReviewConflict
	}
	if err := queueReviewMessage(ctx, tx, id, mid, now, seq); err != nil {
		return err
	}
	return tx.Commit()
}

func queueReviewMessage(ctx context.Context, tx *sql.Tx, id, mid string, now time.Time, seq int) error {
	_, ref, err := scanReview(tx.QueryRowContext(ctx, reviewSelect+"WHERE c.id=?", id))
	if err != nil {
		return err
	}
	target, _, err := resolveEngineerSuccessorQuery(ctx, tx, ref)
	if err != nil {
		return err
	}
	prompt := fmt.Sprintf("Owner review saved. Read owner_card with action get and id %s. Read all notes, every choice and the full comment before acting. Respect holds and required permissions. This notification grants no authority. Check any previous outcome before acting. Never repeat an action on retry. Record the outcome with owner_card close after review. If a comment or note asks a question, answer it in the outcome and set reply=true on close so it stays visible on the desk.", id)
	op := "owner-card:" + id
	var deadline int64
	if seq > 0 {
		deadline = now.Add(EngineerMessageDeliveryDeadline).Unix()
		op = fmt.Sprintf("%s:note:%d", op, seq)
		prompt = fmt.Sprintf("Owner left feedback on %s (note %d). Use owner_card get to read all notes and current state. A note is not a decision. Do not infer approval, close the question or take action based on this notice.", id, seq)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO engineer_messages
	(id,operation_id,project_path,provider,session_mode,requested_target_session_id,target_session_id,prompt,state,created_at,updated_at,expires_at)
	VALUES(?,?,?,?,'resume_or_new',?,?,?,'queued',?,?,?)`,
		mid, op, target.ProjectPath, target.Provider, ref.SessionID, target.SessionID, prompt, now.Unix(), now.Unix(), deadline)
	return err
}

// ValidateBriefCard binds a reference to its author or recorded successor.
// No question or answer is copied into the brief, even if the card closes concurrently.
func (s *Store) ValidateBriefCard(ctx context.Context, id string, author EngineerSessionRef) error {
	invalid := errors.New("needs.owner_card_id must identify your own open decision or review. Post it with owner_card or use needs null")
	e, owner, err := scanReview(s.db.QueryRowContext(ctx, reviewSelect+"WHERE c.id=? AND c.project_path=?", id, author.ProjectPath))
	if err != nil || e.Kind == "upcoming" || e.State() != "open" {
		return invalid
	}
	dest, pending, err := s.ResolveEngineerSessionSuccessor(ctx, owner)
	if err != nil || pending || dest != author {
		return invalid
	}
	return nil
}

// Bind only a current, independently answerable brief. Preserve its original
// text in the payload. A concurrent report or a previous migration wins.
func (s *Store) BindLegacyBrief(ctx context.Context, b *model.ProjectBrief) error {
	n := b.Needs
	if n == nil || n.BoardItem != nil || n.OwnerCardID != "" || b.OwnerCardID != "" || b.NewerSession || b.AuthorSessionID == "" {
		return nil
	}
	// Unverified refs and changed baselines need reconciliation by the author.
	if n.Check != nil && (b.NeedsStatus != "open" || b.GitChanged == nil || *b.GitChanged) {
		return nil
	}
	spec := ownerboard.Spec{Kind: "decision", Key: fmt.Sprintf("brief-%d", b.RecordedAt.UnixNano()), Title: b.Goal, Due: n.Deadline,
		Detail:    b.Now + "\nRecommendation · " + n.Recommendation + "\nIf unanswered · " + n.Default,
		Questions: []ownerboard.Question{{Text: n.Question, Options: n.Options}}}
	if utf8.RuneCountInString(spec.Title) > 140 {
		spec.Title, spec.Detail = "Decision requested", b.Goal+"\n"+spec.Detail
	}
	if spec.Validate() != nil {
		return nil
	}
	body, _ := json.Marshal(spec)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	id := "card_" + rand.Text()
	res, err := tx.ExecContext(ctx, `INSERT INTO owner_cards(id,project_path,card_key,provider,session_id,spec,media,created_at)
 SELECT ?,checkout_path,?,?,?,?, '[]',? FROM project_briefs
 WHERE checkout_path=? AND recorded_at=? AND json_extract(payload,'$.OwnerCardID') IS NULL AND json_extract(payload,'$.Text.needs.owner_card_id') IS NULL
 AND EXISTS(SELECT 1 FROM engineer_session_bindings WHERE project_path=? AND provider=? AND provider_session_id=?)
 AND NOT EXISTS(SELECT 1 FROM owner_cards WHERE project_path=? AND provider=? AND session_id=? AND closed_at=0)
 ON CONFLICT(project_path,card_key) DO NOTHING`, id, spec.Key, b.Provider, b.AuthorSessionID, string(body), b.RecordedAt.Unix(), b.CheckoutPath, b.RecordedAt.UnixNano(), b.CheckoutPath, b.Provider, b.AuthorSessionID, b.CheckoutPath, b.Provider, b.AuthorSessionID)
	if err != nil {
		return err
	}
	if count, err := res.RowsAffected(); err != nil || count != 1 {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE project_briefs SET payload=json_set(payload,'$.OwnerCardID',?) WHERE checkout_path=? AND recorded_at=?", id, b.CheckoutPath, b.RecordedAt.UnixNano())
	if err != nil {
		return err
	}
	return tx.Commit()
}

// DeskChecks accompanies the executor's own status update. It grants no
// permission, never wakes an interrupted session and returns no answer text.
func (s *Store) DeskChecks(ctx context.Context, author EngineerSessionRef) ([]string, error) {
	var checks []string
	cards, err := s.OwnerCards(ctx, []string{author.ProjectPath})
	if err != nil {
		return nil, err
	}
	open := false
	for _, c := range cards {
		if !c.Closed.IsZero() || c.Kind == "upcoming" {
			continue
		}
		dest, pending, err := s.ResolveEngineerSessionSuccessor(ctx, EngineerSessionRef{c.Project, c.AuthorProvider, c.AuthorSessionID})
		if err != nil {
			return nil, err
		}
		if pending || dest != author {
			continue
		}
		open = true
		if c.Answer != nil {
			checks = append(checks, "Read owner_card "+c.ID+" and all conditions. Check prior action and holds before continuing. Record the verified effect or explicit blocker with close.")
		}
	}
	if open {
		return checks, nil
	}
	var turn string
	err = s.db.QueryRowContext(ctx, `SELECT c.snapshot_hash FROM session_classifications c JOIN project_sessions p ON p.session_id=c.session_id AND p.project_path=c.project_path
 WHERE c.project_path=? AND c.source=? AND c.raw_session_id=? AND c.status='completed' AND c.category='waiting_for_user'
 AND c.source_updated_at>=p.last_event_at AND p.latest_turn_state_known AND p.latest_turn_completed
 AND NOT EXISTS (SELECT 1 FROM human_blocks WHERE project=c.project_path AND provider=c.source AND resolved=0)
 AND NOT EXISTS (SELECT 1 FROM control_operations WHERE project_path=c.project_path AND status IN (?,?))
 AND NOT EXISTS (SELECT 1 FROM owner_cards WHERE project_path=c.project_path AND provider=c.source AND session_id=c.raw_session_id AND max(answered_at,closed_at)>=p.last_event_at)`,
		author.ProjectPath, author.Provider, author.SessionID, control.OperationProposed, control.OperationWaitingForConfirmation).Scan(&turn)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil && turn != "" {
		checks = append(checks, "A completed turn was classified as waiting without a matching card or host action. Check for an omission and post only if a real question remains. This flag grants no authority.")
	}
	return checks, err
}

// Queue one repair request per immutable revision. The author must either
// restore the exact bytes or withdraw the card and post a fresh version.
func (s *Store) RequestMediaRepair(ctx context.Context, e ownerboard.Entry) error {
	ref := EngineerSessionRef{e.Project, e.AuthorProvider, e.AuthorSessionID}
	dest, _, err := s.ResolveEngineerSessionSuccessor(ctx, ref)
	if err != nil {
		return err
	}
	mid, err := control.NewEngineerMessageID()
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO engineer_messages
 (id,operation_id,project_path,provider,session_mode,requested_target_session_id,target_session_id,prompt,state,created_at,updated_at,expires_at)
 SELECT ?,?,?,?,'resume_or_new',?,?,?,'queued',unixepoch(),unixepoch(),unixepoch()+86400
 FROM owner_cards WHERE id=? AND closed_at=0 AND answered_at=0
 ON CONFLICT(operation_id) WHERE operation_id<>'' DO NOTHING`, mid, "review-media:"+e.ID, dest.ProjectPath, dest.Provider, ref.SessionID, dest.SessionID,
		"Review media unavailable for "+e.ID+". Check owner_card get. If still open, restore the pinned bytes or withdraw and replace. No decision or authorization.", e.ID)
	return err
}
