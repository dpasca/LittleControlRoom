package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func TestMainProjectListGroupsActiveManagers(t *testing.T) {
	m, st := wakeupsTestModel(t)
	now := time.Now().Truncate(time.Second)
	m.nowFn = func() time.Time { return now }
	m.sortMode = sortByRecent
	m.visibility = visibilityAllFolders
	m.privacyMode = true

	category, err := st.CreateProjectCategory(t.Context(), "Operations")
	if err != nil {
		t.Fatal(err)
	}
	private, err := st.CreateProjectCategory(t.Context(), "Private")
	if err != nil {
		t.Fatal(err)
	}
	private, err = st.SetProjectCategoryPrivate(t.Context(), private.Name, true)
	if err != nil {
		t.Fatal(err)
	}

	project := func(name string, categoryID string) string {
		t.Helper()
		path := t.TempDir()
		if err := st.UpsertProjectState(t.Context(), model.ProjectState{
			Path: path, Name: name, PresentOnDisk: true, InScope: true,
		}); err != nil {
			t.Fatal(err)
		}
		if categoryID != "" {
			if err := st.SetResourceCategory(t.Context(), model.CategoryResourceProject, path, categoryID); err != nil {
				t.Fatal(err)
			}
		}
		return path
	}
	role := func(path, name string, expires time.Time) control.Responsibility {
		t.Helper()
		value, err := st.DesignateResponsibility(t.Context(), control.Responsibility{
			ProjectPath: path, Role: name, Scope: "Reports status",
			Audience:     control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio},
			DesignatedAt: now.Add(-48 * time.Hour), ExpiresAt: expires,
		}, control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	general := project("Alpha general", "")
	manager := project("Zeta manager", "")
	categorized := project("Beta manager", category.ID)
	expired := project("Expired assignment", "")
	hidden := project("Hidden manager", private.ID)
	revoked := project("Revoked assignment", "")

	expires := now.Add(time.Hour)
	role(manager, "zeta", expires)
	role(manager, "another_duty", expires)
	role(categorized, "beta", expires)
	role(expired, "past", now.Add(-time.Hour))
	role(hidden, "private", expires)
	revokedRole := role(revoked, "former", expires)
	if _, err := st.RevokeResponsibility(t.Context(), revokedRole.Role, control.ExpectedFor(revokedRole), now); err != nil {
		t.Fatal(err)
	}

	loaded := m.loadProjects(tuiProjectsReloadTimeout)
	if loaded.err != nil || loaded.managerProjectsErr != nil {
		t.Fatalf("load failed: %v, %v", loaded.err, loaded.managerProjectsErr)
	}
	updated, _ := m.Update(loaded)
	m = updated.(Model)
	if m.managerRowCount != 2 || len(m.projects) != 5 || m.projects[0].Path != categorized || m.projects[1].Path != manager {
		t.Fatalf("visible manager group = %d, projects = %+v", m.managerRowCount, m.projects)
	}
	tab := projectTabDescriptor{mode: projectArchiveMain}
	if count := m.projectTabCount(tab); count != 5 {
		t.Fatalf("Main count = %d, want five visible projects", count)
	}
	view := ansi.Strip(m.renderProjectList(112, 16))
	managers, beta, zeta := strings.Index(view, "Managers"), strings.Index(view, "Beta manager"), strings.Index(view, "Zeta manager")
	generalIndex := strings.Index(view, "Alpha general")
	if managers < 0 || beta <= managers || zeta <= beta || generalIndex <= zeta ||
		!strings.Contains(view[zeta:generalIndex], "Projects") || strings.Contains(view, "Hidden manager") {
		t.Fatalf("manager section not rendered in order:\n%s", view)
	}

	if !strings.Contains(view, "No schedule") {
		t.Fatalf("missing manager status: %s", view)
	}
	summary := m.managerOverviews[manager]
	summary.State = "active"
	summary.Next, summary.End = now.Add(time.Hour), now.Add(2*time.Hour)
	summary.AutoResume = true
	m.managerOverviews[manager] = summary
	if view := ansi.Strip(m.renderProjectList(112, 16)); !strings.Contains(view, "Auto-wake") {
		t.Fatal(view)
	}
	summary.Watch = control.WatchHost
	summary.Outcome = "incomplete"
	if label, warn := managerScheduleLabel(summary, now); !warn || !strings.Contains(label, "incomplete") {
		t.Fatal(label, warn)
	}
	m.visibility = visibilityAIFolders
	m.rebuildProjectList("")
	if m.managerRowCount != 2 || len(m.projects) != 2 {
		t.Fatal("default AI visibility hid managers without session activity")
	}
	m.visibility = visibilityAllFolders
	m.rebuildProjectList(general)
	if selected, ok := m.selectedProject(); !ok || selected.Path != general {
		t.Fatalf("rebuild moved selection to %s", selected.Path)
	}
	m.projectFilter = "Alpha general"
	m.rebuildProjectList(general)
	if m.managerRowCount != 0 || strings.Contains(ansi.Strip(m.renderProjectList(112, 7)), "Managers") {
		t.Fatal("filtered list rendered a manager section without matching managers")
	}

	m.projectFilter = ""
	m.archiveMode, m.selectedCategoryID = projectArchiveCategory, category.ID
	m.rebuildProjectList(categorized)
	if m.managerRowCount != 0 || len(m.projects) != 1 || m.projects[0].Path != categorized {
		t.Fatal("manager lost its original category tab")
	}
	m.archiveMode = projectArchiveMain
	now = expires
	m.rebuildProjectList(general)
	if m.managerRowCount != 0 || m.indexByPath(categorized) >= 0 || m.indexByPath(manager) < 0 {
		t.Fatal("expired managers retained the Main grouping")
	}
}
