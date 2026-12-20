package tui

import (
	"fmt"
	"strings"

	"lcroom/internal/codexapp"
	"lcroom/internal/model"
)

const (
	runtimeRunningAttentionWeight      = 10
	processWarningAttentionWeight      = 45
	processPortConflictWeight          = 105
	processHotCPUAttentionWeight       = 90
	embeddedApprovalAttentionWeight    = 120
	embeddedBrowserAttentionWeight     = 115
	embeddedQuestionAttentionWeight    = 100
	repositoryIntegrityAttentionWeight = 130
)

func (m Model) projectAttentionScore(project model.ProjectSummary) int {
	score := project.AttentionScore
	if snapshot := m.projectRuntimeSnapshot(project.Path); snapshot.Running {
		score += runtimeRunningAttentionWeight
	}
	if _, ok := m.projectPrimaryLocalInstanceSnapshot(project.Path); ok {
		score += runtimeRunningAttentionWeight
	}
	if reason := m.projectProcessAttentionReason(project.Path); reason != nil {
		score += reason.Weight
	}
	if _, _, ok := m.projectPendingEmbeddedApproval(project.Path); ok {
		score += embeddedApprovalAttentionWeight
	}
	if _, ok := m.projectPendingBrowserAttention(project.Path); ok {
		score += embeddedBrowserAttentionWeight
	} else if _, _, ok := m.projectPendingEmbeddedQuestion(project.Path); ok {
		score += embeddedQuestionAttentionWeight
	}
	if state, ok := m.repositoryIntegrityStateForProject(project.Path); ok && state.NeedsAttention() {
		score += repositoryIntegrityAttentionWeight
	}
	return score
}

func (m Model) projectAttentionReasons(project model.ProjectSummary, base []model.AttentionReason) []model.AttentionReason {
	reasons := append([]model.AttentionReason(nil), base...)
	if _, ok := m.visibleWorktreeOwner(project); ok {
		for i, reason := range reasons {
			if reason.Code == "no_activity" {
				reasons[i].Text = "No local session detected in this worktree"
			}
		}
	}
	if reason := m.projectRuntimeAttentionReason(project.Path); reason != nil {
		reasons = append(reasons, *reason)
	}
	if reason := m.projectLocalInstanceAttentionReason(project.Path); reason != nil {
		reasons = append(reasons, *reason)
	}
	if reason := m.projectProcessAttentionReason(project.Path); reason != nil {
		reasons = append(reasons, *reason)
	}
	if reason := m.projectEmbeddedApprovalAttentionReason(project.Path); reason != nil {
		reasons = append(reasons, *reason)
	}
	if reason := m.projectEmbeddedBrowserAttentionReason(project.Path); reason != nil {
		reasons = append(reasons, *reason)
	} else if reason := m.projectEmbeddedQuestionAttentionReason(project.Path); reason != nil {
		reasons = append(reasons, *reason)
	}
	if reason := m.projectRepositoryIntegrityAttentionReason(project.Path); reason != nil {
		reasons = append(reasons, *reason)
	}
	return reasons
}

func (m Model) projectRepositoryIntegrityAttentionReason(projectPath string) *model.AttentionReason {
	state, ok := m.repositoryIntegrityStateForProject(projectPath)
	if !ok || !state.NeedsAttention() {
		return nil
	}
	text := fmt.Sprintf("Primary checkout is on %s; saved home branch is %s", state.ActualBranch, state.ExpectedBranch)
	if strings.TrimSpace(projectPath) != strings.TrimSpace(state.RootPath) {
		name := firstNonEmptyTrimmed(state.RootName, "Repository")
		text = fmt.Sprintf("%s primary checkout is on %s; saved home branch is %s", name, state.ActualBranch, state.ExpectedBranch)
	}
	return &model.AttentionReason{
		Code:   "repository_root_displaced",
		Text:   text,
		Weight: repositoryIntegrityAttentionWeight,
	}
}

func (m Model) projectRuntimeAttentionReason(projectPath string) *model.AttentionReason {
	snapshot := m.projectRuntimeSnapshot(projectPath)
	if !snapshot.Running {
		return nil
	}

	text := "Managed runtime is running"
	if startedAt := snapshot.StartedAt; !startedAt.IsZero() {
		text = fmt.Sprintf("Managed runtime running for %s", formatRunningDuration(m.currentTime().Sub(startedAt)))
	}
	if len(snapshot.Ports) > 0 {
		text += fmt.Sprintf(" on %s", joinPorts(snapshot.Ports))
	}

	return &model.AttentionReason{
		Code:   "runtime_running",
		Text:   text,
		Weight: runtimeRunningAttentionWeight,
	}
}

func (m Model) projectLocalInstanceAttentionReason(projectPath string) *model.AttentionReason {
	snapshot, ok := m.projectPrimaryLocalInstanceSnapshot(projectPath)
	if !ok {
		return nil
	}

	text := "Local instance is listening"
	if len(snapshot.Ports) > 0 {
		text = fmt.Sprintf("Local instance listening on %s", joinPorts(snapshot.Ports))
	}
	if label := projectRunCommandLabel(snapshot.Command); label != "" {
		text += " (" + label + ")"
	}

	return &model.AttentionReason{
		Code:   "local_instance_active",
		Text:   text,
		Weight: runtimeRunningAttentionWeight,
	}
}

func (m Model) projectProcessAttentionReason(projectPath string) *model.AttentionReason {
	stats := m.projectProcessWarningStats(projectPath)
	if stats.Total == 0 {
		return nil
	}

	weight := processWarningAttentionWeight
	if stats.PortConflicts > 0 {
		weight = processPortConflictWeight
	} else if stats.HighCPU > 0 {
		weight = processHotCPUAttentionWeight
	}
	if stats.PortListeners > 0 && weight < processHotCPUAttentionWeight {
		weight = processWarningAttentionWeight + 15
	}

	text := processWarningDetailLabel(stats)
	return &model.AttentionReason{
		Code:   "process_suspicious",
		Text:   text,
		Weight: weight,
	}
}

func (m Model) projectEmbeddedApprovalAttentionReason(projectPath string) *model.AttentionReason {
	request, provider, ok := m.projectPendingEmbeddedApproval(projectPath)
	if !ok {
		return nil
	}

	text := provider.Label() + " is waiting for approval"
	switch request.Kind {
	case codexapp.ApprovalFileChange:
		if request.GrantRoot != "" {
			if request.OnceOnly {
				text = fmt.Sprintf("%s is waiting for file-change approval: %s", provider.Label(), request.GrantRoot)
			} else {
				text = fmt.Sprintf("%s is waiting for file-change approval under %s", provider.Label(), request.GrantRoot)
			}
		} else {
			text = provider.Label() + " is waiting for file-change approval"
		}
	case codexapp.ApprovalCommandExecution:
		if request.Command != "" {
			text = fmt.Sprintf("%s is waiting for command approval: %s", provider.Label(), request.Command)
		}
	case codexapp.ApprovalToolUse:
		if request.ToolName != "" {
			text = fmt.Sprintf("%s is waiting for %s tool approval", provider.Label(), request.ToolName)
		}
	}

	return &model.AttentionReason{
		Code:   "embedded_approval_pending",
		Text:   text,
		Weight: embeddedApprovalAttentionWeight,
	}
}

func (m Model) projectEmbeddedQuestionAttentionReason(projectPath string) *model.AttentionReason {
	summary, provider, ok := m.projectPendingEmbeddedQuestion(projectPath)
	if !ok {
		return nil
	}

	text := fmt.Sprintf("%s is asking: %s", provider.Label(), summary)

	return &model.AttentionReason{
		Code:   "embedded_question_pending",
		Text:   text,
		Weight: embeddedQuestionAttentionWeight,
	}
}

func (m Model) projectEmbeddedBrowserAttentionReason(projectPath string) *model.AttentionReason {
	state, ok := m.projectPendingBrowserAttention(projectPath)
	if !ok {
		return nil
	}

	text := fmt.Sprintf("%s browser needs attention: %s", state.Provider.Label(), state.Activity.Summary())

	return &model.AttentionReason{
		Code:   "embedded_browser_attention",
		Text:   text,
		Weight: embeddedBrowserAttentionWeight,
	}
}

func projectAttentionLabelForScore(score int) string {
	return fmt.Sprintf("%4d", score)
}

func projectAttentionLabel(project model.ProjectSummary) string {
	return projectAttentionLabelForScore(project.AttentionScore)
}

func projectBranchChangedIndicator(project model.ProjectSummary) string {
	if project.WorktreeBranchChanged() {
		return detailWarningStyle.Render("B")
	}
	return " "
}

// projectRepoWarningIndicator returns a styled repo-state indicator.
// Resolver/git work → cyan spinner, resolver attention → warning,
// conflict → pulsing violet "!", dirty worktree → red "!",
// linked worktree pending integration → orange "M", orphaned linked checkout → orange "!",
// sync-only → orange "!", neither → space.
func (m Model) projectRepoWarningIndicator(project model.ProjectSummary, spinnerFrame int) string {
	if task, ok := m.agentTaskForProjectPath(project.Path); ok && (task.CleanupError != "" || task.WorkspaceGit.Error != "") {
		return detailWarningStyle.Render("!")
	}
	if !projectUsesRepoUI(project) {
		return " "
	}
	if resolver, ok := m.mergeConflictResolverForProject(project.Path); ok {
		switch resolver.Phase {
		case mergeConflictResolverStarting, mergeConflictResolverRunning, mergeConflictResolverChecking:
			frame := spinnerFrames[spinnerFrame%len(spinnerFrames)]
			return detailValueStyle.Render(frame)
		case mergeConflictResolverResolved:
			// Completion is already explicit in the row status, assessment,
			// top status, and project detail. Keep this warning cell available
			// for any actual repository warning that remains.
		case mergeConflictResolverNeedsAttention, mergeConflictResolverRefreshFailed:
			return detailWarningStyle.Render("?")
		case mergeConflictResolverFailed, mergeConflictResolverConflictsRemain:
			return detailConflictStyle.Render("!")
		}
	}
	if _, ok := m.pendingGitOperation(project.Path); ok {
		frame := spinnerFrames[spinnerFrame%len(spinnerFrames)]
		return detailValueStyle.Render(frame)
	}
	if project.RepoConflict {
		return projectConflictIndicatorStyle(spinnerFrame).Render("!")
	}
	if state, ok := m.repositoryIntegrityStateForProject(project.Path); ok && state.Displaced && model.NormalizeRepositoryIntegrityMode(state.Mode) != model.RepositoryIntegrityModeOff {
		return detailWarningStyle.Render("!")
	}
	if project.RepoDirty {
		return detailDangerStyle.Render("!")
	}
	if projectHasSubmoduleAttention(project) {
		return detailWarningStyle.Render("!")
	}
	if projectIsOrphanedWorktree(project) {
		return detailWarningStyle.Render("!")
	}
	if project.WorktreeBranchChanged() && project.RepoSyncStatus != model.RepoSyncNoUpstream && repoSyncWarning(project.RepoSyncStatus) {
		return detailWarningStyle.Render("!")
	}
	if worktreeHasPendingIntegration(project) {
		return detailWarningStyle.Render("M")
	}
	if projectIsWorktreeRoot(project) && worktreePendingIntegrationCount(m.worktreeFamily(projectWorktreeRootPath(project))) > 0 {
		return detailWarningStyle.Render("M")
	}
	if projectIsWorktreeRoot(project) && m.orphanedWorktreeCount(projectWorktreeRootPath(project)) > 0 {
		return detailWarningStyle.Render("!")
	}
	if project.WorktreeKind != model.WorktreeKindLinked && projectShowsRemoteSyncStatus(project) && repoSyncWarning(project.RepoSyncStatus) {
		return detailWarningStyle.Render("!")
	}
	return " "
}
