package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/commands"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/store"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func loadManagersTest(t *testing.T, m Model) Model {
	t.Helper()
	inv, err := commands.Parse("/managers")
	if err != nil || inv.Kind != commands.KindManagers {
		t.Fatal(inv, err)
	}
	start, cmd := m.dispatchCommand(inv)
	got, _ := start.Update(cmd())
	m = got.(Model)
	if d := m.managersDialog; d == nil || d.busy || d.errorText != "" {
		t.Fatalf("load %+v", d)
	}
	return m
}

func TestManagersDialogAddAndReview(t *testing.T) {
	m, st := wakeupsTestModel(t)
	t.Setenv("HOME", t.TempDir())
	m = loadManagersTest(t, m)
	if _, err := commands.Parse("/managers extra"); err == nil {
		t.Fatal("unexpected arguments")
	}
	if !m.DemoRecordingPrivate() {
		t.Fatal("unmasked dialog")
	}
	press := func(k tea.KeyType, r string) tea.Cmd {
		t.Helper()
		got, cmd := m.Update(tea.KeyMsg{Type: k, Runes: []rune(r)})
		m = got.(Model)
		return cmd
	}
	press(tea.KeyRunes, "a")
	press(tea.KeyEnter, "")
	if v := m.managersDialog.input.Value(); v != "~/LCR/managers/resource_manager" {
		t.Fatal(v)
	}
	preview := press(tea.KeyEnter, "")
	got, _ := m.Update(preview())
	m = got.(Model)
	d := m.managersDialog
	if d.step != managerReview {
		t.Fatal(d.errorText)
	}
	if _, err := os.Stat(d.plan.Path); !os.IsNotExist(err) {
		t.Fatal("created before confirmation")
	}
	view := ansi.Strip(m.renderManagers(""))
	for _, s := range []string{"resource_manager", "No remote", "90 days", "No engineer", "confirm"} {
		if !strings.Contains(view, s) {
			t.Fatalf("missing %q: %s", s, view)
		}
	}
	if press(tea.KeyEnter, "") != nil {
		t.Fatal("Enter confirmed")
	}
	m.height = 8
	if press(tea.KeyRunes, "y") != nil {
		t.Fatal("confirmed clipped review")
	}
	m.height = 40
	save := press(tea.KeyRunes, "y")
	if save == nil || press(tea.KeyRunes, "y") != nil {
		t.Fatal("busy guard")
	}
	got, batch := m.Update(save())
	m = got.(Model)
	if batch == nil {
		t.Fatal(m.managersDialog.errorText)
	}
	for _, cmd := range batch().(tea.BatchMsg) {
		result, _ := m.Update(cmd())
		m = result.(Model)
	}
	role, err := st.GetResponsibility(t.Context(), "resource_manager")
	if err != nil || role.ProjectPath != d.plan.Path || len(m.managersDialog.rows) != 1 {
		t.Fatal(role, err)
	}
	press(tea.KeyEnter, "")
	if m.managersDialog != nil || m.currentSelectedProjectPath() != role.ProjectPath {
		t.Fatal("did not focus new manager", m.status)
	}
}

func TestManagersDialogPrivacyAdoptionAndSchedule(t *testing.T) {
	m, st := wakeupsTestModel(t)
	ctx := t.Context()
	m.privacyMode = true
	cat, err := st.CreateProjectCategory(ctx, "Hidden")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProjectCategoryPrivate(ctx, cat.Name, true); err != nil {
		t.Fatal(err)
	}
	dir, hidden := t.TempDir(), t.TempDir()
	for _, path := range []string{dir, hidden} {
		if err := st.UpsertProjectState(ctx, model.ProjectState{Path: path, Name: filepath.Base(path), InScope: true, PresentOnDisk: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SetResourceCategory(ctx, model.CategoryResourceProject, hidden, cat.ID); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := st.DesignateResponsibility(ctx, control.Responsibility{Role: "secret_role", ProjectPath: hidden, Scope: "private", Audience: control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio}, DesignatedAt: now, ExpiresAt: now.Add(time.Hour)}, control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent}); err != nil {
		t.Fatal(err)
	}
	m = loadManagersTest(t, m)
	d := m.managersDialog
	if len(d.rows) != 0 || len(d.projects) != 1 || d.projects[0] != dir {
		t.Fatalf("leaked project %+v", d)
	}
	d.step = managerTemplates
	m.updateManagers(tea.KeyMsg{Type: tea.KeyDown})
	m.updateManagers(tea.KeyMsg{Type: tea.KeyEnter})
	m.updateManagers(tea.KeyMsg{Type: tea.KeyTab})
	_, cmd := m.updateManagers(tea.KeyMsg{Type: tea.KeyEnter})
	m.applyManagers(cmd().(managersMsg))
	if !d.plan.Existing || d.plan.Path != dir || d.plan.Template.Role != "integration_manager" {
		t.Fatal(d)
	}
	_, cmd = m.updateManagers(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("y")})
	if err := cmd().(managersMsg).err; err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertProjectBrief(ctx, store.ProjectBriefRow{CheckoutPath: dir, RecordedAt: now.Add(-26 * time.Hour), Payload: []byte("{}")}); err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(ctx, dir, model.SessionSourceCodex, "key", "session"); err != nil {
		t.Fatal(err)
	}
	args := control.ManagerScheduleInput{Role: "integration_manager", ProjectPath: dir, Revision: 1, Provider: control.ProviderCodex, SessionID: "session", Duty: "Read Git refs", LocalTime: "09:00", Timezone: "Asia/Tokyo", Days: 7}
	if err := st.CreateManagerSchedule(ctx, "approved", args, now); err != nil {
		t.Fatal(err)
	}
	m = loadManagersTest(t, m)
	view := ansi.Strip(m.renderManagers(""))
	if !strings.Contains(view, "stale brief") || !strings.Contains(view, "Daily 09:00 Asia/Tokyo") || strings.Contains(view, "secret_role") {
		t.Fatal(view)
	}
	got, _ := m.updateManagers(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("w")})
	if w := got.(Model).wakeupsDialog; w == nil || w.project != dir {
		t.Fatal("wrong wakeups project")
	}
	// A pre-upgrade schedule with a custom duty and no auto-resume gets
	// today's guidance without changing its saved prompt or permissions.
	slot := control.NextManagerSlot(args, now)
	if err := st.ManagerScheduleTick(ctx, slot, nil); err != nil {
		t.Fatal(err)
	}
	message, found, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("approved", slot))
	if err != nil || !found || message.ManagerAutoResume || message.TargetSessionID != args.SessionID {
		t.Fatalf("scheduled check: %+v, %v", message, err)
	}
	if !strings.HasSuffix(message.Prompt, args.Duty) || !strings.Contains(engineerMessageDeliveryPrompt(message), control.IntegrationReviewHint) {
		t.Fatalf("expected unchanged custom duty and runtime guidance: %+v", message)
	}
}

func TestIntegrationManagerSetupIncludesDailyReview(t *testing.T) {
	t.Setenv("TZ", "Asia/Tokyo")
	t.Setenv("HOME", t.TempDir())
	m, st := wakeupsTestModel(t)
	m = loadManagersTest(t, m)
	press := func(k tea.KeyType, s string) tea.Cmd {
		t.Helper()
		u, cmd := m.Update(tea.KeyMsg{Type: k, Runes: []rune(s)})
		m = u.(Model)
		return cmd
	}
	run := func(cmd tea.Cmd) tea.Cmd {
		t.Helper()
		if cmd == nil {
			t.Fatal("expected background command")
		}
		u, follow := m.Update(cmd())
		m = u.(Model)
		return follow
	}
	letter := func(s string) tea.Cmd { return press(tea.KeyRunes, s) }
	letter("a")
	press(tea.KeyDown, "")
	press(tea.KeyEnter, "")
	run(press(tea.KeyEnter, ""))
	if !strings.Contains(ansi.Strip(m.renderManagers("")), "09:00") {
		t.Fatal("missing schedule preview")
	}
	batch := run(letter("y"))
	if batch == nil {
		t.Fatal(m.managersDialog.errorText)
	}
	for _, cmd := range batch().(tea.BatchMsg) {
		run(cmd)
	}
	d := m.managersDialog
	if d.step != managerDaily || d.zone != "Asia/Tokyo" || len(d.rows[0].targets) != 0 {
		t.Fatalf("missing schedule step %+v", d)
	}
	path := d.rows[0].role.ProjectPath
	instructions, err := os.ReadFile(filepath.Join(path, "AGENTS.md"))
	if err != nil || !strings.Contains(string(instructions), control.IntegrationReviewHint) {
		t.Fatalf("new manager instructions = %q, %v", instructions, err)
	}
	if press(tea.KeyCtrlS, "") != nil {
		t.Fatal("enabled before host binding")
	}
	if !strings.Contains(ansi.Strip(m.renderManagers("")), "open engineer") {
		t.Fatal("no guided launch")
	}
	press(tea.KeyEsc, "")
	if schedules, err := st.ListManagerSchedules(t.Context(), path); err != nil || len(schedules) != 0 {
		t.Fatal(schedules, err)
	}
	// After the initial conversation, only exact observed identities qualify.
	for _, b := range []struct{ key, id string }{{"first", "session-a"}, {"second", "session-b"}, {"rebind", "session-b"}} {
		if err := st.BindEngineerSession(t.Context(), path, model.SessionSourceClaudeCode, b.key, b.id); err != nil {
			t.Fatal(err)
		}
	}
	m = loadManagersTest(t, m)
	letter("s")
	d = m.managersDialog
	if len(d.rows[0].targets) != 2 || d.dailyInput().SessionID != "session-b" {
		t.Fatal(d)
	}
	press(tea.KeyDown, "")
	letter("t")
	d.input.SetValue("invalid")
	run(press(tea.KeyEnter, ""))
	if d.step != managerZone || d.errorText == "" {
		t.Fatal("accepted invalid timezone")
	}
	d.input.SetValue("Europe/Rome")
	run(press(tea.KeyEnter, ""))
	view := ansi.Strip(m.renderManagers(""))
	for _, s := range []string{"session-a", "claude_code", "09:00 Europe/Rome", "30 days", "Auto-resume", "enable daily review"} {
		if !strings.Contains(view, s) {
			t.Fatal(s, view)
		}
	}
	if press(tea.KeyEnter, "") != nil || letter("y") != nil {
		t.Fatal("implicit approval")
	}
	m.height = 9
	if press(tea.KeyCtrlS, "") != nil {
		t.Fatal("approved clipped preview")
	}
	m.height = 40
	save := press(tea.KeyCtrlS, "")
	if save == nil || press(tea.KeyCtrlS, "") != nil {
		t.Fatal("busy guard")
	}
	refresh := run(save)
	for _, cmd := range refresh().(tea.BatchMsg) {
		run(cmd)
	}
	if summary := m.managerOverviews[normalizeProjectPath(path)]; summary.State != "active" || !summary.AutoResume {
		t.Fatalf("dashboard did not refresh after approval: %+v", summary)
	}
	items, err := st.ListManagerSchedules(t.Context(), path)
	if err != nil || len(items) != 1 {
		t.Fatal(items, err)
	}
	s := items[0]
	if s.Role != integrationRole || s.Provider != control.ProviderClaudeCode || s.SessionID != "session-a" || !s.AutoResume || s.Next.Hour() != 9 || s.Timezone != "Europe/Rome" || s.Days != 30 || s.Duty != integrationDuty {
		t.Fatal(s)
	}
	letter("s")
	if m.managersDialog.step != managerList {
		t.Fatal("offered duplicate schedule")
	}
}

func TestManagerLocalZone(t *testing.T) {
	for _, tc := range []struct{ zone, want string }{{"America/New_York", "America/New_York"}, {":Europe/Rome", "Europe/Rome"}, {"bad/zone", "UTC"}, {"PST", "UTC"}} {
		t.Setenv("TZ", tc.zone)
		if got := managerLocalZone(); got != tc.want {
			t.Fatal(tc, got)
		}
	}
}

func TestIntegrationReviewGuidanceForExistingSchedules(t *testing.T) {
	// Legacy, custom-scoped duties must remain exact and separately verifiable.
	const duty = "Review only the release checkout. No messages."
	message := control.EngineerMessage{
		OperationID: control.ManagerOccurrenceOperation("approved", time.Now()),
		ManagerRole: control.IntegrationManagerRole, Prompt: duty, DeliverAt: time.Now(),
	}
	prompt := engineerMessageDeliveryPrompt(message)
	if !strings.Contains(prompt, duty+"\n\n"+control.IntegrationReviewHint) || strings.Contains(prompt, integrationDuty) {
		t.Fatalf("old approval lost or replaced: %s", prompt)
	}
	message.ManagerRole = "resource_manager"
	if strings.Contains(engineerMessageDeliveryPrompt(message), control.IntegrationReviewHint) {
		t.Fatal("review guidance leaked into a different role")
	}
	message.ManagerRole, message.OperationID = control.IntegrationManagerRole, "ordinary"
	if strings.Contains(engineerMessageDeliveryPrompt(message), control.IntegrationReviewHint) {
		t.Fatal("one-off wake received manager instructions")
	}
}
