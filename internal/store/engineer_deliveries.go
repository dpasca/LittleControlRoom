package store

import (
	"context"
	"time"

	"lcroom/internal/control"
)

// EngineerDeliveryStatus contains the durable state of an ordinary send.
// It includes requests awaiting approval, which do not have a mailbox row yet.
type EngineerDeliveryStatus struct {
	OperationID string
	MessageID   string
	Origin      string
	Destination string
	Provider    control.Provider
	Operation   control.OperationStatus
	State       control.EngineerMessageState
	Detail      string
	Deadline    time.Time
}

func (s *Store) ListEngineerDeliveryStatuses(ctx context.Context, limit int) ([]EngineerDeliveryStatus, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT o.id, COALESCE(m.id, ''), o.project_path,
			COALESCE(m.project_path, NULLIF(json_extract(o.args_json, '$.project_path'), ''),
				json_extract(o.args_json, '$.project_name'), ''),
			COALESCE(m.provider, json_extract(o.args_json, '$.provider'), ''),
			o.status, COALESCE(m.state, ''),
			COALESCE(NULLIF(json_extract(NULLIF(o.result_json, ''), '$.delivery.status'), ''),
				NULLIF(m.last_error, ''), o.error, ''),
			COALESCE(m.expires_at, 0)
		FROM control_operations o
		LEFT JOIN engineer_messages m ON m.operation_id = o.id
		WHERE o.capability = ? AND COALESCE(json_extract(o.args_json, '$.deliver_at'), '') = ''
		ORDER BY CASE WHEN o.status IN (?, ?, ?) THEN 0 ELSE 1 END, o.updated_at DESC, o.id DESC
		LIMIT ?
	`, control.CapabilityEngineerSendPrompt, control.OperationProposed,
		control.OperationWaitingForConfirmation, control.OperationRunning, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var deliveries []EngineerDeliveryStatus
	for rows.Next() {
		var delivery EngineerDeliveryStatus
		var deadline int64
		if err := rows.Scan(&delivery.OperationID, &delivery.MessageID, &delivery.Origin,
			&delivery.Destination, &delivery.Provider, &delivery.Operation, &delivery.State,
			&delivery.Detail, &deadline); err != nil {
			return nil, err
		}
		if deadline > 0 {
			delivery.Deadline = time.Unix(deadline, 0)
		}
		deliveries = append(deliveries, delivery)
	}
	return deliveries, rows.Err()
}
