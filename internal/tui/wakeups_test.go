package tui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"lcroom/internal/agentcontrol"
	"lcroom/internal/boss"
	"lcroom/internal/config"
	"lcroom/internal/control"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/service"
	"lcroom/internal/store"
)

func wakeupsTestModel(t *testing.T) (Model, *store.Store) {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.DBPath = filepath.Join(cfg.DataDir, "little-control-room.sqlite")
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return Model{ctx: context.Background(), svc: service.New(cfg, st, events.NewBus(), nil), width: 120, height: 40}, st
}

func queueTestWakeup(t *testing.T, st *store.Store, project string, in time.Duration) control.EngineerMessage {
	t.Helper()
	at := time.Now().Add(in)
	message, err := st.CreateEngineerMessage(context.Background(), control.EngineerMessage{
		ProjectPath: project, Provider: control.ProviderCodex, SessionMode: control.SessionModeResumeOrNew,
		TargetSessionID: "session-1", Prompt: "Verify the repost.", DeliverAt: at, ExpiresAt: at.Add(time.Hour),
		Unattended: &control.UnattendedGrant{Tools: []string{"mcp__playwright__*"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	return message
}

func runWakeupsCmd(t *testing.T, m Model, cmd tea.Cmd) Model {
	t.Helper()
	if cmd == nil {
		t.Fatal("expected a wakeups command")
	}
	updated, _ := m.applyWakeupsLoaded(cmd().(wakeupsLoadedMsg))
	return updated.(Model)
}

func TestManagerScheduleWakeupsDialogListsAndPauses(t *testing.T) {
	m, st := wakeupsTestModel(t)
	ctx := t.Context()
	now := time.Now()
	project := t.TempDir()
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: project, Name: "Integrations", PresentOnDisk: true, InScope: true}); err != nil {
		t.Fatal(err)
	}
	role, err := st.DesignateResponsibility(ctx, control.Responsibility{
		Role: "integration_manager", ProjectPath: project, Scope: "Read-only Git review",
		Audience:     control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio},
		DesignatedAt: now, ExpiresAt: now.AddDate(0, 0, 14),
	}, control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(ctx, project, model.SessionSourceCodex, "key", "session"); err != nil {
		t.Fatal(err)
	}
	args := control.ManagerScheduleInput{
		Role: role.Role, ProjectPath: project, Revision: role.Revision, Provider: control.ProviderCodex,
		SessionID: "session", Duty: "Read Git refs", LocalTime: "09:00", Timezone: "Asia/Tokyo", Days: 7,
	}
	if err := st.CreateManagerSchedule(ctx, "approved", args, now); err != nil {
		t.Fatal(err)
	}
	cmd := m.openWakeups(project)
	m = runWakeupsCmd(t, m, cmd)
	shown := m.renderWakeups("", 120, 40)
	for _, want := range []string{"integration_manager", "Next ", "+09:00", "Last none yet", "Read Git refs"} {
		if !strings.Contains(shown, want) {
			t.Errorf("wakeups dialog omitted %q", want)
		}
	}
	m.wakeupsDialog.schedules[0].Review = &control.IntegrationCoverage{Total: 35, Missing: 1, Blocked: 2}
	if shown := m.renderWakeups("", 120, 40); !strings.Contains(shown, "34/35 recorded · 1 missing · 2 blocked") {
		t.Fatal(shown)
	}
	label, warning := managerScheduleLabel(control.ManagerOverview{State: "active", End: now.Add(time.Hour), Outcome: "delivered", ReviewMissing: 1}, now)
	if !warning || !strings.Contains(label, "Git review incomplete") {
		t.Fatal(label)
	}
	next, cmd := m.updateWakeups(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	m = runWakeupsCmd(t, next.(Model), cmd)
	schedules := m.wakeupsDialog.schedules
	if len(schedules) != 1 || schedules[0].State != "paused" || !schedules[0].Next.IsZero() {
		t.Fatalf("pause display = %+v", schedules)
	}
}

func TestWakeupsDialogListsAndCancels(t *testing.T) {
	m, st := wakeupsTestModel(t)
	projectA, projectB := t.TempDir(), t.TempDir()
	later := queueTestWakeup(t, st, projectA, 3*time.Hour)
	sooner := queueTestWakeup(t, st, projectB, time.Hour)

	m = runWakeupsCmd(t, m, m.openWakeups(""))
	d := m.wakeupsDialog
	if d == nil || d.busy || len(d.items) != 2 || d.items[0].ID != sooner.ID || d.items[1].ID != later.ID {
		t.Fatalf("dialog = %#v, want both wakeups soonest first", d)
	}
	view := m.renderWakeups("", m.width, m.height)
	for _, want := range []string{"Scheduled Wakeups", "mcp__playwright__*", "cancel wakeup"} {
		if !strings.Contains(view, want) {
			t.Errorf("view missing %q", want)
		}
	}

	updated, _ := m.updateWakeups(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("j")})
	m = updated.(Model)
	updated, cmd := m.updateWakeups(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	m = updated.(Model)
	if !m.wakeupsDialog.busy {
		t.Fatal("cancel did not mark the dialog busy")
	}
	if again, extra := m.updateWakeups(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")}); extra != nil {
		_ = again
		t.Fatal("a second cancel was accepted while the first was in flight")
	}
	m = runWakeupsCmd(t, m, cmd)
	if len(m.wakeupsDialog.items) != 1 || m.wakeupsDialog.items[0].ID != sooner.ID {
		t.Fatalf("remaining = %#v, want only the sooner wakeup", m.wakeupsDialog.items)
	}
	if !strings.Contains(m.status, "Wakeup canceled") {
		t.Fatalf("status = %q", m.status)
	}
	got, err := st.GetEngineerMessage(context.Background(), later.ID)
	if err != nil || got.State != control.EngineerMessageFailed {
		t.Fatalf("canceled wakeup state = %s err=%v", got.State, err)
	}
}

func TestWakeupsDialogFiltersToProject(t *testing.T) {
	m, st := wakeupsTestModel(t)
	projectA, projectB := t.TempDir(), t.TempDir()
	mine := queueTestWakeup(t, st, projectA, time.Hour)
	queueTestWakeup(t, st, projectB, time.Hour)

	m = runWakeupsCmd(t, m, m.openWakeups(projectA))
	if len(m.wakeupsDialog.items) != 1 || m.wakeupsDialog.items[0].ID != mine.ID {
		t.Fatalf("project dialog = %#v, want only its own wakeup", m.wakeupsDialog.items)
	}
	updated, _ := m.updateWakeups(tea.KeyMsg{Type: tea.KeyEsc})
	if updated.(Model).wakeupsDialog != nil {
		t.Fatal("Esc did not close the dialog")
	}
}

func TestHostCancelWakeupControl(t *testing.T) {
	m, st := wakeupsTestModel(t)
	wakeup := queueTestWakeup(t, st, t.TempDir(), time.Hour)
	inv, err := control.ValidateInvocation(control.Invocation{
		Capability: control.CapabilityEngineerCancelWakeup,
		Args:       []byte(`{"wakeup_id":"` + wakeup.ID + `"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	outcome := m.executeCancelWakeupControl(inv)
	msg := outcome.cmd().(wakeupCanceledMsg)
	if msg.err != nil || msg.message.State != control.EngineerMessageFailed {
		t.Fatalf("host cancel = %#v", msg)
	}
	if status, err := bossControlExecutionStatus(inv, msg); err != nil || !strings.Contains(status, "Wakeup canceled") {
		t.Fatalf("chat status = %q err=%v", status, err)
	}
	again := m.executeCancelWakeupControl(inv).cmd().(wakeupCanceledMsg)
	if again.err == nil {
		t.Fatal("canceled the same wakeup twice")
	}
}

func TestManagerScheduleMoveReviewAndExecution(t *testing.T) {
	m, st := wakeupsTestModel(t)
	ctx := t.Context()
	project := t.TempDir()
	now := time.Now()
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: project, Name: "manager", PresentOnDisk: true, InScope: true}); err != nil {
		t.Fatal(err)
	}
	role, err := st.DesignateResponsibility(ctx, control.Responsibility{Role: "daily_manager", ProjectPath: project, Scope: "read-only",
		Audience:     control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio},
		DesignatedAt: now, ExpiresAt: now.AddDate(0, 0, 14)}, control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old-thread", "new-thread"} {
		if err := st.BindEngineerSession(ctx, project, model.SessionSourceClaudeCode, id+"-key", id); err != nil {
			t.Fatal(err)
		}
	}
	spec := control.ManagerScheduleInput{Role: role.Role, Revision: role.Revision, ProjectPath: project, Provider: control.ProviderClaudeCode, SessionID: "old-thread", LocalTime: now.UTC().Add(time.Hour).Format("15:04"), Timezone: "UTC", Days: 7, Duty: "Read local records", AutoResume: true}
	if err := st.CreateManagerSchedule(ctx, "approved", spec, now); err != nil {
		t.Fatal(err)
	}
	e, err := agentcontrol.NewExecutor(agentcontrol.Options{Store: st, Source: "claude_code", Provider: "claude_code", OriginProjectPath: project, Scope: control.AuthorityScopePortfolio, SessionKey: "new-thread-key"})
	if err != nil {
		t.Fatal(err)
	}
	result, err := e.Propose(ctx, "responsibility.schedule_move", json.RawMessage(`{"schedule_id":"approved","from_session_id":"old-thread","session_id":"new-thread","provider":"claude_code"}`), "one-move")
	if err != nil {
		t.Fatal(err)
	}
	op := result["operation"].(control.Operation)
	dialog, limit, err := boss.RenderPermissionConfirmationDialog(op, boss.PermissionConfirmationOptions{}, 144, 48)
	if err != nil {
		t.Fatal(err)
	}
	if limit > 0 {
		more, _, err := boss.RenderPermissionConfirmationDialog(op, boss.PermissionConfirmationOptions{ScrollOffset: limit}, 144, 48)
		if err != nil {
			t.Fatal(err)
		}
		dialog += "\n" + more
	}
	for _, want := range []string{"Move Recurring Manager Check", "approved", "old-thread", "new-thread", "daily_manager", spec.Duty, "Ends", spec.Cadence(), "Auto-resume", "No replay"} {
		if !strings.Contains(dialog, want) {
			t.Fatalf("missing %s in %s", want, dialog)
		}
	}
	// Simulate the operator confirming that exact invocation.
	outcome := m.executeControlInvocationWithOutcome(op.Invocation)
	if outcome.cmd == nil {
		t.Fatal("expected asynchronous command")
	}
	msg := outcome.cmd().(responsibilityControlMsg)
	if msg.err != nil {
		t.Fatal(msg.err)
	}
	m = runWakeupsCmd(t, m, m.openWakeups(project))
	shown := m.renderWakeups("", 120, 40)
	if !strings.Contains(shown, "new-thread") || strings.Contains(shown, "old-thread") || !strings.Contains(shown, "ends ") {
		t.Fatal(shown)
	}
}
