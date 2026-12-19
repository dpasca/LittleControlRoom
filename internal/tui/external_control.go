package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	bossui "lcroom/internal/boss"
	"lcroom/internal/control"
	"lcroom/internal/store"
	"lcroom/internal/todocontrol"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type externalControlProposalLoadedMsg struct {
	operation                 control.Operation
	automatic                 bool
	workerCleanupEligible     bool
	reviewedCorrectionPreview string
	acceptedFollowUps         []store.AcceptedFollowUpItem
	serialFollowUpPreview     string
	workerDelegationEligible  bool
	preflight                 externalControlPreflight
	err                       error
}

type externalControlConfirmationRecordedMsg struct {
	confirmed bossui.ControlInvocationConfirmedMsg
	err       error
}

type externalControlResultRecordedMsg struct {
	result bossui.ControlInvocationResultMsg
	err    error
}

type externalControlCancellationRecordedMsg struct {
	operation control.Operation
	err       error
}

type externalControlConfirmationState struct {
	operation control.Operation
	preview   string
	// standingUnavailable is set when the arguments could be saved as a standing
	// permission but the live repository state does not qualify.
	standingUnavailable       string
	workerCleanupEligible     bool
	reviewedCorrectionPreview string
	acceptedFollowUps         []store.AcceptedFollowUpItem
	serialFollowUpPreview     string
	workerDelegationEligible  bool
	reviewing                 bool
	submitting                bool
	errorText                 string
	scrollOffset              int
	showDetails               bool
	// selected indexes bossui.PermissionChoices for this operation.
	selected int
}

const externalControlReviewKey = "ctrl+g"

func (m Model) loadExternalControlProposalCmd(operationID string) tea.Cmd {
	svc := m.svc
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		if svc == nil || svc.Store() == nil {
			return externalControlProposalLoadedMsg{err: errors.New("service store unavailable")}
		}
		operation, err := svc.Store().GetControlOperation(parent, operationID)
		if err == nil && operation.Status == control.OperationRunning && operation.Confirmed && operation.Capability == control.CapabilityEngineerSendPrompt {
			_, queued, lookupErr := svc.Store().FindEngineerMessageByOperation(parent, operation.ID)
			if lookupErr != nil {
				return externalControlProposalLoadedMsg{err: lookupErr}
			}
			if !queued {
				return externalControlProposalLoadedMsg{operation: operation, automatic: true}
			}
		}
		automatic := false
		var preflight externalControlPreflight
		if err == nil && (operation.Status == control.OperationProposed || operation.Status == control.OperationWaitingForConfirmation) && todocontrol.Applies(operation.Capability) {
			ctx, cancel := context.WithTimeout(parent, tuiQuickActionTimeout)
			var plan todocontrol.Plan
			operation.Invocation, plan, err = todocontrol.Inspect(ctx, svc.Store(), operation.Invocation)
			if err == nil {
				err = m.preflightEngineerSend(operation.Invocation)
			}

			cancel()
			preflight = externalControlPreflight{applies: plan.OwnerPath != "" || err != nil, preview: plan.Preview(operation.Capability), refusal: err, standingEligible: err == nil}
			// A refusal must be persisted, not dropped as a load failure.
			err = nil
		}
		if err == nil && preflight.refusal == nil && operation.Capability == control.CapabilityAgentTaskContinue && operation.Status == control.OperationWaitingForConfirmation {
			changed, claimed, planErr := svc.Store().ConfirmAcceptedFollowUp(parent, operationID)
			if planErr != nil {
				return externalControlProposalLoadedMsg{operation: operation, preflight: externalControlPreflight{refusal: planErr}}
			}
			if claimed {
				return externalControlProposalLoadedMsg{operation: changed, automatic: true}
			}
		}
		if err == nil && preflight.refusal == nil {
			inspected := operation.Invocation
			operation, automatic, err = svc.Store().ConfirmProjectCollaboration(parent, operationID)
			operation.Invocation = inspected
			if err == nil && !automatic && operation.Status == control.OperationWaitingForConfirmation && !preflight.applies {
				preflight = inspectSubmoduleAlignProposal(parent, operation)
			}
		}
		if err == nil && !automatic && preflight.allowsStandingPermission() {
			inspected := operation.Invocation
			operation, automatic, err = svc.Store().ConfirmControlPermission(parent, operationID)
			operation.Invocation = inspected
		}
		if err == nil && !automatic && preflight.refusal == nil {
			// A task's own correction grant is the other standing authorization.
			// It consumes one round only when it actually authorizes this run.
			inspected := operation.Invocation
			operation, automatic, err = svc.Store().ConfirmDelegationSupervision(parent, operationID)
			operation.Invocation = inspected
		}
		if err == nil && !automatic && preflight.refusal == nil && operation.Capability == control.CapabilityAgentTaskContinue && operation.Status == control.OperationWaitingForConfirmation {
			operation, automatic, err = svc.Store().ConfirmSerialFollowUp(parent, operationID)
		}
		workerCleanupEligible := false
		workerDelegationEligible := false
		if err == nil && !automatic && operation.Status == control.OperationWaitingForConfirmation {
			workerCleanupEligible, err = svc.Store().WorkerWorktreeCleanupEligible(parent, operation)
		}
		if err == nil && !automatic && operation.Status == control.OperationWaitingForConfirmation {
			workerDelegationEligible, err = svc.Store().WorkerDelegationEligible(parent, operation)
		}
		var correctionPreview string
		if err == nil && !automatic && operation.Status == control.OperationWaitingForConfirmation && preflight.allowsStandingPermission() {
			correctionPreview, err = svc.Store().ReviewedCorrectionPreview(parent, operation)
		}
		var accepted []store.AcceptedFollowUpItem
		var serialPreview string
		if err == nil && !automatic && operation.Capability == control.CapabilityAgentTaskContinue && operation.Status == control.OperationWaitingForConfirmation {
			accepted, err = svc.Store().AcceptedFollowUpPreview(parent, operation)
			if err == nil {
				serialPreview, err = svc.Store().SerialFollowUpPreview(parent, operation)
			}
		}
		return externalControlProposalLoadedMsg{operation: operation, automatic: automatic, workerDelegationEligible: workerDelegationEligible, workerCleanupEligible: workerCleanupEligible, reviewedCorrectionPreview: correctionPreview, acceptedFollowUps: accepted, serialFollowUpPreview: serialPreview, preflight: preflight, err: err}
	}
}

func (m Model) applyExternalControlProposalLoaded(msg externalControlProposalLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.appendBackgroundErrorLogEntry("Agent control proposal failed", msg.err, "")
		m.status = "Agent control proposal failed: " + msg.err.Error()
		return m, nil
	}
	if msg.preflight.refusal != nil {
		// Never ask the operator to confirm something that would refuse. The
		// agent learns the precise reason from the failed operation.
		m.status = "Agent request refused: " + msg.preflight.refusal.Error()
		return m, m.failExternalControlOperationCmd(msg.operation.ID, msg.preflight.refusal)
	}
	if msg.automatic {
		m.status = "Executing an operation covered by an LCR permission"
		if msg.operation.ConfirmationBy == control.ConfirmationDelegationSupervision {
			m.status = "Running an authorized correction round for this delegated task"
		}
		return m, func() tea.Msg {
			return bossui.ControlInvocationConfirmedMsg{Invocation: msg.operation.Invocation, OperationRecorded: true}
		}
	}
	if msg.operation.Status != control.OperationWaitingForConfirmation {
		switch msg.operation.Status {
		case control.OperationCanceled:
			m.status = "Agent control proposal was already canceled; no confirmation is pending"
		case control.OperationCompleted:
			m.status = "Agent control proposal already completed"
		case control.OperationFailed:
			m.status = "Agent control proposal already failed; no confirmation is pending"
		}
		return m, nil
	}
	if m.externalControlConfirmation != nil {
		m.status = "Agent control proposal queued behind the current confirmation"
		return m, m.retryExternalControlProposalCmd(msg.operation)
	}
	invocation, err := control.ValidateInvocation(msg.operation.Invocation)
	if err != nil {
		m.status = "Agent control proposal could not be presented: " + err.Error()
		return m, m.failExternalControlOperationCmd(msg.operation.ID, err)
	}
	msg.operation.Invocation = invocation
	preview := fmt.Sprintf(
		"%s proposed `%s` through Little Control Room's agent control surface.",
		firstNonEmptyTrimmed(msg.operation.Provider, "An embedded agent"),
		msg.operation.Capability,
	)
	if msg.preflight.applies {
		preview = msg.preflight.preview
	}
	m.externalControlConfirmation = &externalControlConfirmationState{
		operation:                 msg.operation,
		preview:                   preview,
		standingUnavailable:       msg.preflight.standingNote,
		workerCleanupEligible:     msg.workerCleanupEligible,
		reviewedCorrectionPreview: msg.reviewedCorrectionPreview,
		acceptedFollowUps:         msg.acceptedFollowUps,
		serialFollowUpPreview:     msg.serialFollowUpPreview,
		workerDelegationEligible:  msg.workerDelegationEligible,
	}
	m.status = "Agent request waiting; current input remains active until Ctrl+G opens review"
	return m, nil
}

type acceptedFollowUpPreviewRefreshedMsg struct {
	id    string
	items []store.AcceptedFollowUpItem
	err   error
}

func (m Model) refreshAcceptedFollowUpPreviewCmd(id string) tea.Cmd {
	svc, parent := m.svc, m.ctx
	if svc == nil || svc.Store() == nil {
		return nil
	}
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		select {
		case <-parent.Done():
			return nil
		case <-timer.C:
		}
		ctx, cancel := context.WithTimeout(parent, tuiQuickActionTimeout)
		defer cancel()
		op, err := svc.Store().GetControlOperation(ctx, id)
		if err != nil {
			return acceptedFollowUpPreviewRefreshedMsg{id: id, err: err}
		}
		items, err := svc.Store().AcceptedFollowUpPreview(ctx, op)
		return acceptedFollowUpPreviewRefreshedMsg{id: id, items: items, err: err}
	}
}

func (m Model) applyAcceptedFollowUpPreviewRefreshed(msg acceptedFollowUpPreviewRefreshedMsg) (tea.Model, tea.Cmd) {
	state := m.externalControlConfirmation
	if state == nil || !state.reviewing || state.operation.ID != msg.id {
		return m, nil
	}
	if !state.submitting && msg.err == nil && !slices.Equal(state.acceptedFollowUps, msg.items) {
		next := *state
		next.acceptedFollowUps = msg.items
		// If coverage changed, require a fresh selection and full review.
		next.selected, next.scrollOffset = 0, 0
		next.errorText = ""
		m.externalControlConfirmation = &next
	}
	return m, m.refreshAcceptedFollowUpPreviewCmd(msg.id)
}

func (m Model) externalControlReviewActive() bool {
	return m.externalControlConfirmation != nil && m.externalControlConfirmation.reviewing
}

func (m Model) externalControlReviewWaiting() bool {
	return m.externalControlConfirmation != nil && !m.externalControlConfirmation.reviewing
}

func (m Model) openExternalControlConfirmationReview() (tea.Model, tea.Cmd) {
	if m.externalControlConfirmation == nil {
		return m, nil
	}
	confirmation := *m.externalControlConfirmation
	alreadyReviewing := confirmation.reviewing
	confirmation.reviewing = true
	m.externalControlConfirmation = &confirmation
	m.status = "Review the embedded agent's control proposal"
	if !alreadyReviewing && confirmation.operation.Capability == control.CapabilityAgentTaskContinue {
		return m, m.refreshAcceptedFollowUpPreviewCmd(confirmation.operation.ID)
	}
	return m, nil
}

func (m Model) renderExternalControlPendingNotice() string {
	if !m.externalControlReviewWaiting() {
		return ""
	}
	return joinFooterSegments(
		renderFooterAlert("Agent request waiting"),
		renderFooterActionList(footerPrimaryAction("ctrl+g", "review")),
	)
}

func (m Model) updateExternalControlConfirmationMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if !m.externalControlReviewActive() {
		return m, nil
	}
	if m.externalControlConfirmation.submitting {
		return m, nil
	}
	invocation := m.externalControlConfirmation.operation.Invocation
	switch msg.String() {
	case "d":
		state := *m.externalControlConfirmation
		state.showDetails = !state.showDetails
		state.scrollOffset = 0
		m.externalControlConfirmation = &state
		return m, nil
	case "pgup", "pgdown", "home", "end":
		layout := m.bodyLayout()
		width, height := layout.width, layout.height
		if m.codexVisible() && m.diffView == nil {
			width, height = m.width, m.height
		}
		_, maxScroll, err := m.externalControlConfirmationPanel(width, height)
		if err != nil {
			return m, nil
		}
		state := *m.externalControlConfirmation
		state.scrollOffset = min(state.scrollOffset, maxScroll)
		switch msg.String() {
		case "pgup":
			state.scrollOffset -= max(1, height/2)
		case "pgdown":
			state.scrollOffset += max(1, height/2)
		case "home":
			state.scrollOffset = 0
		case "end":
			state.scrollOffset = maxScroll
		}
		state.scrollOffset = max(0, min(state.scrollOffset, maxScroll))
		m.externalControlConfirmation = &state
		return m, nil
	case "up", "down":
		state := *m.externalControlConfirmation
		last := len(bossui.PermissionChoices(state.operation, state.standingUnavailable, state.workerDelegationEligible, state.workerCleanupEligible, state.reviewedCorrectionPreview != "", len(state.acceptedFollowUps) > 0, state.serialFollowUpPreview != "")) - 1
		state.scrollOffset = 0
		state.errorText = ""
		if msg.String() == "up" {
			state.selected = max(0, state.selected-1)
		} else {
			state.selected = min(last, state.selected+1)
		}
		m.externalControlConfirmation = &state
		return m, nil
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		choices := bossui.PermissionChoices(m.externalControlConfirmation.operation, m.externalControlConfirmation.standingUnavailable, m.externalControlConfirmation.workerDelegationEligible, m.externalControlConfirmation.workerCleanupEligible, m.externalControlConfirmation.reviewedCorrectionPreview != "", len(m.externalControlConfirmation.acceptedFollowUps) > 0, m.externalControlConfirmation.serialFollowUpPreview != "")
		index := int(msg.String()[0] - '1')
		if len(choices) < 2 || index >= len(choices) {
			return m, nil
		}
		state := *m.externalControlConfirmation
		state.selected = index
		state.scrollOffset = 0
		state.errorText = ""
		m.externalControlConfirmation = &state
		if choices[index] == bossui.PermissionAllowAcceptedFollowUps || choices[index] == bossui.PermissionAllowSerialFollowUps {
			return m, nil // Show the exact batch before Enter can authorize it.
		}
		return m.confirmExternalControlChoice(choices[index])
	case "enter":
		choices := bossui.PermissionChoices(m.externalControlConfirmation.operation, m.externalControlConfirmation.standingUnavailable, m.externalControlConfirmation.workerDelegationEligible, m.externalControlConfirmation.workerCleanupEligible, m.externalControlConfirmation.reviewedCorrectionPreview != "", len(m.externalControlConfirmation.acceptedFollowUps) > 0, m.externalControlConfirmation.serialFollowUpPreview != "")
		choice := choices[max(0, min(m.externalControlConfirmation.selected, len(choices)-1))]
		if choice == bossui.PermissionAllowAcceptedFollowUps || choice == bossui.PermissionAllowSerialFollowUps {
			layout := m.bodyLayout()
			width, height := layout.width, layout.height
			if m.codexVisible() && m.diffView == nil {
				width, height = m.width, m.height
			}
			if _, lastPage, err := m.externalControlConfirmationPanel(width, height); err != nil || m.externalControlConfirmation.scrollOffset < lastPage {
				state := *m.externalControlConfirmation
				state.errorText = "Review the full batch. Use End to reach the final page."
				m.externalControlConfirmation = &state
				return m, nil
			}
		}
		return m.confirmExternalControlChoice(choice)
	case "esc", "ctrl+c":
		m.externalControlConfirmation = nil
		m.status = "Agent request denied"
		return m, func() tea.Msg {
			return bossui.ControlInvocationCanceledMsg{Invocation: invocation}
		}
	case "q":
		if invocation.Capability == control.CapabilityTodoCreateWorktreeAndStartEngineer {
			m.status = "Use Enter or Esc for an externally proposed tracked-work operation"
		}
	}
	return m, nil
}

// confirmExternalControlChoice applies one of the dialog's approval scopes.
// Standing scopes save first and execute once the grant is recorded.
func (m Model) confirmExternalControlChoice(choice bossui.PermissionChoice) (tea.Model, tea.Cmd) {
	state := *m.externalControlConfirmation
	switch choice {
	case bossui.PermissionAllowSession, bossui.PermissionAllowAlways, bossui.PermissionAllowSessionWorkers, bossui.PermissionAllowSessionWorkerCleanup, bossui.PermissionAllowExactMessage, bossui.PermissionAllowReviewedCorrections, bossui.PermissionAllowAcceptedFollowUps, bossui.PermissionAllowSerialFollowUps:
		state.submitting = true
		state.errorText = ""
		m.externalControlConfirmation = &state
		return m, m.approveControlPermissionCmd(state.operation.ID, choice)
	case bossui.PermissionAllowPair:
		state.submitting = true
		state.errorText = ""
		m.externalControlConfirmation = &state
		return m, m.approveProjectCollaborationCmd(state.operation.ID)
	}
	invocation := state.operation.Invocation
	m.externalControlConfirmation = nil
	m.status = bossui.ControlProposalSubmittingStatus(invocation)
	return m, func() tea.Msg {
		return bossui.ControlInvocationConfirmedMsg{Invocation: invocation}
	}
}

func acceptedFollowUpApprovalText(op control.Operation, items []store.AcceptedFollowUpItem) string {
	if len(items) == 0 {
		return ""
	}
	var out strings.Builder
	fmt.Fprintf(&out, "%d listed follow-ups in one review, from %s · %s.\n", len(items), strconv.QuoteToASCII(op.ProjectPath), strconv.QuoteToASCII(op.SessionKey))
	for i, item := range items {
		fmt.Fprintf(&out, "\n%d. %s\n%s\n", i+1, strconv.QuoteToASCII(item.Scope), strconv.QuoteToASCII(item.Prompt))
	}
	return out.String()
}

func (m Model) externalControlConfirmationPanel(bodyW, bodyH int) (string, int, error) {
	confirmation := m.externalControlConfirmation
	return bossui.RenderPermissionConfirmationDialog(confirmation.operation, bossui.PermissionConfirmationOptions{
		Preview: confirmation.preview, Busy: confirmation.submitting,
		ErrorText: confirmation.errorText, ScrollOffset: confirmation.scrollOffset,
		ShowDetails: confirmation.showDetails, Selected: confirmation.selected,
		StandingUnavailable:       confirmation.standingUnavailable,
		WorkerCleanupEligible:     confirmation.workerCleanupEligible,
		WorkerDelegationEligible:  confirmation.workerDelegationEligible,
		ReviewedCorrectionPreview: confirmation.reviewedCorrectionPreview,
		AcceptedFollowUpPreview:   acceptedFollowUpApprovalText(confirmation.operation, confirmation.acceptedFollowUps),
		SerialFollowUpPreview:     confirmation.serialFollowUpPreview,
	}, bodyW, bodyH)
}

func (m Model) renderExternalControlConfirmationOverlay(body string, bodyW, bodyH int) string {
	if !m.externalControlReviewActive() {
		return body
	}
	panel, _, err := m.externalControlConfirmationPanel(bodyW, bodyH)
	if err != nil {
		return body
	}
	left := max(0, (bodyW-lipgloss.Width(panel))/2)
	top := max(0, min((bodyH-lipgloss.Height(panel))/3, bodyH-lipgloss.Height(panel)))
	return overlayBlock(body, panel, bodyW, bodyH, left, top)
}

func (m Model) retryExternalControlProposalCmd(operation control.Operation) tea.Cmd {
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		timer := time.NewTimer(500 * time.Millisecond)
		defer timer.Stop()
		select {
		case <-parent.Done():
			return nil
		case <-timer.C:
			return m.loadExternalControlProposalCmd(operation.ID)()
		}
	}
}

func (m Model) recordExternalControlConfirmationCmd(msg bossui.ControlInvocationConfirmedMsg) tea.Cmd {
	svc := m.svc
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		var err error
		if svc == nil || svc.Store() == nil {
			err = errors.New("service store unavailable")
		} else {
			_, err = svc.Store().UpdateControlOperationStatus(
				parent,
				msg.Invocation.RequestID,
				control.OperationRunning,
				nil,
				nil,
			)
		}
		msg.OperationRecorded = true
		return externalControlConfirmationRecordedMsg{confirmed: msg, err: err}
	}
}

func (m Model) recordExternalControlResultCmd(msg bossui.ControlInvocationResultMsg) tea.Cmd {
	svc := m.svc
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		status := control.OperationCompleted
		if msg.OperationPending && msg.Err == nil {
			status = control.OperationRunning
		} else if msg.Err != nil {
			status = control.OperationFailed
		}
		resultPayload := map[string]any{"status": strings.TrimSpace(msg.Status)}
		if msg.WorktreeResult != nil {
			resultPayload["worktree"] = msg.WorktreeResult
		}
		if msg.SubmoduleAlign != nil {
			resultPayload["submodule_align"] = msg.SubmoduleAlign
		}
		if msg.IntegrationResult != nil {
			resultPayload["integration_result"] = msg.IntegrationResult
		}
		if msg.Activity != nil {
			resultPayload["activity"] = msg.Activity
		}
		if msg.Delivery != nil {
			resultPayload["delivery"] = msg.Delivery
		}
		result, _ := json.Marshal(resultPayload)
		var err error
		if svc == nil || svc.Store() == nil {
			err = errors.New("service store unavailable")
		} else {
			_, err = svc.Store().UpdateControlOperationStatus(
				parent,
				msg.Invocation.RequestID,
				status,
				result,
				msg.Err,
			)
		}
		msg.OperationRecorded = true
		return externalControlResultRecordedMsg{result: msg, err: err}
	}
}

func (m Model) recordExternalControlCancellationCmd(msg bossui.ControlInvocationCanceledMsg) tea.Cmd {
	svc := m.svc
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		var (
			operation control.Operation
			err       error
		)
		if svc == nil || svc.Store() == nil {
			err = errors.New("service store unavailable")
		} else {
			operation, err = svc.Store().UpdateControlOperationStatus(
				parent,
				msg.Invocation.RequestID,
				control.OperationCanceled,
				nil,
				nil,
			)
		}
		return externalControlCancellationRecordedMsg{operation: operation, err: err}
	}
}

func (m Model) failExternalControlOperationCmd(operationID string, operationErr error) tea.Cmd {
	svc := m.svc
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		if svc == nil || svc.Store() == nil {
			return externalControlCancellationRecordedMsg{err: errors.New("service store unavailable")}
		}
		_, err := svc.Store().UpdateControlOperationStatus(
			parent,
			operationID,
			control.OperationFailed,
			nil,
			operationErr,
		)
		return externalControlCancellationRecordedMsg{err: err}
	}
}
