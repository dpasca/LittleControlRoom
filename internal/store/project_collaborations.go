package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

type collaborationQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func collaborationAllowed(ctx context.Context, q collaborationQuerier, op control.Operation) (bool, error) {
	pair, ok := control.CollaborationForOperation(op)
	if !ok {
		return false, nil
	}
	var allowed bool
	err := q.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM project_collaborations WHERE project_a = ? AND project_b = ?)`, pair.ProjectA, pair.ProjectB).Scan(&allowed)
	return allowed, err
}

func (s *Store) CollaborationAllowsOperation(ctx context.Context, op control.Operation) (bool, error) {
	return collaborationAllowed(ctx, s.db, op)
}

// ApproveProjectCollaboration is called only by the operator's host UI. Saving
// trust and approving this first message are atomic and cannot revive a terminal
// operation.
func (s *Store) ApproveProjectCollaboration(ctx context.Context, id string) (control.Operation, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.Operation{}, err
	}
	defer tx.Rollback()
	op, err := scanControlOperation(tx.QueryRowContext(ctx, controlOperationSelect+` WHERE id = ?`, id))
	if err != nil {
		return control.Operation{}, err
	}
	pair, ok := control.CollaborationForOperation(op)
	if !ok || op.Status != control.OperationWaitingForConfirmation {
		return control.Operation{}, errors.New("this request is no longer eligible for project collaboration")
	}
	now := time.Now().Unix()
	if err = saveMessagePair(ctx, tx, pair, now); err != nil {
		return control.Operation{}, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE control_operations SET status = ?, confirmed = 1, confirmation_by = ?, started_at = ?, updated_at = ? WHERE id = ?`, string(control.OperationRunning), control.ConfirmationProjectCollaboration, now, now, id); err != nil {
		return control.Operation{}, err
	}
	if err = tx.Commit(); err != nil {
		return control.Operation{}, err
	}
	return s.GetControlOperation(ctx, id)
}

// ConfirmProjectCollaboration rechecks current trust immediately before host
// execution. A revoked grant returns the message to ordinary confirmation.
func (s *Store) ConfirmProjectCollaboration(ctx context.Context, id string) (control.Operation, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.Operation{}, false, err
	}
	defer tx.Rollback()
	op, err := scanControlOperation(tx.QueryRowContext(ctx, controlOperationSelect+` WHERE id = ?`, id))
	if err != nil {
		return control.Operation{}, false, err
	}
	if op.Status != control.OperationWaitingForConfirmation {
		return op, false, nil
	}
	allowed, err := collaborationAllowed(ctx, tx, op)
	if err != nil {
		return control.Operation{}, false, err
	}
	if !allowed {
		return op, false, nil
	}
	now := time.Now().Unix()
	_, err = tx.ExecContext(ctx, `UPDATE control_operations SET status = ?, confirmed = 1, confirmation_by = ?, started_at = ?, updated_at = ? WHERE id = ?`, string(control.OperationRunning), control.ConfirmationProjectCollaboration, now, now, id)
	if err != nil {
		return control.Operation{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return control.Operation{}, false, err
	}
	op, err = s.GetControlOperation(ctx, id)
	return op, true, err
}

func (s *Store) ListProjectCollaborations(ctx context.Context, project string) ([]control.ProjectCollaboration, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project_a, project_b FROM project_collaborations WHERE project_a = ? OR project_b = ? ORDER BY project_a, project_b`, project, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var pairs []control.ProjectCollaboration
	for rows.Next() {
		var pair control.ProjectCollaboration
		if err := rows.Scan(&pair.ProjectA, &pair.ProjectB); err != nil {
			return nil, err
		}
		pairs = append(pairs, pair)
	}
	return pairs, rows.Err()
}

func (s *Store) RevokeProjectCollaboration(ctx context.Context, pair control.ProjectCollaboration) error {
	pair, ok := control.CollaborationPair(pair.ProjectA, pair.ProjectB)
	if !ok {
		return errors.New("invalid project pair")
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM project_collaborations WHERE project_a = ? AND project_b = ?`, pair.ProjectA, pair.ProjectB)
	return err
}

func saveMessagePair(ctx context.Context, tx *sql.Tx, pair control.ProjectCollaboration, now int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO project_collaborations(project_a, project_b, approved_at) VALUES (?, ?, ?) ON CONFLICT(project_a, project_b) DO NOTHING`, pair.ProjectA, pair.ProjectB, now)
	return err
}

// Batch grants are offered only for existing, visible checkouts. Control
// characters and noncanonical paths cannot be reviewed unambiguously.
func MessagePairCandidate(p model.ProjectSummary) bool {
	return p.PresentOnDisk && !p.Archived && !p.Forgotten && !p.WorktreePrivate && !p.CategoryPrivate && !p.WorktreeOwner.CategoryPrivate &&
		model.NormalizeProjectKind(p.Kind) == model.ProjectKindProject && filepath.IsAbs(p.Path) && filepath.Clean(p.Path) == p.Path &&
		strings.TrimSpace(p.Path) == p.Path && strings.IndexFunc(p.Path, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}

// SaveMessagePairs is host UI only. Recheck the entire selection in one
// transaction. Peers do not gain permission to message each other.
func (s *Store) SaveMessagePairs(ctx context.Context, project string, peers []string) error {
	if len(peers) == 0 || len(peers) > 12 {
		return errors.New("select 1–12 peers")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	seen := map[string]bool{}
	for _, path := range append([]string{project}, peers...) {
		p, err := scanSummaryRow(tx.QueryRowContext(ctx, projectSummaryBaseQuery()+projectSummaryVisibilityFilter(false)+" AND p.path=?", path))
		if err != nil || !MessagePairCandidate(p) || seen[path] {
			return errors.New("selection changed or is no longer eligible, reopen /collab")
		}
		seen[path] = true
		if path == project {
			continue
		}
		pair, ok := control.CollaborationPair(project, path)
		if !ok {
			return errors.New("invalid collaboration pair")
		}
		if err = saveMessagePair(ctx, tx, pair, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}
