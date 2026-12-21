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
}
