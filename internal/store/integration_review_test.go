package store

import (
	"path/filepath"
	"testing"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func TestIntegrationReviewExactEvidenceAndRestart(t *testing.T) {
	ctx := t.Context()
	st, db, spec, now := managerScheduleFixture(t)
	dirty := model.ProjectState{Path: filepath.Join(t.TempDir(), "dirty"), Name: "dirty", InScope: true, PresentOnDisk: true, RepoBranch: "master", RepoDirty: true, RepoSyncStatus: model.RepoSyncSynced}
	ahead := dirty
	ahead.Path, ahead.Name, ahead.RepoDirty, ahead.RepoAheadCount, ahead.RepoSyncStatus = filepath.Join(t.TempDir(), "ahead"), "ahead", false, 2, model.RepoSyncAhead
	hidden := dirty
	hidden.Path, hidden.Name = filepath.Join(t.TempDir(), "hidden"), "hidden"
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []model.ProjectState{dirty, ahead, hidden} {
		check(st.UpsertProjectState(ctx, p))
	}
	cat, err := st.CreateProjectCategory(ctx, "Private")
	check(err)
	_, err = st.SetProjectCategoryPrivate(ctx, cat.Name, true)
	check(err)
	check(st.SetResourceCategory(ctx, model.CategoryResourceProject, hidden.Path, cat.ID))
	check(st.CreateManagerSchedule(ctx, "review", spec, now))
	slot := now.Add(time.Hour)
	deliver := func() string {
		t.Helper()
		check(st.ManagerScheduleTick(ctx, slot, nil))
		msg, found, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("review", slot))
		check(err)
		if !found {
			t.Fatal("no wake")
		}
		_, ok, err := st.claimEngineerMessageAt(ctx, msg.ID, spec.SessionID, slot)
		check(err)
		if !ok {
			t.Fatal("not claimed")
		}
		_, err = st.RecordEngineerMessageState(ctx, msg.ID, control.EngineerMessageDelivered, spec.SessionID, "delivered", nil)
		check(err)
		return msg.ID
	}
	read := func(key string, r IntegrationRequest) (map[string]any, error) {
		return st.IntegrationReview(ctx, spec.ProjectPath, model.SessionSourceCodex, key, r, slot.Add(time.Minute))
	}
	run := deliver()
	if _, err := read("wrong", IntegrationRequest{}); err == nil {
		t.Fatal("unbound caller")
	}
	get := func() map[string]any {
		t.Helper()
		m, err := read("control-key", IntegrationRequest{})
		check(err)
		return m
	}
	if c := get()["coverage"].(*control.IntegrationCoverage); c.Total != 2 || c.Missing != 2 {
		t.Fatal(c)
	}
	d := IntegrationDisposition{Path: dirty.Path, Owner: "director", State: "blocked", Evidence: "no current session", Retry: "next scheduled check"}
	submit := func(id string, entries ...IntegrationDisposition) error {
		_, err := read("control-key", IntegrationRequest{Run: id, Entries: entries})
		return err
	}
	if submit("", d) == nil || submit(run, d, d) == nil {
		t.Fatal("accepted missing run or duplicate path")
	}
	for _, bad := range []IntegrationDisposition{{Path: ahead.Path, State: "active"}, {Path: hidden.Path, State: "held", Owner: "owner", Evidence: "hold", Retry: "next"}, {Path: ahead.Path, State: "contacted", Operation: "invented", Owner: "director", Evidence: "sent", Retry: "tomorrow"}} {
		if submit(run, d, bad) == nil {
			t.Fatal("accepted invalid batch")
		}
	}
	if get()["coverage"].(*control.IntegrationCoverage).Missing != 2 {
		t.Fatal("partial batch persisted")
	}
	check(submit(run, d))
	check(st.Close())
	st, err = Open(db)
	check(err)
	defer st.Close()
	items, err := st.ListManagerSchedules(ctx, spec.ProjectPath)
	check(err)
	if c := items[0].Review; c == nil || c.Total != 2 || c.Blocked != 1 || c.Missing != 1 || items[0].LastOutcome != "delivered" {
		t.Fatal(items)
	}
	overview, err := st.ActiveManagerOverviews(ctx, slot)
	check(err)
	if row := overview[spec.ProjectPath]; row.Outcome != "delivered" || row.ReviewMissing != 1 || row.ReviewBlocked != 1 {
		t.Fatal(row)
	}
	// Test a real delivery row with a different target and then an exact one.
	_, err = st.db.ExecContext(ctx, `INSERT INTO control_operations(id,provider,session_key,project_path,capability,status,created_at,updated_at)
 VALUES('contact','codex','control-key',?,'engineer.send_prompt','completed',?,?)`, spec.ProjectPath, slot.Unix(), slot.Unix())
	check(err)
	_, err = st.db.ExecContext(ctx, `INSERT INTO engineer_messages(id,operation_id,project_path,provider,requested_target_session_id,target_session_id,prompt,state,created_at,updated_at,delivered_at)
 VALUES('reply','contact',?,'codex','director','different','request','delivered',?,?,?)`, dirty.Path, slot.Unix(), slot.Unix(), slot.Unix())
	check(err)
	d.State, d.Operation, d.Evidence = "contacted", "contact", "asked for closeout"
	if submit(run, d) == nil {
		t.Fatal("wrong session accepted")
	}
	_, err = st.db.ExecContext(ctx, "UPDATE engineer_messages SET target_session_id='director',state='queued' WHERE id='reply'")
	check(err)
	if submit(run, d) == nil {
		t.Fatal("queued message counted as contact")
	}
	_, err = st.db.ExecContext(ctx, "UPDATE engineer_messages SET state='delivered' WHERE id='reply'")
	check(err)
	check(submit(run, d))
	check(submit(run, d))
	d.Path = ahead.Path
	if submit(run, d) == nil {
		t.Fatal("wrong project accepted")
	}
	d.Path = dirty.Path
	check(st.SetResourceCategory(ctx, model.CategoryResourceProject, ahead.Path, cat.ID))
	if get()["coverage"].(*control.IntegrationCoverage).Total != 1 {
		t.Fatal("newly private finding exposed")
	}
	slot = slot.AddDate(0, 0, 1)
	dirty.RepoDirty, dirty.RepoSyncStatus, dirty.RepoAheadCount = false, model.RepoSyncAhead, 2
	check(st.UpsertProjectState(ctx, dirty))
	next := deliver()
	if submit(run, d) == nil {
		t.Fatal("previous run replayed")
	}
	row := get()["items"].(integrationChecklist)[0]
	if row.Decision != nil || row.Previous == nil || row.Previous.Operation != "contact" || row.FirstSeen != slot.Add(-24*time.Hour).Unix() || len(row.Reasons) != 1 || row.Reasons[0] != "unpublished_check" {
		t.Fatal(row)
	}
	check(st.StopManagerSchedule(ctx, "review", "cancel"))
	if submit(next, d) == nil {
		t.Fatal("canceled manager wrote a finding")
	}
}

func TestIntegrationReasons(t *testing.T) {
	for _, p := range []model.ProjectSummary{{RepoDirty: true}, {RepoConflict: true}, {RepoSyncStatus: model.RepoSyncDiverged}, {RepoAheadCount: 1}, {RepoSubmoduleUnpushedCount: 2}, {RepoSubmoduleDirtyCount: 1}, {WorktreeMergeStatus: model.WorktreeMergeStatusNotMerged}, {RepoSyncStatus: model.RepoSyncNoUpstream}, {RepoSyncStatus: model.RepoSyncNoRemote}} {
		if len(integrationReasons(p)) == 0 {
			t.Fatal("skipped scanner finding", p)
		}
	}
	if len(integrationReasons(model.ProjectSummary{RepoSyncStatus: model.RepoSyncSynced})) != 0 {
		t.Fatal("clean path flagged")
	}
}
