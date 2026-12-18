package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/service"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

const codexCleanupDeleteTimeout = 30 * time.Minute
const codexCleanupAuditTimeout = 2 * time.Minute

func formatCodexCleanupBytes(size int64) string {
	if size < 0 {
		size = 0
	}
	if size >= 1024*1024*1024 {
		return fmt.Sprintf("%.1f GiB", float64(size)/(1024*1024*1024))
	}
	return formatUpdateBytes(size)
}

type codexCleanupDialogState struct {
	Provider         codexapp.Provider
	Category         service.CodexCleanupCategory
	InactiveDays     int
	IncludeNewest    bool
	Focus            codexCleanupFocus
	Dropdown         bool
	OptionIndex      int
	ReviewDelete     bool
	AuditGeneration  int
	AuditCancel      context.CancelFunc
	Audit            service.CodexCleanupAudit
	Overview         service.CodexCleanupOverview
	LCRStorage       *service.LCRStorageUsage
	Customizing      bool
	RetainedByFolder bool
	RetainedReasons  []service.CodexCleanupRetainedGroup
	Selected         int
	ShowRetained     bool
	RetainedIndex    int
	SortMode         int
	Chosen           map[string]bool
	Loading          bool
	Confirming       bool
	Deleting         bool
	Backgrounded     bool
	Finished         bool
	Aborted          bool
	Queue            []service.CodexCleanupWorktreeGroup
	QueueIndex       int
	Results          []codexCleanupDeleteResult
	Cancel           context.CancelFunc
	CancelRequested  bool
	ErrorMessage     string
	Progress         *atomic.Pointer[codexCleanupProgressSnapshot]
	StartedAt        time.Time
	Batch            *codexCleanupBatch
	DiskFreeAfter    *uint64
}

type codexCleanupProgressSnapshot struct {
	service.CodexCleanupProgress
	UpdatedAt  time.Time
	GroupIndex int
}

func (d *codexCleanupDialogState) progressSnapshot() codexCleanupProgressSnapshot {
	if d.Progress != nil {
		if p := d.Progress.Load(); p != nil {
			if d.Batch == nil || p.GroupIndex == d.QueueIndex {
				return *p
			}
			return codexCleanupProgressSnapshot{UpdatedAt: p.UpdatedAt}
		}
	}
	return codexCleanupProgressSnapshot{UpdatedAt: d.StartedAt}
}

type codexCleanupDeleteResult struct {
	Group    service.CodexCleanupWorktreeGroup
	Result   service.DeleteCodexCleanupWorktreeResult
	Canceled bool
	Err      error
}

type codexCleanupAuditMsg struct {
	owner      *codexCleanupDialogState
	generation int
	audit      service.CodexCleanupAudit
	overview   service.CodexCleanupOverview
	lcrStorage *service.LCRStorageUsage
	err        error
}

type codexCleanupDeleteMsg struct {
	diskFreeAfter *uint64
	group         service.CodexCleanupWorktreeGroup
	result        service.DeleteCodexCleanupWorktreeResult
	err           error
	batch         *codexCleanupBatch
	done          bool
}

func (m Model) openCodexCleanup() (tea.Model, tea.Cmd) {
	return m.openSessionCleanup(codexapp.ProviderCodex)
}

func (m Model) openSessionCleanup(provider codexapp.Provider) (tea.Model, tea.Cmd) {
	if dialog := m.codexCleanup; dialog != nil {
		m.filterCodexCleanupForPrivacy()
		dialog.Backgrounded = false
		switch {
		case dialog.Deleting && dialog.CancelRequested:
			m.status = dialog.Provider.Label() + " cleanup is stopping; waiting for post-delete verification"
		case dialog.Deleting:
			m.status = fmt.Sprintf(dialog.Provider.Label()+" cleanup %d/%d in progress; b hides it, Esc aborts", dialog.QueueIndex+1, len(dialog.Queue))
		case dialog.Finished && dialog.Aborted:
			m.status = dialog.Provider.Label() + " cleanup aborted; report open"
		case dialog.Finished:
			m.status = dialog.Provider.Label() + " cleanup report open"
		}
		return m, nil
	}
	m.codexCleanup = &codexCleanupDialogState{
		Provider:     provider,
		Category:     service.CodexCleanupOrphaned,
		InactiveDays: 7,
		Focus:        cleanupFocusCategory,
		Chosen:       make(map[string]bool),
		Loading:      true,
	}
	m.status = "Auditing " + provider.Label() + " session storage..."
	return m, m.loadCodexCleanupAuditCmd()
}

func (m Model) codexCleanupVisible() bool {
	return m.codexCleanup != nil && !m.codexCleanup.Backgrounded
}

func (m Model) renderFooterCodexCleanupSegment() string {
	dialog := m.codexCleanup
	if dialog == nil || !dialog.Backgrounded {
		return ""
	}
	switch {
	case dialog.Deleting && dialog.CancelRequested:
		return renderFooterAlert(dialog.Provider.Label() + " GC stopping · " + dialog.command())
	case dialog.Deleting:
		p := dialog.progressSnapshot()
		reclaimed, _ := codexCleanupVerifiedTotal(dialog.Results)
		return renderFooterStatus(fmt.Sprintf(dialog.Provider.Label()+" GC %d/%d · %d/%d roots · %s · "+dialog.command(),
			min(dialog.QueueIndex+1, len(dialog.Queue)), len(dialog.Queue), p.CompletedRoots, p.TotalRoots, formatCodexCleanupBytes(reclaimed+p.VerifiedReclaimedBytes)))
	case dialog.Finished && dialog.Aborted:
		return renderFooterAlert(dialog.Provider.Label() + " GC stopped · " + dialog.command() + " report")
	case dialog.Finished:
		return renderFooterStatus(dialog.Provider.Label() + " GC report · " + dialog.command())
	default:
		return ""
	}
}

func (m Model) loadCodexCleanupAuditCmd() tea.Cmd {
	svc := m.svc
	dialog := m.codexCleanup
	days := 7
	generation := 0
	category := service.CodexCleanupOrphaned
	ctx, cancel := m.actionContext(codexCleanupAuditTimeout)
	if dialog != nil {
		category = dialog.Category
		days = dialog.days()
		if dialog.AuditCancel != nil {
			dialog.AuditCancel()
		}
		dialog.AuditCancel = cancel
		dialog.AuditGeneration++
		generation = dialog.AuditGeneration
	}
	manager := m.codexManager
	provider := codexapp.ProviderCodex
	includeNewest := false
	if dialog != nil {
		provider = dialog.Provider.Normalized()
		includeNewest = dialog.IncludeNewest
	}
	cachedLoadedThreadIDs := m.cachedLoadedSessionIDs(provider)
	return func() tea.Msg {
		defer cancel()
		if svc == nil {
			return codexCleanupAuditMsg{owner: dialog, generation: generation, err: fmt.Errorf("service unavailable")}
		}
		loadedThreadIDs := append(cachedLoadedThreadIDs, codexapp.LoadedSessionIDs(manager, provider)...)
		options := service.CodexCleanupAuditOptions{Category: category, InactiveDays: days, IncludeNewest: includeNewest, LoadedThreadIDs: loadedThreadIDs}
		result := codexCleanupAuditMsg{owner: dialog, generation: generation}
		if provider == codexapp.ProviderCodex {
			var measuring sync.WaitGroup
			var usage service.LCRStorageUsage
			measuring.Go(func() { usage = svc.MeasureLCRStorage(ctx) })
			result.overview, result.err = svc.AuditCodexCleanupOverview(ctx, options)
			result.audit = codexCleanupAuditForCategory(result.overview, category)
			measuring.Wait()
			result.lcrStorage = &usage
		} else {
			if category != service.CodexCleanupStale {
				options.InactiveDays = 7
			}
			result.audit, result.err = svc.AuditSessionStorage(ctx, provider, options)
		}
		result.err = timeoutActionError(result.err, codexCleanupAuditTimeout, "auditing "+provider.Label()+" session storage")
		return result
	}
}

func (m *Model) startCodexCleanupGroupDelete(group service.CodexCleanupWorktreeGroup) tea.Cmd {
	svc := m.svc
	manager := m.codexManager
	provider := group.Provider.Normalized()
	cachedLoadedThreadIDs := m.cachedLoadedSessionIDs(provider)
	rootThreadIDs := make([]string, 0, len(group.Threads))
	for _, thread := range group.Threads {
		rootThreadIDs = append(rootThreadIDs, thread.ID)
	}
	ctx, cancel := m.actionContext(codexCleanupDeleteTimeout)
	progress := &atomic.Pointer[codexCleanupProgressSnapshot]{}
	if m.codexCleanup != nil {
		m.codexCleanup.Cancel = cancel
		m.codexCleanup.Progress = progress
		m.codexCleanup.StartedAt = m.currentTime()
	}
	progress.Store(&codexCleanupProgressSnapshot{CodexCleanupProgress: service.CodexCleanupProgress{Phase: "Preparing cleanup", TotalRoots: len(rootThreadIDs)}, UpdatedAt: m.currentTime()})
	return func() tea.Msg {
		defer cancel()
		if svc == nil {
			return codexCleanupDeleteMsg{group: group, err: fmt.Errorf("service unavailable")}
		}
		loadedThreadIDs := append(append([]string(nil), cachedLoadedThreadIDs...), codexapp.LoadedSessionIDs(manager, provider)...)
		result, err := svc.DeleteSessionCleanupWorktree(ctx, provider, service.DeleteCodexCleanupWorktreeRequest{
			Progress: func(p service.CodexCleanupProgress) {
				progress.Store(&codexCleanupProgressSnapshot{CodexCleanupProgress: p, UpdatedAt: time.Now()})
			},
			CurrentLoadedThreadIDs: func() []string { return codexapp.LoadedSessionIDs(manager, provider) },
			Category:               group.Category,
			InactiveDays:           group.InactiveDays,
			IncludeNewest:          group.IncludeNewest,
			WorktreePath:           group.WorktreePath,
			RootProjectPath:        group.RootProjectPath,
			RootThreadIDs:          rootThreadIDs,
			Revision:               group.Revision,
			LoadedThreadIDs:        loadedThreadIDs,
		})
		err = timeoutActionError(err, codexCleanupDeleteTimeout, "permanently deleting "+provider.Label()+" sessions")
		return codexCleanupDeleteMsg{group: group, result: result, err: err}
	}
}

func (m Model) cachedLoadedCodexThreadIDs() []string {
	return m.cachedLoadedSessionIDs(codexapp.ProviderCodex)
}

func (m Model) cachedLoadedSessionIDs(provider codexapp.Provider) []string {
	set := make(map[string]struct{})
	for _, snapshot := range m.codexSnapshots {
		if snapshot.Provider.Normalized() != provider.Normalized() || snapshot.Closed {
			continue
		}
		if threadID := strings.TrimSpace(snapshot.ThreadID); threadID != "" {
			set[threadID] = struct{}{}
		}
	}
	for _, state := range m.mergeConflictResolvers {
		if state.Provider.Normalized() != provider.Normalized() || !state.active() {
			continue
		}
		if threadID := strings.TrimSpace(state.SessionID); threadID != "" {
			set[threadID] = struct{}{}
		}
	}
	threadIDs := make([]string, 0, len(set))
	for threadID := range set {
		threadIDs = append(threadIDs, threadID)
	}
	sort.Strings(threadIDs)
	return threadIDs
}

func (m Model) applyCodexCleanupAudit(msg codexCleanupAuditMsg) (tea.Model, tea.Cmd) {
	dialog := m.codexCleanup
	if dialog == nil || !dialog.Loading {
		return m, nil
	}
	if msg.owner != nil && (msg.owner != dialog || msg.generation != dialog.AuditGeneration) {
		return m, nil
	}
	dialog.Loading = false
	dialog.AuditCancel = nil
	dialog.LCRStorage = msg.lcrStorage
	if msg.err != nil {
		dialog.ErrorMessage = msg.err.Error()
		dialog.Focus = cleanupFocusRefresh
		m.reportError(dialog.Provider.Label()+" cleanup audit failed", msg.err, "")
		return m, nil
	}
	dialog.Overview = msg.overview
	dialog.Audit = msg.audit
	dialog.Audit.Groups = append([]service.CodexCleanupWorktreeGroup(nil), msg.audit.Groups...)
	m.filterCodexCleanupForPrivacy()
	dialog.updateRetainedReasons()
	sortCodexCleanupGroups(dialog)
	dialog.Chosen = make(map[string]bool)
	dialog.Selected = 0
	dialog.RetainedIndex = 0
	dialog.ErrorMessage = ""
	m.err = nil
	var reminder tea.Cmd
	if dialog.cleanupLanding() {
		dialog.focusCleanupLanding()
		if svc := m.svc; svc != nil && !m.privacyMode && (len(dialog.Audit.Groups) > 0 || svc.CachedCodexReviewBytes(m.currentTime()) > 0) {
			ctx, cancel := m.actionContext(5 * time.Second)
			reminder = func() tea.Msg {
				defer cancel()
				svc.DeferCodexReview(ctx, time.Now())
				return nil
			}
		}
	}
	if len(dialog.Audit.Groups) == 0 {
		m.status = fmt.Sprintf(dialog.Provider.Label()+" cleanup audit complete: no eligible sessions (%d excluded by safeguards)", msg.audit.Excluded.Total())
		return m, reminder
	}
	m.status = fmt.Sprintf(
		dialog.Provider.Label()+" cleanup audit: %d project group%s, %d root thread%s, %s recoverable",
		len(dialog.Audit.Groups), pluralSuffix(len(dialog.Audit.Groups)),
		dialog.Audit.EligibleRootThreads, pluralSuffix(dialog.Audit.EligibleRootThreads),
		formatCodexCleanupBytes(dialog.Audit.RecoverableBytes),
	)
	return m, reminder
}

func (m Model) applyCodexCleanupDelete(msg codexCleanupDeleteMsg) (tea.Model, tea.Cmd) {
	if msg.batch != nil {
		return m.applyCodexCleanupBatchUpdate(msg)
	}
	dialog := m.codexCleanup
	if dialog == nil || !dialog.Deleting || dialog.QueueIndex >= len(dialog.Queue) {
		return m, nil
	}
	expected := dialog.Queue[dialog.QueueIndex]
	if normalizeProjectPath(expected.WorktreePath) != normalizeProjectPath(msg.group.WorktreePath) {
		return m, nil
	}
	if dialog.Cancel != nil {
		dialog.Cancel()
		dialog.Cancel = nil
	}
	canceled := dialog.CancelRequested || errors.Is(msg.err, context.Canceled)
	dialog.Results = append(dialog.Results, codexCleanupDeleteResult{
		Group:    msg.group,
		Result:   msg.result,
		Canceled: canceled,
		Err:      msg.err,
	})
	dialog.QueueIndex++
	if canceled {
		dialog.CancelRequested = false
		dialog.Deleting = false
		dialog.Finished = true
		dialog.Aborted = true
		dialog.ErrorMessage = ""
		m.err = nil
		reclaimed, _ := codexCleanupVerifiedTotal(dialog.Results)
		verified := codexCleanupVerifiedGroupCount(dialog.Results)
		remaining := max(0, len(dialog.Queue)-dialog.QueueIndex)
		m.status = fmt.Sprintf(dialog.Provider.Label()+" cleanup aborted: %d group%s fully verified, %d not started, %s reclaimed", verified, pluralSuffix(verified), remaining, formatCodexCleanupBytes(reclaimed))
		if dialog.Backgrounded {
			m.status += "; " + dialog.command() + " opens the report"
		}
		return m, nil
	}
	if msg.err != nil {
		dialog.Deleting = false
		dialog.Finished = true
		dialog.ErrorMessage = msg.err.Error()
		if m.codexCleanupGroupPrivate(msg.group) {
			m.status = dialog.Provider.Label() + " cleanup stopped for a private project"
		} else {
			m.reportError(dialog.Provider.Label()+" cleanup stopped", msg.err, msg.group.WorktreePath)
		}
		return m, nil
	}
	if dialog.QueueIndex < len(dialog.Queue) {
		next := dialog.Queue[dialog.QueueIndex]
		m.status = fmt.Sprintf(dialog.Provider.Label()+" cleanup %d/%d verified; deleting %s...", dialog.QueueIndex, len(dialog.Queue), m.codexCleanupGroupLabel(next))
		if dialog.Backgrounded {
			m.status += " (background; " + dialog.command() + " to view or abort)"
		}
		return m, m.startCodexCleanupGroupDelete(next)
	}

	dialog.Deleting = false
	dialog.Finished = true
	reclaimed, allVerified := codexCleanupVerifiedTotal(dialog.Results)
	if allVerified {
		m.status = fmt.Sprintf(dialog.Provider.Label()+" cleanup complete: %d project group%s, %s reclaimed and verified", len(dialog.Results), pluralSuffix(len(dialog.Results)), formatCodexCleanupBytes(reclaimed))
	} else {
		m.status = fmt.Sprintf(dialog.Provider.Label()+" cleanup finished: %s verified reclaimed; review verification details", formatCodexCleanupBytes(reclaimed))
	}
	if dialog.Backgrounded {
		m.status += "; " + dialog.command() + " opens the report"
	}
	return m, nil
}

func (m Model) updateCodexCleanupMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	dialog := m.codexCleanup
	if dialog == nil {
		return m, nil
	}
	if dialog.Deleting {
		switch msg.String() {
		case "b", "B":
			dialog.Backgrounded = true
			m.status = fmt.Sprintf(dialog.Provider.Label()+" cleanup continues in background (%d/%d); "+dialog.command()+" reopens progress or abort controls", dialog.QueueIndex+1, len(dialog.Queue))
		case "esc":
			if !dialog.CancelRequested {
				dialog.CancelRequested = true
				if dialog.Cancel != nil {
					dialog.Cancel()
				}
				m.status = "Aborting " + dialog.Provider.Label() + " cleanup; waiting for the active request to stop and verification to finish"
			}
		}
		return m, nil
	}
	if dialog.Loading {
		if msg.String() == "esc" {
			if dialog.AuditCancel != nil {
				dialog.AuditCancel()
			}
			m.codexCleanup = nil
			m.status = dialog.Provider.Label() + " cleanup audit closed; no sessions were deleted"
		}
		return m, nil
	}
	if dialog.Finished {
		switch msg.String() {
		case "r":
			if dialog.hasOverview() {
				dialog.Finished = false
				dialog.Aborted = false
				dialog.Batch = nil
				dialog.Queue = nil
				dialog.Results = nil
				dialog.showCleanupLanding()
				return m.refreshCodexCleanup()
			}
		case "esc", "enter":
			m.codexCleanup = nil
			m.status = dialog.Provider.Label() + " cleanup report closed"
		}
		return m, nil
	}
	if dialog.Confirming {
		switch msg.String() {
		case "tab", "shift+tab", "left", "right":
			dialog.ReviewDelete = !dialog.ReviewDelete
		case "esc":
			dialog.Confirming = false
		case "enter", " ":
			if !dialog.ReviewDelete {
				dialog.Confirming = false
				return m, nil
			}
			dialog.Queue = reviewedCodexCleanupGroups(dialog)
			if len(dialog.Queue) == 0 {
				dialog.Confirming = false
				return m, nil
			}
			dialog.Confirming = false
			dialog.Deleting = true
			dialog.Backgrounded = false
			dialog.Aborted = false
			dialog.CancelRequested = false
			dialog.QueueIndex = 0
			dialog.Results = nil
			dialog.ErrorMessage = ""
			if dialog.hasOverview() {
				// Codex performs about the same metadata scan for each root.
				// Start with folders that reclaim the most bytes per request.
				dialog.Queue = append([]service.CodexCleanupWorktreeGroup(nil), dialog.Queue...)
				sort.SliceStable(dialog.Queue, func(i, j int) bool {
					left, right := dialog.Queue[i], dialog.Queue[j]
					leftPerRoot := float64(left.RecoverableBytes) / float64(max(1, len(left.Threads)))
					rightPerRoot := float64(right.RecoverableBytes) / float64(max(1, len(right.Threads)))
					if leftPerRoot == rightPerRoot {
						return left.RecoverableBytes > right.RecoverableBytes
					}
					return leftPerRoot > rightPerRoot
				})
				return m, m.startCodexCleanupBatch()
			}
			return m, m.startCodexCleanupGroupDelete(dialog.Queue[0])
		}
		return m, nil
	}
	return m.updateCodexCleanupForm(msg)
}
func allCodexCleanupGroupsSelected(dialog *codexCleanupDialogState) bool {
	if dialog == nil || len(dialog.Audit.Groups) == 0 {
		return false
	}
	for _, group := range dialog.Audit.Groups {
		if !dialog.Chosen[group.WorktreePath] {
			return false
		}
	}
	return true
}

func codexCleanupSortLabel(mode int) string {
	switch mode {
	case 1:
		return "oldest first"
	case 2:
		return "name"
	default:
		return "largest first"
	}
}

func sortCodexCleanupGroups(dialog *codexCleanupDialogState) {
	groups := dialog.Audit.Groups
	focusedPath := ""
	if dialog.Selected >= 0 && dialog.Selected < len(groups) {
		focusedPath = groups[dialog.Selected].WorktreePath
	}
	sort.SliceStable(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		switch dialog.SortMode {
		case 0:
			if a.RecoverableBytes != b.RecoverableBytes {
				return a.RecoverableBytes > b.RecoverableBytes
			}
		case 1:
			if !a.LastActivity.Equal(b.LastActivity) {
				return a.LastActivity.Before(b.LastActivity)
			}
		}
		if a.WorktreeName != b.WorktreeName {
			return a.WorktreeName < b.WorktreeName
		}
		return a.WorktreePath < b.WorktreePath
	})
	for index, group := range groups {
		if group.WorktreePath == focusedPath {
			dialog.Selected = index
			break
		}
	}
}

func codexCleanupSelectAllLabel(dialog *codexCleanupDialogState) string {
	if allCodexCleanupGroupsSelected(dialog) {
		return "clear all"
	}
	return "select all"
}

func selectedCodexCleanupGroups(dialog *codexCleanupDialogState) []service.CodexCleanupWorktreeGroup {
	if dialog == nil {
		return nil
	}
	groups := make([]service.CodexCleanupWorktreeGroup, 0)
	for _, group := range dialog.Audit.Groups {
		if dialog.Chosen[group.WorktreePath] {
			groups = append(groups, group)
		}
	}
	return groups
}

func reviewedCodexCleanupGroups(dialog *codexCleanupDialogState) []service.CodexCleanupWorktreeGroup {
	if dialog.cleanupLanding() {
		return dialog.Audit.Groups
	}
	return selectedCodexCleanupGroups(dialog)
}

func renderCodexCleanupOverlay(body string, bodyW, bodyH int, dialog *codexCleanupDialogState, spinnerFrame int, now time.Time) string {
	if dialog == nil {
		return body
	}
	panelW := min(bodyW, min(max(64, bodyW-8), 112))
	panelInnerW := max(1, panelW-4)
	content := renderCodexCleanupContent(dialog, panelInnerW, bodyH, spinnerFrame, now)
	panel := renderDialogPanel(panelW-2, panelInnerW, content)
	left := max(0, (bodyW-panelW)/2)
	top := max(0, (bodyH-lipgloss.Height(panel))/2)
	return overlayBlock(body, panel, bodyW, bodyH, left, top)
}

func (m Model) renderCodexCleanupOverlay(body string, bodyW, bodyH int) string {
	return renderCodexCleanupOverlay(body, bodyW, bodyH, m.codexCleanupPrivacyView(), m.spinnerFrame, m.currentTime())
}

func renderCodexCleanupContent(dialog *codexCleanupDialogState, width, bodyH, spinnerFrame int, now time.Time) string {
	if dialog.Finished {
		return renderCodexCleanupResults(dialog, width, bodyH)
	}
	if dialog.Deleting {
		return renderCodexCleanupProgress(dialog, width, spinnerFrame, now)
	}
	return buildCodexCleanupView(dialog, width, bodyH, spinnerFrame, now).text()
}

func renderCodexCleanupConfirmation(dialog *codexCleanupDialogState, width int) string {
	return buildCodexCleanupReview(dialog, width, 40).text()
}
func renderCodexCleanupProgress(dialog *codexCleanupDialogState, width, spinnerFrame int, now time.Time) string {
	current := service.CodexCleanupWorktreeGroup{}
	if dialog.QueueIndex < len(dialog.Queue) {
		current = dialog.Queue[dialog.QueueIndex]
	}
	reclaimed, _ := codexCleanupVerifiedTotal(dialog.Results)
	p := dialog.progressSnapshot()
	reclaimed += p.VerifiedReclaimedBytes
	title := "Deleting " + dialog.Provider.Label() + " session storage"
	progress := spinnerFrames[spinnerFrame%len(spinnerFrames)] + fmt.Sprintf(" Project group %d of %d", dialog.QueueIndex+1, len(dialog.Queue))
	if dialog.Batch != nil && dialog.QueueIndex == len(dialog.Queue) {
		progress = spinnerFrames[spinnerFrame%len(spinnerFrames)] + " Preparing cleanup report"
	}
	if dialog.CancelRequested {
		title = "Aborting " + dialog.Provider.Label() + " session cleanup"
		progress = spinnerFrames[spinnerFrame%len(spinnerFrames)] + " Stopping the active delete request"
	}
	reclaimedText := formatCodexCleanupBytes(reclaimed)
	if dialog.Batch != nil {
		bytes, _, _ := codexCleanupGroupTotals(dialog.Queue)
		reclaimedText += " of " + formatCodexCleanupBytes(bytes) + " reviewed"
	}
	lines := []string{
		commandPaletteTitleStyle.Render(title),
		"",
		commandPaletteHintStyle.Render(progress),
		detailField("Current", cleanupCellText(firstNonEmptyString(current.WorktreePath, "verifying final result"), max(1, width-10))),
		detailField("Stage", firstNonEmptyString(p.Phase, "Preparing cleanup")),
		detailField("Root sessions", fmt.Sprintf("%d/%d completed · %d in flight", p.CompletedRoots, p.TotalRoots, p.ActiveRoots)),
		detailField("Verified reclaimed", reclaimedText),
	}
	if !dialog.StartedAt.IsZero() {
		waiting := time.Duration(max(0, int(now.Sub(p.UpdatedAt)/time.Second))) * time.Second
		lines = append(lines, detailField("Time", cleanupJobTiming(now, dialog.StartedAt, p.UpdatedAt)))
		if waiting >= 15*time.Second {
			lines = append(lines, renderWrappedDialogTextLines(detailMutedStyle, width, "Still waiting for deletion or storage verification; Esc stops remaining work.")...)
		}
	}
	lines = append(lines, "")
	if dialog.CancelRequested {
		lines = append(lines, renderWrappedDialogTextLines(detailWarningStyle, width, "The active delete request is being canceled. LCR will still verify what was already removed, and no queued project group will start afterward.")...)
		lines = append(lines, "", cleanupJobControls(true))
		return strings.Join(lines, "\n")
	}
	lines = append(lines, renderWrappedDialogTextLines(detailWarningStyle, width, "Deletion is permanent. It runs in the background; LCR verifies removed session files before reporting reclaimed space.")...)
	lines = append(lines,
		"",
		cleanupJobControls(false),
	)
	return strings.Join(lines, "\n")
}

func renderCodexCleanupResults(dialog *codexCleanupDialogState, width, bodyH int) string {
	if dialog.Batch != nil {
		return renderCodexCleanupBatchResults(dialog, width, bodyH)
	}
	reclaimed, allVerified := codexCleanupVerifiedTotal(dialog.Results)
	title := dialog.Provider.Label() + " cleanup report"
	lines := []string{commandPaletteTitleStyle.Render(title), ""}
	if dialog.Aborted {
		lines = append(lines, detailWarningStyle.Render(fmt.Sprintf("Cleanup aborted. Verified reclaimed before stop: %s", formatCodexCleanupBytes(reclaimed))))
		remaining := max(0, len(dialog.Queue)-dialog.QueueIndex)
		lines = append(lines, detailMutedStyle.Render(fmt.Sprintf("%d queued project group%s did not start. Run "+dialog.command()+" again to audit anything that remains.", remaining, pluralSuffix(remaining))))
	} else if len(dialog.Results) == 0 {
		lines = append(lines, detailWarningStyle.Render("No sessions were deleted."))
	} else if allVerified && dialog.ErrorMessage == "" {
		lines = append(lines, detailValueStyle.Render(fmt.Sprintf("Verified reclaimed space: %s", formatCodexCleanupBytes(reclaimed))))
	} else {
		lines = append(lines, detailWarningStyle.Render(fmt.Sprintf("Verified reclaimed space so far: %s", formatCodexCleanupBytes(reclaimed))))
	}
	lines = append(lines, "")
	for _, item := range dialog.Results {
		detail := fmt.Sprintf("%d root%s + %d descendant%s · %s verified",
			item.Result.DeletedRootThreads, pluralSuffix(item.Result.DeletedRootThreads),
			item.Result.DeletedDescendants, pluralSuffix(item.Result.DeletedDescendants),
			formatCodexCleanupBytes(item.Result.VerifiedReclaimedBytes))
		statusWidth := max(1, width-2)
		status := codexCleanupResultStatus(filepath.Base(item.Group.WorktreePath), detail, statusWidth)
		if item.Result.Verified {
			lines = append(lines, detailValueStyle.Render("✓ "+status))
		} else if item.Canceled {
			status = codexCleanupResultStatus(filepath.Base(item.Group.WorktreePath), detail+" · stopped before full group completion", statusWidth)
			lines = append(lines, detailWarningStyle.Render("• "+status))
		} else {
			lines = append(lines, detailWarningStyle.Render("! "+status))
		}
		if item.Err != nil && (!item.Canceled || !item.Result.Verified) {
			lines = append(lines, renderWrappedDialogTextLines(detailDangerStyle, width, "  "+item.Err.Error())...)
		}
	}
	if dialog.ErrorMessage != "" && len(dialog.Results) == 0 {
		lines = append(lines, renderWrappedDialogTextLines(detailDangerStyle, width, dialog.ErrorMessage)...)
	}
	lines = append(lines, "", renderDialogAction("Enter/Esc", "close report", cancelActionKeyStyle, cancelActionTextStyle))
	return clampDialogContent(strings.Join(lines, "\n"), max(10, bodyH-4), 3, detailMutedStyle.Render("… earlier results clipped …"))
}

func renderCodexCleanupBatchResults(dialog *codexCleanupDialogState, width, bodyH int) string {
	reclaimed, _ := codexCleanupVerifiedTotal(dialog.Results)
	reviewed, _, _ := codexCleanupGroupTotals(dialog.Queue)
	var sessions, completed, safetySkipped int
	for _, item := range dialog.Results {
		sessions += item.Result.DeletedRootThreads + item.Result.DeletedDescendants
		safetySkipped += item.Result.SafetySkippedRoots
		if item.Result.Verified && item.Err == nil {
			completed++
		}
	}
	lines := []string{
		commandPaletteTitleStyle.Render("Codex cleanup report"),
		"",
		cleanupStrong(fmt.Sprintf("%s verified reclaimed", formatCodexCleanupBytes(reclaimed))),
		detailMutedStyle.Render(fmt.Sprintf("%s reviewed · %d session%s removed", formatCodexCleanupBytes(reviewed), sessions, pluralSuffix(sessions))),
	}
	if dialog.DiskFreeAfter != nil {
		lines = append(lines, detailMutedStyle.Render(fmt.Sprintf("%.1f GiB free on disk", float64(*dialog.DiskFreeAfter)/(1<<30))))
	}
	if safetySkipped > 0 {
		lines = append(lines, detailWarningStyle.Render(fmt.Sprintf("%d conversation tree%s skipped by safety checks", safetySkipped, pluralSuffix(safetySkipped))))
	}
	remaining := max(0, len(dialog.Queue)-dialog.QueueIndex)
	failed := len(dialog.Results) - completed
	if failed > 0 || remaining > 0 {
		lines = append(lines, detailWarningStyle.Render(fmt.Sprintf("%d folders completed · %d incomplete · %d unstarted", completed, failed, remaining)))
	}
	if dialog.Aborted {
		lines = append(lines, detailWarningStyle.Render("Cleanup stopped"))
	}
	if dialog.ErrorMessage != "" {
		lines = append(lines, renderWrappedDialogTextLines(detailDangerStyle, width, dialog.ErrorMessage)...)
	}
	for _, item := range dialog.Results {
		if item.Err != nil {
			lines = append(lines, detailWarningStyle.Render(cleanupCellText(filepath.Base(item.Group.WorktreePath)+" · "+item.Err.Error(), width)))
			break
		}
	}
	lines = append(lines, "",
		renderDialogAction("r", "scan again", navigateActionKeyStyle, navigateActionTextStyle)+"   "+
			renderDialogAction("Enter/Esc", "close", cancelActionKeyStyle, cancelActionTextStyle))
	return clampDialogContent(strings.Join(lines, "\n"), max(10, bodyH-4), 5, detailMutedStyle.Render("… details clipped …"))
}

func codexCleanupResultStatus(name, detail string, width int) string {
	if width <= 0 {
		return ""
	}
	suffix := " · " + detail
	suffixWidth := lipgloss.Width(suffix)
	if suffixWidth >= width {
		return cleanupCellText(detail, width)
	}
	return cleanupCellText(name, width-suffixWidth) + suffix
}

func codexCleanupVerifiedTotal(results []codexCleanupDeleteResult) (int64, bool) {
	allVerified := len(results) > 0
	var total int64
	for _, item := range results {
		total += item.Result.VerifiedReclaimedBytes
		if !item.Result.Verified || (item.Err != nil && !item.Canceled) {
			allVerified = false
		}
	}
	return total, allVerified
}

func codexCleanupVerifiedGroupCount(results []codexCleanupDeleteResult) int {
	count := 0
	for _, item := range results {
		if item.Result.Verified {
			count++
		}
	}
	return count
}

func codexCleanupGroupTotals(groups []service.CodexCleanupWorktreeGroup) (int64, int, int) {
	var bytes int64
	var roots, descendants int
	for _, group := range groups {
		bytes += group.RecoverableBytes
		roots += group.RootThreadCount
		descendants += group.DescendantCount
	}
	return bytes, roots, descendants
}

func cleanupExclusionSummary(excluded service.CodexCleanupExclusions) string {
	parts := make([]string, 0, 6)
	for _, item := range []struct {
		label string
		count int
	}{
		{"newest", excluded.Newest},
		{"pinned", excluded.Pinned},
		{"loaded", excluded.Loaded},
		{"recent", excluded.Recent},
		{"external volume", excluded.ExternalVolume},
		{"no LCR deletion record", excluded.NoLCRRecord},
		{"uncertain", excluded.Uncertain},
	} {
		if item.count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", item.count, item.label))
		}
	}
	if len(parts) == 0 {
		return detailMutedStyle.Render("No eligible session roots were found.")
	}
	return detailMutedStyle.Render("Excluded: " + strings.Join(parts, " · "))
}

func cleanupGroupWindow(selected, total, bodyH int) (int, int) {
	if total <= 0 {
		return 0, 0
	}
	visible := max(1, min(total, max(2, bodyH-28)))
	selected = max(0, min(selected, total-1))
	start := max(0, selected-visible/2)
	if start+visible > total {
		start = max(0, total-visible)
	}
	return start, min(total, start+visible)
}

func formatCleanupAge(now, at time.Time) string {
	if at.IsZero() {
		return "unknown age"
	}
	age := now.Sub(at)
	if age < 0 {
		age = 0
	}
	days := int(age / (24 * time.Hour))
	if days > 0 {
		return fmt.Sprintf("%dd", days)
	}
	hours := int(age / time.Hour)
	if hours > 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return "<1h"
}

func pluralSuffix(count int) string {
	if count == 1 {
		return ""
	}
	return "s"
}

func cleanupChildLabel(count int) string {
	if count == 1 {
		return "child"
	}
	return "children"
}

func (d *codexCleanupDialogState) command() string {
	if d.Provider.Normalized() == codexapp.ProviderCodex {
		if d.hasOverview() {
			return "/storage"
		}
		return "/codex-gc"
	}
	return "/session-gc"
}
