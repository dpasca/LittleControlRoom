package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	bossui "lcroom/internal/boss"
	"lcroom/internal/control"
	"lcroom/internal/store"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type projectCollaborationApprovedMsg struct {
	id        string
	operation control.Operation
	scoped    bool
	err       error
}

func (m Model) approveProjectCollaborationCmd(id string) tea.Cmd {
	svc, ctx := m.svc, m.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		if svc == nil || svc.Store() == nil {
			return projectCollaborationApprovedMsg{id: id, err: fmt.Errorf("store unavailable")}
		}
		op, err := svc.Store().ApproveProjectCollaboration(ctx, id)
		return projectCollaborationApprovedMsg{id: id, operation: op, err: err}
	}
}

func (m Model) applyProjectCollaborationApproved(msg projectCollaborationApprovedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		if m.externalControlConfirmation != nil && m.externalControlConfirmation.operation.ID == msg.id {
			if msg.operation.ID == msg.id && msg.operation.Status != control.OperationWaitingForConfirmation {
				m.externalControlConfirmation = nil
			} else {
				state := *m.externalControlConfirmation
				state.submitting = false
				state.errorText = "Approval failed: " + msg.err.Error()
				m.externalControlConfirmation = &state
			}
		}
		label := "Project collaboration"
		if msg.scoped {
			label = "LCR permission"
		}
		m.status = label + " approval failed: " + msg.err.Error()
		return m, nil
	}
	if m.externalControlConfirmation != nil && m.externalControlConfirmation.operation.ID == msg.id {
		m.externalControlConfirmation = nil
	}
	m.status = "Project collaboration saved; future messages are automatic in both directions"
	if msg.scoped {
		m.status = "LCR permission saved; matching operations within its limits are automatic"
	}
	if msg.operation.ConfirmationBy == control.ConfirmationSerialFollowUp {
		m.status = "Approved this continuation and up to five future local follow-ups for this worker"
	}
	if msg.operation.ConfirmationBy == control.ConfirmationAcceptedFollowUp {
		m.status = "Approved listed follow-ups; queued work remains limited to the reviewed batch"
	}
	if msg.operation.ConfirmationBy == control.ConfirmationReviewedCorrection {
		m.status = "Correction approved; two further reviewed corrections can run within 24 hours"
	}
	return m, func() tea.Msg {
		return bossui.ControlInvocationConfirmedMsg{Invocation: msg.operation.Invocation, OperationRecorded: true}
	}
}

type projectCollaborationDialog struct {
	messagePreview *control.ControlPermission
	picker         *messagePairPicker
	project        string
	pairs          []control.ProjectCollaboration
	permissions    []control.ControlPermission
	selected       int
	busy           bool
	errorText      string
}

type projectCollaborationsLoadedMsg struct {
	project     string
	pairs       []control.ProjectCollaboration
	permissions []control.ControlPermission
	err         error
}

func (m *Model) openProjectCollaborations(project string) tea.Cmd {
	if strings.TrimSpace(project) == "" {
		m.status = "Select a project to manage collaboration"
		return nil
	}
	m.projectCollaborationDialog = &projectCollaborationDialog{project: project, busy: true}
	return m.projectCollaborationsCmd(project, nil)
}

func (m Model) projectCollaborationsCmd(project string, revoke *control.ProjectCollaboration, permissionID ...int64) tea.Cmd {
	svc, ctx := m.svc, m.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		msg := projectCollaborationsLoadedMsg{project: project}
		if svc == nil || svc.Store() == nil {
			msg.err = fmt.Errorf("store unavailable")
			return msg
		}
		if revoke != nil {
			if msg.err = svc.Store().RevokeProjectCollaboration(ctx, *revoke); msg.err != nil {
				return msg
			}
		}
		if len(permissionID) > 0 {
			if permissionID[0] < 0 {
				msg.err = svc.RevokeAcceptedFollowUpPlan(ctx, project, -permissionID[0])
			} else {
				msg.err = svc.Store().RevokeControlPermission(ctx, project, permissionID[0])
			}
			if msg.err != nil {
				return msg
			}
		}
		msg.permissions, msg.err = svc.Store().ListControlPermissions(ctx, project)
		if msg.err != nil {
			return msg
		}
		plans, err := svc.Store().ListAcceptedFollowUpPlans(ctx, project)
		if err != nil {
			msg.err = err
			return msg
		}
		msg.permissions = append(msg.permissions, plans...)
		msg.pairs, msg.err = svc.Store().ListProjectCollaborations(ctx, project)
		return msg
	}
}

func (m Model) updateProjectCollaborations(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	d := *m.projectCollaborationDialog
	if d.busy {
		return m, nil
	}
	if d.picker != nil {
		return m.updateMessagePairPicker(d, key)
	}
	if p := d.messagePreview; p != nil {
		switch key.String() {
		case "esc", "q":
			d.messagePreview = nil
		case "enter":
			d.busy, d.messagePreview = true, nil
			m.projectCollaborationDialog = &d
			ctx, svc := m.ctx, m.svc
			reload := m.projectCollaborationsCmd(d.project, nil)
			return m, func() tea.Msg {
				if ctx == nil {
					ctx = context.Background()
				}
				if svc == nil || svc.Store() == nil {
					return projectCollaborationsLoadedMsg{project: d.project, err: fmt.Errorf("store unavailable")}
				}
				if err := svc.Store().EnableDirectorMessages(ctx, *p); err != nil {
					return projectCollaborationsLoadedMsg{project: d.project, err: err}
				}
				return reload()
			}
		}
		m.projectCollaborationDialog = &d
		return m, nil
	}
	switch key.String() {
	case "m":
		if p, ok := d.selectedDelegation(); ok {
			d.messagePreview = &p
			d.errorText = ""
		}
	case "a":
		d.picker = m.newMessagePairPicker(d)
		d.errorText = ""
	case "esc", "q":
		m.projectCollaborationDialog = nil
		return m, nil
	case "up", "k":
		d.selected = max(0, d.selected-1)
	case "down", "j":
		d.selected = min(max(0, len(d.pairs)+len(d.permissions)-1), d.selected+1)
	case "r":
		if d.selected >= len(d.pairs) && d.selected < len(d.pairs)+len(d.permissions) {
			p := d.permissions[d.selected-len(d.pairs)]
			d.busy = true
			m.projectCollaborationDialog = &d
			return m, m.projectCollaborationsCmd(d.project, nil, p.ID)
		}
		if len(d.pairs) > 0 {
			pair := d.pairs[d.selected]
			d.busy = true
			m.projectCollaborationDialog = &d
			return m, m.projectCollaborationsCmd(d.project, &pair)
		}
	}
	m.projectCollaborationDialog = &d
	return m, nil
}

func (d projectCollaborationDialog) selectedDelegation() (control.ControlPermission, bool) {
	i := d.selected - len(d.pairs)
	if i < 0 || i >= len(d.permissions) {
		return control.ControlPermission{}, false
	}
	p := d.permissions[i]
	if p.Scope != control.PermissionScopeSessionWorkers || p.Origin != d.project {
		return control.ControlPermission{}, false
	}
	for _, row := range d.permissions {
		if row.Scope == control.PermissionScopeDirectorMessages && row.Target == fmt.Sprint(p.ID) && row.ExpiresAt > time.Now().Unix() {
			return control.ControlPermission{}, false
		}
	}
	return p, true
}

func (m Model) delegationSession(p control.ControlPermission) string {
	provider := control.Provider(p.Provider)
	if live, ok := m.codexCachedSnapshot(p.Origin); ok && live.Started && !live.Closed && live.ThreadID != "" &&
		embeddedProvider(live) == codexProviderFromControlProvider(provider) && p.SessionKey != "" && live.ControlSessionKey == p.SessionKey {
		return provider.Label() + " · open session " + shortID(live.ThreadID)
	}
	return provider.Label() + " · session " + shortID(p.SessionKey)
}

func (m Model) renderProjectCollaborations(body string, width, height int) string {
	d := m.projectCollaborationDialog
	lines := []string{"LCR Permissions", "", filepath.Base(d.project) + " (" + d.project + ")", "", "Saved permissions apply only to their displayed scope.", "Message pairs allow both directions; action grants are directional.", "a add message pairs   r revoke selected permission   Esc close"}
	if _, ok := d.selectedDelegation(); ok && !d.busy {
		lines = append(lines, "m enable first-run messages for 24 hours")
	} else {
		lines = append(lines, "")
	}
	if d.busy {
		lines = append(lines, "Loading...")
	} else if d.errorText != "" {
		lines = append(lines, d.errorText)
	} else if len(d.pairs)+len(d.permissions) == 0 {
		lines = append(lines, "No saved permissions. Choose a session or saved scope at a ctrl+g review.")
	}
	// Window the list so selection remains visible on short terminals.
	visible := max(1, height-15)
	start := max(0, d.selected-visible+1)
	for i := start; i < min(len(d.pairs)+len(d.permissions), start+visible); i++ {
		if i >= len(d.pairs) {
			p := d.permissions[i-len(d.pairs)]
			scope := "saved"
			if p.SessionKey != "" {
				scope = "session " + shortID(p.SessionKey)
			}
			if p.Limit > 0 {
				scope += fmt.Sprintf(" · %d/%d used", p.Used, p.Limit)
			}
			action := string(p.Capability)
			if p.Capability == control.CapabilityEngineerSendPrompt {
				var input control.EngineerSendPromptInput
				if json.Unmarshal([]byte(p.Constraints), &input) == nil && input.SessionMode == control.SessionModeStartIfClosed {
					action = "Assign and start " + input.Provider.Label() + " if closed"
					scope = control.Provider(p.Provider).Label() + " caller · " + scope
				}
			}
			if p.Scope == control.ConfirmationAcceptedFollowUp {
				prefix := "  "
				if i == d.selected {
					prefix = "> "
				}
				lines = append(lines, fmt.Sprintf("%sAccepted follow-up plan #%d · %d pending · expires %s", prefix, -p.ID, p.Limit, time.Unix(p.ExpiresAt, 0).Local().Format("15:04")))
				continue
			}
			if p.Scope == control.PermissionScopeWorkerRun {
				var run struct{ Title, Task string }
				_ = json.Unmarshal([]byte(p.Constraints), &run)
				action = "First-run messages"
				p.Target = run.Title + " " + run.Task
				scope += " · until run ends or " + time.Unix(p.ExpiresAt, 0).Local().Format("Jan 2 15:04")
			}
			if p.Scope == control.PermissionScopeExactMessage {
				var input control.EngineerSendPromptInput
				_ = json.Unmarshal([]byte(p.Constraints), &input)
				action = "Messages to " + input.Provider.Label() + " " + shortID(input.TargetSessionID)
				expiry := time.Unix(p.ExpiresAt, 0)
				if expiry.After(time.Now()) {
					scope += " · expires " + expiry.Local().Format("Jan 2 15:04")
				} else {
					scope += " · expired"
				}
			}
			if p.Scope == control.PermissionScopeSessionWorkers {
				action = fmt.Sprintf("Worker delegation #%d", p.ID)
				scope = fmt.Sprintf("%s · unlimited · %d used", m.delegationSession(p), p.Used)
			}
			if p.Scope == control.PermissionScopeDirectorMessages {
				action = "First-run messages"
				p.Target = "delegation #" + p.Target
				if p.ExpiresAt > time.Now().Unix() {
					scope += " · until " + time.Unix(p.ExpiresAt, 0).Local().Format("Jan 2 15:04")
				} else {
					scope += " · expired"
				}
			}
			if p.Scope == control.PermissionScopeSessionWorkerCleanup {
				action = "Worker worktree deletion"
				scope += fmt.Sprintf(" · unlimited · %d used", p.Used)
			}
			prefix := "  "
			if i == d.selected {
				prefix = "> "
			}
			if p.Scope == control.PermissionScopeSessionWorkers || p.Scope == control.PermissionScopeSessionWorkerCleanup {
				lines = append(lines, prefix+action+" ("+scope+")")
			} else {
				lines = append(lines, prefix+action+" → "+p.Target+" ("+scope+")")
			}
			continue
		}
		other := d.pairs[i].ProjectA
		if other == d.project {
			other = d.pairs[i].ProjectB
		}
		prefix := "  "
		if i == d.selected {
			prefix = "> "
		}
		lines = append(lines, prefix+filepath.Base(other)+" ("+other+")")
	}
	panelW := max(20, min(width-4, 96))
	if p := d.messagePreview; p != nil {
		preview := []string{
			"Enable first-run messages for 24 hours?",
			fmt.Sprintf("%s · %s · delegation #%d", filepath.Base(d.project), m.delegationSession(*p), p.ID),
			"",
			"Only future structured Codex and Claude Code workers of this session.",
			"Updates stop on result, stop, handoff, revocation or expiry.",
			"No extra launch, retry, model or tool access. Revoke in /collab.",
			"",
			"Enter enable   Esc cancel",
		}
		lines = nil
		for _, line := range preview {
			lines = append(lines, renderWrappedDialogTextLines(lipgloss.NewStyle(), panelW-4, line)...)
		}
	}
	if d.picker != nil && !d.busy {
		panelW = max(20, width-4)
		lines = d.picker.lines(d.project, panelW-4, height)
	}
	for i, line := range lines {
		lines[i] = fitPaneContent(line, panelW-4, 1)
	}
	panel := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Padding(1).Width(panelW - 2).Render(strings.Join(lines, "\n"))
	return overlayBlock(body, panel, width, height, max(0, (width-lipgloss.Width(panel))/2), max(0, (height-lipgloss.Height(panel))/3))
}

func (m Model) approveControlPermissionCmd(id string, choice bossui.PermissionChoice) tea.Cmd {
	svc, ctx := m.svc, m.ctx
	var correctionPreview, serialPreview string
	var followUps []store.AcceptedFollowUpItem
	if m.externalControlConfirmation != nil {
		followUps = m.externalControlConfirmation.acceptedFollowUps
		serialPreview = m.externalControlConfirmation.serialFollowUpPreview
	}
	if choice == bossui.PermissionAllowReviewedCorrections && m.externalControlConfirmation != nil {
		correctionPreview = m.externalControlConfirmation.reviewedCorrectionPreview
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg {
		if svc == nil || svc.Store() == nil {
			return projectCollaborationApprovedMsg{id: id, scoped: true, err: fmt.Errorf("store unavailable")}
		}
		var op control.Operation
		var err error
		switch choice {
		case bossui.PermissionAllowSerialFollowUps:
			op, err = svc.Store().ApproveSerialFollowUps(ctx, id, serialPreview)
		case bossui.PermissionAllowAcceptedFollowUps:
			err = svc.Store().ApproveAcceptedFollowUpPlan(ctx, id, followUps)
			if err == nil {
				var confirmed bool
				op, confirmed, err = svc.Store().ConfirmAcceptedFollowUp(ctx, id)
				if err == nil && !confirmed {
					err = fmt.Errorf("the first follow-up is no longer awaiting this approval")
				}
			}
		case bossui.PermissionAllowReviewedCorrections:
			op, err = svc.Store().ApproveReviewedCorrection(ctx, id, correctionPreview)
		case bossui.PermissionAllowExactMessage:
			op, err = svc.Store().ApproveExactMessagePermission(ctx, id)
		case bossui.PermissionAllowSessionWorkers:
			op, err = svc.Store().ApproveWorkerDelegation(ctx, id)
		case bossui.PermissionAllowDirectorMessages:
			op, err = svc.Store().ApproveWorkerDelegationWithMessages(ctx, id)
		case bossui.PermissionAllowWorkerRunMessages:
			op, err = svc.Store().ApproveWorkerRunMessages(ctx, id)
		case bossui.PermissionAllowSessionWorkerCleanup:
			op, err = svc.Store().ApproveWorkerWorktreeCleanup(ctx, id)
		default:
			op, err = svc.Store().ApproveControlPermission(ctx, id, choice != bossui.PermissionAllowAlways)
		}
		return projectCollaborationApprovedMsg{id: id, scoped: true, operation: op, err: err}
	}
}
