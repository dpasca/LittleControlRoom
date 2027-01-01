package boss

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/uistyle"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// RenderControlConfirmationDialog renders a validated control proposal without
// requiring a Chat model or making Chat own the confirmation lifecycle.
func RenderControlConfirmationDialog(inv control.Invocation, preview string, bodyW, bodyH int) (string, error) {
	normalized, err := control.ValidateInvocation(inv)
	if err != nil {
		return "", err
	}
	m := Model{
		pendingControl: &ControlProposal{
			Invocation: copyControlInvocation(normalized),
			Preview:    strings.TrimSpace(preview),
		},
	}
	return m.renderControlConfirmationDialog(bodyW, bodyH), nil
}

// RenderCollaborationConfirmationDialog reserves space for the action legend,
// including when the prompt must be clipped on short screens.
func RenderCollaborationConfirmationDialog(inv control.Invocation, origin string, busy bool, errorText string, bodyW, bodyH int) (string, error) {
	normalized, err := control.ValidateInvocation(inv)
	if err != nil {
		return "", err
	}
	input, err := engineerSendPromptInputFromInvocation(normalized)
	if err != nil {
		return "", err
	}
	panelW := minInt(bodyW-4, 88)
	width := bossPanelInnerWidth(panelW)
	lines := []string{
		renderBossControlDetail("From", filepath.Base(origin)+" ("+origin+")", width),
		renderBossControlDetail("To", filepath.Base(input.ProjectPath)+" ("+input.ProjectPath+")", width),
		"",
	}
	for _, explanation := range []string{
		"Enter sends only this message.",
		"a also allows future messages in both directions, including future sessions.",
		"Manage or revoke with /collab in either project.",
		"Other approvals and task scope still apply.",
	} {
		lines = append(lines, wrappedBlockLines(explanation, width)...)
	}
	sessionLabel := input.TargetSessionID
	if input.FollowCurrentSession {
		sessionLabel = "currently open session (waits if none is open)"
	}
	lines = append(lines, "", renderBossControlDetail("Session", input.Provider.Label()+" / "+sessionLabel, width),
		bossControlSectionStyle.Render("Prompt"), renderBossControlPromptBox(input.Prompt, width))
	content := strings.Join(lines, "\n")
	footer := renderCollaborationActions(width, busy)
	if busy {
		footer = fitLine("Saving collaboration approval...", width) + "\n" + footer
	} else if errorText != "" {
		footer = fitLine(errorText, width) + "\n" + footer
	}
	footer = bossControlSectionStyle.Render(strings.Repeat("─", width)) + "\n" + footer
	footerH := countBlockLines(footer)
	panelH := minInt(countBlockLines(content)+footerH+4, maxInt(8, bodyH-2))
	contentH := maxInt(0, panelH-4-footerH)
	content = fitRenderedBlock(content, width, contentH)
	if contentH > 0 {
		content += "\n"
	}
	content += footer
	return renderBossControlPanel("Project Collaboration", content, panelW, panelH), nil
}

func renderCollaborationActions(width int, busy bool) string {
	actions := []struct {
		key, label string
		tone       uistyle.DialogActionTone
	}{
		{"Enter", "send once", uistyle.DialogActionPrimary},
		{"a", "always allow this pair", uistyle.DialogActionSecondary},
		{"Esc", "cancel", uistyle.DialogActionCancel},
	}
	var rows []string
	row := ""
	for _, action := range actions {
		if busy {
			action.tone = uistyle.DialogActionDisabled
		}
		chip := renderBossControlAction(action.key, action.label, action.tone)
		if row != "" && lipgloss.Width(row)+3+lipgloss.Width(chip) > width {
			rows = append(rows, row)
			row = ""
		}
		if row != "" {
			row += "   "
		}
		row += chip
	}
	rows = append(rows, row)
	return strings.Join(rows, "\n")
}

func (m Model) renderControlConfirmationOverlay(body string, bodyW, bodyH int) string {
	panel := m.renderControlConfirmationDialog(bodyW, bodyH)
	panelW := lipgloss.Width(panel)
	panelH := lipgloss.Height(panel)
	left := maxInt(0, (bodyW-panelW)/2)
	top := maxInt(0, minInt((bodyH-panelH)/3, bodyH-panelH))
	return overlayBossBlock(body, panel, bodyW, bodyH, left, top)
}

func (m Model) renderControlConfirmationDialog(bodyW, bodyH int) string {
	if m.pendingControl != nil && scrollableTodoConfirmation(m.pendingControl.Invocation) {
		panel, _, err := RenderPermissionConfirmationDialog(control.Operation{Source: "chat", Invocation: m.pendingControl.Invocation}, PermissionConfirmationOptions{Preview: m.pendingControl.Preview, ScrollOffset: m.controlScrollOffset}, bodyW, bodyH)
		if err == nil {
			return panel
		}
	}
	panelW := minInt(bodyW, minInt(maxInt(58, bodyW-10), 88))
	panelInnerW := maxInt(28, panelW-4)
	content := m.renderControlConfirmationContent(panelInnerW)
	panelH := maxInt(12, countBlockLines(content)+4)
	if bodyH > 0 {
		panelH = minInt(panelH, maxInt(8, bodyH-2))
	}
	if m.pendingControl != nil && m.pendingControl.Invocation.Capability == control.CapabilityEngineerSendPrompt {
		// Keep the actions visible even when a long prompt fills the panel.
		if i := strings.LastIndex(content, "\n"); i >= 0 {
			content = fitRenderedBlock(content[:i], panelInnerW, panelH-5) + content[i:]
		}
	}
	return renderBossControlPanel(m.controlConfirmationTitle(), content, panelW, panelH)
}

func scrollableTodoConfirmation(inv control.Invocation) bool {
	switch inv.Capability {
	case control.CapabilityTodoAdd, control.CapabilityTodoCreateWorktreeAndStartEngineer, control.CapabilityTodoRepairOwner, control.CapabilityManagerSchedule, control.CapabilityManagerScheduleStop, control.CapabilityManagerScheduleMove:
		return true
	case control.CapabilityEngineerSendPrompt:
		input, err := engineerSendPromptInputFromInvocation(inv)
		return err == nil && input.TodoID > 0
	default:
		return false
	}
}

func (m Model) controlConfirmationTitle() string {
	if m.pendingControl == nil {
		return "Control Action"
	}
	switch m.pendingControl.Invocation.Capability {
	case control.CapabilityManagerSchedule:
		return "Recurring Manager Check"
	case control.CapabilityManagerScheduleMove:
		return "Move Recurring Manager Check"
	case control.CapabilityManagerScheduleStop:
		return "Stop Recurring Manager Check"
	case control.CapabilityWorktreeRemove:
		return "Delete Worktree"
	case control.CapabilityEngineerSendPrompt:
		return "Engineer Handoff"
	case control.CapabilityProjectCreateAndStartEngineer:
		return "Repository Setup & Work"
	case control.CapabilityProjectSetCategory:
		return "Project Category"
	case control.CapabilityTodoCreateWorktreeAndStartEngineer:
		return "Tracked Engineer Task"
	case control.CapabilityAgentTaskCreate, control.CapabilityAgentTaskContinue:
		return "Engineer Task"
	case control.CapabilityGitPrepareCommit:
		return "Commit Preview"
	case control.CapabilityGitSubmoduleAlign:
		return "Align Submodule Worktree"
	default:
		return "Confirm Control Action"
	}
}

func (m Model) renderControlConfirmationContent(width int) string {
	if m.pendingControl == nil {
		return ""
	}
	input, err := engineerSendPromptInputFromInvocation(m.pendingControl.Invocation)
	if err == nil {
		return renderEngineerSendPromptConfirmation(input, canChooseEngineerHandoffModel(m.pendingControl.Invocation), width)
	}
	return m.renderStructuredControlConfirmationContent(width)
}

func canChooseEngineerHandoffModel(inv control.Invocation) bool {
	if control.IsExternalOperationID(inv.RequestID) {
		return false
	}
	input, err := engineerSendPromptInputFromInvocation(inv)
	return err == nil && !input.Scheduled() && !input.FollowCurrentSession && input.TargetSessionID == "" && !input.SelectModel
}

func renderEngineerSendPromptConfirmation(input control.EngineerSendPromptInput, chooseModel bool, width int) string {
	provider := input.Provider.Label()
	if input.Provider == control.ProviderAuto {
		provider = "Auto"
	}
	target := firstNonEmpty(input.ProjectName, input.ProjectPath)
	if target == "" {
		target = "selected project"
	}
	mode := "resume or open"
	if input.SessionMode == control.SessionModeNew {
		mode = "start fresh"
	} else if input.SessionMode == control.SessionModeStartIfClosed {
		mode = "Use open session or start a fresh one if closed"
	}
	visibility := "background"
	if input.Reveal {
		visibility = "show after send"
	}

	headline := "Routine handoff: send a message to an engineer session"
	if input.SessionMode == control.SessionModeStartIfClosed {
		headline = "Assignment with permission to launch the recipient"
	}
	if input.Scheduled() {
		headline = "Scheduled wakeup: resume an engineer session later, possibly while you are away"
	}
	modelLabel := engineerModelSelectionLabel(input.EngineerModelSelection)
	if input.EngineerModelSelection == (control.EngineerModelSelection{}) {
		switch {
		case input.TargetSessionID != "" || input.FollowCurrentSession:
			modelLabel = "Recipient's session model"
		case input.SessionMode == control.SessionModeNew:
			modelLabel = "Launch default"
		default:
			modelLabel = "Session model or launch default"
		}
	}
	lines := []string{
		bossControlNoticeStyle.Render(fitLine(headline, width)),
		"",
		renderBossControlPath("Repository TODO owner", firstNonEmpty(input.TodoOwnerPath, "no TODO tracking"), width),
		renderBossControlPath("Worker destination", firstNonEmpty(input.DestinationPath, input.ProjectPath, target), width),
		renderBossControlDetail("Provider", provider, width),
		renderBossControlDetail("Project", target, width),
		renderBossControlDetail("Mode", mode, width),
		renderBossControlDetail("Model / effort", modelLabel, width),
		renderBossControlDetail("View", visibility, width),
	}
	if input.TargetSessionID != "" {
		lines = append(lines, renderBossControlDetail("Session", input.TargetSessionID, width))
	}
	if input.FollowCurrentSession {
		lines = append(lines, renderBossControlDetail("Session", "Currently open session; waits if none is open", width))
	}
	if input.TodoID > 0 {
		lines = append(lines, renderBossControlDetail("TODO", controlTodoLabel(input.TodoID, input.TodoLabel, input.TodoText), width))
	}
	lines = append(lines, renderWakeupConfirmationLines(input, width)...)
	sendLabel := "send"
	if input.Scheduled() {
		sendLabel = "schedule"
	}
	actions := []string{renderBossControlAction("Enter", sendLabel, uistyle.DialogActionPrimary)}
	if chooseModel {
		actions = append(actions, renderBossControlAction("m", "choose model", uistyle.DialogActionNavigate))
	}
	actions = append(actions, renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel))
	lines = append(lines,
		"",
		bossControlSectionStyle.Render(fitLine("Prompt", width)),
		renderBossControlPromptBox(input.Prompt, width),
		"",
		strings.Join(actions, "   "),
	)
	return strings.Join(lines, "\n")
}

func (m Model) renderStructuredControlConfirmationContent(width int) string {
	if m.pendingControl == nil {
		return ""
	}
	switch m.pendingControl.Invocation.Capability {
	case control.CapabilityManagerSchedule:
		var input control.ManagerScheduleInput
		if json.Unmarshal(m.pendingControl.Invocation.Args, &input) == nil {
			lines := []string{
				renderBossControlPath("Manager checkout", input.ProjectPath, width),
				renderBossControlPath("Wake policy", input.WakePolicy(), width),
				renderBossControlPath("Role revision", fmt.Sprintf("%s / %d", input.Role, input.Revision), width),
				renderBossControlPath("Exact session", input.Provider.Label()+" / "+input.SessionID, width),
				renderBossControlPath("Cadence", fmt.Sprintf("%s for %d days, ending earlier if the designation expires", input.Cadence(), input.Days), width),
			}
			lines = append(lines, wrappedBlockLines("Read-only duty. No tool approvals, fallback session, or catch-up after the 15-minute grace window.", width)...)
			lines = append(lines, bossControlSectionStyle.Render("Duty"))
			lines = append(lines, wrappedBlockLines(input.Duty, width)...)
			return strings.Join(lines, "\n")
		}
	case control.CapabilityManagerScheduleMove:
		var move control.ManagerScheduleMoveInput
		if json.Unmarshal(m.pendingControl.Invocation.Args, &move) == nil && move.Review != nil {
			spec := move.Review.Spec
			lines := []string{
				renderBossControlPath("Schedule", move.ID+" / "+move.Review.State, width),
				renderBossControlPath("Manager checkout", spec.ProjectPath, width),
				renderBossControlPath("Role revision", fmt.Sprintf("%s / %d", spec.Role, spec.Revision), width),
				renderBossControlPath("From", move.Provider.Label()+" / "+move.FromSessionID, width),
				renderBossControlPath("To", move.Provider.Label()+" / "+move.SessionID, width),
				renderBossControlPath("Cadence", spec.Cadence(), width),
				renderBossControlPath("Ends", time.Unix(move.Review.ExpiresAt, 0).Format(time.RFC3339), width),
				renderBossControlPath("Wake policy", spec.WakePolicy(), width),
				renderBossControlPath("Read-only duty", spec.Duty, width),
			}
			lines = append(lines, wrappedBlockLines("Move future checks only. No replay, extension or new permissions.", width)...)
			return strings.Join(lines, "\n")
		}
	case control.CapabilityManagerScheduleStop:
		var input control.ManagerScheduleStopInput
		if json.Unmarshal(m.pendingControl.Invocation.Args, &input) == nil {
			return renderBossControlDetail("Schedule", input.ID, width) + "\n" + renderBossControlDetail("Action", input.Action, width)
		}
	case control.CapabilityAgentTaskCreate:
		var input control.AgentTaskCreateInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			capabilities := strings.Join(input.Capabilities, ", ")
			if capabilities == "" {
				capabilities = "none"
			}
			lines := []string{
				bossControlNoticeStyle.Render(fitLine("Routine handoff: create an agent task", width)),
				"",
				renderBossControlDetail("Task", input.Title, width),
				renderBossControlDetail("Kind", string(input.Kind), width),
				renderBossControlDetail("Structured results", fmt.Sprintf("%t", input.StructuredResults), width),
				renderBossControlDetail("Repository ownership", taskRepositoryWriteLabel(input.RepositoryWrite), width),
				renderBossControlDetail("Provider", input.Provider.Label(), width),
				renderBossControlDetail("Model / effort", engineerModelSelectionLabel(input.EngineerModelSelection), width),
				renderBossControlDetail("Caps", capabilities, width),
			}
			if input.AfterTaskStopped != "" {
				lines = append(lines, renderBossControlDetail("After worker stops", input.AfterTaskStopped, width))
			}
			lines = append(lines, "")
			lines = append(lines, wrappedBlockLines(agentTaskCorrectionGrantLabel(input.MaxCorrections), width)...)
			lines = append(lines, wrappedBlockLines(agentTaskBrowserPreflight, width)...)
			lines = append(lines,
				"",
				bossControlSectionStyle.Render(fitLine("Prompt", width)),
				renderBossControlPromptBox(input.Prompt, width),
				"",
				strings.Join([]string{
					renderBossControlAction("Enter", "run", uistyle.DialogActionPrimary),
					renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
				}, "   "),
			)
			return strings.Join(lines, "\n")
		}
	case control.CapabilityAgentTaskContinue:
		var input control.AgentTaskContinueInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			lines := []string{
				bossControlNoticeStyle.Render(fitLine("Routine handoff: continue an agent task", width)),
				"",
				renderBossControlDetail("Task", input.TaskID, width),
				renderBossControlDetail("Provider", input.Provider.Label(), width),
				renderBossControlDetail("Model / effort", taskContinuationModelLabel(input.EngineerModelSelection), width),
				renderBossControlDetail("Mode", string(input.SessionMode), width),
				"",
				bossControlSectionStyle.Render(fitLine("Prompt", width)),
				renderBossControlPromptBox(input.Prompt, width),
				"",
				strings.Join([]string{
					renderBossControlAction("Enter", "run", uistyle.DialogActionPrimary),
					renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
				}, "   "),
			}
			return strings.Join(lines, "\n")
		}
	case control.CapabilityAgentTaskClose:
		var input control.AgentTaskCloseInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			sessionAction := fmt.Sprintf("close: %t", input.CloseSession)
			if input.StopSession {
				sessionAction = "Interrupt worker, close session and stop managed runtimes; preserve files"
			}
			lines := []string{
				bossControlNoticeStyle.Render(fitLine("External action: close an agent task", width)),
				"",
				renderBossControlDetail("Task", input.TaskID, width),
				renderBossControlDetail("Status", string(input.Status), width),
				renderBossControlDetail("Session", sessionAction, width),
				"",
				bossControlSectionStyle.Render(fitLine("Summary", width)),
				renderBossControlPromptBox(input.Summary, width),
				"",
				strings.Join([]string{
					renderBossControlAction("Enter", "run", uistyle.DialogActionPrimary),
					renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
				}, "   "),
			}
			return strings.Join(lines, "\n")
		}
	case control.CapabilityWorktreeRemove:
		var input control.WorktreeRemoveInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			return renderWorktreeRemoveConfirmation(input, width)
		}
	case control.CapabilityGitSubmoduleAlign:
		var input control.GitSubmoduleAlignInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			return renderGitSubmoduleAlignConfirmation(input, m.pendingControl.Preview, width)
		}
	case control.CapabilityProjectArchive:
		var input control.ProjectArchiveInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			verb := "archive"
			if input.Action == control.ProjectArchiveActionUnarchive {
				verb = "unarchive"
			}
			target := firstNonEmpty(input.ProjectName, input.ProjectPath, "selected project")
			if len(input.Resources) > 0 {
				target = controlResourceSummary(input.Resources)
			}
			lines := []string{
				bossControlNoticeStyle.Render(fitLine("External action: "+verb+" project records", width)),
				"",
				renderBossControlDetail("Targets", target, width),
				renderBossControlDetail("Count", fmt.Sprintf("%d", maxInt(1, len(input.Resources))), width),
				"",
				strings.Join([]string{
					renderBossControlAction("Enter", verb, uistyle.DialogActionPrimary),
					renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
				}, "   "),
			}
			return strings.Join(lines, "\n")
		}
	case control.CapabilityProjectSetCategory:
		var input control.ProjectSetCategoryInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			target := firstNonEmpty(input.ProjectName, input.ProjectPath, "selected project")
			lines := []string{
				bossControlNoticeStyle.Render(fitLine("LCR organization only: register if needed and set category", width)),
				"",
				renderBossControlDetail("Project", target, width),
			}
			if input.ProjectPath != "" {
				lines = append(lines, renderBossControlDetail("Path", input.ProjectPath, width))
			}
			lines = append(lines,
				renderBossControlDetail("Category", input.CategoryName, width),
				renderBossControlDetail("Files", "unchanged", width),
				renderBossControlDetail("Project work", "none", width),
				"",
				strings.Join([]string{
					renderBossControlAction("Enter", "place", uistyle.DialogActionPrimary),
					renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
				}, "   "),
			)
			return strings.Join(lines, "\n")
		}
	case control.CapabilityTodoAdd:
		var input control.TodoAddInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			target := firstNonEmpty(input.ProjectName, input.ProjectPath, "selected project")
			lines := []string{
				bossControlNoticeStyle.Render(fitLine("External action: add a project TODO", width)),
				"",
				renderBossControlDetail("Project", target, width),
				renderBossControlPath("Requested checkout", input.ProjectPath, width),
				renderBossControlPath("Repository TODO owner", firstNonEmpty(input.TodoOwnerPath, "unresolved"), width),
				strings.Join(wrappedBlockLines("Create one TODO in this backlog; no worktree or engineer session is started.", width), "\n"),
				"",
				bossControlSectionStyle.Render(fitLine("TODO", width)),
				renderBossControlPromptBox(input.Text, width),
				"",
				strings.Join([]string{
					renderBossControlAction("Enter", "add", uistyle.DialogActionPrimary),
					renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
				}, "   "),
			}
			return strings.Join(lines, "\n")
		}
	case control.CapabilityProjectCreateAndStartEngineer:
		var input control.ProjectCreateAndStartEngineerInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			provider := input.Provider.Label()
			if input.Provider == control.ProviderAuto {
				provider = "Auto"
			}
			lines := []string{
				bossControlNoticeStyle.Render(fitLine("External action: set up a Git repository and start tracked work", width)),
				"",
				renderBossControlDetail("Repository", input.ProjectPath, width),
				renderBossControlDetail("Git", "register existing or initialize new", width),
				renderBossControlDetail("Workspace", "dedicated worktree", width),
				renderBossControlDetail("Engineer", provider, width),
				renderBossControlDetail("Model / effort", engineerModelSelectionLabel(input.EngineerModelSelection), width),
				"",
				bossControlSectionStyle.Render(fitLine("TODO", width)),
				renderBossControlPromptBox(input.TodoText, width),
			}
			if strings.TrimSpace(input.Prompt) != strings.TrimSpace(input.TodoText) {
				lines = append(lines,
					"",
					bossControlSectionStyle.Render(fitLine("Engineer request", width)),
					renderBossControlPromptBox(input.Prompt, width),
				)
			}
			lines = append(lines,
				"",
				strings.Join([]string{
					renderBossControlAction("Enter", "set up and start", uistyle.DialogActionPrimary),
					renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
				}, "   "),
			)
			return strings.Join(lines, "\n")
		}
	case control.CapabilityTodoCreateWorktreeAndStartEngineer:
		var input control.TodoCreateWorktreeAndStartEngineerInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			provider := input.Provider.Label()
			if input.Provider == control.ProviderAuto {
				provider = "Auto"
			}
			target := firstNonEmpty(input.ProjectName, input.ProjectPath, "selected project")
			effects := "Create one repository TODO, create a separate worktree, start one engineer."
			if input.TodoID > 0 {
				effects = fmt.Sprintf("Use existing TODO #%d, create a separate worktree, start one engineer; no new TODO.", input.TodoID)
			}
			lines := []string{
				bossControlNoticeStyle.Render(fitLine("External action: create tracked work in an isolated checkout", width)),
				"",
				renderBossControlPath("Repository TODO owner", firstNonEmpty(input.TodoOwnerPath, input.ProjectPath, "unresolved"), width),
				renderBossControlPath("Worker destination", firstNonEmpty(input.WorktreePath, "not yet fixed; allocated after confirmation"), width),
				strings.Join(wrappedBlockLines(effects, width), "\n"),
				renderBossControlDetail("Project", target, width),
				renderBossControlDetail("Workspace", "dedicated worktree", width),
				renderBossControlDetail("Engineer", provider, width),
				renderBossControlDetail("Model / effort", engineerModelSelectionLabel(input.EngineerModelSelection), width),
				"",
				bossControlSectionStyle.Render(fitLine("TODO", width)),
				renderBossControlPromptBox(input.TodoText, width),
			}
			if input.TodoID > 0 && input.TodoLabel != "" {
				lines = append(lines, renderBossControlPath("Existing TODO text", input.TodoLabel, width))
			}
			if strings.TrimSpace(input.Prompt) != strings.TrimSpace(input.TodoText) {
				lines = append(lines,
					"",
					bossControlSectionStyle.Render(fitLine("Engineer request", width)),
					renderBossControlPromptBox(input.Prompt, width),
				)
			}
			lines = append(lines,
				"",
				strings.Join([]string{
					renderBossControlAction("Enter", "start in worktree", uistyle.DialogActionPrimary),
					renderBossControlAction("q", "TODO only (new TODOs)", uistyle.DialogActionSecondary),
					renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
				}, "   "),
			)
			return strings.Join(lines, "\n")
		}
	case control.CapabilityTodoRepairOwner:
		var input control.TodoRepairOwnerInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			lines := []string{
				renderBossControlDetail("TODO", fmt.Sprintf("#%d", input.TodoID), width),
				renderBossControlPath("Expected owner", input.ExpectedOwnerPath, width),
				renderBossControlPath("Repository TODO owner", input.RepositoryPath, width),
			}
			lines = append(lines, wrappedBlockLines(m.pendingControl.Preview, width)...)
			lines = append(lines, wrappedBlockLines("Repair this TODO's owner and append its ordering. Retain ID, metadata, attachments, work state, checkout, provider, exact session, origin TODO and historical launch provenance. No checkout or session actions.", width)...)
			lines = append(lines, "", renderBossControlAction("Enter", "repair owner", uistyle.DialogActionPrimary)+"   "+renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel))
			return strings.Join(lines, "\n")
		}
	case control.CapabilityTodoComplete:
		var input control.TodoCompleteInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			target := firstNonEmpty(input.ProjectName, input.ProjectPath, "TODO project")
			lines := []string{
				bossControlNoticeStyle.Render(fitLine("External action: mark a project TODO complete", width)),
				"",
				renderBossControlDetail("Project", target, width),
				renderBossControlDetail("TODO", controlTodoLabel(input.TodoID, input.TodoLabel, input.TodoText), width),
			}
			if evidence := strings.TrimSpace(input.Evidence); evidence != "" {
				lines = append(lines,
					"",
					bossControlSectionStyle.Render(fitLine("Evidence", width)),
					renderBossControlPromptBox(evidence, width),
				)
			}
			lines = append(lines,
				"",
				strings.Join([]string{
					renderBossControlAction("Enter", "mark done", uistyle.DialogActionPrimary),
					renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
				}, "   "),
			)
			return strings.Join(lines, "\n")
		}
	case control.CapabilityGitPrepareCommit:
		var input control.GitPrepareCommitInput
		if err := json.Unmarshal(m.pendingControl.Invocation.Args, &input); err == nil {
			target := firstNonEmpty(input.ProjectName, input.ProjectPath, "selected project")
			mode := "commit"
			if input.PushAfterCommit {
				mode = "commit & push"
			}
			lines := []string{
				bossControlNoticeStyle.Render(fitLine("External action: open the normal commit preview", width)),
				"",
				renderBossControlDetail("Project", target, width),
				renderBossControlDetail("Mode", mode, width),
			}
			if message := strings.TrimSpace(input.Message); message != "" {
				lines = append(lines,
					"",
					bossControlSectionStyle.Render(fitLine("Message", width)),
					renderBossControlPromptBox(message, width),
				)
			}
			lines = append(lines,
				"",
				strings.Join([]string{
					renderBossControlAction("Enter", "open", uistyle.DialogActionPrimary),
					renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
				}, "   "),
			)
			return strings.Join(lines, "\n")
		}
	}
	return m.renderFallbackControlConfirmationContent(width)
}

func (m Model) renderFallbackControlConfirmationContent(width int) string {
	preview := strings.TrimSpace(m.pendingControl.Preview)
	if preview == "" {
		preview = "A control action is waiting for confirmation."
	}
	lines := []string{
		bossControlNoticeStyle.Render(fitLine("External action waiting for confirmation", width)),
		"",
		renderBossControlPromptBox(preview, width),
		"",
		strings.Join([]string{
			renderBossControlAction("Enter", "send", uistyle.DialogActionPrimary),
			renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
		}, "   "),
	}
	return strings.Join(lines, "\n")
}

func renderWorktreeRemoveConfirmation(input control.WorktreeRemoveInput, width int) string {
	lines := []string{
		bossControlNoticeStyle.Render("Permanently delete linked worktree"),
		"",
		ansi.Hardwrap(input.WorktreePath, width, true),
		"",
		strings.Join([]string{
			renderBossControlAction("Enter", "delete", uistyle.DialogActionCancel),
			renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
		}, "   "),
		"",
	}
	for _, text := range []string{
		"Deletes all contents: uncommitted files, untracked files, and build output. There is no recovery archive.",
		"Keeps branches, conversation history, and TODO completion state.",
		"Cleans Git registrations and LCR work state; closes idle embedded sessions.",
		"Moves the owning agent task and tasks launched from this checkout to Trash.",
		"Active engineers and runtimes are not stopped and may recreate files.",
	} {
		lines = append(lines, wrappedBlockLines(text, width)...)
	}
	return strings.Join(lines, "\n")
}

func renderGitSubmoduleAlignConfirmation(input control.GitSubmoduleAlignInput, preflight string, width int) string {
	fetch := "no"
	if input.FetchIfMissing {
		fetch = "allowed when the commit is missing"
	}
	target := "pinned gitlink"
	if input.TargetCommit != "" {
		target = input.TargetCommit
	}
	lines := []string{
		bossControlNoticeStyle.Render(fitLine("Write action: move one linked submodule worktree's HEAD", width)),
		"",
		renderBossControlDetail("Parent", input.ParentPath, width),
		renderBossControlDetail("Submodule", input.SubmodulePath, width),
		renderBossControlDetail("Target", target, width),
		renderBossControlDetail("Fetch", fetch, width),
	}
	if preflight = strings.TrimSpace(preflight); preflight != "" {
		// Not boxed: a box clips its tail, and the ancestry must stay readable.
		lines = append(lines, "", bossControlSectionStyle.Render(fitLine("Checked just now", width)))
		for _, line := range strings.Split(preflight, "\n") {
			lines = append(lines, wrappedBlockLines(line, width)...)
		}
	}
	lines = append(lines, "")
	for _, text := range []string{
		"Runs git checkout --detach in this worktree only. It never runs git submodule update or sync, never writes Git configuration, and leaves the canonical checkout and sibling worktrees alone.",
		"Everything is checked again when you confirm; a changed or unclean state refuses instead of moving.",
	} {
		lines = append(lines, wrappedBlockLines(text, width)...)
	}
	lines = append(lines, "", strings.Join([]string{
		renderBossControlAction("Enter", "align", uistyle.DialogActionPrimary),
		renderBossControlAction("Esc", "cancel", uistyle.DialogActionCancel),
	}, "   "))
	return strings.Join(lines, "\n")
}

func engineerSendPromptInputFromInvocation(inv control.Invocation) (control.EngineerSendPromptInput, error) {
	if inv.Capability != control.CapabilityEngineerSendPrompt {
		return control.EngineerSendPromptInput{}, fmt.Errorf("unsupported capability: %s", inv.Capability)
	}
	var input control.EngineerSendPromptInput
	if err := json.Unmarshal(inv.Args, &input); err != nil {
		return control.EngineerSendPromptInput{}, err
	}
	return input, nil
}

func renderBossControlPath(label, value string, width int) string {
	return strings.Join(wrappedBlockLines(label+": "+value, width), "\n")
}

func renderBossControlDetail(label, value string, width int) string {
	labelW := 10
	if width < 42 {
		labelW = 8
	}
	valueW := maxInt(8, width-labelW-2)
	left := bossControlLabelStyle.Width(labelW).Render(fitLine(label, labelW))
	right := bossControlValueStyle.Render(fitLine(value, valueW))
	return fitStyledLine(left+"  "+right, width)
}

func renderBossControlPromptBox(prompt string, width int) string {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		prompt = "(empty prompt)"
	}
	innerW := maxInt(8, width-2)
	lines := wrappedBlockLines(prompt, innerW)
	maxLines := 7
	if len(lines) > maxLines {
		lines = append(lines[:maxLines-1], "...")
	}
	for i, line := range lines {
		lines[i] = bossControlPromptStyle.Width(width).Render(fitStyledLine(" "+line, width))
	}
	return strings.Join(lines, "\n")
}

func renderBossControlAction(key, label string, tone uistyle.DialogActionTone) string {
	return uistyle.RenderDialogActionTone(key, label, tone, bossDialogActionFillStyle)
}

func renderBossControlPanel(title, content string, width, height int) string {
	width = maxInt(12, width)
	height = maxInt(4, height)
	innerWidth := bossPanelInnerWidth(width)
	innerHeight := maxInt(1, height-2)
	titleLine := bossControlTitleStyle.Render(fitLine(title, innerWidth))
	body := fitRenderedBlock(content, innerWidth, maxInt(0, innerHeight-2))
	rendered := bossControlPanelStyle.Width(bossPanelStyleWidth(width)).Height(innerHeight).Render(titleLine + "\n" + body)
	return fitRenderedBlock(rendered, width, height)
}

var (
	bossControlAccent       = lipgloss.Color("214")
	bossControlPanelStyle   = panelStyle.BorderForeground(bossControlAccent)
	bossControlTitleStyle   = lipgloss.NewStyle().Foreground(bossControlAccent).Background(bossPanelBackground).Bold(true)
	bossControlNoticeStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("16")).Background(bossControlAccent).Bold(true)
	bossControlSectionStyle = lipgloss.NewStyle().
				Foreground(bossControlAccent).
				Background(bossPanelBackground).
				Bold(true)
	bossControlLabelStyle = lipgloss.NewStyle().
				Foreground(lipgloss.Color("244")).
				Background(bossPanelBackground)
	bossControlValueStyle = lipgloss.NewStyle().
				Foreground(bossPanelText).
				Background(bossPanelBackground).
				Bold(true)
	bossControlPromptStyle = lipgloss.NewStyle().
				Foreground(bossPanelText).
				Background(lipgloss.Color("#101820"))
)

func engineerModelSelectionLabel(selection control.EngineerModelSelection) string {
	if selection.SelectModel {
		return "Choose before launch (model picker)"
	}
	if selection.Model == "" {
		return "Current defaults"
	}
	model := selection.Model
	if selection.ModelProvider != "" {
		model = selection.ModelProvider + "/" + model
	}
	effort := selection.ReasoningEffort
	if effort == "" {
		effort = "default effort"
	}
	return model + " / " + effort
}

func taskContinuationModelLabel(selection control.EngineerModelSelection) string {
	if selection.Model == "" && !selection.SelectModel {
		return "Keep the task's saved choice"
	}
	return engineerModelSelectionLabel(selection)
}

func taskRepositoryWriteLabel(enabled bool) string {
	if enabled {
		return "Exclusive managed writer; clean checkout required"
	}
	return "Existing task permissions (no write lease)"
}

func renderWakeupConfirmationLines(input control.EngineerSendPromptInput, width int) []string {
	if !input.Scheduled() {
		return nil
	}
	var lines []string
	if at, err := control.ParseWakeupTime(input.DeliverAt); err == nil && !at.IsZero() {
		lines = append(lines, renderBossControlDetail("Wakes at", at.Local().Format("Mon 2006-01-02 15:04 MST"), width))
		grace := input.MissedGraceMinutes
		if grace <= 0 {
			grace = control.DefaultWakeupGraceMinutes
		}
		lines = append(lines, renderBossControlDetail("If late", fmt.Sprintf("still runs within %d min; after that it is reported as missed", grace), width))
	}
	grant := control.UnattendedGrant{}
	if input.Unattended != nil {
		grant = *input.Unattended
	}
	lines = append(lines,
		renderBossControlDetail("Runs unattended", "Only while this Mac is awake and LCR is running", width),
		renderBossControlDetail("Authority", "Session "+grant.Summary(), width),
	)
	return lines
}
