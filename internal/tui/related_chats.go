package tui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/model"
	"lcroom/internal/service"
	"lcroom/internal/store"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// alt+j lists the chats that exchanged work with the visible one, so a report
// from a delegated engineer or director can be followed without going back to
// the project list. Entries come from LCR's recorded return addresses; names
// mentioned in prose are never matched to a chat.
const relatedChatsKey = "alt+j"

const (
	relatedChatsRefreshInterval = 15 * time.Second
	relatedChatsTimeout         = 5 * time.Second
	relatedChatPickerMaxRows    = 12
)

// relatedChatsState caches the related chats of one viewed session.
type relatedChatsState struct {
	session     store.EngineerSessionRef
	chats       []model.RelatedChat
	missing     int // Chats whose folder no longer exists.
	err         error
	loaded      bool
	loading     bool
	stale       bool // A refresh was requested while one was in flight.
	seq         int64
	requestedAt time.Time
}

type relatedChatPickerState struct {
	session  store.EngineerSessionRef
	selected int
	// report is the worker report that was on screen when the picker opened.
	// Until the operator moves, its chat is the only one preselected: opening
	// another one because the reported chat is gone would be a wrong jump.
	report *service.EngineerReportSource
}

type relatedChatsLoadedMsg struct {
	session store.EngineerSessionRef
	seq     int64
	chats   []model.RelatedChat
	missing int
	err     error
}

func (m Model) visibleRelatedChatSession() (store.EngineerSessionRef, bool) {
	snapshot, ok := m.currentCachedCodexSnapshot()
	if !ok || strings.TrimSpace(snapshot.ThreadID) == "" {
		return store.EngineerSessionRef{}, false
	}
	return store.EngineerSessionRef{
		ProjectPath: normalizeProjectPath(m.codexVisibleProject),
		Provider:    modelSessionSourceFromCodexProvider(embeddedProvider(snapshot)),
		SessionID:   strings.TrimSpace(snapshot.ThreadID),
	}, true
}

// requestRelatedChatsCmd keeps the visible session's list current. Opening the
// picker forces a refresh; the spinner tick otherwise reloads at an interval.
func (m *Model) requestRelatedChatsCmd(force bool) tea.Cmd {
	session, ok := m.visibleRelatedChatSession()
	if !ok {
		return nil
	}
	state := &m.relatedChats
	if state.session != session {
		// Never show one session's chats under another, even if loading fails.
		*state = relatedChatsState{session: session, seq: state.seq}
	}
	if m.svc == nil || m.svc.Store() == nil {
		return nil
	}
	if state.loading {
		state.stale = state.stale || force
		return nil
	}
	now := m.currentTime()
	if !force && now.Before(state.requestedAt.Add(relatedChatsRefreshInterval)) {
		return nil
	}
	state.seq++
	state.loading = true
	state.stale = false
	state.requestedAt = now
	seq, st, parent := state.seq, m.svc.Store(), m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, relatedChatsTimeout)
		defer cancel()
		msg := relatedChatsLoadedMsg{session: session, seq: seq}
		chats, err := st.ListRelatedChats(ctx, session)
		if err != nil {
			msg.err = err
			return msg
		}
		for _, chat := range chats {
			if _, err := os.Stat(chat.ProjectPath); errors.Is(err, fs.ErrNotExist) {
				msg.missing++
				continue
			}
			msg.chats = append(msg.chats, chat)
		}
		return msg
	}
}

func (m Model) applyRelatedChatsLoaded(msg relatedChatsLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.seq != m.relatedChats.seq || msg.session != m.relatedChats.session {
		return m, nil
	}
	selected, hadSelection := m.selectedRelatedChat()
	stale := m.relatedChats.stale
	m.relatedChats.loading = false
	m.relatedChats.err = msg.err
	if msg.err == nil {
		m.relatedChats.loaded = true
		m.relatedChats.chats = msg.chats
		m.relatedChats.missing = msg.missing
	}
	if picker := m.relatedChatPicker; picker != nil {
		next := relatedChatPickerState{session: picker.session, report: picker.report}
		if picker.report == nil && hadSelection {
			for i, chat := range m.displayableRelatedChats() {
				if chat.ProjectPath == selected.ProjectPath && chat.Provider == selected.Provider && chat.SessionID == selected.SessionID {
					next.selected = i
					break
				}
			}
		}
		m.relatedChatPicker = &next
	}
	if stale {
		cmd := m.requestRelatedChatsCmd(true)
		return m, cmd
	}
	return m, nil
}

// displayableRelatedChats hides private projects in privacy mode. A path that
// is not loaded cannot be checked, so it is hidden as well.
func (m Model) displayableRelatedChats() []model.RelatedChat {
	if !m.privacyMode {
		return m.relatedChats.chats
	}
	var visible []model.RelatedChat
	for _, chat := range m.relatedChats.chats {
		if m.relatedChatKnownPublic(chat) {
			visible = append(visible, chat)
		}
	}
	return visible
}

func (m Model) relatedChatKnownPublic(chat model.RelatedChat) bool {
	if task, ok := m.agentTaskForProjectPath(chat.ProjectPath); ok && m.demoRecordingProjectPrivate(task.OriginProjectPath) {
		return false
	}
	return m.projectPathKnownPublic(chat.ProjectPath)
}

func (m Model) hasRelatedChats() bool {
	session, ok := m.visibleRelatedChatSession()
	return ok && m.relatedChats.session == session && len(m.displayableRelatedChats()) > 0
}

func (m Model) relatedChatPickerVisible() bool {
	if m.relatedChatPicker == nil {
		return false
	}
	session, ok := m.visibleRelatedChatSession()
	return ok && m.relatedChatPicker.session == session
}

func (m Model) selectedRelatedChat() (model.RelatedChat, bool) {
	chats := m.displayableRelatedChats()
	index := m.relatedChatPickerIndex(chats)
	if index < 0 || m.relatedChats.session != m.relatedChatPicker.session {
		return model.RelatedChat{}, false
	}
	return chats[index], true
}

// relatedChatPickerIndex is -1 when nothing can be opened with Enter.
func (m Model) relatedChatPickerIndex(chats []model.RelatedChat) int {
	if m.relatedChatPicker == nil || len(chats) == 0 {
		return -1
	}
	if report := m.relatedChatPicker.report; report != nil {
		return slices.IndexFunc(chats, func(chat model.RelatedChat) bool { return relatedChatSentReport(chat, *report) })
	}
	return clampInt(m.relatedChatPicker.selected, 0, len(chats)-1)
}

func relatedChatSentReport(chat model.RelatedChat, report service.EngineerReportSource) bool {
	if report.AgentTaskID != "" {
		return chat.AgentTaskID == report.AgentTaskID
	}
	if chat.ProjectPath != normalizeProjectPath(report.ProjectPath) {
		return false
	}
	if report.SessionID == "" {
		return chat.Provider == report.Provider
	}
	return (chat.SessionID == report.SessionID && chat.Provider == report.Provider) || slices.Contains(chat.EarlierSessionIDs, report.SessionID)
}

// visibleEngineerReport returns the lowest worker report on screen.
func (m Model) visibleEngineerReport() *service.EngineerReportSource {
	if m.codexTranscriptCache.projectPath != strings.TrimSpace(m.codexVisibleProject) {
		return nil
	}
	top := max(0, m.codexViewport.YOffset)
	bottom := top + max(1, m.codexViewport.Height)
	for _, report := range slices.Backward(m.codexTranscriptCache.reports) {
		if report.StartLine < bottom && report.EndLine > top {
			source := report.Source
			return &source
		}
	}
	return nil
}

// The marker keeps the hint findable after wrapping, whatever the report says.
const engineerReportHintMarker = "\u2063" + relatedChatsKey

// markEngineerReportHint adds the alt+j hint to the line naming the worker.
func markEngineerReportHint(text string) (string, bool) {
	_, line, ok := service.ParseEngineerReport(text)
	if !ok {
		return text, false
	}
	return strings.Replace(text, line, line+" "+engineerReportHintMarker, 1), true
}

func styleEngineerReportHint(rendered string) string {
	hint := lipgloss.NewStyle().Foreground(lipgloss.Color("111")).Background(codexComposerShellColor).Render(relatedChatsKey)
	return strings.Replace(rendered, engineerReportHintMarker, hint, 1)
}

func (m Model) openRelatedChatPicker() (tea.Model, tea.Cmd) {
	session, ok := m.visibleRelatedChatSession()
	if !ok {
		m.status = "This session has not started yet"
		return m, nil
	}
	cmd := m.requestRelatedChatsCmd(true)
	m.relatedChatPicker = &relatedChatPickerState{session: session, report: m.visibleEngineerReport()}
	m.status = "Choose a related chat"
	return m, cmd
}

func (m Model) updateRelatedChatPicker(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	chats := m.displayableRelatedChats()
	picker := *m.relatedChatPicker
	index := m.relatedChatPickerIndex(chats)
	picker.selected = max(0, index)
	moved := true
	switch msg.String() {
	case "esc", "ctrl+c":
		m.relatedChatPicker = nil
		m.status = "Related chats closed"
		return m, nil
	case "up", "k", "shift+tab":
		picker.selected = wrapIndex(picker.selected-1, len(chats))
	case "down", "j", "tab":
		// With nothing preselected, the first press lands on the first row.
		picker.selected = wrapIndex(index+1, len(chats))
	case "pgup":
		picker.selected = max(0, picker.selected-5)
	case "pgdown":
		picker.selected = min(max(0, len(chats)-1), picker.selected+5)
	case "home":
		picker.selected = 0
	case "end":
		picker.selected = max(0, len(chats)-1)
	case "enter", relatedChatsKey:
		chat, ok := m.selectedRelatedChat()
		if !ok {
			return m, nil
		}
		m.relatedChatPicker = nil
		return m.resumeEmbeddedSession(chat.ProjectPath, codexProviderFromSessionSource(chat.Provider), chat.SessionID)
	default:
		moved = false
	}
	if moved && len(chats) > 0 {
		picker.report = nil
	}
	m.relatedChatPicker = &picker
	return m, nil
}

// relatedChatSnapshot returns the cached pane state only when that pane holds
// this exact conversation.
func (m Model) relatedChatSnapshot(chat model.RelatedChat) (codexapp.Snapshot, bool) {
	snapshot, ok := m.codexCachedSnapshot(chat.ProjectPath)
	if !ok || snapshot.Closed || strings.TrimSpace(snapshot.ThreadID) != chat.SessionID ||
		modelSessionSourceFromCodexProvider(embeddedProvider(snapshot)) != chat.Provider {
		return codexapp.Snapshot{}, false
	}
	return snapshot, true
}

func (m Model) relatedChatStatus(chat model.RelatedChat) (string, lipgloss.Style) {
	for _, block := range m.humanBlocks {
		if block.SessionID == chat.SessionID && normalizeProjectPath(block.Project) == chat.ProjectPath {
			return "needs you", detailWarningStyle
		}
	}
	if snapshot, ok := m.relatedChatSnapshot(chat); ok {
		switch {
		case snapshot.PendingApproval != nil || snapshot.PendingToolInput != nil || snapshot.PendingElicitation != nil:
			return "needs you", detailWarningStyle
		case snapshot.Busy:
			return "working", detailAttentionValueStyle
		default:
			return "idle", detailMutedStyle
		}
	}
	if task, ok := m.agentTaskForProjectPath(chat.ProjectPath); ok && strings.TrimSpace(task.SessionID) == chat.SessionID {
		return m.agentTaskDisplayStatus(task)
	}
	return "not open", detailMutedStyle
}

func (m Model) relatedChatLabel(chat model.RelatedChat) string {
	project := m.pickerProjectSummary(chat.ProjectPath)
	if renamed := strings.TrimSpace(project.DisplayName); renamed != "" {
		return renamed
	}
	if title := singleLineStatusText(chat.AgentTaskTitle); title != "" {
		return "task: " + title
	}
	name := projectNameForPicker(project, chat.ProjectPath)
	todo := singleLineStatusText(chat.TodoText)
	if todo == "" {
		return name
	}
	if root := strings.TrimSpace(project.WorktreeRootPath); root != "" {
		name = filepath.Base(root)
	}
	return name + " · " + todo
}

func (m Model) renderRelatedChatPickerOverlay(body string, bodyW, bodyH int) string {
	panelW := min(bodyW, min(max(56, bodyW-12), 110))
	innerW := max(28, panelW-4)
	panel := renderDialogPanel(panelW, innerW, m.renderRelatedChatPickerContent(innerW, bodyH))
	left := max(0, (bodyW-lipgloss.Width(panel))/2)
	top := max(0, min((bodyH-lipgloss.Height(panel))/4, bodyH-lipgloss.Height(panel)))
	return overlayBlock(body, panel, bodyW, bodyH, left, top)
}

func (m Model) renderRelatedChatPickerContent(width, bodyH int) string {
	lines := []string{renderDialogHeader("Related chats", "", "", width), ""}
	chats := m.displayableRelatedChats()
	closeAction := renderDialogAction("Esc", "close", cancelActionKeyStyle, cancelActionTextStyle)
	if m.relatedChats.err != nil {
		lines = append(lines, renderWrappedDialogTextLines(detailDangerStyle, width, "Could not load related chats: "+m.relatedChats.err.Error())...)
	}
	if len(chats) == 0 {
		switch {
		case m.relatedChats.err != nil:
		case !m.relatedChats.loaded && m.relatedChats.loading:
			lines = append(lines, detailMutedStyle.Render("Loading..."))
		case !m.relatedChats.loaded:
			lines = append(lines, detailWarningStyle.Render("Related chats are unavailable."))
		case len(m.relatedChats.chats) > 0:
			lines = append(lines, detailMutedStyle.Render("Privacy mode hides this session's related chats."))
		default:
			lines = append(lines, renderWrappedDialogTextLines(detailMutedStyle, width, "This session has not exchanged work with another chat through LCR.")...)
		}
		lines = append(lines, m.relatedChatsMissingLines(width)...)
		return strings.Join(append(lines, "", closeAction), "\n")
	}

	selected := m.relatedChatPickerIndex(chats)
	visible := clampInt(bodyH-18, 3, relatedChatPickerMaxRows)
	start := max(0, selected-visible+1)
	end := min(len(chats), start+visible)
	for i := start; i < end; i++ {
		lines = append(lines, m.renderRelatedChatRow(chats[i], i == selected, width))
	}
	if len(chats) > visible {
		lines = append(lines, detailMutedStyle.Render(fmt.Sprintf("  %d-%d of %d", start+1, end, len(chats))))
	}
	lines = append(lines, m.relatedChatsMissingLines(width)...)
	if selected >= 0 {
		lines = append(lines, "", detailSectionStyle.Render("About"))
		lines = append(lines, m.relatedChatAboutLines(chats[selected], width)...)
	} else if m.relatedChats.loading {
		lines = append(lines, "", detailMutedStyle.Render("Looking for the chat in the report on screen..."))
	} else {
		lines = append(lines, "")
		lines = append(lines, renderWrappedDialogTextLines(detailWarningStyle, width, "The chat in the report on screen cannot be opened from here. Choose another with ↑↓.")...)
	}
	lines = append(lines, "", strings.Join([]string{
		renderDialogAction("Enter/"+relatedChatsKey, "open", commitActionKeyStyle, commitActionTextStyle),
		renderDialogAction("↑↓", "move", navigateActionKeyStyle, navigateActionTextStyle),
		closeAction,
	}, "   "))
	return strings.Join(lines, "\n")
}

func (m Model) relatedChatsMissingLines(width int) []string {
	if m.relatedChats.missing == 0 || m.privacyMode {
		return nil
	}
	noun := "chats are"
	if m.relatedChats.missing == 1 {
		noun = "chat is"
	}
	return []string{detailMutedStyle.Render(truncateText(fmt.Sprintf("  %d more %s in removed folders", m.relatedChats.missing, noun), width))}
}

func (m Model) renderRelatedChatRow(chat model.RelatedChat, selected bool, width int) string {
	status, statusStyle := m.relatedChatStatus(chat)
	meta := chatSearchProviderLabel(chat.Provider) + " · "
	age := " · " + strings.TrimSpace(chatSearchAge(m.currentTime(), chat.LastContactAt))
	metaW := lipgloss.Width(meta + status + age)
	labelW := max(8, width-metaW-4)
	marker, labelStyle := "  ", detailValueStyle
	if selected {
		marker, labelStyle = "> ", commandPalettePickStyle
	}
	row := labelStyle.Render(marker+fitStyledWidth(truncateText(m.relatedChatLabel(chat), labelW), labelW)) + "  " +
		detailMutedStyle.Render(meta) + statusStyle.Render(status) + detailMutedStyle.Render(age)
	row = fitFooterWidth(row, width)
	if selected {
		return dialogSelectedRowStyle.Width(width).Render(row)
	}
	return lipgloss.NewStyle().Width(width).Render(row)
}

func (m Model) relatedChatAboutLines(chat model.RelatedChat, width int) []string {
	relation := "This chat sent it work or a message."
	if chat.Role == model.RelatedChatCaller {
		relation = "It sent this chat work or a message."
	}
	lines := []string{detailMutedStyle.Render(truncateText(relation, width))}
	session := shortID(chat.SessionID) + " in "
	lines = append(lines, detailField("Session", session+truncateMiddleText(chat.ProjectPath, max(8, width-9-lipgloss.Width(session)))))
	project := m.pickerProjectSummary(chat.ProjectPath)
	if summary := singleLineStatusText(project.LatestSessionSummary); summary != "" && strings.TrimSpace(project.LatestRawSessionID) == chat.SessionID {
		lines = append(lines, detailField("Latest", truncateText(summary, max(8, width-8))))
	}
	if open, ok := m.codexCachedSnapshot(chat.ProjectPath); ok && !open.Closed && strings.TrimSpace(open.ThreadID) != "" {
		if _, same := m.relatedChatSnapshot(chat); !same {
			lines = append(lines, renderWrappedDialogTextLines(detailWarningStyle, width, "This folder has a different session open. Opening this chat replaces it.")...)
		}
	}
	return lines
}
