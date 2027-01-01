package store

import (
	"context"
	"time"
)

// Desk projections expose neither the duty nor provider errors. A new probe
// or a queued check is not evidence that a failed delivery recovered.
type ManagerScheduleAlert struct {
	ID, Project, Role, Outcome string
	Slot                       time.Time
}

func (s *Store) ManagerScheduleAlerts(ctx context.Context) ([]ManagerScheduleAlert, error) {
	rows, err := s.db.QueryContext(ctx, `
	SELECT s.id,s.project_path,s.role,
	 CASE WHEN s.state='invalidated' AND coalesce(m.submission_uncertain,0)=0 THEN 0 ELSE r.slot END,
	 CASE WHEN m.state='failed' AND m.submission_uncertain=1 THEN 'uncertain'
	      WHEN s.state='invalidated' THEN 'invalidated'
	      WHEN r.outcome='invalidated' THEN 'missed'
	      WHEN r.outcome='queued' THEN m.state ELSE r.outcome END
	FROM manager_schedules s JOIN projects p ON p.path=s.project_path
	LEFT JOIN manager_schedule_runs r ON r.schedule_id=s.id AND r.slot=(
	 SELECT x.slot FROM manager_schedule_runs x LEFT JOIN engineer_messages msg ON msg.id=x.message_id
	 WHERE x.schedule_id=s.id AND (x.outcome IN ('missed','invalidated') OR msg.state IN ('failed','delivered'))
	 ORDER BY x.slot DESC LIMIT 1)
	LEFT JOIN engineer_messages m ON m.id=r.message_id
	WHERE s.state IN ('active','invalidated','expired') AND (s.state='invalidated' OR r.outcome IN ('missed','invalidated') OR m.state='failed')
	AND NOT EXISTS (SELECT 1 FROM manager_schedules newer WHERE newer.project_path=s.project_path AND newer.rowid>s.rowid)
	AND `+projectSummaryVisibilityConditions(false)+` AND p.worktree_private=0 AND NOT EXISTS (
	  SELECT 1 FROM category_assignments a JOIN project_categories c ON c.id=a.category_id
	  WHERE a.resource_kind='project' AND a.resource_id=p.path AND c.private=1)
	ORDER BY s.project_path`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var alerts []ManagerScheduleAlert
	for rows.Next() {
		var alert ManagerScheduleAlert
		var slot int64
		if err := rows.Scan(&alert.ID, &alert.Project, &alert.Role, &slot, &alert.Outcome); err != nil {
			return nil, err
		}
		alert.Slot = unixTime(slot)
		alerts = append(alerts, alert)
	}
	return alerts, rows.Err()
}
