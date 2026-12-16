package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"lcroom/internal/commands"
	"lcroom/internal/model"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const renameCharLimit = 120

type renameDialogState struct {
	ProjectPath string
	AgentTaskID string // set when the row is a delegated task, whose title is edited
	DefaultName string
	Input       textinput.Model
	Submitting  bool
	Error       string
}

type projectRenamedMsg struct {
	projectPath string
	name        string
	task        *model.AgentTask
	err         error
}

func (m Model) handleRenameCommand(inv commands.Invocation) (tea.Model, tea.Cmd) {
	project, ok := m.selectedProject()
	if !ok {
		m.status = "No project selected"
		return m, nil
	}
	if _, pending := m.todoPendingLaunchForProjectPath(project.Path); pending {
		m.status = "Wait for the worktree to be created before renaming it"
		return m, nil
	}
	taskID := ""
	if task, ok := m.agentTaskForProjectPath(project.Path); ok {
		taskID = task.ID
	}
	if inv.Clear && taskID != "" {
		m.status = "Agent tasks need a title; use /rename <name>"
		return m, nil
	}
	if name := strings.TrimSpace(inv.Message); inv.Clear || name != "" {
		if len([]rune(name)) > renameCharLimit {
			m.status = fmt.Sprintf("Name is too long (max %d characters)", renameCharLimit)
			return m, nil
		}
		m.status = "Renaming..."
		return m, m.renameProjectCmd(project.Path, taskID, name)
	}
	return m, m.openRenameDialog(project, taskID)
}

func (m *Model) openRenameDialog(project model.ProjectSummary, taskID string) tea.Cmd {
	defaultName := project.Name
	if project.WorktreeKind == model.WorktreeKindLinked && taskID == "" {
		defaultName = projectWorktreeLabel(project)
	}
	input := textinput.New()
	input.Prompt = ""
	input.Placeholder = defaultName
	input.CharLimit = renameCharLimit
	input.Width = 60
	input.SetValue(projectListName(project, defaultName))
	input.CursorEnd()
	m.renameDialog = &renameDialogState{
		ProjectPath: project.Path,
		AgentTaskID: taskID,
		DefaultName: defaultName,
		Input:       input,
	}
	m.commandMode = false
	m.err = nil
	m.status = "Editing display name"
	return m.renameDialog.Input.Focus()
}

func (m Model) updateRenameDialogMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	dialog := m.renameDialog
	if dialog == nil || dialog.Submitting {
		return m, nil
	}
	switch msg.String() {
	case "esc":
		m.renameDialog = nil
		m.status = "Rename canceled"
		return m, nil
	case "enter":
		name := strings.TrimSpace(dialog.Input.Value())
		if dialog.AgentTaskID != "" {
			if name == "" {
				dialog.Error = "Agent tasks need a title"
				return m, nil
			}
		} else if name == dialog.DefaultName {
			// Keep following the automatic name instead of freezing it.
			name = ""
		}
		dialog.Submitting = true
		dialog.Error = ""
		m.status = "Renaming..."
		return m, m.renameProjectCmd(dialog.ProjectPath, dialog.AgentTaskID, name)
	}
	var cmd tea.Cmd
	dialog.Input, cmd = dialog.Input.Update(msg)
	dialog.Error = ""
	return m, cmd
}

func (m Model) renameProjectCmd(projectPath, taskID, name string) tea.Cmd {
	svc := m.svc
	name = strings.Join(strings.Fields(name), " ")
	return func() tea.Msg {
		result := projectRenamedMsg{projectPath: projectPath, name: name}
		if svc == nil {
			result.err = fmt.Errorf("service unavailable")
			return result
		}
		ctx, cancel := m.actionContext(tuiQuickActionTimeout)
		defer cancel()
		if taskID != "" {
			task, err := svc.RenameAgentTask(ctx, taskID, name)
			if err == nil {
				result.task = &task
			}
			result.err = err
		} else {
			result.err = svc.SetProjectDisplayName(ctx, projectPath, name)
		}
		result.err = timeoutActionError(result.err, tuiQuickActionTimeout, "saving the display name")
		return result
	}
}

func (m Model) applyProjectRenamed(msg projectRenamedMsg) (tea.Model, tea.Cmd) {
	dialogMatches := m.renameDialog != nil && m.renameDialog.ProjectPath == msg.projectPath
	if msg.err != nil {
		if dialogMatches {
			m.renameDialog.Submitting = false
			m.renameDialog.Error = msg.err.Error()
		}
		m.reportError("Rename failed", msg.err, msg.projectPath)
		return m, nil
	}
	if dialogMatches {
		m.renameDialog = nil
	}
	if msg.task != nil {
		m.upsertOpenAgentTask(*msg.task)
	} else {
		path := normalizeProjectPath(msg.projectPath)
		for _, projects := range [][]model.ProjectSummary{m.allProjects, m.archivedProjects, m.projects} {
			for i := range projects {
				if normalizeProjectPath(projects[i].Path) == path {
					projects[i].DisplayName = msg.name
				}
			}
		}
		if normalizeProjectPath(m.detail.Summary.Path) == path {
			m.detail.Summary.DisplayName = msg.name
		}
	}
	m.rebuildProjectList(m.currentSelectedProjectPath())
	if msg.name == "" {
		m.status = "Restored the automatic name"
	} else {
		m.status = fmt.Sprintf("Renamed to %q", msg.name)
	}
	return m, m.requestProjectInvalidationCmd(invalidateProjectStructure(msg.projectPath))
}

func (m Model) renderRenameOverlay(body string, width, height int) string {
	dialog := m.renameDialog
	if dialog == nil {
		return body
	}
	panelWidth := min(width, min(max(58, width-10), 84))
	innerWidth := max(26, panelWidth-4)
	hint := "Changes only the name shown in Little Control Room. Leave it empty to restore the automatic name."
	if dialog.AgentTaskID != "" {
		hint = "Changes this delegated task's title."
	}
	input := dialog.Input
	input.Width = max(16, innerWidth-2)
	lines := []string{
		commandPaletteTitleStyle.Render("Rename"),
		commandPaletteHintStyle.Width(innerWidth).Render(hint),
		"",
		detailField("Automatic name", detailValueStyle.Render(truncateText(dialog.DefaultName, max(10, innerWidth-16)))),
		detailField("Folder", detailMutedStyle.Render(truncateText(filepath.Base(dialog.ProjectPath), max(10, innerWidth-8)))),
		"",
		detailLabelStyle.Render("Display name:"),
		input.View(),
		"",
	}
	if dialog.AgentTaskID != "" {
		lines[3] = detailField("Current title", detailValueStyle.Render(truncateText(dialog.DefaultName, max(10, innerWidth-15))))
	}
	if dialog.Error != "" {
		lines = append(lines, detailDangerStyle.Width(innerWidth).Render(dialog.Error), "")
	}
	if dialog.Submitting {
		lines = append(lines, detailMutedStyle.Render("Saving..."))
	} else {
		lines = append(lines,
			renderDialogAction("Enter", "save", commitActionKeyStyle, commitActionTextStyle),
			renderDialogAction("Esc", "cancel", cancelActionKeyStyle, cancelActionTextStyle))
	}
	panel := renderDialogPanel(panelWidth, innerWidth, strings.Join(lines, "\n"))
	left := max(0, (width-lipgloss.Width(panel))/2)
	top := max(0, (height-lipgloss.Height(panel))/4)
	return overlayBlock(body, panel, width, height, left, top)
}
