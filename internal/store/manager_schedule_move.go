package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

var errScheduleChanged = errors.New("schedule or conversation changed. Refresh engineer.wakeup_list before proposing a move")

func (s *Store) PreviewManagerScheduleMove(ctx context.Context, in control.ManagerScheduleMoveInput, now time.Time) (control.ManagerScheduleMoveReview, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.ManagerScheduleMoveReview{}, err
	}
	defer tx.Rollback()
	review, _, err := checkManagerMove(ctx, tx, in, now)
	return review, err
}

// Keep the original schedule and occurrence namespace, including the approval
// horizon and any incident cooldowns. Only future slots can change target.
func (s *Store) MoveManagerSchedule(ctx context.Context, in control.ManagerScheduleMoveInput, now time.Time) error {
	if in.RequestID == "" || in.Review == nil {
		return errScheduleChanged
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id, from, to string
	err = tx.QueryRowContext(ctx, "SELECT schedule_id,from_session_id,session_id FROM manager_schedule_moves WHERE operation_id=?", in.RequestID).Scan(&id, &from, &to)
	if err == nil {
		if id != in.ID || from != in.FromSessionID || to != in.SessionID {
			return errScheduleChanged
		}
		return nil // A recovered operation must never undo a later move or stop.
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	review, next, err := checkManagerMove(ctx, tx, in, now)
	if err != nil {
		return err
	}
	if review != *in.Review {
		return errScheduleChanged
	}
	spec := review.Spec
	spec.SessionID = in.SessionID
	raw, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO manager_schedule_moves(operation_id,schedule_id,from_session_id,session_id,moved_at)
	 VALUES(?,?,?,?,?)`, in.RequestID, in.ID, in.FromSessionID, in.SessionID, now.Unix()); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE manager_schedules SET spec=?,state='active',next_at=? WHERE id=?", string(raw), next.Unix(), in.ID); err != nil {
		return err
	}
	return tx.Commit()
}

func checkManagerMove(ctx context.Context, tx *sql.Tx, in control.ManagerScheduleMoveInput, now time.Time) (control.ManagerScheduleMoveReview, time.Time, error) {
	var review control.ManagerScheduleMoveReview
	var next time.Time
	item, err := scanManagerSchedule(tx.QueryRowContext(ctx, managerScheduleSelect+" WHERE id=?", in.ID))
	if err != nil {
		return review, next, err
	}
	if item.Provider != in.Provider || item.SessionID != in.FromSessionID || item.SessionID == in.SessionID ||
		!now.Before(item.Expires) || (item.State != "active" && item.State != "invalidated") {
		return review, next, errScheduleChanged
	}
	source := EngineerSessionRef{ProjectPath: item.ProjectPath, Provider: model.SessionSource(item.Provider), SessionID: item.SessionID}
	target, pending, err := resolveEngineerSuccessorQuery(ctx, tx, source)
	if err != nil {
		return review, next, err
	}
	// A handoff invalidates the old binding even before the next tick is due.
	// Only its completed, same-project successor can recover that schedule.
	if pending || target.ProjectPath != item.ProjectPath || target.Provider != source.Provider ||
		(target.SessionID != source.SessionID && target.SessionID != in.SessionID) ||
		(item.State == "invalidated" && target.SessionID != in.SessionID) {
		return review, next, errScheduleChanged
	}
	var superseded, busy bool
	err = tx.QueryRowContext(ctx, `SELECT
	 EXISTS(SELECT 1 FROM manager_schedules newer WHERE newer.project_path=? AND newer.rowid>(SELECT rowid FROM manager_schedules WHERE id=?)),
	 EXISTS(SELECT 1 FROM manager_schedule_runs r JOIN engineer_messages m ON m.id=r.message_id WHERE r.schedule_id=? AND m.state IN ('queued','delivering')),
	 coalesce((SELECT operation_id FROM manager_schedule_moves WHERE schedule_id=? ORDER BY sequence DESC LIMIT 1),'')`,
		item.ProjectPath, in.ID, in.ID, in.ID).Scan(&superseded, &busy, &review.PreviousMove)
	if err != nil {
		return review, next, err
	}
	if superseded {
		return review, next, errScheduleChanged
	}
	if busy || (item.State == "active" && !item.Next.After(now)) {
		return review, next, errors.New("check due or in flight. Wait for its delivery outcome before moving")
	}
	spec := item.ManagerScheduleInput
	spec.SessionID = in.SessionID
	if _, err = verifyManagerSchedule(ctx, tx, spec, now); err != nil {
		return review, next, err
	}
	next = item.Next
	if item.State == "invalidated" && (!next.After(now) || item.PressureWatch != "") {
		next = control.NextManagerSlot(spec, now)
	}
	if next.IsZero() || !next.Before(item.Expires) {
		return review, next, errors.New("no future check remains before expiry")
	}
	review.Spec = item.ManagerScheduleInput
	review.State = item.State
	if target.SessionID != source.SessionID {
		// A tick can mark a completed handoff invalidated while the operator
		// reviews the same successor. That bookkeeping does not change scope.
		review.State = "handed off"
	}
	review.ExpiresAt = item.Expires.Unix()
	return review, next, nil
}
