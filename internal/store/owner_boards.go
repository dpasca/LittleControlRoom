package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/ownerboard"
)

type OwnerBoardObservation struct {
	Cards         []ownerboard.Card
	LastCheckedAt time.Time
	LastSeenAt    time.Time
	Problem       string
}

func (s *Store) GetOwnerBoardObservation(ctx context.Context, id, sourceKey string) (OwnerBoardObservation, error) {
	var observation OwnerBoardObservation
	var checkedAt, seenAt int64
	var cards []byte
	err := s.db.QueryRowContext(ctx, `
		SELECT last_checked_at, last_seen_at, problem, cards_json
		FROM owner_board_observations WHERE board_id = ? AND source_key = ?`, id, sourceKey).
		Scan(&checkedAt, &seenAt, &observation.Problem, &cards)
	if errors.Is(err, sql.ErrNoRows) {
		return observation, nil
	}
	if err != nil {
		return observation, err
	}
	observation.LastCheckedAt, observation.LastSeenAt = unixTime(checkedAt).UTC(), unixTime(seenAt).UTC()
	return observation, json.Unmarshal(cards, &observation.Cards)
}

func (s *Store) SaveOwnerBoardObservation(ctx context.Context, id, sourceKey string, observation OwnerBoardObservation) error {
	cards, err := json.Marshal(observation.Cards)
	if err != nil {
		return err
	}
	var seenAt int64
	if !observation.LastSeenAt.IsZero() {
		seenAt = observation.LastSeenAt.Unix()
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO owner_board_observations (board_id, source_key, last_checked_at, last_seen_at, problem, cards_json)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (board_id) DO UPDATE SET
			source_key = excluded.source_key,
			last_checked_at = excluded.last_checked_at,
			last_seen_at = excluded.last_seen_at,
			problem = excluded.problem,
			cards_json = excluded.cards_json
		WHERE owner_board_observations.last_checked_at <= excluded.last_checked_at`,
		id, sourceKey, observation.LastCheckedAt.Unix(), seenAt, observation.Problem, cards)
	return err
}

// OwnerBoardWatch finds the registered watch, including one whose outbox
// needs attention. A stopped registration remains available for receipts.
func (s *Store) OwnerBoardWatch(ctx context.Context, path, id string) (control.BoardWatch, error) {
	watch, err := scanBoardWatch(s.db.QueryRowContext(ctx, boardWatchSelect+`
		WHERE project_path = ? AND board_id = ? AND state IN ('active', 'attention')`, path, id))
	if errors.Is(err, sql.ErrNoRows) {
		return control.BoardWatch{}, nil
	}
	return watch, err
}

const ownerBoardReceiptSelection = `WHERE e.item_id <> '' AND e.watch_id IN (
		SELECT id FROM board_watches WHERE project_path = ? AND board_id = ?
	) ORDER BY CASE WHEN e.state IN ('pending', 'queued', 'expired') THEN 0 ELSE 1 END,
		e.ingested_at DESC, e.event_id DESC LIMIT 20`

// ListOwnerBoardReceipts includes previous watch registrations for the same
// board so rebinding a director does not erase the review history.
func (s *Store) ListOwnerBoardReceipts(ctx context.Context, path, id string) ([]control.BoardWatchEventStatus, error) {
	return s.listBoardWatchEventStatuses(ctx, ownerBoardReceiptSelection, path, id)
}
