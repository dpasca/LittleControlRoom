package tui

import (
	"errors"
	"strings"

	"lcroom/internal/control"
	"lcroom/internal/store"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type engineerDeliveriesDialog struct {
	items    []store.EngineerDeliveryStatus
	selected int
	busy     bool
	err      error
}

type engineerDeliveriesLoadedMsg struct {
	items []store.EngineerDeliveryStatus
	err   error
}

func (m *Model) openEngineerDeliveries() tea.Cmd {
	m.engineerDeliveriesDialog = &engineerDeliveriesDialog{busy: true}
	return m.loadEngineerDeliveriesCmd()
}

func (m Model) loadEngineerDeliveriesCmd() tea.Cmd {
	return func() tea.Msg {
		if m.svc == nil || m.svc.Store() == nil {
			return engineerDeliveriesLoadedMsg{err: errors.New("delivery store unavailable")}
		}
		ctx, cancel := m.actionContext(engineerMessageStoreTimeout)
		defer cancel()
		items, err := m.svc.Store().ListEngineerDeliveryStatuses(ctx, 100)
		return engineerDeliveriesLoadedMsg{items: items, err: err}
	}
}

func (m Model) displayableEngineerDeliveries(items []store.EngineerDeliveryStatus) []store.EngineerDeliveryStatus {
	if !m.privacyMode {
		return items
	}
	var visible []store.EngineerDeliveryStatus
	for _, item := range items {
		if m.engineerDeliveryKnownPublic(item) {
			visible = append(visible, item)
		}
	}
	return visible
}

func (m Model) engineerDeliveryKnownPublic(item store.EngineerDeliveryStatus) bool {
	// An unresolved name or unloaded path cannot be checked for privacy.
	return m.projectPathKnownPublic(item.Origin) && m.projectPathKnownPublic(item.Destination)
}

func (m Model) projectPathKnownPublic(path string) bool {
	project, err := m.resolveControlProjectRef(path, "")
	return err == nil && !project.CategoryPrivate && !m.demoRecordingProjectPrivate(path)
}

func (m Model) updateEngineerDeliveries(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	dialog := *m.engineerDeliveriesDialog
	switch key.String() {
	case "esc", "q":
		m.engineerDeliveriesDialog = nil
		return m, nil
	case externalControlReviewKey:
		m.engineerDeliveriesDialog = nil
		return m.openExternalControlConfirmationReview()
	}
	if dialog.busy {
		return m, nil
	}
	switch key.String() {
	case "up", "k":
		dialog.selected = max(0, dialog.selected-1)
	case "down", "j":
		dialog.selected = min(max(0, len(m.displayableEngineerDeliveries(dialog.items))-1), dialog.selected+1)
	case "r":
		dialog.busy = true
		m.engineerDeliveriesDialog = &dialog
		return m, m.loadEngineerDeliveriesCmd()
	}
	m.engineerDeliveriesDialog = &dialog
	return m, nil
}

func engineerDeliveryLabel(item store.EngineerDeliveryStatus) string {
	switch item.Operation {
	case control.OperationProposed, control.OperationWaitingForConfirmation:
		return "Waiting for approval"
	case control.OperationCanceled:
		return "Canceled"
	case control.OperationFailed:
		return "Failed"
	}
	switch item.State {
	case control.EngineerMessageDelivering:
		return "Delivering"
	case control.EngineerMessageDelivered:
		return "Delivered"
	default:
		return "Queued"
	}
}

func (m Model) renderEngineerDeliveries(body string, width, height int) string {
	dialog := m.engineerDeliveriesDialog
	panelW := min(96, max(36, width-8))
	innerW := max(20, panelW-4)
	lines := []string{renderDialogHeader("Engineer Deliveries", "all projects", "", innerW), ""}
	items := m.displayableEngineerDeliveries(dialog.items)
	selected := min(dialog.selected, max(0, len(items)-1))
	switch {
	case dialog.busy:
		lines = append(lines, detailMutedStyle.Render("Loading..."))
	case dialog.err != nil:
		lines = append(lines, renderWrappedDialogTextLines(detailWarningStyle, innerW, dialog.err.Error())...)
	case len(items) == 0:
		lines = append(lines, detailMutedStyle.Render("No engineer deliveries."))
	default:
		visible := max(1, height-15)
		start := max(0, selected-visible+1)
		for i := start; i < min(len(items), start+visible); i++ {
			item := items[i]
			row := engineerDeliveryLabel(item) + " · " + projectTitle(item.Destination, "") + " · " + item.Provider.Label()
			style := commandPaletteRowStyle
			marker := "  "
			if i == selected {
				style = commandPaletteSelectStyle
				marker = "> "
			}
			lines = append(lines, style.Width(innerW).Render(marker+truncateText(row, innerW-2)))
		}
		item := items[selected]
		lines = append(lines, "", "From "+projectTitle(item.Origin, "")+" · "+item.OperationID)
		if item.MessageID != "" {
			lines = append(lines, "Message "+item.MessageID)
		}
		if !item.Deadline.IsZero() {
			lines = append(lines, "Delivery deadline "+item.Deadline.Local().Format("Mon Jan 2 15:04 MST"))
		}
		if item.Detail != "" {
			lines = append(lines, renderWrappedDialogTextLines(detailMutedStyle, innerW, truncateText(item.Detail, innerW*2))...)
		}
	}
	lines = append(lines, "", strings.Join([]string{
		renderDialogAction("r", "refresh", navigateActionKeyStyle, navigateActionTextStyle),
		renderDialogAction("ctrl+g", "review pending approval", navigateActionKeyStyle, navigateActionTextStyle),
		renderDialogAction("Esc", "close", cancelActionKeyStyle, cancelActionTextStyle),
	}, "   "))
	panel := renderDialogPanel(panelW, innerW, strings.Join(lines, "\n"))
	return overlayBlock(body, panel, width, height, max(0, (width-lipgloss.Width(panel))/2), max(0, (height-lipgloss.Height(panel))/3))
}
