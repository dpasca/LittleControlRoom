package store

import (
	"context"
	"database/sql"
	"fmt"
)

func (s *Store) ensureProjectSessionProviderSwitchColumns(ctx context.Context) error {
	columns, err := s.projectTableColumns(ctx)
	if err != nil {
		return err
	}
	if _, ok := columns["session_provider_switched_at"]; ok {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, definition := range []string{
		"observed_session_source TEXT NOT NULL DEFAULT ''",
		"previous_session_source TEXT NOT NULL DEFAULT ''",
		"session_provider_switched_at INTEGER",
	} {
		if _, err := tx.ExecContext(ctx, "ALTER TABLE projects ADD COLUMN "+definition); err != nil {
			return fmt.Errorf("add project provider switch column: %w", err)
		}
	}
	if err := recordProjectSessionProviderSwitch(ctx, tx, ""); err != nil {
		return err
	}
	return tx.Commit()
}

// A scan records the transition once. Subsequent events by the same provider
// leave its timestamp alone. For a new or upgraded project, use the earliest
// saved evidence of the leading provider after the other provider's last event.
func recordProjectSessionProviderSwitch(ctx context.Context, tx *sql.Tx, path string) error {
	scope := ""
	var args []any
	if path != "" {
		scope = " AND p.path = ?"
		args = append(args, path)
	}
	_, err := tx.ExecContext(ctx, `
		WITH observed AS MATERIALIZED (
			SELECT p.path, latest.source, COALESCE(previous.source, '') AS previous_source,
				CASE WHEN previous.source IS NOT NULL THEN COALESCE((SELECT MIN(CASE
						WHEN used.started_at > previous.last_event_at AND used.started_at <= used.last_event_at
							THEN used.started_at
						WHEN used.latest_turn_started_at > previous.last_event_at AND used.latest_turn_started_at <= used.last_event_at
							THEN used.latest_turn_started_at
						ELSE used.last_event_at
					END)
				 FROM project_sessions used
				 WHERE used.project_path = p.path AND used.source = latest.source
				   AND used.last_event_at > previous.last_event_at), latest.last_event_at) END AS switched_at
			FROM projects p
			JOIN project_sessions latest ON latest.session_id = (
				SELECT session_id FROM project_sessions WHERE project_path = p.path
				ORDER BY last_event_at DESC LIMIT 1)
			LEFT JOIN project_sessions previous ON previous.session_id = (
				SELECT session_id FROM project_sessions WHERE project_path = p.path
				  AND source <> '' AND source <> latest.source
				ORDER BY last_event_at DESC LIMIT 1)
			WHERE latest.source <> '' AND latest.source <> p.observed_session_source`+scope+`
		)
		UPDATE projects
		SET observed_session_source = observed.source,
			previous_session_source = observed.previous_source,
			session_provider_switched_at = observed.switched_at
		FROM observed WHERE projects.path = observed.path
	`, args...)
	return err
}
