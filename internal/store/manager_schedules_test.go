package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/hostwatch"
	"lcroom/internal/model"
)

func managerScheduleFixture(t *testing.T) (*Store, string, control.ManagerScheduleInput, time.Time) {
	t.Helper()
	return managerRoleFixture(t, "integration_manager")
}

func managerRoleFixture(t *testing.T, name string) (*Store, string, control.ManagerScheduleInput, time.Time) {
	t.Helper()
	return managerRoleFixtureAt(t, name, time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC))
}

func managerRoleFixtureAt(t *testing.T, name string, now time.Time) (*Store, string, control.ManagerScheduleInput, time.Time) {
	t.Helper()
	db := filepath.Join(t.TempDir(), "schedule.sqlite")
	st, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	project := t.TempDir()
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: project, Name: "Integration", PresentOnDisk: true, InScope: true}); err != nil {
		t.Fatal(err)
	}
	role, err := st.DesignateResponsibility(ctx, control.Responsibility{
		Role: name, ProjectPath: project, Scope: "Read-only Git review",
		Audience:     control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio},
		DesignatedAt: now, ExpiresAt: now.AddDate(0, 1, 0),
	}, control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(ctx, project, model.SessionSourceCodex, "control-key", "exact-thread"); err != nil {
		t.Fatal(err)
	}
	return st, db, control.ManagerScheduleInput{
		Role: role.Role, ProjectPath: project, Revision: role.Revision, Provider: control.ProviderCodex,
		SessionID: "exact-thread", Duty: "Read Git refs and report drift", LocalTime: "09:00", Timezone: "UTC", Days: 10,
	}, now
}

func TestManagerScheduleDailyFromOneApprovalAcrossRestart(t *testing.T) {
	ctx := context.Background()
	st, db, spec, now := managerScheduleFixture(t)
	spec.AutoResume = true
	if err := st.CreateManagerSchedule(ctx, "schedule", spec, now); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateManagerSchedule(ctx, "schedule", spec, now.Add(time.Minute)); err != nil {
		t.Fatalf("same approval replay: %v", err)
	}
	changed := spec
	changed.Duty = "Different scope"
	if err := st.CreateManagerSchedule(ctx, "schedule", changed, now); err == nil {
		t.Fatal("changed duty reused approved operation")
	}
	if err := st.CreateManagerSchedule(ctx, "duplicate", spec, now); err == nil {
		t.Fatal("parallel schedule accepted for same checkout")
	}
	for day := 0; day < 2; day++ {
		if day == 1 {
			if err := st.Close(); err != nil {
				t.Fatal(err)
			}
			var err error
			st, err = Open(db)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
		}
		slot := now.Add(time.Hour).AddDate(0, 0, day)
		for i := 0; i < 2; i++ {
			if err := st.ManagerScheduleTick(ctx, slot, nil); err != nil {
				t.Fatal(err)
			}
		}
		ordinary, err := st.ListScheduledEngineerMessages(ctx, 10)
		if err != nil || len(ordinary) != 0 {
			t.Fatalf("recurrence duplicated in one-off list: %d, %v", len(ordinary), err)
		}
		got, found, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("schedule", slot))
		if err != nil || !found {
			t.Fatalf("day %d queued = %t, %v", day, found, err)
		}
		if got.ManagerRole != spec.Role || !got.ManagerAutoResume || got.TargetSessionID != spec.SessionID || got.Provider != spec.Provider || got.Unattended != nil ||
			got.OperationID != control.ManagerOccurrenceOperation("schedule", slot) {
			t.Fatalf("mailbox changed target or granted authority: %+v", got)
		}
		claimed, ok, err := st.claimEngineerMessageAt(ctx, got.ID, spec.SessionID, slot)
		if err != nil || !ok {
			t.Fatalf("claim = %t, %v", ok, err)
		}
		if err := st.ValidateManagerOccurrence(ctx, claimed, slot); err != nil {
			t.Fatal(err)
		}
		if _, err := st.RecordEngineerMessageState(ctx, got.ID, control.EngineerMessageDelivered, spec.SessionID, "delivered", nil); err != nil {
			t.Fatal(err)
		}
	}
	items, err := st.ListManagerSchedules(ctx, spec.ProjectPath)
	if err != nil || len(items) != 1 || items[0].LastOutcome != "delivered" ||
		!items[0].Next.Equal(now.Add(49*time.Hour)) || items[0].Missed != 0 || items[0].Failed != 0 {
		t.Fatalf("schedule receipts = %+v, %v", items, err)
	}
}

func TestManagerScheduleDowntimeAndUncertainDelivery(t *testing.T) {
	ctx := context.Background()
	st, db, spec, now := managerScheduleFixture(t)
	spec.AutoResume = true
	slot := now.Add(73 * time.Hour)
	if err := st.CreateManagerSchedule(ctx, "schedule", spec, now); err != nil {
		t.Fatal(err)
	}
	if err := st.ManagerScheduleTick(ctx, slot, nil); err != nil {
		t.Fatal(err)
	}
	queued, found, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("schedule", slot))
	if err != nil || !found || !queued.DeliverAt.Equal(slot) {
		t.Fatalf("downtime did not enqueue current slot: %+v, %v", queued, err)
	}
	msg, ok, err := st.claimEngineerMessageAt(ctx, queued.ID, spec.SessionID, slot)
	if err != nil || !ok {
		t.Fatalf("claim = %t, %v", ok, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.RequeueDeliveringEngineerMessages(ctx); err != nil {
		t.Fatal(err)
	}
	recovered, err := st.GetEngineerMessage(ctx, msg.ID)
	if err != nil || recovered.State != control.EngineerMessageFailed || !recovered.SubmissionUncertain ||
		st.ValidateManagerOccurrence(ctx, recovered, slot) == nil {
		t.Fatalf("uncertain message can replay: %+v, %v", recovered, err)
	}
	if alerts, err := st.ManagerScheduleAlerts(ctx); err != nil || len(alerts) != 1 || alerts[0].Outcome != "uncertain" {
		t.Fatal(alerts, err)
	}
	if err := st.ManagerScheduleTick(ctx, slot.AddDate(0, 0, 1).Add(control.ManagerScheduleGrace), nil); err != nil {
		t.Fatal(err)
	}
	if _, exists, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("schedule", slot.AddDate(0, 0, 1))); err != nil || exists {
		t.Fatalf("overlap created a second delivery: %t, %v", exists, err)
	}
	items, err := st.ListManagerSchedules(ctx, spec.ProjectPath)
	if err != nil || len(items) != 1 || items[0].Missed != 4 || items[0].Failed != 1 {
		t.Fatalf("expected four missed slots and one uncertain delivery: %+v, %v", items, err)
	}
}

func TestManagerScheduleStopsAndRechecksAuthority(t *testing.T) {
	for _, change := range []string{"pause", "cancel", "interrupt", "revoke", "wrong_target", "expiry", "changed_duty", "changed_resume", "changed_role", "command_prefix", "tool_grant"} {
		t.Run(change, func(t *testing.T) {
			ctx := context.Background()
			st, _, spec, now := managerScheduleFixture(t)
			wrong := spec
			wrong.SessionID = "unbound"
			if err := st.CreateManagerSchedule(ctx, "unbound", wrong, now); err == nil {
				t.Fatal("unbound session approved")
			}
			if err := st.CreateManagerSchedule(ctx, "schedule", spec, now); err != nil {
				t.Fatal(err)
			}
			slot := now.Add(time.Hour)
			if err := st.ManagerScheduleTick(ctx, slot, nil); err != nil {
				t.Fatal(err)
			}
			message, found, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("schedule", slot))
			if err != nil || !found {
				t.Fatalf("find = %t, %v", found, err)
			}
			if change != "cancel" {
				var claimed bool
				message, claimed, err = st.claimEngineerMessageAt(ctx, message.ID, message.TargetSessionID, slot)
				if err != nil || !claimed {
					t.Fatalf("claim = %t, %v", claimed, err)
				}
			}
			switch change {
			case "pause", "cancel":
				err = st.StopManagerSchedule(ctx, "schedule", change)
			case "interrupt":
				err = st.PauseManagerSchedulesForSession(ctx, spec.ProjectPath, spec.SessionID)
			case "revoke":
				var role control.Responsibility
				role, err = st.GetResponsibility(ctx, spec.Role)
				if err == nil {
					_, err = st.RevokeResponsibility(ctx, spec.Role, control.ExpectedFor(role), slot)
				}
			case "changed_duty":
				message.Prompt = "different"
			case "changed_role":
				message.ManagerRole = "other"
			case "command_prefix":
				message.Unattended = &control.UnattendedGrant{CommandPrefixes: []string{"fixture-reader check"}}
			case "tool_grant":
				message.Unattended = &control.UnattendedGrant{Tools: []string{"fixture_reader"}}
			case "changed_resume":
				message.ManagerAutoResume = true
			case "wrong_target":
				message.TargetSessionID = "other"
			case "expiry":
				slot = slot.Add(control.ManagerScheduleGrace)
			}
			if err != nil {
				t.Fatal(err)
			}
			if err := st.ValidateManagerOccurrence(ctx, message, slot); err == nil {
				t.Fatal("delivery admitted after invalidation")
			}
			if change == "cancel" {
				got, err := st.GetEngineerMessage(ctx, message.ID)
				if err != nil || got.State != control.EngineerMessageFailed {
					t.Fatalf("queued mail was not canceled: %+v, %v", got, err)
				}
			}
		})
	}
}

func TestManagerScheduleBusyPastGraceIsMissed(t *testing.T) {
	st, _, spec, now := managerScheduleFixture(t)
	ctx := context.Background()
	slot := now.Add(time.Hour)
	if err := st.CreateManagerSchedule(ctx, "schedule", spec, now); err != nil {
		t.Fatal(err)
	}
	if err := st.ManagerScheduleTick(ctx, slot, nil); err != nil {
		t.Fatal(err)
	}
	message, ok, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("schedule", slot))
	if err != nil || !ok {
		t.Fatalf("queued slot absent: %v", err)
	}
	// Simulate an exact target that remains busy through the deadline.
	if _, err := st.RecordEngineerMessageWaiting(ctx, message.ID, "recipient-busy", "Busy"); err != nil {
		t.Fatal(err)
	}
	expiredAt := slot.Add(control.ManagerScheduleGrace + time.Second)
	expired, err := st.ExpireOverdueEngineerMessages(ctx, expiredAt)
	if err != nil || len(expired) != 1 {
		t.Fatalf("expire busy slot: %+v, %v", expired, err)
	}
	items, err := st.ListManagerSchedules(ctx, spec.ProjectPath)
	if err != nil || len(items) != 1 || items[0].Missed != 1 || items[0].Failed != 0 ||
		len(items[0].RecentRuns) != 1 || items[0].RecentRuns[0].Outcome != "missed" {
		t.Fatalf("busy slot receipts: %+v, %v", items, err)
	}
}

func TestManagerPressureWatchRestartAndCooldown(t *testing.T) {
	ctx := t.Context()
	st, db, spec, now := managerScheduleFixture(t)
	spec.PressureWatch = control.WatchHostAndRunner
	spec.LocalTime = ""
	spec.AutoResume = true
	if err := st.CreateManagerSchedule(ctx, "watch", spec, now); err != nil {
		t.Fatal(err)
	}
	tick := func(at time.Time, sample control.PressureSample, want string) {
		t.Helper()
		calls := 0
		read := func(source string) control.PressureSample {
			if source != control.WatchHostAndRunner {
				t.Fatal(source)
			}
			calls++
			return sample
		}
		for range 2 {
			if err := st.ManagerScheduleTick(ctx, at, read); err != nil {
				t.Fatal(err)
			}
		}
		if calls != 1 {
			t.Fatal("expected one probe", calls)
		}
		overview, err := st.ActiveManagerOverviews(ctx, at)
		v := overview[spec.ProjectPath]
		if err != nil || v.Outcome != want || !v.Next.Equal(at.Add(control.PressureInterval)) || !v.AutoResume || v.Watch != spec.PressureWatch {
			t.Fatalf("want %s, got %+v %v", want, v, err)
		}
	}
	tick(now, control.PressureSample{}, "clear")
	tick(now.Add(time.Hour), control.PressureSample{Incomplete: true}, "incomplete")
	var n int
	if err := st.db.QueryRow("SELECT count(*) FROM engineer_messages").Scan(&n); err != nil || n != 0 {
		t.Fatal("clear or missing sample woke AI", n, err)
	}
	alert := control.PressureSample{Alert: true}
	first := now.Add(2 * time.Hour)
	tick(first, alert, "queued")
	message, found, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("watch", first))
	if err != nil || !found || !message.ManagerAutoResume {
		t.Fatal(message, err)
	}
	if _, ok, err := st.claimEngineerMessageAt(ctx, message.ID, spec.SessionID, first); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if _, err := st.RecordEngineerMessageState(ctx, message.ID, control.EngineerMessageDelivered, spec.SessionID, "submitted", nil); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	tick(first.Add(time.Hour), alert, "pressure_limited")
	tick(first.Add(48*time.Hour), alert, "queued")
	if err := st.db.QueryRow("SELECT count(*) FROM engineer_messages").Scan(&n); err != nil || n != 2 {
		t.Fatal("alerts duplicated across restart or sleep", n, err)
	}
	if err := st.PauseManagerSchedulesForSession(ctx, spec.ProjectPath, spec.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := st.ManagerScheduleTick(ctx, first.Add(72*time.Hour), func(string) control.PressureSample { t.Fatal("sampled paused manager"); return alert }); err != nil {
		t.Fatal(err)
	}
}

func TestManagerHostIncidents(t *testing.T) {
	ctx := t.Context()
	st, db, spec, now := managerRoleFixture(t, "resource_manager")
	spec.PressureWatch = control.WatchHostIncidents
	spec.LocalTime = ""
	spec.AutoResume = true
	spec.Duty = "Check host resources"
	if err := st.CreateManagerSchedule(ctx, "watch", spec, now); err != nil {
		t.Fatal(err)
	}
	probe := func(at time.Time, s control.PressureSample, want int) control.EngineerMessage {
		t.Helper()
		for range 2 {
			if err := st.ManagerScheduleTick(ctx, at, func(string) control.PressureSample { return s }); err != nil {
				t.Fatal(err)
			}
		}
		var n int
		if err := st.db.QueryRow("SELECT count(*) FROM engineer_messages").Scan(&n); err != nil || n != want {
			t.Fatalf("at %s got %d messages, want %d: %v", at, n, want, err)
		}
		msg, _, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("watch", at))
		if err != nil {
			t.Fatal(err)
		}
		return msg
	}
	deliver := func(at time.Time, msg control.EngineerMessage) {
		t.Helper()
		claimed, ok, err := st.claimEngineerMessageAt(ctx, msg.ID, spec.SessionID, at)
		if err != nil || !ok || claimed.TargetSessionID != spec.SessionID || !claimed.ManagerAutoResume {
			t.Fatal("wrong mailbox", err)
		}
		if err := st.ValidateManagerOccurrence(ctx, claimed, at); err != nil {
			t.Fatal(err)
		}
		claimed.Prompt += "more"
		if st.ValidateManagerOccurrence(ctx, claimed, at) == nil {
			t.Fatal("altered detail accepted")
		}
		if _, err := st.RecordEngineerMessageState(ctx, msg.ID, control.EngineerMessageDelivered, spec.SessionID, "submitted", nil); err != nil {
			t.Fatal(err)
		}
	}
	deliver(now, probe(now, control.PressureSample{Alert: true}, 1))
	hot := hostwatch.Process{PID: 25, Name: "coreaudiod", CPU: 376, RSSKiB: 1331200, Since: now, Started: "A"}
	s := control.PressureSample{Host: &hostwatch.Snapshot{At: now, CPUKnown: true, AudioKnown: true, Hot: []hostwatch.Process{hot}, Orphans: 264}}
	at := now.Add(6 * time.Minute)
	probe(at, s, 1) // stale
	at = at.Add(time.Minute)
	s.Host.At = at
	msg := probe(at, s, 2)
	for _, detail := range []string{"coreaudiod", "PID 25", "376.0% CPU", "1300.0 MiB RSS", "264 sessions", spec.Duty} {
		if !strings.Contains(msg.Prompt, detail) {
			t.Fatal(detail, msg.Prompt)
		}
	}
	// Another threshold breach cannot enqueue while this exact session is pending.
	s.Host.Hot = append(s.Host.Hot, hostwatch.Process{PID: 88, Name: "daemon", Started: "B", Since: now, CPU: 150})
	at = at.Add(time.Minute)
	s.Host.At = at
	probe(at, s, 2)
	deliver(at, msg)
	at = at.Add(time.Minute)
	s.Host.At = at
	msg = probe(at, s, 3)
	if strings.Contains(msg.Prompt, "coreaudiod") || !strings.Contains(msg.Prompt, "daemon") {
		t.Fatal(msg.Prompt)
	}
	deliver(at, msg)
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	var err error
	st, err = Open(db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	at = at.Add(26 * time.Hour)
	probe(at, control.PressureSample{Incomplete: true, Host: &hostwatch.Snapshot{At: at}}, 3)
	at = at.Add(time.Minute)
	s.Host.At = at
	s.Host.Hot[0].Since = at
	probe(at, s, 3) // warm-up after restart
	at = at.Add(6 * time.Minute)
	s.Host.At = at
	probe(at, s, 3) // still active after daily cap
	at = at.Add(time.Minute)
	probe(at, control.PressureSample{Host: &hostwatch.Snapshot{At: at, CPUKnown: true, AudioKnown: true, Orphans: 20}}, 3)
	at = at.Add(time.Minute)
	s.Host.At = at
	s.Host.Hot = nil
	msg = probe(at, s, 4)
	if !strings.Contains(msg.Prompt, "264 sessions") {
		t.Fatal(msg.Prompt)
	}
	if err := st.StopManagerSchedule(ctx, "watch", "cancel"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := st.claimEngineerMessageAt(ctx, msg.ID, spec.SessionID, at); ok {
		t.Fatal("delivered after cancellation")
	}
}
