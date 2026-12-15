package boss

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"lcroom/internal/agentcontext"
	"lcroom/internal/bossrun"
	"lcroom/internal/control"
	"lcroom/internal/inputcomposer"
	"lcroom/internal/model"
	"lcroom/internal/service"
	"lcroom/internal/slashcmd"
	"lcroom/internal/terminalmd"
	"lcroom/internal/uistyle"
	"lcroom/internal/viewportnav"

	"github.com/atotto/clipboard"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const (
	defaultBossWidth             = 112
	defaultBossHeight            = 32
	summaryFlashDuration         = time.Second
	maxOperationalNotices        = 8
	transientEngineerActivityTTL = 2 * time.Minute
	bossPromptChatHistoryLimit   = 18
)

type bossTranscriptTab string

const (
	bossTranscriptTabChat bossTranscriptTab = "chat"
	bossTranscriptTabFlow bossTranscriptTab = "flow"
)

type Model struct {
	ctx       context.Context
	svc       *service.Service
	assistant *Assistant
	embedded  bool
	chatOnly  bool
	helpChat  bool

	slashEnabled          bool
	transcriptTabsEnabled bool
	simpleCoreInput       bool

	width  int
	height int

	input               textarea.Model
	inputCopyDialog     *inputcomposer.CopyDialogState
	inputSelection      *inputcomposer.SelectionState
	openTargetPicker    *bossOpenTargetPickerState
	chatViewport        viewport.Model
	chatSelection       bossTextSelection
	transcriptTab       bossTranscriptTab
	messages            []ChatMessage
	bossSlashSelected   int
	pendingControl      *ControlProposal
	controlScrollOffset int
	controlPreflight    func(control.Invocation) error
	pendingGoal         *bossrun.GoalProposal

	sessionStore  *bossSessionStore
	sessionID     string
	sessionTitle  string
	sessionLoaded bool
	sessionErr    error

	sessionPickerVisible  bool
	sessionPickerLoading  bool
	sessionPickerSessions []bossChatSession
	sessionPickerSelected int
	sessionPickerErr      error

	snapshot            StateSnapshot
	viewContext         ViewContext
	operationalNotices  []ViewSystemNotice
	transientActivities []ViewEngineerActivity
	deskEvents          []bossDeskEvent
	attentionHotkeys    []AttentionItem
	stateLoaded         bool
	stateErr            error
	sending             bool
	status              string
	spinnerFrame        int
	nowFn               func() time.Time
	assistantStartedAt  time.Time
	assistantCancel     context.CancelFunc

	assistantStreamID      int
	streamingAssistantText string
	streamingToolCalls     []string
	engineerLogVisible     bool
	engineerLogViewport    viewport.Model
	haveLastAssistantTime  bool
	lastAssistantTime      time.Duration
	haveLastAssistantUsage bool
	lastAssistantUsage     model.LLMUsage
	lastAssistantModel     string
	haveLastContextReport  bool
	lastContextReport      bossContextReport

	summaryFlashUntil map[string]time.Time
}

type StateLoadedMsg struct {
	snapshot StateSnapshot
	err      error
}

type HostNoticeMsg struct {
	Content        string
	AnnounceInChat bool
	Handoff        *HandoffHighlight
}

type AssistantReplyMsg struct {
	response       AssistantResponse
	err            error
	snapshot       StateSnapshot
	stateErr       error
	stateRefreshed bool
}

type assistantStreamStartedMsg struct {
	streamID int
	events   <-chan assistantStreamEnvelope
}

type assistantStreamEnvelope struct {
	event          AssistantStreamEvent
	response       AssistantResponse
	err            error
	snapshot       StateSnapshot
	stateErr       error
	stateRefreshed bool
	done           bool
}

type assistantStreamMsg struct {
	streamID int
	events   <-chan assistantStreamEnvelope
	envelope assistantStreamEnvelope
}

type bossSessionLoadedMsg struct {
	session  bossChatSession
	messages []ChatMessage
	created  bool
	prompt   string
	err      error
}

type bossSessionSavedMsg struct {
	err error
}

type bossSessionsListedMsg struct {
	sessions []bossChatSession
	err      error
}

type TickMsg time.Time

type ExitMsg struct{}

type AttentionItemKind string

const (
	AttentionItemProject   AttentionItemKind = "project"
	AttentionItemAgentTask AttentionItemKind = "agent_task"
)

type AttentionItem struct {
	Kind        AttentionItemKind
	ProjectPath string
	TaskID      string
}

type bossLayout struct {
	width             int
	height            int
	topHeight         int
	bottomHeight      int
	middleGapHeight   int
	chatWidth         int
	sidebarWidth      int
	chatInnerWidth    int
	transcriptHeight  int
	inputHeight       int
	inputEditorHeight int
	slashHeight       int
}

func New(ctx context.Context, svc *service.Service) Model {
	return newModel(ctx, svc, false)
}

func NewEmbedded(ctx context.Context, svc *service.Service) Model {
	return newModel(ctx, svc, true)
}

func NewEmbeddedWithViewContext(ctx context.Context, svc *service.Service, view ViewContext) Model {
	m := newModel(ctx, svc, true)
	m = m.WithViewContext(view)
	return m
}

func NewEmbeddedHelp(ctx context.Context, svc *service.Service) Model {
	return NewEmbeddedHelpWithViewContext(ctx, svc, ViewContext{})
}

func NewEmbeddedHelpWithViewContext(ctx context.Context, svc *service.Service, view ViewContext) Model {
	m := newModelWithSessionDir(ctx, svc, true, helpChatSessionsDirName)
	m.chatOnly = true
	m.helpChat = true
	m.slashEnabled = false
	m.transcriptTabsEnabled = false
	m.simpleCoreInput = true
	m.input.SetPromptFunc(2, func(line int) string {
		if line == 0 {
			return "> "
		}
		return "  "
	})
	m = m.WithViewContext(view)
	m.syncLayout(true)
	return m
}

func newModel(ctx context.Context, svc *service.Service, embedded bool) Model {
	return newModelWithSessionDir(ctx, svc, embedded, bossSessionsDirName)
}

func newModelWithSessionDir(ctx context.Context, svc *service.Service, embedded bool, sessionDirName string) Model {
	input := textarea.New()
	input.Prompt = "> "
	input.SetPromptFunc(2, func(line int) string {
		if line == 0 {
			return "> "
		}
		return "| "
	})
	input.Placeholder = ""
	input.CharLimit = 6000
	input.ShowLineNumbers = false
	input.SetWidth(72)
	input.SetHeight(3)
	styleBossTextarea(&input)
	input.Focus()

	assistant := NewAssistant(svc)
	sessionStore := newBossSessionStoreForServiceNamed(svc, sessionDirName)
	m := Model{
		ctx:                   ctx,
		svc:                   svc,
		assistant:             assistant,
		embedded:              embedded,
		slashEnabled:          true,
		transcriptTabsEnabled: true,
		input:                 input,
		chatViewport:          viewport.New(0, 0),
		engineerLogViewport:   viewport.New(0, 0),
		status:                assistant.Label(),
		sessionStore:          sessionStore,
		sessionLoaded:         sessionStore == nil,
		nowFn:                 time.Now,
	}
	m.syncLayout(true)
	return m
}

func IsMessage(msg tea.Msg) bool {
	switch msg.(type) {
	case StateLoadedMsg, HostNoticeMsg, AssistantReplyMsg, assistantStreamStartedMsg, assistantStreamMsg, TickMsg, ExitMsg, bossSessionLoadedMsg, bossSessionSavedMsg, bossSessionsListedMsg, bossSkillsInventoryMsg, ControlInvocationResultMsg, GoalRunResultMsg, bossOpenTargetOpenedMsg:
		return true
	default:
		return false
	}
}

func IsBackgroundMessage(msg tea.Msg) bool {
	switch msg.(type) {
	case StateLoadedMsg, AssistantReplyMsg, assistantStreamStartedMsg, assistantStreamMsg, bossSessionLoadedMsg, bossSessionSavedMsg, bossSessionsListedMsg, bossSkillsInventoryMsg, ControlInvocationResultMsg, GoalRunResultMsg, bossOpenTargetOpenedMsg:
		return true
	default:
		return false
	}
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.loadStateCmd(), bossTickCmd(), tea.EnableMouseCellMotion}
	if m.hasPersistentSessions() {
		cmds = append(cmds, m.loadLatestBossSessionCmd())
	}
	return tea.Batch(cmds...)
}

func (m Model) ActivateCmd() tea.Cmd {
	return tea.Batch(m.loadStateCmd(), bossTickCmd(), tea.EnableMouseCellMotion)
}

func (m Model) RefreshCmd() tea.Cmd {
	return m.loadStateCmd()
}

func (m Model) WithViewContext(view ViewContext) Model {
	m.viewContext = view
	return m
}

// WithControlPreflight installs the host's live-session check. It runs in the
// assistant command after repository inspection and before showing confirmation.
func (m Model) WithControlPreflight(check func(control.Invocation) error) Model {
	m.controlPreflight = check
	return m
}

func (m Model) preflightAssistantControl(response AssistantResponse, err error) (AssistantResponse, error) {
	if err == nil && response.ControlInvocation != nil && m.controlPreflight != nil {
		err = m.controlPreflight(*response.ControlInvocation)
		if err != nil {
			response.ControlInvocation = nil
			err = wrapControlProposalError(err)
		}
	}
	return response, err
}

// ReloadAssistant rebuilds the inference clients from the service's current
// settings while preserving this model's transcript and session state.
func (m Model) ReloadAssistant() Model {
	m.assistant = NewAssistant(m.svc)
	if !m.sending {
		m.status = m.assistant.Label()
	}
	return m
}

func (m Model) WithChatOnly(chatOnly bool) Model {
	m.chatOnly = chatOnly
	return m
}

func (m Model) HostNoticesReady() bool {
	return !m.hasPersistentSessions() || m.sessionLoaded
}

func (m Model) OperationalNotices() []ViewSystemNotice {
	return append([]ViewSystemNotice(nil), m.operationalNotices...)
}

func (m Model) assistantViewContext() ViewContext {
	view := m.viewContext
	view.EngineerActivities = m.assistantEngineerActivities()
	if len(m.operationalNotices) == 0 {
		return view
	}
	view.SystemNotices = append(append([]ViewSystemNotice(nil), view.SystemNotices...), m.operationalNotices...)
	return view
}

func (m Model) assistantEngineerActivities() []ViewEngineerActivity {
	out := append([]ViewEngineerActivity(nil), m.viewContext.EngineerActivities...)
	seen := map[string]bool{}
	for _, activity := range out {
		if key := viewEngineerActivityKey(activity); key != "" {
			seen[key] = true
		}
	}
	now := m.now()
	for _, activity := range m.transientActivities {
		if !activity.Active || transientEngineerActivityExpired(activity, now) {
			continue
		}
		key := viewEngineerActivityKey(activity)
		if key == "" || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, activity)
	}
	return out
}

func (m Model) recordOperationalNotice(code, severity, summary string) Model {
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return m
	}
	code = strings.TrimSpace(code)
	if code == "" {
		code = "host_update"
	}
	severity = strings.TrimSpace(severity)
	if severity == "" {
		severity = "notice"
	}
	notice := ViewSystemNotice{
		Code:     code,
		Severity: severity,
		Summary:  summary,
	}
	if len(m.operationalNotices) > 0 {
		last := m.operationalNotices[len(m.operationalNotices)-1]
		if last.Code == notice.Code && last.Severity == notice.Severity && last.Summary == notice.Summary {
			return m
		}
	}
	m.operationalNotices = append(m.operationalNotices, notice)
	if len(m.operationalNotices) > maxOperationalNotices {
		m.operationalNotices = append([]ViewSystemNotice(nil), m.operationalNotices[len(m.operationalNotices)-maxOperationalNotices:]...)
	}
	return m
}

func (m Model) recordTransientEngineerActivity(activity ViewEngineerActivity) Model {
	if !activity.Active {
		return m
	}
	if strings.TrimSpace(activity.Title) == "" && strings.TrimSpace(activity.ProjectPath) == "" && strings.TrimSpace(activity.TaskID) == "" {
		return m
	}
	now := m.now()
	if activity.StartedAt.IsZero() {
		activity.StartedAt = now
	}
	if activity.LastEventAt.IsZero() {
		activity.LastEventAt = activity.StartedAt
	}
	if strings.TrimSpace(activity.Status) == "" {
		activity.Status = "working"
	}
	key := viewEngineerActivityKey(activity)
	if key == "" {
		return m
	}
	replaced := false
	for i, existing := range m.transientActivities {
		if viewEngineerActivityKey(existing) == key {
			m.transientActivities[i] = activity
			replaced = true
			break
		}
	}
	if !replaced {
		m.transientActivities = append(m.transientActivities, activity)
	}
	m.pruneTransientEngineerActivities()
	return m
}

func (m *Model) pruneTransientEngineerActivities() {
	if len(m.transientActivities) == 0 {
		return
	}
	now := m.now()
	out := m.transientActivities[:0]
	for _, activity := range m.transientActivities {
		if transientEngineerActivityExpired(activity, now) {
			continue
		}
		out = append(out, activity)
	}
	m.transientActivities = out
}

func transientEngineerActivityExpired(activity ViewEngineerActivity, now time.Time) bool {
	if now.IsZero() {
		return false
	}
	startedAt := activity.StartedAt
	if startedAt.IsZero() {
		startedAt = activity.LastEventAt
	}
	if startedAt.IsZero() {
		return false
	}
	return now.Sub(startedAt) > transientEngineerActivityTTL
}

func (m Model) StatusText() string {
	status := strings.TrimSpace(m.status)
	if status == "" {
		status = "ready"
	}
	if m.sending {
		status = "thinking"
		if strings.TrimSpace(m.streamingAssistantText) != "" {
			status = "answering"
		} else if len(m.streamingToolCalls) > 0 {
			status = strings.TrimSpace(m.streamingToolCalls[len(m.streamingToolCalls)-1])
		}
		status = strings.TrimSpace(status + " " + spinnerDots(m.spinnerFrame))
	}
	return status
}

func (m Model) IsSending() bool {
	return m.sending
}

func (m Model) InputSelectionActive() bool {
	return m.inputSelection != nil
}

func (m Model) UsageText() string {
	parts := make([]string, 0, 3)
	if m.haveLastAssistantUsage {
		if tokens := formatBossLLMUsageTokens(m.lastAssistantUsage); tokens != "" {
			parts = append(parts, "tok "+tokens)
		}
	}
	if usage := m.bossChatUsage(); usage.Running > 0 && len(parts) == 0 {
		parts = append(parts, "tok measuring")
	} else if costUSD, ok := bossEstimatedUsageCostUSD(usage); ok && costUSD > 0 {
		parts = append(parts, "spent "+formatBossEstimatedCostUSD(costUSD))
	} else if m.haveLastAssistantUsage {
		if costUSD, ok := bossEstimatedLLMCostUSD(m.lastAssistantModel, m.lastAssistantUsage); ok && costUSD > 0 {
			parts = append(parts, "last "+formatBossEstimatedCostUSD(costUSD))
		}
	}
	return strings.Join(parts, " | ")
}

func (m Model) ProfileText() string {
	parts := make([]string, 0, 3)
	if m.sending && !m.assistantStartedAt.IsZero() {
		parts = append(parts, "run "+formatBossChatLatency(m.now().Sub(m.assistantStartedAt)))
	} else if m.haveLastAssistantTime {
		parts = append(parts, "last "+formatBossChatLatency(m.lastAssistantTime))
	}
	if m.haveLastAssistantUsage {
		if tokens := formatBossLLMUsageTokens(m.lastAssistantUsage); tokens != "" {
			parts = append(parts, "tok "+tokens)
		}
	} else if usage := m.bossChatUsage(); usage.Running > 0 {
		parts = append(parts, "tok measuring")
	}
	return strings.Join(parts, " | ")
}

func (m Model) ContextText() string {
	report := m.contextReport()
	if report.MessageCount == 0 && report.FlowEventCount == 0 {
		return ""
	}
	mode := agentcontext.NormalizeContextMode(report.ContextMode)
	turns := fmt.Sprintf("%dt", report.VisibleMessages)
	if report.SummaryMessages > 0 {
		turns = fmt.Sprintf("%d+%d/%dt", report.VisibleMessages, report.SummaryMessages, report.TotalMessages)
	} else if report.TotalMessages > report.VisibleMessages {
		turns = fmt.Sprintf("%d/%dt", report.VisibleMessages, report.TotalMessages)
	}
	text := "ctx " + mode + " " + turns
	if report.ApproxChars > 0 {
		text += "/" + uistyle.FormatTokenCount(int64(report.ApproxChars)) + "ch"
	}
	if report.FlowEventCount > 0 {
		text += fmt.Sprintf(" flow%d", report.FlowEventCount)
	}
	return text
}

func (m Model) bossChatUsage() model.LLMSessionUsage {
	if m.svc == nil {
		return model.LLMSessionUsage{}
	}
	return m.svc.BossChatUsage()
}

type bossContextReport struct {
	ContextMode     string
	MessageCount    int
	TotalMessages   int
	VisibleMessages int
	SummaryMessages int
	ApproxChars     int
	FlowEventCount  int
}

func (m Model) contextReport() bossContextReport {
	if m.haveLastContextReport {
		report := m.lastContextReport
		report.FlowEventCount = bossFlowMessageCount(m.messages) + len(m.operationalNotices)
		return report
	}
	chatMessages := conversationalChatMessages(m.messages)
	total := len(chatMessages)
	visible := total
	mode := agentcontext.ContextModeExact
	if visible > bossPromptChatHistoryLimit {
		visible = bossPromptChatHistoryLimit
		mode = agentcontext.ContextModeClipped
	}
	tail := chatMessages
	if len(tail) > visible {
		tail = tail[len(tail)-visible:]
	}
	return bossContextReport{
		ContextMode:     mode,
		MessageCount:    total,
		TotalMessages:   total,
		VisibleMessages: visible,
		ApproxChars:     bossChatMessagesApproxChars(tail),
		FlowEventCount:  bossFlowMessageCount(m.messages) + len(m.operationalNotices),
	}
}

func bossFlowMessageCount(messages []ChatMessage) int {
	count := 0
	for _, message := range messages {
		if chatMessageIsFlow(message) {
			count++
		}
	}
	return count
}

func bossChatMessagesApproxChars(messages []ChatMessage) int {
	return agentcontext.ApproxMessages(messages, func(message ChatMessage) agentcontext.MessageParts {
		return agentcontext.MessageParts{
			Role:    normalizeChatRole(message.Role),
			Content: strings.TrimSpace(message.Content),
		}
	})
}

func (m *Model) recordAssistantUsage(response AssistantResponse) {
	usage := response.Usage
	if usage.InputTokens == 0 &&
		usage.OutputTokens == 0 &&
		usage.TotalTokens == 0 &&
		usage.CachedInputTokens == 0 &&
		usage.ReasoningTokens == 0 &&
		usage.EstimatedCostUSD == 0 {
		return
	}
	m.haveLastAssistantUsage = true
	m.lastAssistantUsage = usage
	m.lastAssistantModel = strings.TrimSpace(response.Model)
}

func (m *Model) recordAssistantContext(response AssistantResponse) {
	ctx := response.PromptContext
	if !ctx.Prepared {
		return
	}
	m.haveLastContextReport = true
	m.lastContextReport = bossContextReport{
		ContextMode:     ctx.ContextMode,
		MessageCount:    ctx.TotalMessages,
		TotalMessages:   ctx.TotalMessages,
		VisibleMessages: ctx.VisibleMessages,
		SummaryMessages: ctx.SummaryMessageCount,
		ApproxChars:     ctx.ApproxChars,
		FlowEventCount:  bossFlowMessageCount(m.messages) + len(m.operationalNotices),
	}
}

func bossEstimatedUsageCostUSD(usage model.LLMSessionUsage) (float64, bool) {
	if usage.Totals.EstimatedCostUSD > 0 {
		return usage.Totals.EstimatedCostUSD, true
	}
	return bossEstimatedLLMCostUSD(usage.Model, usage.Totals)
}

func bossEstimatedLLMCostUSD(modelName string, usage model.LLMUsage) (float64, bool) {
	if usage.EstimatedCostUSD > 0 {
		return usage.EstimatedCostUSD, true
	}
	if usage.InputTokens == 0 && usage.OutputTokens == 0 && usage.TotalTokens == 0 {
		return 0, false
	}
	return model.EstimateLLMCostUSD(modelName, usage)
}

func formatBossLLMUsageTokens(usage model.LLMUsage) string {
	return uistyle.FormatCompactTokenUsage(
		usage.InputTokens,
		usage.OutputTokens,
		usage.CachedInputTokens,
		usage.ReasoningTokens,
		usage.TotalTokens,
		false,
	)
}

func formatBossEstimatedCostUSD(costUSD float64) string {
	switch {
	case costUSD >= 1:
		return fmt.Sprintf("$%.2f", costUSD)
	case costUSD >= 0.01:
		return fmt.Sprintf("$%.3f", costUSD)
	default:
		return fmt.Sprintf("$%.4f", costUSD)
	}
}

func formatBossChatLatency(elapsed time.Duration) string {
	if elapsed < 0 {
		elapsed = 0
	}
	switch {
	case elapsed < time.Second:
		return fmt.Sprintf("%dms", elapsed.Milliseconds())
	case elapsed < 10*time.Second:
		return fmt.Sprintf("%.1fs", elapsed.Seconds())
	case elapsed < time.Minute:
		return fmt.Sprintf("%.0fs", elapsed.Seconds())
	default:
		totalSeconds := int(elapsed.Round(time.Second).Seconds())
		return fmt.Sprintf("%dm%02ds", totalSeconds/60, totalSeconds%60)
	}
}

func (m Model) clearHelpChat(prompt string) (tea.Model, tea.Cmd) {
	if !m.helpChat {
		return m, nil
	}
	m.cancelAssistantRun()
	m.input.Reset()
	m.bossSlashSelected = 0
	m.messages = nil
	m.sessionTitle = ""
	m.pendingControl = nil
	m.pendingGoal = nil
	m.sending = false
	m.assistantStreamID++
	m.streamingAssistantText = ""
	m.streamingToolCalls = nil
	m.assistantStartedAt = time.Time{}
	m.haveLastAssistantTime = false
	m.lastAssistantTime = 0
	m.haveLastAssistantUsage = false
	m.lastAssistantUsage = model.LLMUsage{}
	m.lastAssistantModel = ""
	m.haveLastContextReport = false
	m.lastContextReport = bossContextReport{}
	m.status = "Started a fresh chat"
	m.syncLayout(true)
	if strings.TrimSpace(prompt) != "" && !m.hasPersistentSessions() {
		return m.submitChatMessage(prompt)
	}
	if !m.hasPersistentSessions() {
		return m, nil
	}
	m.sessionLoaded = false
	m.status = "Starting a fresh chat..."
	return m, m.newBossSessionCmd(prompt)
}

type helpChatLocalCommand string

const (
	helpChatCommandNew      helpChatLocalCommand = "new"
	helpChatCommandLog      helpChatLocalCommand = "log"
	helpChatCommandSessions helpChatLocalCommand = "sessions"
)

func parseHelpChatLocalCommand(text string) (helpChatLocalCommand, string, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || !strings.HasPrefix(trimmed, "/") {
		return "", "", false
	}
	name, rawArgs := slashcmd.SplitCommandBody(strings.TrimPrefix(trimmed, "/"))
	switch strings.ToLower(strings.TrimSpace(name)) {
	case string(helpChatCommandNew):
		return helpChatCommandNew, strings.TrimSpace(rawArgs), true
	case string(helpChatCommandLog):
		return helpChatCommandLog, strings.TrimSpace(rawArgs), true
	case string(helpChatCommandSessions):
		return helpChatCommandSessions, strings.TrimSpace(rawArgs), true
	default:
		return "", "", false
	}
}

func (m Model) HotProjectPath(index int) string {
	item := m.HotAttentionItem(index)
	if item.Kind != AttentionItemProject {
		return ""
	}
	return strings.TrimSpace(item.ProjectPath)
}

func (m Model) HotAttentionItem(index int) AttentionItem {
	slots := m.attentionHotkeySlots()
	if index < 0 || index >= len(slots) {
		return AttentionItem{}
	}
	return slots[index]
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		m.syncLayout(false)
		return m, nil
	case StateLoadedMsg:
		m.stateLoaded = true
		m.stateErr = msg.err
		if msg.err == nil {
			m.syncSummaryFlashes(msg.snapshot)
			m.snapshot = msg.snapshot
			m.syncAttentionHotkeys()
			m.status = m.assistant.Label()
		} else {
			m.status = "State refresh failed: " + msg.err.Error()
		}
		m.syncLayout(false)
		return m, nil
	case HostNoticeMsg:
		return m.applyHostNotice(msg)
	case AssistantReplyMsg:
		return m.applyAssistantReply(msg.response, msg.err, msg.snapshot, msg.stateErr, msg.stateRefreshed)
	case assistantStreamStartedMsg:
		if msg.streamID != m.assistantStreamID || msg.events == nil {
			return m, nil
		}
		return m, waitAssistantStreamCmd(msg.streamID, msg.events)
	case assistantStreamMsg:
		if msg.streamID != m.assistantStreamID {
			return m, nil
		}
		if msg.envelope.done {
			return m.applyAssistantReply(msg.envelope.response, msg.envelope.err, msg.envelope.snapshot, msg.envelope.stateErr, msg.envelope.stateRefreshed)
		}
		m.applyAssistantStreamEvent(msg.envelope.event)
		// Defer layout sync to TickMsg to avoid saturating the
		// render path during fast streaming; streaming-text may
		// lag by up to one tick (~600 ms).
		return m, waitAssistantStreamCmd(msg.streamID, msg.events)
	case bossSessionLoadedMsg:
		m.sessionLoaded = true
		m.sessionErr = msg.err
		if msg.err != nil {
			m.status = m.chatSurfaceLabel() + " session storage failed: " + msg.err.Error()
		} else {
			m.sessionID = strings.TrimSpace(msg.session.SessionID)
			m.sessionTitle = strings.TrimSpace(msg.session.Title)
			m.messages = chatMessagesFromBossMessages(msg.messages)
			m.haveLastAssistantUsage = false
			m.lastAssistantUsage = model.LLMUsage{}
			m.lastAssistantModel = ""
			m.haveLastAssistantTime = false
			m.lastAssistantTime = 0
			m.haveLastContextReport = false
			if msg.created {
				m.status = m.chatSurfaceLabel() + " session ready"
			} else if len(m.messages) > 0 {
				m.status = "Resumed " + strings.ToLower(m.chatSurfaceLabel()) + " session"
			}
		}
		m.syncLayout(true)
		if msg.err == nil && strings.TrimSpace(msg.prompt) != "" {
			return m.submitChatMessage(msg.prompt)
		}
		return m, nil
	case bossSessionSavedMsg:
		if msg.err != nil {
			m.sessionErr = msg.err
			m.status = "Chat session save failed: " + msg.err.Error()
		}
		return m, nil
	case bossSessionsListedMsg:
		return m.applyBossSessionsListed(msg)
	case bossSkillsInventoryMsg:
		return m.applyBossSkillsInventoryMsg(msg)
	case ControlInvocationResultMsg:
		return m.applyControlInvocationResult(msg)
	case GoalRunResultMsg:
		return m.applyGoalRunResult(msg)
	case bossOpenTargetOpenedMsg:
		return m.applyBossOpenTargetOpenedMsg(msg)
	case TickMsg:
		m.spinnerFrame++
		m.pruneSummaryFlashes()
		m.pruneTransientEngineerActivities()
		if m.sending || len(m.supervisorItems(m.now())) > 0 {
			m.syncLayout(m.sending)
		}
		cmds := []tea.Cmd{bossTickCmd()}
		if m.shouldRefreshSupervisorState() {
			cmds = append(cmds, m.loadStateCmd())
		}
		return m, tea.Batch(cmds...)
	case tea.KeyMsg:
		m.chatSelection = bossTextSelection{}
		if m.pendingControl != nil {
			return m.updateControlConfirmation(msg)
		}
		if m.pendingGoal != nil {
			return m.updateGoalConfirmation(msg)
		}
		if m.engineerLogVisible {
			return m.updateEngineerLog(msg)
		}
		if m.sessionPickerVisible {
			return m.updateBossSessionPicker(msg)
		}
		if m.openTargetPicker != nil {
			return m.updateBossOpenTargetPicker(msg)
		}
		if m.inputCopyDialog != nil {
			return m.updateInputCopyDialog(msg)
		}
		if m.inputSelection != nil {
			return m.updateInputSelection(msg)
		}
		if m.bossSlashActive() {
			switch msg.String() {
			case "tab":
				if m.cycleAndApplyBossSlashSuggestion(1) {
					return m, nil
				}
			case "shift+tab":
				if m.cycleAndApplyBossSlashSuggestion(-1) {
					return m, nil
				}
			}
		}
		switch msg.String() {
		case "ctrl+c":
			if m.sending {
				m.interruptAssistantRun()
				return m, nil
			}
			return m, m.exitCmd()
		case "esc", "alt+up":
			return m, m.exitCmd()
		case "alt+c":
			m.openInputCopyDialog()
			return m, nil
		case "alt+o":
			if m.helpChat {
				return m, nil
			}
			return m.openBossOpenTargetPicker()
		case "alt+s":
			if m.helpChat {
				return m, nil
			}
			m.status = "Use Alt+C to copy input or output"
			return m, nil
		case "ctrl+r":
			m.status = "Refreshing project state..."
			return m, m.loadStateCmd()
		case "ctrl+v":
			return m.pasteInputFromClipboard()
		case "ctrl+l":
			if m.helpChat {
				return m.clearHelpChat("")
			}
		case "tab":
			if m.transcriptTabsEnabled && !m.bossSlashActive() {
				m = m.toggleTranscriptTab()
				m.syncLayout(true)
				return m, nil
			}
		case "pgup":
			viewportnav.PageUp(&m.chatViewport)
			return m, nil
		case "pgdown":
			viewportnav.PageDown(&m.chatViewport)
			return m, nil
		case "home", "end":
			var cmd tea.Cmd
			m.chatViewport, cmd = m.chatViewport.Update(msg)
			return m, cmd
		case "enter":
			return m.submit()
		case "alt+enter", "ctrl+j":
			m.input.InsertString("\n")
			m.syncLayout(false)
			return m, nil
		}
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.syncBossSlashSelection()
		m.syncLayout(false)
		return m, cmd
	case tea.MouseMsg:
		if m.sessionPickerVisible {
			return m, nil
		}
		if m.engineerLogVisible {
			return m.updateEngineerLogMouse(msg)
		}
		return m.updateMouse(msg)
	}
	return m, nil
}

func (m Model) applyAssistantReply(response AssistantResponse, err error, snapshot StateSnapshot, stateErr error, stateRefreshed bool) (tea.Model, tea.Cmd) {
	if !m.assistantStartedAt.IsZero() {
		elapsed := m.now().Sub(m.assistantStartedAt)
		if elapsed < 0 {
			elapsed = 0
		}
		m.haveLastAssistantTime = true
		m.lastAssistantTime = elapsed
		m.assistantStartedAt = time.Time{}
	}
	m.sending = false
	m.cancelAssistantRun()
	m.streamingAssistantText = ""
	m.streamingToolCalls = nil
	m.haveLastAssistantUsage = false
	m.lastAssistantUsage = model.LLMUsage{}
	m.recordAssistantUsage(response)
	m.recordAssistantContext(response)
	if stateRefreshed {
		m.syncSummaryFlashes(snapshot)
		m.snapshot = snapshot
		m.syncAttentionHotkeys()
		m.stateLoaded = true
		m.stateErr = nil
	} else if stateErr != nil {
		m.stateErr = stateErr
	}
	var saved ChatMessage
	if err != nil {
		m.pendingControl = nil
		m.pendingGoal = nil
		content, status := chatReplyFailure(err, m.lastAssistantTime)
		var proposalErr controlProposalError
		if errors.As(err, &proposalErr) {
			content = "I could not prepare that control action: " + proposalErr.Unwrap().Error()
			status = "Control action proposal failed"
		}
		var goalErr goalProposalError
		if errors.As(err, &goalErr) {
			content = "I could not prepare that goal run: " + goalProposalDetail(goalErr)
			status = "Goal run proposal failed"
		}
		if partial := strings.TrimSpace(response.Content); partial != "" {
			content += "\n\nEvidence gathered before this reply stopped:\n" + partial
		}
		saved = ChatMessage{
			Role:    "assistant",
			Content: content,
			At:      m.now(),
		}
		m.messages = append(m.messages, saved)
		m.status = status
	} else {
		content := strings.TrimSpace(response.Content)
		if content == "" {
			content = "I heard you, but the model returned an empty reply."
		}
		if response.ControlInvocation != nil {
			if proposalErr := validateControlProposalAgainstSnapshot(*response.ControlInvocation, snapshot); proposalErr != nil {
				m.pendingControl = nil
				m.pendingGoal = nil
				saved = ChatMessage{
					Role:    "assistant",
					Content: "I could not prepare that control action: " + proposalErr.Error(),
					At:      m.now(),
				}
				m.messages = append(m.messages, saved)
				m.status = "Control action proposal failed"
				m.syncLayout(true)
				return m, m.saveBossChatMessageCmd(saved)
			}
			m.controlScrollOffset = 0
			m.pendingControl = &ControlProposal{
				Invocation: copyControlInvocation(*response.ControlInvocation),
				Preview:    content,
			}
			m.pendingGoal = nil
			m.status = controlProposalStatus(*response.ControlInvocation)
			m.syncLayout(true)
			return m, nil
		}
		if response.GoalProposal != nil {
			proposal := bossrun.CloneGoalProposal(*response.GoalProposal)
			m.pendingGoal = &proposal
			m.pendingControl = nil
			m.status = "Confirm goal run with Enter, or Esc to cancel"
			m.syncLayout(true)
			return m, nil
		}
		saved = ChatMessage{
			Role:    "assistant",
			Content: content,
			At:      m.now(),
		}
		m.messages = append(m.messages, saved)
		if modelName := strings.TrimSpace(response.Model); modelName != "" {
			m.pendingControl = nil
			m.pendingGoal = nil
			m.status = "(" + modelName + ")"
		} else {
			m.pendingControl = nil
			m.pendingGoal = nil
			m.status = m.assistant.Label()
		}
	}
	m.syncLayout(true)
	return m, m.saveBossChatMessageCmd(saved)
}

func (m *Model) applyAssistantStreamEvent(event AssistantStreamEvent) {
	switch event.Kind {
	case AssistantStreamTextDelta:
		m.streamingAssistantText += event.Delta
		if strings.TrimSpace(m.streamingAssistantText) != "" {
			m.status = m.chatSurfaceLabel() + " is answering..."
		}
	case AssistantStreamToolCall:
		line := formatAssistantToolCallStatus(event)
		m.appendAssistantActivity(line)
	case AssistantStreamProgress:
		line := formatAssistantProgressStatus(event)
		m.appendAssistantActivity(line)
	}
}

func (m *Model) appendAssistantActivity(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	m.streamingToolCalls = append(m.streamingToolCalls, line)
	if len(m.streamingToolCalls) > 6 {
		m.streamingToolCalls = append([]string(nil), m.streamingToolCalls[len(m.streamingToolCalls)-6:]...)
	}
	m.status = line
}

func (m Model) copyInputToClipboard() (tea.Model, tea.Cmd) {
	text := m.input.Value()
	if text == "" {
		m.status = "Chat input is empty"
		return m, nil
	}
	if err := clipboardTextWriter(text); err != nil {
		m.status = "Chat input copy failed: " + err.Error()
		return m, nil
	}
	m.status = "Copied full Chat input to clipboard"
	return m, nil
}

func (m Model) View() string {
	layout := m.layout()
	if m.chatOnly {
		body := m.renderOverlays(m.renderCoreChat(layout), layout.width, layout.height)
		return fitRenderedBlock(body, layout.width, layout.height)
	}
	chat := m.renderChat(layout)
	top := chat
	if layout.sidebarWidth >= 12 {
		sidebar := m.renderBossSidebar(layout.sidebarWidth, layout.topHeight)
		top = lipgloss.JoinHorizontal(lipgloss.Top, chat, sidebar)
	}
	body := top
	if layout.bottomHeight >= 4 {
		bottom := m.renderBossLog(layout.width, layout.bottomHeight)
		if layout.middleGapHeight > 0 {
			body = lipgloss.JoinVertical(
				lipgloss.Left,
				top,
				fitRenderedBlock("", layout.width, layout.middleGapHeight),
				bottom,
			)
		} else {
			body = lipgloss.JoinVertical(lipgloss.Left, top, bottom)
		}
	}
	body = m.renderOverlays(body, layout.width, layout.height)
	if m.embedded {
		return fitRenderedBlock(body, layout.width, layout.height)
	}
	return fitRenderedBlock(lipgloss.JoinVertical(lipgloss.Left, m.renderHeader(layout.width), body), layout.width, layout.height+1)
}

func (m Model) renderOverlays(body string, width, height int) string {
	if m.engineerLogVisible {
		body = m.renderEngineerLogOverlay(body, width, height)
	}
	if m.sessionPickerVisible {
		body = m.renderBossSessionPickerOverlay(body, width, height)
	}
	if m.openTargetPicker != nil {
		body = m.renderBossOpenTargetPickerOverlay(body, width, height)
	}
	if m.inputCopyDialog != nil {
		body = m.renderInputCopyDialogOverlay(body, width, height)
	}
	if m.pendingControl != nil {
		body = m.renderControlConfirmationOverlay(body, width, height)
	}
	if m.pendingGoal != nil {
		body = m.renderGoalConfirmationOverlay(body, width, height)
	}
	return body
}

func (m Model) normalizedTranscriptTab() bossTranscriptTab {
	if !m.transcriptTabsEnabled {
		return bossTranscriptTabChat
	}
	switch m.transcriptTab {
	case bossTranscriptTabFlow:
		return bossTranscriptTabFlow
	default:
		return bossTranscriptTabChat
	}
}

func (m Model) toggleTranscriptTab() Model {
	switch m.normalizedTranscriptTab() {
	case bossTranscriptTabFlow:
		m.transcriptTab = bossTranscriptTabChat
		m.status = "Switched to Chat tab"
	default:
		m.transcriptTab = bossTranscriptTabFlow
		m.status = "Switched to Boss Flow tab"
	}
	return m
}

func (m Model) submit() (tea.Model, tea.Cmd) {
	text := strings.TrimSpace(m.input.Value())
	if text == "" {
		if m.sending {
			m.status = m.chatSurfaceLabel() + " is still thinking; type a correction and press Enter, or press Ctrl+C to stop"
		}
		return m, nil
	}
	if m.helpChat {
		if command, args, ok := parseHelpChatLocalCommand(text); ok {
			switch command {
			case helpChatCommandNew:
				return m.clearHelpChat(args)
			case helpChatCommandSessions:
				return m.openHelpChatSessions(args)
			case helpChatCommandLog:
				if args != "" {
					m.status = "usage: /log"
					return m, nil
				}
				return m.openEngineerLog()
			}
		}
	}
	if m.sending {
		m.interruptAssistantRun()
		return m.submitChatMessage(text)
	}
	if m.slashEnabled && strings.HasPrefix(text, "/") {
		return m.runBossSlashCommand(text)
	}
	return m.submitChatMessage(text)
}

func (m Model) askAssistantCmd(messages []ChatMessage, snapshot StateSnapshot, view ViewContext) tea.Cmd {
	assistant := m.assistant
	parent := m.ctx
	svc := m.svc
	options := m.stateSnapshotOptions()
	return func() tea.Msg {
		ctx, cancel := childContext(parent, 120*time.Second)
		defer cancel()
		request := AssistantRequest{
			StateBrief: BuildStateBrief(snapshot, time.Now()),
			Snapshot:   snapshot,
			View:       view,
			Messages:   messages,
			SessionID:  m.sessionID,
			HelpChat:   m.helpChat,
		}
		if resp, handled, err := assistant.replyStructuredHandle(ctx, request, nil); handled || err != nil {
			return AssistantReplyMsg{response: resp, err: err, snapshot: snapshot}
		}
		resp, handled, preparedRequest, err := assistant.preflightHelpChat(ctx, request, nil)
		if handled || err != nil {
			return AssistantReplyMsg{response: resp, err: err, snapshot: snapshot}
		}
		request = preparedRequest
		stateErr := error(nil)
		stateRefreshed := false
		if svc != nil {
			refreshed, err := LoadStateSnapshot(ctx, svc, time.Now(), options)
			if err == nil {
				snapshot = refreshed
				stateRefreshed = true
			} else {
				stateErr = err
			}
		}
		request.StateBrief = BuildStateBrief(snapshot, time.Now())
		request.Snapshot = snapshot
		request.View = view
		resp, err = assistant.Reply(ctx, request)
		resp, err = m.preflightAssistantControl(resp, err)
		return AssistantReplyMsg{response: resp, err: err, snapshot: snapshot, stateErr: stateErr, stateRefreshed: stateRefreshed}
	}
}

func (m Model) askAssistantStreamCmd(runCtx context.Context, streamID int, messages []ChatMessage, snapshot StateSnapshot, view ViewContext) tea.Cmd {
	assistant := m.assistant
	svc := m.svc
	options := m.stateSnapshotOptions()
	return func() tea.Msg {
		events := make(chan assistantStreamEnvelope, 128)
		go func() {
			defer close(events)
			ctx, cancel := childContext(runCtx, 120*time.Second)
			defer cancel()
			emit := func(event AssistantStreamEvent) {
				select {
				case events <- assistantStreamEnvelope{event: event}:
				case <-ctx.Done():
				}
			}
			request := AssistantRequest{
				StateBrief: BuildStateBrief(snapshot, time.Now()),
				Snapshot:   snapshot,
				View:       view,
				Messages:   messages,
				SessionID:  m.sessionID,
				HelpChat:   m.helpChat,
			}
			if resp, handled, err := assistant.replyStructuredHandle(ctx, request, emit); handled || err != nil {
				sendAssistantStreamReply(runCtx, events, assistantStreamEnvelope{response: resp, err: err, snapshot: snapshot, done: true})
				return
			}
			if m.helpChat {
				emitProgress(emit, "routing request", "running")
			}
			resp, handled, preparedRequest, err := assistant.preflightHelpChat(ctx, request, emit)
			if m.helpChat {
				state := "done"
				if err != nil {
					state = "error"
				}
				emitProgress(emit, "routing request", state)
			}
			if handled || err != nil {
				sendAssistantStreamReply(runCtx, events, assistantStreamEnvelope{response: resp, err: err, snapshot: snapshot, done: true})
				return
			}
			request = preparedRequest
			stateErr := error(nil)
			stateRefreshed := false
			if svc != nil {
				if m.helpChat {
					emitProgress(emit, "refreshing LCR state", "running")
				}
				refreshed, err := LoadStateSnapshot(ctx, svc, time.Now(), options)
				if err == nil {
					snapshot = refreshed
					stateRefreshed = true
					if m.helpChat {
						emitProgress(emit, "refreshing LCR state", "done")
					}
				} else {
					stateErr = err
					if m.helpChat {
						emitProgress(emit, "refreshing LCR state", "error")
					}
				}
			}
			request.StateBrief = BuildStateBrief(snapshot, time.Now())
			request.Snapshot = snapshot
			request.View = view
			if m.helpChat {
				emitProgress(emit, "planning response", "running")
			}
			if ctx.Err() != nil && stateErr != nil {
				sendAssistantStreamReply(runCtx, events, assistantStreamEnvelope{
					err:      chatReplyError{Stage: "refreshing LCR state", Err: stateErr},
					snapshot: snapshot, stateErr: stateErr, done: true,
				})
				return
			}
			resp, err = assistant.ReplyStream(ctx, request, emit)
			resp, err = m.preflightAssistantControl(resp, err)
			if m.helpChat {
				state := "done"
				if err != nil {
					state = "error"
				}
				emitProgress(emit, "planning response", state)
			}
			sendAssistantStreamReply(runCtx, events, assistantStreamEnvelope{response: resp, err: err, snapshot: snapshot, stateErr: stateErr, stateRefreshed: stateRefreshed, done: true})
		}()
		return assistantStreamStartedMsg{streamID: streamID, events: events}
	}
}

func (m *Model) cancelAssistantRun() {
	if m.assistantCancel == nil {
		return
	}
	m.assistantCancel()
	m.assistantCancel = nil
}

func (m *Model) interruptAssistantRun() {
	m.cancelAssistantRun()
	m.sending = false
	m.assistantStreamID++
	m.streamingAssistantText = ""
	m.streamingToolCalls = nil
	m.assistantStartedAt = time.Time{}
	m.haveLastAssistantTime = false
	m.lastAssistantTime = 0
	m.status = m.chatSurfaceLabel() + " response stopped; edit or send a correction"
	m.syncLayout(true)
}

func waitAssistantStreamCmd(streamID int, events <-chan assistantStreamEnvelope) tea.Cmd {
	return func() tea.Msg {
		envelope, ok := <-events
		if !ok {
			return assistantStreamMsg{streamID: streamID, events: events, envelope: assistantStreamEnvelope{err: fmt.Errorf("Chat stream closed before the final response"), done: true}}
		}
		return assistantStreamMsg{streamID: streamID, events: events, envelope: envelope}
	}
}

func (m Model) loadStateCmd() tea.Cmd {
	svc := m.svc
	parent := m.ctx
	options := m.stateSnapshotOptions()
	return func() tea.Msg {
		ctx, cancel := childContext(parent, 20*time.Second)
		defer cancel()
		snapshot, err := LoadStateSnapshot(ctx, svc, time.Now(), options)
		return StateLoadedMsg{snapshot: snapshot, err: err}
	}
}

func (m Model) stateSnapshotOptions() StateSnapshotOptions {
	if m.viewContext.Active {
		return StateSnapshotOptions{
			PrivacyMode: m.viewContext.PrivacyMode,
		}
	}
	return stateSnapshotOptionsForService(m.svc)
}

func (m Model) exitCmd() tea.Cmd {
	if m.embedded {
		return func() tea.Msg { return ExitMsg{} }
	}
	return tea.Sequence(tea.DisableMouse, tea.Quit)
}

func childContext(parent context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	if parent == nil {
		return context.WithTimeout(context.Background(), timeout)
	}
	if _, ok := parent.Deadline(); ok || timeout <= 0 {
		return context.WithCancel(parent)
	}
	return context.WithTimeout(parent, timeout)
}

func bossTickCmd() tea.Cmd {
	return tea.Tick(600*time.Millisecond, func(t time.Time) tea.Msg {
		return TickMsg(t)
	})
}

func (m *Model) syncLayout(gotoBottom bool) {
	layout := m.layout()
	inputWidth := layout.chatInnerWidth
	if m.simpleCoreInput {
		inputWidth = helpChatInputInnerWidth(layout.chatInnerWidth)
	}
	m.input.SetWidth(maxInt(20, inputWidth))
	m.input.SetHeight(layout.inputEditorHeight)
	m.chatViewport.Width = maxInt(1, layout.chatInnerWidth)
	m.chatViewport.Height = maxInt(1, layout.transcriptHeight)
	m.chatViewport.SetContent(m.renderTranscript(layout.chatInnerWidth))
	if gotoBottom {
		m.chatViewport.GotoBottom()
	}
	if m.engineerLogVisible {
		m.syncEngineerLogViewport(gotoBottom)
	}
}

func (m Model) layout() bossLayout {
	width := m.width
	if width <= 0 {
		width = defaultBossWidth
	}
	height := m.height
	if height <= 0 {
		height = defaultBossHeight
	}
	width = maxInt(48, width)
	minHeight := 18
	if m.embedded {
		minHeight = 8
	}
	height = maxInt(minHeight, height)
	if height > 18 {
		if !m.embedded {
			// Standalone Chat owns its header bar and keeps one row of
			// slack so exact-height renders do not scroll frames out of view.
			height -= 2
		}
	}
	if m.chatOnly {
		chatInnerWidth := width
		inputEditorHeight := m.bossInputEditorHeight(chatInnerWidth, height, false)
		inputHeight := bossInputBlockHeight(inputEditorHeight)
		transcriptHeight, slashHeight := m.coreChatAuxiliaryHeights(height, inputHeight)
		return bossLayout{
			width:             width,
			height:            height,
			topHeight:         height,
			chatWidth:         width,
			chatInnerWidth:    chatInnerWidth,
			transcriptHeight:  transcriptHeight,
			inputHeight:       inputHeight,
			inputEditorHeight: inputEditorHeight,
			slashHeight:       slashHeight,
		}
	}
	bottomHeight := 0
	if height >= 14 {
		bottomHeight = bossLogTargetHeight(height, m.embedded)
		minTopHeight := 8
		if !m.embedded {
			minTopHeight = 10
		}
		if height-bottomHeight < minTopHeight {
			bottomHeight = maxInt(0, height-minTopHeight)
		}
	}
	topHeight := maxInt(1, height-bottomHeight)

	if width < 78 {
		chatInnerWidth := bossPanelInnerWidth(width)
		inputEditorHeight := m.bossInputEditorHeight(chatInnerWidth, topHeight, false)
		inputHeight := bossInputBlockHeight(inputEditorHeight)
		transcriptHeight, slashHeight := m.chatAuxiliaryHeights(topHeight, inputHeight, false)
		return bossLayout{
			width:             width,
			height:            height,
			topHeight:         topHeight,
			bottomHeight:      bottomHeight,
			chatWidth:         width,
			chatInnerWidth:    chatInnerWidth,
			transcriptHeight:  transcriptHeight,
			inputHeight:       inputHeight,
			inputEditorHeight: inputEditorHeight,
			slashHeight:       slashHeight,
		}
	}

	sidebarWidth := bossSidebarTargetWidth(width)
	chatWidth := width - sidebarWidth
	chatInnerWidth := bossPanelInnerWidth(chatWidth)
	inputEditorHeight := m.bossInputEditorHeight(chatInnerWidth, topHeight, !m.embedded)
	inputHeight := bossInputBlockHeight(inputEditorHeight)
	transcriptHeight, slashHeight := m.chatAuxiliaryHeights(topHeight, inputHeight, !m.embedded)
	middleGapHeight := 0
	return bossLayout{
		width:             width,
		height:            height,
		topHeight:         topHeight,
		bottomHeight:      bottomHeight,
		middleGapHeight:   middleGapHeight,
		chatWidth:         chatWidth,
		sidebarWidth:      sidebarWidth,
		chatInnerWidth:    chatInnerWidth,
		transcriptHeight:  transcriptHeight,
		inputHeight:       inputHeight,
		inputEditorHeight: inputEditorHeight,
		slashHeight:       slashHeight,
	}
}

func bossSidebarTargetWidth(width int) int {
	if width < 96 {
		return 0
	}
	sidebarWidth := clampInt((width*2+4)/5, 40, 68)
	sidebarWidth = minInt(sidebarWidth, width-58)
	if width-sidebarWidth < 58 {
		return 0
	}
	return sidebarWidth
}

func bossLogTargetHeight(height int, embedded bool) int {
	if height < 14 {
		return 0
	}
	minHeight := 5
	maxHeight := 8
	if height >= 34 {
		minHeight = 6
		maxHeight = 9
	}
	if embedded && height < 18 {
		minHeight = 4
		maxHeight = 5
	}
	return clampInt(height/5, minHeight, maxHeight)
}

func (m Model) chatAuxiliaryHeights(topHeight, inputHeight int, includesHint bool) (int, int) {
	hintHeight := 0
	if includesHint {
		hintHeight = 1
	}
	available := maxInt(1, topHeight-inputHeight-hintHeight-4)
	rawSlashHeight := m.bossSlashBlockHeight()
	slashHeight := 0
	if rawSlashHeight > 0 {
		slashHeight = minInt(rawSlashHeight, maxInt(0, available-1))
	}
	transcriptHeight := maxInt(1, available-slashHeight)
	return transcriptHeight, slashHeight
}

func (m Model) coreChatAuxiliaryHeights(height, inputHeight int) (int, int) {
	available := maxInt(1, height-inputHeight)
	rawSlashHeight := m.bossSlashBlockHeight()
	slashHeight := 0
	if rawSlashHeight > 0 {
		slashHeight = minInt(rawSlashHeight, maxInt(0, available-1))
	}
	transcriptHeight := maxInt(1, available-slashHeight)
	return transcriptHeight, slashHeight
}

const (
	bossInputPromptWidth         = 2
	bossInputChromeHeight        = 0
	bossInputMinEditorHeight     = 2
	helpChatInputMinEditorHeight = 4
	bossInputMaxEditorHeight     = 6
)

func bossInputBlockHeight(editorHeight int) int {
	return maxInt(1, editorHeight) + bossInputChromeHeight
}

func (m Model) bossInputEditorHeight(width, topHeight int, includesHint bool) int {
	minEditorHeight := bossInputMinEditorHeight
	if m.helpChat {
		minEditorHeight = helpChatInputMinEditorHeight
	}
	desired := clampInt(bossInputVisualRows(m.input.Value(), width), minEditorHeight, bossInputMaxEditorHeight)
	hintHeight := 0
	if includesHint {
		hintHeight = 1
	}
	bodyHeight := maxInt(1, topHeight-4)
	maxEditorHeight := bodyHeight - hintHeight - bossInputChromeHeight - 1
	maxEditorHeight = clampInt(maxEditorHeight, 1, bossInputMaxEditorHeight)
	if maxEditorHeight < minEditorHeight {
		return maxEditorHeight
	}
	return minInt(desired, maxEditorHeight)
}

func bossInputVisualRows(value string, width int) int {
	textWidth := maxInt(1, width-bossInputPromptWidth)
	normalized := strings.ReplaceAll(value, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	rows := 0
	for _, line := range strings.Split(normalized, "\n") {
		lineWidth := ansi.StringWidth(line)
		rows += maxInt(1, (lineWidth+textWidth-1)/textWidth)
	}
	return maxInt(1, rows)
}

func (m Model) renderChat(layout bossLayout) string {
	input := fitRenderedBlock(renderBossInputWithSelection(m.input, m.inputSelection, layout.chatInnerWidth), layout.chatInnerWidth, layout.inputHeight)
	transcript := m.chatViewport.View()
	if m.chatSelection.dragging && m.chatSelection.hasRange() {
		transcript = overlayBossSelectionHighlight(transcript, m.chatSelection, m.chatViewport.YOffset)
	}
	parts := []string{transcript}
	if slashBlock := m.renderBossSlashBlock(layout.chatInnerWidth, layout.slashHeight); slashBlock != "" {
		parts = append(parts, slashBlock)
	}
	if !m.embedded {
		hint := "Enter sends | Tab chat/flow | Alt+Enter newline | Alt+O files | Alt+C copy menu | Ctrl+R refresh | Alt+Up hides"
		if m.bossSlashActive() {
			hint = "Enter runs command | Tab complete | Shift+Tab previous | Alt+Enter newline"
		}
		if m.pendingControl != nil {
			hint = controlProposalFooterHint(m.pendingControl.Invocation)
		}
		if m.pendingGoal != nil {
			hint = "Enter runs approved goal | Esc cancels"
		}
		if m.sending {
			hint = "Chat is thinking " + spinnerDots(m.spinnerFrame)
		}
		parts = append(parts, bossMutedStyle.Render(fitLine(hint, layout.chatInnerWidth)))
	}
	parts = append(parts, input)
	content := strings.Join(parts, "\n")
	return m.renderRawPanelStyledTitle(m.renderTranscriptPanelTitle(), content, layout.chatWidth, layout.topHeight)
}

func (m Model) renderCoreChat(layout bossLayout) string {
	input := m.renderCoreInput(layout)
	transcript := m.chatViewport.View()
	if m.chatSelection.dragging && m.chatSelection.hasRange() {
		transcript = overlayBossSelectionHighlight(transcript, m.chatSelection, m.chatViewport.YOffset)
	}
	parts := []string{transcript}
	if slashBlock := m.renderBossSlashBlock(layout.chatInnerWidth, layout.slashHeight); slashBlock != "" {
		parts = append(parts, slashBlock)
	}
	parts = append(parts, input)
	return fitRenderedBlock(strings.Join(parts, "\n"), layout.width, layout.height)
}

func (m Model) renderCoreInput(layout bossLayout) string {
	if m.simpleCoreInput {
		return renderHelpChatInputWithSelection(m.input, m.inputSelection, layout.chatInnerWidth, layout.inputHeight)
	}
	return fitRenderedBlock(renderBossInputWithSelection(m.input, m.inputSelection, layout.chatInnerWidth), layout.chatInnerWidth, layout.inputHeight)
}

func (m Model) renderTranscriptPanelTitle() string {
	active := m.normalizedTranscriptTab()
	return strings.Join([]string{
		panelTitleStyle.Render("Chat"),
		renderBossTranscriptTab("Chat", active == bossTranscriptTabChat),
		renderBossTranscriptTab("Flow", active == bossTranscriptTabFlow),
		bossTranscriptTabHotkeyStyle.Render("Tab") + bossTranscriptTabHintStyle.Render(" switch"),
	}, "  ")
}

func renderBossTranscriptTab(label string, selected bool) string {
	label = strings.TrimSpace(label)
	if label == "" {
		label = "Tab"
	}
	if selected {
		return bossTranscriptActiveTabStyle.Render("[" + label + "]")
	}
	return bossTranscriptInactiveTabStyle.Render(" " + label + " ")
}

func (m Model) renderHeader(width int) string {
	escAction := "Alt+Up hides"
	if m.pendingControl != nil || m.pendingGoal != nil || m.inputSelection != nil {
		escAction = "Esc cancels"
	} else if m.sessionPickerVisible || m.openTargetPicker != nil || m.inputCopyDialog != nil {
		escAction = "Esc closes"
	}
	usageText := strings.TrimSpace(m.UsageText())
	usageSegment := ""
	if usageText != "" {
		usageSegment = "  |  " + usageText
	}
	text := " Boss Mode  " + m.StatusText() + usageSegment + "  |  " + escAction + "  Ctrl+R refresh"
	return bossHeaderStyle.Width(width).Render(fitLine(text, width))
}

func (m Model) renderAttention(width, height int) string {
	return m.renderBossSidebar(width, height)
}

func (m Model) attentionContent(width, height int) string {
	return m.renderAttentionRows(bossPanelInnerWidth(width), attentionProjectLimit(height))
}

func (m Model) renderAttentionRows(width, limit int) string {
	width = maxInt(24, width)
	limit = clampInt(limit, 1, hotProjectLimit)
	totalRows := len(m.snapshot.OpenAgentTasks) + len(m.snapshot.HotProjects)
	if totalRows == 0 {
		return bossMutedStyle.Render(fitLine("Alt+1  waiting for projects or tasks", width))
	}

	keyW := 5
	flagW := 2
	assessmentW := 8
	fixed := keyW + 1 + flagW + 1 + assessmentW + 2 + 2
	remaining := maxInt(12, width-fixed)
	nameW := clampInt(remaining/3, 14, 28)
	summaryW := maxInt(10, remaining-nameW-2)
	if summaryW < 14 && nameW > 14 {
		shift := minInt(nameW-14, 14-summaryW)
		nameW -= shift
		summaryW += shift
	}

	rows := make([]string, 0, minInt(limit, totalRows))
	for _, task := range m.snapshot.OpenAgentTasks {
		if len(rows) >= limit {
			break
		}
		rows = append(rows, m.renderAgentTaskAttentionRow(task, keyW, flagW, assessmentW, nameW, summaryW, width))
	}
	for _, project := range m.snapshot.HotProjects {
		if len(rows) >= limit {
			break
		}
		rows = append(rows, m.renderProjectAttentionRow(project, keyW, flagW, assessmentW, nameW, summaryW, width))
	}
	return strings.Join(rows, "\n")
}

func (m Model) renderProjectAttentionRow(project ProjectBrief, keyW, flagW, assessmentW, nameW, summaryW, width int) string {
	key := bossHotkeyStyle.Width(keyW).Render(fitLine(firstNonEmpty(m.attentionHotkeyLabel(attentionItemForProject(project)), "-"), keyW))
	flags := bossRepoFlagStyle(project).Width(flagW).Align(lipgloss.Left).Render(bossRepoFlagText(project))
	assessmentText, assessmentStyle := bossAssessmentCell(project)
	activity, active := m.engineerActivityForProject(project.Path)
	if active {
		assessmentText, assessmentStyle = bossEngineerActivityCell(activity, m.now())
	}
	assessment := assessmentStyle.Width(assessmentW).Render(fitLine(assessmentText, assessmentW))
	nameStyle := bossProjectIdentityStyle(bossProjectBriefIdentity(project), bossProjectNameStyle)
	name := nameStyle.Width(nameW).Render(fitLine(compactProjectName(project), nameW))
	summaryStyle := bossSummaryStyle(project)
	if m.summaryFlashActive(project.Path) {
		summaryStyle = bossSummaryFlashStyle
	}
	summaryText := bossProjectSummaryText(project, m.now())
	if active {
		summaryText = bossEngineerActivitySummaryText(summaryText, activity, m.now())
		summaryStyle = bossSummaryTextStyle
	}
	summary := summaryStyle.Width(summaryW).Render(fitLine(summaryText, summaryW))
	return fitStyledLine(lipgloss.JoinHorizontal(
		lipgloss.Top,
		key,
		" ",
		flags,
		" ",
		assessment,
		"  ",
		name,
		"  ",
		summary,
	), width)
}

func (m Model) renderAgentTaskAttentionRow(task AgentTaskBrief, keyW, flagW, assessmentW, nameW, summaryW, width int) string {
	key := bossHotkeyStyle.Width(keyW).Render(fitLine(firstNonEmpty(m.attentionHotkeyLabel(attentionItemForAgentTask(task)), "-"), keyW))
	flags := bossTaskFlagStyle.Width(flagW).Align(lipgloss.Left).Render("T")
	assessmentText, assessmentStyle := bossAgentTaskStatusCell(task)
	activity, active := m.engineerActivityForAgentTask(task.ID)
	if active {
		assessmentText, assessmentStyle = bossEngineerActivityCell(activity, m.now())
	}
	assessment := assessmentStyle.Width(assessmentW).Render(fitLine(assessmentText, assessmentW))
	name := bossTaskNameStyle.Width(nameW).Render(fitLine(compactAgentTaskTitle(task), nameW))
	summaryText := bossAgentTaskSummaryText(task, m.now())
	if active {
		summaryText = bossEngineerActivitySummaryText(summaryText, activity, m.now())
	}
	summary := bossSummaryTextStyle.Width(summaryW).Render(fitLine(summaryText, summaryW))
	return fitStyledLine(lipgloss.JoinHorizontal(
		lipgloss.Top,
		key,
		" ",
		flags,
		" ",
		assessment,
		"  ",
		name,
		"  ",
		summary,
	), width)
}

func (m Model) engineerActivityForAgentTask(taskID string) (ViewEngineerActivity, bool) {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return ViewEngineerActivity{}, false
	}
	for _, activity := range m.activeEngineerActivities() {
		if strings.TrimSpace(activity.TaskID) == taskID && activity.Active {
			return activity, true
		}
	}
	return ViewEngineerActivity{}, false
}

func (m Model) engineerActivityForProject(projectPath string) (ViewEngineerActivity, bool) {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" {
		return ViewEngineerActivity{}, false
	}
	for _, activity := range m.activeEngineerActivities() {
		if strings.TrimSpace(activity.ProjectPath) == projectPath && activity.Active {
			return activity, true
		}
	}
	return ViewEngineerActivity{}, false
}

func bossRepoFlagText(project ProjectBrief) string {
	switch {
	case project.RepoConflict:
		return "!"
	case project.RepoDirty:
		return "!"
	case repoSyncFlag(project.RepoSyncStatus, project.RepoAheadCount, project.RepoBehindCount) != "":
		return "!"
	default:
		return ""
	}
}

func bossRepoFlagStyle(project ProjectBrief) lipgloss.Style {
	style := bossMutedStyle
	switch {
	case project.RepoConflict:
		style = bossRepoConflictStyle
	case project.RepoDirty:
		style = bossRepoDangerStyle
	case repoSyncFlag(project.RepoSyncStatus, project.RepoAheadCount, project.RepoBehindCount) != "":
		style = bossRepoWarningStyle
	}
	return style
}

func bossAssessmentCell(project ProjectBrief) (string, lipgloss.Style) {
	if label, category, ok := bossVisibleAssessmentStatus(project); ok {
		return label, bossAssessmentCategoryStyle(category)
	}
	switch project.ClassificationStatus {
	case model.ClassificationPending:
		return "queued", bossAssessmentPendingStyle
	case model.ClassificationRunning:
		return "running", bossAssessmentRunningStyle
	case model.ClassificationFailed:
		return "failed", bossAssessmentFailedStyle
	default:
		if strings.TrimSpace(project.LatestFormat) != "" {
			return "new", bossMutedStyle
		}
		if project.Status != "" {
			return bossAttentionStatusLabel(project.Status), bossStatusStyle(project.Status)
		}
		return "-", bossMutedStyle
	}
}

func bossVisibleAssessmentStatus(project ProjectBrief) (string, model.SessionCategory, bool) {
	if project.ClassificationStatus == model.ClassificationCompleted {
		if label, ok := bossAssessmentStatusLabel(project.LatestCategory); ok {
			return label, project.LatestCategory, true
		}
	}
	if label, ok := bossAssessmentStatusLabel(project.LatestCompletedKind); ok {
		return label, project.LatestCompletedKind, true
	}
	return "", model.SessionCategoryUnknown, false
}

func bossAssessmentStatusLabel(category model.SessionCategory) (string, bool) {
	switch category {
	case model.SessionCategoryCompleted:
		return "done", true
	case model.SessionCategoryBlocked:
		return "blocked", true
	case model.SessionCategoryWaitingForUser:
		return "waiting", true
	case model.SessionCategoryNeedsFollowUp:
		return "followup", true
	case model.SessionCategoryInProgress:
		return "working", true
	default:
		return "", false
	}
}

func bossAssessmentCategoryStyle(category model.SessionCategory) lipgloss.Style {
	switch category {
	case model.SessionCategoryCompleted:
		return bossAssessmentDoneStyle
	case model.SessionCategoryBlocked:
		return bossAssessmentBlockedStyle
	case model.SessionCategoryWaitingForUser:
		return bossAssessmentWaitingStyle
	case model.SessionCategoryNeedsFollowUp:
		return bossAssessmentFollowupStyle
	case model.SessionCategoryInProgress:
		return bossAssessmentWorkingStyle
	default:
		return bossMutedStyle
	}
}

func bossProjectSummaryText(project ProjectBrief, now time.Time) string {
	if summary := bestProjectSummary(project); summary != "" {
		return summary
	}
	if !project.LastActivity.IsZero() {
		return relativeAge(now, project.LastActivity)
	}
	return "-"
}

func bossSummaryStyle(project ProjectBrief) lipgloss.Style {
	if bestProjectSummary(project) == "" {
		return bossMutedStyle
	}
	return bossSummaryTextStyle
}

func compactAgentTaskTitle(task AgentTaskBrief) string {
	title := strings.TrimSpace(task.Title)
	if title == "" {
		title = strings.TrimSpace(task.ID)
	}
	if title == "" {
		return "agent task"
	}
	return title
}

// The narrow desk layout has six columns for the status.
const bossActionLabel = "action"

func bossAgentTaskStatusCell(task AgentTaskBrief) (string, lipgloss.Style) {
	switch model.NormalizeAgentTaskStatus(task.Status) {
	case model.AgentTaskStatusNeedsOwner:
		return bossActionLabel, bossAssessmentWaitingStyle
	case model.AgentTaskStatusWaiting:
		return "review", bossAssessmentWaitingStyle
	case model.AgentTaskStatusCompleted:
		return "done", bossAssessmentDoneStyle
	case model.AgentTaskStatusArchived:
		return "archived", bossMutedStyle
	default:
		if task.Provider != "" || strings.TrimSpace(task.SessionID) != "" {
			return "working", bossAssessmentWorkingStyle
		}
		return "active", bossAssessmentRunningStyle
	}
}

func bossEngineerActivityCell(activity ViewEngineerActivity, now time.Time) (string, lipgloss.Style) {
	status := strings.TrimSpace(activity.Status)
	switch status {
	case "stalled":
		return "stalled", bossAssessmentBlockedStyle
	case "waiting":
		return "waiting", bossAssessmentWaitingStyle
	case "finishing", "rechecking":
		if elapsed := bossEngineerActivityElapsedText(activity, now); elapsed != "" {
			return elapsed, bossAssessmentRunningStyle
		}
		return status, bossAssessmentRunningStyle
	default:
		if elapsed := bossEngineerActivityElapsedText(activity, now); elapsed != "" {
			return elapsed, bossAssessmentWorkingStyle
		}
		return "working", bossAssessmentWorkingStyle
	}
}

func bossEngineerActivitySummaryText(base string, activity ViewEngineerActivity, now time.Time) string {
	status := strings.TrimSpace(activity.Status)
	if status == "" {
		status = "working"
	}
	if elapsed := bossEngineerActivityElapsedText(activity, now); elapsed != "" {
		status += " " + elapsed
	}
	if summary := strings.TrimSpace(activity.Summary); summary != "" {
		base = summary
	}
	if strings.TrimSpace(base) == "" || base == "-" {
		return status
	}
	return status + " | " + base
}

func bossEngineerActivityElapsedText(activity ViewEngineerActivity, now time.Time) string {
	if activity.StartedAt.IsZero() || now.IsZero() {
		return ""
	}
	return bossRunningDuration(now.Sub(activity.StartedAt))
}

func bossAgentTaskSummaryText(task AgentTaskBrief, now time.Time) string {
	if summary := strings.TrimSpace(task.Summary); summary != "" {
		return summary
	}
	parts := make([]string, 0, 4)
	if taskID := strings.TrimSpace(task.ID); taskID != "" {
		parts = append(parts, taskID)
	}
	if provider := model.NormalizeSessionSource(task.Provider); provider != "" {
		label := string(provider)
		if session := strings.TrimSpace(task.SessionID); session != "" {
			label += " " + session
		}
		parts = append(parts, label)
	}
	if resources := compactAgentTaskResources(task.Resources); resources != "" {
		parts = append(parts, resources)
	}
	if len(parts) == 0 && !task.LastTouchedAt.IsZero() {
		parts = append(parts, "touched "+relativeAge(now, task.LastTouchedAt))
	}
	if len(parts) == 0 {
		return "open delegated task"
	}
	return strings.Join(parts, " | ")
}

func bossAttentionStatusLabel(status model.ProjectStatus) string {
	switch status {
	case model.StatusPossiblyStuck:
		return "stuck"
	default:
		return string(status)
	}
}

func bossStatusStyle(status model.ProjectStatus) lipgloss.Style {
	switch status {
	case model.StatusActive:
		return bossAssessmentDoneStyle
	case model.StatusPossiblyStuck:
		return bossAssessmentBlockedStyle
	default:
		return bossAssessmentWaitingStyle
	}
}

func (m Model) renderPanel(title, content string, width, height int) string {
	width = maxInt(12, width)
	height = maxInt(4, height)
	innerWidth := bossPanelInnerWidth(width)
	innerHeight := maxInt(1, height-2)
	bodyHeight := maxInt(0, innerHeight-2)
	titleLine := panelTitleStyle.Render(fitLine(title, innerWidth))
	body := fitWrappedBlock(content, innerWidth, bodyHeight)
	rendered := panelStyle.Width(bossPanelStyleWidth(width)).Height(innerHeight).Render(titleLine + "\n" + body)
	return fitRenderedBlock(rendered, width, height)
}

func (m Model) renderRawPanel(title, content string, width, height int) string {
	return m.renderRawPanelWithTitle(title, false, content, width, height)
}

func (m Model) renderRawPanelStyledTitle(title, content string, width, height int) string {
	return m.renderRawPanelWithTitle(title, true, content, width, height)
}

func (m Model) renderRawPanelWithTitle(title string, styledTitle bool, content string, width, height int) string {
	width = maxInt(12, width)
	height = maxInt(4, height)
	innerWidth := bossPanelInnerWidth(width)
	innerHeight := maxInt(1, height-2)
	titleLine := panelTitleStyle.Render(fitLine(title, innerWidth))
	if styledTitle {
		titleLine = fitStyledLine(title, innerWidth)
	}
	body := fitRenderedBlock(content, innerWidth, maxInt(0, innerHeight-2))
	rendered := panelStyle.Width(bossPanelStyleWidth(width)).Height(innerHeight).Render(titleLine + "\n" + body)
	return fitRenderedBlock(rendered, width, height)
}

func (m Model) renderTranscript(width int) string {
	width = maxInt(12, width)
	var blocks []string
	projectHighlights := m.chatProjectHighlights()
	if m.helpChat {
		projectHighlights = nil
	}
	activeTab := m.normalizedTranscriptTab()
	var lastFlowDate time.Time
	for _, message := range m.messages {
		if chatMessageIsLog(message) {
			continue
		}
		if activeTab == bossTranscriptTabChat && chatMessageIsFlow(message) {
			continue
		}
		if activeTab == bossTranscriptTabFlow && !chatMessageIsFlow(message) {
			continue
		}
		if activeTab == bossTranscriptTabFlow {
			if !message.At.IsZero() {
				msgDate := time.Date(message.At.Year(), message.At.Month(), message.At.Day(), 0, 0, 0, 0, message.At.Location())
				if !lastFlowDate.IsZero() && !msgDate.Equal(lastFlowDate) {
					blocks = append(blocks, bossMutedStyle.Render(fitLine(msgDate.Format("Monday, January 2, 2006"), width)))
				}
				lastFlowDate = msgDate
			}
			blocks = append(blocks, renderFlowNoticeMessage(message, width, projectHighlights))
			continue
		}
		if normalizeChatRole(message.Role) == "assistant" {
			blocks = append(blocks, m.renderAssistantChatMessage(message, width, projectHighlights))
			continue
		}
		blocks = append(blocks, m.renderUserMessage(message.Content, width, projectHighlights))
	}
	if m.sending && activeTab == bossTranscriptTabChat {
		if pending := m.renderStreamingAssistantMessage(m.streamingAssistantText, m.streamingToolCalls, width, m.spinnerFrame, projectHighlights); pending != "" {
			blocks = append(blocks, pending)
		}
	}
	if len(blocks) == 0 && activeTab == bossTranscriptTabFlow {
		blocks = append(blocks, bossMutedStyle.Render(fitLine("No flow notices yet.", width)))
	}
	return strings.Join(blocks, "\n")
}

func (m Model) chatProjectHighlights() []bossProjectTextHighlight {
	if len(m.snapshot.HotProjects) == 0 {
		return nil
	}
	seen := map[string]bool{}
	highlights := make([]bossProjectTextHighlight, 0, len(m.snapshot.HotProjects)*2)
	add := func(label, identity string) {
		label = strings.TrimSpace(label)
		identity = strings.TrimSpace(identity)
		if label == "" || identity == "" {
			return
		}
		key := label + "\x00" + identity
		if seen[key] {
			return
		}
		seen[key] = true
		highlights = append(highlights, bossProjectTextHighlight{Label: label, Identity: identity})
	}
	for _, project := range m.snapshot.HotProjects {
		identity := bossProjectBriefIdentity(project)
		add(project.Name, identity)
		add(compactProjectName(project), identity)
	}
	sort.SliceStable(highlights, func(i, j int) bool {
		return ansi.StringWidth(highlights[i].Label) > ansi.StringWidth(highlights[j].Label)
	})
	return highlights
}

func (m Model) activeEngineerActivities() []ViewEngineerActivity {
	out := make([]ViewEngineerActivity, 0, len(m.viewContext.EngineerActivities)+len(m.transientActivities))
	seen := map[string]bool{}
	for _, activity := range m.viewContext.EngineerActivities {
		if activity.Active {
			if key := viewEngineerActivityKey(activity); key != "" {
				seen[key] = true
			}
			out = append(out, activity)
		}
	}
	now := m.now()
	for _, activity := range m.transientActivities {
		if !activity.Active || transientEngineerActivityExpired(activity, now) {
			continue
		}
		key := viewEngineerActivityKey(activity)
		if key != "" && seen[key] {
			continue
		}
		if key != "" {
			seen[key] = true
		}
		out = append(out, activity)
	}
	return out
}

func viewEngineerActivityKey(activity ViewEngineerActivity) string {
	if taskID := strings.TrimSpace(activity.TaskID); taskID != "" {
		return "task:" + taskID
	}
	parts := []string{
		strings.TrimSpace(activity.Kind),
		strings.TrimSpace(activity.ProjectPath),
		strings.TrimSpace(string(model.NormalizeSessionSource(activity.Provider))),
		strings.TrimSpace(activity.SessionID),
	}
	if strings.Join(parts, "") == "" {
		return ""
	}
	return strings.Join(parts, "\x00")
}

func (m Model) now() time.Time {
	if m.nowFn != nil {
		return m.nowFn()
	}
	return time.Now()
}

func (m *Model) syncSummaryFlashes(next StateSnapshot) {
	now := m.now()
	if m.summaryFlashUntil == nil {
		m.summaryFlashUntil = map[string]time.Time{}
	}
	previous := map[string]ProjectBrief{}
	for _, project := range m.snapshot.HotProjects {
		if path := strings.TrimSpace(project.Path); path != "" {
			previous[path] = project
		}
	}
	for _, project := range next.HotProjects {
		path := strings.TrimSpace(project.Path)
		if path == "" {
			continue
		}
		if prev, ok := previous[path]; ok && bossSummaryFingerprint(prev) != bossSummaryFingerprint(project) {
			m.summaryFlashUntil[path] = now.Add(summaryFlashDuration)
			m.appendDeskEvent("project", "update", bossDeskTextWithDetail(compactProjectName(project), bestProjectSummary(project)))
		}
	}
	m.pruneSummaryFlashes()
}

func (m *Model) pruneSummaryFlashes() {
	if len(m.summaryFlashUntil) == 0 {
		return
	}
	now := m.now()
	for path, until := range m.summaryFlashUntil {
		if !until.IsZero() && !now.Before(until) {
			delete(m.summaryFlashUntil, path)
		}
	}
}

func (m Model) summaryFlashActive(projectPath string) bool {
	if len(m.summaryFlashUntil) == 0 {
		return false
	}
	until, ok := m.summaryFlashUntil[strings.TrimSpace(projectPath)]
	return ok && m.now().Before(until)
}

func bossSummaryFingerprint(project ProjectBrief) string {
	return bestProjectSummary(project)
}

var (
	clipboardTextReader           = clipboard.ReadAll
	clipboardTextWriter           = clipboard.WriteAll
	bossPanelBackground           = lipgloss.Color("#000000")
	helpChatSurfaceBackground     = lipgloss.Color("234")
	bossInputBackground           = lipgloss.Color("236")
	bossInputCursorLineBackground = lipgloss.Color("237")
	bossPanelAccent               = lipgloss.Color("81")
	bossPanelText                 = lipgloss.Color("252")
	bossHeaderStyle               = lipgloss.NewStyle().
					Foreground(lipgloss.Color("16")).
					Background(bossPanelAccent).
					Bold(true)
	panelStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(bossPanelAccent).
			Padding(0, 1).
			Foreground(bossPanelText).
			Background(bossPanelBackground)
	panelTitleStyle = lipgloss.NewStyle().
			Foreground(bossPanelAccent).
			Bold(true)
	bossTranscriptActiveTabStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("16")).Background(bossPanelAccent).Bold(true).Padding(0, 1)
	bossTranscriptInactiveTabStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Background(lipgloss.Color("238")).Padding(0, 1)
	bossTranscriptTabHotkeyStyle    = lipgloss.NewStyle().Foreground(bossPanelAccent).Background(bossPanelBackground).Bold(true)
	bossTranscriptTabHintStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Background(bossPanelBackground)
	bossMutedStyle                  = lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Background(bossPanelBackground)
	bossHotkeyStyle                 = lipgloss.NewStyle().Foreground(bossPanelAccent).Background(bossPanelBackground).Bold(true)
	bossProjectNameStyle            = lipgloss.NewStyle().Foreground(bossPanelText).Background(bossPanelBackground).Bold(true)
	bossTaskFlagStyle               = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Background(bossPanelBackground).Bold(true)
	bossTaskNameStyle               = lipgloss.NewStyle().Foreground(lipgloss.Color("229")).Background(bossPanelBackground).Bold(true)
	bossRepoWarningStyle            = lipgloss.NewStyle().Foreground(lipgloss.Color("178")).Background(bossPanelBackground).Bold(true)
	bossRepoDangerStyle             = lipgloss.NewStyle().Foreground(lipgloss.Color("203")).Background(bossPanelBackground).Bold(true)
	bossRepoConflictStyle           = lipgloss.NewStyle().Foreground(lipgloss.Color("141")).Background(bossPanelBackground).Bold(true)
	bossAssessmentDoneStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Background(bossPanelBackground).Bold(true)
	bossAssessmentBlockedStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("203")).Background(bossPanelBackground).Bold(true)
	bossAssessmentWaitingStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Background(bossPanelBackground).Bold(true)
	bossAssessmentFollowupStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("81")).Background(bossPanelBackground).Bold(true)
	bossAssessmentWorkingStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("229")).Background(bossPanelBackground).Bold(true)
	bossAssessmentPendingStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Background(bossPanelBackground).Bold(true)
	bossAssessmentRunningStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("81")).Background(bossPanelBackground).Bold(true)
	bossAssessmentFailedStyle       = lipgloss.NewStyle().Foreground(lipgloss.Color("203")).Background(bossPanelBackground).Bold(true)
	bossSummaryTextStyle            = lipgloss.NewStyle().Foreground(bossPanelText).Background(bossPanelBackground)
	bossSummaryFlashStyle           = lipgloss.NewStyle().Foreground(lipgloss.Color("16")).Background(lipgloss.Color("186")).Bold(true)
	bossAssistantMessageBackground  = bossPanelBackground
	bossUserMessageBackground       = bossPanelBackground
	bossAssistantMessageStyle       = lipgloss.NewStyle().Background(bossAssistantMessageBackground)
	bossAssistantPrefixStyle        = lipgloss.NewStyle().Foreground(bossPanelAccent).Background(bossAssistantMessageBackground).Bold(true)
	bossAssistantContinuationStyle  = lipgloss.NewStyle().Foreground(lipgloss.Color("238")).Background(bossAssistantMessageBackground)
	bossHandoffMessageStyle         = lipgloss.NewStyle().Background(bossPanelBackground)
	bossHandoffPrefixStyle          = lipgloss.NewStyle().Foreground(bossPanelAccent).Background(bossPanelBackground).Bold(true)
	bossHandoffContinuationStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("238")).Background(bossPanelBackground)
	bossHandoffText                 = lipgloss.Color("229")
	bossHandoffProjectLabelStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("117")).Background(bossPanelBackground).Bold(true)
	bossToolCallStyle               = lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Background(bossPanelBackground)
	bossUserMessageStyle            = lipgloss.NewStyle().Background(bossUserMessageBackground)
	bossUserPrefixStyle             = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Background(bossUserMessageBackground).Bold(true)
	bossUserContinuationPrefixStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("238")).Background(bossUserMessageBackground)
	bossInputShellStyle             = lipgloss.NewStyle().Background(bossInputBackground).Foreground(bossPanelText)
	helpChatAssistantMessageStyle   = lipgloss.NewStyle().Background(helpChatSurfaceBackground)
	helpChatAssistantPrefixStyle    = lipgloss.NewStyle().Foreground(bossPanelAccent).Background(helpChatSurfaceBackground).Bold(true)
	helpChatUserMessageStyle        = lipgloss.NewStyle().Background(helpChatSurfaceBackground)
	helpChatUserPrefixStyle         = lipgloss.NewStyle().Foreground(lipgloss.Color("214")).Background(helpChatSurfaceBackground).Bold(true)
	helpChatUserContStyle           = lipgloss.NewStyle().Foreground(lipgloss.Color("238")).Background(helpChatSurfaceBackground)
	helpChatMutedStyle              = lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Background(helpChatSurfaceBackground)
	helpChatToolCallStyle           = lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Background(helpChatSurfaceBackground)
	helpChatInputShellStyle         = lipgloss.NewStyle().Background(bossInputBackground).Foreground(bossPanelText).Padding(0, 1)
)

func bossPanelInnerWidth(width int) int {
	return maxInt(1, width-4)
}

func bossPanelStyleWidth(width int) int {
	return maxInt(1, width-2)
}

func styleBossTextarea(input *textarea.Model) {
	focused := input.FocusedStyle
	focused.Base = focused.Base.Background(bossInputBackground).Foreground(bossPanelText)
	focused.CursorLine = focused.CursorLine.Background(bossInputCursorLineBackground)
	focused.EndOfBuffer = focused.EndOfBuffer.Foreground(lipgloss.Color("238")).Background(bossInputBackground)
	focused.Placeholder = focused.Placeholder.Foreground(lipgloss.Color("240")).Background(bossInputBackground)
	focused.Prompt = focused.Prompt.Foreground(bossPanelAccent).Background(bossInputBackground).Bold(true)
	focused.Text = focused.Text.Foreground(bossPanelText).Background(bossInputBackground)

	blurred := input.BlurredStyle
	blurred.Base = blurred.Base.Background(bossInputBackground).Foreground(bossPanelText)
	blurred.CursorLine = blurred.CursorLine.Background(bossInputBackground)
	blurred.EndOfBuffer = blurred.EndOfBuffer.Foreground(lipgloss.Color("238")).Background(bossInputBackground)
	blurred.Placeholder = blurred.Placeholder.Foreground(lipgloss.Color("240")).Background(bossInputBackground)
	blurred.Prompt = blurred.Prompt.Foreground(lipgloss.Color("244")).Background(bossInputBackground).Bold(true)
	blurred.Text = blurred.Text.Foreground(bossPanelText).Background(bossInputBackground)

	input.FocusedStyle = focused
	input.BlurredStyle = blurred
}

func renderBossInput(input textarea.Model, width int) string {
	return renderBossInputBlock(input, input.View(), width)
}

func renderBossInputBlock(_ textarea.Model, editorView string, width int) string {
	return bossInputShellStyle.Width(width).Render(editorView)
}

func renderHelpChatInput(input textarea.Model, width, height int) string {
	return renderHelpChatInputBlock(input.View(), width, height)
}

func renderHelpChatInputWithSelection(input textarea.Model, sel *inputcomposer.SelectionState, width, height int) string {
	editorView := input.View()
	if sel != nil {
		input.SetWidth(maxInt(20, helpChatInputInnerWidth(width)))
		editorView = inputcomposer.RenderSelectionEditor(input, sel, inputcomposer.SelectionStyles{
			Line:        bossInputSelectionLineStyle,
			CursorLine:  bossInputSelectionCursorLineStyle,
			Range:       bossInputSelectionRangeStyle,
			Cursor:      bossInputSelectionCursorStyle,
			CursorRange: bossInputSelectionCursorRangeStyle,
		})
	}
	return renderHelpChatInputBlock(editorView, width, height)
}

func renderHelpChatInputBlock(editorView string, width, height int) string {
	width = maxInt(1, width)
	shell := helpChatInputShellStyle.Width(width)
	innerWidth := helpChatInputInnerWidth(width)
	body := fitRenderedBlock(editorView, innerWidth, height)
	rendered := shell.Render(body)
	return fitRenderedBlock(rendered, width, height)
}

func helpChatInputInnerWidth(width int) int {
	return maxInt(1, width-helpChatInputShellStyle.GetHorizontalPadding())
}

func panelHeightForRawLines(contentLines int) int {
	return maxInt(4, contentLines+4)
}

func panelHeightForWrappedContent(content string, width int) int {
	return panelHeightForRawLines(countWrappedBlockLines(content, width))
}

func attentionProjectLimit(height int) int {
	bodyHeight := maxInt(0, height-4)
	if bodyHeight <= 0 {
		return defaultAttentionProjectLimit
	}
	return clampInt(bodyHeight, defaultAttentionProjectLimit, hotProjectLimit)
}

func renderAssistantMessage(content string, width int) string {
	return renderAssistantMessageWithProjectHighlights(content, width, nil)
}

func renderAssistantMessageWithProjectHighlights(content string, width int, projectHighlights []bossProjectTextHighlight) string {
	return renderAssistantMessageWithPrefix(content, width, projectHighlights, "Boss> ")
}

func renderAssistantMessageWithPrefix(content string, width int, projectHighlights []bossProjectTextHighlight, prefix string) string {
	return renderAssistantMessageWithStyles(content, width, projectHighlights, prefix, bossAssistantPrefixStyle, bossAssistantContinuationStyle, bossAssistantMessageStyle)
}

func renderAssistantMessageWithStyles(content string, width int, projectHighlights []bossProjectTextHighlight, prefix string, prefixStyle, continuationStyle, lineStyle lipgloss.Style) string {
	return renderAssistantMessageWithStylesOptions(content, width, projectHighlights, prefix, prefixStyle, continuationStyle, lineStyle, "", false)
}

func renderAssistantMessageWithStylesOptions(content string, width int, projectHighlights []bossProjectTextHighlight, prefix string, prefixStyle, continuationStyle, lineStyle lipgloss.Style, bodyBackground lipgloss.Color, indentContinuation bool) string {
	return renderPrefixedMessageWithProjectHighlightsBackground(content, prefix, bossPanelText, bodyBackground, prefixStyle, continuationStyle, lineStyle, width, indentContinuation, nil, projectHighlights)
}

func renderAssistantChatMessage(message ChatMessage, width int, projectHighlights []bossProjectTextHighlight) string {
	return renderAssistantChatMessageWithPrefix(message, width, projectHighlights, "Boss> ")
}

func (m Model) renderAssistantChatMessage(message ChatMessage, width int, projectHighlights []bossProjectTextHighlight) string {
	if m.helpChat {
		return renderHelpAssistantChatMessage(message, width, projectHighlights, m.assistantMessagePrefix())
	}
	return renderAssistantChatMessageWithPrefix(message, width, projectHighlights, m.assistantMessagePrefix())
}

func renderHelpAssistantChatMessage(message ChatMessage, width int, projectHighlights []bossProjectTextHighlight, prefix string) string {
	return renderHelpAssistantMessage(message.Content, width, projectHighlights, prefix, handoffMessageHighlights(message.Content, message.Handoff))
}

func renderHelpAssistantMessage(content string, width int, projectHighlights []bossProjectTextHighlight, prefix string, highlights []prefixedMessageHighlight) string {
	width = maxInt(1, width)
	rendered := terminalmd.RenderBodyUnwrappedWithBackground(content, bossPanelText, helpChatSurfaceBackground, width)
	lines := strings.Split(rendered, "\n")
	if len(lines) == 0 {
		lines = []string{""}
	}
	if len(highlights) > 0 {
		lines[0] = applyPrefixedMessageHighlights(lines[0], highlights)
	}
	lines[0] = helpChatAssistantPrefixStyle.Render(prefix) + lines[0]
	rendered = terminalmd.WrapStyled(strings.Join(lines, "\n"), width)
	lines = strings.Split(rendered, "\n")
	if len(projectHighlights) > 0 {
		for i, line := range lines {
			lines[i] = applyProjectTextHighlights(line, projectHighlights)
		}
	}
	return renderMessageLines(strings.Join(lines, "\n"), helpChatAssistantMessageStyle, width)
}

func renderAssistantChatMessageWithPrefix(message ChatMessage, width int, projectHighlights []bossProjectTextHighlight, prefix string) string {
	return renderAssistantChatMessageWithStyles(message, width, projectHighlights, prefix, bossAssistantPrefixStyle, bossAssistantContinuationStyle, bossAssistantMessageStyle)
}

func renderAssistantChatMessageWithStyles(message ChatMessage, width int, projectHighlights []bossProjectTextHighlight, prefix string, prefixStyle, continuationStyle, lineStyle lipgloss.Style) string {
	return renderAssistantChatMessageWithStylesOptions(message, width, projectHighlights, prefix, prefixStyle, continuationStyle, lineStyle, "", false)
}

func renderAssistantChatMessageWithStylesOptions(message ChatMessage, width int, projectHighlights []bossProjectTextHighlight, prefix string, prefixStyle, continuationStyle, lineStyle lipgloss.Style, bodyBackground lipgloss.Color, indentContinuation bool) string {
	highlights := handoffMessageHighlights(message.Content, message.Handoff)
	if len(highlights) == 0 {
		return renderAssistantMessageWithStylesOptions(message.Content, width, projectHighlights, prefix, prefixStyle, continuationStyle, lineStyle, bodyBackground, indentContinuation)
	}
	return renderPrefixedMessageWithProjectHighlightsBackground(message.Content, prefix, bossPanelText, bodyBackground, prefixStyle, continuationStyle, lineStyle, width, indentContinuation, highlights, projectHighlights)
}

func renderFlowNoticeMessage(message ChatMessage, width int, projectHighlights []bossProjectTextHighlight) string {
	highlights := handoffMessageHighlights(message.Content, message.Handoff)
	prefix := "Flow> "
	if !message.At.IsZero() {
		prefix = message.At.Format("15:04:05") + " "
	}
	return renderPrefixedMessageWithProjectHighlights(message.Content, prefix, bossPanelText, bossToolCallStyle, bossAssistantContinuationStyle, bossAssistantMessageStyle, width, false, highlights, projectHighlights)
}

func renderStreamingAssistantMessage(content string, toolCalls []string, width, spinnerFrame int, projectHighlights []bossProjectTextHighlight) string {
	return renderStreamingAssistantMessageWithPrefix(content, toolCalls, width, spinnerFrame, projectHighlights, "Boss> ", "Chat")
}

func (m Model) renderStreamingAssistantMessage(content string, toolCalls []string, width, spinnerFrame int, projectHighlights []bossProjectTextHighlight) string {
	if m.helpChat {
		return renderHelpStreamingAssistantMessage(content, toolCalls, width, spinnerFrame, projectHighlights, m.assistantMessagePrefix(), m.chatSurfaceLabel())
	}
	return renderStreamingAssistantMessageWithPrefix(content, toolCalls, width, spinnerFrame, projectHighlights, m.assistantMessagePrefix(), m.chatSurfaceLabel())
}

func renderHelpStreamingAssistantMessage(content string, activity []string, width, spinnerFrame int, projectHighlights []bossProjectTextHighlight, prefix, label string) string {
	var blocks []string
	if activityBlock := renderTemporaryActivityWithStyle(activity, width, helpChatToolCallStyle, "Activity"); activityBlock != "" {
		blocks = append(blocks, activityBlock)
	}
	if strings.TrimSpace(content) != "" {
		blocks = append(blocks, renderHelpAssistantMessage(content, width, projectHighlights, prefix, nil))
	}
	if len(blocks) == 0 {
		label = strings.TrimSpace(label)
		if label == "" {
			label = "Chat"
		}
		blocks = append(blocks, helpChatMutedStyle.Render(fitLine(label+" is thinking "+spinnerDots(spinnerFrame), width)))
	}
	return strings.Join(blocks, "\n")
}

func renderStreamingAssistantMessageWithPrefix(content string, toolCalls []string, width, spinnerFrame int, projectHighlights []bossProjectTextHighlight, prefix, label string) string {
	return renderStreamingAssistantMessageWithStyles(content, toolCalls, width, spinnerFrame, projectHighlights, prefix, label, bossAssistantPrefixStyle, bossAssistantContinuationStyle, bossAssistantMessageStyle, bossMutedStyle, bossToolCallStyle)
}

func renderStreamingAssistantMessageWithStyles(content string, toolCalls []string, width, spinnerFrame int, projectHighlights []bossProjectTextHighlight, prefix, label string, prefixStyle, continuationStyle, lineStyle, mutedStyle, toolCallStyle lipgloss.Style) string {
	return renderStreamingAssistantMessageWithStylesOptions(content, toolCalls, width, spinnerFrame, projectHighlights, prefix, label, prefixStyle, continuationStyle, lineStyle, mutedStyle, toolCallStyle, "", false)
}

func renderStreamingAssistantMessageWithStylesOptions(content string, toolCalls []string, width, spinnerFrame int, projectHighlights []bossProjectTextHighlight, prefix, label string, prefixStyle, continuationStyle, lineStyle, mutedStyle, toolCallStyle lipgloss.Style, bodyBackground lipgloss.Color, indentContinuation bool) string {
	var blocks []string
	if toolBlock := renderTemporaryToolCallsWithStyle(toolCalls, width, toolCallStyle); toolBlock != "" {
		blocks = append(blocks, toolBlock)
	}
	if strings.TrimSpace(content) != "" {
		blocks = append(blocks, renderAssistantMessageWithStylesOptions(content, width, projectHighlights, prefix, prefixStyle, continuationStyle, lineStyle, bodyBackground, indentContinuation))
	}
	if len(blocks) == 0 {
		label = strings.TrimSpace(label)
		if label == "" {
			label = "Chat"
		}
		blocks = append(blocks, mutedStyle.Render(fitLine(label+" is thinking "+spinnerDots(spinnerFrame), width)))
	}
	return strings.Join(blocks, "\n")
}

func (m Model) assistantMessagePrefix() string {
	if m.helpChat {
		return "Chat> "
	}
	return "Boss> "
}

func (m Model) chatSurfaceLabel() string {
	if m.helpChat {
		return "Chat"
	}
	return "Chat"
}

func renderTemporaryToolCalls(toolCalls []string, width int) string {
	return renderTemporaryToolCallsWithStyle(toolCalls, width, bossToolCallStyle)
}

func renderTemporaryToolCallsWithStyle(toolCalls []string, width int, style lipgloss.Style) string {
	return renderTemporaryActivityWithStyle(toolCalls, width, style, "Tool calls")
}

func renderTemporaryActivityWithStyle(activity []string, width int, style lipgloss.Style, title string) string {
	if len(activity) == 0 {
		return ""
	}
	start := maxInt(0, len(activity)-4)
	lines := []string{strings.TrimSpace(title)}
	for _, call := range activity[start:] {
		if text := strings.TrimSpace(call); text != "" {
			lines = append(lines, "  "+text)
		}
	}
	for i, line := range lines {
		lines[i] = style.Render(fitLine(line, width))
	}
	return strings.Join(lines, "\n")
}

func formatAssistantToolCallStatus(event AssistantStreamEvent) string {
	call := strings.TrimSpace(event.ToolCall)
	if call == "" {
		return ""
	}
	switch strings.TrimSpace(event.ToolState) {
	case "running":
		return "tool: " + call
	case "done":
		return "done: " + call
	case "error":
		return "error: " + call
	default:
		return "tool: " + call
	}
}

func formatAssistantProgressStatus(event AssistantStreamEvent) string {
	progress := strings.TrimSpace(event.Progress)
	if progress == "" {
		return ""
	}
	switch strings.TrimSpace(event.ProgressState) {
	case "running":
		return "working: " + progress
	case "done":
		return "done: " + progress
	case "error":
		return "error: " + progress
	default:
		return progress
	}
}

func renderUserMessage(content string, width int, projectHighlights []bossProjectTextHighlight) string {
	return renderPrefixedMessageWithProjectHighlights(content, "You> ", bossPanelText, bossUserPrefixStyle, bossUserContinuationPrefixStyle, bossUserMessageStyle, width, true, nil, projectHighlights)
}

func (m Model) renderUserMessage(content string, width int, projectHighlights []bossProjectTextHighlight) string {
	if m.helpChat {
		return renderPrefixedMessageWithProjectHighlightsBackground(content, "You> ", bossPanelText, helpChatSurfaceBackground, helpChatUserPrefixStyle, helpChatUserContStyle, helpChatUserMessageStyle, width, true, nil, projectHighlights)
	}
	return renderUserMessage(content, width, projectHighlights)
}

func renderBossHandoffMessage(content string, width int) string {
	return renderPrefixedMessage(content, "Boss> ", bossHandoffText, bossHandoffPrefixStyle, bossHandoffContinuationStyle, bossHandoffMessageStyle, width, false)
}

type prefixedMessageHighlight struct {
	Start int
	End   int
	Style lipgloss.Style
}

func renderPrefixedMessage(content, prefix string, bodyColor lipgloss.Color, prefixStyle, continuationStyle, lineStyle lipgloss.Style, width int, indentContinuation bool) string {
	return renderPrefixedMessageWithHighlights(content, prefix, bodyColor, prefixStyle, continuationStyle, lineStyle, width, indentContinuation, nil)
}

func renderPrefixedMessageWithHighlights(content, prefix string, bodyColor lipgloss.Color, prefixStyle, continuationStyle, lineStyle lipgloss.Style, width int, indentContinuation bool, highlights []prefixedMessageHighlight) string {
	return renderPrefixedMessageWithProjectHighlights(content, prefix, bodyColor, prefixStyle, continuationStyle, lineStyle, width, indentContinuation, highlights, nil)
}

func renderPrefixedMessageWithProjectHighlights(content, prefix string, bodyColor lipgloss.Color, prefixStyle, continuationStyle, lineStyle lipgloss.Style, width int, indentContinuation bool, highlights []prefixedMessageHighlight, projectHighlights []bossProjectTextHighlight) string {
	return renderPrefixedMessageWithProjectHighlightsBackground(content, prefix, bodyColor, "", prefixStyle, continuationStyle, lineStyle, width, indentContinuation, highlights, projectHighlights)
}

func renderPrefixedMessageWithProjectHighlightsBackground(content, prefix string, bodyColor, bodyBackground lipgloss.Color, prefixStyle, continuationStyle, lineStyle lipgloss.Style, width int, indentContinuation bool, highlights []prefixedMessageHighlight, projectHighlights []bossProjectTextHighlight) string {
	contentWidth := maxInt(8, width-len(prefix))
	var rendered string
	if bodyBackground != "" {
		rendered = terminalmd.RenderBodyWithBackground(content, bodyColor, bodyBackground, contentWidth)
	} else {
		rendered = terminalmd.RenderBody(content, bodyColor, contentWidth)
	}
	lines := strings.Split(rendered, "\n")
	if len(lines) == 0 {
		lines = []string{""}
	}
	if len(highlights) > 0 {
		lines[0] = applyPrefixedMessageHighlights(lines[0], highlights)
	}
	if len(projectHighlights) > 0 {
		for i, line := range lines {
			lines[i] = applyProjectTextHighlights(line, projectHighlights)
		}
	}
	for i, line := range lines {
		if i == 0 {
			lines[i] = prefixStyle.Render(prefix) + line
			continue
		}
		if indentContinuation {
			lines[i] = continuationStyle.Render(strings.Repeat(" ", len(prefix))) + line
		}
	}
	return renderMessageLines(strings.Join(lines, "\n"), lineStyle, width)
}

type bossProjectTextHighlight struct {
	Label    string
	Identity string
}

func applyProjectTextHighlights(line string, projects []bossProjectTextHighlight) string {
	plain := ansi.Strip(line)
	if strings.TrimSpace(plain) == "" || len(projects) == 0 {
		return line
	}
	occupied := make([]bool, maxInt(0, ansi.StringWidth(plain)))
	var highlights []prefixedMessageHighlight
	for _, project := range projects {
		label := strings.TrimSpace(project.Label)
		identity := strings.TrimSpace(project.Identity)
		if label == "" || identity == "" {
			continue
		}
		searchFrom := 0
		for searchFrom < len(plain) {
			relative := strings.Index(plain[searchFrom:], label)
			if relative < 0 {
				break
			}
			startByte := searchFrom + relative
			endByte := startByte + len(label)
			searchFrom = endByte
			if !projectNameMentionBoundary(plain, startByte, endByte) {
				continue
			}
			startCell := ansi.StringWidth(plain[:startByte])
			endCell := startCell + ansi.StringWidth(label)
			if highlightCellsOccupied(occupied, startCell, endCell) {
				continue
			}
			markHighlightCells(occupied, startCell, endCell)
			highlights = append(highlights, prefixedMessageHighlight{
				Start: startCell,
				End:   endCell,
				Style: bossProjectIdentityStyle(identity, bossProjectNameStyle),
			})
		}
	}
	if len(highlights) == 0 {
		return line
	}
	return applyPrefixedMessageHighlights(line, highlights)
}

func projectNameMentionBoundary(text string, startByte, endByte int) bool {
	if startByte > 0 {
		before, _ := utf8.DecodeLastRuneInString(text[:startByte])
		if isProjectNameWordRune(before) {
			return false
		}
	}
	if endByte < len(text) {
		after, _ := utf8.DecodeRuneInString(text[endByte:])
		if isProjectNameWordRune(after) {
			return false
		}
	}
	return true
}

func isProjectNameWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func highlightCellsOccupied(occupied []bool, start, end int) bool {
	start = clampInt(start, 0, len(occupied))
	end = clampInt(end, start, len(occupied))
	for i := start; i < end; i++ {
		if occupied[i] {
			return true
		}
	}
	return false
}

func markHighlightCells(occupied []bool, start, end int) {
	start = clampInt(start, 0, len(occupied))
	end = clampInt(end, start, len(occupied))
	for i := start; i < end; i++ {
		occupied[i] = true
	}
}

func handoffMessageHighlights(content string, handoff *HandoffHighlight) []prefixedMessageHighlight {
	handoffValue, ok := normalizedHandoffHighlight(handoff)
	if !ok {
		handoffValue, ok = inferHandoffHighlight(content)
		if !ok {
			return nil
		}
	}
	lead := "Work on " + handoffValue.ProjectLabel + " is ready for review"
	content = strings.TrimSpace(content)
	if !strings.HasPrefix(content, lead) {
		return nil
	}
	trailer := strings.TrimPrefix(content, lead)
	if !(strings.HasPrefix(trailer, ":") || strings.HasPrefix(trailer, ".")) {
		return nil
	}
	labelStart := ansi.StringWidth("Work on ")
	labelEnd := labelStart + ansi.StringWidth(handoffValue.ProjectLabel)
	return []prefixedMessageHighlight{
		{Start: labelStart, End: labelEnd, Style: bossProjectIdentityStyle(handoffValue.ProjectLabel, bossHandoffProjectLabelStyle)},
	}
}

func inferHandoffHighlight(content string) (HandoffHighlight, bool) {
	content = strings.TrimSpace(content)
	rest, ok := strings.CutPrefix(content, "Work on ")
	if !ok {
		return HandoffHighlight{}, false
	}
	projectLabel, trailer, ok := strings.Cut(rest, " is ready for review")
	projectLabel = strings.TrimSpace(projectLabel)
	if !ok || projectLabel == "" || !(strings.HasPrefix(trailer, ":") || strings.HasPrefix(trailer, ".")) {
		return HandoffHighlight{}, false
	}
	return HandoffHighlight{ProjectLabel: projectLabel}, true
}

func normalizedHandoffHighlight(handoff *HandoffHighlight) (HandoffHighlight, bool) {
	if handoff == nil {
		return HandoffHighlight{}, false
	}
	out := HandoffHighlight{
		ProjectLabel: strings.TrimSpace(handoff.ProjectLabel),
	}
	if out.ProjectLabel == "" {
		out.ProjectLabel = "engineer session"
	}
	return out, true
}

func applyPrefixedMessageHighlights(line string, highlights []prefixedMessageHighlight) string {
	width := ansi.StringWidth(ansi.Strip(line))
	if width <= 0 {
		return line
	}
	for i := len(highlights) - 1; i >= 0; i-- {
		highlight := highlights[i]
		start := clampInt(highlight.Start, 0, width)
		end := clampInt(highlight.End, 0, width)
		if start >= end {
			continue
		}
		before := ansi.Cut(line, 0, start)
		selected := ansi.Strip(ansi.Cut(line, start, end))
		after := ansi.Cut(line, end, width)
		line = before + highlight.Style.Render(selected) + after
	}
	return line
}

func renderMessageLines(content string, style lipgloss.Style, width int) string {
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		line = ansi.Truncate(line, width, "")
		padding := maxInt(0, width-ansi.StringWidth(ansi.Strip(line)))
		lines[i] = style.Render(line)
		if padding > 0 {
			lines[i] += style.Render(strings.Repeat(" ", padding))
		}
	}
	return strings.Join(lines, "\n")
}

func spinnerDots(frame int) string {
	switch frame % 4 {
	case 0:
		return "."
	case 1:
		return ".."
	case 2:
		return "..."
	default:
		return ""
	}
}

func fitBlock(content string, width, height int) string {
	if height <= 0 {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i, line := range lines {
		lines[i] = fitLine(line, width)
	}
	return strings.Join(lines, "\n")
}

func fitWrappedBlock(content string, width, height int) string {
	if height <= 0 {
		return ""
	}
	lines := wrappedBlockLines(content, width)
	if len(lines) > height {
		lines = lines[:height]
	}
	for len(lines) < height {
		lines = append(lines, "")
	}
	for i, line := range lines {
		lines[i] = fitLine(line, width)
	}
	return strings.Join(lines, "\n")
}

func countBlockLines(content string) int {
	if content == "" {
		return 0
	}
	return strings.Count(strings.ReplaceAll(content, "\r\n", "\n"), "\n") + 1
}

func countWrappedBlockLines(content string, width int) int {
	return len(wrappedBlockLines(content, width))
}

func wrappedBlockLines(content string, width int) []string {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			lines = append(lines, "")
			continue
		}
		lines = append(lines, wrapText(line, width)...)
	}
	return lines
}

func fitLine(line string, width int) string {
	if width <= 0 {
		return ""
	}
	runes := []rune(strings.TrimRight(line, " "))
	if len(runes) > width {
		if width <= 3 {
			return string(runes[:width])
		}
		return string(runes[:width-3]) + "..."
	}
	return string(runes) + strings.Repeat(" ", width-len(runes))
}

func fitStyledLine(line string, width int) string {
	if width <= 0 {
		return ""
	}
	line = ansi.Truncate(line, width, "")
	if padding := width - ansi.StringWidth(ansi.Strip(line)); padding > 0 {
		line += strings.Repeat(" ", padding)
	}
	return line
}

func blockWidth(content string) int {
	width := 0
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		if w := ansi.StringWidth(ansi.Strip(line)); w > width {
			width = w
		}
	}
	return width
}

func fitRenderedBlock(content string, width, height int) string {
	if height <= 0 {
		return ""
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	for i, line := range lines {
		lines[i] = fitStyledLine(line, width)
	}
	blank := strings.Repeat(" ", maxInt(0, width))
	for len(lines) < height {
		lines = append(lines, blank)
	}
	return strings.Join(lines, "\n")
}

func wrapText(text string, width int) []string {
	width = maxInt(8, width)
	paragraphs := strings.Split(strings.ReplaceAll(strings.TrimSpace(text), "\r\n", "\n"), "\n")
	if len(paragraphs) == 0 {
		return []string{""}
	}
	var out []string
	for _, paragraph := range paragraphs {
		words := strings.Fields(paragraph)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := ""
		for _, word := range words {
			if line == "" {
				line = word
				continue
			}
			if len([]rune(line))+1+len([]rune(word)) > width {
				out = append(out, fitLine(line, width))
				line = word
				continue
			}
			line += " " + word
		}
		if line != "" {
			out = append(out, fitLine(line, width))
		}
	}
	return out
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
