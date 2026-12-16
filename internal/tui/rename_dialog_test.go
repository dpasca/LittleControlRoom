package tui

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/commands"
	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/service"
	"lcroom/internal/store"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestRenameWorktreeFromDialogKeepsGitBranch(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "lcr.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const root, path, branch = "/tmp/repo", "/tmp/repo--odd", "todo/you-re-the-new-air-crisis"
	for _, state := range []model.ProjectState{
		{Path: root, Name: "repo", WorktreeRootPath: root, WorktreeKind: model.WorktreeKindMain},
		{Path: path, Name: "repo--odd", WorktreeRootPath: root, WorktreeKind: model.WorktreeKindLinked, RepoBranch: branch},
	} {
		state.Status, state.InScope, state.PresentOnDisk, state.UpdatedAt = model.StatusIdle, true, true, time.Now()
		if err := st.UpsertProjectState(ctx, state); err != nil {
			t.Fatal(err)
		}
	}
	projects, err := st.ListProjects(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	m := Model{
		ctx:         ctx,
		svc:         service.New(config.Default(), st, events.NewBus(), nil),
		allProjects: projects,
		visibility:  visibilityAllFolders,
		width:       120,
		height:      30,
	}
	m.rebuildProjectList(path)

	updated, _ := m.dispatchCommand(commands.Invocation{Kind: commands.KindRename})
	m = updated.(Model)
	if m.renameDialog == nil || m.renameDialog.Input.Value() != branch {
		t.Fatalf("rename dialog = %+v, want it prefilled with the branch", m.renameDialog)
	}
	if view := ansi.Strip(m.renderRenameOverlay("", 120, 30)); !strings.Contains(view, "Enter") || !strings.Contains(view, branch) {
		t.Fatalf("unexpected dialog: %s", view)
	}

	save := func(name string) {
		t.Helper()
		m.renameDialog.Input.SetValue(name)
		updated, cmd := m.updateRenameDialogMode(tea.KeyMsg{Type: tea.KeyEnter})
		m = updated.(Model)
		if cmd == nil || !m.renameDialog.Submitting {
			t.Fatal("expected a save in flight")
		}
		if _, repeat := m.updateRenameDialogMode(tea.KeyMsg{Type: tea.KeyEnter}); repeat != nil {
			t.Fatal("repeat Enter must be ignored while saving")
		}
		updated, _ = m.applyProjectRenamed(cmd().(projectRenamedMsg))
		m = updated.(Model)
		if m.renameDialog != nil {
			t.Fatalf("dialog should close after saving: %+v", m.renameDialog)
		}
	}

	save("Air Crisis marketing")
	selected, _ := m.selectedProject()
	if selected.Path != path || projectWorktreeLabel(selected) != branch {
		t.Fatalf("selection or Git label changed: %+v", selected)
	}
	if list := ansi.Strip(m.renderProjectList(120, 8)); !strings.Contains(list, "Air Crisis") || strings.Contains(list, "you-re-the-new") {
		t.Fatalf("list should show only the display name:\n%s", list)
	}
	if !projectMatchesFilter(selected, "marketing") || !projectMatchesFilter(selected, "you-re") {
		t.Fatal("filter should match both the display name and branch")
	}

	// Submitting the automatic name clears the override.
	m.openRenameDialog(selected, "")
	save(branch)
	stored, err := st.GetProjectSummary(ctx, path, false)
	if err != nil || stored.DisplayName != "" {
		t.Fatalf("display name = %q, err = %v, want cleared", stored.DisplayName, err)
	}
}

func TestRenameAgentTaskUpdatesTitle(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "lcr.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	task, err := st.CreateAgentTask(ctx, model.CreateAgentTaskInput{Title: "You're the new", WorkspacePath: "/tmp/task-ws"})
	if err != nil {
		t.Fatal(err)
	}
	m := Model{ctx: ctx, svc: service.New(config.Default(), st, events.NewBus(), nil), openAgentTasks: []model.AgentTask{task}, visibility: visibilityAllFolders}
	m.rebuildProjectList(task.WorkspacePath)
	updated, cmd := m.dispatchCommand(commands.Invocation{Kind: commands.KindRename, Message: "Marketing"})
	if cmd == nil {
		t.Fatalf("expected rename command; status %q", updated.(Model).status)
	}
	updated, _ = updated.(Model).applyProjectRenamed(cmd().(projectRenamedMsg))
	got, _ := updated.(Model).selectedProject()
	if got.Name != "Marketing" {
		t.Fatalf("task name = %q, want Marketing", got.Name)
	}
}
