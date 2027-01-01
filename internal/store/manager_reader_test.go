package store

// Offline feasibility test. The two fixture tables exist only in t.TempDir.
// No executable, network, Keychain, provider, or production grant is involved.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"lcroom/internal/control"
)

type fixtureRuntime struct {
	reader, interpreter, dependencies string
}

func (r fixtureRuntime) digest() []byte {
	// Synthetic file contents, never paths supplied by a caller.
	b, _ := json.Marshal([]string{r.reader, r.interpreter, r.dependencies})
	sum := sha256.Sum256(b)
	return sum[:]
}

type readerFixture struct {
	*Store
	dbPath  string
	spec    control.ManagerScheduleInput
	first   time.Time
	runtime fixtureRuntime
}

func newReaderFixture(t *testing.T) *readerFixture {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Rome")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 11, 0, 0, 0, loc)
	st, path, spec, _ := managerRoleFixtureAt(t, "fixture_reader", now)
	spec.Duty, spec.Timezone, spec.LocalTime, spec.Days = "Count fixture events", loc.String(), "10:00", 30
	if err := st.CreateManagerSchedule(t.Context(), "daily", spec, now); err != nil {
		t.Fatal(err)
	}
	_, err = st.db.Exec(`
		CREATE TABLE fixture_permit(
			schedule_id TEXT PRIMARY KEY, approved_spec TEXT, pin BLOB,
			first_slot INTEGER, last_slot INTEGER, checkpoint TEXT);
		CREATE TABLE fixture_attempt(
			schedule_id TEXT, slot INTEGER, outcome TEXT, PRIMARY KEY(schedule_id,slot));`)
	if err != nil {
		t.Fatal(err)
	}
	return &readerFixture{
		Store: st, dbPath: path, spec: spec,
		first:   control.NextManagerSlot(spec, now),
		runtime: fixtureRuntime{"reader", "python", "libraries"},
	}
}

func (f *readerFixture) approve(t *testing.T) {
	t.Helper()
	spec, err := json.Marshal(f.spec)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.db.Exec(`INSERT INTO fixture_permit VALUES('daily',?,?,?,?,?)`,
		string(spec), f.runtime.digest(), f.first.Unix(), f.first.AddDate(0, 0, 26).Unix(), "2027-01-01T10:00:00+01:00")
	if err != nil {
		t.Fatal(err)
	}
}

func (f *readerFixture) occurrence(t *testing.T, slot time.Time) control.EngineerMessage {
	t.Helper()
	ctx := t.Context()
	if err := f.ManagerScheduleTick(ctx, slot, nil); err != nil {
		t.Fatal(err)
	}
	msg, found, err := f.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("daily", slot))
	if err != nil || !found {
		t.Fatalf("occurrence missing: %v", err)
	}
	msg, ok, err := f.claimEngineerMessageAt(ctx, msg.ID, f.spec.SessionID, slot)
	if err != nil || !ok || msg.Unattended != nil {
		t.Fatalf("expected a grant-free manager delivery: %v", err)
	}
	return msg
}

// reserve tests a separate, durable one-use claim. Message delivery can be
// retried before submission. It cannot itself be the execution receipt.
func (f *readerFixture) reserve(ctx context.Context, m control.EngineerMessage, now time.Time) ([3]string, error) {
	var none [3]string
	if m.OperationID != control.ManagerOccurrenceOperation("daily", m.DeliverAt) {
		return none, errors.New("wrong occurrence")
	}
	if err := f.ValidateManagerOccurrence(ctx, m, now); err != nil {
		return none, err
	}
	tx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		return none, err
	}
	defer tx.Rollback()
	var checkpoint, spec string
	err = tx.QueryRowContext(ctx, `SELECT p.checkpoint, s.spec FROM fixture_permit p
		JOIN manager_schedules s ON s.id=p.schedule_id AND s.spec=p.approved_spec
		JOIN manager_schedule_runs r ON r.schedule_id=s.id
		JOIN engineer_messages m ON m.id=r.message_id
		WHERE s.id='daily' AND s.state='active' AND s.expires_at>?
		AND r.slot BETWEEN p.first_slot AND p.last_slot AND p.pin=?
		AND m.id=? AND m.operation_id=? AND m.state='delivering' AND m.submission_uncertain=0
		AND m.unattended_json='' AND r.outcome='queued'
		AND m.deliver_at=r.slot AND r.slot=? AND m.expires_at>?
		AND NOT EXISTS (SELECT 1 FROM fixture_attempt WHERE schedule_id=s.id AND outcome='started')`,
		now.Unix(), f.runtime.digest(), m.ID, m.OperationID, m.DeliverAt.Unix(), now.Unix()).Scan(&checkpoint, &spec)
	if err != nil {
		return none, err
	}
	var approved control.ManagerScheduleInput
	if err := json.Unmarshal([]byte(spec), &approved); err != nil {
		return none, err
	}
	if _, err := verifyManagerSchedule(ctx, tx, approved, now); err != nil {
		return none, err
	}
	since, err := time.Parse(time.RFC3339Nano, checkpoint)
	_, offset := since.Zone()
	if err != nil || offset <= -86400 || offset >= 86400 || since.Format(time.RFC3339Nano) != checkpoint ||
		!since.Before(m.DeliverAt) || now.Before(m.DeliverAt) ||
		!now.Before(m.DeliverAt.Add(control.ManagerScheduleGrace)) ||
		!control.NextManagerSlot(approved, m.DeliverAt.Add(-time.Second)).Equal(m.DeliverAt) {
		return none, errors.New("invalid checkpoint or slot")
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO fixture_attempt VALUES('daily',?,'started')`, m.DeliverAt.Unix()); err != nil {
		return none, err
	}
	if err := tx.Commit(); err != nil {
		return none, err
	}
	return [3]string{"check", "--since", checkpoint}, nil
}

// A fake reader can report one count or a failure. No free text crosses
// the boundary. Advance coverage and finish the attempt in one transaction.
func (f *readerFixture) finish(t *testing.T, slot time.Time, count int) {
	t.Helper()
	tx, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	outcome := "failed"
	if count >= 0 {
		outcome = "read"
		if _, err := tx.Exec(`UPDATE fixture_permit SET checkpoint=? WHERE schedule_id='daily'`, slot.Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	res, err := tx.Exec(`UPDATE fixture_attempt SET outcome=? WHERE schedule_id='daily' AND slot=? AND outcome='started'`, outcome, slot.Unix())
	if err != nil {
		t.Fatal(err)
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("no matching attempt: %v", err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestManagerReaderWindow(t *testing.T) {
	f := newReaderFixture(t)
	f.approve(t)
	ctx := t.Context()
	wantSince := "2027-01-01T10:00:00+01:00"
	for day := 2; day <= 29; day++ {
		// 10:00 in Rome. The ordinary schedule outlives the reader permit.
		slot := time.Date(2027, 1, day, 9, 0, 0, 0, time.UTC)
		m := f.occurrence(t, slot)
		args, err := f.reserve(ctx, m, slot)
		if day == 29 {
			if !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("expected expired permit, got %v", err)
			}
			break
		}
		if err != nil || args != [3]string{"check", "--since", wantSince} {
			t.Fatalf("day %d: unexpected request %v, %v", day, args, err)
		}
		if day == 3 {
			f.finish(t, slot, -1) // no advancement on partial coverage
		} else {
			f.finish(t, slot, 0)
			wantSince = slot.Format(time.RFC3339)
		}
		if _, err := f.reserve(ctx, m, slot); err == nil {
			t.Fatal("terminal attempt ran again")
		}
		if _, err := f.RecordEngineerMessageState(ctx, m.ID, control.EngineerMessageDelivered, f.spec.SessionID, "fixture receipt", nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestManagerReaderRefusals(t *testing.T) {
	f := newReaderFixture(t)
	f.approve(t)
	m := f.occurrence(t, f.first)
	refuse := func(reason string) {
		t.Helper()
		if _, err := f.reserve(t.Context(), m, f.first); err == nil {
			t.Fatalf("accepted %s", reason)
		}
	}
	original := m
	m.OperationID = "ordinary-message"
	refuse("unrelated operation")
	m = original
	m.TargetSessionID = "replacement"
	refuse("replacement session")
	m = original
	m.ProjectPath = t.TempDir()
	refuse("other checkout")
	m = original
	m.Prompt += " extra"
	refuse("changed duty")
	m = original
	if _, err := f.reserve(t.Context(), m, f.first.Add(-time.Second)); err == nil {
		t.Fatal("ran before scheduled time")
	}
	if _, err := f.reserve(t.Context(), m, f.first.Add(control.ManagerScheduleGrace)); err == nil {
		t.Fatal("late execution")
	}
	pinned := f.runtime
	for _, component := range []*string{&f.runtime.reader, &f.runtime.interpreter, &f.runtime.dependencies} {
		*component += "-changed"
		refuse("runtime drift")
		f.runtime = pinned
	}
	for _, invalid := range []string{"", "2027-01-01T12:00:00", "2027-01-01T12:00:00+24:00", "2027-01-03T00:00:00Z", "2027-01-01T12:00:00Z --extra"} {
		if _, err := f.db.Exec("UPDATE fixture_permit SET checkpoint=?", invalid); err != nil {
			t.Fatal(err)
		}
		refuse("invalid checkpoint")
	}
	if _, err := f.db.Exec("DELETE FROM fixture_permit"); err != nil {
		t.Fatal(err)
	}
	refuse("schedule without separate permit")
	f.spec.Revision++
	f.approve(t)
	refuse("different role revision on permit")
}

func TestManagerReaderRaceAndCrash(t *testing.T) {
	f := newReaderFixture(t)
	f.approve(t)
	m := f.occurrence(t, f.first)
	ctx := t.Context()
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := f.reserve(ctx, m, f.first)
			results <- err
		}()
	}
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, sql.ErrNoRows) || b == nil && errors.Is(a, sql.ErrNoRows)) {
		t.Fatalf("expected one winner and one refusal: %v, %v", a, b)
	}
	// A delivery retry must not consume the same reader permission again.
	if _, err := f.RecordEngineerMessageWaiting(ctx, m.ID, "recipient-busy", "busy"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	st, err := Open(f.dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	f.Store = st
	if err := f.RequeueDeliveringEngineerMessages(ctx); err != nil {
		t.Fatal(err)
	}
	retry, ok, err := f.claimEngineerMessageAt(ctx, m.ID, f.spec.SessionID, f.first)
	if err != nil || !ok {
		t.Fatalf("expected delivery retry: %v", err)
	}
	if err := f.ValidateManagerOccurrence(ctx, retry, f.first); err != nil {
		t.Fatal(err)
	}
	if _, err := f.reserve(ctx, retry, f.first); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("uncertain reader execution after restart: %v", err)
	}
}
