package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"time"
)

func (s *Store) RecordHumanBlock(ctx context.Context, b model.HumanBlock) error {
	// Polls of the same provider snapshot must not keep writing the WAL.
	var unchanged bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM human_blocks WHERE project=? AND provider=? AND owner=? AND request=? AND (resolved OR ((?='' OR session=?) AND (?='' OR url<>''))))`, b.Project, b.Provider, b.Key, b.Request, b.SessionID, b.SessionID, b.URL).Scan(&unchanged)
	if err != nil || unchanged {
		return err
	}
	_, err = s.db.ExecContext(ctx, humanBlockUpsert+"coalesce(nullif(human_blocks.url,''),excluded.url) WHERE NOT EXISTS(SELECT 1 FROM owner_card_browsers WHERE block_id=human_blocks.id)", humanBlockValues(b)...)
	return err
}
func (s *Store) RequestHumanBlock(ctx context.Context, b model.HumanBlock) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// A retry keeps its original identifier. An explicit
	// new handoff following resolution starts a distinct incident.
	if _, err = tx.ExecContext(ctx, `DELETE FROM human_blocks WHERE project=? AND provider=? AND owner=? AND request=? AND resolved=1`, b.Project, b.Provider, b.Key, b.Request); err != nil {
		return err
	}
	var since int64
	if err = tx.QueryRowContext(ctx, humanBlockUpsert+"coalesce(nullif(excluded.url,''),human_blocks.url) WHERE NOT EXISTS(SELECT 1 FROM owner_card_browsers WHERE block_id=human_blocks.id) RETURNING id,since", humanBlockValues(b)...).Scan(&b.ID, &since); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	b.Since = time.Unix(0, since)
	return s.QueueHumanBlockNotices(ctx, b)
}

const humanBlockUpsert = `INSERT INTO human_blocks(project,provider,owner,control_key,request,session,message,url,since) VALUES(?,?,?,?,?,?,?,?,?)
 ON CONFLICT(project,provider,owner,request) DO UPDATE SET
 session=coalesce(nullif(excluded.session,''),human_blocks.session),
 url=`

func humanBlockValues(b model.HumanBlock) []any {
	return []any{b.Project, b.Provider, b.Key, b.ControlKey, b.Request, b.SessionID, b.Message, firstNonEmptyString(b.PageURL, b.URL), b.Since.UnixNano()}
}

type humanBlockQuerier interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) HumanBlocks(ctx context.Context) ([]model.HumanBlock, error) {
	return humanBlocks(ctx, s.db)
}

func humanBlocks(ctx context.Context, q humanBlockQuerier) ([]model.HumanBlock, error) {
	rows, err := q.QueryContext(ctx, `SELECT h.id,h.project,h.provider,h.owner,h.control_key,h.request,coalesce(nullif(h.session,''),binding.provider_session_id,''),h.message,h.url,h.since,coalesce((SELECT card_id FROM owner_card_browsers WHERE block_id=h.id),'')
 FROM human_blocks h LEFT JOIN engineer_session_bindings binding ON binding.project_path=h.project AND binding.provider=h.provider AND binding.control_session_key=h.control_key
 WHERE h.resolved=0
 AND (substr(h.request,1,8)<>'control:' OR EXISTS (
   SELECT 1 FROM control_operations op WHERE op.id=substr(h.request,9) AND op.status=?
 )) ORDER BY h.since,h.id`, control.OperationWaitingForConfirmation)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	blocks := []model.HumanBlock{}
	for rows.Next() {
		var b model.HumanBlock
		var since int64
		if err := rows.Scan(&b.ID, &b.Project, &b.Provider, &b.Key, &b.ControlKey, &b.Request, &b.SessionID, &b.Message, &b.PageURL, &since, &b.CardID); err != nil {
			return nil, err
		}
		b.URL = model.HandoffURL(b.PageURL)
		b.Since = time.Unix(0, since).UTC()

		blocks = append(blocks, b)
	}
	return blocks, rows.Err()
}

// ReconcileControlHumanBlocks retires attention records once their operation
// can no longer need confirmation. Proposed operations keep their record while
// the relay reclaims them after restart or another dialog releases the queue.
func (s *Store) ReconcileControlHumanBlocks(ctx context.Context) error {
	const staleControlBlock = `resolved=0 AND substr(request,1,8)='control:' AND NOT EXISTS (
	   SELECT 1 FROM control_operations op
	   WHERE op.id=substr(human_blocks.request,9) AND op.status IN (?,?)
	 )`
	var stale bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM human_blocks WHERE "+staleControlBlock+")",
		control.OperationProposed, control.OperationWaitingForConfirmation).Scan(&stale)
	if err != nil || !stale {
		return err
	}
	_, err = s.db.ExecContext(ctx, "UPDATE human_blocks SET resolved=1 WHERE "+staleControlBlock,
		control.OperationProposed, control.OperationWaitingForConfirmation)
	return err
}

func (s *Store) ResolveHumanBlock(ctx context.Context, id int64) error {
	result, err := s.db.ExecContext(ctx, `UPDATE human_blocks SET resolved=1 WHERE id=? AND resolved=0 AND NOT EXISTS(SELECT 1 FROM owner_card_browsers WHERE block_id=human_blocks.id)`, id)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return fmt.Errorf("pending block #%d not found", id)
	}
	return err
}

// Match only the issuing session, including a browser's separate lease key.
func (s *Store) SessionHumanBlock(ctx context.Context, project, provider, session, key, browserKey string) (*model.HumanBlock, error) {
	return sessionHumanBlock(ctx, s.db, project, provider, session, key, browserKey)
}

func sessionHumanBlock(ctx context.Context, q humanBlockQuerier, project, provider, session, key, browserKey string) (*model.HumanBlock, error) {
	blocks, err := humanBlocks(ctx, q)
	for _, b := range blocks {
		if b.Project == project && b.Provider == provider && ((session != "" && b.SessionID == session) || (key != "" && (b.Key == key || b.ControlKey == key)) || (browserKey != "" && b.Key == browserKey)) {
			return &b, nil
		}
	}
	return nil, err
}

// QueueHumanBlockNotices walks host-recorded return addresses. Each exact
// recipient gets one durable message per request, even after process restart.
func (s *Store) QueueHumanBlockNotices(ctx context.Context, b model.HumanBlock) error {
	if b.SessionID == "" {
		return nil
	}
	type address struct {
		project, session string
		provider         model.SessionSource
	}
	start := address{b.Project, b.SessionID, model.SessionSource(b.Provider)}
	seen := map[address]bool{start: true}
	queue := []address{start}
	for len(queue) > 0 {
		worker := queue[0]
		queue = queue[1:]
		parents := []address{}
		dispatches, err := s.ListAwaitingEngineerDispatches(ctx, worker.project, worker.provider, worker.session)
		if err != nil {
			return err
		}
		for _, d := range dispatches {
			d, err = s.ResolveEngineerDispatchCaller(ctx, d)
			if err != nil {
				return err
			}
			parents = append(parents, address{d.CallerProjectPath, d.CallerSessionID, d.CallerProvider})
		}
		task, ok, err := s.AgentTaskForWorkspace(ctx, worker.project)
		if err != nil {
			return err
		}
		if ok && task.SessionID == worker.session && task.Provider == worker.provider && !task.Workflow.CallerStopped {
			task, err = s.ResolveAgentTaskCaller(ctx, task)
			if err != nil {
				return err
			}
			parents = append(parents, address{firstNonEmptyString(task.OriginWorktreePath, task.OriginProjectPath), task.OriginSessionID, task.OriginProvider})
		}
		for _, parent := range parents {
			if parent.project == "" || parent.session == "" || seen[parent] {
				continue
			}
			seen[parent] = true
			queue = append(queue, parent)
			recipient := sha256.Sum256([]byte(parent.project + "\x00" + string(parent.provider) + "\x00" + parent.session))
			operation := fmt.Sprintf("human-block:%d:%x", b.ID, recipient)
			if _, found, err := s.FindEngineerMessageByOperation(ctx, operation); err != nil {
				return err
			} else if found {
				continue
			}
			_, err = s.CreateEngineerMessage(ctx, control.EngineerMessage{OperationID: operation, ProjectPath: parent.project, Provider: control.Provider(parent.provider), TargetSessionID: parent.session, SessionMode: control.SessionModeResumeOrNew, Prompt: b.Notice() + "\nWorker project: " + b.Project + ". The requested action is incomplete.", State: control.EngineerMessageQueued})
			if err != nil {
				return err
			}
		}
	}
	return nil
}
