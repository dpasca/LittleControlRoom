package store

import (
	"path/filepath"
	"testing"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func TestDeskTurnRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, kind, category, guard string
		wake, desk                  bool
	}{
		{"authorization no card", "owner", "blocked", "", true, true},
		{"chat only question", "owner", "waiting_for_user", "", true, true},
		{"existing waiting classification", "", "waiting_for_user", "", false, true},
		{"next task without trigger", "continue", "needs_follow_up", "", true, true},
		{"finished", "none", "completed", "", false, false},
		{"deliberate stop", "paused", "needs_follow_up", "", false, false},
		{"explicit trigger", "scheduled", "needs_follow_up", "", false, false},
		{"ambiguous", "uncertain", "waiting_for_user", "", false, false},
		{"busy", "continue", "needs_follow_up", "UPDATE project_sessions SET latest_turn_completed=0", false, false},
		{"different snapshot", "owner", "waiting_for_user", "UPDATE project_sessions SET snapshot_hash='changed'", false, false},
		{"canceled", "continue", "needs_follow_up", "INSERT INTO control_operations(id,project_path,capability,status,created_at,updated_at,completed_at) SELECT 'a',path,'agent_task.create','canceled',1,1,unixepoch() FROM projects", false, false},
		{"recorded pause", "owner", "waiting_for_user", `INSERT INTO project_briefs SELECT path,unixepoch()*1000000000,'{"SessionID":"thread","Provider":"codex","Text":{"next_state":"paused"}}' FROM projects`, false, false},
		{"stale", "owner", "waiting_for_user", "UPDATE project_sessions SET last_event_at=last_event_at+1", false, false},
		{"card", "owner", "waiting_for_user", "INSERT INTO owner_cards(id,project_path,card_key,provider,session_id,spec,media,created_at) SELECT 'a',path,'card','codex','thread','{}','[]',1 FROM projects", false, false},
		{"approval", "owner", "waiting_for_user", "INSERT INTO control_operations(id,project_path,capability,status,created_at,updated_at) SELECT 'a',path,'agent_task.create','waiting_for_confirmation',1,1 FROM projects", false, false},
		{"callback", "continue", "needs_follow_up", "INSERT INTO engineer_messages(id,project_path,provider,target_session_id,prompt,state,created_at,updated_at,deliver_at) SELECT 'later',path,'codex','thread','later','queued',1,1,unixepoch()+5000 FROM projects", false, false},
		{"worker", "continue", "needs_follow_up", "INSERT INTO agent_tasks(id,title,kind,status,origin_project_path,origin_session_id,created_at,last_touched_at,updated_at) SELECT 'w','Job','agent','active',path,'thread',1,1,1 FROM projects", false, false},
		{"restart", "owner", "waiting_for_user", "", true, true},
		{"new card during claim", "owner", "waiting_for_user", "", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			check := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			db := filepath.Join(t.TempDir(), "test.db")
			st, err := Open(db)
			check(err)
			defer func() { st.Close() }()
			now := time.Now().UTC().Truncate(time.Second)
			last := now.Add(-4 * time.Minute)
			path := t.TempDir()
			check(st.UpsertProjectState(ctx, model.ProjectState{Path: path, Name: "test", PresentOnDisk: true, InScope: true}))
			check(st.BindEngineerSession(ctx, path, model.SessionSourceCodex, "key", "thread"))
			_, err = st.db.ExecContext(ctx, `INSERT INTO project_sessions(session_id,source,raw_session_id,project_path,session_file,format,snapshot_hash,error_count,last_event_at,latest_turn_completed,latest_turn_state_known,updated_at)
 VALUES('thread','codex','thread',?,'file','modern','version',0,?,1,1,?)`, path, last.Unix(), last.Unix())
			check(err)
			_, err = st.db.ExecContext(ctx, `INSERT INTO session_classifications(session_id,source,raw_session_id,project_path,session_file,session_format,snapshot_hash,status,category,confidence,source_updated_at,created_at,updated_at)
 VALUES('thread','codex','thread',?,'file','modern','version','completed',?,0.91,?,?,?)`, path, tc.category, last.Unix(), last.Unix(), last.Unix())
			check(err)
			c := model.SessionClassification{SessionID: "thread", SourceUpdatedAt: last, SnapshotHash: "version", Confidence: 0.91, Category: model.SessionCategory(tc.category)}
			if tc.kind != "" {
				check(st.RecordDeskFollowUp(ctx, c, tc.kind))
			}
			if tc.guard != "" {
				_, err = st.db.ExecContext(ctx, tc.guard)
				check(err)
			}
			check(st.QueueDeskFollowUps(ctx, now.Add(-2*time.Minute)))
			check(st.QueueDeskFollowUps(ctx, now))
			check(st.QueueDeskFollowUps(ctx, now))
			queued, err := st.ListQueuedEngineerMessages(ctx, 30)
			check(err)
			if (len(queued) == 1) != tc.wake || len(queued) > 1 {
				t.Fatal(queued)
			}
			if tc.wake {
				m := queued[0]
				if !m.DeskFollowUp() || m.TargetSessionID != "thread" || m.Unattended != nil || m.Reveal {
					t.Fatal(m)
				}
				claimed, ok, err := st.claimEngineerMessageAt(ctx, m.ID, "thread", now)
				check(err)
				if !ok {
					t.Fatal("not claimed")
				}
				check(st.ValidateDeskFollowUp(ctx, claimed, now))
				switch tc.name {
				case "new card during claim":
					_, err = st.db.ExecContext(ctx, "INSERT INTO owner_cards(id,project_path,card_key,provider,session_id,spec,media,created_at) SELECT 'a',path,'card','codex','thread','{}','[]',1 FROM projects")
					check(err)
					if st.ValidateDeskFollowUp(ctx, claimed, now) == nil {
						t.Fatal("sent despite new card")
					}
				case "restart":
					check(st.Close())
					st, err = Open(db)
					check(err)
					check(st.RequeueDeliveringEngineerMessages(ctx))
				default:
					_, err = st.RecordEngineerMessageState(ctx, m.ID, control.EngineerMessageDelivered, "thread", "delivered", nil)
					check(err)
					_, err = st.db.ExecContext(ctx, "UPDATE session_classifications SET snapshot_hash='next',source_updated_at=?", now.Unix())
					check(err)
					_, err = st.db.ExecContext(ctx, "UPDATE project_sessions SET snapshot_hash='next',last_event_at=?", now.Unix())
					check(err)
					c.SourceUpdatedAt = now
					c.SnapshotHash = "next"
					check(st.RecordDeskFollowUp(ctx, c, tc.kind))
				}
				check(st.QueueDeskFollowUps(ctx, now.Add(6*time.Minute)))
				if msgs, err := st.ListQueuedEngineerMessages(ctx, 5); err != nil || len(msgs) != 0 {
					t.Fatal("replayed", msgs, err)
				}
			}
			stalls, err := st.DeskStalls(ctx, now.Add(6*time.Minute))
			check(err)
			if (len(stalls) == 1) != tc.desk || len(stalls) > 1 {
				t.Fatal(stalls)
			}
			if tc.desk && !stalls[0].Since.Equal(last) {
				t.Fatal("lost original wait")
			}
		})
	}
}
