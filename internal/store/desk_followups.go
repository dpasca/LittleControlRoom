package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

// One incident spans consecutive unfinished turns, including the answer to
// our own reminder. A new transcript hash alone must never rearm it.
func (s *Store) RecordDeskFollowUp(ctx context.Context, c model.SessionClassification, kind string) error {
	if c.SessionID == "" || c.SnapshotHash == "" || c.SourceUpdatedAt.IsZero() {
		return nil
	}
	switch kind {
	case "owner", "continue":
		if c.Confidence < 0.8 || (c.Category != model.SessionCategoryWaitingForUser && c.Category != model.SessionCategoryNeedsFollowUp && c.Category != model.SessionCategoryBlocked) {
			kind = "uncertain"
		}
	case "paused", "scheduled", "none":
	default:
		kind = "uncertain"
	}
	id, err := control.NewEngineerMessageID()
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO desk_followups(session_id,snapshot_hash,kind,since,message_id)
 SELECT session_id,snapshot_hash,?,source_updated_at,? FROM session_classifications
 WHERE session_id=? AND snapshot_hash=? AND status='completed' AND source_updated_at=?
 ON CONFLICT(session_id) DO UPDATE SET snapshot_hash=excluded.snapshot_hash,kind=excluded.kind,
 since=CASE WHEN desk_followups.kind IN ('none','paused','scheduled') AND excluded.kind IN ('owner','continue') THEN excluded.since ELSE desk_followups.since END,
 message_id=CASE WHEN desk_followups.kind IN ('none','paused','scheduled') AND excluded.kind IN ('owner','continue') THEN excluded.message_id ELSE desk_followups.message_id END`,
		kind, id, c.SessionID, c.SnapshotHash, c.SourceUpdatedAt.Unix())
	return err
}

type DeskStall struct {
	Project, Provider, Session, Kind, ID string
	Since                                time.Time
}

// A host-observed, normally ended turn and a fresh structured classification
// must agree. Legacy classifications can surface on the desk only.
const deskCandidates = `
 FROM session_classifications c
 JOIN project_sessions ps ON ps.session_id=c.session_id AND ps.project_path=c.project_path AND ps.source=c.source AND ps.raw_session_id=c.raw_session_id
 JOIN projects p ON p.path=c.project_path
 LEFT JOIN desk_followups f ON f.session_id=c.session_id AND f.snapshot_hash=c.snapshot_hash
 LEFT JOIN engineer_messages wake ON wake.id=f.message_id
 WHERE c.status='completed' AND c.category IN ('waiting_for_user','needs_follow_up','blocked')
 AND c.confidence>=0.8 AND c.source_updated_at=ps.last_event_at AND c.snapshot_hash=ps.snapshot_hash AND c.raw_session_id<>''
 AND ps.latest_turn_state_known=1 AND ps.latest_turn_completed=1 AND ps.last_event_at<=:cutoff
 AND ps.session_id=(SELECT session_id FROM project_sessions WHERE project_path=p.path ORDER BY last_event_at DESC,session_id LIMIT 1)
 AND p.present_on_disk=1 AND p.worktree_private=0 AND coalesce(p.snoozed_until,0)<=:now
 AND NOT EXISTS(SELECT 1 FROM category_assignments a JOIN project_categories pc ON pc.id=a.category_id WHERE a.resource_kind='project' AND a.resource_id=p.path AND pc.private=1)
 AND EXISTS(SELECT 1 FROM engineer_session_bindings b WHERE b.project_path=p.path AND b.provider=c.source AND b.provider_session_id=c.raw_session_id)
 AND NOT EXISTS(SELECT 1 FROM engineer_session_successions x WHERE x.project_path=p.path AND x.provider=c.source AND x.session_id=c.raw_session_id)
 AND NOT EXISTS(SELECT 1 FROM owner_cards oc WHERE oc.project_path=p.path AND oc.provider=c.source AND oc.session_id=c.raw_session_id AND (oc.closed_at=0 OR oc.closed_at>=ps.last_event_at))
 AND NOT EXISTS(SELECT 1 FROM human_blocks WHERE project=p.path AND resolved=0)
 AND NOT EXISTS(SELECT 1 FROM control_operations WHERE project_path=p.path AND (status IN ('proposed','waiting_for_confirmation','running') OR (status='canceled' AND completed_at>=ps.last_event_at)))
 AND NOT EXISTS(SELECT 1 FROM agent_tasks t WHERE t.workspace_path=p.path OR (t.origin_project_path=p.path AND t.origin_session_id=c.raw_session_id AND t.status='active'))
 AND NOT EXISTS(SELECT 1 FROM engineer_dispatches d WHERE d.caller_project_path=p.path AND d.caller_session_id=c.raw_session_id AND d.reply_state IN ('awaiting','ready'))
 AND NOT EXISTS(SELECT 1 FROM engineer_messages m WHERE m.project_path=p.path AND m.id<>coalesce(f.message_id,'') AND m.state IN ('queued','delivering') AND (m.target_session_id='' OR m.target_session_id=c.raw_session_id))
 AND NOT EXISTS(SELECT 1 FROM manager_schedules s WHERE s.project_path=p.path AND s.state='active' AND json_extract(s.spec,'$.session_id')=c.raw_session_id)
 AND NOT EXISTS(SELECT 1 FROM project_briefs b WHERE b.checkout_path=p.path AND json_extract(b.payload,'$.SessionID')=c.raw_session_id AND json_extract(b.payload,'$.Provider')=c.source
 AND ((b.recorded_at/1000000000>=ps.last_event_at-300 AND json_extract(b.payload,'$.Text.next_state') IN ('paused','finished')) OR unixepoch(json_extract(b.payload,'$.Text.retry_at'))>:now))
`

func deskFilter() string { return deskCandidates + " AND " + projectSummaryVisibilityConditions(false) }
func deskTimes(now time.Time) []any {
	return []any{sql.Named("now", now.Unix()), sql.Named("cutoff", now.Add(-3*time.Minute).Unix())}
}

// This runs in the background mailbox poll. Usually no new classification
// has become due. The incident's primary key also identifies its one wake.
func (s *Store) QueueDeskFollowUps(ctx context.Context, now time.Time) error {
	// Avoid taking a write lock every second when a guard is suppressing a reminder.
	last := s.lastDeskPoll.Load()
	if (last > 0 && now.Unix() >= last && now.Unix()-last < 15) || !s.lastDeskPoll.CompareAndSwap(last, now.Unix()) {
		return nil
	}
	var ready bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM desk_followups f LEFT JOIN engineer_messages m ON m.id=f.message_id
 WHERE f.kind IN ('owner','continue') AND m.id IS NULL AND f.since<=? AND f.since>=?)`, now.Add(-3*time.Minute).Unix(), now.Add(-24*time.Hour).Unix()).Scan(&ready)
	if err != nil || !ready {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO engineer_messages(id,operation_id,project_path,provider,session_mode,requested_target_session_id,target_session_id,prompt,state,created_at,updated_at,expires_at)
 SELECT f.message_id,'desk-check:'||f.message_id,p.path,c.source,'resume_or_new',c.raw_session_id,c.raw_session_id,
 CASE f.kind WHEN 'owner' THEN 'The previous turn appears to need a person, with no open question on the desk.' ELSE 'The previous turn appears to have unfinished work with no scheduled continuation.' END ||
 ' Recheck the latest state. Continue only previously authorized work, post the missing owner_card or record a real dated trigger in the brief. Respect stops and holds. If finished or deliberately paused, say so and stop. No new permissions or external actions.',
 'queued',:now,:now,:now+120`+deskFilter()+`
 AND f.kind IN ('owner','continue') AND f.since>=:now-86400 AND wake.id IS NULL
 AND c.source IN ('codex','claude_code','opencode','lcagent') ORDER BY f.since LIMIT 5 ON CONFLICT(id) DO NOTHING`, deskTimes(now)...)
	return err
}

func (s *Store) ValidateDeskFollowUp(ctx context.Context, m control.EngineerMessage, now time.Time) error {
	args := append(deskTimes(now), sql.Named("id", m.ID), sql.Named("project", m.ProjectPath), sql.Named("target", m.TargetSessionID), sql.Named("provider", string(m.Provider)))
	var ok bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 "+deskFilter()+`
 AND f.kind IN ('owner','continue') AND wake.id=:id AND wake.state='delivering' AND wake.expires_at>:now
 AND c.project_path=:project AND c.source=:provider AND c.raw_session_id=:target
 AND ps.last_event_at<=wake.created_at AND wake.attempt_count=1 AND wake.submission_uncertain=0)`, args...).Scan(&ok)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("desk follow-up no longer matches an idle unresolved turn")
	}
	return nil
}

func (s *Store) DeskStalls(ctx context.Context, now time.Time) ([]DeskStall, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.path,c.source,c.raw_session_id,coalesce(f.kind,c.category),coalesce(f.message_id,c.session_id),coalesce(f.since,ps.last_event_at)`+deskFilter()+`
 AND ((f.kind IN ('owner','continue') AND (wake.state='failed' OR wake.delivered_at<=:cutoff OR (wake.id IS NULL AND f.since<=:now-300)))
 OR (f.session_id IS NULL AND c.category IN ('waiting_for_user','needs_follow_up') AND ps.last_event_at>=:now-172800))
 ORDER BY 6,1`, deskTimes(now)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeskStall
	for rows.Next() {
		var item DeskStall
		var since int64
		if err := rows.Scan(&item.Project, &item.Provider, &item.Session, &item.Kind, &item.ID, &since); err != nil {
			return nil, err
		}
		item.Since = unixTime(since)
		out = append(out, item)
	}
	return out, rows.Err()
}
