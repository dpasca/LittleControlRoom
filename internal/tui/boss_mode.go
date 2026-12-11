package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	bossui "lcroom/internal/boss"
	"lcroom/internal/codexapp"
	"lcroom/internal/model"
	"lcroom/internal/projectrun"
	"lcroom/internal/service"

	tea "github.com/charmbracelet/bubbletea"
)

const (
	engineerNoticeArtifactLimit          = 4
	engineerNoticeSummarySentenceLimit   = 5
	engineerNoticeSummaryCharLimit       = 1200
	engineerNoticeReviewSentenceLimit    = 5
	engineerNoticeReviewSummaryCharLimit = 1600
)

type bossHostNotice struct {
	Content        string
	AnnounceInChat bool
	Handoff        *bossui.HandoffHighlight
}

type helpChatHostNoticePersistedMsg struct {
	err error
}

func (m Model) updateBossHostNotice(content string) (Model, tea.Cmd) {
	return m.recordBossHostNotice(bossHostNotice{Content: content})
}

func (m Model) updateBossHostChatNotice(content string) (Model, tea.Cmd) {
	return m.recordBossHostNotice(bossHostNotice{Content: content, AnnounceInChat: true})
}

func (m Model) recordBossHostNotice(notice bossHostNotice) (Model, tea.Cmd) {
	var ok bool
	notice, ok = normalizeBossHostNotice(notice)
	if !ok {
		return m, nil
	}
	if m.canDeliverBossHostNotice() {
		return m.deliverBossHostNotice(notice)
	}
	return m.queueBossHostNotice(notice)
}

func normalizeBossHostNotice(notice bossHostNotice) (bossHostNotice, bool) {
	content := strings.TrimSpace(notice.Content)
	if content == "" {
		return bossHostNotice{}, false
	}
	notice.Content = content
	return notice, true
}

func (m Model) canDeliverBossHostNotice() bool {
	return m.helpChatModelActive && m.helpChatModel.HostNoticesReady()
}

func (m Model) queueBossHostNotice(notice bossHostNotice) (Model, tea.Cmd) {
	m.pendingBossHostNotices = appendPendingBossHostNotice(m.pendingBossHostNotices, notice)
	return m, m.persistBossHostChatNoticeCmd(notice)
}

func (m Model) persistBossHostChatNoticeCmd(notice bossHostNotice) tea.Cmd {
	if !notice.AnnounceInChat || m.svc == nil {
		return nil
	}
	content := strings.TrimSpace(notice.Content)
	if content == "" {
		return nil
	}
	svc := m.svc
	parent := m.ctx
	at := m.currentTime()
	return func() tea.Msg {
		ctx := parent
		if ctx == nil {
			ctx = context.Background()
		}
		saveCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return helpChatHostNoticePersistedMsg{
			err: bossui.AppendAssistantNoticeToLatestHelpSession(saveCtx, svc, content, at),
		}
	}
}

func (m Model) deliverBossHostNotice(notice bossHostNotice) (Model, tea.Cmd) {
	m.helpChatModel = m.helpChatModel.WithViewContext(m.bossViewContext())
	updated, cmd := m.helpChatModel.Update(bossui.HostNoticeMsg{Content: notice.Content, AnnounceInChat: notice.AnnounceInChat, Handoff: notice.Handoff})
	m.helpChatModel = normalizeBossModel(updated)
	return m, cmd
}

func (m Model) drainPendingBossHostNotices() (Model, tea.Cmd) {
	if !m.helpChatModelActive || len(m.pendingBossHostNotices) == 0 || !m.helpChatModel.HostNoticesReady() {
		return m, nil
	}
	notices := append([]bossHostNotice(nil), m.pendingBossHostNotices...)
	m.pendingBossHostNotices = nil
	cmds := make([]tea.Cmd, 0, len(notices))
	for _, notice := range notices {
		var cmd tea.Cmd
		m, cmd = m.deliverBossHostNotice(notice)
		cmds = append(cmds, cmd)
	}
	return m, tea.Batch(cmds...)
}

func appendPendingBossHostNotice(notices []bossHostNotice, notice bossHostNotice) []bossHostNotice {
	notice.Content = strings.TrimSpace(notice.Content)
	if notice.Content == "" {
		return notices
	}
	if len(notices) > 0 && notices[len(notices)-1] == notice {
		return notices
	}
	notices = append(notices, notice)
	if len(notices) > 8 {
		notices = append([]bossHostNotice(nil), notices[len(notices)-8:]...)
	}
	return notices
}

type agentTaskEngineerReturnedMsg struct {
	projectPath string
	taskID      string
	label       string
	summary     string
	notice      string
	handoff     *bossui.HandoffHighlight
	snapshot    codexapp.Snapshot
	task        model.AgentTask
	err         error
	callbackErr error
	superseded  bool
}

type bossEngineerReturnedMsg struct {
	projectPath string
	label       string
	summary     string
	notice      string
	handoff     *bossui.HandoffHighlight
	snapshot    codexapp.Snapshot
}

func (m Model) bossViewContext() bossui.ViewContext {
	activeTabCount := len(m.projectsVisibleForPrivacy(m.allProjects))
	archivedCount := len(m.projectsVisibleForPrivacy(m.archivedProjects))
	view := bossui.ViewContext{
		Active:                true,
		Embedded:              true,
		Loading:               m.loading,
		AllProjectCount:       activeTabCount + archivedCount,
		VisibleProjectCount:   len(m.projectsVisibleForPrivacy(m.projects)),
		ActiveTabProjectCount: activeTabCount,
		ArchivedProjectCount:  archivedCount,
		FocusedPane:           string(m.focusedPane),
		SortMode:              string(m.sortMode),
		Visibility:            string(m.visibility),
		Filter:                strings.TrimSpace(m.projectFilter),
		Status:                strings.TrimSpace(m.status),
		PrivacyMode:           m.privacyMode,
		EngineerActivities:    m.bossEngineerActivities(),
		RuntimeContexts:       m.bossRuntimeContexts(),
	}
	if notice := processWarningSystemNoticeSummary(m.totalProcessWarningStats()); notice != "" {
		view.SystemNotices = append(view.SystemNotices, bossui.ViewSystemNotice{
			Code:     "process_suspicious",
			Severity: "warning",
			Summary:  notice,
			Count:    m.totalProcessWarningCount(),
		})
	}
	if notice := cpuSnapshotSystemNoticeSummary(m.cpuSnapshot, !m.privacyMode); notice != "" {
		view.SystemNotices = append(view.SystemNotices, bossui.ViewSystemNotice{
			Code:     "cpu_hot",
			Severity: "warning",
			Summary:  notice,
			Count:    cpuSnapshotHotProcessCount(m.cpuSnapshot),
		})
	}
	if m.browserAttention != nil {
		view.SystemNotices = append(view.SystemNotices, bossui.ViewSystemNotice{
			Code:     "browser_waiting",
			Severity: "warning",
			Summary:  bossBrowserAttentionNoticeSummary(*m.browserAttention),
			Count:    1,
		})
	}
	if m.questionNotify != nil {
		view.SystemNotices = append(view.SystemNotices, bossui.ViewSystemNotice{
			Code:     "engineer_input_waiting",
			Severity: "warning",
			Summary:  bossQuestionNoticeSummary(*m.questionNotify),
			Count:    1,
		})
	}
	return view
}

func (m Model) bossRuntimeContexts() []bossui.ViewRuntimeContext {
	const limit = 5
	contexts := make([]bossui.ViewRuntimeContext, 0, limit)
	seen := map[string]bool{}
	add := func(project model.ProjectSummary) {
		if len(contexts) >= limit {
			return
		}
		if m.privacyMode && project.CategoryPrivate {
			return
		}
		projectPath := filepath.Clean(strings.TrimSpace(project.Path))
		if projectPath == "" || projectPath == "." || seen[projectPath] {
			return
		}
		snapshot := m.projectRuntimeContextSnapshot(projectPath)
		if !runtimeDetailAvailable(project.RunCommand, snapshot) {
			return
		}
		contexts = append(contexts, bossRuntimeContextFromProject(project, snapshot))
		seen[projectPath] = true
	}
	if project, ok := m.selectedProject(); ok {
		add(project)
	}
	for _, project := range m.projects {
		add(project)
	}
	for _, project := range m.projectsVisibleForPrivacy(m.allProjects) {
		add(project)
	}
	return contexts
}

func bossRuntimeContextFromProject(project model.ProjectSummary, snapshot projectrun.Snapshot) bossui.ViewRuntimeContext {
	projectPath := filepath.Clean(strings.TrimSpace(project.Path))
	if projectPath == "." {
		projectPath = ""
	}
	primaryURL := runtimePrimaryURL(snapshot)
	additionalURLs := append([]string(nil), snapshot.AnnouncedURLs...)
	if primaryURL != "" && len(additionalURLs) > 0 && strings.TrimSpace(additionalURLs[0]) == primaryURL {
		additionalURLs = additionalURLs[1:]
	}
	return bossui.ViewRuntimeContext{
		ProjectPath:    projectPath,
		ProjectName:    projectNameForPicker(project, projectPath),
		Command:        effectiveRuntimeCommand(project.RunCommand, snapshot),
		Status:         bossRuntimePlainStatus(snapshot),
		PrimaryURL:     primaryURL,
		AdditionalURLs: additionalURLs,
		Ports:          append([]int(nil), snapshot.Ports...),
		Running:        snapshot.Running,
		Private:        project.CategoryPrivate,
	}
}

func bossRuntimePlainStatus(snapshot projectrun.Snapshot) string {
	switch {
	case snapshot.External && snapshot.Running:
		return "local listener"
	case snapshot.Running:
		return "running"
	case strings.TrimSpace(snapshot.LastError) != "":
		return "failed: " + strings.TrimSpace(snapshot.LastError)
	case snapshot.ExitCodeKnown:
		if snapshot.ExitCode == 0 {
			return "exited"
		}
		return fmt.Sprintf("exit %d", snapshot.ExitCode)
	case !snapshot.ExitedAt.IsZero():
		return "stopped"
	default:
		return "configured"
	}
}

func (m Model) bossEngineerActivities() []bossui.ViewEngineerActivity {
	activities := make([]bossui.ViewEngineerActivity, 0, len(m.openAgentTasks)+len(m.codexSnapshots))
	seen := map[string]bool{}
	for _, task := range m.openAgentTasks {
		if !agentTaskIsOpen(task) {
			continue
		}
		snapshot, ok := m.cachedAgentTaskSnapshot(task)
		if !ok {
			continue
		}
		activity, ok := bossAgentTaskActivityFromSnapshot(task, snapshot)
		if ok {
			seen[bossEngineerActivityKey(activity)] = true
			activities = append(activities, activity)
		}
	}
	for _, snapshot := range m.liveCodexSnapshots() {
		activity, ok := m.bossProjectEngineerActivityFromSnapshot(snapshot)
		if !ok {
			continue
		}
		key := bossEngineerActivityKey(activity)
		if seen[key] {
			continue
		}
		seen[key] = true
		activities = append(activities, activity)
	}
	return activities
}

func (m Model) cachedAgentTaskSnapshot(task model.AgentTask) (codexapp.Snapshot, bool) {
	path := strings.TrimSpace(task.WorkspacePath)
	if path == "" {
		return codexapp.Snapshot{}, false
	}
	snapshot, ok := m.codexCachedSnapshot(path)
	if !ok || !snapshot.Started || snapshot.Closed {
		return codexapp.Snapshot{}, false
	}
	provider := codexProviderFromSessionSource(task.Provider)
	if provider != "" && embeddedProvider(snapshot) != provider {
		return codexapp.Snapshot{}, false
	}
	return snapshot, true
}

func bossAgentTaskActivityFromSnapshot(task model.AgentTask, snapshot codexapp.Snapshot) (bossui.ViewEngineerActivity, bool) {
	if !bossEngineerSnapshotActive(snapshot) {
		return bossui.ViewEngineerActivity{}, false
	}
	return bossui.ViewEngineerActivity{
		Kind:        "agent_task",
		TaskID:      strings.TrimSpace(task.ID),
		ProjectPath: strings.TrimSpace(task.WorkspacePath),
		Title:       strings.TrimSpace(task.Title),
		Provider:    modelSessionSourceFromCodexProvider(embeddedProvider(snapshot)),
		SessionID:   strings.TrimSpace(snapshot.ThreadID),
		Status:      bossEngineerActivityStatus(snapshot),
		Summary:     liveEngineerActiveSummaryDetail(snapshot, model.ProjectSummary{Path: strings.TrimSpace(task.WorkspacePath)}),
		Active:      true,
		StartedAt:   bossEngineerActivityStartedAt(snapshot),
		LastEventAt: embeddedSnapshotActivityAt(snapshot),
	}, true
}

func (m Model) bossProjectEngineerActivityFromSnapshot(snapshot codexapp.Snapshot) (bossui.ViewEngineerActivity, bool) {
	if !bossEngineerSnapshotActive(snapshot) {
		return bossui.ViewEngineerActivity{}, false
	}
	projectPath := strings.TrimSpace(snapshot.ProjectPath)
	if projectPath == "" {
		return bossui.ViewEngineerActivity{}, false
	}
	title := filepath.Base(projectPath)
	project := model.ProjectSummary{Path: projectPath}
	if found, ok := m.projectSummaryByPathAllProjects(projectPath); ok {
		project = found
		title = projectNameForPicker(found, projectPath)
	}
	var todo bossTrackedTodo
	if tracked, ok := m.bossTrackedTodoForSnapshot(projectPath, snapshot); ok {
		todo = tracked
		title = bossTrackedTodoTargetLabel(title, tracked.ID, tracked.Label, tracked.Text)
	}
	return bossui.ViewEngineerActivity{
		Kind:        "project",
		ProjectPath: projectPath,
		Title:       strings.TrimSpace(title),
		TodoID:      todo.ID,
		TodoLabel:   strings.TrimSpace(todo.Label),
		TodoText:    strings.TrimSpace(todo.Text),
		Provider:    modelSessionSourceFromCodexProvider(embeddedProvider(snapshot)),
		SessionID:   strings.TrimSpace(snapshot.ThreadID),
		Status:      bossEngineerActivityStatus(snapshot),
		Summary:     liveEngineerActiveSummaryDetail(snapshot, project),
		Active:      true,
		StartedAt:   bossEngineerActivityStartedAt(snapshot),
		LastEventAt: embeddedSnapshotActivityAt(snapshot),
	}, true
}

func bossEngineerActivityKey(activity bossui.ViewEngineerActivity) string {
	return strings.Join([]string{
		strings.TrimSpace(activity.ProjectPath),
		strings.TrimSpace(string(model.NormalizeSessionSource(activity.Provider))),
		strings.TrimSpace(activity.SessionID),
	}, "\x00")
}

func bossEngineerActivityStartedAt(snapshot codexapp.Snapshot) time.Time {
	startedAt := snapshot.ActiveSince()
	if startedAt.IsZero() {
		startedAt = snapshot.LastBusyActivityAt
	}
	if startedAt.IsZero() {
		startedAt = snapshot.LastActivityAt
	}
	return startedAt
}

func bossEngineerSnapshotActive(snapshot codexapp.Snapshot) bool {
	if !snapshot.Started || snapshot.Closed {
		return false
	}
	if snapshot.Busy || strings.TrimSpace(snapshot.ActiveTurnID) != "" {
		return true
	}
	if snapshot.PendingApproval != nil || snapshot.PendingToolInput != nil || snapshot.PendingElicitation != nil {
		return true
	}
	switch snapshot.Phase {
	case codexapp.SessionPhaseRunning,
		codexapp.SessionPhaseFinishing,
		codexapp.SessionPhaseReconciling,
		codexapp.SessionPhaseStalled,
		codexapp.SessionPhaseExternal:
		return true
	default:
		return false
	}
}

func bossEngineerActivityStatus(snapshot codexapp.Snapshot) string {
	switch snapshot.Phase {
	case codexapp.SessionPhaseStalled:
		return "stalled"
	case codexapp.SessionPhaseFinishing:
		return "finishing"
	case codexapp.SessionPhaseReconciling:
		return "rechecking"
	case codexapp.SessionPhaseExternal:
		return "working elsewhere"
	}
	if snapshot.PendingApproval != nil || snapshot.PendingToolInput != nil || snapshot.PendingElicitation != nil {
		return "waiting"
	}
	if snapshot.BusyExternal {
		return "working elsewhere"
	}
	if snapshot.Busy || strings.TrimSpace(snapshot.ActiveTurnID) != "" {
		return "working"
	}
	if status := normalizedCodexStatus(snapshot.Status); status != "" {
		return status
	}
	return "working"
}

func (m Model) bossEngineerTurnCompletionHostNotice(projectPath string, hadPrev bool, prevSnapshot, snapshot codexapp.Snapshot) bossHostNotice {
	if !hadPrev || !bossEngineerSnapshotActive(prevSnapshot) || bossEngineerSnapshotActive(snapshot) {
		return bossHostNotice{}
	}
	label := m.bossEngineerCompletionLabel(projectPath, snapshot)
	output := latestEngineerTranscriptOutput(snapshot)
	if output != "" {
		return bossEngineerCompletionHostNotice(label, output)
	}
	return bossEngineerCompletionHostNotice(label, "")
}

func (m Model) handleBossEngineerTurnCompletion(projectPath string, hadPrev bool, prevSnapshot, snapshot codexapp.Snapshot) (Model, tea.Cmd) {
	if !hadPrev || !bossEngineerSnapshotActive(prevSnapshot) || bossEngineerSnapshotActive(snapshot) {
		return m, nil
	}
	session, _ := m.codexSession(projectPath)
	task, isAgentTask := m.agentTaskForProjectPath(projectPath)
	if isAgentTask && m.svc != nil {
		return m, m.markAgentTaskReadyForReviewCmd(projectPath, task, snapshot, session)
	}
	dispatchCmd := m.routeEngineerDispatchReplyCmd(projectPath, snapshot, session)
	if block, waiting := snapshotHumanBlock(projectPath, snapshot, m.currentTime()); waiting {
		updated, noticeCmd := m.recordBossHostNotice(bossHostNotice{Content: block.Notice(), AnnounceInChat: true})
		return updated, batchCmds(dispatchCmd, noticeCmd)
	}
	if latestEngineerTranscriptOutput(snapshot) == "" && session != nil {
		return m, batchCmds(dispatchCmd, m.bossEngineerCompletionNoticeCmd(projectPath, snapshot, session))
	}
	notice := m.bossEngineerTurnCompletionHostNotice(projectPath, hadPrev, prevSnapshot, snapshot)
	if strings.TrimSpace(notice.Content) == "" {
		return m, dispatchCmd
	}
	m, noticeCmd := m.recordBossHostNotice(notice)
	return m, batchCmds(dispatchCmd, noticeCmd)
}

func (m Model) markAgentTaskReadyForReviewCmd(projectPath string, task model.AgentTask, snapshot codexapp.Snapshot, session codexapp.Session) tea.Cmd {
	taskID := strings.TrimSpace(task.ID)
	if taskID == "" || m.svc == nil || m.svc.Store() == nil {
		return nil
	}
	label := bossAgentTaskCompletionLabel(task)
	svc := m.svc
	parent := m.ctx
	return func() tea.Msg {
		snapshot = freshEngineerCompletionSnapshot(projectPath, snapshot, session)
		summary := latestEngineerTranscriptReviewOutput(snapshot)
		notice := bossAgentTaskReviewNotice(label, summary)
		ctx := parent
		if ctx == nil {
			ctx = context.Background()
		}
		completeCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		if b, ok := snapshotHumanBlock(projectPath, snapshot, time.Now()); ok {
			if err := svc.Store().RecordHumanBlock(completeCtx, b); err != nil {
				return agentTaskEngineerReturnedMsg{projectPath: projectPath, taskID: taskID, err: err}
			}
		}
		var updated model.AgentTask
		var err error
		if task.Workflow.Enabled {
			updated, err = svc.SettleAgentTaskEngineerTurn(completeCtx, task, snapshot)
		} else {
			updated, err = svc.MarkAgentTaskReadyForReview(completeCtx, taskID, summary)
		}
		if errors.Is(err, service.ErrAgentTaskRunSuperseded) {
			// A follow-up started a newer run; it will hand off on its own.
			return agentTaskEngineerReturnedMsg{
				projectPath: strings.TrimSpace(projectPath), taskID: taskID, label: label,
				snapshot: snapshot, task: updated, superseded: true,
			}
		}
		if updated.Status == model.AgentTaskStatusNeedsOwner {
			notice = updated.Summary
			summary = updated.Summary
		}
		var callbackErr error
		if err == nil {
			updated, callbackErr = svc.QueueAgentTaskResultCallback(completeCtx, taskID)
		}
		return agentTaskEngineerReturnedMsg{
			projectPath: strings.TrimSpace(projectPath),
			taskID:      taskID,
			label:       label,
			summary:     summary,
			notice:      notice,
			handoff:     bossEngineerCompletionHandoff(label),
			snapshot:    snapshot,
			task:        updated,
			err:         err,
			callbackErr: callbackErr,
		}
	}
}

func (m Model) bossEngineerCompletionNoticeCmd(projectPath string, snapshot codexapp.Snapshot, session codexapp.Session) tea.Cmd {
	projectPath = strings.TrimSpace(projectPath)
	if projectPath == "" || session == nil {
		return nil
	}
	label := m.bossEngineerCompletionLabel(projectPath, snapshot)
	return func() tea.Msg {
		snapshot = freshEngineerCompletionSnapshot(projectPath, snapshot, session)
		summary := latestEngineerTranscriptOutput(snapshot)
		return bossEngineerReturnedMsg{
			projectPath: projectPath,
			label:       label,
			summary:     summary,
			notice:      bossEngineerCompletionNotice(label, summary),
			handoff:     bossEngineerCompletionHandoff(label),
			snapshot:    snapshot,
		}
	}
}

func freshEngineerCompletionSnapshot(projectPath string, snapshot codexapp.Snapshot, session codexapp.Session) codexapp.Snapshot {
	projectPath = strings.TrimSpace(projectPath)
	snapshot = snapshotWithCompletionProjectPath(projectPath, snapshot)
	if session == nil {
		return snapshot
	}
	fresh := snapshotWithCompletionProjectPath(projectPath, session.Snapshot())
	if fresh.TranscriptRevision > snapshot.TranscriptRevision || len(fresh.Entries) > len(snapshot.Entries) {
		return fresh
	}
	snapshotOutput := latestEngineerDispatchOutput(snapshot)
	freshOutput := latestEngineerDispatchOutput(fresh)
	if snapshotOutput == "" && freshOutput != "" {
		return fresh
	}
	if fresh.TranscriptRevision == snapshot.TranscriptRevision &&
		len(fresh.Entries) == len(snapshot.Entries) &&
		freshOutput != "" &&
		freshOutput != snapshotOutput {
		return fresh
	}
	return snapshot
}

func snapshotWithCompletionProjectPath(projectPath string, snapshot codexapp.Snapshot) codexapp.Snapshot {
	if strings.TrimSpace(snapshot.ProjectPath) == "" {
		snapshot.ProjectPath = strings.TrimSpace(projectPath)
	}
	return snapshot
}

func bossAgentTaskReviewNotice(label, output string) string {
	if strings.TrimSpace(output) == "" {
		return bossEngineerCompletionNotice(label, "I don't have a useful summary yet.")
	}
	return bossEngineerCompletionNotice(label, output)
}

func bossAgentTaskCompletionLabel(task model.AgentTask) string {
	if title := strings.TrimSpace(task.Title); title != "" {
		return title
	}
	if id := strings.TrimSpace(task.ID); id != "" {
		return id
	}
	return "agent task"
}

func bossEngineerCompletionNotice(label, output string) string {
	label = strings.TrimSpace(label)
	if label == "" {
		label = "engineer session"
	}
	output = strings.TrimSpace(output)
	if output != "" {
		return "Work on " + label + " is ready for review: " + output
	}
	return "Work on " + label + " is ready for review."
}

func bossEngineerCompletionHostNotice(label, output string) bossHostNotice {
	return bossHostNotice{
		Content:        bossEngineerCompletionNotice(label, output),
		AnnounceInChat: true,
		Handoff:        bossEngineerCompletionHandoff(label),
	}
}

func bossEngineerCompletionHandoff(label string) *bossui.HandoffHighlight {
	label = strings.TrimSpace(label)
	if label == "" {
		label = "engineer session"
	}
	return &bossui.HandoffHighlight{ProjectLabel: label}
}

func (m Model) bossEngineerCompletionLabel(projectPath string, snapshot codexapp.Snapshot) string {
	projectPath = strings.TrimSpace(projectPath)
	trackedTodo, hasTrackedTodo := m.bossTrackedTodoForSnapshot(projectPath, snapshot)
	if task, ok := m.agentTaskForProjectPath(projectPath); ok {
		if title := strings.TrimSpace(task.Title); title != "" {
			return title
		}
		if id := strings.TrimSpace(task.ID); id != "" {
			return id
		}
	}
	if project, ok := m.projectSummaryByPathAllProjects(projectPath); ok {
		if name := projectNameForPicker(project, projectPath); strings.TrimSpace(name) != "" {
			if hasTrackedTodo {
				return bossTrackedTodoTargetLabel(name, trackedTodo.ID, trackedTodo.Label, trackedTodo.Text)
			}
			return name
		}
	}
	if base := strings.TrimSpace(filepath.Base(projectPath)); base != "" && base != "." && base != string(filepath.Separator) {
		if hasTrackedTodo {
			return bossTrackedTodoTargetLabel(base, trackedTodo.ID, trackedTodo.Label, trackedTodo.Text)
		}
		return base
	}
	if projectPath != "" {
		if hasTrackedTodo {
			return bossTrackedTodoTargetLabel(projectPath, trackedTodo.ID, trackedTodo.Label, trackedTodo.Text)
		}
		return projectPath
	}
	return "engineer session"
}

func latestEngineerTranscriptOutput(snapshot codexapp.Snapshot) string {
	return latestEngineerTranscriptOutputWithSentences(snapshot, engineerNoticeSummarySentenceLimit, engineerNoticeSummaryCharLimit)
}

func latestEngineerTranscriptReviewOutput(snapshot codexapp.Snapshot) string {
	return latestEngineerTranscriptOutputWithSentences(snapshot, engineerNoticeReviewSentenceLimit, engineerNoticeReviewSummaryCharLimit)
}

func latestEngineerTranscriptOutputWithSentences(snapshot codexapp.Snapshot, sentenceLimit, charLimit int) string {
	for i := len(snapshot.Entries) - 1; i >= 0; i-- {
		entry := snapshot.Entries[i]
		if entry.Kind != codexapp.TranscriptAgent && entry.Kind != codexapp.TranscriptPlan {
			continue
		}
		text := strings.TrimSpace(firstNonEmptyTrimmed(entry.DisplayText, entry.Text))
		if text == "" {
			continue
		}
		summary := cleanEngineerNoticeSummary(compactEngineerNoticeText(engineerNoticeSummaryText(text, sentenceLimit), charLimit))
		if !engineerNoticeHasUsefulDetail(summary) {
			return ""
		}
		return engineerNoticeWithEssentialArtifacts(summary, text, engineerNoticeArtifactLimit)
	}
	return ""
}

func engineerNoticeHasUsefulDetail(text string) bool {
	text = strings.TrimSpace(text)
	return len([]rune(text)) >= 16 && strings.Contains(text, " ")
}

func engineerNoticeSummaryText(text string, sentenceLimit int) string {
	sentenceLimit = max(1, sentenceLimit)
	if engineerNoticeContainsFence(text) {
		for _, paragraph := range engineerNoticeProseParagraphs(text) {
			for _, sentence := range engineerNoticeSentences(paragraph) {
				if engineerNoticeSentenceHasUsefulDetail(sentence) {
					return sentence
				}
			}
		}
		return ""
	}

	var thinFallback string
	for _, paragraph := range engineerNoticeProseParagraphs(text) {
		var sentences []string
		for _, sentence := range engineerNoticeSentences(paragraph) {
			if !engineerNoticeSentenceHasUsefulDetail(sentence) {
				continue
			}
			sentences = append(sentences, sentence)
			if len(sentences) >= sentenceLimit {
				break
			}
		}
		if len(sentences) == 0 {
			continue
		}
		summary := strings.Join(sentences, " ")
		if !engineerNoticeSummaryIsThin(summary) {
			return summary
		}
		if thinFallback == "" {
			thinFallback = summary
		}
	}
	if thinFallback != "" {
		return thinFallback
	}
	return strings.TrimSpace(strings.ReplaceAll(text, "`", ""))
}

func engineerNoticeSentenceHasUsefulDetail(text string) bool {
	return engineerNoticeHasUsefulDetail(cleanEngineerNoticeSummary(text))
}

func engineerNoticeSummaryIsThin(text string) bool {
	return len(strings.Fields(strings.TrimSpace(text))) < 4
}

func engineerNoticeWithEssentialArtifacts(summary, text string, limit int) string {
	lines := engineerNoticeArtifactLines(text, limit)
	if len(lines) == 0 {
		return summary
	}
	return summary + "\n\nOutputs:\n" + strings.Join(lines, "\n")
}

func engineerNoticeArtifactLines(text string, limit int) []string {
	if limit <= 0 {
		return nil
	}
	prose := strings.Join(engineerNoticeProseParagraphs(text), "\n\n")
	targets := codexArtifactOpenTargetsFromMarkdown(prose)
	if len(targets) == 0 {
		return nil
	}
	targets = rankEngineerNoticeArtifactTargets(targets)
	lines := make([]string, 0, min(limit, len(targets)))
	for _, target := range targets {
		path := strings.TrimSpace(target.Path)
		if path == "" {
			continue
		}
		label := strings.TrimSpace(target.Label)
		if label == "" {
			label = filepath.Base(path)
		}
		if label == "" || label == "." || label == string(filepath.Separator) {
			label = path
		}
		lines = append(lines, "- "+markdownLinkText(label, path))
		if len(lines) >= limit {
			break
		}
	}
	return lines
}

type engineerNoticeArtifactCandidate struct {
	target codexArtifactOpenTarget
	score  int
	index  int
}

func rankEngineerNoticeArtifactTargets(targets []codexArtifactOpenTarget) []codexArtifactOpenTarget {
	if len(targets) == 0 {
		return nil
	}
	candidates := make([]engineerNoticeArtifactCandidate, 0, len(targets))
	for i, target := range targets {
		score := engineerNoticeArtifactScore(target)
		if score <= 0 {
			continue
		}
		candidates = append(candidates, engineerNoticeArtifactCandidate{
			target: target,
			score:  score,
			index:  i,
		})
	}
	if len(candidates) == 0 {
		return nil
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score == candidates[j].score {
			return candidates[i].index < candidates[j].index
		}
		return candidates[i].score > candidates[j].score
	})
	out := make([]codexArtifactOpenTarget, 0, len(candidates))
	for _, candidate := range candidates {
		out = append(out, candidate.target)
	}
	return out
}

func engineerNoticeArtifactScore(target codexArtifactOpenTarget) int {
	path := strings.TrimSpace(target.Path)
	switch strings.TrimSpace(target.Kind) {
	case "image", "video", "audio":
		return 100
	case "pdf", "sheet", "deck", "html", "archive":
		return 90
	case "doc":
		if engineerNoticePathLooksGeneratedDoc(path) {
			return 80
		}
		return 0
	case "url":
		return 70
	case "source":
		if engineerNoticePathLooksGeneratedDoc(path) && codexArtifactKindForPath(path) == "doc" {
			return 75
		}
		return 0
	case "file":
		return 0
	default:
		if engineerNoticePathLooksSourceOrConfig(path) {
			return 0
		}
		return 20
	}
}

func engineerNoticePathLooksGeneratedDoc(path string) bool {
	for _, segment := range engineerNoticePathSegments(path) {
		switch segment {
		case "docs", "doc", "reports", "report", "captures", "capture", "exports", "export", "artifacts", "artifact", "screenshots", "screenshot", "images", "image", "media":
			return true
		}
	}
	base := strings.ToLower(strings.TrimSpace(filepath.Base(path)))
	switch {
	case base == "report.md", base == "results.md", base == "output.md", base == "summary.md":
		return true
	case strings.HasSuffix(base, "-report.md"), strings.HasSuffix(base, "_report.md"), strings.HasSuffix(base, "-results.md"), strings.HasSuffix(base, "_results.md"):
		return true
	}
	return false
}

func engineerNoticePathLooksSourceOrConfig(path string) bool {
	ext := strings.ToLower(filepath.Ext(strings.TrimSpace(path)))
	switch ext {
	case ".go", ".py", ".js", ".jsx", ".ts", ".tsx", ".mjs", ".cjs", ".java", ".kt", ".kts", ".rs", ".c", ".cc", ".cpp", ".h", ".hpp", ".cs", ".rb", ".php", ".swift", ".scala", ".sh", ".bash", ".zsh", ".fish", ".sql", ".graphql", ".gql", ".proto", ".yaml", ".yml", ".toml", ".json", ".xml", ".css", ".scss", ".sass", ".less", ".lock", ".mod", ".sum":
		return true
	}
	for _, segment := range engineerNoticePathSegments(path) {
		switch segment {
		case "internal", "cmd", "pkg", "src", "app", "components", "lib", "scripts", "test", "tests", "__tests__", "node_modules", "vendor":
			return true
		}
	}
	return false
}

func engineerNoticePathSegments(path string) []string {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil
	}
	path = strings.Trim(path, "<>")
	path = filepath.ToSlash(path)
	rawSegments := strings.Split(path, "/")
	segments := make([]string, 0, len(rawSegments))
	for _, segment := range rawSegments {
		segment = strings.ToLower(strings.TrimSpace(segment))
		if segment == "" || segment == "." {
			continue
		}
		segments = append(segments, segment)
	}
	return segments
}

func markdownLinkText(label, target string) string {
	label = strings.TrimSpace(label)
	target = strings.TrimSpace(target)
	if label == "" {
		label = target
	}
	if target == "" {
		return label
	}
	return "[" + label + "](" + markdownLinkTarget(target) + ")"
}

func markdownLinkTarget(target string) string {
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	if strings.ContainsAny(target, " \t\r\n()") {
		return "<" + target + ">"
	}
	return target
}

func engineerNoticeContainsFence(text string) bool {
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "``") {
			return true
		}
	}
	return false
}

func engineerNoticeProseParagraphs(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(text, "\n")
	outLines := make([]string, 0, len(lines))
	inFence := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "``") {
			if !fenceMarkerClosesOnSameLine(trimmed) {
				inFence = !inFence
			}
			continue
		}
		if inFence {
			continue
		}
		outLines = append(outLines, strings.ReplaceAll(line, "`", ""))
	}
	paragraphs := strings.Split(strings.Join(outLines, "\n"), "\n\n")
	out := make([]string, 0, len(paragraphs))
	for _, paragraph := range paragraphs {
		paragraph = strings.TrimSpace(paragraph)
		if paragraph != "" {
			out = append(out, paragraph)
		}
	}
	return out
}

func fenceMarkerClosesOnSameLine(line string) bool {
	if !(strings.HasPrefix(line, "```") || strings.HasPrefix(line, "``")) {
		return false
	}
	return len(line) > 3 && (strings.HasSuffix(line, "```") || strings.HasSuffix(line, "``"))
}

func engineerNoticeSentences(text string) []string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if text == "" {
		return nil
	}
	sentences := []string{}
	start := 0
	for i, r := range text {
		if r != '.' && r != '!' && r != '?' {
			continue
		}
		end := i + len(string(r))
		if end < len(text) {
			next, _ := utf8.DecodeRuneInString(text[end:])
			if next != utf8.RuneError && !unicode.IsSpace(next) {
				continue
			}
		}
		sentence := strings.TrimSpace(text[start:end])
		if sentence != "" {
			sentences = append(sentences, sentence)
		}
		start = end
		for start < len(text) && text[start] == ' ' {
			start++
		}
	}
	if len(sentences) == 0 {
		return []string{text}
	}
	return sentences
}

func compactEngineerNoticeText(text string, limit int) string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	if limit <= 0 || len(text) <= limit {
		return text
	}
	if limit <= 1 {
		return text[:compactTextCutAtUTF8Boundary(text, limit)]
	}
	cut := compactTextCutAtUTF8Boundary(text, limit-1)
	cut = compactTextCutPreservingMarkdownLinks(text, cut)
	if cut >= len(text) {
		return text
	}
	return strings.TrimSpace(text[:cut]) + "..."
}

func cleanEngineerNoticeSummary(text string) string {
	text = strings.Join(strings.Fields(strings.TrimSpace(text)), " ")
	text = strings.TrimRight(text, " \t\r\n:;,")
	text = strings.TrimSpace(text)
	if text == "" || strings.HasSuffix(text, "...") || strings.HasSuffix(text, "…") {
		return text
	}
	last := text[len(text)-1]
	if last == '.' || last == '!' || last == '?' {
		return text
	}
	return text + "."
}

func compactTextCutAtUTF8Boundary(text string, cut int) int {
	if cut <= 0 {
		return 0
	}
	if cut >= len(text) {
		return len(text)
	}
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return cut
}

func compactTextCutPreservingMarkdownLinks(text string, cut int) int {
	if cut <= 0 || cut >= len(text) {
		return cut
	}
	offset := 0
	for offset < len(text) {
		idx := strings.IndexByte(text[offset:], '[')
		if idx < 0 {
			return cut
		}
		start := offset + idx
		if start >= cut {
			return cut
		}
		_, _, consumed, ok := parseCodexMarkdownLink(text[start:])
		if !ok {
			offset = start + 1
			continue
		}
		end := start + consumed
		if cut > start && cut < end {
			return end
		}
		offset = max(start+1, end)
	}
	return cut
}

func bossBrowserAttentionNoticeSummary(notify browserAttentionNotification) string {
	projectName := strings.TrimSpace(notify.ProjectName)
	if projectName == "" {
		projectName = strings.TrimSpace(notify.ProjectPath)
	}
	source := notify.Activity.SourceLabel()
	if source == "" {
		source = "browser"
	}
	summary := strings.TrimSpace(notify.Activity.Summary())
	if summary == "" {
		summary = source + " is waiting for user input."
	}
	if projectName != "" {
		summary = projectName + ": " + summary
	}
	if notify.canOpenBrowser() {
		return summary + " The managed browser can be shown for this same engineer session."
	}
	return summary + " Open the engineer session to review it."
}

func bossQuestionNoticeSummary(notify questionNotification) string {
	projectName := strings.TrimSpace(notify.ProjectName)
	if projectName == "" {
		projectName = strings.TrimSpace(notify.ProjectPath)
	}
	summary := strings.TrimSpace(notify.Summary)
	if summary == "" {
		summary = notify.Provider.Label() + " is waiting for user input."
	}
	if projectName != "" {
		return projectName + ": " + summary
	}
	return summary
}

func normalizeBossModel(model tea.Model) bossui.Model {
	switch typed := model.(type) {
	case bossui.Model:
		return typed
	case *bossui.Model:
		if typed == nil {
			panic("Chat update returned nil *boss.Model")
		}
		return *typed
	default:
		panic(fmt.Sprintf("Chat update returned unsupported model type %T", model))
	}
}
