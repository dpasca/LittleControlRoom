package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"lcroom/internal/model"
	"lcroom/internal/service"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// chatSearchKey opens the cross-session chat search from anywhere, including
// an embedded session pane.
const chatSearchKey = "alt+/"

const (
	chatSearchDebounce      = 250 * time.Millisecond
	chatSearchTimeout       = 10 * time.Second
	chatSearchJumpDeadline  = 20 * time.Second
	chatSearchResultLimit   = 40
	chatSearchMaxPanelWidth = 120
)

type chatSearchDialogState struct {
	Input     textinput.Model
	AllTime   bool
	Selected  int
	Seq       int
	Searching bool
	Query     string // query of the shown response
	AllShown  bool   // window of the shown response
	Response  model.ChatSearchResponse
	Err       error
}

type chatSearchDebounceMsg struct{ seq int }

type chatSearchResultsMsg struct {
	seq      int
	query    string
	allTime  bool
	response model.ChatSearchResponse
	err      error
}

// chatSearchJumpRequest scrolls a session opened from a search result to the
// matched message once its transcript renders.
type chatSearchJumpRequest struct {
	ProjectPath  string
	SessionID    string
	Term         string
	Phrase       string
	LaterMatches int
	Deadline     time.Time
}

func (m *Model) openChatSearch(query string) tea.Cmd {
	input := textinput.New()
	input.Prompt = ""
	input.Placeholder = "words to find in any session's chat"
	input.CharLimit = 256
	input.SetValue(strings.TrimSpace(query))
	input.CursorEnd()
	dialog := &chatSearchDialogState{Input: input}
	if previous := m.chatSearch; previous != nil {
		dialog.AllTime = previous.AllTime
	}
	m.chatSearch = dialog
	m.commandMode = false
	m.status = "Chat search: type words, ↑/↓ choose, Enter open, Tab toggles 14 days/all"
	cmds := []tea.Cmd{dialog.Input.Focus()}
	if strings.TrimSpace(query) != "" {
		cmds = append(cmds, m.startChatSearch())
	}
	return tea.Batch(cmds...)
}

func (m *Model) closeChatSearch(status string) {
	if m.chatSearch != nil {
		m.chatSearch.Input.Blur()
	}
	m.chatSearch = nil
	if status != "" {
		m.status = status
	}
}

func (m *Model) startChatSearch() tea.Cmd {
	dialog := m.chatSearch
	if dialog == nil || m.svc == nil {
		return nil
	}
	dialog.Seq++
	query := strings.TrimSpace(dialog.Input.Value())
	if query == "" {
		dialog.Searching = false
		dialog.Query = ""
		dialog.Response = model.ChatSearchResponse{}
		dialog.Err = nil
		return nil
	}
	dialog.Searching = true
	seq, allTime, privacy := dialog.Seq, dialog.AllTime, m.privacyMode
	svc, parent := m.svc, m.ctx
	if parent == nil {
		parent = context.Background()
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(parent, chatSearchTimeout)
		defer cancel()
		days := model.DefaultChatSearchWindowDays
		if allTime {
			days = 0
		}
		response, err := svc.SearchChats(ctx, model.ChatSearchRequest{
			Query:       query,
			ActiveSince: service.ChatSearchActiveSince(time.Now(), days),
			Limit:       chatSearchResultLimit,
			HidePrivate: privacy,
		})
		return chatSearchResultsMsg{seq: seq, query: query, allTime: allTime, response: response, err: err}
	}
}

func (m *Model) scheduleChatSearch() tea.Cmd {
	if m.chatSearch == nil {
		return nil
	}
	m.chatSearch.Seq++
	seq := m.chatSearch.Seq
	return tea.Tick(chatSearchDebounce, func(time.Time) tea.Msg { return chatSearchDebounceMsg{seq: seq} })
}

// updateChatSearch handles the global key, the dialog's keys, and its
// asynchronous messages. It reports false for anything it does not own.
func (m Model) updateChatSearch(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	switch v := msg.(type) {
	case chatSearchDebounceMsg:
		if m.chatSearch == nil || v.seq != m.chatSearch.Seq {
			return m, nil, true
		}
		return m, m.startChatSearch(), true
	case chatSearchResultsMsg:
		dialog := m.chatSearch
		if dialog == nil || v.seq != dialog.Seq {
			return m, nil, true
		}
		dialog.Searching = false
		dialog.Query = v.query
		dialog.AllShown = v.allTime
		dialog.Err = v.err
		if v.err == nil {
			dialog.Response = v.response
			dialog.Selected = 0
		}
		return m, nil, true
	case tea.KeyMsg:
		if m.chatSearch == nil {
			if v.String() != chatSearchKey {
				return m, nil, false
			}
			return m, m.openChatSearch(""), true
		}
		next, cmd := m.updateChatSearchKey(v)
		return next, cmd, true
	}
	return m, nil, false
}

func (m Model) updateChatSearchKey(key tea.KeyMsg) (tea.Model, tea.Cmd) {
	dialog := m.chatSearch
	hits := dialog.Response.Hits
	switch key.String() {
	case "esc", "ctrl+c", chatSearchKey:
		m.closeChatSearch("Chat search closed")
		return m, nil
	case "tab":
		dialog.AllTime = !dialog.AllTime
		return m, m.startChatSearch()
	case "up", "ctrl+p":
		if dialog.Selected > 0 {
			dialog.Selected--
		}
		return m, nil
	case "down", "ctrl+n":
		if dialog.Selected < len(hits)-1 {
			dialog.Selected++
		}
		return m, nil
	case "pgup":
		dialog.Selected = max(0, dialog.Selected-5)
		return m, nil
	case "pgdown":
		dialog.Selected = max(0, min(len(hits)-1, dialog.Selected+5))
		return m, nil
	case "enter":
		query := strings.TrimSpace(dialog.Input.Value())
		if query != dialog.Query || dialog.AllTime != dialog.AllShown || dialog.Err != nil {
			return m, m.startChatSearch()
		}
		if dialog.Selected < 0 || dialog.Selected >= len(hits) {
			return m, nil
		}
		return m.openChatSearchHit(hits[dialog.Selected])
	}
	previous := dialog.Input.Value()
	input, cmd := dialog.Input.Update(key)
	dialog.Input = input
	if dialog.Input.Value() == previous {
		return m, cmd
	}
	return m, tea.Batch(cmd, m.scheduleChatSearch())
}

func (m Model) openChatSearchHit(hit model.ChatSearchHit) (tea.Model, tea.Cmd) {
	provider := codexProviderFromSessionSource(hit.Source)
	sessionID := strings.TrimSpace(hit.RawSessionID)
	if sessionID == "" {
		sessionID = strings.TrimSpace(hit.SessionID)
	}
	if provider == "" || sessionID == "" {
		m.status = "This search result has no resumable session."
		return m, nil
	}
	m.closeChatSearch("")
	m.chatSearchJump = chatSearchJumpRequest{
		ProjectPath:  strings.TrimSpace(hit.ProjectPath),
		SessionID:    sessionID,
		Term:         hit.MatchTerm,
		Phrase:       chatSearchJumpPhrase(hit),
		LaterMatches: hit.LaterMatches,
		Deadline:     m.currentTime().Add(chatSearchJumpDeadline),
	}
	next, cmd := m.resumeEmbeddedSession(hit.ProjectPath, provider, sessionID)
	if nm, ok := next.(Model); ok && strings.TrimSpace(nm.status) == "" {
		nm.status = "Opening session at the matching message…"
		return nm, cmd
	}
	return next, cmd
}

// chatSearchJumpPhrase returns the matched word and the words after it, which
// usually identify the message in the rendered transcript.
func chatSearchJumpPhrase(hit model.ChatSearchHit) string {
	text := ""
	started := false
	for _, part := range hit.SnippetParts {
		if part.Match && !started {
			started = true
		}
		if started {
			text += part.Text
		}
	}
	words := strings.Fields(strings.ReplaceAll(text, "…", " "))
	if len(words) > 4 {
		words = words[:4]
	}
	if len(words) < 3 {
		return ""
	}
	return strings.ToLower(strings.Join(words, " "))
}

// applyChatSearchJump runs after an embedded transcript render. It scrolls to
// the line matching the search result, or reports that the match is outside
// the loaded history once the deadline passes.
func (m *Model) applyChatSearchJump(projectPath, rendered string) {
	jump := m.chatSearchJump
	if jump.ProjectPath == "" || jump.ProjectPath != projectPath || strings.TrimSpace(m.codexVisibleProject) != projectPath {
		return
	}
	if snapshot, ok := m.codexCachedSnapshot(projectPath); ok && jump.SessionID != "" && strings.TrimSpace(snapshot.ThreadID) != "" && strings.TrimSpace(snapshot.ThreadID) != jump.SessionID {
		if m.currentTime().After(jump.Deadline) {
			m.chatSearchJump = chatSearchJumpRequest{}
		}
		return
	}
	if line, ok := chatSearchJumpLine(rendered, jump); ok {
		m.codexViewport.SetYOffset(max(0, line-2))
		m.chatSearchJump = chatSearchJumpRequest{}
		m.status = fmt.Sprintf("Jumped to %q in this session", jump.Term)
		return
	}
	if m.currentTime().After(jump.Deadline) {
		m.chatSearchJump = chatSearchJumpRequest{}
		m.status = fmt.Sprintf("Opened the session; %q is in older history that is not loaded in this pane", jump.Term)
	}
}

// chatSearchJumpLine finds the rendered line for a search hit: the line with
// the hit's phrase when it is present, else the line with its term that has
// as many later matching lines as the hit has later matching messages.
func chatSearchJumpLine(rendered string, jump chatSearchJumpRequest) (int, bool) {
	term := strings.ToLower(strings.TrimSpace(jump.Term))
	if term == "" {
		return 0, false
	}
	lines := strings.Split(rendered, "\n")
	type span struct{ start, line int }
	var joined strings.Builder
	starts := make([]span, 0, len(lines))
	for i, line := range lines {
		text := strings.ToLower(strings.Join(strings.Fields(ansi.Strip(line)), " "))
		if text == "" {
			continue
		}
		if joined.Len() > 0 {
			joined.WriteByte(' ')
		}
		starts = append(starts, span{joined.Len(), i})
		joined.WriteString(text)
	}
	text := joined.String()
	lineAt := func(offset int) int {
		line := 0
		for _, s := range starts {
			if s.start > offset {
				break
			}
			line = s.line
		}
		return line
	}
	if jump.Phrase != "" {
		if index := strings.LastIndex(text, jump.Phrase); index >= 0 {
			return lineAt(index), true
		}
	}
	occurrences := []int{}
	for from := 0; from < len(text); {
		index := strings.Index(text[from:], term)
		if index < 0 {
			break
		}
		at := from + index
		if at == 0 || !chatSearchWordRune(lastRune(text[:at])) || chatSearchNeedsSubstringJump(term) {
			if line := lineAt(at); len(occurrences) == 0 || occurrences[len(occurrences)-1] != line {
				occurrences = append(occurrences, line)
			}
		}
		from = at + len(term)
	}
	if len(occurrences) == 0 {
		return 0, false
	}
	pick := len(occurrences) - 1 - jump.LaterMatches
	if pick < 0 {
		pick = 0
	}
	return occurrences[pick], true
}

func lastRune(text string) rune {
	runes := []rune(text)
	if len(runes) == 0 {
		return 0
	}
	return runes[len(runes)-1]
}

func chatSearchWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func chatSearchNeedsSubstringJump(term string) bool {
	for _, r := range term {
		if unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul, unicode.Thai) {
			return true
		}
	}
	return false
}

func (m Model) renderChatSearch(body string) string {
	dialog := m.chatSearch
	if dialog == nil || m.width <= 0 || m.height <= 0 {
		return body
	}
	width := min(m.width, chatSearchMaxPanelWidth)
	inner := max(24, width-6)
	input := dialog.Input
	input.Width = max(18, inner-2)

	scope := "last 14 days"
	if dialog.AllTime {
		scope = "all sessions"
	}
	lines := []string{
		commandPaletteTitleStyle.Render("Search chats") + detailMutedStyle.Render("  ·  "+scope),
		lipgloss.NewStyle().Width(inner).Render("› " + input.View()),
		chatSearchStatusLine(dialog, inner),
		"",
	}
	hits := dialog.Response.Hits
	available := max(4, m.height-14)
	rowsPerHit := 2
	visible := max(1, available/rowsPerHit)
	offset := max(0, dialog.Selected-visible+1)
	now := m.currentTime()
	for i := offset; i < len(hits) && i < offset+visible; i++ {
		lines = append(lines, renderChatSearchHit(hits[i], i == dialog.Selected, inner, now)...)
	}
	if len(hits) > offset+visible {
		lines = append(lines, detailMutedStyle.Render(fmt.Sprintf("  … %d more", len(hits)-offset-visible)))
	}
	lines = append(lines, "",
		renderDialogAction("Enter", "open at message", commitActionKeyStyle, commitActionTextStyle)+"   "+
			renderDialogAction("Tab", "14 days / all", navigateActionKeyStyle, navigateActionTextStyle)+"   "+
			renderDialogAction("Esc", "close", cancelActionKeyStyle, cancelActionTextStyle))
	panel := renderDialogPanel(width, inner, strings.Join(lines, "\n"))
	return overlayBlock(body, panel, m.width, m.height, max(0, (m.width-width)/2), max(0, (m.height-lipgloss.Height(panel))/4))
}

func chatSearchStatusLine(dialog *chatSearchDialogState, width int) string {
	index := dialog.Response.Index
	coverage := ""
	if index.KnownSessions > 0 {
		coverage = fmt.Sprintf("%d sessions indexed", index.IndexedSessions)
		if index.PendingSessions > 0 {
			coverage += fmt.Sprintf(", %d still indexing (results may be incomplete)", index.PendingSessions)
		}
	}
	var text string
	style := detailMutedStyle
	switch {
	case dialog.Err != nil:
		style = detailDangerStyle
		text = "Search failed: " + dialog.Err.Error()
	case dialog.Searching:
		text = "Searching…"
	case strings.TrimSpace(dialog.Input.Value()) == "":
		text = "Type words; all must appear in one message. Quote a phrase with \"…\"."
	case dialog.Query == "":
		text = "Searching…"
	case len(dialog.Response.Hits) == 0:
		text = "No messages match."
		if !dialog.AllShown {
			text += " Tab searches all sessions."
		}
	default:
		text = fmt.Sprintf("%d matching messages, newest first", len(dialog.Response.Hits))
		if dialog.Response.Truncated {
			text = fmt.Sprintf("Newest %d matching messages", len(dialog.Response.Hits))
		}
	}
	if coverage != "" && dialog.Err == nil {
		text += " · " + coverage
	}
	return style.Render(truncateText(text, width))
}

func renderChatSearchHit(hit model.ChatSearchHit, selected bool, width int, now time.Time) []string {
	where := hit.ProjectName
	switch {
	case hit.AgentTaskTitle != "":
		where = "task: " + hit.AgentTaskTitle
	case hit.WorktreeRootPath != "":
		if root := filepath.Base(hit.WorktreeRootPath); !strings.HasPrefix(hit.ProjectName, root) {
			where = root + " › " + hit.ProjectName
		}
	}
	sessionID := hit.RawSessionID
	if sessionID == "" {
		sessionID = hit.SessionID
	}
	if len(sessionID) > 8 {
		sessionID = sessionID[:8]
	}
	who := "agent"
	if hit.Role == "user" {
		who = "you"
	}
	header := fmt.Sprintf("%s  %s · %s · %s", chatSearchAge(now, hit.At), where, chatSearchProviderLabel(hit.Source), sessionID)
	if hit.SessionMatchCount > 1 {
		header += fmt.Sprintf(" · %d matches", hit.SessionMatchCount)
	}
	marker := "  "
	headerStyle := detailValueStyle
	if selected {
		marker = "▸ "
		headerStyle = dialogSelectedRowStyle
	}
	var snippet strings.Builder
	snippet.WriteString(detailMutedStyle.Render(who + ": "))
	remaining := max(8, width-4-len(who)-2)
	for _, part := range hit.SnippetParts {
		if remaining <= 0 {
			break
		}
		text := part.Text
		if ansi.StringWidth(text) > remaining {
			text = truncateText(text, remaining)
		}
		remaining -= ansi.StringWidth(text)
		if part.Match {
			snippet.WriteString(detailAttentionValueStyle.Render(text))
		} else {
			snippet.WriteString(detailMutedStyle.Render(text))
		}
	}
	return []string{
		headerStyle.Render(truncateText(marker+header, width)),
		"    " + snippet.String(),
	}
}

func chatSearchProviderLabel(source model.SessionSource) string {
	switch model.NormalizeSessionSource(source) {
	case model.SessionSourceClaudeCode:
		return "Claude Code"
	case model.SessionSourceCodex:
		return "Codex"
	case model.SessionSourceOpenCode:
		return "OpenCode"
	case model.SessionSourceLCAgent:
		return "LCAgent"
	default:
		return string(source)
	}
}

func chatSearchAge(now, at time.Time) string {
	if at.IsZero() {
		return "      "
	}
	age := now.Sub(at)
	switch {
	case age < time.Minute:
		return "now"
	case age < time.Hour:
		return fmt.Sprintf("%dm ago", int(age.Minutes()))
	case age < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(age.Hours()))
	case age < 14*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(age.Hours()/24))
	default:
		return at.Local().Format("2006-01-02")
	}
}
