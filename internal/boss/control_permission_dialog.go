package boss

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"lcroom/internal/control"
	"lcroom/internal/uistyle"
)

type PermissionConfirmationOptions struct {
	Preview      string
	Busy         bool
	ErrorText    string
	ScrollOffset int
	ShowDetails  bool
	// Selected indexes PermissionChoices for the same operation.
	Selected int
	// StandingUnavailable explains why saving a standing permission is not
	// offered for this request even though its arguments are otherwise eligible.
	StandingUnavailable string
	// WorkerDelegationEligible is host-verified persisted parent-task ownership.
	WorkerDelegationEligible bool
	// WorkerCleanupEligible is host-verified persisted task ownership.
	WorkerCleanupEligible     bool
	ReviewedCorrectionPreview string
	AcceptedFollowUpPreview   string
	SerialFollowUpPreview     string
}

// PermissionChoice is one approval scope offered by the permission dialog.
type PermissionChoice int

const (
	PermissionAllowOnce PermissionChoice = iota
	PermissionAllowSession
	PermissionAllowAlways
	PermissionAllowPair
	PermissionAllowSessionWorkers
	PermissionAllowSessionWorkerCleanup
	PermissionAllowExactMessage
	PermissionAllowReviewedCorrections
	PermissionAllowAcceptedFollowUps
	PermissionAllowSerialFollowUps
	PermissionAllowWorkerRunMessages
	PermissionAllowDirectorMessages
)

// Choices keeps numeric shortcuts and the visible list in lockstep.
func (options PermissionConfirmationOptions) Choices(op control.Operation) []PermissionChoice {
	return PermissionChoices(op, options.StandingUnavailable, options.WorkerDelegationEligible, options.WorkerCleanupEligible,
		options.ReviewedCorrectionPreview != "", options.AcceptedFollowUpPreview != "", options.SerialFollowUpPreview != "")
}

// PermissionChoices lists approval scopes, starting with a single use. When a
// two-way message grant is available it replaces the one-way standing
// permission, so the dialog never offers two different kinds of "always".
func PermissionChoices(op control.Operation, standingUnavailable string, workerDelegationEligible, workerCleanupEligible bool, reviewedCorrection ...bool) []PermissionChoice {
	choices := []PermissionChoice{PermissionAllowOnce}
	_, standing := control.PermissionForOperation(op)
	standing = standing && standingUnavailable == ""
	if _, ok := control.ExactMessagePermissionForOperation(op); ok && standingUnavailable == "" {
		choices = append(choices, PermissionAllowExactMessage)
	}
	if standing {
		choices = append(choices, PermissionAllowSession)
	}
	if _, ok := control.CollaborationForOperation(op); ok {
		choices = append(choices, PermissionAllowPair)
	} else if standing {
		choices = append(choices, PermissionAllowAlways)
	}
	if workerDelegationEligible && op.Invocation.Capability == control.CapabilityAgentTaskCreate && standingUnavailable == "" {
		if _, ok := control.WorkerDelegationForOperation(op); ok {
			choices = append(choices, PermissionAllowSessionWorkers)
			if control.WorkerRunMessagesEligible(op) {
				choices = append(choices, PermissionAllowWorkerRunMessages, PermissionAllowDirectorMessages)
			}
		}
	}
	if workerCleanupEligible && standingUnavailable == "" {
		if _, ok := control.WorkerWorktreeCleanupForOperation(op); ok {
			choices = append(choices, PermissionAllowSessionWorkerCleanup)
		}
	}
	if len(reviewedCorrection) > 0 && reviewedCorrection[0] && standingUnavailable == "" {
		choices = append(choices, PermissionAllowReviewedCorrections)
	}
	if len(reviewedCorrection) > 1 && reviewedCorrection[1] && standingUnavailable == "" {
		choices = append(choices, PermissionAllowAcceptedFollowUps)
	}
	if len(reviewedCorrection) > 2 && reviewedCorrection[2] && standingUnavailable == "" {
		choices = append(choices, PermissionAllowSerialFollowUps)
	}
	return choices
}

func permissionProviderLabel(op control.Operation) string {
	if label := control.Provider(op.Provider).Label(); label != "" {
		return label
	}
	if op.Provider != "" {
		return op.Provider
	}
	return "agent"
}

func permissionChoiceLabel(op control.Operation, choice PermissionChoice) string {
	provider := permissionProviderLabel(op)
	switch choice {
	case PermissionAllowSession:
		if _, ok := control.CollaborationForOperation(op); ok {
			return "This sender session  →  matching recipients in that project"
		}
		return "For this " + provider + " session"
	case PermissionAllowAlways:
		return "Always, from any " + provider + " session in " + filepath.Base(op.ProjectPath)
	case PermissionAllowPair:
		target := ""
		if input, err := engineerSendPromptInputFromInvocation(op.Invocation); err == nil {
			target = filepath.Base(input.ProjectPath)
		}
		return "Always both ways  ·  " + filepath.Base(op.ProjectPath) + " ↔ " + target
	case PermissionAllowSerialFollowUps:
		return "This worker + next 5 local follow-ups • 24 hours"
	case PermissionAllowAcceptedFollowUps:
		return "Approve these listed follow-ups • 30 minutes"
	case PermissionAllowReviewedCorrections:
		return "Continue and allow two reviewed corrections • 24 hours"
	case PermissionAllowExactMessage:
		return "24 hours  ·  this sender → this recipient only"
	case PermissionAllowSessionWorkers:
		return "Manage workers for this " + provider + " session"
	case PermissionAllowWorkerRunMessages:
		return "Just this worker + messages during its first run"
	case PermissionAllowDirectorMessages:
		return "Manage workers + first-run messages for 24 hours"
	case PermissionAllowSessionWorkerCleanup:
		return "Delete worker worktrees for this " + provider + " session"
	default:
		return "Just this once"
	}
}

// permissionChoiceHint explains the highlighted choice in plain terms.
func permissionChoiceHint(op control.Operation, choice PermissionChoice, limit int) string {
	same := " Same action, target and settings only; revoke with /collab."
	if input, err := engineerSendPromptInputFromInvocation(op.Invocation); err == nil &&
		input.SessionMode == control.SessionModeStartIfClosed {
		launch := " May start " + input.Provider.Label() + " in " + filepath.Base(input.ProjectPath) + " if closed."
		if choice == PermissionAllowOnce {
			return "Approves this assignment and its optional launch." + launch
		}
		same = launch + " Revoke with /collab."
	}
	if limit > 0 {
		same += fmt.Sprintf(" Covers %d launches including this one.", limit)
	}
	switch choice {
	case PermissionAllowSession:
		return "Matching requests from this " + permissionProviderLabel(op) + " session run without asking." + same
	case PermissionAllowAlways:
		return "Matching requests from this and future " + permissionProviderLabel(op) + " sessions in this project run without asking." + same
	case PermissionAllowPair:
		return "Any session in either checkout can send messages. No fresh launches or model changes. Add more pairs or revoke in /collab."
	case PermissionAllowSerialFollowUps:
		return "Future prompts can differ. Same caller, worker, checkout, model and task scope only. Revoke in task actions."
	case PermissionAllowAcceptedFollowUps:
		return "Only the listed requests can run. Scroll to review every prompt. Revoke queued requests in /collab."
	case PermissionAllowReviewedCorrections:
		return "Same caller, task, worker session and saved model. Each follow-up requires a recorded changes-requested review. Revoke in task actions."
	case PermissionAllowExactMessage:
		input, _ := engineerSendPromptInputFromInvocation(op.Invocation)
		return "Messages only, from this calling session to " + input.Provider.Label() + " " + input.TargetSessionID +
			" at " + input.ProjectPath + " for 24 hours. Revoke in /collab to stop queued sends."
	case PermissionAllowSessionWorkers:
		return "Launch unlimited workers, choose their models, send follow-ups, and finish your own tasks. This session only. No worker inherits this permission. Trash and fresh sessions need separate approval. Revoke with /collab."
	case PermissionAllowWorkerRunMessages:
		return "Approve this launch once. Only this caller can send updates to this running worker for up to 24 hours. Stops at result, stop or handoff. No new runs or model changes. Revoke in /collab."
	case PermissionAllowDirectorMessages:
		return "This session can launch unlimited workers, choose models, continue and finish tasks. Only updates expire in 24 hours. Covers this and future structured workers in run one. Revoke in /collab."
	case PermissionAllowSessionWorkerCleanup:
		return "Permanently delete worktrees of workers launched by this exact session, including all uncommitted and untracked files. No recovery archive. Other worktrees still need approval. Revoke with /collab."
	default:
		return "Runs this request only; the agent asks again next time."
	}
}

// RenderPermissionConfirmationDialog keeps choices visible while details scroll.
// The second return value bounds the scroll offset. The highlighted choice
// explains which actions, targets and settings the approval covers.
func RenderPermissionConfirmationDialog(op control.Operation, options PermissionConfirmationOptions, bodyW, bodyH int) (string, int, error) {
	inv, err := control.ValidateInvocation(op.Invocation)
	if err != nil {
		return "", 0, err
	}
	p, eligible := control.PermissionForOperation(op)
	choices := options.Choices(op)
	selected := maxInt(0, minInt(options.Selected, len(choices)-1))
	panelW := minInt(bodyW-4, 96)
	width := bossPanelInnerWidth(panelW)
	m := Model{pendingControl: &ControlProposal{Invocation: inv, Preview: options.Preview}}
	content := m.renderControlConfirmationContent(width)
	// This dialog supplies its own fixed footer. Schedule summaries have
	// no embedded legend. Their last line is part of the approval.
	switch inv.Capability {
	case control.CapabilityManagerSchedule, control.CapabilityManagerScheduleMove, control.CapabilityManagerScheduleStop:
	default:
		if i := strings.LastIndex(content, "\n"); i >= 0 {
			content = content[:i]
		}
	}
	// Keep the full request inspectable without making routine approvals taller.
	if options.ShowDetails {
		var details bytes.Buffer
		if err := json.Indent(&details, inv.Args, "", "  "); err == nil {
			content += "\n\n" + bossControlSectionStyle.Render("Full request details") + "\n" + strings.Join(wrappedBlockLines(details.String(), width), "\n")
		}
	}
	lines := []string{}
	if op.ProjectPath != "" {
		lines = append(lines, renderBossControlPath("From", permissionProviderLabel(op)+" · "+op.ProjectPath, width))
	}
	if eligible && options.StandingUnavailable != "" {
		lines = append(lines, wrappedBlockLines("Can't be saved as a permission: "+options.StandingUnavailable, width)...)
	}
	if choices[selected] == PermissionAllowAcceptedFollowUps {
		for _, line := range strings.Split(options.AcceptedFollowUpPreview, "\n") {
			runes := []rune(line)
			for len(runes) > width {
				lines = append(lines, string(runes[:width]))
				runes = runes[width:]
			}
			lines = append(lines, string(runes))
		}
	}
	if choices[selected] == PermissionAllowSerialFollowUps {
		lines = append(lines, wrappedBlockLines(options.SerialFollowUpPreview, width)...)
	}
	if choices[selected] == PermissionAllowReviewedCorrections {
		lines = append(lines, wrappedBlockLines(options.ReviewedCorrectionPreview, width)...)
	}
	if choices[selected] == PermissionAllowExactMessage {
		lines = append(lines, renderBossControlPath("Caller control session", op.SessionKey, width))
	}
	if op.ResumeOnSuccess {
		lines = append(lines, wrappedBlockLines("Caller continuation: enabled after success for the same eligible session. New input, stop, replacement, failure, or restart suppresses it.", width)...)
	} else {
		lines = append(lines, wrappedBlockLines("Caller continuation: disabled. After this succeeds, the caller waits for another message.", width)...)
	}
	content = strings.Join(lines, "\n") + "\n\n" + content

	var rows []string
	if len(choices) > 1 {
		heading := "Allow this request?"
		if _, ok := control.CollaborationForOperation(op); ok {
			heading = "Allow messages  ·  manage trusted projects in /collab"
		}
		rows = append(rows, bossControlSectionStyle.Render(heading))
		for i, choice := range choices {
			marker, tone := "  ", uistyle.DialogActionSecondary
			if i == selected {
				marker, tone = "▸ ", uistyle.DialogActionPrimary
			}
			if options.Busy {
				tone = uistyle.DialogActionDisabled
			}
			rows = append(rows, fitStyledLine(marker+renderBossControlAction(strconv.Itoa(i+1), permissionChoiceLabel(op, choice), tone), width))
		}
		for _, line := range wrappedBlockLines(permissionChoiceHint(op, choices[selected], p.Limit), width) {
			rows = append(rows, bossControlLabelStyle.Render(line))
		}
	}
	if options.Busy {
		rows = append(rows, "Saving approval...")
	} else if options.ErrorText != "" {
		rows = append(rows, fitLine(options.ErrorText, width))
	}
	confirmLabel := "confirm"
	if choices[selected] == PermissionAllowPair {
		confirmLabel = "save two-way trust"
	}
	if len(choices) == 1 {
		confirmLabel = "allow once"
	}
	if op.Source == "chat" && inv.Capability == control.CapabilityTodoCreateWorktreeAndStartEngineer {
		confirmLabel = "start in worktree"
	}
	if op.Source == "chat" && inv.Capability == control.CapabilityEngineerSendPrompt {
		confirmLabel = "send"
	}
	if op.Source == "chat" && inv.Capability == control.CapabilityTodoRepairOwner {
		confirmLabel = "repair owner"
	}
	if op.Source == "chat" && inv.Capability == control.CapabilityTodoAdd {
		confirmLabel = "add"
	}
	actionTone := func(tone uistyle.DialogActionTone) uistyle.DialogActionTone {
		if options.Busy {
			return uistyle.DialogActionDisabled
		}
		return tone
	}
	detailsLabel := "show JSON"
	if options.ShowDetails {
		detailsLabel = "hide JSON"
	}
	if op.Source == "chat" && inv.Capability == control.CapabilityTodoCreateWorktreeAndStartEngineer {
		var input control.TodoCreateWorktreeAndStartEngineerInput
		_ = json.Unmarshal(inv.Args, &input)
		if input.TodoID == 0 {
			rows = append(rows, renderBossControlAction("q", "TODO only", uistyle.DialogActionSecondary))
		}
	}
	chips := []string{
		renderBossControlAction("Enter", confirmLabel, actionTone(uistyle.DialogActionPrimary)),
		renderBossControlAction("Esc", "deny", actionTone(uistyle.DialogActionCancel)),
	}
	if op.Source == "chat" && canChooseEngineerHandoffModel(inv) {
		chips = append(chips, renderBossControlAction("m", "choose model", actionTone(uistyle.DialogActionNavigate)))
	}
	if len(choices) > 1 {
		chips = append(chips, renderBossControlAction("↑/↓", "choose", uistyle.DialogActionNavigate))
	}
	if op.Source != "chat" {
		chips = append(chips, renderBossControlAction("d", detailsLabel, uistyle.DialogActionNavigate))
	}
	chips = append(chips, renderBossControlAction("PgUp/PgDn", "scroll", uistyle.DialogActionNavigate))
	row := ""
	for _, chip := range chips {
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
	footer := strings.Join(rows, "\n")
	footerH := countBlockLines(footer)
	panelH := minInt(countBlockLines(content)+footerH+4, maxInt(8, bodyH-2))
	contentH := maxInt(0, panelH-4-footerH)
	contentLines := strings.Split(content, "\n")
	maxScroll := maxInt(0, len(contentLines)-contentH)
	offset := maxInt(0, minInt(options.ScrollOffset, maxScroll))
	content = fitRenderedBlock(strings.Join(contentLines[offset:], "\n"), width, contentH)
	if contentH > 0 {
		content += "\n"
	}
	title := m.controlConfirmationTitle() + " · LCR Permissions"
	if _, ok := control.CollaborationForOperation(op); ok {
		title = "Project messages"
	}
	return renderBossControlPanel(title, content+footer, panelW, panelH), maxScroll, nil
}
