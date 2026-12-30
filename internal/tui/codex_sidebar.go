package tui

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"lcroom/internal/browserctl"
	"lcroom/internal/codexapp"
	"lcroom/internal/model"
	"lcroom/internal/procinspect"
	"lcroom/internal/projectrun"
	"lcroom/internal/scanner"
	"lcroom/internal/service"
	"lcroom/internal/uistyle"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type embeddedCodexPanelFocus string

const (
	embeddedCodexFocusMain    embeddedCodexPanelFocus = ""
	embeddedCodexFocusSidebar embeddedCodexPanelFocus = "sidebar"
)

type embeddedCodexSidebarSection int

const (
	embeddedCodexSidebarSession embeddedCodexSidebarSection = iota
	embeddedCodexSidebarRecentTurns
	embeddedCodexSidebarQuality
	embeddedCodexSidebarVision
	embeddedCodexSidebarBrowser
	embeddedCodexSidebarMCP
	embeddedCodexSidebarDiff
	embeddedCodexSidebarProcesses
	embeddedCodexSidebarSummary
	embeddedCodexSidebarSectionCount
)

const (
	embeddedSidebarDiffAutoInterval        = 2 * time.Second
	embeddedSidebarPreviewTextLimit        = 52
	embeddedSidebarSummaryPreviewTextLimit = embeddedSidebarPreviewTextLimit * 3
)

var embeddedSidebarMutedStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("248"))

type embeddedSidebarDiffState struct {
	ProjectPath string
	Loading     bool
	Seq         int64
	Preview     *service.DiffPreview
	Clean       bool
	NoGit       bool
	Branch      string
	ProjectName string
	Err         string
	UpdatedAt   time.Time
}

type embeddedSidebarDiffPreviewMsg struct {
	projectPath string
	seq         int64
	preview     service.DiffPreview
	clean       bool
	noGit       bool
	branch      string
	projectName string
	err         error
}

type embeddedSidebarDetailState struct {
	Section     embeddedCodexSidebarSection
	ProjectPath string
	Offset      int
}

func codexSidebarTargetWidth(width int) int {
	if width < 104 {
		return 0
	}
	sidebarWidth := clampInt(width/3, 34, 46)
	if width-sidebarWidth-1 < 64 {
		return 0
	}
	return sidebarWidth
}

func (m Model) embeddedCodexSidebarAvailable() bool {
	width := m.width
	if width <= 0 {
		width = 120
	}
	return codexSidebarTargetWidth(width) > 0
}

func (m Model) embeddedCodexMainWidth() int {
	width := m.width
	if width <= 0 {
		width = 120
	}
	sidebarWidth := codexSidebarTargetWidth(width)
	if sidebarWidth == 0 {
		return width
	}
	return max(24, width-sidebarWidth-1)
}

func (m Model) codexMainFocused() bool {
	return m.codexPanelFocus != embeddedCodexFocusSidebar
}

func (m *Model) normalizeEmbeddedCodexFocus() {
	if !m.embeddedCodexSidebarAvailable() && m.codexPanelFocus != embeddedCodexFocusMain {
		m.codexPanelFocus = embeddedCodexFocusMain
	}
	if m.codexSidebarSelected < 0 || m.codexSidebarSelected >= embeddedCodexSidebarSectionCount {
		m.codexSidebarSelected = embeddedCodexSidebarProcesses
	}
}

func (m *Model) focusEmbeddedCodexMain(status string) tea.Cmd {
	m.codexPanelFocus = embeddedCodexFocusMain
	m.status = firstNonEmptyTrimmed(status, "Focus: engineer session")
	return m.codexInput.Focus()
}

func (m *Model) focusEmbeddedCodexSidebar() tea.Cmd {
	if !m.embeddedCodexSidebarAvailable() {
		m.status = "Embedded sidebar is hidden at this width"
		return nil
	}
	m.codexPanelFocus = embeddedCodexFocusSidebar
	m.codexInput.Blur()
	m.status = "Focus: embedded sidebar"
	return nil
}

func (m *Model) normalizeEmbeddedSidebarSelection(snapshot codexapp.Snapshot) {
	if m.codexSidebarSelected < 0 || m.codexSidebarSelected >= embeddedCodexSidebarSectionCount {
		m.codexSidebarSelected = embeddedCodexSidebarProcesses
	}
	// Typing does not change the selected section. Avoid rebuilding every
	// section (including recent-turn labels) just to retain a valid selection.
	if m.embeddedSidebarSectionAvailable(snapshot, m.embeddedSidebarProjectPath(snapshot), m.codexSidebarSelected) {
		return
	}
	sections := m.embeddedSidebarVisibleSections(snapshot)
	if len(sections) == 0 {
		return
	}
	for _, section := range sections {
		if section == m.codexSidebarSelected {
			return
		}
	}
	for _, section := range sections {
		if section == embeddedCodexSidebarProcesses {
			m.codexSidebarSelected = section
			return
		}
	}
	m.codexSidebarSelected = sections[0]
}

func (m Model) embeddedSidebarVisibleSections(snapshot codexapp.Snapshot) []embeddedCodexSidebarSection {
	projectPath := m.embeddedSidebarProjectPath(snapshot)
	candidates := []embeddedCodexSidebarSection{
		embeddedCodexSidebarSession,
		embeddedCodexSidebarRecentTurns,
		embeddedCodexSidebarQuality,
		embeddedCodexSidebarVision,
		embeddedCodexSidebarBrowser,
		embeddedCodexSidebarMCP,
		embeddedCodexSidebarDiff,
		embeddedCodexSidebarProcesses,
		embeddedCodexSidebarSummary,
	}
	sections := make([]embeddedCodexSidebarSection, 0, len(candidates))
	for _, section := range candidates {
		if m.embeddedSidebarSectionAvailable(snapshot, projectPath, section) {
			sections = append(sections, section)
		}
	}
	return sections
}

func (m Model) embeddedSidebarSectionAvailable(snapshot codexapp.Snapshot, projectPath string, section embeddedCodexSidebarSection) bool {
	switch section {
	case embeddedCodexSidebarSession:
		return len(m.embeddedSidebarSessionRows(snapshot, 1)) > 0
	case embeddedCodexSidebarRecentTurns:
		return len(embeddedSidebarRecentTurns(snapshot, 5)) > 0
	case embeddedCodexSidebarQuality:
		return len(embeddedSidebarQualitySummaryRows(snapshot, 1)) > 0
	case embeddedCodexSidebarVision:
		return len(embeddedSidebarVisionSummaryRows(snapshot, 1)) > 0
	case embeddedCodexSidebarBrowser:
		return len(m.embeddedSidebarBrowserRows(snapshot, 1)) > 0
	case embeddedCodexSidebarMCP:
		return len(embeddedSidebarMCPRows(snapshot, 1, 1)) > 0
	case embeddedCodexSidebarDiff, embeddedCodexSidebarProcesses:
		return normalizeProjectPath(projectPath) != ""
	case embeddedCodexSidebarSummary:
		summary, style, ok := m.embeddedSidebarSummary(snapshot)
		return ok && len(embeddedSidebarPreviewRows(summary, style, 1)) > 0
	default:
		return false
	}
}

func (m *Model) moveEmbeddedSidebarSelection(snapshot codexapp.Snapshot, delta int) {
	sections := m.embeddedSidebarVisibleSections(snapshot)
	if len(sections) == 0 {
		return
	}
	if m.codexSidebarSelected == embeddedCodexSidebarRecentTurns {
		turns := embeddedSidebarRecentTurns(snapshot, 5)
		m.codexSidebarTurnSelected = clampInt(m.codexSidebarTurnSelected, 0, max(0, len(turns)-1))
		switch {
		case delta < 0 && m.codexSidebarTurnSelected > 0:
			m.codexSidebarTurnSelected--
			m.status = "Recent turn: " + turns[m.codexSidebarTurnSelected].Label + " (Enter jump)"
			return
		case delta > 0 && m.codexSidebarTurnSelected+1 < len(turns):
			m.codexSidebarTurnSelected++
			m.status = "Recent turn: " + turns[m.codexSidebarTurnSelected].Label + " (Enter jump)"
			return
		}
	}
	idx := -1
	for i, section := range sections {
		if section == m.codexSidebarSelected {
			idx = i
			break
		}
	}
	if idx < 0 {
		idx = 0
	} else {
		idx += delta
	}
	for idx < 0 {
		idx += len(sections)
	}
	idx %= len(sections)
	m.codexSidebarSelected = sections[idx]
	if m.codexSidebarSelected == embeddedCodexSidebarRecentTurns {
		turns := embeddedSidebarRecentTurns(snapshot, 5)
		if delta < 0 {
			m.codexSidebarTurnSelected = max(0, len(turns)-1)
		} else {
			m.codexSidebarTurnSelected = 0
		}
	}
	m.status = "Sidebar: " + strings.ToLower(embeddedSidebarSectionTitle(m.codexSidebarSelected))
	if m.codexSidebarSelected == embeddedCodexSidebarRecentTurns {
		turns := embeddedSidebarRecentTurns(snapshot, 5)
		if len(turns) > 0 {
			m.status = "Recent turn: " + turns[m.codexSidebarTurnSelected].Label + " (Enter jump)"
		}
	} else if m.codexSidebarSelected != embeddedCodexSidebarDiff {
		m.status += " (Enter details)"
	}
}

func (m Model) updateCodexSidebarMode(snapshot codexapp.Snapshot, msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	projectPath := m.embeddedSidebarProjectPath(snapshot)
	m.normalizeEmbeddedSidebarSelection(snapshot)
	switch msg.String() {
	case "alt+s":
		cmd := m.focusEmbeddedCodexMain("")
		return m, cmd
	case "esc":
		cmd := m.focusEmbeddedCodexMain("Focus: engineer session")
		return m, cmd
	case "up", "k", "shift+tab":
		m.moveEmbeddedSidebarSelection(snapshot, -1)
		return m, nil
	case "down", "j", "tab":
		m.moveEmbeddedSidebarSelection(snapshot, 1)
		return m, nil
	case "r":
		m.status = "Refreshing sidebar state..."
		cmd := m.refreshEmbeddedSidebarCmd(projectPath)
		return m, cmd
	case "enter":
		switch m.codexSidebarSelected {
		case embeddedCodexSidebarDiff:
			return m.openEmbeddedSidebarDiff(projectPath)
		case embeddedCodexSidebarRecentTurns:
			turns := embeddedSidebarRecentTurns(snapshot, 5)
			if len(turns) == 0 {
				return m, nil
			}
			index := clampInt(m.codexSidebarTurnSelected, 0, len(turns)-1)
			return m.jumpToCodexTurn(turns[index])
		default:
			return m.openEmbeddedSidebarDetail(snapshot, projectPath, m.codexSidebarSelected)
		}
	}
	return m, nil
}

func embeddedSidebarSectionTitle(section embeddedCodexSidebarSection) string {
	switch section {
	case embeddedCodexSidebarSession:
		return "Session"
	case embeddedCodexSidebarRecentTurns:
		return "Recent Turns"
	case embeddedCodexSidebarQuality:
		return "Quality"
	case embeddedCodexSidebarVision:
		return "Vision"
	case embeddedCodexSidebarBrowser:
		return "Browser"
	case embeddedCodexSidebarMCP:
		return "Used MCPs"
	case embeddedCodexSidebarDiff:
		return "Diff Summary"
	case embeddedCodexSidebarProcesses:
		return "Processes & Tasks"
	case embeddedCodexSidebarSummary:
		return "Summary"
	default:
		return "Sidebar"
	}
}

func (m Model) openEmbeddedSidebarDetail(snapshot codexapp.Snapshot, projectPath string, section embeddedCodexSidebarSection) (tea.Model, tea.Cmd) {
	projectPath = normalizeProjectPath(projectPath)
	if !m.embeddedSidebarSectionAvailable(snapshot, projectPath, section) {
		m.status = embeddedSidebarSectionTitle(section) + " details unavailable"
		return m, nil
	}
	m.embeddedSidebarDetail = &embeddedSidebarDetailState{
		Section:     section,
		ProjectPath: projectPath,
	}
	m.status = embeddedSidebarSectionTitle(section) + " details open"
	return m, nil
}

func (m Model) updateEmbeddedSidebarDetailMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "enter", "q":
		title := "Sidebar"
		if m.embeddedSidebarDetail != nil {
			title = embeddedSidebarSectionTitle(m.embeddedSidebarDetail.Section)
		}
		m.embeddedSidebarDetail = nil
		m.status = title + " details closed"
		return m, nil
	case "up", "k":
		return m.moveEmbeddedSidebarDetailOffset(-1), nil
	case "down", "j":
		return m.moveEmbeddedSidebarDetailOffset(1), nil
	case "pgup", "ctrl+u":
		return m.moveEmbeddedSidebarDetailOffset(-m.embeddedSidebarDetailPageSize()), nil
	case "pgdown", "ctrl+d":
		return m.moveEmbeddedSidebarDetailOffset(m.embeddedSidebarDetailPageSize()), nil
	case "home":
		if m.embeddedSidebarDetail != nil {
			m.embeddedSidebarDetail.Offset = 0
			m.status = embeddedSidebarSectionTitle(m.embeddedSidebarDetail.Section) + " details top"
		}
		return m, nil
	case "end":
		if m.embeddedSidebarDetail != nil {
			_, maxOffset, _ := m.embeddedSidebarDetailScrollBounds()
			m.embeddedSidebarDetail.Offset = maxOffset
			m.status = embeddedSidebarSectionTitle(m.embeddedSidebarDetail.Section) + " details bottom"
		}
		return m, nil
	}
	return m, nil
}

func (m Model) moveEmbeddedSidebarDetailOffset(delta int) Model {
	if m.embeddedSidebarDetail == nil || delta == 0 {
		return m
	}
	offset, maxOffset, _ := m.embeddedSidebarDetailScrollBounds()
	next := clampInt(offset+delta, 0, maxOffset)
	m.embeddedSidebarDetail.Offset = next
	title := embeddedSidebarSectionTitle(m.embeddedSidebarDetail.Section)
	if maxOffset == 0 {
		m.status = title + " details fit"
	} else {
		m.status = fmt.Sprintf("%s details %d/%d", title, next+1, maxOffset+1)
	}
	return m
}

func (m Model) embeddedSidebarDetailPageSize() int {
	_, _, pageSize := m.embeddedSidebarDetailScrollBounds()
	return max(1, pageSize)
}

func (m Model) embeddedSidebarDetailScrollBounds() (offset, maxOffset, pageSize int) {
	detail := m.embeddedSidebarDetail
	if detail == nil {
		return 0, 0, 1
	}
	width, maxHeight := m.embeddedSidebarDetailContentGeometry()
	rows := m.embeddedSidebarDetailRowsForCurrentSnapshot(width)
	rowLimit := embeddedSidebarDetailRowLimit(maxHeight)
	maxOffset = max(0, len(rows)-rowLimit)
	offset = clampInt(detail.Offset, 0, maxOffset)
	pageSize = rowLimit
	return offset, maxOffset, pageSize
}

func (m Model) embeddedSidebarDetailContentGeometry() (width, maxHeight int) {
	bodyW := m.width
	if bodyW <= 0 {
		bodyW = 120
	}
	bodyH := m.height
	if bodyH <= 0 {
		bodyH = 30
	}
	panelWidth := min(bodyW, min(max(58, bodyW-16), 94))
	return max(32, panelWidth-4), max(8, bodyH-4)
}

func embeddedSidebarDetailRowLimit(maxHeight int) int {
	const headerRows = 1
	const actionRows = 2
	return max(1, maxHeight-headerRows-actionRows)
}

func (m Model) embeddedSidebarDetailRowsForCurrentSnapshot(width int) []string {
	detail := m.embeddedSidebarDetail
	if detail == nil {
		return nil
	}
	snapshot, ok := m.currentCodexSnapshot()
	if !ok {
		return nil
	}
	projectPath := normalizeProjectPath(firstNonEmptyString(detail.ProjectPath, m.embeddedSidebarProjectPath(snapshot)))
	rows := m.embeddedSidebarDetailRows(detail.Section, snapshot, projectPath, width)
	if len(rows) == 0 {
		return []string{embeddedSidebarMutedStyle.Render(fitLine("No details available", width))}
	}
	return rows
}

func (m Model) renderEmbeddedSidebarDetailOverlay(body string, bodyW, bodyH int) string {
	panel := m.renderEmbeddedSidebarDetail(bodyW, bodyH)
	if strings.TrimSpace(panel) == "" {
		return body
	}
	panelWidth := lipgloss.Width(panel)
	panelHeight := lipgloss.Height(panel)
	left := max(0, (bodyW-panelWidth)/2)
	top := max(0, (bodyH-panelHeight)/4)
	return overlayBlock(body, panel, bodyW, bodyH, left, top)
}

func (m Model) renderEmbeddedSidebarDetail(bodyW, bodyH int) string {
	if m.embeddedSidebarDetail == nil {
		return ""
	}
	panelWidth := min(bodyW, min(max(58, bodyW-16), 94))
	panelInnerWidth := max(32, panelWidth-4)
	maxContentHeight := max(8, bodyH-4)
	return renderDialogPanel(panelWidth, panelInnerWidth, m.renderEmbeddedSidebarDetailContent(panelInnerWidth, maxContentHeight))
}

func (m Model) renderEmbeddedSidebarDetailContent(width, maxHeight int) string {
	detail := m.embeddedSidebarDetail
	if detail == nil {
		return ""
	}
	snapshot, ok := m.currentCodexSnapshot()
	if !ok {
		return strings.Join([]string{
			renderDialogHeader("Sidebar", "", "", width),
			embeddedSidebarMutedStyle.Render(fitLine("Embedded session is no longer available", width)),
			"",
			renderHelpPanelActionRow(renderDialogAction("Esc", "close", cancelActionKeyStyle, cancelActionTextStyle)),
		}, "\n")
	}
	projectPath := normalizeProjectPath(firstNonEmptyString(detail.ProjectPath, m.embeddedSidebarProjectPath(snapshot)))
	rows := m.embeddedSidebarDetailRows(detail.Section, snapshot, projectPath, width)
	if len(rows) == 0 {
		rows = []string{embeddedSidebarMutedStyle.Render(fitLine("No details available", width))}
	}
	rowLimit := embeddedSidebarDetailRowLimit(maxHeight)
	maxOffset := max(0, len(rows)-rowLimit)
	offset := clampInt(detail.Offset, 0, maxOffset)
	if len(rows) > rowLimit {
		rows = append([]string{}, rows[offset:min(len(rows), offset+rowLimit)]...)
	}
	actions := []string{
		renderDialogAction("Up/Dn", "scroll", navigateActionKeyStyle, navigateActionTextStyle),
	}
	if maxOffset == 0 {
		actions = nil
	}
	actions = append(actions,
		renderDialogAction("Enter", "close", commitActionKeyStyle, commitActionTextStyle),
		renderDialogAction("Esc", "close", cancelActionKeyStyle, cancelActionTextStyle),
	)
	actionRows := []string{
		"",
		renderHelpPanelActionRow(actions...),
	}
	headerRows := []string{renderDialogHeader(embeddedSidebarSectionTitle(detail.Section), "", "", width)}
	lines := append(headerRows, rows...)
	lines = append(lines, actionRows...)
	return strings.Join(lines, "\n")
}

func (m Model) embeddedSidebarDetailRows(section embeddedCodexSidebarSection, snapshot codexapp.Snapshot, projectPath string, width int) []string {
	switch section {
	case embeddedCodexSidebarSession:
		return embeddedSidebarSessionDetailRows(snapshot, width)
	case embeddedCodexSidebarQuality:
		return embeddedSidebarQualityDetailRows(snapshot, width)
	case embeddedCodexSidebarVision:
		return embeddedSidebarVisionDetailRows(snapshot, width)
	case embeddedCodexSidebarBrowser:
		return m.embeddedSidebarBrowserDetailRows(snapshot, width)
	case embeddedCodexSidebarMCP:
		return embeddedSidebarMCPDetailRows(snapshot, width)
	case embeddedCodexSidebarProcesses:
		rows := m.embeddedSidebarProcessDetailRows(snapshot, projectPath, width, 0)
		if len(rows) == 0 {
			return []string{embeddedSidebarMutedStyle.Render(fitLine("No active project processes", width))}
		}
		return rows
	case embeddedCodexSidebarSummary:
		summary, style, ok := m.embeddedSidebarSummary(snapshot)
		if !ok {
			return nil
		}
		return embeddedSidebarWrappedRows(summary, style, width)
	default:
		return nil
	}
}

func (m Model) openEmbeddedSidebarDiff(projectPath string) (tea.Model, tea.Cmd) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		m.status = "Diff unavailable: no project"
		return m, nil
	}
	project, _ := m.projectSummaryByPathAllProjects(projectPath)
	projectName := strings.TrimSpace(project.Name)
	if projectName == "" {
		projectName = filepath.Base(projectPath)
	}
	m.persistVisibleCodexDraft()
	m.codexHiddenProject = projectPath
	m.codexVisibleProject = ""
	m.codexPanelFocus = embeddedCodexFocusMain
	m.codexInput.Blur()
	cmd := m.startDiffView(projectPath, projectName)
	if m.diffView != nil {
		m.diffView.returnToCodexProject = projectPath
	}
	return m, cmd
}

func (m Model) returnFromDiffToEmbeddedCodex(stageAskPrompt bool) (tea.Model, tea.Cmd) {
	if m.diffView == nil || strings.TrimSpace(m.diffView.returnToCodexProject) == "" {
		return m.closeDiffView("Diff view closed")
	}
	projectPath := strings.TrimSpace(m.diffView.returnToCodexProject)
	m.clearPendingGitSummary(m.diffView.ProjectPath)
	m.diffView = nil
	updated, cmd := m.showCodexProject(projectPath, "Back to engineer session")
	m = normalizeUpdateModel(updated)
	if stageAskPrompt && strings.TrimSpace(m.codexInput.Value()) == "" {
		prompt := "Please review the current diff and call out bugs, regressions, and missing tests."
		m.setCodexComposerValue(prompt, len([]rune(prompt)))
		m.persistVisibleCodexDraft()
	}
	return m, cmd
}

func (m *Model) refreshEmbeddedSidebarCmd(projectPath string) tea.Cmd {
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" {
		return nil
	}
	return batchCmds(
		m.requestEmbeddedSidebarDiffRefreshCmd(projectPath),
		m.requestRuntimeSnapshotsRefreshCmd(),
		m.requestProcessScanCmd(projectPath),
	)
}

func (m *Model) requestVisibleBusyEmbeddedSidebarDiffRefreshCmd() tea.Cmd {
	projectPath := normalizeProjectPath(m.codexVisibleProject)
	if projectPath == "" {
		return nil
	}
	snapshot, ok := m.codexCachedSnapshot(projectPath)
	if !ok || snapshot.Closed || !snapshot.Busy {
		return nil
	}
	return m.requestVisibleEmbeddedSidebarDiffRefreshCmd(projectPath, false)
}

func (m *Model) requestVisibleEmbeddedSidebarDiffRefreshCmd(projectPath string, force bool) tea.Cmd {
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" || projectPath != normalizeProjectPath(m.codexVisibleProject) {
		return nil
	}
	if !m.embeddedCodexSidebarAvailable() {
		return nil
	}
	if m.embeddedSidebarProjectKnownNonGit(projectPath) {
		return nil
	}
	if state, ok := m.embeddedSidebarDiffState(projectPath); ok && state.Loading {
		return nil
	}
	now := m.currentTime()
	if !force {
		if m.embeddedSidebarDiffAutoAt == nil {
			m.embeddedSidebarDiffAutoAt = make(map[string]time.Time)
		}
		if last := m.embeddedSidebarDiffAutoAt[projectPath]; !last.IsZero() && now.Before(last.Add(embeddedSidebarDiffAutoInterval)) {
			return nil
		}
	}
	cmd := m.requestEmbeddedSidebarDiffRefreshCmd(projectPath)
	if cmd == nil {
		return nil
	}
	if m.embeddedSidebarDiffAutoAt == nil {
		m.embeddedSidebarDiffAutoAt = make(map[string]time.Time)
	}
	m.embeddedSidebarDiffAutoAt[projectPath] = now
	return cmd
}

func (m *Model) requestEmbeddedSidebarDiffRefreshCmd(projectPath string) tea.Cmd {
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" || m.svc == nil {
		return nil
	}
	if m.embeddedSidebarDiffs == nil {
		m.embeddedSidebarDiffs = make(map[string]embeddedSidebarDiffState)
	}
	current := m.embeddedSidebarDiffs[projectPath]
	if current.Loading {
		return nil
	}
	m.embeddedSidebarDiffSeq++
	seq := m.embeddedSidebarDiffSeq
	current.ProjectPath = projectPath
	current.Loading = true
	current.Seq = seq
	m.embeddedSidebarDiffs[projectPath] = current
	return func() tea.Msg {
		ctx, cancel := m.actionContext(tuiGitActionTimeout)
		defer cancel()
		preview, err := m.svc.PrepareDiffSummary(ctx, projectPath)
		err = timeoutActionError(err, tuiGitActionTimeout, "preparing the sidebar diff summary")
		if err != nil {
			var noDiffErr service.NoDiffChangesError
			if errors.As(err, &noDiffErr) {
				return embeddedSidebarDiffPreviewMsg{
					projectPath: projectPath,
					seq:         seq,
					clean:       true,
					branch:      noDiffErr.Branch,
					projectName: noDiffErr.ProjectName,
				}
			}
			var noGitErr service.NoGitRepositoryError
			if errors.As(err, &noGitErr) {
				return embeddedSidebarDiffPreviewMsg{
					projectPath: projectPath,
					seq:         seq,
					noGit:       true,
					projectName: noGitErr.ProjectName,
				}
			}
			return embeddedSidebarDiffPreviewMsg{projectPath: projectPath, seq: seq, err: err}
		}
		return embeddedSidebarDiffPreviewMsg{projectPath: projectPath, seq: seq, preview: preview}
	}
}

func (m Model) applyEmbeddedSidebarDiffPreviewMsg(msg embeddedSidebarDiffPreviewMsg) (tea.Model, tea.Cmd) {
	projectPath := normalizeProjectPath(msg.projectPath)
	if projectPath == "" {
		return m, nil
	}
	if m.embeddedSidebarDiffs == nil {
		m.embeddedSidebarDiffs = make(map[string]embeddedSidebarDiffState)
	}
	current := m.embeddedSidebarDiffs[projectPath]
	if current.Seq != 0 && msg.seq != 0 && current.Seq != msg.seq {
		return m, nil
	}
	current.ProjectPath = projectPath
	current.Loading = false
	current.Seq = msg.seq
	current.UpdatedAt = m.currentTime()
	current.Preview = nil
	current.Clean = msg.clean
	current.NoGit = msg.noGit
	current.Branch = strings.TrimSpace(msg.branch)
	current.ProjectName = strings.TrimSpace(msg.projectName)
	current.Err = ""
	if msg.err != nil {
		current.Err = strings.TrimSpace(msg.err.Error())
	} else if msg.noGit {
		current.Clean = false
	} else if !msg.clean {
		preview := msg.preview
		current.Preview = &preview
		current.Branch = strings.TrimSpace(preview.Branch)
		current.ProjectName = strings.TrimSpace(preview.ProjectName)
	}
	m.embeddedSidebarDiffs[projectPath] = current
	return m, nil
}

func (m *Model) rememberEmbeddedSidebarDiffPreview(preview service.DiffPreview) {
	projectPath := normalizeProjectPath(preview.ProjectPath)
	if projectPath == "" {
		return
	}
	if m.embeddedSidebarDiffs == nil {
		m.embeddedSidebarDiffs = make(map[string]embeddedSidebarDiffState)
	}
	current := m.embeddedSidebarDiffs[projectPath]
	preview.ProjectPath = projectPath
	// The sidebar outlives the diff view. Do not retain patches or image
	// bytes, or mutate the slice still in use by the full view.
	preview.Files = slices.Clone(preview.Files)
	for i := range preview.Files {
		preview.Files[i].Body = ""
		preview.Files[i].OldImage = nil
		preview.Files[i].NewImage = nil
	}
	current.ProjectPath = projectPath
	current.Loading = false
	current.Preview = &preview
	current.Clean = false
	current.NoGit = false
	current.Branch = strings.TrimSpace(preview.Branch)
	current.ProjectName = strings.TrimSpace(preview.ProjectName)
	current.Err = ""
	current.UpdatedAt = m.currentTime()
	m.embeddedSidebarDiffs[projectPath] = current
}

func (m *Model) rememberEmbeddedSidebarCleanDiff(projectPath, projectName, branch string) {
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" {
		return
	}
	if m.embeddedSidebarDiffs == nil {
		m.embeddedSidebarDiffs = make(map[string]embeddedSidebarDiffState)
	}
	current := m.embeddedSidebarDiffs[projectPath]
	current.ProjectPath = projectPath
	current.Loading = false
	current.Preview = nil
	current.Clean = true
	current.NoGit = false
	current.Branch = strings.TrimSpace(branch)
	current.ProjectName = strings.TrimSpace(projectName)
	current.Err = ""
	current.UpdatedAt = m.currentTime()
	m.embeddedSidebarDiffs[projectPath] = current
}

func (m Model) renderCodexSplitView(snapshot codexapp.Snapshot, width, height int) string {
	sidebarWidth := codexSidebarTargetWidth(width)
	if sidebarWidth == 0 {
		return m.renderCodexMainView(snapshot, width, height)
	}
	mainWidth := max(24, width-sidebarWidth-1)
	main := fitPaneContent(m.renderCodexMainView(snapshot, mainWidth, height), mainWidth, height)
	sidebar := fitPaneContent(m.renderEmbeddedCodexSidebar(snapshot, sidebarWidth, height), sidebarWidth, height)
	divider := embeddedCodexSidebarDivider(height)
	return lipgloss.JoinHorizontal(lipgloss.Top, main, divider, sidebar)
}

func embeddedCodexSidebarDivider(height int) string {
	if height <= 0 {
		return ""
	}
	style := lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	lines := make([]string, 0, height)
	for i := 0; i < height; i++ {
		lines = append(lines, style.Render("│"))
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderEmbeddedCodexSidebar(snapshot codexapp.Snapshot, width, height int) string {
	if width <= 0 || height <= 0 {
		return ""
	}
	projectPath := m.embeddedSidebarProjectPath(snapshot)
	contentWidth := max(12, width-2)
	lines := []string{}
	lines = appendEmbeddedSidebarSection(lines, m.renderEmbeddedSidebarSessionSection(snapshot, contentWidth))
	lines = appendEmbeddedSidebarSection(lines, m.renderEmbeddedSidebarRecentTurnsSection(snapshot, contentWidth))
	lines = appendEmbeddedSidebarSection(lines, m.renderEmbeddedSidebarQualitySection(snapshot, contentWidth))
	lines = appendEmbeddedSidebarSection(lines, m.renderEmbeddedSidebarVisionSection(snapshot, contentWidth))
	lines = appendEmbeddedSidebarSection(lines, m.renderEmbeddedSidebarBrowserSection(snapshot, contentWidth))
	lines = appendEmbeddedSidebarSection(lines, m.renderEmbeddedSidebarMCPSection(snapshot, contentWidth))
	lines = appendEmbeddedSidebarSection(lines, m.renderEmbeddedSidebarDiffSection(projectPath, contentWidth))
	lines = appendEmbeddedSidebarSection(lines, m.renderEmbeddedSidebarProcessSection(snapshot, projectPath, contentWidth))
	lines = appendEmbeddedSidebarSection(lines, m.renderEmbeddedSidebarSummarySection(snapshot, contentWidth))
	return lipgloss.NewStyle().PaddingLeft(1).Render(fitPaneContent(strings.Join(lines, "\n"), contentWidth, height))
}

func (m Model) embeddedSidebarProjectPath(snapshot codexapp.Snapshot) string {
	return normalizeProjectPath(firstNonEmptyString(m.codexVisibleProject, snapshot.ProjectPath, m.codexHiddenProject))
}

func appendEmbeddedSidebarSection(lines, section []string) []string {
	if len(section) == 0 {
		return lines
	}
	if len(lines) > 0 {
		lines = append(lines, "")
	}
	return append(lines, section...)
}

func embeddedSidebarActionRow(key, label string, width int) string {
	rendered := footerNavAction(key, label).render()
	if rendered == "" {
		return ""
	}
	return fitStyledWidth(rendered, width)
}

func (m Model) renderEmbeddedSidebarSectionHeader(section embeddedCodexSidebarSection, title string, width int) string {
	selected := section != embeddedCodexSidebarRecentTurns && m.codexSidebarSelected == section && m.codexPanelFocus == embeddedCodexFocusSidebar
	marker := " "
	if selected {
		marker = ">"
	}
	text := marker + " " + title
	if selected {
		return commandPaletteSelectStyle.Width(width).Render(fitFooterWidth(text, max(1, width)))
	}
	return uistyle.SidebarSectionHeaderStyle.Render(fitLine(text, width))
}

func (m Model) renderEmbeddedSidebarSessionSection(snapshot codexapp.Snapshot, width int) []string {
	rows := m.embeddedSidebarSessionRows(snapshot, width)
	if len(rows) == 0 {
		return nil
	}
	return append([]string{m.renderEmbeddedSidebarSectionHeader(embeddedCodexSidebarSession, "Session", width)}, rows...)
}

type embeddedSidebarRecentTurn struct {
	TurnID string
	Label  string
}

func embeddedSidebarRecentTurns(snapshot codexapp.Snapshot, limit int) []embeddedSidebarRecentTurn {
	if limit <= 0 {
		return nil
	}
	entries := codexTranscriptEntriesFromSnapshot(snapshot)
	// Retain only the requested first user entries in a ring. Labels can be
	// large pasted prompts; normalize only the handful that will be displayed.
	indices := make([]int, min(limit, len(entries)))
	count := 0
	seen := make(map[string]struct{})
	for i, entry := range entries {
		if entry.Kind != codexapp.TranscriptUser {
			continue
		}
		turnID := strings.TrimSpace(entry.TurnID)
		if turnID == "" {
			continue
		}
		if _, exists := seen[turnID]; exists {
			continue
		}
		seen[turnID] = struct{}{}
		indices[count%len(indices)] = i
		count++
	}
	turns := make([]embeddedSidebarRecentTurn, 0, min(count, limit))
	for offset := 0; offset < min(count, limit); offset++ {
		entry := entries[indices[(count-1-offset)%len(indices)]]
		turnID := strings.TrimSpace(entry.TurnID)
		label := strings.TrimSpace(firstNonEmptyString(entry.DisplayText, entry.Text))
		if view, ok := service.CompactEngineerMessage(label, snapshot.ProjectPath); ok {
			label = view.Header
		}
		label = strings.Join(strings.Fields(label), " ")
		if label == "" {
			label = "Turn " + shortID(turnID)
		}
		turns = append(turns, embeddedSidebarRecentTurn{TurnID: turnID, Label: label})
	}
	return turns
}

func (m Model) renderEmbeddedSidebarRecentTurnsSection(snapshot codexapp.Snapshot, width int) []string {
	turns := embeddedSidebarRecentTurns(snapshot, 5)
	if len(turns) == 0 {
		return nil
	}
	rows := []string{m.renderEmbeddedSidebarSectionHeader(embeddedCodexSidebarRecentTurns, "Recent Turns", width)}
	selectedIndex := clampInt(m.codexSidebarTurnSelected, 0, len(turns)-1)
	for i, turn := range turns {
		selected := m.codexPanelFocus == embeddedCodexFocusSidebar && m.codexSidebarSelected == embeddedCodexSidebarRecentTurns && i == selectedIndex
		marker := "  "
		if selected {
			marker = "> "
		}
		row := fitLine(marker+turn.Label, width)
		if selected {
			row = commandPaletteSelectStyle.Width(width).Render(row)
		} else {
			row = embeddedSidebarMutedStyle.Render(row)
		}
		rows = append(rows, row)
	}
	return rows
}

func (m Model) embeddedSidebarSessionRows(snapshot codexapp.Snapshot, width int) []string {
	return embeddedSidebarSessionRows(snapshot, width, false, m.currentTime())
}

func embeddedSidebarSessionDetailRows(snapshot codexapp.Snapshot, width int) []string {
	return embeddedSidebarSessionRows(snapshot, width, true, time.Now())
}

func embeddedSidebarSessionRows(snapshot codexapp.Snapshot, width int, detail bool, now time.Time) []string {
	rows := []string{}
	modelLineLimit := 2
	if detail {
		modelLineLimit = 0
	}
	rows = append(rows, embeddedSidebarModelRowsWithLimitAt(snapshot, width, modelLineLimit, now)...)
	if row := embeddedSidebarContextRow(snapshot, width); row != "" {
		rows = append(rows, row)
	}
	if snapshot.TokenUsage != nil && snapshot.TokenUsage.CompactionTokenBudget > 0 {
		value := "~" + uistyle.FormatTokenCount(snapshot.TokenUsage.CompactionTokenBudget)
		rows = append(rows, embeddedSidebarFieldRow("Compact at", value, detailValueStyle, width))
	}
	if tokens := codexSnapshotTokenUsageLabel(snapshot); tokens != "" {
		rows = append(rows, embeddedSidebarFieldRow("Tokens", tokens, detailValueStyle, width))
	}
	if detail {
		rows = append(rows, embeddedSidebarUsageWindowDetailRows(snapshot, width, now)...)
	} else {
		rows = append(rows, embeddedSidebarUsageWindowRows(snapshot, width, now)...)
	}
	if commands := embeddedSidebarModelCommands(snapshot); commands != "" {
		rows = append(rows, embeddedSidebarFieldRow("Commands", commands, embeddedSidebarMutedStyle, width))
	}
	if goal := snapshot.Goal; goal != nil {
		label := codexSnapshotGoalLabel(snapshot)
		if label == "" {
			label = "active"
		}
		rows = append(rows, embeddedSidebarFieldRow("Goal", label, embeddedSidebarGoalStyle(goal.Status), width))
		if objective := strings.TrimSpace(goal.Objective); objective != "" {
			if detail {
				rows = append(rows, embeddedSidebarWrappedRows(objective, embeddedSidebarMutedStyle, width)...)
			} else {
				rows = append(rows, embeddedSidebarPreviewRows(objective, embeddedSidebarMutedStyle, width)...)
			}
		}
	}
	return rows
}

// Keep each window on its own row so its remaining quota and reset stay together.
// The ordinary 5h/week rows fit even the sidebar's minimum content width (32).
func embeddedSidebarUsageWindowRows(snapshot codexapp.Snapshot, width int, now time.Time) []string {
	windows := embeddedSidebarRolloverWindows(embeddedSidebarUsageWindows(snapshot), now)
	fableActive, hasFableWeek := embeddedSidebarFableUsage(snapshot, windows)
	if (len(windows) == 0 && !fableActive) || width <= 0 {
		return nil
	}
	labelWidth := 4
	for _, window := range windows {
		label := embeddedSidebarUsageWindowLabel(window, fableActive || hasFableWeek)
		labelWidth = max(labelWidth, ansi.StringWidth(label))
	}
	rows := []string{embeddedSidebarMutedStyle.Render(fitLine("Limits", width))}
	for _, window := range windows {
		label := embeddedSidebarUsageWindowLabel(window, fableActive || hasFableWeek)
		prefix := "  " + label + strings.Repeat(" ", labelWidth-ansi.StringWidth(label)+1)
		row := embeddedSidebarMutedStyle.Render(prefix) +
			embeddedSidebarUsageWindowStyle(window.LeftPercent).Render(fmt.Sprintf("%3d%% left", window.LeftPercent))
		if !window.ResetsAt.IsZero() {
			row += embeddedSidebarMutedStyle.Render(" reset " + formatEmbeddedSidebarResetTimeCompact(window.ResetsAt, now))
		}
		rows = append(rows, strings.Split(ansi.Wrap(row, width, ""), "\n")...)
		if credit := embeddedSidebarUsageWindowCreditCompact(window); credit != "" {
			rows = append(rows, strings.Split(ansi.Wrap(embeddedSidebarMutedStyle.Render("  "+credit), width, ""), "\n")...)
		}
	}
	if fableActive && !hasFableWeek {
		rows = append(rows, embeddedSidebarMutedStyle.Render(fitLine("  Fable week unavailable", width)))
	}
	return rows
}

func embeddedSidebarUsageWindowStyle(left int) lipgloss.Style {
	switch {
	case left <= 10:
		return detailDangerStyle
	case left <= 25:
		return detailWarningStyle
	default:
		return detailValueStyle
	}
}

func embeddedSidebarUsageWindowDetailRows(snapshot codexapp.Snapshot, width int, now time.Time) []string {
	windows := embeddedSidebarRolloverWindows(embeddedSidebarUsageWindows(snapshot), now)
	fableActive, hasFableWeek := embeddedSidebarFableUsage(snapshot, windows)
	rows := make([]string, 0, len(windows))
	for _, window := range windows {
		label := firstNonEmptyTrimmed(strings.TrimSpace(window.Window), "window")
		if family := strings.TrimSpace(strings.TrimPrefix(window.Limit, "Claude ")); family != "" && family != window.Limit {
			label = family + " " + label
		} else if (fableActive || hasFableWeek) && embeddedSidebarClaudeSharedWeek(window) {
			label = "All models weekly"
		}
		valueParts := []string{fmt.Sprintf("%d%% left", window.LeftPercent)}
		if !window.ResetsAt.IsZero() {
			valueParts = append(valueParts, "reset "+formatEmbeddedSidebarResetTime(window.ResetsAt, now))
		}
		if credit := embeddedSidebarUsageWindowCredit(window); credit != "" {
			valueParts = append(valueParts, credit)
		}
		style := embeddedSidebarUsageWindowStyle(window.LeftPercent)
		rows = append(rows, embeddedSidebarWrappedFieldRows(label+" limit", strings.Join(valueParts, " | "), style, width, 0)...)
	}
	if fableActive && !hasFableWeek {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Fable weekly limit", "unavailable", detailMutedStyle, width, 0)...)
	}
	return rows
}

func embeddedSidebarFableUsage(snapshot codexapp.Snapshot, windows []codexapp.UsageWindowSnapshot) (active, hasWeek bool) {
	if snapshot.Provider.Normalized() != codexapp.ProviderClaudeCode {
		return false, false
	}
	model := strings.ToLower(firstNonEmptyTrimmed(snapshot.ReportedModel, snapshot.Model))
	active = model == "fable" || strings.HasPrefix(model, "claude-fable-")
	for _, window := range windows {
		if strings.EqualFold(window.Limit, "Claude Fable") && compactEmbeddedUsageWindowLabel(window.Window) == "week" {
			return active, true
		}
	}
	return active, false
}

func embeddedSidebarClaudeSharedWeek(window codexapp.UsageWindowSnapshot) bool {
	return (window.Limit == "" || strings.EqualFold(window.Limit, "Claude")) &&
		compactEmbeddedUsageWindowLabel(window.Window) == "week"
}

// A usage window whose reset time has passed is stale: the quota has refilled.
// Show it as fully available; weekly windows roll forward to the next reset,
// other windows drop the reset since the next one is unknown.
func embeddedSidebarRolloverWindows(windows []codexapp.UsageWindowSnapshot, now time.Time) []codexapp.UsageWindowSnapshot {
	if now.IsZero() {
		now = time.Now()
	}
	var out []codexapp.UsageWindowSnapshot
	for i, window := range windows {
		if window.ResetsAt.IsZero() || window.ResetsAt.After(now) {
			continue
		}
		if out == nil {
			out = append([]codexapp.UsageWindowSnapshot(nil), windows...)
		}
		window.LeftPercent = 100
		if compactEmbeddedUsageWindowLabel(window.Window) == "week" {
			const week = 7 * 24 * time.Hour
			missed := now.Sub(window.ResetsAt)/week + 1
			window.ResetsAt = window.ResetsAt.Add(missed * week)
		} else {
			window.ResetsAt = time.Time{}
		}
		out[i] = window
	}
	if out == nil {
		return windows
	}
	return out
}

func embeddedSidebarUsageWindows(snapshot codexapp.Snapshot) []codexapp.UsageWindowSnapshot {
	provider := snapshot.Provider.Normalized()
	if provider != "" && provider != codexapp.ProviderCodex && provider != codexapp.ProviderClaudeCode {
		return nil
	}
	if len(snapshot.UsageWindows) == 0 {
		return nil
	}
	preferredLimit := "Codex"
	if provider == codexapp.ProviderClaudeCode {
		preferredLimit = "Claude"
	}
	windows := make([]codexapp.UsageWindowSnapshot, 0, len(snapshot.UsageWindows))
	for _, window := range snapshot.UsageWindows {
		limit := strings.TrimSpace(window.Limit)
		if limit != "" && !strings.EqualFold(limit, preferredLimit) &&
			!(provider == codexapp.ProviderClaudeCode && strings.HasPrefix(strings.ToLower(limit), "claude ")) {
			continue
		}
		windows = append(windows, window)
	}
	if len(windows) == 0 {
		windows = append(windows, snapshot.UsageWindows...)
	}
	return windows
}

func embeddedSidebarUsageWindowLabel(window codexapp.UsageWindowSnapshot, distinguishFable bool) string {
	label := firstNonEmptyTrimmed(compactEmbeddedUsageWindowLabel(window.Window), "window")
	if distinguishFable && embeddedSidebarClaudeSharedWeek(window) {
		return "Shared week"
	}
	if family := strings.TrimSpace(strings.TrimPrefix(window.Limit, "Claude ")); family != "" && family != window.Limit {
		return family + " " + label
	}
	return label
}

func compactEmbeddedUsageWindowLabel(label string) string {
	switch strings.ToLower(strings.TrimSpace(label)) {
	case "weekly", "7d", "7 day", "7-day":
		return "week"
	default:
		return strings.TrimSpace(label)
	}
}

func embeddedSidebarUsageWindowCredit(window codexapp.UsageWindowSnapshot) string {
	switch {
	case window.CreditsUnlimited:
		return "credits unlimited"
	case window.HasCredits && strings.TrimSpace(window.CreditBalance) != "":
		return "credits " + strings.TrimSpace(window.CreditBalance)
	default:
		return ""
	}
}

func embeddedSidebarUsageWindowCreditCompact(window codexapp.UsageWindowSnapshot) string {
	switch {
	case window.CreditsUnlimited:
		return "credits unlimited"
	case window.HasCredits && strings.TrimSpace(window.CreditBalance) != "":
		return "credit " + strings.TrimSpace(window.CreditBalance)
	default:
		return ""
	}
}

func formatEmbeddedSidebarResetTimeCompact(resetAt, now time.Time) string {
	if resetAt.IsZero() {
		return ""
	}
	if now.IsZero() {
		now = time.Now()
	}
	if resetAt.After(now) {
		until := resetAt.Sub(now).Round(time.Minute)
		if until < time.Minute {
			return "soon"
		}
		if until < 24*time.Hour {
			return formatEmbeddedSidebarResetDuration(until)
		}
	}
	return resetAt.Local().Format("Mon Jan2")
}

func formatEmbeddedSidebarResetTime(resetAt, now time.Time) string {
	if resetAt.IsZero() {
		return ""
	}
	resetAt = resetAt.Local()
	if now.IsZero() {
		now = time.Now()
	}
	if resetAt.After(now) {
		until := resetAt.Sub(now).Round(time.Minute)
		if until < time.Minute {
			return "soon"
		}
		if until < 24*time.Hour {
			return "in " + formatEmbeddedSidebarResetDuration(until)
		}
		days := int(until.Hours() / 24)
		if days <= 1 {
			return "tomorrow " + resetAt.Format("15:04")
		}
		return resetAt.Format("Mon Jan 2 15:04")
	}
	return resetAt.Format("Mon Jan 2 15:04")
}

func formatEmbeddedSidebarResetDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalMinutes := int64(d / time.Minute)
	hours := totalMinutes / 60
	minutes := totalMinutes % 60
	if hours <= 0 {
		return fmt.Sprintf("%dm", minutes)
	}
	if minutes == 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dh%02dm", hours, minutes)
}

func embeddedSidebarModelCommands(snapshot codexapp.Snapshot) string {
	if strings.TrimSpace(snapshot.Model) == "" &&
		strings.TrimSpace(snapshot.PendingModel) == "" {
		return ""
	}
	switch snapshot.Provider {
	case codexapp.ProviderClaudeCode:
		return "/model /style /permissions"
	case codexapp.ProviderLCAgent, codexapp.ProviderCodex, codexapp.ProviderOpenCode:
		return "/model"
	default:
		return ""
	}
}

func embeddedSidebarModelRows(snapshot codexapp.Snapshot, width int) []string {
	return embeddedSidebarModelRowsWithLimit(snapshot, width, 2)
}

func embeddedSidebarModelRowsWithLimit(snapshot codexapp.Snapshot, width, maxLines int) []string {
	return embeddedSidebarModelRowsWithLimitAt(snapshot, width, maxLines, time.Now())
}

func embeddedSidebarModelRowsWithLimitAt(snapshot codexapp.Snapshot, width, maxLines int, now time.Time) []string {
	rows := []string{}
	if text, warning := codexFastModeLabelAt(snapshot, now); text != "" {
		style := detailMutedStyle
		if warning {
			style = codexFastModeStyle
		}
		rows = append(rows, embeddedSidebarWrappedFieldRows("Speed", text, style, width, 0)...)
	}
	model := strings.TrimSpace(snapshot.Model)
	modelProvider := strings.TrimSpace(snapshot.ModelProvider)
	reasoning := strings.TrimSpace(snapshot.ReasoningEffort)
	showPendingAsCurrent := codexSnapshotShowsPendingModelAsCurrent(snapshot)
	pendingMatchesCurrent := embeddedSidebarPendingModelMatchesCurrent(snapshot)
	if showPendingAsCurrent {
		model = firstNonEmptyCodexLabel(strings.TrimSpace(snapshot.PendingModel), model)
		modelProvider = firstNonEmptyCodexLabel(strings.TrimSpace(snapshot.PendingModelProvider), modelProvider)
		reasoning = firstNonEmptyCodexLabel(strings.TrimSpace(snapshot.PendingReasoning), reasoning)
	}
	if model != "" {
		value := codexapp.ModelDisplayName(snapshot.Provider, model)
		if snapshot.Provider == codexapp.ProviderLCAgent && modelProvider != "" {
			value += " · " + codexapp.LCAgentProviderDisplayName(modelProvider)
		}
		if reasoning != "" {
			value += " / " + reasoning
		}
		rows = append(rows, embeddedSidebarWrappedFieldRows("Model", value, detailValueStyle, width, maxLines)...)
	} else if reasoning != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Reasoning", reasoning, detailValueStyle, width, maxLines)...)
	}
	if style, _ := claudeOutputStyleSidebarLabel(snapshot); style != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Style", style, claudeOutputStyleSidebarValueStyle(snapshot), width, maxLines)...)
	}
	hasPendingChoice := strings.TrimSpace(snapshot.PendingModel) != "" || strings.TrimSpace(snapshot.PendingReasoning) != ""
	if hasPendingChoice && !showPendingAsCurrent && !pendingMatchesCurrent {
		nextModel := firstNonEmptyCodexLabel(strings.TrimSpace(snapshot.PendingModel), model)
		if codexapp.ModelNamesEquivalent(snapshot.Provider, model, nextModel) {
			nextModel = model
		}
		nextReasoning := firstNonEmptyCodexLabel(strings.TrimSpace(snapshot.PendingReasoning), strings.TrimSpace(snapshot.ReasoningEffort))
		next := codexapp.ModelDisplayName(snapshot.Provider, nextModel)
		if snapshot.Provider == codexapp.ProviderLCAgent {
			if nextProvider := strings.TrimSpace(snapshot.PendingModelProvider); nextProvider != "" {
				next += " · " + codexapp.LCAgentProviderDisplayName(nextProvider)
			}
		}
		if nextReasoning != "" {
			if next != "" {
				next += " / "
			}
			next += nextReasoning
		}
		rows = append(rows, embeddedSidebarWrappedFieldRows("Next", next, detailWarningStyle, width, maxLines)...)
	}
	return rows
}

func embeddedSidebarPendingModelMatchesCurrent(snapshot codexapp.Snapshot) bool {
	currentModel := strings.TrimSpace(snapshot.Model)
	pendingModel := firstNonEmptyCodexLabel(strings.TrimSpace(snapshot.PendingModel), currentModel)
	if !codexapp.ModelNamesEquivalent(snapshot.Provider, currentModel, pendingModel) {
		return false
	}

	currentProvider := strings.TrimSpace(snapshot.ModelProvider)
	pendingProvider := firstNonEmptyCodexLabel(strings.TrimSpace(snapshot.PendingModelProvider), currentProvider)
	if !strings.EqualFold(currentProvider, pendingProvider) {
		return false
	}

	currentReasoning := strings.TrimSpace(snapshot.ReasoningEffort)
	pendingReasoning := firstNonEmptyCodexLabel(strings.TrimSpace(snapshot.PendingReasoning), currentReasoning)
	return strings.EqualFold(currentReasoning, pendingReasoning)
}

func (m Model) renderEmbeddedSidebarQualitySection(snapshot codexapp.Snapshot, width int) []string {
	rows := embeddedSidebarQualitySummaryRows(snapshot, width)
	if len(rows) == 0 {
		return nil
	}
	return append([]string{m.renderEmbeddedSidebarSectionHeader(embeddedCodexSidebarQuality, "Quality", width)}, rows...)
}

func embeddedSidebarQualityRelevant(snapshot codexapp.Snapshot) bool {
	if snapshot.Provider != codexapp.ProviderLCAgent {
		return false
	}
	return snapshot.QualityPlanUpdates != 0 ||
		snapshot.QualityPlanPhases != 0 ||
		strings.TrimSpace(snapshot.QualityPlanLastSummary) != ""
}

func embeddedSidebarQualitySummaryRows(snapshot codexapp.Snapshot, width int) []string {
	if !embeddedSidebarQualityRelevant(snapshot) {
		return nil
	}
	status, style := embeddedSidebarQualityStatus(snapshot)
	parts := []string{status}
	if plan := embeddedSidebarQualityPlanSummary(snapshot); plan != "" {
		parts = append(parts, plan)
	}
	if evidence := embeddedSidebarQualityEvidenceSummary(snapshot); evidence != "" {
		parts = append(parts, "needs "+evidence)
	}
	rows := []string{}
	rows = append(rows, embeddedSidebarWrappedFieldRows("State", strings.Join(parts, " | "), style, width, 3)...)
	if summary := embeddedSidebarQualityLatestSummary(snapshot); summary != "" {
		rows = append(rows, embeddedSidebarPreviewRows(summary, embeddedSidebarMutedStyle, width)...)
	}
	return rows
}

func embeddedSidebarQualityDetailRows(snapshot codexapp.Snapshot, width int) []string {
	if !embeddedSidebarQualityRelevant(snapshot) {
		return nil
	}
	rows := []string{}
	status, style := embeddedSidebarQualityStatus(snapshot)
	rows = append(rows, embeddedSidebarFieldRow("Status", status, style, width))
	if snapshot.QualityPlanUpdates > 0 || snapshot.QualityPlanPhases > 0 {
		phaseValue := fmt.Sprintf("%d", max(0, snapshot.QualityPlanPhases))
		if snapshot.QualityPlanVerified > 0 || snapshot.QualityPlanSkipped > 0 {
			phaseValue += fmt.Sprintf(" (%d verified", max(0, snapshot.QualityPlanVerified))
			if snapshot.QualityPlanSkipped > 0 {
				phaseValue += fmt.Sprintf(", %d skipped", snapshot.QualityPlanSkipped)
			}
			phaseValue += ")"
		}
		phaseStyle := detailValueStyle
		if snapshot.QualityPlanNeedsRepair > 0 {
			phaseStyle = detailWarningStyle
		}
		rows = append(rows, embeddedSidebarWrappedFieldRows("Plan", phaseValue, phaseStyle, width, 2)...)
		var requirements []string
		if snapshot.QualityPlanRequiresRuntime {
			requirements = append(requirements, "runtime")
		}
		if snapshot.QualityPlanRequiresVisual {
			requirements = append(requirements, "visual")
		}
		if snapshot.QualityPlanRequiresTemporal {
			requirements = append(requirements, "temporal")
		}
		if len(requirements) > 0 {
			rows = append(rows, embeddedSidebarFieldRow("Evidence", strings.Join(requirements, "+"), detailWarningStyle, width))
		}
		rows = append(rows, embeddedSidebarQualityPhaseRows(snapshot.QualityPlanPhaseItems, width)...)
	}
	if summary := strings.TrimSpace(snapshot.QualityPlanLastSummary); summary != "" {
		rows = append(rows, embeddedSidebarWrappedRows(summary, embeddedSidebarMutedStyle, width)...)
	}
	return rows
}

func embeddedSidebarQualityStatus(snapshot codexapp.Snapshot) (string, lipgloss.Style) {
	switch {
	case snapshot.QualityPlanNeedsRepair > 0:
		return "needs repair", detailWarningStyle
	case snapshot.QualityPlanUpdates > 0 || snapshot.QualityPlanPhases > 0:
		return "planned", detailValueStyle
	default:
		return "idle", embeddedSidebarMutedStyle
	}
}

func embeddedSidebarQualityPlanSummary(snapshot codexapp.Snapshot) string {
	if snapshot.QualityPlanUpdates == 0 && snapshot.QualityPlanPhases == 0 {
		return ""
	}
	label := fmt.Sprintf("plan %d", max(0, snapshot.QualityPlanPhases))
	counts := []string{}
	if snapshot.QualityPlanVerified > 0 {
		counts = append(counts, fmt.Sprintf("%d ok", snapshot.QualityPlanVerified))
	}
	if snapshot.QualityPlanSkipped > 0 {
		counts = append(counts, fmt.Sprintf("%d skip", snapshot.QualityPlanSkipped))
	}
	if snapshot.QualityPlanNeedsRepair > 0 {
		counts = append(counts, fmt.Sprintf("%d fix", snapshot.QualityPlanNeedsRepair))
	}
	if len(counts) > 0 {
		label += " (" + strings.Join(counts, ", ") + ")"
	}
	return label
}

func embeddedSidebarQualityEvidenceSummary(snapshot codexapp.Snapshot) string {
	requirements := []string{}
	if snapshot.QualityPlanRequiresRuntime {
		requirements = append(requirements, "runtime")
	}
	if snapshot.QualityPlanRequiresVisual {
		requirements = append(requirements, "visual")
	}
	return strings.Join(requirements, "+")
}

func embeddedSidebarQualityLatestSummary(snapshot codexapp.Snapshot) string {
	if summary := strings.TrimSpace(snapshot.QualityPlanLastSummary); summary != "" {
		return summary
	}
	return ""
}

func embeddedSidebarQualityPhaseRows(phases []codexapp.QualityPlanPhaseSnapshot, width int) []string {
	if len(phases) == 0 {
		return nil
	}
	rows := []string{embeddedSidebarMutedStyle.Render(fitLine("Plan phases", width))}
	for _, phase := range phases {
		status := embeddedSidebarQualityPhaseStatus(phase.Status)
		text := status + " " + strings.TrimSpace(phase.Name)
		if strings.TrimSpace(phase.Name) == "" {
			text = status + " phase"
		}
		if note := strings.TrimSpace(phase.Notes); note != "" && (strings.EqualFold(phase.Status, "needs_repair") || strings.EqualFold(phase.Status, "skipped")) {
			text += ": " + note
		} else if phase.EvidenceCount > 0 {
			evidenceLabel := "evidence"
			text += fmt.Sprintf(" [%d %s]", phase.EvidenceCount, evidenceLabel)
		}
		rows = append(rows, embeddedSidebarWrappedRows(text, embeddedSidebarQualityPhaseStyle(phase.Status), width)...)
	}
	return rows
}

func embeddedSidebarQualityPhaseStatus(status string) string {
	switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(status), "-", "_")) {
	case "verified":
		return "ok"
	case "implemented":
		return "impl"
	case "in_progress":
		return "doing"
	case "needs_repair":
		return "fix"
	case "skipped":
		return "skip"
	case "planned", "":
		return "todo"
	default:
		return strings.ToLower(strings.TrimSpace(status))
	}
}

func embeddedSidebarQualityPhaseStyle(status string) lipgloss.Style {
	switch strings.ToLower(strings.ReplaceAll(strings.TrimSpace(status), "-", "_")) {
	case "verified", "implemented":
		return detailValueStyle
	case "needs_repair":
		return detailWarningStyle
	default:
		return embeddedSidebarMutedStyle
	}
}

func embeddedSidebarVisionModelLabel(snapshot codexapp.Snapshot) string {
	model := strings.TrimSpace(snapshot.VisionModel)
	if model == "" {
		return ""
	}
	provider := strings.TrimSpace(snapshot.VisionModelProvider)
	if strings.EqualFold(provider, strings.TrimSpace(snapshot.ModelProvider)) &&
		strings.EqualFold(model, strings.TrimSpace(snapshot.Model)) {
		return model + " (native)"
	}
	if provider == "" || strings.EqualFold(provider, strings.TrimSpace(snapshot.ModelProvider)) {
		return model
	}
	return provider + "/" + model
}

func (m Model) renderEmbeddedSidebarVisionSection(snapshot codexapp.Snapshot, width int) []string {
	rows := embeddedSidebarVisionSummaryRows(snapshot, width)
	if len(rows) == 0 {
		return nil
	}
	return append([]string{m.renderEmbeddedSidebarSectionHeader(embeddedCodexSidebarVision, "Vision", width)}, rows...)
}

func embeddedSidebarVisionRelevant(snapshot codexapp.Snapshot) bool {
	if snapshot.Provider != codexapp.ProviderLCAgent {
		return false
	}
	model := embeddedSidebarVisionModelLabel(snapshot)
	return model != "" ||
		snapshot.ImageAnalysisActive ||
		snapshot.ImageAnalyses != 0 ||
		snapshot.ImageAnalysisFailures != 0 ||
		strings.TrimSpace(snapshot.ImageAnalysisLastSummary) != ""
}

func embeddedSidebarVisionSummaryRows(snapshot codexapp.Snapshot, width int) []string {
	if !embeddedSidebarVisionRelevant(snapshot) {
		return nil
	}
	rows := []string{}
	if model := embeddedSidebarVisionModelLabel(snapshot); model != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Model", model, detailValueStyle, width, 2)...)
	}
	status, style := embeddedSidebarVisionStatusSummary(snapshot)
	rows = append(rows, embeddedSidebarWrappedFieldRows("State", status, style, width, 2)...)
	if summary := strings.TrimSpace(snapshot.ImageAnalysisLastSummary); summary != "" {
		rows = append(rows, embeddedSidebarPreviewRows(summary, embeddedSidebarMutedStyle, width)...)
	}
	return rows
}

func embeddedSidebarVisionDetailRows(snapshot codexapp.Snapshot, width int) []string {
	if !embeddedSidebarVisionRelevant(snapshot) {
		return nil
	}
	rows := []string{}
	if model := embeddedSidebarVisionModelLabel(snapshot); model != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Model", model, detailValueStyle, width, 2)...)
	}
	status, style := embeddedSidebarVisionStatusSummary(snapshot)
	rows = append(rows, embeddedSidebarWrappedFieldRows("Status", status, style, width, 0)...)
	if summary := strings.TrimSpace(snapshot.ImageAnalysisLastSummary); summary != "" {
		rows = append(rows, embeddedSidebarWrappedRows(summary, embeddedSidebarMutedStyle, width)...)
	}
	return rows
}

func embeddedSidebarVisionStatusSummary(snapshot codexapp.Snapshot) (string, lipgloss.Style) {
	status := "idle"
	style := detailValueStyle
	if snapshot.ImageAnalysisActive {
		status = "analyzing"
	} else if snapshot.ImageAnalysisFailures > 0 {
		style = detailWarningStyle
	}
	parts := []string{status}
	if snapshot.ImageAnalyses > 0 {
		parts = append(parts, embeddedSidebarCountLabel(snapshot.ImageAnalyses, "analysis"))
	}
	if snapshot.ImageAnalysisFailures > 0 {
		parts = append(parts, embeddedSidebarCountLabel(snapshot.ImageAnalysisFailures, "failure"))
	}
	return strings.Join(parts, " | "), style
}

func embeddedSidebarContextRow(snapshot codexapp.Snapshot, width int) string {
	if snapshot.TokenUsage == nil {
		return ""
	}
	used := snapshot.TokenUsage.EstimatedContextTokens()
	if used < 0 {
		used = 0
	}
	if used == 0 {
		return ""
	}
	estimatePrefix := ""
	if snapshot.TokenUsage.ContextTokensEstimated {
		estimatePrefix = "~"
	}
	if snapshot.TokenUsage.ModelContextWindow <= 0 {
		value := fmt.Sprintf("%s%s used", estimatePrefix, uistyle.FormatTokenCount(used))
		return embeddedSidebarFieldRow("Context", value, detailValueStyle, width)
	}
	usedPercent := int(float64(used)*100/float64(snapshot.TokenUsage.ModelContextWindow) + 0.5)
	if usedPercent < 0 {
		usedPercent = 0
	}
	if usedPercent > 100 {
		usedPercent = 100
	}
	style := detailValueStyle
	if usedPercent >= 90 {
		style = detailDangerStyle
	} else if usedPercent >= 70 {
		style = detailWarningStyle
	}
	value := fmt.Sprintf("%s%d%% of %s", estimatePrefix, usedPercent, uistyle.FormatTokenCount(snapshot.TokenUsage.ModelContextWindow))
	return embeddedSidebarFieldRow("Context", value, style, width)
}

func embeddedSidebarGoalStyle(status codexapp.ThreadGoalStatus) lipgloss.Style {
	switch status {
	case codexapp.ThreadGoalStatusBlocked, codexapp.ThreadGoalStatusBudgetLimited:
		return detailDangerStyle
	case codexapp.ThreadGoalStatusPaused:
		return detailWarningStyle
	case codexapp.ThreadGoalStatusComplete:
		return embeddedSidebarMutedStyle
	default:
		return detailValueStyle
	}
}

func (m Model) renderEmbeddedSidebarBrowserSection(snapshot codexapp.Snapshot, width int) []string {
	rows := m.embeddedSidebarBrowserRows(snapshot, width)
	if len(rows) == 0 {
		return nil
	}
	return append([]string{m.renderEmbeddedSidebarSectionHeader(embeddedCodexSidebarBrowser, "Browser", width)}, rows...)
}

func (m Model) embeddedSidebarBrowserRows(snapshot codexapp.Snapshot, width int) []string {
	return m.embeddedSidebarBrowserRowsWithMode(snapshot, width, false)
}

func (m Model) embeddedSidebarBrowserDetailRows(snapshot codexapp.Snapshot, width int) []string {
	return m.embeddedSidebarBrowserRowsWithMode(snapshot, width, true)
}

func (m Model) embeddedSidebarBrowserRowsWithMode(snapshot codexapp.Snapshot, width int, detail bool) []string {
	if snapshot.Closed {
		return nil
	}
	if !embeddedSidebarBrowserRelevant(snapshot) {
		return nil
	}
	rows := []string{}
	if m.codexBrowserPolicyMismatch(snapshot) {
		rows = append(rows, detailWarningStyle.Render(fitLine("Browser settings changed", width)))
		rows = append(rows, embeddedSidebarMutedStyle.Render(fitLine("Use /reconnect", width)))
	}
	if request := snapshot.PendingElicitation; request != nil && request.Mode == codexapp.ElicitationModeURL {
		rows = append(rows, detailWarningStyle.Render(fitLine("Input requested", width)))
		if requestURL := strings.TrimSpace(request.URL); requestURL != "" {
			if detail {
				rows = append(rows, embeddedSidebarURLDetailRows("URL", requestURL, width)...)
			} else {
				rows = append(rows, embeddedSidebarURLRow("URL", requestURL, width))
			}
		}
	}
	activity := snapshot.BrowserActivity.Normalize()
	source := firstNonEmptyString(activity.SourceLabel(), "Playwright")
	switch activity.State {
	case browserctl.SessionActivityStateWaitingForUser:
		rows = append(rows, embeddedSidebarFieldRow("State", "waiting", detailWarningStyle, width))
		if detail {
			rows = append(rows, embeddedSidebarWrappedFieldRows("Source", source, embeddedSidebarMutedStyle, width, 0)...)
			if message := strings.TrimSpace(activity.AttentionMessage); message != "" {
				rows = append(rows, embeddedSidebarWrappedFieldRows("Needed", message, detailValueStyle, width, 0)...)
			}
		} else {
			rows = append(rows, embeddedSidebarFieldRow("Source", source, embeddedSidebarMutedStyle, width))
		}
	case browserctl.SessionActivityStateActive:
		rows = append(rows, embeddedSidebarFieldRow("State", "active", detailValueStyle, width))
		if detail {
			rows = append(rows, embeddedSidebarWrappedFieldRows("Source", source, embeddedSidebarMutedStyle, width, 0)...)
		} else {
			rows = append(rows, embeddedSidebarFieldRow("Source", source, embeddedSidebarMutedStyle, width))
		}
	}
	if pageURL := managedBrowserCurrentPageURL(snapshot); pageURL != "" &&
		strings.TrimSpace(snapshot.ManagedBrowserSessionKey) != "" &&
		!snapshot.CurrentBrowserPageStale {
		if detail {
			rows = append(rows, embeddedSidebarURLDetailRows("Page", pageURL, width)...)
		} else {
			rows = append(rows, embeddedSidebarURLRow("Page", pageURL, width))
		}
		if m.managedBrowserCurrentPageHint(snapshot) != "" {
			rows = append(rows, embeddedSidebarActionRow("ctrl+o", "reveals browser", width))
		}
	}
	return dedupeSidebarRows(rows)
}

func embeddedSidebarBrowserRelevant(snapshot codexapp.Snapshot) bool {
	if snapshot.IsClaudeSubagent() {
		return false
	}
	if request := snapshot.PendingElicitation; request != nil && request.Mode == codexapp.ElicitationModeURL {
		return true
	}
	activity := snapshot.BrowserActivity
	if activity.State != "" ||
		strings.TrimSpace(activity.ServerName) != "" ||
		strings.TrimSpace(activity.ToolName) != "" {
		return true
	}
	return strings.TrimSpace(snapshot.ManagedBrowserSessionKey) != "" ||
		strings.TrimSpace(snapshot.CurrentBrowserPageURL) != ""
}

func (m Model) renderEmbeddedSidebarMCPSection(snapshot codexapp.Snapshot, width int) []string {
	rows := embeddedSidebarMCPRows(snapshot, width, 3)
	if len(rows) == 0 {
		return nil
	}
	return append([]string{m.renderEmbeddedSidebarSectionHeader(embeddedCodexSidebarMCP, "Used MCPs", width)}, rows...)
}

func embeddedSidebarMCPRows(snapshot codexapp.Snapshot, width, limit int) []string {
	usage := filteredMCPUsage(snapshot.MCPUsage)
	if len(usage) == 0 || width <= 0 {
		return nil
	}
	if limit <= 0 || limit > len(usage) {
		limit = len(usage)
	}
	rows := make([]string, 0, limit+1)
	for _, item := range usage[:limit] {
		row := embeddedSidebarFieldRow(item.ServerName, embeddedSidebarMCPUsageSummary(item, true), detailValueStyle, width)
		if row != "" {
			rows = append(rows, row)
		}
	}
	if remaining := len(usage) - limit; remaining > 0 {
		rows = append(rows, embeddedSidebarMutedStyle.Render(fitLine(fmt.Sprintf("+%d more", remaining), width)))
	}
	return rows
}

func embeddedSidebarMCPDetailRows(snapshot codexapp.Snapshot, width int) []string {
	usage := filteredMCPUsage(snapshot.MCPUsage)
	if len(usage) == 0 || width <= 0 {
		return nil
	}
	rows := []string{}
	for _, item := range usage {
		rows = append(rows, embeddedSidebarWrappedFieldRows(item.ServerName, embeddedSidebarMCPUsageSummary(item, true), detailValueStyle, width, 0)...)
		for _, tool := range item.Tools {
			if strings.TrimSpace(tool.Name) == "" || tool.Calls <= 0 {
				continue
			}
			rows = append(rows, embeddedSidebarMCPToolRow(tool, width))
		}
	}
	return rows
}

func filteredMCPUsage(usage []codexapp.MCPUsageSnapshot) []codexapp.MCPUsageSnapshot {
	if len(usage) == 0 {
		return nil
	}
	filtered := make([]codexapp.MCPUsageSnapshot, 0, len(usage))
	for _, item := range usage {
		item.ServerName = strings.TrimSpace(item.ServerName)
		item.LastTool = strings.TrimSpace(item.LastTool)
		if item.ServerName == "" || item.ToolCalls <= 0 {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered
}

func embeddedSidebarMCPUsageSummary(usage codexapp.MCPUsageSnapshot, includeLast bool) string {
	parts := []string{embeddedSidebarCountLabel(usage.ToolCalls, "call")}
	if includeLast {
		if lastTool := strings.TrimSpace(usage.LastTool); lastTool != "" {
			parts = append(parts, "last "+lastTool)
		}
	}
	return strings.Join(parts, " | ")
}

func embeddedSidebarMCPToolRow(tool codexapp.MCPToolUsageSnapshot, width int) string {
	name := strings.TrimSpace(tool.Name)
	if name == "" || tool.Calls <= 0 || width <= 0 {
		return ""
	}
	text := "- " + name + " " + embeddedSidebarCountLabel(tool.Calls, "call")
	return embeddedSidebarMutedStyle.Render(fitLine(text, width))
}

func (m Model) renderEmbeddedSidebarSummarySection(snapshot codexapp.Snapshot, width int) []string {
	summary, style, ok := m.embeddedSidebarSummary(snapshot)
	if !ok {
		return nil
	}
	rows := embeddedSidebarPreviewRowsWithLimit(summary, style, width, embeddedSidebarSummaryPreviewTextLimit)
	if len(rows) == 0 {
		return nil
	}
	return append([]string{m.renderEmbeddedSidebarSectionHeader(embeddedCodexSidebarSummary, "Summary", width)}, rows...)
}

func (m Model) renderEmbeddedSidebarProcessSection(snapshot codexapp.Snapshot, projectPath string, width int) []string {
	lines := []string{m.renderEmbeddedSidebarSectionHeader(embeddedCodexSidebarProcesses, "Processes & Tasks", width)}
	rows := m.embeddedSidebarProcessRows(snapshot, projectPath, width, 5)
	if len(rows) == 0 {
		lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine("No active project processes", width)))
		return lines
	}
	return append(lines, rows...)
}

func (m Model) embeddedSidebarProcessRows(snapshot codexapp.Snapshot, projectPath string, width, limit int) []string {
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" || limit <= 0 {
		return nil
	}
	rows := make([]string, 0, limit)
	if notice := m.startupAgentTasksNotice(); notice != "" {
		rows = append(rows, fitStyledWidth(notice, width))
	}
	for _, task := range snapshot.BackgroundTasks {
		if len(rows) >= limit {
			break
		}
		rows = append(rows, embeddedSidebarBackgroundTaskRow(task, width))
	}
	for _, task := range m.embeddedSidebarDelegatedAgentTasks(snapshot, projectPath) {
		if len(rows) >= limit {
			break
		}
		rows = append(rows, m.embeddedSidebarDelegatedAgentTaskRow(task, width))
	}
	for _, snapshot := range m.projectManagedRuntimeSnapshots(projectPath) {
		if len(rows) >= limit {
			break
		}
		if !runtimeDetailAvailable("", snapshot) {
			continue
		}
		rows = append(rows, m.embeddedSidebarRuntimeRow(snapshot, width))
	}
	for _, snapshot := range m.projectVisibleLocalInstanceSnapshots(projectPath) {
		if len(rows) >= limit {
			break
		}
		rows = append(rows, embeddedSidebarLocalInstanceRow(snapshot, width))
	}
	if report, ok := m.projectProcessReport(projectPath); ok {
		for _, finding := range report.Findings {
			if len(rows) >= limit {
				break
			}
			rows = append(rows, embeddedSidebarFindingRow(finding, width))
		}
	}
	return rows
}

func (m Model) embeddedSidebarProcessDetailRows(snapshot codexapp.Snapshot, projectPath string, width, limit int) []string {
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" {
		return nil
	}
	capacity := limit
	if capacity < 0 {
		capacity = 0
	}
	rows := make([]string, 0, capacity)
	if notice := m.startupAgentTasksNotice(); notice != "" {
		rows = append(rows, fitStyledWidth(notice, width))
	}
	for _, task := range snapshot.BackgroundTasks {
		if limit > 0 && len(rows) >= limit {
			break
		}
		rows = append(rows, embeddedSidebarBackgroundTaskDetailRows(task, width, m.currentTime())...)
	}
	for _, task := range m.embeddedSidebarDelegatedAgentTasks(snapshot, projectPath) {
		if limit > 0 && len(rows) >= limit {
			break
		}
		rows = append(rows, m.embeddedSidebarDelegatedAgentTaskDetailRows(task, width)...)
	}
	for _, snapshot := range m.projectManagedRuntimeSnapshots(projectPath) {
		if limit > 0 && len(rows) >= limit {
			break
		}
		if !runtimeDetailAvailable("", snapshot) {
			continue
		}
		rows = append(rows, embeddedSidebarRuntimeDetailRows(snapshot, width)...)
	}
	for _, snapshot := range m.projectVisibleLocalInstanceSnapshots(projectPath) {
		if limit > 0 && len(rows) >= limit {
			break
		}
		rows = append(rows, embeddedSidebarLocalInstanceDetailRows(snapshot, width)...)
	}
	if report, ok := m.projectProcessReport(projectPath); ok {
		for _, finding := range report.Findings {
			if limit > 0 && len(rows) >= limit {
				break
			}
			rows = append(rows, embeddedSidebarFindingDetailRows(finding, width)...)
		}
	}
	if limit > 0 && len(rows) > limit {
		return rows[:limit]
	}
	return rows
}

// embeddedSidebarDelegatedAgentTasks lists open agent tasks delegated from this
// session or this checkout. Their rows live in the project list, which the
// embedded pane covers, so without this a caller cannot see its own workers.
func (m Model) embeddedSidebarDelegatedAgentTasks(snapshot codexapp.Snapshot, projectPath string) []model.AgentTask {
	projectPath = cleanAgentTaskPath(projectPath)
	threadID := strings.TrimSpace(snapshot.ThreadID)
	var out []model.AgentTask
	for _, task := range m.openAgentTasks {
		if !agentTaskIsOpen(task) || cleanAgentTaskPath(task.WorkspacePath) == projectPath {
			continue
		}
		fromSession := threadID != "" && strings.TrimSpace(task.OriginSessionID) == threadID
		origin := cleanAgentTaskPath(task.OriginWorktreePath)
		if origin == "" {
			origin = cleanAgentTaskPath(task.OriginProjectPath)
		}
		if fromSession || (projectPath != "" && origin == projectPath) {
			out = append(out, task)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out
}

func (m Model) embeddedSidebarDelegatedAgentTaskRow(task model.AgentTask, width int) string {
	status, style := m.agentTaskDisplayStatus(task)
	label := firstNonEmptyTrimmed(task.Title, task.ID)
	return fitStyledWidth(style.Render(status)+" "+embeddedSidebarMutedStyle.Render(truncateText(label, max(1, width-len(status)-1))), width)
}

func (m Model) embeddedSidebarDelegatedAgentTaskDetailRows(task model.AgentTask, width int) []string {
	rows := embeddedSidebarWrappedRows(firstNonEmptyTrimmed(task.Title, task.ID), detailValueStyle, width)
	status, style := m.agentTaskDisplayStatus(task)
	rows = append(rows,
		embeddedSidebarFieldRow("Agent", status, style, width),
		embeddedSidebarFieldRow("Task", task.ID, embeddedSidebarMutedStyle, width),
	)
	return append(rows, embeddedSidebarWrappedRows("Open it from the project list, under this checkout.", embeddedSidebarMutedStyle, width)...)
}

func embeddedSidebarBackgroundTaskRow(task codexapp.BackgroundTaskSnapshot, width int) string {
	status := "bg"
	style := detailValueStyle
	if strings.EqualFold(strings.TrimSpace(task.Status), "unresolved") {
		status = "lost"
		style = detailDangerStyle
	}
	label := firstNonEmptyTrimmed(task.Command, task.Tool, task.Source, task.ID, "Claude background task")
	if task.ID != "" && !strings.Contains(label, task.ID) {
		label += " " + task.ID
	}
	return fitStyledWidth(style.Render(status)+" "+embeddedSidebarMutedStyle.Render(truncateText(label, max(1, width-len(status)-1))), width)
}

func embeddedSidebarBackgroundTaskDetailRows(task codexapp.BackgroundTaskSnapshot, width int, now time.Time) []string {
	status := firstNonEmptyTrimmed(task.Status, "unknown")
	style := detailValueStyle
	if strings.EqualFold(status, "unresolved") {
		style = detailDangerStyle
	}
	rows := []string{
		embeddedSidebarFieldRow("Reported", status, style, width),
		embeddedSidebarFieldRow("Last update", task.ReportedUpdateAge(now), embeddedSidebarMutedStyle, width),
	}
	if !strings.EqualFold(status, "unresolved") {
		rows = append(rows, embeddedSidebarWrappedRows("Progress and remote queue state unverified.", embeddedSidebarMutedStyle, width)...)
	}
	if task.ID != "" {
		rows = append(rows, embeddedSidebarFieldRow("Task", task.ID, embeddedSidebarMutedStyle, width))
	}
	if task.Tool != "" {
		rows = append(rows, embeddedSidebarFieldRow("Tool", task.Tool, embeddedSidebarMutedStyle, width))
	}
	if task.Description != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Launch label", task.Description, embeddedSidebarMutedStyle, width, 0)...)
	}
	if task.Command != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Command", task.Command, embeddedSidebarMutedStyle, width, 0)...)
	}
	if task.OutputPath != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Output", task.OutputPath, embeddedSidebarMutedStyle, width, 0)...)
	}
	if task.Summary != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Summary", task.Summary, embeddedSidebarMutedStyle, width, 0)...)
	}
	return rows
}

func (m Model) embeddedSidebarRuntimeRow(snapshot projectrun.Snapshot, width int) string {
	status := "idle"
	style := embeddedSidebarMutedStyle
	if snapshot.Running {
		status = "run"
		style = detailValueStyle
	} else if snapshot.ExitCodeKnown && snapshot.ExitCode != 0 {
		status = fmt.Sprintf("x%d", snapshot.ExitCode)
		style = detailDangerStyle
	}
	label := strings.TrimSpace(snapshot.Command)
	if label == "" {
		label = runtimeProcessLabel(snapshot)
	} else if snapshot.PID > 0 {
		label += fmt.Sprintf(" pid %d", snapshot.PID)
	}
	if url := runtimeURLSummary(snapshot); url != "" {
		label += " " + url
	} else if len(snapshot.Ports) > 0 {
		label += " :" + joinPorts(snapshot.Ports)
	}
	return fitStyledWidth(style.Render(status)+" "+embeddedSidebarMutedStyle.Render(truncateText(label, max(1, width-5))), width)
}

func embeddedSidebarRuntimeDetailRows(snapshot projectrun.Snapshot, width int) []string {
	status := "idle"
	style := embeddedSidebarMutedStyle
	if snapshot.Running {
		status = "running"
		style = detailValueStyle
	} else if snapshot.ExitCodeKnown && snapshot.ExitCode != 0 {
		status = fmt.Sprintf("exited %d", snapshot.ExitCode)
		style = detailDangerStyle
	}
	rows := []string{style.Render(fitLine("Runtime "+status, width))}
	if command := strings.TrimSpace(snapshot.Command); command != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Command", command, embeddedSidebarMutedStyle, width, 0)...)
	} else if label := runtimeProcessLabel(snapshot); label != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Process", label, embeddedSidebarMutedStyle, width, 0)...)
	}
	if snapshot.PID > 0 {
		rows = append(rows, embeddedSidebarFieldRow("PID", fmt.Sprintf("%d", snapshot.PID), embeddedSidebarMutedStyle, width))
	}
	if url := runtimeURLSummary(snapshot); url != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("URL", url, detailValueStyle, width, 0)...)
	} else if len(snapshot.Ports) > 0 {
		rows = append(rows, embeddedSidebarFieldRow("Ports", joinPorts(snapshot.Ports), detailValueStyle, width))
	}
	return rows
}

func embeddedSidebarLocalInstanceRow(snapshot projectrun.Snapshot, width int) string {
	label := localInstanceDisplayLabel(snapshot)
	if len(snapshot.AnnouncedURLs) > 0 {
		url := runtimeURLSummary(snapshot)
		label += " " + url
	} else if len(snapshot.Ports) > 0 {
		label += " :" + joinPorts(snapshot.Ports)
	}
	badge := "port"
	return fitStyledWidth(detailValueStyle.Render(badge)+" "+embeddedSidebarMutedStyle.Render(truncateText(label, max(1, width-len(badge)-1))), width)
}

func embeddedSidebarLocalInstanceDetailRows(snapshot projectrun.Snapshot, width int) []string {
	rows := []string{detailValueStyle.Render(fitLine("Local port", width))}
	if command := strings.TrimSpace(snapshot.Command); command != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Command", command, embeddedSidebarMutedStyle, width, 0)...)
	}
	if snapshot.PID > 0 {
		rows = append(rows, embeddedSidebarFieldRow("PID", fmt.Sprintf("%d", snapshot.PID), embeddedSidebarMutedStyle, width))
	}
	if url := runtimeURLSummary(snapshot); url != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("URL", url, detailValueStyle, width, 0)...)
	} else if len(snapshot.Ports) > 0 {
		rows = append(rows, embeddedSidebarFieldRow("Ports", joinPorts(snapshot.Ports), detailValueStyle, width))
	}
	return rows
}

func localInstanceDisplayLabel(snapshot projectrun.Snapshot) string {
	label := projectRunCommandLabel(snapshot.Command)
	if label == "" {
		label = "pid"
	}
	if snapshot.PID > 0 {
		label += fmt.Sprintf(" pid %d", snapshot.PID)
	}
	return strings.TrimSpace(label)
}

func embeddedSidebarFindingRow(finding procinspect.Finding, width int) string {
	label := fmt.Sprintf("pid %d %s", finding.PID, cpuProcessName(finding.Process))
	if finding.CPU > 0 {
		label += " " + formatCPUPercent(finding.CPU)
	}
	if len(finding.Ports) > 0 {
		label += " :" + joinPorts(finding.Ports)
	}
	badge := "proc"
	style := detailWarningStyle
	if finding.PortConflict {
		style = detailDangerStyle
		badge = "port!"
	} else if len(finding.Ports) > 0 {
		badge = "port!"
	}
	return fitStyledWidth(style.Render(badge)+" "+embeddedSidebarMutedStyle.Render(truncateText(label, max(1, width-len(badge)-1))), width)
}

func embeddedSidebarFindingDetailRows(finding procinspect.Finding, width int) []string {
	style := detailWarningStyle
	title := "Process"
	if finding.PortConflict {
		style = detailDangerStyle
		title = "Port conflict"
	}
	rows := []string{style.Render(fitLine(title, width))}
	if finding.PID > 0 {
		rows = append(rows, embeddedSidebarFieldRow("PID", fmt.Sprintf("%d", finding.PID), embeddedSidebarMutedStyle, width))
	}
	if name := cpuProcessName(finding.Process); name != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Name", name, embeddedSidebarMutedStyle, width, 0)...)
	}
	if command := strings.TrimSpace(finding.Process.Command); command != "" {
		rows = append(rows, embeddedSidebarWrappedFieldRows("Command", command, embeddedSidebarMutedStyle, width, 0)...)
	}
	if finding.CPU > 0 {
		rows = append(rows, embeddedSidebarFieldRow("CPU", formatCPUPercent(finding.CPU), detailWarningStyle, width))
	}
	if len(finding.Ports) > 0 {
		rows = append(rows, embeddedSidebarFieldRow("Ports", joinPorts(finding.Ports), detailWarningStyle, width))
	}
	for _, reason := range finding.Reasons {
		if reason = strings.TrimSpace(reason); reason != "" {
			rows = append(rows, embeddedSidebarWrappedFieldRows("Reason", reason, embeddedSidebarMutedStyle, width, 0)...)
		}
	}
	return rows
}

func (m Model) renderEmbeddedSidebarDiffSection(projectPath string, width int) []string {
	lines := []string{m.renderEmbeddedSidebarSectionHeader(embeddedCodexSidebarDiff, "Diff Summary", width)}
	state, ok := m.embeddedSidebarDiffState(projectPath)
	project, _ := m.embeddedSidebarProjectSummary(projectPath)
	switch {
	case ok && state.NoGit:
		lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine("No git repository", width)))
		lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine("r checks again", width)))
	case ok && strings.TrimSpace(state.Err) != "":
		lines = append(lines, detailDangerStyle.Render(fitLine("Diff unavailable", width)))
		lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine(state.Err, width)))
	case ok && state.Loading && state.Preview == nil && !state.Clean:
		lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine("Preparing diff summary...", width)))
	case ok && state.Preview != nil && len(state.Preview.Files) > 0:
		lines = append(lines, embeddedSidebarDiffSummaryRow(*state.Preview, width))
		if branch := strings.TrimSpace(state.Preview.Branch); branch != "" {
			lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine(branch, width)))
		}
		for i, file := range state.Preview.Files {
			if i >= 3 {
				lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine(fmt.Sprintf("+%d more", len(state.Preview.Files)-i), width)))
				break
			}
			lines = append(lines, embeddedSidebarDiffFileRow(file, width))
		}
		lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine("Enter opens full diff", width)))
	case ok && state.Clean:
		label := "Clean worktree"
		if branch := strings.TrimSpace(state.Branch); branch != "" {
			label += " (" + branch + ")"
		}
		lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine(label, width)))
	case project.RepoDirty || project.RepoConflict:
		lines = append(lines, detailWarningStyle.Render(fitLine(repoDirtyPlainLabel(project), width)))
		lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine("Enter opens full diff", width)))
	case m.embeddedSidebarProjectKnownNonGit(projectPath):
		lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine("No git repository", width)))
	default:
		lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine("No diff cached yet", width)))
		lines = append(lines, embeddedSidebarMutedStyle.Render(fitLine("r refreshes", width)))
	}
	return lines
}

func embeddedSidebarDiffSummaryRow(preview service.DiffPreview, width int) string {
	summary := strings.TrimSpace(preview.Summary)
	if summary == "" {
		summary = fmt.Sprintf("%d files changed", len(preview.Files))
	}
	counts := embeddedSidebarDiffKindCounts(preview.Files)
	if len(counts) == 0 {
		return detailValueStyle.Render(fitLine(summary, width))
	}
	countText := embeddedSidebarDiffKindCountText(counts)
	summaryWidth := max(1, width-ansi.StringWidth(ansi.Strip(countText))-1)
	return fitStyledWidth(detailValueStyle.Render(truncateText(summary, summaryWidth))+" "+countText, width)
}

func embeddedSidebarDiffKindCounts(files []service.DiffFilePreview) []service.DiffFilePreview {
	order := []scanner.GitChangeKind{
		scanner.GitChangeModified,
		scanner.GitChangeAdded,
		scanner.GitChangeDeleted,
		scanner.GitChangeRenamed,
		scanner.GitChangeCopied,
		scanner.GitChangeType,
		scanner.GitChangeUnmerged,
		scanner.GitChangeUntracked,
		scanner.GitChangeUnknown,
	}
	countByKind := make(map[scanner.GitChangeKind]int)
	for _, file := range files {
		countByKind[file.Kind]++
	}
	out := make([]service.DiffFilePreview, 0, len(countByKind))
	for _, kind := range order {
		count := countByKind[kind]
		if count == 0 {
			continue
		}
		out = append(out, service.DiffFilePreview{Kind: kind, Summary: fmt.Sprintf("%d", count)})
	}
	return out
}

func embeddedSidebarDiffKindCountText(counts []service.DiffFilePreview) string {
	parts := make([]string, 0, len(counts))
	for _, count := range counts {
		code := diffFileKindCode(count)
		parts = append(parts, embeddedSidebarDiffCodeStyle(count).Render(code+count.Summary))
	}
	return strings.Join(parts, " ")
}

func embeddedSidebarDiffFileRow(file service.DiffFilePreview, width int) string {
	code := embeddedSidebarDiffCodeStyle(file).Render(diffFileKindCode(file))
	summary := strings.TrimSpace(file.Summary)
	if summary == "" {
		summary = strings.TrimSpace(file.Path)
	}
	if summary == "" {
		summary = "changed file"
	}
	return fitStyledWidth(code+" "+embeddedSidebarMutedStyle.Render(truncateText(summary, max(1, width-2))), width)
}

func embeddedSidebarDiffCodeStyle(file service.DiffFilePreview) lipgloss.Style {
	switch file.Kind {
	case scanner.GitChangeAdded:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Bold(true)
	case scanner.GitChangeModified:
		return detailWarningStyle
	case scanner.GitChangeDeleted, scanner.GitChangeUnmerged:
		return detailDangerStyle
	case scanner.GitChangeRenamed, scanner.GitChangeCopied, scanner.GitChangeType:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("81")).Bold(true)
	case scanner.GitChangeUntracked:
		return lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Bold(true)
	default:
		return embeddedSidebarMutedStyle
	}
}

func (m Model) embeddedSidebarDiffState(projectPath string) (embeddedSidebarDiffState, bool) {
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" || len(m.embeddedSidebarDiffs) == 0 {
		return embeddedSidebarDiffState{}, false
	}
	state, ok := m.embeddedSidebarDiffs[projectPath]
	return state, ok
}

func (m Model) embeddedSidebarProjectSummary(projectPath string) (model.ProjectSummary, bool) {
	projectPath = normalizeProjectPath(projectPath)
	if projectPath == "" {
		return model.ProjectSummary{}, false
	}
	if project, ok := m.projectSummaryByPathAllProjects(projectPath); ok {
		return project, true
	}
	if normalizeProjectPath(m.detail.Summary.Path) == projectPath {
		return m.detail.Summary, true
	}
	return model.ProjectSummary{}, false
}

func (m Model) embeddedSidebarProjectKnownNonGit(projectPath string) bool {
	project, ok := m.embeddedSidebarProjectSummary(projectPath)
	if !ok {
		return false
	}
	return project.PresentOnDisk &&
		project.WorktreeKind == model.WorktreeKindNone &&
		strings.TrimSpace(project.RepoBranch) == "" &&
		!project.RepoDirty &&
		!project.RepoConflict
}

func repoDirtyPlainLabel(project model.ProjectSummary) string {
	if project.RepoConflict {
		return "Unmerged files"
	}
	if project.RepoDirty {
		return "Dirty worktree"
	}
	return "Clean worktree"
}

func (m Model) embeddedSidebarSummary(snapshot codexapp.Snapshot) (string, lipgloss.Style, bool) {
	// Also called while normalizing sidebar selection on keyboard input.
	// All assessment helpers must use the same delivered state as the pane.
	m.renderCachedSessionStateOnly = true
	projectPath := m.embeddedSidebarProjectPath(snapshot)
	project, ok := m.embeddedSidebarProjectSummary(projectPath)
	if !ok {
		project = model.ProjectSummary{Path: projectPath}
	}
	now := m.currentTime()
	if task, ok := m.agentTaskForProjectPath(projectPath); ok {
		summary := strings.TrimSpace(agentTaskListSummary(task))
		if summary == "" {
			return "", lipgloss.Style{}, false
		}
		style := detailValueStyle
		if model.NormalizeAgentTaskStatus(task.Status) == model.AgentTaskStatusWaiting {
			style = detailWarningStyle
		}
		return summary, style, true
	}
	if browserAttention, ok := m.projectPendingBrowserAttention(projectPath); ok {
		summary := strings.TrimSpace(browserAttentionListSummary(browserAttention))
		if summary == "" {
			return "", lipgloss.Style{}, false
		}
		return summary, detailWarningStyle, true
	}
	if failure := codexapp.StoppedSessionError(snapshot); failure != "" {
		return failure, detailConflictStyle, true
	}
	if startedAt, active := embeddedSnapshotActiveStartedAt(snapshot, project); active {
		return formatLiveEngineerSnapshotSummary(liveEngineerActiveSummaryDetail(snapshot, project), snapshot, startedAt, now), detailValueStyle, true
	}
	if summary, ok := m.projectLiveEngineerAssessmentSummary(project, now); ok {
		summary = strings.TrimSpace(summary)
		if summary == "" {
			return "", lipgloss.Style{}, false
		}
		return summary, detailValueStyle, true
	}
	if !ok {
		return "", lipgloss.Style{}, false
	}
	summary := strings.TrimSpace(m.projectAssessmentDisplayTextAt(project, now, m.assessmentStallThreshold()))
	if summary == "" || summary == "-" {
		return "", lipgloss.Style{}, false
	}
	return summary, m.projectListAssessmentSummaryStyle(project), true
}

func embeddedSidebarWrappedRows(text string, style lipgloss.Style, width int) []string {
	if width <= 0 {
		return nil
	}
	return renderWrappedDialogTextLines(style, max(1, width), strings.TrimSpace(text))
}

func embeddedSidebarPreviewRows(text string, style lipgloss.Style, width int) []string {
	return embeddedSidebarPreviewRowsWithLimit(text, style, width, embeddedSidebarPreviewTextLimit)
}

func embeddedSidebarPreviewRowsWithLimit(text string, style lipgloss.Style, width, limit int) []string {
	text = embeddedSidebarPreviewTextWithLimit(text, limit)
	if text == "" {
		return nil
	}
	return embeddedSidebarWrappedRows(text, style, width)
}

func embeddedSidebarPreviewTextWithLimit(text string, limit int) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ""
	}
	return fitFooterWidth(text, limit)
}

func embeddedSidebarURLRow(label, rawURL string, width int) string {
	return embeddedSidebarFieldRow(label, embeddedSidebarCompactURL(rawURL), embeddedSidebarMutedStyle, width)
}

func embeddedSidebarURLDetailRows(label, rawURL string, width int) []string {
	return embeddedSidebarWrappedFieldRows(label, rawURL, embeddedSidebarMutedStyle, width, 0)
}

func embeddedSidebarCompactURL(rawURL string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return ""
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || parsed.Host == "" {
		return rawURL
	}
	path := strings.TrimSpace(parsed.EscapedPath())
	if path == "" || path == "/" {
		return parsed.Host
	}
	return parsed.Host + path
}

func embeddedSidebarFieldRow(label, value string, style lipgloss.Style, width int) string {
	label = strings.TrimSpace(label)
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	prefix := label
	if prefix != "" {
		prefix += " "
	}
	valueWidth := max(1, width-ansi.StringWidth(prefix))
	return fitStyledWidth(embeddedSidebarMutedStyle.Render(prefix)+style.Render(truncateText(value, valueWidth)), width)
}

func embeddedSidebarWrappedFieldRows(label, value string, style lipgloss.Style, width, maxLines int) []string {
	label = strings.TrimSpace(label)
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	if width <= 0 {
		return nil
	}
	prefix := label
	if prefix != "" {
		prefix += " "
	}
	valueWidth := max(1, width-ansi.StringWidth(prefix))
	if ansi.StringWidth(value) <= valueWidth {
		return []string{embeddedSidebarFieldRow(label, value, style, width)}
	}
	lines := embeddedSidebarWrapFieldValue(value, valueWidth)
	if len(lines) == 0 {
		return nil
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
		last := maxLines - 1
		lines[last] = truncateText(strings.TrimSpace(lines[last])+" ...", valueWidth)
	}
	rows := make([]string, 0, len(lines))
	continuation := strings.Repeat(" ", min(width-1, ansi.StringWidth(prefix)))
	for i, line := range lines {
		rendered := style.Render(fitLine(line, valueWidth))
		if i == 0 {
			rows = append(rows, fitStyledWidth(embeddedSidebarMutedStyle.Render(prefix)+rendered, width))
			continue
		}
		rows = append(rows, fitStyledWidth(embeddedSidebarMutedStyle.Render(continuation)+rendered, width))
	}
	return rows
}

func embeddedSidebarWrapFieldValue(value string, width int) []string {
	value = strings.TrimSpace(value)
	if value == "" || width <= 0 {
		return nil
	}
	if strings.Contains(value, " | ") {
		return embeddedSidebarWrapPipedValue(value, width)
	}
	return embeddedSidebarWrappedPlainLines(value, width)
}

func embeddedSidebarWrapPipedValue(value string, width int) []string {
	parts := strings.Split(value, " | ")
	lines := []string{}
	current := ""
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if ansi.StringWidth(part) > width {
			if current != "" {
				lines = append(lines, current)
				current = ""
			}
			lines = append(lines, embeddedSidebarWrappedPlainLines(part, width)...)
			continue
		}
		next := part
		if current != "" {
			next = current + " | " + part
		}
		if ansi.StringWidth(next) <= width {
			current = next
			continue
		}
		if current != "" {
			lines = append(lines, current)
		}
		current = part
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

func embeddedSidebarWrappedPlainLines(value string, width int) []string {
	wrapped := strings.Split(ansi.Wrap(value, width, "/|-_."), "\n")
	lines := make([]string, 0, len(wrapped))
	for _, line := range wrapped {
		line = strings.TrimSpace(line)
		if line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func embeddedSidebarCountLabel(count int, singular string) string {
	word := strings.TrimSpace(singular)
	if count == 1 {
		return fmt.Sprintf("1 %s", word)
	}
	switch word {
	case "analysis":
		word = "analyses"
	default:
		word = pluralize(word, count)
	}
	return fmt.Sprintf("%d %s", count, word)
}

func dedupeSidebarRows(rows []string) []string {
	if len(rows) == 0 {
		return nil
	}
	out := make([]string, 0, len(rows))
	seen := map[string]struct{}{}
	for _, row := range rows {
		key := strings.TrimSpace(ansi.Strip(row))
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, row)
	}
	return out
}

func fitLine(text string, width int) string {
	if width <= 0 {
		return ""
	}
	return ansi.Truncate(strings.TrimRight(text, "\r\n"), width, "")
}
