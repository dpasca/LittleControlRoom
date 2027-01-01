package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"lcroom/internal/control"
	"lcroom/internal/hostwatch"
)

var errManagerScheduleBinding = errors.New("manager designation, visibility or exact session changed")
var errManagerOccurrenceMissed = errors.New("recurring check missed its delivery window")

const managerScheduleSelect = `SELECT id,spec,state,next_at,expires_at FROM manager_schedules`

func scanManagerSchedule(row interface{ Scan(...any) error }) (control.ManagerSchedule, error) {
	var s control.ManagerSchedule
	var spec string
	var next, expires int64
	if err := row.Scan(&s.ID, &spec, &s.State, &next, &expires); err != nil {
		return s, err
	}
	s.Next, s.Expires = unixTime(next), unixTime(expires)
	return s, json.Unmarshal([]byte(spec), &s.ManagerScheduleInput)
}

func verifyManagerSchedule(ctx context.Context, q collaborationQuerier, in control.ManagerScheduleInput, now time.Time) (time.Time, error) {
	if in.PressureWatch == control.WatchHostIncidents && in.Role != "resource_manager" {
		return time.Time{}, errManagerScheduleBinding
	}
	var expires int64
	err := q.QueryRowContext(ctx, `
		SELECT r.expires_at FROM responsibilities r JOIN projects p ON p.path=r.project_path
		WHERE r.role=? AND r.project_path=? AND r.revision=? AND r.revoked_at=0 AND r.expires_at>?
		  AND p.present_on_disk=1 AND `+projectSummaryVisibilityConditions(false)+`
		  AND p.worktree_kind<>'linked' AND p.worktree_private=0
		  AND NOT EXISTS (SELECT 1 FROM category_assignments a JOIN project_categories c ON c.id=a.category_id
		    WHERE a.resource_kind='project' AND a.resource_id=p.path AND c.private=1)
		  AND EXISTS (SELECT 1 FROM engineer_session_bindings b
		    WHERE b.project_path=p.path AND b.provider=? AND b.provider_session_id=?)
		  AND NOT EXISTS (SELECT 1 FROM engineer_session_successions x
		    WHERE x.project_path=p.path AND x.provider=? AND x.session_id=?)`,
		in.Role, in.ProjectPath, in.Revision, now.Unix(), in.Provider, in.SessionID, in.Provider, in.SessionID).Scan(&expires)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, errManagerScheduleBinding
	}
	return unixTime(expires), err
}

func (s *Store) ValidateManagerScheduleTarget(ctx context.Context, input control.ManagerScheduleInput, now time.Time) error {
	if _, err := verifyManagerSchedule(ctx, s.db, input, now); err != nil {
		return err
	}
	var conflict bool
	if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM manager_schedules WHERE project_path=? AND state='active' AND id<>?)", input.ProjectPath, input.RequestID).Scan(&conflict); err != nil {
		return err
	}
	if conflict {
		return errors.New("an active check already exists here. Use engineer.wakeup_list and responsibility.schedule_move to change its conversation")
	}
	return nil
}

func (s *Store) CreateManagerSchedule(ctx context.Context, id string, input control.ManagerScheduleInput, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	spec, err := json.Marshal(input)
	if err != nil {
		return err
	}
	var saved string
	err = tx.QueryRowContext(ctx, "SELECT spec FROM manager_schedules WHERE id=?", id).Scan(&saved)
	if err == nil {
		if saved != string(spec) {
			return errors.New("operation already recorded a different schedule")
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	roleEnd, err := verifyManagerSchedule(ctx, tx, input, now)
	if err != nil {
		return err
	}
	loc, err := time.LoadLocation(input.Timezone)
	if err != nil {
		return err
	}
	expires := now.In(loc).AddDate(0, 0, input.Days)
	if roleEnd.Before(expires) {
		expires = roleEnd
	}
	next := control.NextManagerSlot(input, now)
	if input.PressureWatch != "" {
		next = now.UTC().Truncate(time.Second)
	}
	if id == "" || next.IsZero() || !next.Before(expires) {
		return errors.New("no daily occurrence fits within the approval and designation")
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO manager_schedules(id,role,project_path,spec,state,next_at,expires_at)
	VALUES(?,?,?,?,'active',?,?)`, id, input.Role, input.ProjectPath, string(spec), next.Unix(), expires.Unix())
	if err != nil {
		return fmt.Errorf("create manager schedule (one active schedule per project): %w", err)
	}
	return tx.Commit()
}

func (s *Store) StopManagerSchedule(ctx context.Context, id, action string) error {
	state := "paused"
	if action == "cancel" {
		state = "canceled"
	} else if action != "pause" {
		return errors.New("unsupported schedule action")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(ctx, `UPDATE manager_schedules SET state=? WHERE id=? AND
	 (state IN ('active','paused') OR (?='canceled' AND state IN ('invalidated','expired')))`, state, id, state)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return errors.New("schedule is unavailable or already ended")
	}
	if err := cancelInactiveManagerOccurrences(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func cancelInactiveManagerOccurrences(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `UPDATE engineer_messages SET state='failed',
	 last_error='Recurring manager schedule ended', updated_at=?
	 WHERE state='queued' AND id IN (
	  SELECT r.message_id FROM manager_schedule_runs r JOIN manager_schedules s ON s.id=r.schedule_id
	  WHERE s.state<>'active' AND r.message_id<>'')`, time.Now().Unix())
	return err
}

// ManagerScheduleTick records the slot and enqueues its exact mailbox message
// in one transaction. Recovery never enqueues an occurrence outside its grace.
func (s *Store) ManagerScheduleTick(ctx context.Context, now time.Time, sample func(string) control.PressureSample) error {
	rows, err := s.db.QueryContext(ctx, managerScheduleSelect+` WHERE state='active'
	 AND (next_at<=? OR expires_at<=? OR NOT EXISTS (
	  SELECT 1 FROM responsibilities r WHERE r.role=manager_schedules.role
	  AND r.project_path=manager_schedules.project_path AND r.revoked_at=0 AND r.expires_at>?
	  AND r.revision=json_extract(manager_schedules.spec,'$.revision')) OR EXISTS (
	  SELECT 1 FROM engineer_session_successions x WHERE x.project_path=manager_schedules.project_path
	  AND x.provider=json_extract(manager_schedules.spec,'$.provider')
	  AND x.session_id=json_extract(manager_schedules.spec,'$.session_id')))
	 ORDER BY next_at,id LIMIT 50`, now.Unix(), now.Unix(), now.Unix())
	if err != nil {
		return err
	}
	var schedules []control.ManagerSchedule
	for rows.Next() {
		item, err := scanManagerSchedule(rows)
		if err != nil {
			rows.Close()
			return err
		}
		schedules = append(schedules, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, item := range schedules {
		// Sample outside the write transaction and only when a watch is due.
		pressure := control.PressureSample{Incomplete: true}
		if item.PressureWatch != "" && !item.Next.After(now) && now.Before(item.Expires) && sample != nil {
			pressure = sample(item.PressureWatch)
		}
		err = errors.Join(err, s.tickManagerSchedule(ctx, item.ID, now, pressure))
	}
	return err
}

func (s *Store) tickManagerSchedule(ctx context.Context, id string, now time.Time, pressure control.PressureSample) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	item, err := scanManagerSchedule(tx.QueryRowContext(ctx, managerScheduleSelect+" WHERE id=?", id))
	if err != nil {
		return err
	}
	if item.State != "active" {
		return nil
	}
	state := "active"
	if _, err := verifyManagerSchedule(ctx, tx, item.ManagerScheduleInput, now); err != nil {
		if !errors.Is(err, errManagerScheduleBinding) {
			return err
		}
		state = "invalidated"
	}
	var pending bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (
	 SELECT 1 FROM manager_schedule_runs r JOIN engineer_messages m ON m.id=r.message_id
	 WHERE r.schedule_id=? AND m.state IN ('queued','delivering'))`, id).Scan(&pending)
	if err != nil {
		return err
	}
	// A watch observes current conditions once after sleep. Never reconstruct
	// historical measurements or send a backlog of alerts.
	watchOutcome := ""
	var alerts []hostwatch.Incident
	if item.PressureWatch != "" && !item.Next.After(now) && now.Before(item.Expires) && state == "active" {
		item.Next = now.UTC().Truncate(time.Second)
		hasHost := item.PressureWatch == control.WatchHostIncidents && pressure.Host != nil && pressure.Host.Fresh(now)
		if hasHost {
			alerts, err = newHostAlerts(ctx, tx, id, *pressure.Host)
			if err != nil {
				return err
			}
		}
		watchOutcome, err = pressureOutcome(ctx, tx, id, now, pressure)
		if err != nil {
			return err
		}
		if len(alerts) > 0 {
			watchOutcome = ""
		} else if hasHost && watchOutcome == "clear" && len(pressure.Host.Incidents()) > 0 {
			watchOutcome = "incident_active"
		}
	}
	if item.PressureWatch != "" && (state != "active" || !now.Before(item.Expires)) {
		item.Next = item.Expires
	}
	for slot := item.Next; !slot.IsZero() && slot.Before(item.Expires) && !slot.After(now); slot = item.Next {
		item.Next = control.NextManagerSlot(item.ManagerScheduleInput, slot)
		outcome, messageID := "missed", ""
		if watchOutcome != "" {
			outcome = watchOutcome
		} else if state == "invalidated" {
			outcome = "invalidated"
		} else if !pending && now.Before(item.Expires) && now.Before(slot.Add(control.ManagerScheduleGrace)) {
			messageID, err = control.NewEngineerMessageID()
			if err != nil {
				return err
			}
			outcome = "queued"
			pending = true
			operation := control.ManagerOccurrenceOperation(id, slot)
			prompt := managerCheckPrompt(item)
			if item.Role == control.IntegrationManagerRole && item.PressureWatch == "" {
				if err := snapshotIntegrationReview(ctx, tx, id, messageID, slot); err != nil {
					return err
				}
			}
			for _, alert := range alerts {
				if _, err = tx.ExecContext(ctx, "INSERT INTO manager_host_alerts(schedule_id,incident,message_id,detail) VALUES(?,?,?,?)", id, alert.Key, messageID, alert.Detail); err != nil {
					return err
				}
				prompt += alertLine(alert.Detail)
			}
			deadline := slot.Add(control.ManagerScheduleGrace)
			if item.Expires.Before(deadline) {
				deadline = item.Expires
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO engineer_messages
			 (id,operation_id,project_path,provider,session_mode,requested_target_session_id,target_session_id,prompt,state,created_at,updated_at,deliver_at,expires_at)
			 VALUES(?,?,?,?,'resume_or_new',?,?,?,'queued',?,?,?,?)`,
				messageID, operation, item.ProjectPath, item.Provider, item.SessionID, item.SessionID, prompt, now.Unix(), now.Unix(), slot.Unix(), deadline.Unix())
			if err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO manager_schedule_runs(schedule_id,slot,outcome,message_id) VALUES(?,?,?,?)`, id, slot.Unix(), outcome, messageID); err != nil {
			return err
		}
	}
	if state == "active" && !now.Before(item.Expires) {
		state = "expired"
	}
	_, err = tx.ExecContext(ctx, "UPDATE manager_schedules SET state=?,next_at=? WHERE id=?", state, unixOrZero(item.Next), id)
	if err != nil {
		return err
	}
	if state != "active" {
		if err := cancelInactiveManagerOccurrences(ctx, tx); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Retain the latest probe and every delivery receipt. The daily cap counts
// attempted deliveries, including failed and uncertain submissions.
func pressureOutcome(ctx context.Context, tx *sql.Tx, id string, now time.Time, sample control.PressureSample) (string, error) {
	if _, err := tx.ExecContext(ctx, "DELETE FROM manager_schedule_runs WHERE schedule_id=? AND outcome IN ('clear','incomplete','pressure_limited','incident_active')", id); err != nil {
		return "", err
	}
	if !sample.Alert {
		if sample.Incomplete {
			return "incomplete", nil
		}
		return "clear", nil
	}
	var recent bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM manager_schedule_runs WHERE schedule_id=? AND message_id<>'' AND slot>?)", id, now.Add(-24*time.Hour).Unix()).Scan(&recent)
	if err != nil {
		return "", err
	}
	if recent {
		return "pressure_limited", nil
	}
	return "", nil
}

func managerCheckPrompt(item control.ManagerSchedule) string {
	reason := ""
	if item.PressureWatch != "" {
		reason = "A resource pressure alert triggered this check. Verify current readings and report any unavailable sources. "
	}

	return reason + "Operator-approved scheduled check. Perform only the read-only duty below. Report what was checked and any blocker. This wake grants no command, file, or tool approvals. Do not modify repositories or settings, publish, or start other work.\n\n" + item.Duty
}

func (s *Store) ValidateManagerOccurrence(ctx context.Context, m control.EngineerMessage, now time.Time) error {
	if !control.IsManagerOccurrence(m.OperationID) {
		return nil
	}
	if m.SubmissionUncertain || !now.Before(m.ExpiresAt) {
		return errors.New("recurring check is expired or submission is uncertain; it will not be retried")
	}
	var id string
	err := s.db.QueryRowContext(ctx, `SELECT r.schedule_id FROM manager_schedule_runs r
	 JOIN engineer_messages m ON m.id=r.message_id
	 WHERE m.id=? AND m.state='delivering' AND m.submission_uncertain=0`, m.ID).Scan(&id)
	if err != nil {
		return err
	}
	item, err := scanManagerSchedule(s.db.QueryRowContext(ctx, managerScheduleSelect+" WHERE id=?", id))
	if err != nil {
		return err
	}
	prompt := managerCheckPrompt(item)
	if item.PressureWatch == control.WatchHostIncidents {
		rows, err := s.db.QueryContext(ctx, "SELECT detail FROM manager_host_alerts WHERE schedule_id=? AND message_id=? ORDER BY incident", id, m.ID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var detail string
			if err := rows.Scan(&detail); err != nil {
				return err
			}
			prompt += alertLine(detail)
		}
		if err := rows.Err(); err != nil {
			return err
		}
	}
	if item.State != "active" || !now.Before(item.Expires) || item.ProjectPath != m.ProjectPath || item.Provider != m.Provider ||
		item.Role != m.ManagerRole || item.AutoResume != m.ManagerAutoResume || m.Prompt != prompt ||
		m.EngineerModelSelection != (control.EngineerModelSelection{}) || m.Unattended != nil ||
		m.SessionMode != control.SessionModeResumeOrNew || m.FollowCurrentSession || m.Reveal ||
		item.SessionID != m.TargetSessionID || m.OperationID != control.ManagerOccurrenceOperation(id, m.DeliverAt) {
		return errors.New("recurring manager check no longer matches its active approval")
	}
	_, err = verifyManagerSchedule(ctx, s.db, item.ManagerScheduleInput, now)
	return err
}

func (s *Store) PauseManagerSchedulesForSession(ctx context.Context, project, session string) error {
	if strings.TrimSpace(session) == "" {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `UPDATE manager_schedules SET state='paused'
	 WHERE state='active' AND project_path=? AND json_extract(spec,'$.session_id')=?`, project, session)
	if err != nil {
		return err
	}
	if err := cancelInactiveManagerOccurrences(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) ManagerSchedule(ctx context.Context, id string) (control.ManagerSchedule, error) {
	return scanManagerSchedule(s.db.QueryRowContext(ctx, managerScheduleSelect+" WHERE id=?", id))
}

func (s *Store) ListManagerSchedules(ctx context.Context, project string) ([]control.ManagerSchedule, error) {
	rows, err := s.db.QueryContext(ctx, managerScheduleSelect+` WHERE (?='' OR project_path=?)
	 AND EXISTS (SELECT 1 FROM projects p WHERE p.path=manager_schedules.project_path
	 AND `+projectSummaryVisibilityConditions(false)+` AND p.worktree_private=0 AND NOT EXISTS (
	  SELECT 1 FROM category_assignments a JOIN project_categories c ON c.id=a.category_id
	  WHERE a.resource_kind='project' AND a.resource_id=p.path AND c.private=1))
	 ORDER BY CASE WHEN state='active' THEN 0 ELSE 1 END,next_at DESC,id LIMIT 50`, project, project)
	if err != nil {
		return nil, err
	}
	var items []control.ManagerSchedule
	for rows.Next() {
		item, err := scanManagerSchedule(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, item)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	for i := range items {
		item := &items[i]
		if item.State != "active" || !item.Next.Before(item.Expires) {
			item.Next = time.Time{}
		} else if loc, err := time.LoadLocation(item.Timezone); err == nil {
			item.Next = item.Next.In(loc)
		}
		rows, err := s.db.QueryContext(ctx, `
		 SELECT r.slot, r.message_id, CASE
		   WHEN r.outcome<>'queued' THEN r.outcome
		   ELSE coalesce(m.state,r.outcome) END outcome
		 FROM manager_schedule_runs r LEFT JOIN engineer_messages m ON m.id=r.message_id
		 WHERE r.schedule_id=? ORDER BY r.slot DESC`, item.ID)
		if err != nil {
			return nil, err
		}
		var lastMessage string
		for rows.Next() {
			var slot int64
			var outcome, message string
			if err := rows.Scan(&slot, &message, &outcome); err != nil {
				rows.Close()
				return nil, err
			}
			if item.LastAt.IsZero() {
				lastMessage = message
				item.LastAt, item.LastOutcome = unixTime(slot), outcome
			}
			switch outcome {
			case "missed":
				item.Missed++
			case "failed", "invalidated":
				item.Failed++
			}
			if len(item.RecentRuns) < 7 {
				item.RecentRuns = append(item.RecentRuns, control.ManagerScheduleRun{Slot: unixTime(slot), Outcome: outcome})
			}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, err
		}
		if item.Role == control.IntegrationManagerRole && item.LastOutcome == "delivered" {
			checklist, err := loadIntegrationReview(ctx, s.db, lastMessage)
			if err == nil {
				item.Review = checklist.coverage()
			} else if !errors.Is(err, sql.ErrNoRows) {
				return nil, err
			}
		}
	}
	return items, nil
}

// ManagerScheduleTargets lists only host-bound conversations. The operator
// chooses one identity, and CreateManagerSchedule checks it again at commit.
func (s *Store) ManagerScheduleTargets(ctx context.Context, path string) ([]EngineerSessionRef, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT b.provider,b.provider_session_id
		FROM engineer_session_bindings b
		WHERE b.project_path=? AND b.provider_session_id<>''
		AND NOT EXISTS (SELECT 1 FROM engineer_session_successions x WHERE
			x.project_path=b.project_path AND x.provider=b.provider AND x.session_id=b.provider_session_id)
		GROUP BY b.provider,b.provider_session_id ORDER BY max(b.rowid) DESC LIMIT 50`, path)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var targets []EngineerSessionRef
	for rows.Next() {
		r := EngineerSessionRef{ProjectPath: path}
		if err := rows.Scan(&r.Provider, &r.SessionID); err != nil {
			return nil, err
		}
		provider := control.Provider(r.Provider)
		if provider == "" || provider == control.ProviderAuto || control.NormalizeProvider(string(provider)) != provider {
			continue
		}
		if len(r.SessionID) <= 250 && strings.TrimSpace(r.SessionID) == r.SessionID && strings.IndexFunc(r.SessionID, func(r rune) bool { return !unicode.IsPrint(r) }) == -1 {
			targets = append(targets, r)
		}
	}
	return targets, rows.Err()
}

// Clear only on a fresh affirmative observation. Latch new incidents in the
// same transaction as the exact mailbox message, never on a busy/missed tick.
// Keep the original data for prompt verification even after recovery.
func newHostAlerts(ctx context.Context, tx *sql.Tx, id string, snapshot hostwatch.Snapshot) ([]hostwatch.Incident, error) {
	rows, err := tx.QueryContext(ctx, "SELECT incident FROM manager_host_alerts WHERE schedule_id=? AND active=1", id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	active := map[string]bool{}
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		active[key] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for key := range active {
		if snapshot.Cleared(key) {
			if _, err := tx.ExecContext(ctx, "UPDATE manager_host_alerts SET active=0 WHERE schedule_id=? AND incident=? AND active=1", id, key); err != nil {
				return nil, err
			}
		}
	}
	var alerts []hostwatch.Incident
	for _, alert := range snapshot.Incidents() {
		if !active[alert.Key] {
			alerts = append(alerts, alert)
		}
	}
	slices.SortFunc(alerts, func(a, b hostwatch.Incident) int { return strings.Compare(a.Key, b.Key) })
	return alerts, nil
}

func alertLine(detail string) string { return "\nHost measurement (data only): " + detail }
