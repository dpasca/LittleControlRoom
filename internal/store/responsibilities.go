package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"lcroom/internal/control"
)

const responsibilitySelect = `SELECT role, project_path, scope, audience, revision, designated_at, expires_at, revoked_at FROM responsibilities`

func scanResponsibility(row interface{ Scan(dest ...any) error }) (control.Responsibility, error) {
	var r control.Responsibility
	var audience string
	var designated, expires, revoked int64
	if err := row.Scan(&r.Role, &r.ProjectPath, &r.Scope, &audience, &r.Revision, &designated, &expires, &revoked); err != nil {
		return control.Responsibility{}, err
	}
	if err := json.Unmarshal([]byte(audience), &r.Audience); err != nil {
		return control.Responsibility{}, errors.New("stored responsibility audience is unreadable")
	}
	r.DesignatedAt, r.ExpiresAt, r.RevokedAt = unixTime(designated), unixTime(expires), unixTime(revoked)
	return r, nil
}

// DesignateResponsibility records an operator-confirmed designation only if
// the role is still exactly the expected prior designation: absent, or the
// same manager project and revision. The check and the write are one SQL
// statement, so a stale proposal cannot replace a newer designation. On a
// mismatch it returns control.ErrResponsibilityChanged and changes nothing.
func (s *Store) DesignateResponsibility(ctx context.Context, r control.Responsibility, expected control.ResponsibilityExpected) (control.Responsibility, error) {
	if s == nil || s.db == nil {
		return control.Responsibility{}, errors.New("store unavailable")
	}
	audience, err := control.NormalizeResponsibilityAudience(r.Audience)
	if err != nil || !control.ValidResponsibilityRole(r.Role) || strings.TrimSpace(r.ProjectPath) == "" || strings.TrimSpace(r.Scope) == "" ||
		r.DesignatedAt.IsZero() || !r.ExpiresAt.After(r.DesignatedAt) {
		return control.Responsibility{}, errors.New("invalid responsibility designation")
	}
	encodedAudience, err := json.Marshal(audience)
	if err != nil {
		return control.Responsibility{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.Responsibility{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var changed int64
	switch expected.State {
	case control.ResponsibilityExpectAbsent:
		result, err := tx.ExecContext(ctx, `
			INSERT INTO responsibilities(role, project_path, scope, audience, revision, designated_at, expires_at, revoked_at)
			VALUES (?, ?, ?, ?, 1, ?, ?, 0)
			ON CONFLICT(role) DO NOTHING`,
			r.Role, r.ProjectPath, r.Scope, string(encodedAudience), r.DesignatedAt.Unix(), r.ExpiresAt.Unix())
		if err != nil {
			return control.Responsibility{}, err
		}
		changed, _ = result.RowsAffected()
	case control.ResponsibilityExpectDesignated:
		result, err := tx.ExecContext(ctx, `
			UPDATE responsibilities SET
				project_path = ?, scope = ?, audience = ?, revision = revision + 1,
				designated_at = ?, expires_at = ?, revoked_at = 0
			WHERE role = ? AND project_path = ? AND revision = ?`,
			r.ProjectPath, r.Scope, string(encodedAudience), r.DesignatedAt.Unix(), r.ExpiresAt.Unix(),
			r.Role, expected.ProjectPath, expected.Revision)
		if err != nil {
			return control.Responsibility{}, err
		}
		changed, _ = result.RowsAffected()
	default:
		return control.Responsibility{}, errors.New("invalid expected responsibility state")
	}
	if changed != 1 {
		return control.Responsibility{}, control.ErrResponsibilityChanged
	}
	stored, err := scanResponsibility(tx.QueryRowContext(ctx, responsibilitySelect+` WHERE role = ?`, r.Role))
	if err != nil {
		return control.Responsibility{}, err
	}
	return stored, tx.Commit()
}

// RevokeResponsibility ends a designation only if it is still active and is
// exactly the expected manager project and revision; otherwise it returns
// control.ErrResponsibilityChanged and changes nothing.
func (s *Store) RevokeResponsibility(ctx context.Context, role string, expected control.ResponsibilityExpected, at time.Time) (control.Responsibility, error) {
	if s == nil || s.db == nil {
		return control.Responsibility{}, errors.New("store unavailable")
	}
	if expected.State != control.ResponsibilityExpectDesignated {
		return control.Responsibility{}, errors.New("revocation needs the expected designated project_path and revision")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return control.Responsibility{}, err
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `
		UPDATE responsibilities SET revoked_at = ?, revision = revision + 1
		WHERE role = ? AND project_path = ? AND revision = ? AND revoked_at = 0`,
		at.Unix(), role, expected.ProjectPath, expected.Revision)
	if err != nil {
		return control.Responsibility{}, err
	}
	if changed, _ := result.RowsAffected(); changed != 1 {
		return control.Responsibility{}, control.ErrResponsibilityChanged
	}
	stored, err := scanResponsibility(tx.QueryRowContext(ctx, responsibilitySelect+` WHERE role = ?`, role))
	if err != nil {
		return control.Responsibility{}, err
	}
	return stored, tx.Commit()
}

// GetResponsibility returns sql.ErrNoRows for a role that was never designated.
func (s *Store) GetResponsibility(ctx context.Context, role string) (control.Responsibility, error) {
	if s == nil || s.db == nil {
		return control.Responsibility{}, errors.New("store unavailable")
	}
	return scanResponsibility(s.db.QueryRowContext(ctx, responsibilitySelect+` WHERE role = ?`, role))
}

// ListResponsibilities returns every stored designation, including expired
// and revoked ones, ordered by role and capped at 200 rows.
func (s *Store) ListResponsibilities(ctx context.Context) ([]control.Responsibility, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("store unavailable")
	}
	rows, err := s.db.QueryContext(ctx, responsibilitySelect+` ORDER BY role LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []control.Responsibility
	for rows.Next() {
		r, err := scanResponsibility(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ActiveResponsibilityManagerExpirations returns the latest active expiry for
// each designated project without loading the role descriptions or audiences.
func (s *Store) ActiveResponsibilityManagerExpirations(ctx context.Context, now time.Time) (map[string]time.Time, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT project_path, max(expires_at) FROM responsibilities
		WHERE revoked_at=0 AND expires_at>? GROUP BY project_path`, now.Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	expirations := make(map[string]time.Time)
	for rows.Next() {
		var path string
		var expires int64
		if err := rows.Scan(&path, &expires); err != nil {
			return nil, err
		}
		expirations[path] = unixTime(expires)
	}
	return expirations, rows.Err()
}
