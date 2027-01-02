package tui

import (
	"context"
	"fmt"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"lcroom/internal/browserctl"
	"lcroom/internal/codexapp"
	"lcroom/internal/model"
	"lcroom/internal/uisurface"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type humanBlocksPoll struct{}
type humanBlocksLoaded struct {
	blocks    []model.HumanBlock
	decisions int
	err       error
}
type humanBlockActionDone struct{ err error }

func snapshotHumanBlock(project string, s codexapp.Snapshot, now time.Time) (model.HumanBlock, bool) {
	b := model.HumanBlock{Project: project, Provider: string(embeddedProvider(s)), SessionID: s.ThreadID, ControlKey: s.ControlSessionKey, Key: firstNonEmptyTrimmed(s.ControlSessionKey, s.ThreadID), Since: now}
	switch {
	case s.PendingApproval != nil:
		b.Request = "approval:" + s.PendingApproval.TurnID + ":" + s.PendingApproval.ID
		b.Message = s.PendingApproval.Summary()
	case s.PendingToolInput != nil:
		b.Request = "input:" + s.PendingToolInput.TurnID + ":" + s.PendingToolInput.ID
		b.Message = s.PendingToolInput.Summary()
	case s.PendingElicitation != nil:
		b.Request = "elicitation:" + s.PendingElicitation.TurnID + ":" + s.PendingElicitation.ID
		b.Message = s.PendingElicitation.Summary()
		b.URL = s.PendingElicitation.URL
	default:
		state, ok := browserAttentionFromSnapshot(s)
		if !ok {
			return b, false
		}
		b.Message = firstNonEmptyTrimmed(state.AttentionMessage, state.Activity.Summary())
		b.Request = "browser:" + b.Message
		b.Key = firstNonEmptyTrimmed(s.ManagedBrowserSessionKey, b.Key)
		b.URL = state.OpenURL
		if !state.Activity.LastEventAt.IsZero() {
			b.Since = state.Activity.LastEventAt
		}
	}
	b.URL = model.HandoffURL(b.URL)
	return b, b.Key != "" && !s.Closed
}

func (m Model) pollHumanBlocks() tea.Cmd {
	if m.svc == nil || m.svc.Store() == nil {
		return nil
	}
	st := m.svc.Store()
	ctx := m.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	current := []model.HumanBlock{}
	live := map[string]string{}
	liveTurn := map[string]time.Time{}

	if prompt := m.externalControlConfirmation; prompt != nil {
		op := prompt.operation
		current = append(current, model.HumanBlock{Project: op.ProjectPath, Provider: op.Provider, Key: op.SessionKey, ControlKey: op.SessionKey, Request: "control:" + op.ID, Message: "Review " + string(op.Capability) + " in the LCR confirmation dialog (ctrl+g)", Since: op.UpdatedAt})
	}

	for project, s := range m.codexSnapshots {
		if s.Started && !s.Closed && s.ThreadID != "" {
			live[project] = s.ThreadID
			liveTurn[project] = s.LatestTurnStartedAt
		}
		for {
			b, ok := snapshotHumanBlock(project, s, time.Now())
			if !ok {
				break
			}
			current = append(current, b)
			// Providers can ask for distinct approvals and structured answers on
			// the same turn. Keep each outstanding request in the durable queue.
			if s.PendingApproval != nil {
				s.PendingApproval = nil
				continue
			}
			if s.PendingToolInput != nil {
				s.PendingToolInput = nil
				continue
			}
			break
		}
	}
	return func() tea.Msg {
		for _, b := range current {
			if strings.HasPrefix(b.Request, "control:") {
				var err error
				b.SessionID, err = st.ResolveEngineerSession(ctx, b.Project, model.SessionSource(b.Provider), b.Key)
				if err != nil {
					return humanBlocksLoaded{err: err}
				}
			}
			if err := st.RecordHumanBlock(ctx, b); err != nil {
				return humanBlocksLoaded{err: err}
			}
		}
		if err := st.ReconcileControlHumanBlocks(ctx); err != nil {
			return humanBlocksLoaded{err: err}
		}
		blocks, err := st.HumanBlocks(ctx)
		if err != nil {
			return humanBlocksLoaded{err: err}
		}
		pending := blocks[:0]
		for _, b := range blocks {
			if b.CardID == "" && !strings.HasPrefix(b.Request, "control:") && b.SessionID != "" && live[b.Project] == b.SessionID && (!strings.HasPrefix(b.Request, "browser:") || liveTurn[b.Project].After(b.Since)) {
				// A browser handoff is settled once the requesting session has
				// moved on to a later turn (the operator replied after acting)
				// and no longer reports the same request.
				found := false
				for _, v := range current {
					if v.Project == b.Project && v.Key == b.Key && v.Request == b.Request {
						found = true
						break
					}
				}
				if !found {
					if err := st.ResolveHumanBlock(ctx, b.ID); err != nil {
						return humanBlocksLoaded{err: err}
					}
					continue
				}
			}
			pending = append(pending, b)
		}
		result := humanBlocksLoaded{blocks: pending}
		if m.mobileServerStatus.DeskURL != "" {
			paths := uisurface.CardPaths(uisurface.VisibleProjects(m.allProjects, m.svc.Config().ExcludeProjectPatterns, m.privacyMode))
			cards, err := st.OpenOwnerCards(ctx, paths)
			result.decisions, result.err = len(cards), err
		}
		return result
	}
}
func (m Model) humanBlockCommand(args string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(args)
	if len(fields) == 0 {
		if blocks := m.visibleHumanBlocks(); len(blocks) > 0 {
			m.reviewHumanBlock = blocks[0].ID
		} else {
			m.status = "No pending human blocks."
		}
		return m, nil
	}
	if len(fields) != 2 || fields[0] != "resolve" {
		m.status = "Usage: /blocks [resolve ID]"
		return m, nil
	}
	id, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil || id <= 0 {
		m.status = "Enter the numeric block ID."
		return m, nil
	}
	return m, func() tea.Msg {
		return humanBlockActionDone{m.svc.Store().ResolveHumanBlock(m.ctx, id)}
	}
}

func (m Model) visibleHumanBlocks() []model.HumanBlock {
	if !m.privacyMode {
		return m.humanBlocks
	}
	visible := make([]model.HumanBlock, 0, len(m.humanBlocks))
	for _, b := range m.humanBlocks {
		if task, ok := m.agentTaskForProjectPath(b.Project); ok {
			if !task.CategoryPrivate && !m.demoRecordingProjectPrivate(task.OriginProjectPath) {
				visible = append(visible, b)
			}
			continue
		}
		if _, known := m.projectSummaryByPathAllProjects(b.Project); known && !m.demoRecordingProjectPrivate(b.Project) {
			visible = append(visible, b)
		}
	}
	return visible
}

// Inlay attention in the existing horizontal rule. Pane sizes, mouse
// coordinates and transcript selection stay fixed as notices come and go.
func (m Model) withAttentionBorder(pane string, width int) string {
	border, content, ok := strings.Cut(pane, "\n")
	if !ok || width < 8 {
		return pane
	}
	notice := m.attentionLine(width - 4)
	if notice == "" {
		return pane
	}
	end := 4 + lipgloss.Width(notice)
	return ansi.Cut(border, 0, 2) + " " + notice + " " + ansi.Cut(border, end, width) + "\n" + content
}

func (m Model) attentionLine(width int) string {
	var full, compact []string
	if m.deskDecisions > 0 {
		full = append(full, fmt.Sprintf("alt+d · Decisions (%d)", m.deskDecisions))
		compact = append(compact, fmt.Sprintf("alt+d %d", m.deskDecisions))
	}
	pending := m.externalControlReviewWaiting()
	if pending {
		full = append(full, "ctrl+g · Agent request waiting")
		compact = append(compact, "ctrl+g")
	}
	blocks := m.visibleHumanBlocks()
	if len(blocks) > 0 {
		// A pending confirmation can also have its own persisted block.
		if len(blocks) != 1 || !pending || blocks[0].Request != "control:"+m.externalControlConfirmation.operation.ID {
			full = append(full, fmt.Sprintf("alt+w · Needs action (%d)", len(blocks)))
			compact = append(compact, fmt.Sprintf("alt+w %d", len(blocks)))
		}
	}
	if len(full) == 0 {
		return ""
	}
	line := strings.Join(full, "   ")
	if lipgloss.Width(line) > width {
		line = strings.Join(compact, "  ")
	}
	if len(blocks) > 0 && !strings.HasPrefix(blocks[0].Request, "control:") && lipgloss.Width(line)+12 <= width {
		line += "  ·  " + filepath.Base(blocks[0].Project) + " · " + singleLineStatusText(blocks[0].Message)
	}
	return renderFooterAlert(ansi.Truncate(line, width, "…"))
}

// This review is driven by the persisted queue. Provider prompts can disappear
// while the operator is reading another project's transcript.
func (m Model) renderHumanBlockAttention(body string) string {
	blocks := m.visibleHumanBlocks()
	if len(blocks) == 0 || m.width <= 0 || m.height <= 0 {
		return body
	}
	for i, b := range blocks {
		if b.ID != m.reviewHumanBlock {
			continue
		}
		width := min(m.width, 84)
		inner := max(1, width-6)
		lines := []string{detailSectionStyle.Render(fmt.Sprintf("Needs action · %d of %d", i+1, len(blocks))), detailField("Project", singleLineStatusText(b.Project)), detailField("Requested", formatBrowserAttentionRequestedAt(m.currentTime(), b.Since))}
		lines = append(lines, renderWrappedDialogTextLines(detailValueStyle, inner, b.Message)...)
		if b.URL != "" {
			lines = append(lines, detailField("Page", truncateText(b.URL, inner)))
		}
		if b.CardID != "" {
			lines = append(lines, "", renderDialogAction("Enter", "open sign-in card on the desk", commitActionKeyStyle, commitActionTextStyle))
			if len(blocks) > 1 {
				lines = append(lines, renderDialogAction("Tab", "next request", navigateActionKeyStyle, navigateActionTextStyle))
			}
			lines = append(lines, renderDialogAction("Esc", "back", cancelActionKeyStyle, cancelActionTextStyle))
			panel := renderDialogPanel(width, inner, strings.Join(lines, "\n"))
			return overlayBlock(body, panel, m.width, m.height, max(0, (m.width-width)/2), max(0, (m.height-lipgloss.Height(panel))/2))
		}
		action := "open requesting session"
		if strings.HasPrefix(b.Request, "control:") {
			action = "review approval"
		}
		if strings.HasPrefix(b.Request, "browser:") {
			if m.humanBlockSessionOpen(b) || b.URL == "" {
				action = "show managed browser"
			} else {
				action = "open saved page in default browser"
			}
		}
		lines = append(lines, "", renderDialogAction("Enter", action, commitActionKeyStyle, commitActionTextStyle))
		if strings.HasPrefix(b.Request, "browser:") && m.humanBlockSessionOpen(b) {
			lines = append(lines, renderDialogAction("s", "jump to requesting chat", navigateActionKeyStyle, navigateActionTextStyle))
			if !embeddedSessionBlocksProviderSwitch(m.codexSnapshots[b.Project]) {
				lines = append(lines, renderDialogAction("d", "draft “Done” in chat · Enter to send", navigateActionKeyStyle, navigateActionTextStyle))
			}
		}
		if b.URL != "" && (m.humanBlockSessionOpen(b) || !strings.HasPrefix(b.Request, "browser:")) {
			lines = append(lines, renderDialogAction("u", "open saved page in default browser", navigateActionKeyStyle, navigateActionTextStyle))
		}
		if strings.HasPrefix(b.Request, "browser:") && !m.humanBlockSessionOpen(b) && b.Key != "" && b.SessionID != "" {
			lines = append(lines, renderDialogAction("o", "show original managed browser", navigateActionKeyStyle, navigateActionTextStyle))
		}
		if len(blocks) > 1 {
			lines = append(lines, renderDialogAction("Tab", "next request", navigateActionKeyStyle, navigateActionTextStyle))
		}
		lines = append(lines, renderDialogAction("r", "mark resolved", pushActionKeyStyle, pushActionTextStyle), renderDialogAction("Esc", "back", cancelActionKeyStyle, cancelActionTextStyle))
		panel := renderDialogPanel(width, inner, strings.Join(lines, "\n"))
		return overlayBlock(body, panel, m.width, m.height, max(0, (m.width-width)/2), max(0, (m.height-lipgloss.Height(panel))/2))
	}
	return body
}
func (m Model) updateHumanBlockAttention(key tea.KeyMsg) (tea.Model, tea.Cmd, bool) {
	blocks := m.visibleHumanBlocks()
	if len(blocks) == 0 {
		return m, nil, false
	}
	if m.reviewHumanBlock == 0 {
		m.reviewHumanBlock = blocks[0].ID
		return m, nil, true
	}
	for i, b := range blocks {
		if b.ID != m.reviewHumanBlock {
			continue
		}
		if b.CardID != "" {
			switch key.String() {
			case "enter", "o":
				m.reviewHumanBlock = 0
				if desk := m.mobileServerStatus.DeskURL; desk != "" {
					return m, m.openBrowserURLCmd(desk+"#"+b.CardID, "open sign-in card", "Use Open browser on the sign-in card"), true
				}
				m.status = "Decision desk unavailable. " + m.mobileServerStatus.Error
				return m, nil, true
			case "esc", "q", "tab", "right", "shift+tab", "left":
			default:
				return m, nil, true
			}
		}
		switch key.String() {
		case "esc", "q":
			m.reviewHumanBlock = 0
		case "tab", "right":
			m.reviewHumanBlock = blocks[(i+1)%len(blocks)].ID
		case "shift+tab", "left":
			m.reviewHumanBlock = blocks[(i+len(blocks)-1)%len(blocks)].ID
		case "r":
			if m.resolvingHumanBlock == 0 {
				m.resolvingHumanBlock = b.ID
				next, cmd := m.humanBlockCommand(fmt.Sprintf("resolve %d", b.ID))
				return next, cmd, true
			}
		case "u":
			if b.URL != "" {
				m.reviewHumanBlock = 0
				return m, openHumanBlockPage(b), true
			}
		case "s", "d":
			if !strings.HasPrefix(b.Request, "browser:") {
				return m, nil, true
			}
			m.reviewHumanBlock = 0
			next, cmd := m.focusBrowserRequester(b, key.String() == "d")
			return next, cmd, true
		case "enter", "o":
			if key.String() == "o" && !strings.HasPrefix(b.Request, "browser:") {
				return m, nil, true
			}
			m.reviewHumanBlock = 0
			if n := m.browserAttention; n != nil && n.revealFailed() && n.ManagedBrowserSessionKey == b.Key && n.ProjectPath == b.Project && strings.HasPrefix(b.Request, "browser:") && key.String() == "enter" && m.humanBlockSessionLive(b) {
				n.Reviewing = true
				return m, nil, true
			}
			if strings.HasPrefix(b.Request, "control:") && m.externalControlConfirmation != nil && "control:"+m.externalControlConfirmation.operation.ID == b.Request {
				next, cmd := m.openExternalControlConfirmationReview()
				return next, cmd, true
			}
			// Sign-in pages only work inside the managed browser profile, so the
			// default browser is reserved for requests whose session has ended.
			if key.String() == "enter" && strings.HasPrefix(b.Request, "browser:") && b.URL != "" && !m.humanBlockSessionOpen(b) {
				return m, openHumanBlockPage(b), true
			}
			if strings.HasPrefix(b.Request, "browser:") && b.Key != "" && b.SessionID != "" {
				a := browserctl.SessionActivity{State: browserctl.SessionActivityStateWaitingForUser, AttentionMessage: b.Message, LastEventAt: b.Since}
				var focus tea.Cmd
				status := "Finish the browser request, then return to alt+w."
				if m.humanBlockSessionOpen(b) {
					m, focus = m.focusBrowserRequester(b, false)
					if m.codexVisibleProject == b.Project && m.humanBlockSessionOpen(b) {
						status = "Return here to reply to the requesting engineer."
					}
				}
				next, cmd := m.openManagedBrowserLogin(b.Project, codexapp.Provider(b.Provider), b.SessionID, b.Key, a, b.URL, "Showing managed browser…", status)
				return next, batchCmds(focus, cmd), true
			}
			if strings.HasPrefix(b.Request, "browser:") && b.URL != "" {
				return m, openHumanBlockPage(b), true
			}
			next, cmd := m.resumeEmbeddedSession(b.Project, codexapp.Provider(b.Provider), b.SessionID)
			return next, cmd, true
		case "ctrl+c":
			m.reviewHumanBlock = 0
			return m, nil, true
		}
		return m, nil, true
	}
	return m, nil, false
}

// Never resume a closed thread or put a reply into a replacement conversation.
// Browser activity can already be idle by the time the operator returns.
func (m Model) focusBrowserRequester(b model.HumanBlock, draft bool) (Model, tea.Cmd) {
	unavailable := func() (Model, tea.Cmd) {
		m.status = "Requesting chat unavailable or changed. Check alt+w again."
		return m, nil
	}
	session, ok := m.codexSession(b.Project)
	if !ok || m.codexPendingOpenVisible() || !m.humanBlockSessionOpen(b) || b.Key == "" {
		return unavailable()
	}
	snapshot, ok := session.TrySnapshot()
	if !ok || snapshot.Closed || !snapshot.Started || snapshot.BusyExternal ||
		snapshot.ThreadID != b.SessionID || string(embeddedProvider(snapshot)) != b.Provider ||
		snapshot.ManagedBrowserSessionKey != b.Key || snapshot.LatestTurnStartedAt.After(b.Since) {
		return unavailable()
	}
	if state, waiting := browserAttentionFromSnapshot(snapshot); waiting && b.Request != "browser:"+firstNonEmptyTrimmed(state.AttentionMessage, state.Activity.Summary()) {
		return unavailable()
	}
	var show tea.Cmd
	if m.codexVisibleProject != b.Project {
		next, cmd := m.showCodexProject(b.Project, "")
		m, show = next.(Model), cmd
	} else if m.browserAttention != nil && m.browserAttention.ProjectPath == b.Project {
		m.dismissBrowserAttentionNotification()
	}
	if !m.humanBlockSessionOpen(b) || m.codexSnapshots[b.Project].ManagedBrowserSessionKey != b.Key {
		return unavailable()
	}
	if draft && !embeddedSessionBlocksProviderSwitch(snapshot) && !embeddedSessionBlocksProviderSwitch(m.codexSnapshots[b.Project]) && m.currentCodexDraftFor(b.Project).Empty() {
		m.restoreCodexDraft(b.Project, codexDraft{Text: "Done"})
	}
	focus := m.focusEmbeddedCodexMain("Reply to the browser request here.")
	return m, batchCmds(show, focus)
}

// humanBlockSessionOpen reports whether the requesting session is still running,
// whether or not it still shows the browser request.
func (m Model) humanBlockSessionOpen(b model.HumanBlock) bool {
	s, ok := m.codexSnapshots[b.Project]
	return ok && s.Started && !s.Closed && b.SessionID != "" && s.ThreadID == b.SessionID && string(embeddedProvider(s)) == b.Provider
}

func (m Model) humanBlockSessionLive(b model.HumanBlock) bool {
	s, ok := m.codexSnapshots[b.Project]
	if !ok || !s.Started || s.Closed || b.SessionID == "" || s.ThreadID != b.SessionID || string(embeddedProvider(s)) != b.Provider || s.ManagedBrowserSessionKey != b.Key {
		return false
	}
	state, waiting := browserAttentionFromSnapshot(s)
	return waiting && b.Request == "browser:"+firstNonEmptyTrimmed(state.AttentionMessage, state.Activity.Summary()) && (b.URL == "" || model.HandoffURL(state.OpenURL) == b.URL)

}

func openHumanBlockPage(b model.HumanBlock) tea.Cmd {
	return func() tea.Msg {
		target := firstNonEmptyTrimmed(b.PageURL, b.URL)
		if model.HandoffURL(target) == "" {
			return browserOpenMsg{projectPath: b.Project, err: fmt.Errorf("no web page saved for request #%d", b.ID)}
		}
		return browserOpenMsg{projectPath: b.Project, err: openRuntimeURLInBrowser(target), status: "Opened saved handoff page."}
	}
}
