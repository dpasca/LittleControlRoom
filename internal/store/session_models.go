package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"lcroom/internal/model"
)

// SessionModelPin uses exact identity. Older task delegations have an explicit
// selection of their own. An observed model alone never establishes a pin.
func (s *Store) SessionModelPin(ctx context.Context, path string, source model.SessionSource, id string) (model.AgentTaskModelSelection, error) {
	var selection model.AgentTaskModelSelection
	if id == "" {
		return selection, nil
	}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT selection FROM session_model_pins WHERE project_path=? AND provider=? AND session_id=?`, path, source, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.db.QueryRowContext(ctx, `SELECT model_selection_json FROM agent_tasks WHERE workspace_path=? AND provider=? AND session_id=? AND model_selection_json!='{}' ORDER BY updated_at DESC LIMIT 1`, path, source, id).Scan(&raw)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return selection, nil
	}
	if err != nil {
		return selection, err
	}
	if err = json.Unmarshal([]byte(raw), &selection); err != nil {
		return selection, err
	}
	if selection.Provider != source && selection.Model != "" {
		return selection, fmt.Errorf("saved model pin has incompatible provider")
	}
	return selection, nil
}

func (s *Store) SaveSessionModelPin(ctx context.Context, path string, source model.SessionSource, id string, value model.AgentTaskModelSelection) error {
	if path == "" || id == "" || source == "" || (value.Model != "" && value.Provider != source) {
		return fmt.Errorf("exact session identity required for model pin")
	}
	if value.Model == "" {
		_, err := s.db.ExecContext(ctx, `DELETE FROM session_model_pins WHERE project_path=? AND provider=? AND session_id=?`, path, source, id)
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO session_model_pins(project_path,provider,session_id,selection) VALUES (?,?,?,?)
 ON CONFLICT(project_path,provider,session_id) DO UPDATE SET selection=excluded.selection`, path, source, id, string(data))
	return err
}
