package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

// One immutable inventory per wake. A new run always needs fresh evidence,
// including when the same checkout has been dirty for weeks.
type integrationChecklist []integrationItem

type integrationItem struct {
	Path      string                  `json:"path"`
	Branch    string                  `json:"branch"`
	Reasons   []string                `json:"reasons"`
	Decision  *IntegrationDisposition `json:"decision,omitempty"`
	Previous  *IntegrationDisposition `json:"previous,omitempty"`
	FirstSeen int64                   `json:"first_seen_unix"`
}

type IntegrationDisposition struct {
	Path      string `json:"path"`
	State     string `json:"state"`
	Owner     string `json:"owner"`
	Evidence  string `json:"evidence"`
	Retry     string `json:"retry"`
	Operation string `json:"operation_id,omitempty"`
}

type IntegrationRequest struct {
	Run     string                   `json:"run,omitempty"`
	Entries []IntegrationDisposition `json:"entries,omitempty"`
	Offset  int                      `json:"offset,omitempty"`
}

func (list integrationChecklist) coverage() *control.IntegrationCoverage {
	c := &control.IntegrationCoverage{Total: len(list)}
	for _, item := range list {
		if item.Decision == nil {
			c.Missing++
		} else if item.Decision.State == "blocked" {
			c.Blocked++
		}
	}
	return c
}

func integrationReasons(p model.ProjectSummary) []string {
	var reasons []string
	if p.RepoDirty {
		reasons = append(reasons, "dirty")
	}
	if p.RepoConflict {
		reasons = append(reasons, "conflict")
	}
	if p.RepoAheadCount > 0 || p.RepoSyncStatus == model.RepoSyncAhead || p.RepoSyncStatus == model.RepoSyncDiverged {
		reasons = append(reasons, "unpublished_check")
	}
	if p.RepoSubmoduleDirtyCount > 0 || p.RepoSubmoduleUnpushedCount > 0 {
		reasons = append(reasons, "submodule")
	}
	if p.WorktreeMergeStatus == model.WorktreeMergeStatusNotMerged || p.WorktreeMergeStatus == model.WorktreeMergeStatusMergeInProgress {
		reasons = append(reasons, "integration_check")
	}
	if p.RepoSyncStatus == model.RepoSyncNoUpstream || p.RepoSyncStatus == model.RepoSyncNoRemote {
		reasons = append(reasons, string(p.RepoSyncStatus))
	}
	return reasons
}

// Use the scanner's already persisted state. No Git, remote or model calls
// inside the scheduler. Reuse project visibility, including private owners.
func integrationProjects(ctx context.Context, tx *sql.Tx) (map[string]model.ProjectSummary, error) {
	rows, err := tx.QueryContext(ctx, projectSummaryBaseQuery()+projectSummaryVisibilityFilter(false))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]model.ProjectSummary)
	for rows.Next() {
		p, err := scanSummaryRow(rows)
		if err != nil {
			return nil, err
		}
		if !p.CategoryPrivate && !p.WorktreePrivate && !p.WorktreeOwner.CategoryPrivate {
			out[p.Path] = p
		}
	}
	return out, rows.Err()
}

func snapshotIntegrationReview(ctx context.Context, tx *sql.Tx, schedule, message string, slot time.Time) error {
	projects, err := integrationProjects(ctx, tx)
	if err != nil {
		return err
	}
	var lastID string
	err = tx.QueryRowContext(ctx, `SELECT r.message_id FROM manager_schedule_runs r
	 JOIN integration_reviews i ON i.message_id=r.message_id WHERE r.schedule_id=? ORDER BY r.slot DESC LIMIT 1`, schedule).Scan(&lastID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	prior := map[string]integrationItem{}
	if lastID != "" {
		last, err := loadIntegrationReview(ctx, tx, lastID)
		if err != nil {
			return err
		}
		for _, row := range last {
			prior[row.Path] = row
		}
	}
	list := integrationChecklist{}
	for _, p := range projects {
		reasons := integrationReasons(p)
		old, found := prior[p.Path]
		if !p.PresentOnDisk || (p.RepoSyncStatus == "" && p.RepoBranch == "" && len(reasons) == 0) {
			if !found {
				continue
			}
			reasons = []string{"unverified"}
		}
		if len(reasons) == 0 {
			continue
		}
		row := integrationItem{Path: p.Path, Branch: p.RepoBranch, Reasons: reasons, FirstSeen: slot.Unix()}
		if found {
			row.FirstSeen = old.FirstSeen
			row.Previous = old.Decision
			if row.Previous == nil {
				row.Previous = old.Previous
			}
		}
		list = append(list, row)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
	data, err := json.Marshal(list)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO integration_reviews(message_id,checklist,missing) VALUES(?,?,?)", message, string(data), len(list))
	return err
}

func loadIntegrationReview(ctx context.Context, q collaborationQuerier, id string) (integrationChecklist, error) {
	var data string
	if err := q.QueryRowContext(ctx, "SELECT checklist FROM integration_reviews WHERE message_id=?", id).Scan(&data); err != nil {
		return nil, err
	}
	var list integrationChecklist
	err := json.Unmarshal([]byte(data), &list)
	return list, err
}

func validateDisposition(ctx context.Context, tx *sql.Tx, item control.ManagerSchedule, row integrationItem, d IntegrationDisposition) error {
	for _, v := range []string{d.Owner, d.Evidence, d.Retry} {
		if strings.TrimSpace(v) == "" || utf8.RuneCountInString(v) > 240 {
			return errors.New("each checkout needs an owner, evidence and retry trigger (1–240 characters each)")
		}
	}
	switch d.State {
	case "active", "held", "backed_up", "blocked":
		if d.Operation != "" {
			return errors.New("operation_id is for delivered contact only")
		}
	case "contacted":
		// Check the durable sender and exact recipient, not a quoted receipt.
		var ok bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS (
		 SELECT 1 FROM control_operations o JOIN engineer_messages m ON m.operation_id=o.id
		 JOIN engineer_session_bindings b ON b.project_path=o.project_path AND b.provider=o.provider AND b.control_session_key=o.session_key
		 WHERE o.id=? AND o.capability='engineer.send_prompt' AND o.project_path=? AND o.provider=? AND b.provider_session_id=?
		 AND m.project_path=? AND m.requested_target_session_id<>'' AND m.target_session_id=m.requested_target_session_id
		 AND m.state='delivered' AND m.delivered_at>=?)`, d.Operation, item.ProjectPath, item.Provider, item.SessionID, d.Path, row.FirstSeen).Scan(&ok)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("contact requires a delivered exact-session operation from this manager to that checkout")
		}
	default:
		return errors.New("unknown integration review state")
	}
	return nil
}

// IntegrationReview records bookkeeping only. Delivery, approvals, Git state
// and the manager's ordinary brief remain independent of these claims.
func (s *Store) IntegrationReview(ctx context.Context, path string, provider model.SessionSource, key string, req IntegrationRequest, now time.Time) (map[string]any, error) {
	if len(req.Entries) > 20 || req.Offset < 0 {
		return nil, errors.New("use at most 20 entries and a nonnegative offset")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	item, err := scanManagerSchedule(tx.QueryRowContext(ctx, managerScheduleSelect+` WHERE project_path=? AND role=? AND state='active' AND expires_at>?
	AND json_extract(spec,'$.provider')=? AND json_extract(spec,'$.session_id')=(
	SELECT provider_session_id FROM engineer_session_bindings WHERE project_path=? AND provider=? AND control_session_key=?)`,
		path, control.IntegrationManagerRole, now.Unix(), provider, path, provider, key))
	if err != nil {
		return nil, errManagerScheduleBinding
	}
	if _, err := verifyManagerSchedule(ctx, tx, item.ManagerScheduleInput, now); err != nil {
		return nil, err
	}
	var id string
	err = tx.QueryRowContext(ctx, `SELECT m.id FROM manager_schedule_runs r JOIN engineer_messages m ON r.message_id=m.id
	WHERE r.schedule_id=? AND r.slot=(SELECT MAX(slot) FROM manager_schedule_runs WHERE schedule_id=?)
	AND m.state='delivered' AND m.target_session_id=?`, item.ID, item.ID, item.SessionID).Scan(&id)
	if err != nil {
		return nil, errors.New("no current delivered integration review")
	}
	if (req.Run != "" || len(req.Entries) > 0 || req.Offset != 0) && req.Run != id {
		return nil, errors.New("review changed or missing run ID; list again")
	}
	list, err := loadIntegrationReview(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	visible, err := integrationProjects(ctx, tx)
	if err != nil {
		return nil, err
	}
	idx := map[string]int{}
	for i, row := range list {
		if _, ok := visible[row.Path]; ok {
			idx[row.Path] = i
		}
	}
	for i := range req.Entries {
		d := &req.Entries[i]
		n, ok := idx[d.Path]
		if !ok {
			return nil, errors.New("duplicate, hidden or unknown checkout")
		}
		delete(idx, d.Path)
		if err := validateDisposition(ctx, tx, item, list[n], *d); err != nil {
			return nil, err
		}
		list[n].Decision = d
	}
	if len(req.Entries) > 0 {
		data, err := json.Marshal(list)
		if err != nil {
			return nil, err
		}
		c := list.coverage()
		if _, err = tx.ExecContext(ctx, "UPDATE integration_reviews SET checklist=?,missing=?,blocked=? WHERE message_id=?", string(data), c.Missing, c.Blocked, id); err != nil {
			return nil, err
		}
	}
	page := integrationChecklist{}
	for _, row := range list {
		if _, ok := visible[row.Path]; ok {
			page = append(page, row)
		}
	}
	if req.Offset > len(page) {
		return nil, errors.New("invalid offset")
	}
	end := min(req.Offset+10, len(page))
	out := map[string]any{"run": id, "coverage": page.coverage(), "items": page[req.Offset:end]}
	if end < len(page) {
		out["next_offset"] = end
	}
	return out, tx.Commit()
}
