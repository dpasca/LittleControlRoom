package tui

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"lcroom/internal/browserctl"
	"lcroom/internal/codexapp"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const browsersDialogVisibleRows = 9

var (
	managedBrowserListFunc  = browserctl.ListManagedBrowsers
	managedBrowserCloseFunc = browserctl.CloseManagedBrowser
)

// browsersDialogState backs /browsers: every running LCR-managed Chromium with
// its project, session, age and owner, plus a close action for strays.
type browsersDialogState struct {
	Loading   bool
	Error     string
	Items     []browserctl.ManagedBrowserInstance
	Selected  int
	ScannedAt time.Time
	// ClosingPID is the browser whose close is in flight; repeats are ignored.
	ClosingPID int
	// ConfirmPID is an attached browser awaiting a second x press.
	ConfirmPID int
	Notice     string
	NoticeErr  bool
}

type managedBrowsersListedMsg struct {
	items     []browserctl.ManagedBrowserInstance
	err       error
	scannedAt time.Time
}

type managedBrowserClosedMsg struct {
	pid     int
	project string
	result  browserctl.ManagedBrowserTermination
	err     error
}

func (m *Model) openBrowsersDialog() tea.Cmd {
	m.browsersDialog = &browsersDialogState{Loading: true}
	m.err = nil
	m.status = "Listing managed browsers..."
	return m.listManagedBrowsersCmd()
}

func (m Model) listManagedBrowsersCmd() tea.Cmd {
	dataDir := m.appDataDir()
	return func() tea.Msg {
		items, err := managedBrowserListFunc(dataDir)
		return managedBrowsersListedMsg{items: items, err: err, scannedAt: time.Now()}
	}
}

func (m Model) closeManagedBrowserCmd(item browserctl.ManagedBrowserInstance) tea.Cmd {
	dataDir := m.appDataDir()
	project := m.browsersDialogProjectLabel(item)
	return func() tea.Msg {
		result, err := managedBrowserCloseFunc(dataDir, item.PID)
		return managedBrowserClosedMsg{pid: item.PID, project: project, result: result, err: err}
	}
}

func (m Model) applyManagedBrowsersListedMsg(msg managedBrowsersListedMsg) (tea.Model, tea.Cmd) {
	dialog := m.browsersDialog
	if dialog == nil {
		return m, nil
	}
	dialog.Loading = false
	dialog.ScannedAt = msg.scannedAt
	if msg.err != nil {
		dialog.Error = msg.err.Error()
		m.status = "Managed browser scan failed"
		return m, nil
	}
	dialog.Error = ""
	selectedPID := 0
	if item, ok := browsersDialogSelectedItem(dialog); ok {
		selectedPID = item.PID
	}
	dialog.Items = msg.items
	browsersDialogSelectPID(dialog, selectedPID)
	if dialog.ConfirmPID != 0 && !browsersDialogHasPID(dialog, dialog.ConfirmPID) {
		dialog.ConfirmPID = 0
	}
	if dialog.ClosingPID == 0 {
		m.status = browsersDialogCountLabel(dialog.Items)
	}
	return m, nil
}

func (m Model) applyManagedBrowserClosedMsg(msg managedBrowserClosedMsg) (tea.Model, tea.Cmd) {
	dialog := m.browsersDialog
	if dialog != nil && dialog.ClosingPID == msg.pid {
		dialog.ClosingPID = 0
	}
	if msg.err != nil {
		m.reportError(fmt.Sprintf("Close browser PID %d failed", msg.pid), msg.err, "")
		if dialog != nil {
			dialog.Notice = fmt.Sprintf("Could not close browser PID %d: %v", msg.pid, msg.err)
			dialog.NoticeErr = true
		}
	} else {
		status := browserCloseOutcomeLabel(msg.pid, msg.project, msg.result)
		m.err = nil
		m.status = status
		if dialog != nil {
			dialog.Notice = status
			dialog.NoticeErr = false
		}
	}
	if dialog == nil {
		return m, nil
	}
	dialog.Loading = true
	return m, m.listManagedBrowsersCmd()
}

func browserCloseOutcomeLabel(pid int, project string, result browserctl.ManagedBrowserTermination) string {
	target := fmt.Sprintf("browser PID %d", pid)
	if project = strings.TrimSpace(project); project != "" {
		target += " (" + project + ")"
	}
	switch {
	case result.AlreadyGone:
		return "Browser " + strings.TrimPrefix(target, "browser ") + " had already exited"
	case result.Forced:
		return "Closed " + target + " with SIGKILL after SIGTERM timed out"
	default:
		return "Closed " + target + " gracefully"
	}
}

func (m Model) updateBrowsersDialogMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	dialog := m.browsersDialog
	if dialog == nil {
		return m, nil
	}
	switch msg.String() {
	case "esc", "q":
		m.browsersDialog = nil
		m.status = "Managed browsers closed"
		return m, nil
	case "up", "k":
		if dialog.Selected > 0 {
			dialog.Selected--
		}
		dialog.ConfirmPID = 0
		return m, nil
	case "down", "j":
		if dialog.Selected < len(dialog.Items)-1 {
			dialog.Selected++
		}
		dialog.ConfirmPID = 0
		return m, nil
	case "r":
		if dialog.Loading {
			m.status = "Managed browser scan already in progress"
			return m, nil
		}
		dialog.Loading = true
		dialog.Error = ""
		dialog.ConfirmPID = 0
		m.status = "Refreshing managed browsers..."
		return m, m.listManagedBrowsersCmd()
	case "x":
		if dialog.ClosingPID != 0 {
			m.status = fmt.Sprintf("Already closing browser PID %d", dialog.ClosingPID)
			return m, nil
		}
		item, ok := browsersDialogSelectedItem(dialog)
		if !ok {
			m.status = "No managed browser selected"
			return m, nil
		}
		if !item.Orphaned() && dialog.ConfirmPID != item.PID {
			dialog.ConfirmPID = item.PID
			m.status = fmt.Sprintf("Browser PID %d is attached to a live session; press x again to close it", item.PID)
			return m, nil
		}
		dialog.ConfirmPID = 0
		dialog.ClosingPID = item.PID
		dialog.Notice = ""
		m.status = fmt.Sprintf("Closing browser PID %d...", item.PID)
		return m, m.closeManagedBrowserCmd(item)
	case "ctrl+c":
		m.browsersDialog = nil
		return m.updateNormalMode(msg)
	}
	return m, nil
}

func (m Model) renderBrowsersDialogOverlay(body string, bodyW, bodyH int) string {
	panelW := min(bodyW, min(max(68, bodyW-12), 112))
	panelInnerW := max(36, panelW-4)
	maxContentH := max(10, bodyH-6)
	panel := renderDialogPanel(panelW, panelInnerW, m.renderBrowsersDialogContent(panelInnerW, maxContentH))
	left := max(0, (bodyW-lipgloss.Width(panel))/2)
	top := max(0, (bodyH-lipgloss.Height(panel))/4)
	return overlayBlock(body, panel, bodyW, bodyH, left, top)
}

func (m Model) renderBrowsersDialogContent(width, maxHeight int) string {
	dialog := m.browsersDialog
	if dialog == nil {
		return ""
	}
	lines := []string{renderDialogHeader("Managed Browsers", "All Projects", "", width)}
	if !dialog.ScannedAt.IsZero() {
		lines = append(lines, detailField("Scanned", detailMutedStyle.Render(dialog.ScannedAt.Format(timeFieldFormat))))
	}
	switch {
	case dialog.Loading && len(dialog.Items) == 0:
		lines = append(lines, "", commandPaletteHintStyle.Render("Scanning for managed Playwright browsers..."))
	case strings.TrimSpace(dialog.Error) != "":
		lines = append(lines, "", detailDangerStyle.Render("Managed browser scan failed"))
		lines = append(lines, renderWrappedDialogTextLines(detailDangerStyle, width, dialog.Error)...)
	case len(dialog.Items) == 0:
		lines = append(lines, "", detailValueStyle.Render("No managed browsers are running."))
	default:
		lines = append(lines, "", detailWarningStyle.Render(browsersDialogCountLabel(dialog.Items)))
		rowLimit := min(browsersDialogVisibleRows, max(3, maxHeight-len(lines)-12))
		lines = append(lines, m.renderBrowsersDialogRows(width, rowLimit)...)
		if item, ok := browsersDialogSelectedItem(dialog); ok {
			lines = append(lines, "")
			lines = append(lines, m.renderBrowsersDialogDetail(width, item)...)
		}
	}
	if notice := strings.TrimSpace(dialog.Notice); notice != "" {
		style := detailValueStyle
		if dialog.NoticeErr {
			style = detailDangerStyle
		}
		lines = append(lines, "")
		lines = append(lines, renderWrappedDialogTextLines(style, width, notice)...)
	}
	lines = append(lines, "", m.renderBrowsersDialogActions())
	return strings.Join(limitLines(lines, maxHeight), "\n")
}

func (m Model) renderBrowsersDialogActions() string {
	dialog := m.browsersDialog
	closeAction := renderDialogAction("x", "close browser", cancelActionKeyStyle, cancelActionTextStyle)
	if dialog != nil && dialog.ClosingPID != 0 {
		closeAction = disabledActionTextStyle.Render("[" + todoDialogWaitingLabel(m.spinnerFrame) + "]")
	} else if dialog != nil && dialog.ConfirmPID != 0 {
		closeAction = renderDialogAction("x", "confirm close", cancelActionKeyStyle, cancelActionTextStyle)
	}
	return strings.Join([]string{
		closeAction,
		renderDialogAction("r", "refresh", navigateActionKeyStyle, navigateActionTextStyle),
		renderDialogAction("Esc", "close", cancelActionKeyStyle, cancelActionTextStyle),
	}, "   ")
}

func (m Model) renderBrowsersDialogRows(width, limit int) []string {
	dialog := m.browsersDialog
	if dialog == nil || len(dialog.Items) == 0 || limit <= 0 {
		return nil
	}
	browsersDialogSyncSelected(dialog)
	start := 0
	if dialog.Selected >= limit {
		start = dialog.Selected - limit + 1
	}
	end := min(len(dialog.Items), start+limit)
	rows := []string{}
	if start > 0 {
		rows = append(rows, commandPaletteHintStyle.Render(fmt.Sprintf("more above: %d", start)))
	}
	for i := start; i < end; i++ {
		item := dialog.Items[i]
		marker := " "
		style := commandPaletteRowStyle
		if i == dialog.Selected {
			marker = ">"
			style = commandPaletteSelectStyle
		}
		row := fmt.Sprintf("%s PID %-7d %-20s %-22s %-7s %s",
			marker,
			item.PID,
			truncateText(m.browsersDialogProjectLabel(item), 20),
			truncateText(m.browsersDialogSessionLabel(item), 22),
			formatManagedBrowserAge(item.Age),
			browsersDialogStateLabel(item, dialog),
		)
		rows = append(rows, style.Width(width).Render(truncateText(row, width)))
	}
	if end < len(dialog.Items) {
		rows = append(rows, commandPaletteHintStyle.Render(fmt.Sprintf("more below: %d", len(dialog.Items)-end)))
	}
	return rows
}

func (m Model) renderBrowsersDialogDetail(width int, item browserctl.ManagedBrowserInstance) []string {
	lines := []string{commandPaletteTitleStyle.Render("Selected Browser")}
	stateStyle := detailValueStyle
	if item.Orphaned() {
		stateStyle = detailWarningStyle
	}
	fields := []string{
		detailField("PID", detailValueStyle.Render(strconv.Itoa(item.PID))),
		detailField("Age", detailValueStyle.Render(formatManagedBrowserAge(item.Age))),
		detailField("Owner", stateStyle.Render(m.browsersDialogOwnerLabel(item))),
		detailField("Group", detailMutedStyle.Render(fmt.Sprintf("%d (%s)", item.PGID, browserProcessCountLabel(item.ProcessCount)))),
	}
	if item.DebugPort > 0 {
		fields = append(fields, detailField("CDP port", detailMutedStyle.Render(strconv.Itoa(item.DebugPort))))
	}
	if mode := strings.TrimSpace(string(item.LaunchMode)); mode != "" {
		if item.Hidden {
			mode += ", hidden"
		}
		fields = append(fields, detailField("Mode", detailMutedStyle.Render(mode)))
	}
	lines = appendDetailFields(lines, width, fields...)
	if strings.TrimSpace(item.ProjectPath) != "" {
		lines = append(lines, renderWrappedDetailField("Project", detailValueStyle, width, m.displayPathWithHomeTilde(item.ProjectPath)))
	}
	lines = append(lines, renderWrappedDetailField("Session", detailValueStyle, width, m.browsersDialogSessionDetail(item)))
	if strings.TrimSpace(item.ProfileDir) != "" {
		lines = append(lines, renderWrappedDetailField("Profile", detailMutedStyle, width, m.displayPathWithHomeTilde(item.ProfileDir)))
	}
	hint := "Attached to a live Playwright server. Closing it makes that session launch a fresh browser on its next Playwright call; logins in the profile are kept."
	if item.Orphaned() {
		hint = "Its owner is gone, so nothing can drive it; it only blocks the profile. x closes it gracefully (SIGTERM, then SIGKILL for its process group)."
	}
	lines = append(lines, renderWrappedDialogTextLines(commandPaletteHintStyle, width, hint)...)
	return lines
}

func (m Model) browsersDialogProjectLabel(item browserctl.ManagedBrowserInstance) string {
	if strings.TrimSpace(item.ProjectPath) == "" || strings.TrimSpace(item.ProjectPath) == "." {
		return "(unknown project)"
	}
	return m.runtimeOwnerLabel(item.ProjectPath)
}

// browsersDialogLiveSession finds the open embedded session that owns the
// browser's session key, using only cached snapshots.
func (m Model) browsersDialogLiveSession(item browserctl.ManagedBrowserInstance) (codexapp.Snapshot, bool) {
	key := strings.TrimSpace(item.SessionKey)
	if key == "" {
		return codexapp.Snapshot{}, false
	}
	for _, snapshot := range m.liveCodexSnapshots() {
		if strings.TrimSpace(snapshot.ManagedBrowserSessionKey) == key {
			return snapshot, true
		}
	}
	return codexapp.Snapshot{}, false
}

func (m Model) browsersDialogSessionLabel(item browserctl.ManagedBrowserInstance) string {
	provider := browsersDialogProviderLabel(item.Provider)
	if snapshot, ok := m.browsersDialogLiveSession(item); ok {
		if thread := strings.TrimSpace(snapshot.ThreadID); thread != "" {
			return provider + " " + shortID(thread)
		}
		return provider + " (open)"
	}
	if key := strings.TrimSpace(item.SessionKey); key != "" {
		return provider + " " + shortID(key)
	}
	return provider
}

func (m Model) browsersDialogSessionDetail(item browserctl.ManagedBrowserInstance) string {
	provider := browsersDialogProviderLabel(item.Provider)
	key := strings.TrimSpace(item.SessionKey)
	if key == "" {
		return provider + " session unknown"
	}
	if snapshot, ok := m.browsersDialogLiveSession(item); ok {
		if thread := strings.TrimSpace(snapshot.ThreadID); thread != "" {
			return fmt.Sprintf("%s session %s (open in LCR); browser key %s", provider, thread, key)
		}
		return fmt.Sprintf("%s session open in LCR; browser key %s", provider, key)
	}
	return fmt.Sprintf("%s; browser key %s (no open LCR session)", provider, key)
}

func browsersDialogProviderLabel(provider string) string {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return "Unknown agent"
	}
	if label := codexapp.Provider(provider).Normalized().Label(); strings.TrimSpace(label) != "" {
		return label
	}
	return provider
}

func (m Model) browsersDialogOwnerLabel(item browserctl.ManagedBrowserInstance) string {
	if item.Orphaned() {
		if reason := strings.TrimSpace(item.OwnerReason); reason != "" {
			return "orphaned: " + reason
		}
		return "orphaned"
	}
	return fmt.Sprintf("attached to PID %d", item.PPID)
}

func browsersDialogStateLabel(item browserctl.ManagedBrowserInstance, dialog *browsersDialogState) string {
	if dialog != nil && dialog.ClosingPID == item.PID {
		return "closing..."
	}
	if dialog != nil && dialog.ConfirmPID == item.PID {
		return "press x again"
	}
	if item.Orphaned() {
		return "orphaned"
	}
	return "attached"
}

func browsersDialogCountLabel(items []browserctl.ManagedBrowserInstance) string {
	if len(items) == 0 {
		return "No managed browsers are running"
	}
	orphaned := 0
	for _, item := range items {
		if item.Orphaned() {
			orphaned++
		}
	}
	label := formatCount(len(items), "running browser")
	if orphaned > 0 {
		label += fmt.Sprintf(" (%d orphaned)", orphaned)
	}
	return label
}

func browserProcessCountLabel(count int) string {
	if count <= 1 {
		return "1 process"
	}
	return fmt.Sprintf("%d processes", count)
}

// formatManagedBrowserAge renders a process age compactly: 45s, 12m, 3h05m, 1d02h.
func formatManagedBrowserAge(age time.Duration) string {
	if age <= 0 {
		return "-"
	}
	switch {
	case age < time.Minute:
		return fmt.Sprintf("%ds", int(age/time.Second))
	case age < time.Hour:
		return fmt.Sprintf("%dm", int(age/time.Minute))
	case age < 24*time.Hour:
		return fmt.Sprintf("%dh%02dm", int(age/time.Hour), int(age%time.Hour/time.Minute))
	default:
		return fmt.Sprintf("%dd%02dh", int(age/(24*time.Hour)), int(age%(24*time.Hour)/time.Hour))
	}
}

func browsersDialogSyncSelected(dialog *browsersDialogState) {
	if dialog == nil {
		return
	}
	if len(dialog.Items) == 0 {
		dialog.Selected = 0
		return
	}
	dialog.Selected = clampInt(dialog.Selected, 0, len(dialog.Items)-1)
}

func browsersDialogSelectPID(dialog *browsersDialogState, pid int) {
	if dialog == nil {
		return
	}
	if pid > 0 {
		for i, item := range dialog.Items {
			if item.PID == pid {
				dialog.Selected = i
				return
			}
		}
	}
	browsersDialogSyncSelected(dialog)
}

func browsersDialogHasPID(dialog *browsersDialogState, pid int) bool {
	if dialog == nil {
		return false
	}
	for _, item := range dialog.Items {
		if item.PID == pid {
			return true
		}
	}
	return false
}

func browsersDialogSelectedItem(dialog *browsersDialogState) (browserctl.ManagedBrowserInstance, bool) {
	if dialog == nil || len(dialog.Items) == 0 {
		return browserctl.ManagedBrowserInstance{}, false
	}
	browsersDialogSyncSelected(dialog)
	return dialog.Items[dialog.Selected], true
}
