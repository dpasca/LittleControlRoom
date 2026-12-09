package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/model"

	"github.com/charmbracelet/x/ansi"
)

func TestStartupSubtasksAppearWhileSavedSessionResumes(t *testing.T) {
	parent := model.ProjectSummary{Path: "/tmp/startup-parent", Name: "Parent", PresentOnDisk: true}
	task := model.AgentTask{
		ID: "agt_startup", Title: "Saved worker", Status: model.AgentTaskStatusActive,
		WorkspacePath: "/tmp/startup-agent-task", OriginProjectPath: parent.Path,
	}
	m := Model{startupAgentTasksPending: true, allProjects: []model.ProjectSummary{parent}, visibility: visibilityAllFolders}
	m.rebuildProjectList(parent.Path)
	m.beginRestartWarmup([]restartWarmupEntry{{ProjectPath: task.WorkspacePath, Provider: codexapp.ProviderCodex}})
	if header := ansi.Strip(m.renderTopStatusLine(80)); !strings.Contains(header, "Loading subtasks") ||
		!strings.Contains(header, "Resuming sessions") {
		t.Fatalf("startup should show both pending operations: %q", header)
	}
	sidebar := func(m Model) string {
		return ansi.Strip(strings.Join(m.renderEmbeddedSidebarProcessSection(codexapp.Snapshot{}, parent.Path, 45), "\n"))
	}
	if text := sidebar(m); !strings.Contains(text, "Loading subtasks") || strings.Contains(text, "No active project processes") {
		t.Fatalf("sidebar should show loading before the task rows arrive:\n%s", text)
	}
	updated, _ := m.Update(startupAgentTasksMsg{tasks: []model.AgentTask{task}})
	got := updated.(Model)
	if header := ansi.Strip(got.renderTopStatusLine(80)); strings.Contains(header, "Loading subtasks") ||
		!strings.Contains(header, "Resuming sessions") {
		t.Fatalf("session should still show as resuming after the subtask list loads: %q", header)
	}
	if rows := ansi.Strip(got.renderProjectList(140, 12)); !strings.Contains(rows, "Saved worker") ||
		!strings.Contains(rows, "Resuming saved session") {
		t.Fatalf("the saved task should be visible before the provider resumes:\n%s", rows)
	}
	if text := sidebar(got); !strings.Contains(text, "resuming Saved worker") || strings.Contains(text, "Loading subtasks") {
		t.Fatalf("sidebar should show the same task as resuming:\n%s", text)
	}
}

func TestStartupSubtaskReadFailureAndRecoveryAreVisible(t *testing.T) {
	m := Model{startupAgentTasksPending: true}
	updated, _ := m.Update(startupAgentTasksMsg{err: errors.New("database busy")})
	got := updated.(Model)
	if notice := ansi.Strip(got.startupAgentTasksNotice()); !strings.Contains(notice, "Subtasks unavailable") ||
		strings.Contains(notice, "Loading subtasks") {
		t.Fatalf("a failed load should stop showing progress: %q", notice)
	}
	updated, _ = got.Update(projectsMsg{})
	got = updated.(Model)
	if notice := got.startupAgentTasksNotice(); notice != "" {
		t.Fatalf("successful refresh should clear the startup error: %q", notice)
	}
	removed := model.AgentTask{ID: "agt_stale", Title: "Old task", Status: model.AgentTaskStatusActive, WorkspacePath: "/tmp/startup-stale"}
	updated, _ = got.Update(startupAgentTasksMsg{tasks: []model.AgentTask{removed}})
	if tasks := updated.(Model).openAgentTasks; len(tasks) != 0 {
		t.Fatalf("late startup read should not replace the current list: %+v", tasks)
	}
}

// A reload issued before a task was created must not drop that task when its
// stale snapshot lands after the creation.
func TestStaleProjectsReloadKeepsTaskCreatedWhileInFlight(t *testing.T) {
	m := Model{sortMode: sortByAttention, visibility: visibilityAIFolders}
	staleReload := m.loadProjectsMsgRevisionForTest()

	task := model.AgentTask{
		ID:            "agt_created_during_reload",
		Title:         "Director review",
		Status:        model.AgentTaskStatusActive,
		WorkspacePath: "/tmp/lcroom-agent-task-during-reload",
		CreatedAt:     time.Date(2026, 11, 20, 20, 40, 33, 0, time.UTC),
	}
	m.upsertOpenAgentTask(task)

	updated, _ := m.Update(projectsMsg{agentTaskRevision: staleReload})
	got := updated.(Model)
	if _, ok := got.agentTaskForProjectPath(task.WorkspacePath); !ok {
		t.Fatalf("stale reload dropped a task created while it was in flight: %#v", got.openAgentTasks)
	}
	if len(got.projects) != 1 || got.projects[0].Path != task.WorkspacePath {
		t.Fatalf("project rows = %#v, want the created task", got.projects)
	}

	// A reload issued after the creation is authoritative again.
	fresh := got.loadProjectsMsgRevisionForTest()
	updated, _ = got.Update(projectsMsg{agentTaskRevision: fresh})
	got = updated.(Model)
	if len(got.openAgentTasks) != 0 || len(got.agentTaskLocalChanges) != 0 {
		t.Fatalf("fresh reload should replace local edits, tasks=%#v changes=%#v", got.openAgentTasks, got.agentTaskLocalChanges)
	}
}

func TestStaleProjectsReloadDoesNotResurrectRemovedTask(t *testing.T) {
	task := model.AgentTask{
		ID:            "agt_closed_during_reload",
		Status:        model.AgentTaskStatusActive,
		WorkspacePath: "/tmp/lcroom-agent-task-closed",
	}
	m := Model{sortMode: sortByAttention, visibility: visibilityAIFolders, openAgentTasks: []model.AgentTask{task}}
	staleReload := m.loadProjectsMsgRevisionForTest()

	archived := task
	archived.Status = model.AgentTaskStatusArchived
	m.upsertOpenAgentTask(archived)

	updated, _ := m.Update(projectsMsg{agentTaskRevision: staleReload, openAgentTasks: []model.AgentTask{task}})
	got := updated.(Model)
	if _, ok := got.agentTaskForProjectPath(task.WorkspacePath); ok {
		t.Fatalf("stale reload resurrected a task archived while it was in flight")
	}
}

// loadProjectsMsgRevisionForTest returns the task revision a reload command
// issued now would carry.
func (m Model) loadProjectsMsgRevisionForTest() uint64 {
	return m.loadProjects(time.Second).agentTaskRevision
}

func TestEmbeddedSidebarListsAgentTasksDelegatedFromSession(t *testing.T) {
	projectPath := "/tmp/lcr-sidebar-demo"
	m := testEmbeddedSidebarModel(projectPath)
	snapshot := testEmbeddedSidebarSnapshot(projectPath)
	m.openAgentTasks = []model.AgentTask{
		{
			ID:                 "agt_from_worktree",
			Title:              "Facing a new reality — director review",
			Status:             model.AgentTaskStatusActive,
			WorkspacePath:      "/tmp/lcroom-agent-task-1",
			OriginProjectPath:  "/tmp/lcr-sidebar",
			OriginWorktreePath: projectPath,
		},
		{
			ID:              "agt_from_session",
			Title:           "Session follow-up",
			Status:          model.AgentTaskStatusWaiting,
			WorkspacePath:   "/tmp/lcroom-agent-task-2",
			OriginSessionID: snapshot.ThreadID,
		},
		{
			ID:                "agt_elsewhere",
			Title:             "Unrelated work",
			Status:            model.AgentTaskStatusActive,
			WorkspacePath:     "/tmp/lcroom-agent-task-3",
			OriginProjectPath: "/tmp/other-project",
		},
		{
			ID:                 "agt_finished",
			Title:              "Finished review",
			Status:             model.AgentTaskStatusCompleted,
			WorkspacePath:      "/tmp/lcroom-agent-task-4",
			OriginWorktreePath: projectPath,
		},
	}

	rendered := ansi.Strip(strings.Join(m.renderEmbeddedSidebarProcessSection(snapshot, projectPath, 46), "\n"))
	for _, want := range []string{"Facing a new reality", "review Session follow-up"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("process section missing delegated task %q:\n%s", want, rendered)
		}
	}
	for _, unwanted := range []string{"Unrelated work", "Finished review", "No active project processes"} {
		if strings.Contains(rendered, unwanted) {
			t.Fatalf("process section should not show %q:\n%s", unwanted, rendered)
		}
	}

	detail := ansi.Strip(strings.Join(m.embeddedSidebarProcessDetailRows(snapshot, projectPath, 46, 0), "\n"))
	for _, want := range []string{"agt_from_worktree", "agt_from_session", "Open it from the project list"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("process detail missing %q:\n%s", want, detail)
		}
	}
	for _, row := range m.embeddedSidebarProcessDetailRows(snapshot, projectPath, 32, 0) {
		if ansi.StringWidth(row) > 32 {
			t.Fatalf("delegated task detail overflows narrow sidebar: %q", row)
		}
	}
}
