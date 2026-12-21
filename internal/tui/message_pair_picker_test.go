package tui

import (
	"strings"
	"testing"

	"lcroom/internal/control"
	"lcroom/internal/model"

	tea "github.com/charmbracelet/bubbletea"
)

func TestMessagePairPickerExactRoutes(t *testing.T) {
	m, st := wakeupsTestModel(t)
	ctx := t.Context()
	const hub = "/repos/hub"
	for _, path := range []string{hub, "/repos/a", "/repos/b", "/repos/private"} {
		if err := st.UpsertProjectState(ctx, model.ProjectState{Name: path, Path: path, InScope: true, PresentOnDisk: true}); err != nil {
			t.Fatal(err)
		}
		m.allProjects = append(m.allProjects, model.ProjectSummary{Path: path, PresentOnDisk: true, CategoryPrivate: path == "/repos/private"})
	}
	m.projectCollaborationDialog = &projectCollaborationDialog{project: hub}
	key := func(k tea.KeyMsg) tea.Cmd {
		next, cmd := m.updateProjectCollaborations(k)
		m = next.(Model)
		return cmd
	}
	press := func(k string) tea.Cmd { return key(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}) }
	press("a")
	if v := m.renderProjectCollaborations("", 120, 40); strings.Contains(v, "private") || !strings.Contains(v, "/repos/a") {
		t.Fatal(v)
	}
	key(tea.KeyMsg{Type: tea.KeySpace})
	press("j")
	key(tea.KeyMsg{Type: tea.KeySpace})
	if key(tea.KeyMsg{Type: tea.KeyEnter}) != nil {
		t.Fatal("review approved without y")
	}
	if v := m.renderProjectCollaborations("", 120, 40); !strings.Contains(v, "/repos/a") || !strings.Contains(v, "/repos/b") || !strings.Contains(v, "y save") {
		t.Fatal(v)
	}
	m.width = 45
	if press("y") != nil {
		t.Fatal("approved elided scope")
	}
	m.width = 120
	save := press("y")
	if save == nil || press("y") != nil {
		t.Fatal("expected single save")
	}
	result := save().(projectCollaborationsLoadedMsg)
	if result.err != nil || len(result.pairs) != 2 {
		t.Fatalf("%+v", result)
	}
	for _, peer := range []string{"/repos/a", "/repos/b"} {
		pairs, err := st.ListProjectCollaborations(ctx, peer)
		want, _ := control.CollaborationPair(hub, peer)
		if err != nil || len(pairs) != 1 || pairs[0] != want {
			t.Fatalf("unexpected pair %v %v", pairs, err)
		}
	}
}
