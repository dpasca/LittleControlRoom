package tui

import (
	"context"
	"errors"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"lcroom/internal/codexapp"
	"lcroom/internal/commands"
	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/projectrun"
	"lcroom/internal/service"
	"lcroom/internal/store"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenderFooterOmitsLaneToggleForRepoFamily(t *testing.T) {
	rootPath := "/tmp/repo"
	m := Model{
		focusedPane: focusProjects,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             "/tmp/repo--feat-parallel-lane",
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(rootPath)

	rendered := ansi.Strip(m.renderFooter(160))
	if strings.Contains(rendered, "w lanes") {
		t.Fatalf("renderFooter() should not advertise obsolete worktree lane toggling, got %q", rendered)
	}
	if strings.Contains(rendered, "/wt") {
		t.Fatalf("renderFooter() should reserve the worktree slash-command hint for linked worktree rows, got %q", rendered)
	}
	if strings.Contains(rendered, "P prune") {
		t.Fatalf("renderFooter() should not advertise a Prune hotkey, got %q", rendered)
	}
}

func TestRenderFooterShowsCleanupHintForOrphanedCheckout(t *testing.T) {
	rootPath := "/tmp/repo"
	m := Model{
		focusedPane: focusProjects,
		allProjects: []model.ProjectSummary{{
			Name:             "repo",
			Path:             rootPath,
			PresentOnDisk:    true,
			WorktreeRootPath: rootPath,
			WorktreeKind:     model.WorktreeKindMain,
		}},
		orphanedWorktreesByRoot: map[string][]model.ProjectSummary{
			rootPath: {{
				Name:             "repo--stale-lane",
				Path:             "/tmp/repo--stale-lane",
				PresentOnDisk:    true,
				Forgotten:        true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
			}},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(rootPath)

	rendered := ansi.Strip(m.renderFooter(160))
	if !strings.Contains(rendered, "x cleanup") {
		t.Fatalf("renderFooter() should advertise orphaned-checkout cleanup on the repository root, got %q", rendered)
	}
}

func TestRenderFooterShowsRemoveHintForLinkedWorktree(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		focusedPane: focusProjects,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             childPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)
	if len(m.projects) > 1 {
		m.selected = 1
	}

	rendered := ansi.Strip(m.renderFooter(160))
	if strings.Contains(rendered, "w lanes") {
		t.Fatalf("renderFooter() should not advertise obsolete lane toggling on a linked worktree row, got %q", rendered)
	}
	if !strings.Contains(rendered, "x remove") {
		t.Fatalf("renderFooter() should advertise linked worktree removal when it is allowed, got %q", rendered)
	}
	if !strings.Contains(rendered, "/wt") {
		t.Fatalf("renderFooter() should advertise the worktree slash-command entry point on linked worktree rows, got %q", rendered)
	}
}

func TestRenderFooterShowsRemoveHintForLinkedWorktreeWithActiveSession(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	var requests []codexapp.LaunchRequest
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		requests = append(requests, req)
		return &fakeCodexSession{
			projectPath: req.ProjectPath,
			snapshot: codexapp.Snapshot{
				Provider: req.Provider.Normalized(),
				Started:  true,
				Status:   req.Provider.Label() + " session ready",
			},
		}, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{
		ProjectPath: childPath,
		Provider:    codexapp.ProviderClaudeCode,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	m := Model{
		codexManager: manager,
		focusedPane:  focusProjects,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             childPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)
	if len(m.projects) > 1 {
		m.selected = 1
	}

	rendered := ansi.Strip(m.renderFooter(160))
	if !strings.Contains(rendered, "x remove") {
		t.Fatalf("renderFooter() should still advertise linked worktree removal with an active session, got %q", rendered)
	}
}

func TestRenderFooterShowsMergeHintForLinkedWorktreeWithParentBranch(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		focusedPane: focusProjects,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	rendered := ansi.Strip(m.renderFooter(160))
	if !strings.Contains(rendered, "M merge") {
		t.Fatalf("renderFooter() should advertise linked worktree merge-back when a parent branch is known, got %q", rendered)
	}
	if !strings.Contains(rendered, "/wt") {
		t.Fatalf("renderFooter() should advertise the worktree slash-command entry point for linked worktrees, got %q", rendered)
	}
}

func TestRenderFooterShowsCommitMergeHintForDirtyLinkedWorktree(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		focusedPane: focusProjects,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
				RepoDirty:            true,
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	rendered := ansi.Strip(m.renderFooter(160))
	if !strings.Contains(rendered, "M commit+merge") {
		t.Fatalf("renderFooter() should advertise commit+merge for dirty linked worktrees, got %q", rendered)
	}
}

func TestRenderFooterHidesMergeHintDuringCommitInFlight(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		focusedPane: focusProjects,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
		pendingGitSummaries: map[string]string{
			childPath: "Committing...",
		},
	}
	m.rebuildProjectList(childPath)

	rendered := ansi.Strip(m.renderFooter(160))
	if strings.Contains(rendered, "M merge") {
		t.Fatalf("renderFooter() should hide merge action while commit is in flight")
	}
}

func TestRenderDetailContentShowsWorktreeActions(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	rendered := ansi.Strip(m.renderDetailContent(100))
	if !strings.Contains(rendered, "Worktree actions") {
		t.Fatalf("renderDetailContent() should include a worktree actions section, got %q", rendered)
	}
	if !strings.Contains(rendered, "M or /wt merge") || !strings.Contains(rendered, "x or /wt remove") {
		t.Fatalf("renderDetailContent() should list worktree hotkeys and slash commands, got %q", rendered)
	}
	if strings.Contains(rendered, "/wt prune") {
		t.Fatalf("renderDetailContent() should skip prune hint for linked worktree selection, got %q", rendered)
	}
}

func TestRenderDetailContentForLinkedWorktreeSkipsPruneHint(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	rendered := ansi.Strip(m.renderDetailContent(100))
	if strings.Contains(rendered, "/wt prune") {
		t.Fatalf("renderDetailContent() should not include prune for linked worktree selection, got %q", rendered)
	}
}

func TestRenderDetailContentForRootProjectShowsPruneSlashCommand(t *testing.T) {
	rootPath := "/tmp/repo"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             "/tmp/repo--feat-parallel-lane",
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(rootPath)

	rendered := ansi.Strip(m.renderDetailContent(100))
	if !strings.Contains(rendered, "Worktree actions") {
		t.Fatalf("renderDetailContent() should include a worktree actions section, got %q", rendered)
	}
	if strings.Contains(rendered, "M or /wt merge") || strings.Contains(rendered, "x or /wt remove") {
		t.Fatalf("renderDetailContent() should only show root-level worktree actions, got %q", rendered)
	}
	if !strings.Contains(rendered, "/wt prune") {
		t.Fatalf("renderDetailContent() should include /wt prune for the worktree root, got %q", rendered)
	}
}

func TestRenderDetailContentShowsWorktreeIntegrationStatus(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				WorktreeMergeStatus:  model.WorktreeMergeStatusNotMerged,
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	rendered := ansi.Strip(m.renderDetailContent(100))
	if !strings.Contains(rendered, "Integration status:") {
		t.Fatalf("renderDetailContent() should show an integration status field for linked worktrees, got %q", rendered)
	}
	if !strings.Contains(rendered, "unmerged changes relative to master") {
		t.Fatalf("renderDetailContent() should show the linked worktree integration status, got %q", rendered)
	}
	if !strings.Contains(rendered, "1 pending integration") {
		t.Fatalf("renderDetailContent() should count the linked worktree as pending integration, got %q", rendered)
	}
}

func TestRenderDetailContentShowsWorktreeMergeInProgress(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				WorktreeMergeStatus:  model.WorktreeMergeStatusMergeInProgress,
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	rendered := ansi.Strip(m.renderDetailContent(100))
	if !strings.Contains(rendered, "merging into master") {
		t.Fatalf("renderDetailContent() should show in-progress merge status, got %q", rendered)
	}
	if strings.Contains(rendered, "unmerged changes relative to master") {
		t.Fatalf("renderDetailContent() should not show in-progress merges as unmerged, got %q", rendered)
	}
	if worktreeNeedsMergeBack(m.allProjects[1]) {
		t.Fatalf("merge-in-progress worktree should not be counted as still needing merge-back")
	}
}

func TestRenderDetailContentPrioritizesDirtyWorktreeMergeReadiness(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				WorktreeMergeStatus:  model.WorktreeMergeStatusNotMerged,
				RepoBranch:           "feat/parallel-lane",
				RepoDirty:            true,
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	rendered := ansi.Strip(m.renderDetailContent(100))
	if !strings.Contains(rendered, "uncommitted changes · parent master") {
		t.Fatalf("renderDetailContent() should describe the dirty worktree's LCR integration workflow, got %q", rendered)
	}
	if strings.Contains(rendered, "Integration status: unmerged changes relative to master") {
		t.Fatalf("renderDetailContent() should not present dirty worktrees as merge-ready, got %q", rendered)
	}
	if !strings.Contains(rendered, "M or /wt merge (automatically commits dirty changes first)") {
		t.Fatalf("renderDetailContent() should explain that the merge action automatically commits dirty worktrees, got %q", rendered)
	}
}

func TestRenderDetailContentDoesNotImplyDirtyIntegratedWorktreeWasMerged(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--todo-reconnect-exhaustion"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--todo-reconnect-exhaustion",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				WorktreeMergeStatus:  model.WorktreeMergeStatusMerged,
				RepoBranch:           "todo/reconnect-exhaustion",
				RepoDirty:            true,
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	rendered := ansi.Strip(m.renderDetailContent(100))
	if !strings.Contains(rendered, "uncommitted changes · parent master") {
		t.Fatalf("renderDetailContent() should report dirty changes as ready for LCR integration, got %q", rendered)
	}
	if strings.Contains(rendered, "nothing to merge") {
		t.Fatalf("renderDetailContent() should not describe a dirty worktree as having nothing to merge, got %q", rendered)
	}
	if strings.Contains(rendered, "merged into master") {
		t.Fatalf("renderDetailContent() should not imply the dirty worktree was merged into master, got %q", rendered)
	}
}

func TestRenderDetailContentShowsRepoCentricWorktreeSummary(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             childPath,
				Status:           model.StatusActive,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
				RepoDirty:        true,
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(rootPath)

	rendered := ansi.Strip(m.renderDetailContent(100))
	if !strings.Contains(rendered, "Worktrees:") {
		t.Fatalf("renderDetailContent() should show worktree family details for the repo root, got %q", rendered)
	}
	if !strings.Contains(rendered, "root + 1 linked, 1 pending integration, 1 active, 1 dirty") {
		t.Fatalf("renderDetailContent() should describe the family without counting the root as a generic worktree, got %q", rendered)
	}
	if !strings.Contains(rendered, "feat/parallel-lane · dirty, active, uncommitted changes") {
		t.Fatalf("renderDetailContent() should describe dirty lane work as needing LCR's commit-and-merge flow, got %q", rendered)
	}
	if strings.Contains(rendered, "dirty, active, nothing to merge") {
		t.Fatalf("renderDetailContent() should never pair a dirty lane with nothing to merge, got %q", rendered)
	}
}

func TestRenderDetailContentCountsDirtyWorktreesAsPendingIntegration(t *testing.T) {
	rootPath := "/tmp/repo"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusActive,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--player-car-selection",
				Path:                 "/tmp/repo--player-car-selection",
				Status:               model.StatusActive,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				WorktreeMergeStatus:  model.WorktreeMergeStatusMerged,
				RepoBranch:           "player-car-selection",
				RepoDirty:            true,
			},
			{
				Name:                 "repo--fractalx-completion",
				Path:                 "/tmp/repo--fractalx-completion",
				Status:               model.StatusActive,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				WorktreeMergeStatus:  model.WorktreeMergeStatusNotMerged,
				RepoBranch:           "vulkan-port/fractalx-completion",
				RepoDirty:            true,
			},
			{
				Name:                 "repo--audio-openal",
				Path:                 "/tmp/repo--audio-openal",
				Status:               model.StatusIdle,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				WorktreeMergeStatus:  model.WorktreeMergeStatusMerged,
				RepoBranch:           "macos/audio-openal",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(rootPath)

	rendered := ansi.Strip(m.renderDetailContent(140))
	for _, want := range []string{
		"root + 3 linked, 2 pending integration, 3 active, 2 dirty",
		"root: master · clean, active, current",
		"player-car-selection · dirty, active, uncommitted changes",
		"vulkan-port/fractalx-completion · dirty, active, uncommitted changes",
		"macos/audio-openal · clean, no changes to integrate",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("renderDetailContent() missing %q in %q", want, rendered)
		}
	}
	if strings.Contains(rendered, "dirty, active, nothing to merge") {
		t.Fatalf("renderDetailContent() should not mix dirty state with nothing to merge, got %q", rendered)
	}
}

func TestRenderDetailContentShowsOrphanedWorktreeWarning(t *testing.T) {
	rootPath := "/tmp/repo"
	orphanPath := "/tmp/repo--stale-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
		},
		orphanedWorktreesByRoot: map[string][]model.ProjectSummary{
			rootPath: {{
				Name:                "repo--stale-lane",
				Path:                orphanPath,
				Status:              model.StatusIdle,
				PresentOnDisk:       true,
				Forgotten:           true,
				WorktreeRootPath:    rootPath,
				WorktreeKind:        model.WorktreeKindLinked,
				WorktreeMergeStatus: model.WorktreeMergeStatusMerged,
				RepoBranch:          "todo/stale-lane",
			}},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(rootPath)

	rendered := ansi.Strip(m.renderDetailContent(120))
	if !strings.Contains(rendered, "Worktree warnings") {
		t.Fatalf("renderDetailContent() should add an orphaned-worktree warning section, got %q", rendered)
	}
	if !strings.Contains(rendered, "1 unclaimed workspace(s) still exist on disk") {
		t.Fatalf("renderDetailContent() should explain the orphaned checkout state, got %q", rendered)
	}
	if !strings.Contains(rendered, "todo/stale-lane · unclaimed, no changes to integrate") {
		t.Fatalf("renderDetailContent() should list the orphaned checkout branch and status, got %q", rendered)
	}
	if !strings.Contains(rendered, orphanPath) {
		t.Fatalf("renderDetailContent() should show the orphaned checkout path, got %q", rendered)
	}
	if !strings.Contains(rendered, ".DS_Store file; every other folder is kept untouched") {
		t.Fatalf("renderDetailContent() should explain guarded residual cleanup, got %q", rendered)
	}
	if !strings.Contains(rendered, "x or /wt remove (clean safe orphan residues)") {
		t.Fatalf("renderDetailContent() should expose residual cleanup from the root row, got %q", rendered)
	}
}

func TestRenderDetailContentShowsSessionSummaryBeforeWorktreeInfo(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:                             "repo",
				Path:                             rootPath,
				Status:                           model.StatusIdle,
				PresentOnDisk:                    true,
				WorktreeRootPath:                 rootPath,
				WorktreeKind:                     model.WorktreeKindMain,
				RepoBranch:                       "master",
				LatestSessionClassification:      model.ClassificationCompleted,
				LatestSessionClassificationType:  model.SessionCategoryNeedsFollowUp,
				LatestSessionSummary:             "Follow the root plan before merging any lane.",
				LatestSessionFormat:              "modern",
				LatestSessionDetectedProjectPath: rootPath,
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             childPath,
				Status:           model.StatusActive,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
				RepoDirty:        true,
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
		detail: model.ProjectDetail{
			LatestSessionClassification: &model.SessionClassification{
				Status:   model.ClassificationCompleted,
				Category: model.SessionCategoryNeedsFollowUp,
				Summary:  "Follow the root plan before merging any lane.",
			},
		},
	}
	m.rebuildProjectList(rootPath)

	rendered := ansi.Strip(m.renderDetailContent(100))
	summaryIndex := strings.Index(rendered, "Summary:")
	pathIndex := strings.Index(rendered, "Path:")
	worktreesIndex := strings.Index(rendered, "Worktrees:")
	if summaryIndex < 0 || pathIndex < 0 || worktreesIndex < 0 {
		t.Fatalf("renderDetailContent() missing summary or worktree sections: %q", rendered)
	}
	if summaryIndex > pathIndex || summaryIndex > worktreesIndex {
		t.Fatalf("renderDetailContent() should show the summary at the top before path and worktree info: %q", rendered)
	}
}

func TestRenderDetailContentWarnsWhenLinkedWorktreeBranchChanged(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--hud-radial-widgets"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                  "repo--hud-radial-widgets",
				Path:                  childPath,
				Status:                model.StatusIdle,
				PresentOnDisk:         true,
				WorktreeRootPath:      rootPath,
				WorktreeKind:          model.WorktreeKindLinked,
				WorktreeParentBranch:  "master",
				WorktreeInitialBranch: "hud/radial-widgets",
				RepoBranch:            "hud/aim9-format",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	rendered := ansi.Strip(m.renderDetailContent(100))
	for _, fragment := range []string{"Worktree warning:", "Branch changed from hud/radial-widgets to hud/aim9-format", "been repurposed"} {
		if !strings.Contains(rendered, fragment) {
			t.Fatalf("renderDetailContent() missing branch-change warning fragment %q: %q", fragment, rendered)
		}
	}
}

func TestRenderDetailContentSkipsWorktreeLaneSectionForLinkedSelection(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				Status:           model.StatusIdle,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				Status:               model.StatusActive,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				WorktreeMergeStatus:  model.WorktreeMergeStatusNotMerged,
				RepoBranch:           "feat/parallel-lane",
				RepoDirty:            true,
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	rendered := ansi.Strip(m.renderDetailContent(100))
	if strings.Contains(rendered, "Worktree lanes") {
		t.Fatalf("renderDetailContent() should keep the family lane list on the root project only, got %q", rendered)
	}
	if !strings.Contains(rendered, "Worktree actions") {
		t.Fatalf("renderDetailContent() should keep linked-worktree actions available, got %q", rendered)
	}
}

func TestUpdateNormalModeMOpensWorktreeMergeConfirm(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		focusedPane: focusProjects,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
		width:      120,
		height:     28,
	}
	m.rebuildProjectList(childPath)

	updated, cmd := m.updateNormalMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("merge confirm should open without scheduling a command")
	}
	if got.worktreeMergeConfirm == nil {
		t.Fatalf("M should open the worktree merge-back confirmation dialog")
	}
	if got.worktreeMergeConfirm.TargetBranch != "master" {
		t.Fatalf("merge confirm target branch = %q, want master", got.worktreeMergeConfirm.TargetBranch)
	}
}

func TestUpdateNormalModeMBlockedWhenCommitIsInFlight(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	workingPath := "/tmp/repo--feat-parallel-lane-wip"
	m := Model{
		focusedPane: focusProjects,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
			},
			{
				Name:                 "repo--feat-parallel-lane-wip",
				Path:                 workingPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane-wip",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
		width:      120,
		height:     28,
		pendingGitSummaries: map[string]string{
			workingPath: "Committing...",
		},
	}
	m.rebuildProjectList(childPath)

	updated, cmd := m.updateNormalMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("commit-in-flight should block merge confirm without scheduling work")
	}
	if got.worktreeMergeConfirm != nil {
		t.Fatalf("merge confirm should remain closed while a commit is running")
	}
	if got.status != "A commit is still in progress. Finish it before merging this worktree back." {
		t.Fatalf("status = %q, want commit in-flight gate message", got.status)
	}
}

func TestUpdateNormalModeMShowsBlockedMergeWhenWorktreesDirty(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		focusedPane: focusProjects,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
				RepoDirty:        true,
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
				RepoDirty:            true,
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
		width:      120,
		height:     28,
	}
	m.rebuildProjectList(childPath)

	updated, cmd := m.updateNormalMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'M'}})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("blocked merge confirm should open without scheduling work")
	}
	if got.worktreeMergeConfirm == nil {
		t.Fatalf("M should still open the merge-back dialog in blocked state")
	}
	if worktreeMergeConfirmReady(got.worktreeMergeConfirm) {
		t.Fatalf("merge confirm should start blocked when source/root are dirty")
	}
	if !got.worktreeMergeConfirm.SourceDirty {
		t.Fatalf("blocked merge should offer a commit when the source worktree is dirty")
	}
	if !strings.Contains(worktreeMergeConfirmBlockReason(got.worktreeMergeConfirm), "The primary checkout is dirty") {
		t.Fatalf("blocked reason = %q, want root dirty reason", worktreeMergeConfirmBlockReason(got.worktreeMergeConfirm))
	}
	rendered := ansi.Strip(got.renderWorktreeMergeConfirmOverlay("", 100, 24))
	if !strings.Contains(rendered, "Merge blocked") || !strings.Contains(rendered, "The primary checkout is dirty") || !strings.Contains(rendered, "Commit worktree changes first") {
		t.Fatalf("blocked merge overlay should explain why merge is unavailable, got %q", rendered)
	}
}

func TestOpenWorktreeMergeConfirmRefreshesLiveRootDirtyStatus(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	rootDir := t.TempDir()
	rootPath := filepath.Join(rootDir, "repo")
	worktreePath := filepath.Join(rootDir, "repo--feat-live-dirty")

	runTUITestGit(t, "", "init", rootPath)
	runTUITestGit(t, rootPath, "config", "user.name", "Little Control Room Tests")
	runTUITestGit(t, rootPath, "config", "user.email", "tests@example.com")
	if err := os.WriteFile(filepath.Join(rootPath, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatalf("write README.md: %v", err)
	}
	runTUITestGit(t, rootPath, "add", "README.md")
	runTUITestGit(t, rootPath, "commit", "-m", "initial commit")
	runTUITestGit(t, rootPath, "worktree", "add", "-b", "feat/live-dirty", worktreePath)
	if err := os.WriteFile(filepath.Join(rootPath, "DIRTY.txt"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatalf("write DIRTY.txt: %v", err)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().UTC()
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:             rootPath,
		Name:             "repo",
		PresentOnDisk:    true,
		InScope:          true,
		WorktreeRootPath: rootPath,
		WorktreeKind:     model.WorktreeKindMain,
		RepoBranch:       "master",
		UpdatedAt:        now,
	}); err != nil {
		t.Fatalf("seed root project state: %v", err)
	}
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:                 worktreePath,
		Name:                 "repo--feat-live-dirty",
		PresentOnDisk:        true,
		InScope:              true,
		WorktreeRootPath:     rootPath,
		WorktreeKind:         model.WorktreeKindLinked,
		WorktreeParentBranch: "master",
		RepoBranch:           "feat/live-dirty",
		UpdatedAt:            now,
	}); err != nil {
		t.Fatalf("seed linked worktree state: %v", err)
	}

	svc := service.New(config.Default(), st, events.NewBus(), nil)
	m := Model{
		ctx: ctx,
		svc: svc,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-live-dirty",
				Path:                 worktreePath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/live-dirty",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
		width:      120,
		height:     28,
	}
	m.rebuildProjectList(worktreePath)

	cmd := m.openWorktreeMergeConfirmForSelection()
	if cmd == nil {
		t.Fatal("opening the merge confirmation should refresh live git status when the service is available")
	}
	if m.worktreeMergeConfirm == nil {
		t.Fatal("merge confirmation should open before the async refresh completes")
	}
	if !m.worktreeMergeConfirm.Busy {
		t.Fatal("merge confirmation should stay busy while live git status is loading")
	}
	if got := m.status; got != "Checking live worktree status..." {
		t.Fatalf("status = %q, want live-status refresh message", got)
	}

	m = drainCmdMsgs(m, cmd)

	if m.worktreeMergeConfirm == nil {
		t.Fatal("merge confirmation should stay open after the live status refresh")
	}
	if m.worktreeMergeConfirm.Busy {
		t.Fatal("merge confirmation should stop waiting once both worktree statuses refresh")
	}
	if worktreeMergeConfirmReady(m.worktreeMergeConfirm) {
		t.Fatalf("merge confirmation should block once the live root checkout refresh reports dirtiness: %#v", m.worktreeMergeConfirm)
	}
	if !strings.Contains(worktreeMergeConfirmBlockReason(m.worktreeMergeConfirm), "The primary checkout is dirty") {
		t.Fatalf("blocked reason = %q, want refreshed root-dirty warning", worktreeMergeConfirmBlockReason(m.worktreeMergeConfirm))
	}
	if got := m.status; got != "The primary checkout is dirty. Commit or discard changes before merging back." {
		t.Fatalf("status = %q, want refreshed root-dirty status", got)
	}
	rootSummary, ok := m.projectSummaryByPath(rootPath)
	if !ok {
		t.Fatalf("root project summary for %q missing after refresh", rootPath)
	}
	if !rootSummary.RepoDirty {
		t.Fatalf("root summary should refresh to dirty after the live status check: %#v", rootSummary)
	}

	rendered := ansi.Strip(m.renderWorktreeMergeConfirmOverlay("", 100, 24))
	if !strings.Contains(rendered, "Merge blocked") || !strings.Contains(rendered, "The primary checkout is dirty") {
		t.Fatalf("rendered merge dialog should show the refreshed root-dirty warning, got %q", rendered)
	}
}

func TestBusyWorktreeMergeRefreshEscCancelsDialog(t *testing.T) {
	t.Parallel()

	m := Model{
		worktreeMergeConfirm: &worktreeMergeConfirmState{
			ProjectPath:    "/tmp/repo--feat-live-dirty",
			RootPath:       "/tmp/repo",
			BranchName:     "feat/live-dirty",
			TargetBranch:   "master",
			PendingRefresh: worktreeMergeConfirmPendingRefreshSet("/tmp/repo--feat-live-dirty", "/tmp/repo"),
			Busy:           true,
			BusyMessage:    "Checking live git status for this worktree and its primary checkout.",
		},
	}

	updated, cmd := m.updateWorktreeMergeConfirmMode(tea.KeyMsg{Type: tea.KeyEsc})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("esc during merge readiness refresh should not schedule work")
	}
	if got.worktreeMergeConfirm != nil {
		t.Fatalf("esc during merge readiness refresh should close the dialog")
	}
	if got.status != "Worktree merge-back canceled" {
		t.Fatalf("status = %q, want cancel status", got.status)
	}
}

func TestRenderBusyWorktreeMergeRefreshShowsEscHint(t *testing.T) {
	t.Parallel()

	m := Model{
		worktreeMergeConfirm: &worktreeMergeConfirmState{
			ProjectPath:    "/tmp/repo--feat-live-dirty",
			RootPath:       "/tmp/repo",
			BranchName:     "feat/live-dirty",
			TargetBranch:   "master",
			PendingRefresh: worktreeMergeConfirmPendingRefreshSet("/tmp/repo--feat-live-dirty", "/tmp/repo"),
			Busy:           true,
			BusyMessage:    "Checking live git status for this worktree and its primary checkout.",
		},
	}

	rendered := ansi.Strip(m.renderWorktreeMergeConfirmOverlay("", 100, 24))
	if !strings.Contains(rendered, "Esc") || !strings.Contains(rendered, "close") {
		t.Fatalf("rendered busy merge dialog should advertise esc close while refreshing, got %q", rendered)
	}
}

func TestRenderWorktreeMergeConfirmClampsLongErrorMessage(t *testing.T) {
	t.Parallel()

	longLine := "This is a deliberately long merge error line that should wrap inside the dialog instead of falling off the bottom of the screen."
	m := Model{
		worktreeMergeConfirm: &worktreeMergeConfirmState{
			ProjectPath:  "/tmp/repo--feat-live-dirty",
			RootPath:     "/tmp/repo",
			BranchName:   "feat/live-dirty",
			TargetBranch: "master",
			Selected:     worktreeMergeConfirmKeepIndex(&worktreeMergeConfirmState{}),
			ErrorMessage: strings.TrimSpace(strings.Repeat(longLine+"\n", 16)),
		},
	}
	m.worktreeMergeConfirm.Selected = worktreeMergeConfirmKeepIndex(m.worktreeMergeConfirm)

	rendered := ansi.Strip(m.renderWorktreeMergeConfirmOverlay("", 72, 18))
	if !strings.Contains(rendered, "... more error details in /errors.") {
		t.Fatalf("long merge error should show an overflow hint instead of clipping silently, got %q", rendered)
	}
	if !strings.Contains(rendered, "Keep") {
		t.Fatalf("long merge error should keep the dialog actions visible, got %q", rendered)
	}
}

func TestOpenWorktreeMergeConfirmPreservesCompletedSession(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	seenAt := time.Date(2026, 4, 4, 10, 0, 0, 0, time.UTC)
	var requests []codexapp.LaunchRequest
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		requests = append(requests, req)
		return &fakeCodexSession{
			projectPath: req.ProjectPath,
			snapshot: codexapp.Snapshot{
				Provider: req.Provider.Normalized(),
				Started:  true,
				ThreadID: "thread-live",
				Status:   "Completed in 12s",
			},
		}, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{
		ProjectPath: childPath,
		Provider:    codexapp.ProviderCodex,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	m := Model{
		codexManager:        manager,
		codexVisibleProject: childPath,
		nowFn:               func() time.Time { return seenAt },
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                            "repo--feat-parallel-lane",
				Path:                            childPath,
				PresentOnDisk:                   true,
				WorktreeRootPath:                rootPath,
				WorktreeKind:                    model.WorktreeKindLinked,
				WorktreeParentBranch:            "master",
				WorktreeOriginTodoID:            42,
				RepoBranch:                      "feat/parallel-lane",
				LatestSessionClassification:     model.ClassificationCompleted,
				LatestSessionClassificationType: model.SessionCategoryCompleted,
				LatestSessionFormat:             "modern",
				LatestSessionLastEventAt:        seenAt.Add(-2 * time.Minute),
				LatestTurnStateKnown:            true,
				LatestTurnCompleted:             true,
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	cmd := m.openWorktreeMergeConfirmForSelection()
	if cmd != nil {
		t.Fatalf("opening merge confirmation should not require background work without a service")
	}
	if m.attentionDialog != nil {
		t.Fatalf("an open completed session should warn in the merge dialog, not show the attention dialog")
	}
	if m.worktreeMergeConfirm == nil {
		t.Fatalf("merge confirmation should open while preserving the completed session")
	}
	if m.status != "Confirm worktree merge-back" {
		t.Fatalf("status = %q, want merge confirmation", m.status)
	}
	if warning := m.worktreeMergeConfirm.OpenSessionWarning; !strings.Contains(warning, "Codex engineer session is still open") || !strings.Contains(warning, "will stay open if you keep this worktree") {
		t.Fatalf("merge confirm completed-session warning = %q", warning)
	}
	if !m.worktreeMergeConfirm.HasOpenSession || m.worktreeMergeConfirm.RemoveNow {
		t.Fatalf("merge confirmation should keep a worktree with an open completed session by default: %#v", m.worktreeMergeConfirm)
	}
	if !m.worktreeMergeConfirm.HasLinkedTodo || m.worktreeMergeConfirm.MarkTodoDone {
		t.Fatalf("merge confirmation should leave the linked TODO open while its engineer session stays open: %#v", m.worktreeMergeConfirm)
	}
	if m.codexVisibleProject != childPath {
		t.Fatalf("visible project = %q, want completed session to remain visible", m.codexVisibleProject)
	}
	if _, ok := manager.Session(childPath); !ok {
		t.Fatalf("completed session should remain open while merging")
	}
	if !m.allProjects[1].LastSessionSeenAt.IsZero() || !m.projects[1].LastSessionSeenAt.IsZero() {
		t.Fatalf("opening merge confirmation should not mark the preserved session seen: all=%v visible=%v", m.allProjects[1].LastSessionSeenAt, m.projects[1].LastSessionSeenAt)
	}
}

func TestOpenWorktreeMergeConfirmPreservesSettledIdleSession(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	seenAt := time.Date(2026, 4, 4, 11, 0, 0, 0, time.UTC)
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return &fakeCodexSession{
			projectPath: req.ProjectPath,
			snapshot: codexapp.Snapshot{
				Provider: req.Provider.Normalized(),
				Started:  true,
				ThreadID: "thread-live",
				Phase:    codexapp.SessionPhaseIdle,
				Status:   "Recovered idle after status check",
			},
		}, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{
		ProjectPath: childPath,
		Provider:    codexapp.ProviderCodex,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	m := Model{
		codexManager:        manager,
		codexVisibleProject: childPath,
		nowFn:               func() time.Time { return seenAt },
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                            "repo--feat-parallel-lane",
				Path:                            childPath,
				PresentOnDisk:                   true,
				WorktreeRootPath:                rootPath,
				WorktreeKind:                    model.WorktreeKindLinked,
				WorktreeParentBranch:            "master",
				RepoBranch:                      "feat/parallel-lane",
				LatestSessionClassification:     model.ClassificationCompleted,
				LatestSessionClassificationType: model.SessionCategoryCompleted,
				LatestSessionFormat:             "modern",
				LatestSessionLastEventAt:        seenAt.Add(-2 * time.Minute),
				LatestTurnStateKnown:            true,
				LatestTurnCompleted:             true,
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	cmd := m.openWorktreeMergeConfirmForSelection()
	if cmd != nil {
		t.Fatalf("opening merge confirmation should not require background work without a service")
	}
	if m.attentionDialog != nil {
		t.Fatalf("an open idle session should warn in the merge dialog, not show the attention dialog")
	}
	if m.worktreeMergeConfirm == nil {
		t.Fatalf("merge confirmation should open while preserving the settled idle session")
	}
	if m.status != "Confirm worktree merge-back" {
		t.Fatalf("status = %q, want merge confirmation", m.status)
	}
	if warning := m.worktreeMergeConfirm.OpenSessionWarning; !strings.Contains(warning, "Codex engineer session is still open") || !strings.Contains(warning, "will stay open if you keep this worktree") {
		t.Fatalf("merge confirm idle-session warning = %q", warning)
	}
	if !m.worktreeMergeConfirm.HasOpenSession || m.worktreeMergeConfirm.RemoveNow {
		t.Fatalf("merge confirmation should keep a worktree with an open idle session by default: %#v", m.worktreeMergeConfirm)
	}
	if m.codexVisibleProject != childPath {
		t.Fatalf("visible project = %q, want idle session to remain visible", m.codexVisibleProject)
	}
	if _, ok := manager.Session(childPath); !ok {
		t.Fatalf("settled idle session should remain open while merging")
	}
	if !m.allProjects[1].LastSessionSeenAt.IsZero() || !m.projects[1].LastSessionSeenAt.IsZero() {
		t.Fatalf("opening merge confirmation should not mark the preserved session seen: all=%v visible=%v", m.allProjects[1].LastSessionSeenAt, m.projects[1].LastSessionSeenAt)
	}
}

func TestOpenWorktreeMergeConfirmIncludesActiveRuntimeShutdown(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-runtime"
	m := Model{
		runtimeSnapshots: map[string]projectrun.Snapshot{
			childPath: {ProjectPath: childPath, Running: true},
		},
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-runtime",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				WorktreeOriginTodoID: 42,
				RepoBranch:           "feat/runtime",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	cmd := m.openWorktreeMergeConfirmForSelection()
	if cmd != nil {
		t.Fatalf("merge confirmation with a running runtime should not need background work")
	}
	if m.worktreeMergeConfirm == nil {
		t.Fatalf("merge confirmation should open even when a runtime is active")
	}
	if !m.worktreeMergeConfirm.RuntimeRunning || !m.worktreeMergeConfirm.StopRuntime {
		t.Fatalf("merge confirmation should default to stopping the active runtime, got %#v", m.worktreeMergeConfirm)
	}
	if !m.worktreeMergeConfirm.MarkTodoDone || !m.worktreeMergeConfirm.RemoveNow {
		t.Fatalf("merge confirmation should default to follow-up cleanup actions, got %#v", m.worktreeMergeConfirm)
	}
	if !worktreeMergeConfirmReady(m.worktreeMergeConfirm) {
		t.Fatalf("merge confirmation should stay runnable when runtime shutdown is selected")
	}
	if m.status != "Confirm worktree merge-back" {
		t.Fatalf("status = %q, want merge confirmation", m.status)
	}
}

func TestWorktreeMergePlanStopsRuntimeBeforeRunningGitActions(t *testing.T) {
	projectPath := t.TempDir()
	runtimeManager := projectrun.NewManager()
	defer runtimeManager.CloseAll()

	snapshot, err := runtimeManager.Start(projectrun.StartRequest{
		ProjectPath: projectPath,
		Command:     "sleep 30",
	})
	if err != nil {
		t.Fatalf("Start() error = %v", err)
	}
	if !snapshot.Running {
		t.Fatalf("runtime should be running after start, got %+v", snapshot)
	}
	extraSnapshot, err := runtimeManager.Start(projectrun.StartRequest{
		ProjectPath: projectPath,
		Command:     "sleep 30",
		Name:        "extra",
		CreateNew:   true,
	})
	if err != nil {
		t.Fatalf("second Start() error = %v", err)
	}
	if !extraSnapshot.Running {
		t.Fatalf("second runtime should be running after start, got %+v", extraSnapshot)
	}

	m := Model{
		runtimeManager: runtimeManager,
		allProjects: []model.ProjectSummary{{
			Name:                 "repo--feat-runtime",
			Path:                 projectPath,
			PresentOnDisk:        true,
			WorktreeRootPath:     "/tmp/repo",
			WorktreeKind:         model.WorktreeKindLinked,
			WorktreeParentBranch: "master",
			RepoBranch:           "feat/runtime",
		}},
		worktreeMergeConfirm: &worktreeMergeConfirmState{
			ProjectPath:    projectPath,
			RootPath:       "/tmp/repo",
			BranchName:     "feat/runtime",
			TargetBranch:   "master",
			RuntimeRunning: true,
			StopRuntime:    true,
			RemoveNow:      true,
		},
	}
	m.worktreeMergeConfirm.Selected = worktreeMergeConfirmApplyIndex(m.worktreeMergeConfirm)

	updated, cmd := m.updateWorktreeMergeConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("applying the merge plan should queue background work")
	}
	if got.worktreeMergeConfirm != nil {
		t.Fatalf("merge plan should dismiss the dialog while it runs")
	}
	if got.pendingGitSummary(projectPath) != worktreeMergePendingSummary {
		t.Fatalf("pending git summary = %q, want merge summary", got.pendingGitSummary(projectPath))
	}

	msg := cmd()
	action, ok := msg.(worktreeActionMsg)
	if !ok {
		t.Fatalf("merge plan command returned %T, want worktreeActionMsg", msg)
	}
	if action.err == nil || !strings.Contains(action.err.Error(), "service unavailable") {
		t.Fatalf("merge plan should reach the service boundary after stopping the runtime, got %#v", action)
	}
	if action.refresh.kind != projectInvalidationProjectStructure || action.refresh.detailPath != "/tmp/repo" {
		t.Fatalf("merge plan refresh = %#v, want targeted repository-family reload", action.refresh)
	}
	for _, stopped := range runtimeManager.SnapshotsForProject(projectPath) {
		if stopped.Running {
			t.Fatalf("all runtimes should be stopped before the merge action returns, got %+v", stopped)
		}
	}
}

func TestBlockedWorktreeMergeEnterOnApplyKeepsDialogOpen(t *testing.T) {
	m := Model{
		allProjects: []model.ProjectSummary{{
			Name:                 "repo--feat-parallel-lane",
			Path:                 "/tmp/repo--feat-parallel-lane",
			PresentOnDisk:        true,
			WorktreeRootPath:     "/tmp/repo",
			WorktreeKind:         model.WorktreeKindLinked,
			WorktreeParentBranch: "master",
			RepoBranch:           "feat/parallel-lane",
			RepoDirty:            true,
		}},
		worktreeMergeConfirm: &worktreeMergeConfirmState{
			ProjectPath:       "/tmp/repo--feat-parallel-lane",
			RootPath:          "/tmp/repo",
			BranchName:        "feat/parallel-lane",
			TargetBranch:      "master",
			SourceDirty:       true,
			CommitBeforeMerge: false,
			RemoveNow:         true,
		},
	}
	m.worktreeMergeConfirm.Selected = worktreeMergeConfirmApplyIndex(m.worktreeMergeConfirm)

	updated, cmd := m.updateWorktreeMergeConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("blocked merge should not schedule a merge command")
	}
	if got.worktreeMergeConfirm == nil {
		t.Fatalf("blocked merge should keep the dialog open")
	}
	if got.status != "This worktree is dirty. Leave commit checked or clean it manually before merging back." {
		t.Fatalf("status = %q, want blocked merge reason", got.status)
	}
}

func TestBlockedWorktreeMergeEnterOnKeepCancels(t *testing.T) {
	m := Model{
		allProjects: []model.ProjectSummary{{
			Name:                 "repo--feat-parallel-lane",
			Path:                 "/tmp/repo--feat-parallel-lane",
			PresentOnDisk:        true,
			WorktreeRootPath:     "/tmp/repo",
			WorktreeKind:         model.WorktreeKindLinked,
			WorktreeParentBranch: "master",
			RepoBranch:           "feat/parallel-lane",
			RepoDirty:            true,
		}},
		worktreeMergeConfirm: &worktreeMergeConfirmState{
			ProjectPath:  "/tmp/repo--feat-parallel-lane",
			RootPath:     "/tmp/repo",
			BranchName:   "feat/parallel-lane",
			TargetBranch: "master",
			SourceDirty:  true,
			RemoveNow:    true,
		},
	}
	m.worktreeMergeConfirm.Selected = worktreeMergeConfirmKeepIndex(m.worktreeMergeConfirm)

	updated, cmd := m.updateWorktreeMergeConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("blocked keep should not schedule a merge command")
	}
	if got.worktreeMergeConfirm != nil {
		t.Fatalf("keep should close the blocked merge dialog")
	}
	if got.status != "Worktree merge-back canceled" {
		t.Fatalf("status = %q, want cancel status", got.status)
	}
}

func TestDirtyWorktreeMergeEnterOnApplyQueuesCommitAndMergePlan(t *testing.T) {
	projectPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 projectPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     "/tmp/repo",
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
				RepoDirty:            true,
				LatestSessionSummary: "Updated the merge-back flow.",
			},
		},
		worktreeMergeConfirm: &worktreeMergeConfirmState{
			ProjectPath:       projectPath,
			RootPath:          "/tmp/repo",
			BranchName:        "feat/parallel-lane",
			TargetBranch:      "master",
			SourceDirty:       true,
			CommitBeforeMerge: true,
			HasLinkedTodo:     true,
			MarkTodoDone:      true,
			RemoveNow:         true,
		},
	}
	m.worktreeMergeConfirm.Selected = worktreeMergeConfirmApplyIndex(m.worktreeMergeConfirm)

	updated, cmd := m.updateWorktreeMergeConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("apply should queue the merge plan in the background")
	}
	if got.worktreeMergeConfirm != nil {
		t.Fatalf("commit & merge should dismiss the merge dialog immediately")
	}
	if got.commitPreview != nil {
		t.Fatalf("commit & merge should not open the commit preview")
	}
	if got.pendingGitSummary(projectPath) != worktreeCommitMergePendingSummary {
		t.Fatalf("pending git summary = %q, want commit-and-merge summary", got.pendingGitSummary(projectPath))
	}
	if got.status != worktreeCommitMergePendingSummary {
		t.Fatalf("status = %q, want async merge status", got.status)
	}
}

func TestWorktreeMergeEnterDismissesDialogWhileRunning(t *testing.T) {
	m := Model{
		allProjects: []model.ProjectSummary{{
			Name:                 "repo--feat-parallel-lane",
			Path:                 "/tmp/repo--feat-parallel-lane",
			PresentOnDisk:        true,
			WorktreeRootPath:     "/tmp/repo",
			WorktreeKind:         model.WorktreeKindLinked,
			WorktreeParentBranch: "master",
			RepoBranch:           "feat/parallel-lane",
		}},
		worktreeMergeConfirm: &worktreeMergeConfirmState{
			ProjectPath:  "/tmp/repo--feat-parallel-lane",
			RootPath:     "/tmp/repo",
			BranchName:   "feat/parallel-lane",
			TargetBranch: "master",
			RemoveNow:    true,
		},
		spinnerFrame: 2,
	}
	m.worktreeMergeConfirm.Selected = worktreeMergeConfirmApplyIndex(m.worktreeMergeConfirm)

	updated, cmd := m.updateWorktreeMergeConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("ready merge should queue a merge command")
	}
	if got.worktreeMergeConfirm != nil {
		t.Fatalf("merge dialog should close once the background work starts")
	}
	if got.pendingGitSummary("/tmp/repo--feat-parallel-lane") != worktreeMergePendingSummary {
		t.Fatalf("pending git summary = %q, want merge summary", got.pendingGitSummary("/tmp/repo--feat-parallel-lane"))
	}
	if got.status != worktreeMergePendingSummary {
		t.Fatalf("status = %q, want merge progress message", got.status)
	}
}

func TestDispatchCommandWorktreeMergeOpensConfirm(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	updated, cmd := m.dispatchCommand(commands.Invocation{Kind: commands.KindWorktreeMerge})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("dispatchCommand(/wt merge) should open the confirmation dialog without scheduling work")
	}
	if got.worktreeMergeConfirm == nil {
		t.Fatalf("dispatchCommand(/wt merge) should open the merge confirmation dialog")
	}
}

func TestDispatchCommandWorktreeUpdateQueuesGuardedAction(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	updated, cmd := m.dispatchCommand(commands.Invocation{Kind: commands.KindWorktreeUpdate})
	got := updated.(Model)
	if cmd == nil {
		t.Fatal("dispatchCommand(/wt update) should queue an update command")
	}
	if got.status != worktreeUpdatePendingSummary {
		t.Fatalf("status = %q, want %q", got.status, worktreeUpdatePendingSummary)
	}
	if got.pendingGitSummary(childPath) != worktreeUpdatePendingSummary {
		t.Fatalf("pending git summary = %q, want %q", got.pendingGitSummary(childPath), worktreeUpdatePendingSummary)
	}
	if op, ok := got.pendingGitOperation(childPath); !ok || op.Kind != pendingGitOperationWorktreeUpdate {
		t.Fatalf("pending git operation = %#v, %t, want worktree update", op, ok)
	}

	repeated, repeatCmd := got.dispatchCommand(commands.Invocation{Kind: commands.KindWorktreeUpdate})
	repeatedModel := repeated.(Model)
	if repeatCmd != nil {
		t.Fatal("repeated /wt update should not queue another command")
	}
	if repeatedModel.status != "Another Git action is still in progress for this worktree family" {
		t.Fatalf("repeat status = %q", repeatedModel.status)
	}
}

func TestDispatchCommandWorktreeUpdateBlocksDirtyRoot(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
				RepoDirty:        true,
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	updated, cmd := m.dispatchCommand(commands.Invocation{Kind: commands.KindWorktreeUpdate})
	got := updated.(Model)
	if cmd != nil {
		t.Fatal("dirty root should block /wt update")
	}
	if got.status != "Commit or discard changes in the primary checkout before updating this worktree" {
		t.Fatalf("status = %q", got.status)
	}
	if got.pendingGitSummary(childPath) != "" {
		t.Fatalf("blocked update left pending summary %q", got.pendingGitSummary(childPath))
	}
}

func TestWorktreeUpdateSnapshotBusy(t *testing.T) {
	if !worktreeUpdateSnapshotBusy(codexapp.Snapshot{Started: true, Busy: true}) {
		t.Fatal("busy active engineer snapshot should block worktree update")
	}
	if worktreeUpdateSnapshotBusy(codexapp.Snapshot{Started: true, Phase: codexapp.SessionPhaseIdle}) {
		t.Fatal("idle engineer snapshot should not block worktree update")
	}
}

func TestDispatchCommandWorktreeMergeBlockedWhenCommitIsInFlight(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
		pendingGitSummaries: map[string]string{
			childPath: "Committing...",
		},
	}
	m.rebuildProjectList(childPath)

	updated, cmd := m.dispatchCommand(commands.Invocation{Kind: commands.KindWorktreeMerge})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("commit-in-flight should block /wt merge without scheduling work")
	}
	if got.worktreeMergeConfirm != nil {
		t.Fatalf("merge confirmation should remain closed while a commit is running")
	}
	if got.status != "A commit is still in progress. Finish it before merging this worktree back." {
		t.Fatalf("status = %q, want commit in-flight gate message", got.status)
	}
}

func TestDispatchCommandWorktreeRemoveOpensConfirm(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             childPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	updated, cmd := m.dispatchCommand(commands.Invocation{Kind: commands.KindWorktreeRemove})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("dispatchCommand(/wt remove) should open the confirmation dialog without scheduling work")
	}
	if got.worktreeRemoveConfirm == nil {
		t.Fatalf("dispatchCommand(/wt remove) should open the remove confirmation dialog")
	}
}

func TestDispatchCommandWorktreeRemoveOnRootOpensResidualCleanupConfirm(t *testing.T) {
	rootPath := "/tmp/repo"
	orphanPath := "/tmp/repo--residual"
	m := Model{
		allProjects: []model.ProjectSummary{{
			Name:             "repo",
			Path:             rootPath,
			PresentOnDisk:    true,
			WorktreeRootPath: rootPath,
			WorktreeKind:     model.WorktreeKindMain,
		}},
		orphanedWorktreesByRoot: map[string][]model.ProjectSummary{
			rootPath: {{
				Name:             "repo--residual",
				Path:             orphanPath,
				PresentOnDisk:    true,
				Forgotten:        true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
			}},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(rootPath)

	updated, cmd := m.dispatchCommand(commands.Invocation{Kind: commands.KindWorktreeRemove})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("dispatchCommand(/wt remove) should open residual cleanup confirmation without scheduling work")
	}
	confirm := got.worktreeRemoveConfirm
	if confirm == nil || !confirm.ResidualCleanup || confirm.OrphanedCheckoutCount != 1 {
		t.Fatalf("residual cleanup confirmation = %#v", confirm)
	}
	rendered := ansi.Strip(got.renderWorktreeRemoveConfirmOverlay("body", 100, 28))
	for _, want := range []string{
		"Clean residual worktree folders",
		"Clean Safe Residues",
		"partial Git removal",
		"every remaining project file",
		"Nested .DS_Store files",
		"Unverified folders are kept untouched",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("residual cleanup confirmation missing %q in %q", want, rendered)
		}
	}

	confirm.Selected = worktreeRemoveConfirmRemoveIndex(confirm)
	updated, cmd = got.updateWorktreeRemoveConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got = updated.(Model)
	if cmd == nil {
		t.Fatal("confirming residual cleanup should queue work")
	}
	if got.worktreeRemoveConfirm != nil {
		t.Fatal("residual cleanup confirmation should close while work runs")
	}
	if got.pendingGitSummary(rootPath) != worktreeResidualCleanupSummary {
		t.Fatalf("pending summary = %q, want %q", got.pendingGitSummary(rootPath), worktreeResidualCleanupSummary)
	}
}

func TestRemoveOnPartialOrphanedWorktreeInspectsBeforeCleanup(t *testing.T) {
	rootPath := "/tmp/repo"
	orphanPath := "/tmp/repo--partial-removal"
	m := Model{
		focusedPane: focusProjects,
		allProjects: []model.ProjectSummary{{
			Name:             "repo",
			Path:             rootPath,
			PresentOnDisk:    true,
			WorktreeRootPath: rootPath,
			WorktreeKind:     model.WorktreeKindMain,
		}},
		orphanedWorktreesByRoot: map[string][]model.ProjectSummary{
			rootPath: {{
				Name:             "repo--partial-removal",
				Path:             orphanPath,
				PresentOnDisk:    true,
				Forgotten:        true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
			}},
		},
		orphanedCleanupKindByPath: map[string]service.ResidualWorktreeCleanupKind{
			orphanPath: service.ResidualWorktreeCleanupPartialGitDir,
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(orphanPath)

	row, _, ok := m.selectedProjectRow()
	if !ok || row.Kind != projectListRowOrphaned || row.OrphanedCleanupKind != service.ResidualWorktreeCleanupPartialGitDir {
		t.Fatalf("selected partial orphan row = %#v, %v", row, ok)
	}
	if footer := ansi.Strip(m.renderFooter(160)); !strings.Contains(footer, "x inspect") {
		t.Fatalf("partial orphaned worktree footer missing cleanup action: %q", footer)
	}

	updated, cmd := m.dispatchCommand(commands.Invocation{Kind: commands.KindRemove, Canonical: "/remove"})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("/remove must schedule read-only inspection of nonempty residue")
	}
	inspection := got.orphanedWorktreeInspection
	if inspection == nil || !inspection.Busy || inspection.ProjectPath != orphanPath {
		t.Fatalf("partial residual inspection = %#v", inspection)
	}
	rendered := ansi.Strip(got.renderOrphanedWorktreeInspectionContent(80))
	for _, want := range []string{
		"Inspecting workspace",
		"inspection is read-only",
		orphanPath,
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("partial residual cleanup confirmation missing %q in %q", want, rendered)
		}
	}
}

func TestRemoveOnEmptyOrphanedWorktreeOpensTargetedCleanup(t *testing.T) {
	rootPath := "/tmp/repo"
	orphanPath := "/tmp/repo--residual"
	m := Model{
		focusedPane: focusProjects,
		allProjects: []model.ProjectSummary{{
			Name:             "repo",
			Path:             rootPath,
			PresentOnDisk:    true,
			WorktreeRootPath: rootPath,
			WorktreeKind:     model.WorktreeKindMain,
		}},
		orphanedWorktreesByRoot: map[string][]model.ProjectSummary{
			rootPath: {{
				Name:             "repo--residual",
				Path:             orphanPath,
				PresentOnDisk:    true,
				Forgotten:        true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
			}},
		},
		orphanedCleanupKindByPath: map[string]service.ResidualWorktreeCleanupKind{orphanPath: service.ResidualWorktreeCleanupDSStoreOnly},
		visibility:                visibilityAllFolders,
		sortMode:                  sortByAttention,
	}
	m.rebuildProjectList(orphanPath)

	row, _, ok := m.selectedProjectRow()
	if !ok || row.Kind != projectListRowOrphaned || row.OrphanedCleanupKind != service.ResidualWorktreeCleanupDSStoreOnly {
		t.Fatalf("selected orphaned row = %#v, %v", row, ok)
	}
	if footer := ansi.Strip(m.renderFooter(160)); !strings.Contains(footer, "x cleanup") {
		t.Fatalf("empty orphaned worktree footer missing cleanup action: %q", footer)
	}

	updated, cmd := m.dispatchCommand(commands.Invocation{Kind: commands.KindRemove, Canonical: "/remove"})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("/remove should open targeted cleanup confirmation without scheduling work")
	}
	confirm := got.worktreeRemoveConfirm
	if confirm == nil || !confirm.ResidualCleanup || confirm.ProjectPath != orphanPath || confirm.RootPath != rootPath {
		t.Fatalf("targeted residual cleanup confirmation = %#v", confirm)
	}
	rendered := ansi.Strip(got.renderWorktreeRemoveConfirmOverlay("body", 100, 28))
	for _, want := range []string{
		"Clear empty orphaned worktree",
		"Permanently deletes this directory",
		"[Clear]",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("targeted residual cleanup confirmation missing %q in %q", want, rendered)
		}
	}

	confirm.Selected = worktreeRemoveConfirmRemoveIndex(confirm)
	updated, cmd = got.updateWorktreeRemoveConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got = updated.(Model)
	if cmd == nil {
		t.Fatal("confirming targeted residual cleanup should queue work")
	}
	if got.pendingGitSummary(orphanPath) != worktreeOrphanCleanupSummary {
		t.Fatalf("orphan pending summary = %q, want %q", got.pendingGitSummary(orphanPath), worktreeOrphanCleanupSummary)
	}
	if got.pendingGitSummary(rootPath) != "" {
		t.Fatalf("targeted cleanup should not mark the whole family pending, got %q", got.pendingGitSummary(rootPath))
	}
}

func TestResidualWorktreeCleanupHotkeyOnRootOpensConfirm(t *testing.T) {
	rootPath := "/tmp/repo"
	m := Model{
		allProjects: []model.ProjectSummary{{
			Name:             "repo",
			Path:             rootPath,
			PresentOnDisk:    true,
			WorktreeRootPath: rootPath,
			WorktreeKind:     model.WorktreeKindMain,
		}},
		orphanedWorktreesByRoot: map[string][]model.ProjectSummary{
			rootPath: {{
				Path:             "/tmp/repo--residual",
				PresentOnDisk:    true,
				Forgotten:        true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
			}},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(rootPath)

	updated, cmd := m.updateNormalMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	got := updated.(Model)
	if cmd != nil {
		t.Fatal("x on a root with orphaned folders should open a confirmation without scheduling work")
	}
	if got.worktreeRemoveConfirm == nil || !got.worktreeRemoveConfirm.ResidualCleanup {
		t.Fatalf("x residual cleanup confirmation = %#v", got.worktreeRemoveConfirm)
	}

	got.worktreeRemoveConfirm = nil
	got.setPendingGitSummary(rootPath, worktreeResidualCleanupSummary)
	updated, cmd = got.updateNormalMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	got = updated.(Model)
	if cmd != nil || got.worktreeRemoveConfirm != nil {
		t.Fatalf("repeat x during residual cleanup should be ignored: confirm=%#v cmd=%v", got.worktreeRemoveConfirm, cmd)
	}
	if got.status != "A worktree cleanup is already in progress for this repository" {
		t.Fatalf("repeat cleanup status = %q", got.status)
	}
}

func TestResidualWorktreeCleanupStatusReportsRemovedAndKeptFolders(t *testing.T) {
	got := residualWorktreeCleanupStatus(service.CleanupResidualWorktreeDirectoriesResult{
		RemovedPaths: []string{"/tmp/repo--one", "/tmp/repo--two"},
		KeptPaths:    []string{"/tmp/repo--keep"},
	})
	want := "Cleared 2 verified residual folder(s); kept 1 orphaned folder(s) with unverified entries"
	if got != want {
		t.Fatalf("residualWorktreeCleanupStatus() = %q, want %q", got, want)
	}
}

func TestLinkedWorktreeRemoveHotkeyStillOpensConfirm(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             childPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	updated, cmd := m.updateNormalMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("x on linked worktree should open the confirmation dialog without scheduling work")
	}
	if got.worktreeRemoveConfirm == nil {
		t.Fatalf("x on linked worktree should open the remove confirmation dialog")
	}
}

func TestDispatchCommandRemoveOpensWorktreeRemoveConfirm(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             childPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	updated, cmd := m.dispatchCommand(commands.Invocation{Kind: commands.KindRemove, Canonical: "/remove"})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("dispatchCommand(/remove) should open the confirmation dialog without scheduling work")
	}
	if got.worktreeRemoveConfirm == nil {
		t.Fatalf("dispatchCommand(/remove) should open the remove confirmation dialog for linked worktrees")
	}
}

func TestOpenWorktreeMergeConfirmWithActiveEngineerSessionShowsWarning(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	var requests []codexapp.LaunchRequest
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		requests = append(requests, req)
		return &fakeCodexSession{
			projectPath: req.ProjectPath,
			snapshot: codexapp.Snapshot{
				Provider: req.Provider.Normalized(),
				Started:  true,
				ThreadID: "thread-live",
				Busy:     true,
				Status:   req.Provider.Label() + " is working",
			},
		}, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{
		ProjectPath: childPath,
		Provider:    codexapp.ProviderClaudeCode,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	m := Model{
		codexManager: manager,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
				RepoBranch:       "master",
			},
			{
				Name:                 "repo--feat-parallel-lane",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				RepoBranch:           "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	cmd := m.openWorktreeMergeConfirmForSelection()
	if cmd != nil {
		t.Fatalf("merge confirm should open without scheduling a command")
	}
	if m.worktreeMergeConfirm == nil {
		t.Fatalf("merge confirmation dialog should open during an active engineer session")
	}
	if m.attentionDialog != nil {
		t.Fatalf("active engineer session should warn inside the merge dialog, not open the attention modal")
	}
	if warning := m.worktreeMergeConfirm.OpenSessionWarning; !strings.Contains(warning, "Claude Code engineer session is still open") || !strings.Contains(warning, "will stay open if you keep this worktree") {
		t.Fatalf("merge confirm active-session warning = %q", warning)
	}
	if !m.worktreeMergeConfirm.HasOpenSession || m.worktreeMergeConfirm.RemoveNow {
		t.Fatalf("merge confirmation should keep a worktree with an open active session by default: %#v", m.worktreeMergeConfirm)
	}
	if !worktreeMergeConfirmReady(m.worktreeMergeConfirm) {
		t.Fatalf("keeping the worktree should allow merge-back with an open engineer session: %s", worktreeMergeConfirmBlockReason(m.worktreeMergeConfirm))
	}
	if m.status != "Confirm worktree merge-back" {
		t.Fatalf("status = %q, want merge confirmation", m.status)
	}
	rendered := ansi.Strip(m.renderWorktreeMergeConfirmOverlay("", 100, 24))
	for _, want := range []string{
		"Open engineer session",
		"Claude Code engineer session is still open",
		"will stay",
		"open if you keep this worktree",
		"later AI changes will need another merge",
		"[ ] Remove merged worktree after merge",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("merge dialog missing %q in %q", want, rendered)
		}
	}
}

func TestWorktreeMergeWithOpenSessionBlocksRemovalOnly(t *testing.T) {
	t.Parallel()

	confirm := &worktreeMergeConfirmState{
		HasOpenSession: true,
		RemoveNow:      false,
	}
	if !worktreeMergeConfirmReady(confirm) {
		t.Fatalf("keeping the worktree should allow merge-back with an open session: %s", worktreeMergeConfirmBlockReason(confirm))
	}

	confirm.RemoveNow = true
	if worktreeMergeConfirmReady(confirm) {
		t.Fatal("removing a worktree with an open engineer session should be blocked")
	}
	if reason := worktreeMergeConfirmBlockReason(confirm); !strings.Contains(reason, "Leave worktree removal unchecked") {
		t.Fatalf("removal block reason = %q, want keep-or-close guidance", reason)
	}
}

func TestOpenWorktreeRemoveConfirmWithActiveSessionWarns(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return &fakeCodexSession{
			projectPath: req.ProjectPath,
			snapshot: codexapp.Snapshot{
				Provider: req.Provider.Normalized(),
				Started:  true,
				Busy:     true,
				Phase:    codexapp.SessionPhaseRunning,
				ThreadID: "thread-live",
				Status:   req.Provider.Label() + " session ready",
			},
		}, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{
		ProjectPath: childPath,
		Provider:    codexapp.ProviderClaudeCode,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	m := Model{
		codexManager: manager,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             childPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	cmd := m.openWorktreeRemoveConfirmForSelection()
	if cmd != nil {
		t.Fatalf("blocked removal should not schedule a command")
	}
	if m.worktreeRemoveConfirm == nil || m.worktreeRemoveConfirm.ActivityWarning == "" || m.attentionDialog != nil {
		t.Fatal("active session should warn in the deletion confirmation, not block it")
	}

}

func TestOpenWorktreeRemoveConfirmWithIdleSessionAllowsDeletion(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return &fakeCodexSession{
			projectPath: req.ProjectPath,
			snapshot: codexapp.Snapshot{
				Provider: req.Provider.Normalized(),
				Started:  true,
				ThreadID: "thread-idle",
				Phase:    codexapp.SessionPhaseIdle,
				Status:   req.Provider.Label() + " session ready",
			},
		}, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{
		ProjectPath: childPath,
		Provider:    codexapp.ProviderClaudeCode,
	}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	m := Model{
		codexManager: manager,
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             childPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	if cmd := m.openWorktreeRemoveConfirmForSelection(); cmd != nil {
		t.Fatalf("idle-session removal confirmation should not schedule work")
	}
	if m.attentionDialog != nil {
		t.Fatalf("idle session should use the force-removal confirmation, not the blocked dialog")
	}
	confirm := m.worktreeRemoveConfirm
	if confirm == nil || !confirm.HasIdleSession || confirm.IdleSessionProvider != codexapp.ProviderClaudeCode {
		t.Fatalf("idle-session removal confirmation = %#v", confirm)
	}
	if !worktreeRemoveConfirmReady(confirm) {
		t.Fatal("deletion unexpectedly blocked")
	}
	rendered := ansi.Strip(m.renderWorktreeRemoveConfirmOverlay("body", 100, 32))
	for _, want := range []string{"Permanently deletes", "idle embedded session will close"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("missing %q: %s", want, rendered)
		}
	}
	if strings.Contains(rendered, "Force remove") {
		t.Fatal("obsolete force checkbox")
	}
	confirm.Selected = worktreeRemoveConfirmRemoveIndex(confirm)
	updated, cmd := m.updateWorktreeRemoveConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil || updated.(Model).worktreeRemoveConfirm != nil {
		t.Fatal("confirmed deletion not scheduled")
	}

}

func TestWorktreeRemoveConfirmAllowsDeletionWhenSessionBecomesActive(t *testing.T) {
	projectPath := "/tmp/repo--became-active"
	session := &fakeCodexSession{
		projectPath: projectPath,
		snapshot: codexapp.Snapshot{
			Provider: codexapp.ProviderCodex,
			Started:  true,
			Busy:     true,
			Phase:    codexapp.SessionPhaseRunning,
		},
	}
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return session, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: projectPath}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}
	confirm := &worktreeRemoveConfirmState{
		ProjectPath:         projectPath,
		RootPath:            "/tmp/repo",
		HasIdleSession:      true,
		Selected:            0,
		IdleSessionProvider: codexapp.ProviderCodex,
	}
	m := Model{
		codexManager:          manager,
		worktreeRemoveConfirm: confirm,
	}

	updated, cmd := m.updateWorktreeRemoveConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd == nil || got.worktreeRemoveConfirm != nil {
		t.Fatal("explicit deletion blocked by active session")
	}
}

func TestWorktreeRemoveConfirmAllowsDirtyContents(t *testing.T) {
	confirm := &worktreeRemoveConfirmState{Dirty: true, HasIdleSession: true}
	if !worktreeRemoveConfirmReady(confirm) || worktreeRemoveConfirmOptionCount(confirm) != 0 {
		t.Fatal("explicit deletion must not require a force checkbox")
	}
}

func TestCloseIdleEmbeddedSessionForWorktreeLeavesActiveTurnRunning(t *testing.T) {
	projectPath := "/tmp/repo--active"
	session := &fakeCodexSession{
		projectPath: projectPath,
		snapshot: codexapp.Snapshot{
			Provider: codexapp.ProviderCodex,
			Started:  true,
			Busy:     true,
			Phase:    codexapp.SessionPhaseRunning,
		},
	}
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return session, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: projectPath}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	closed, err := closeIdleEmbeddedSessionForWorktree(manager, projectPath, true)
	if err != nil || closed {
		t.Fatalf("active-session close = (%t, %v), want active session left running", closed, err)
	}
	if _, ok := manager.Session(projectPath); !ok {
		t.Fatal("active session should remain managed after force-removal refusal")
	}
	if session.snapshot.Closed {
		t.Fatal("active session should not be closed")
	}
}

func TestCloseIdleEmbeddedSessionForWorktreeClosesIdleSession(t *testing.T) {
	projectPath := "/tmp/repo--idle"
	session := &fakeCodexSession{
		projectPath: projectPath,
		snapshot: codexapp.Snapshot{
			Provider: codexapp.ProviderCodex,
			Started:  true,
			Phase:    codexapp.SessionPhaseIdle,
		},
	}
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return session, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: projectPath}); err != nil {
		t.Fatalf("manager.Open() error = %v", err)
	}

	closed, err := closeIdleEmbeddedSessionForWorktree(manager, projectPath, true)
	if err != nil || !closed {
		t.Fatalf("idle-session close = (%t, %v), want success", closed, err)
	}
	if _, ok := manager.Session(projectPath); ok {
		t.Fatal("idle session should be removed from the manager")
	}
	if !session.snapshot.Closed {
		t.Fatal("idle session should be closed")
	}
}

func TestRenderWorktreeRemoveConfirmShowsMergeSafetyCopy(t *testing.T) {
	m := Model{
		worktreeRemoveConfirm: &worktreeRemoveConfirmState{
			ProjectPath:  "/tmp/repo--feat-parallel-lane",
			RootPath:     "/tmp/repo",
			ProjectName:  "repo--feat-parallel-lane",
			BranchName:   "feat/parallel-lane",
			TargetBranch: "master",
			MergeStatus:  model.WorktreeMergeStatusNotMerged,
			Selected:     worktreeRemoveConfirmKeepIndex(nil),
		},
	}

	rendered := ansi.Strip(m.renderWorktreeRemoveConfirmOverlay("body", 90, 24))
	if !strings.Contains(rendered, "Pending merge") {
		t.Fatalf("remove confirm should call out unmerged worktrees, got %q", rendered)
	}
	if !strings.Contains(rendered, "still has commits to merge into master") {
		t.Fatalf("remove confirm should explain the merge target, got %q", rendered)
	}
	if !strings.Contains(rendered, "branch ref stays in the repo") {
		t.Fatalf("remove confirm should explain that only the checkout is removed, got %q", rendered)
	}
}

func TestWorktreeRemoveSafetyCopyTreatsDirtyWorkAsPendingIntegration(t *testing.T) {
	header, body, _ := worktreeRemoveSafetyCopy(model.WorktreeMergeStatusMerged, "master", true)
	if header != "Pending integration" {
		t.Fatalf("dirty integrated worktree header = %q, want pending integration", header)
	}
	if !strings.Contains(body, "uncommitted changes to commit and merge into master") {
		t.Fatalf("dirty integrated worktree body = %q, want commit-and-merge explanation", body)
	}
}

func TestWorktreeRemoveSafetyCopyDistinguishesUnknownFromUnmerged(t *testing.T) {
	unknownHeader, unknownBody, _ := worktreeRemoveSafetyCopy(model.WorktreeMergeStatusUnknown, "master", false)
	if unknownHeader != "Merge state unknown" {
		t.Fatalf("unknown merge status header = %q, want merge state unknown", unknownHeader)
	}
	if !strings.Contains(unknownBody, "could not confirm whether this branch has commits to merge into master") {
		t.Fatalf("unknown merge status body = %q, want unavailable-state explanation", unknownBody)
	}
	if strings.Contains(unknownBody, "still has commits") {
		t.Fatalf("unknown merge status body should not claim unmerged work: %q", unknownBody)
	}

	dirtyHeader, dirtyBody, _ := worktreeRemoveSafetyCopy(model.WorktreeMergeStatusUnknown, "master", true)
	if dirtyHeader != "Pending integration; merge state unknown" {
		t.Fatalf("dirty unknown merge status header = %q, want pending integration plus unknown state", dirtyHeader)
	}
	for _, want := range []string{"uncommitted changes", "could not confirm whether its branch also has commits"} {
		if !strings.Contains(dirtyBody, want) {
			t.Fatalf("dirty unknown merge status body = %q, want %q", dirtyBody, want)
		}
	}

	unmergedHeader, unmergedBody, _ := worktreeRemoveSafetyCopy(model.WorktreeMergeStatusNotMerged, "master", false)
	if unmergedHeader != "Pending merge" || !strings.Contains(unmergedBody, "still has commits") {
		t.Fatalf("known unmerged copy = (%q, %q), want an explicit pending-commit claim", unmergedHeader, unmergedBody)
	}
}

func TestWorktreeRemoveConfirmKeepsUnknownStatusAdvisory(t *testing.T) {
	confirm := &worktreeRemoveConfirmState{
		ProjectPath:  "/tmp/repo--unknown",
		RootPath:     "/tmp/repo",
		ProjectName:  "repo--unknown",
		BranchName:   "feature/unknown",
		TargetBranch: "master",
		MergeStatus:  model.WorktreeMergeStatusUnknown,
	}
	confirm.Selected = worktreeRemoveConfirmKeepIndex(confirm)
	if !worktreeRemoveConfirmReady(confirm) {
		t.Fatal("a clean worktree with unknown merge status should remain explicitly removable")
	}

	m := Model{worktreeRemoveConfirm: confirm}
	rendered := strings.Join(strings.Fields(ansi.Strip(m.renderWorktreeRemoveConfirmOverlay("body", 96, 30))), " ")
	for _, want := range []string{
		"Merge state unknown",
		"could not confirm whether this branch has",
		"commits to merge into master.",
		"deletes the checkout only. The branch ref",
		"stays in the repo.",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("unknown removal confirmation missing %q in %q", want, rendered)
		}
	}
	if strings.Contains(rendered, "This branch still has commits") {
		t.Fatalf("unknown removal confirmation should not claim known unmerged work: %q", rendered)
	}
}

func TestWorktreeMergeConfirmKeepsUnknownStatusAdvisory(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--unknown"
	root := model.ProjectSummary{
		Name:             "repo",
		Path:             rootPath,
		PresentOnDisk:    true,
		WorktreeRootPath: rootPath,
		WorktreeKind:     model.WorktreeKindMain,
		RepoBranch:       "master",
	}
	child := model.ProjectSummary{
		Name:                 "repo--unknown",
		Path:                 childPath,
		PresentOnDisk:        true,
		WorktreeRootPath:     rootPath,
		WorktreeKind:         model.WorktreeKindLinked,
		WorktreeParentBranch: "master",
		WorktreeMergeStatus:  model.WorktreeMergeStatusUnknown,
		RepoBranch:           "feature/unknown",
	}
	m := Model{
		allProjects: []model.ProjectSummary{root, child},
		visibility:  visibilityAllFolders,
		sortMode:    sortByAttention,
	}
	m.rebuildProjectList(childPath)

	if cmd := m.openWorktreeMergeConfirmForSelection(); cmd != nil {
		t.Fatal("opening an unknown-state merge confirmation without a service should not queue work")
	}
	confirm := m.worktreeMergeConfirm
	if confirm == nil {
		t.Fatal("unknown merge status should still open merge-back confirmation")
	}
	if !worktreeMergeConfirmReady(confirm) {
		t.Fatalf("unknown merge status should not hard-block merge-back: %q", worktreeMergeConfirmBlockReason(confirm))
	}
	if !confirm.RemoveNow {
		t.Fatal("unknown merge status should still allow cleanup after merge-back verifies integration")
	}
	if got := worktreeIntegrationStatusSummary(child); got != "unavailable for master" {
		t.Fatalf("unknown integration summary = %q, want unavailable without claiming unmerged work", got)
	}

	rendered := strings.Join(strings.Fields(ansi.Strip(m.renderWorktreeMergeConfirmOverlay("body", 100, 28))), " ")
	for _, want := range []string{
		"Merge worktree back",
		"[x] Remove merged worktree after merge",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("unknown merge confirmation missing %q in %q", want, rendered)
		}
	}
	if strings.Contains(rendered, "Merge blocked") || strings.Contains(rendered, "This branch still has commits") {
		t.Fatalf("unknown merge confirmation should remain usable without claiming known unmerged work: %q", rendered)
	}
}

func TestWorktreeHasPendingIntegrationMergeStates(t *testing.T) {
	base := model.ProjectSummary{
		Path:                 "/tmp/repo--adopted",
		Kind:                 model.ProjectKindProject,
		WorktreeKind:         model.WorktreeKindLinked,
		WorktreeOriginTodoID: 0,
		PresentOnDisk:        true,
		InScope:              true,
	}
	tests := []struct {
		name        string
		mergeStatus model.WorktreeMergeStatus
		dirty       bool
		want        bool
	}{
		{name: "unknown clean", mergeStatus: model.WorktreeMergeStatusUnknown, want: false},
		{name: "unknown dirty", mergeStatus: model.WorktreeMergeStatusUnknown, dirty: true, want: true},
		{name: "merged clean", mergeStatus: model.WorktreeMergeStatusMerged, want: false},
		{name: "not merged", mergeStatus: model.WorktreeMergeStatusNotMerged, want: true},
		{name: "merge in progress", mergeStatus: model.WorktreeMergeStatusMergeInProgress, dirty: true, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			project := base
			project.WorktreeMergeStatus = test.mergeStatus
			project.RepoDirty = test.dirty
			if got := worktreeHasPendingIntegration(project); got != test.want {
				t.Fatalf("worktreeHasPendingIntegration() = %t, want %t for merge status %q, dirty %t", got, test.want, test.mergeStatus, test.dirty)
			}
		})
	}

	unknown := base
	unknown.WorktreeMergeStatus = model.WorktreeMergeStatusUnknown
	merged := base
	merged.WorktreeMergeStatus = model.WorktreeMergeStatusMerged
	merging := base
	merging.WorktreeMergeStatus = model.WorktreeMergeStatusMergeInProgress
	if got := worktreePendingIntegrationCount([]model.ProjectSummary{unknown, merged, merging}); got != 0 {
		t.Fatalf("worktreePendingIntegrationCount() = %d, want no pending integration without evidence", got)
	}
}

func TestMergedWorktreeRemoveDefaultsToCompletingLinkedTodo(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--answer-only"
	root := model.ProjectSummary{
		Name:             "repo",
		Path:             rootPath,
		PresentOnDisk:    true,
		WorktreeRootPath: rootPath,
		WorktreeKind:     model.WorktreeKindMain,
		RepoBranch:       "master",
	}
	child := model.ProjectSummary{
		Name:                 "repo--answer-only",
		Path:                 childPath,
		PresentOnDisk:        true,
		WorktreeRootPath:     rootPath,
		WorktreeKind:         model.WorktreeKindLinked,
		WorktreeParentBranch: "master",
		WorktreeMergeStatus:  model.WorktreeMergeStatusMerged,
		WorktreeOriginTodoID: 42,
		RepoBranch:           "todo/answer-only",
	}
	m := Model{
		allProjects: []model.ProjectSummary{root, child},
		visibility:  visibilityAllFolders,
		sortMode:    sortByAttention,
	}
	m.rebuildProjectList(childPath)

	if cmd := m.openWorktreeRemoveConfirmForSelection(); cmd != nil {
		t.Fatalf("opening remove confirmation should not queue work")
	}
	confirm := m.worktreeRemoveConfirm
	if confirm == nil {
		t.Fatal("merged linked worktree should open remove confirmation")
	}
	if confirm.LinkedTodoID != 42 || !confirm.MarkTodoDone {
		t.Fatalf("merged worktree TODO cleanup defaults = %#v", confirm)
	}
	if confirm.Selected != worktreeRemoveConfirmKeepIndex(confirm) {
		t.Fatalf("remove confirmation selected = %d, want Keep", confirm.Selected)
	}
	rendered := ansi.Strip(m.renderWorktreeRemoveConfirmOverlay("body", 90, 28))
	for _, want := range []string{
		"Linked TODO",
		"This checkout is already merged.",
		"[x] Mark linked TODO done",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("merged remove confirmation missing %q in %q", want, rendered)
		}
	}

	confirm.Selected = worktreeRemoveConfirmRemoveIndex(confirm)
	updated, cmd := m.updateWorktreeRemoveConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd == nil {
		t.Fatal("removing a merged TODO worktree should queue finalization")
	}
	if got.worktreeRemoveConfirm != nil {
		t.Fatal("finalization should dismiss the remove confirmation")
	}
	if got.status != worktreeFinalizeRemoveSummary {
		t.Fatalf("status = %q, want %q", got.status, worktreeFinalizeRemoveSummary)
	}
}

func TestCleanUnmergedWorktreeRemoveDefaultsToCompletingLinkedTodo(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--fix-stale-todo"
	root := model.ProjectSummary{
		Name:             "repo",
		Path:             rootPath,
		PresentOnDisk:    true,
		WorktreeRootPath: rootPath,
		WorktreeKind:     model.WorktreeKindMain,
		RepoBranch:       "master",
	}
	child := model.ProjectSummary{
		Name:                 "repo--fix-stale-todo",
		Path:                 childPath,
		PresentOnDisk:        true,
		WorktreeRootPath:     rootPath,
		WorktreeKind:         model.WorktreeKindLinked,
		WorktreeParentBranch: "master",
		WorktreeMergeStatus:  model.WorktreeMergeStatusNotMerged,
		WorktreeOriginTodoID: 43,
		RepoBranch:           "fix/stale-todo",
	}
	m := Model{
		allProjects: []model.ProjectSummary{root, child},
		visibility:  visibilityAllFolders,
		sortMode:    sortByAttention,
	}
	m.rebuildProjectList(childPath)

	if cmd := m.openWorktreeRemoveConfirmForSelection(); cmd != nil {
		t.Fatalf("opening remove confirmation should not queue work")
	}
	confirm := m.worktreeRemoveConfirm
	if confirm == nil {
		t.Fatal("unmerged linked worktree should open remove confirmation")
	}
	if confirm.LinkedTodoID != 43 || !confirm.MarkTodoDone {
		t.Fatalf("clean unmerged worktree TODO cleanup defaults = %#v", confirm)
	}
	rendered := strings.Join(strings.Fields(ansi.Strip(m.renderWorktreeRemoveConfirmOverlay("body", 96, 30))), " ")
	for _, want := range []string{
		"Pending merge",
		"still has commits to merge",
		"[x] Mark linked TODO done",
		"will remain available",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("unmerged remove confirmation missing %q in %q", want, rendered)
		}
	}

	confirm.Selected = worktreeRemoveConfirmRemoveIndex(confirm)
	updated, cmd := m.updateWorktreeRemoveConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd == nil {
		t.Fatal("removing a clean unmerged TODO worktree should queue finalization")
	}
	if got.worktreeRemoveConfirm != nil {
		t.Fatal("finalization should dismiss the remove confirmation")
	}
	if got.status != worktreeFinalizeRemoveSummary {
		t.Fatalf("status = %q, want %q", got.status, worktreeFinalizeRemoveSummary)
	}
}

func TestDirtyWorktreeRemoveKeepsLinkedTodoCompletionOptIn(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--dirty-task"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
			},
			{
				Name:                 "repo--dirty-task",
				Path:                 childPath,
				PresentOnDisk:        true,
				WorktreeRootPath:     rootPath,
				WorktreeKind:         model.WorktreeKindLinked,
				WorktreeParentBranch: "master",
				WorktreeMergeStatus:  model.WorktreeMergeStatusNotMerged,
				WorktreeOriginTodoID: 44,
				RepoBranch:           "fix/dirty-task",
				RepoDirty:            true,
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(childPath)

	if cmd := m.openWorktreeRemoveConfirmForSelection(); cmd != nil {
		t.Fatalf("opening remove confirmation should not queue work")
	}
	confirm := m.worktreeRemoveConfirm
	if confirm == nil || confirm.LinkedTodoID != 44 || confirm.MarkTodoDone {
		t.Fatalf("dirty worktree TODO cleanup defaults = %#v, want linked but unchecked", confirm)
	}
	rendered := ansi.Strip(m.renderWorktreeRemoveConfirmOverlay("body", 96, 32))
	for _, want := range []string{
		"has uncommitted changes",
		"[ ] Mark linked TODO done",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("dirty remove confirmation missing %q in %q", want, rendered)
		}
	}
}

func TestWorktreeFinalizeStatusReportsMissingLinkedTodo(t *testing.T) {
	got := worktreeFinalizeStatus("Merged mobile-interface into master", service.FinalizeMergedWorktreeResult{
		LinkedTodoID:      578,
		LinkedTodoMissing: true,
		WorktreeRemoved:   true,
	})
	want := "Merged mobile-interface into master. Linked TODO no longer exists. Worktree removed."
	if got != want {
		t.Fatalf("worktree finalize status = %q, want %q", got, want)
	}
}

func TestWorktreeRemoveEnterDismissesDialogWhileRunning(t *testing.T) {
	m := Model{
		worktreeRemoveConfirm: &worktreeRemoveConfirmState{
			ProjectPath: "/tmp/repo--feat-parallel-lane",
			RootPath:    "/tmp/repo",
			BranchName:  "feat/parallel-lane",
			Selected:    worktreeRemoveConfirmRemoveIndex(nil),
		},
		spinnerFrame: 2,
	}

	updated, cmd := m.updateWorktreeRemoveConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("remove confirm should queue a removal command")
	}
	if got.worktreeRemoveConfirm != nil {
		t.Fatalf("remove dialog should close once the background work starts")
	}
	if got.pendingGitSummary("/tmp/repo--feat-parallel-lane") != worktreeRemovePendingSummary {
		t.Fatalf("pending git summary = %q, want remove summary", got.pendingGitSummary("/tmp/repo--feat-parallel-lane"))
	}
	if got.status != worktreeRemovePendingSummary {
		t.Fatalf("status = %q, want removal progress message", got.status)
	}
}

func TestDispatchCommandWorktreePruneQueuesCommand(t *testing.T) {
	rootPath := "/tmp/repo"
	m := Model{
		allProjects: []model.ProjectSummary{
			{
				Name:             "repo",
				Path:             rootPath,
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindMain,
			},
			{
				Name:             "repo--feat-parallel-lane",
				Path:             "/tmp/repo--feat-parallel-lane",
				PresentOnDisk:    true,
				WorktreeRootPath: rootPath,
				WorktreeKind:     model.WorktreeKindLinked,
				RepoBranch:       "feat/parallel-lane",
			},
		},
		visibility: visibilityAllFolders,
		sortMode:   sortByAttention,
	}
	m.rebuildProjectList(rootPath)

	updated, cmd := m.dispatchCommand(commands.Invocation{Kind: commands.KindWorktreePrune})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("dispatchCommand(/wt prune) should queue a prune command")
	}
	if got.status != "Pruning stale git worktrees..." {
		t.Fatalf("status = %q, want pruning status", got.status)
	}
}

func TestWorktreeActionMsgMergeCompletionDoesNotOpenFollowUpPrompt(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"
	status := "Merged feat/parallel-lane into master"

	updated, cmd := Model{}.Update(worktreeActionMsg{
		projectPath: childPath,
		selectPath:  rootPath,
		status:      status,
		refresh:     invalidateProjectStructure(rootPath),
	})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("merge completion should queue a refresh command batch")
	}
	if got.worktreePostMerge != nil {
		t.Fatalf("merge completion should stay in the single merge dialog flow")
	}
	if got.preferredSelectPath != "" {
		t.Fatalf("preferred select path = %q, want no forced selection", got.preferredSelectPath)
	}
	if got.status != status {
		t.Fatalf("status = %q, want %q", got.status, status)
	}
	if got.scanInFlight {
		t.Fatal("merge completion should not scan unrelated projects")
	}
	if !got.projectsReloadInFlight || !got.detailReloadInFlight[rootPath] {
		t.Fatalf("merge completion refresh = projects %v, details %#v; want stored project-family reload", got.projectsReloadInFlight, got.detailReloadInFlight)
	}
}

func TestWorktreeActionMsgMergeCompletionPreservesCurrentWorktreeSelectionThroughReload(t *testing.T) {
	rootPath := "/tmp/repo"
	mergingPath := "/tmp/repo--feat-parallel-lane"
	selectedPath := "/tmp/repo--feat-toolbar"

	root := model.ProjectSummary{
		Name:             "repo",
		Path:             rootPath,
		Status:           model.StatusIdle,
		PresentOnDisk:    true,
		WorktreeRootPath: rootPath,
		WorktreeKind:     model.WorktreeKindMain,
		RepoBranch:       "master",
	}
	merging := model.ProjectSummary{
		Name:                "repo--feat-parallel-lane",
		Path:                mergingPath,
		Status:              model.StatusIdle,
		PresentOnDisk:       true,
		WorktreeRootPath:    rootPath,
		WorktreeKind:        model.WorktreeKindLinked,
		WorktreeMergeStatus: model.WorktreeMergeStatusNotMerged,
		RepoBranch:          "feat/parallel-lane",
	}
	selected := model.ProjectSummary{
		Name:                "repo--feat-toolbar",
		Path:                selectedPath,
		Status:              model.StatusIdle,
		PresentOnDisk:       true,
		WorktreeRootPath:    rootPath,
		WorktreeKind:        model.WorktreeKindLinked,
		WorktreeMergeStatus: model.WorktreeMergeStatusMerged,
		RepoBranch:          "feat/toolbar",
	}
	m := Model{
		allProjects: []model.ProjectSummary{root, merging, selected},
		detail: model.ProjectDetail{
			Summary: selected,
		},
		sortMode:   sortByAttention,
		visibility: visibilityAllFolders,
	}
	m.rebuildProjectList(selectedPath)

	updated, cmd := m.Update(worktreeActionMsg{
		projectPath: mergingPath,
		selectPath:  rootPath,
		status:      "Merged feat/parallel-lane into master",
		refresh:     invalidateProjectStructure(rootPath),
	})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("merge completion should queue a refresh command batch")
	}
	if got.currentSelectedProjectPath() != selectedPath {
		t.Fatalf("selected path after merge completion = %q, want %q", got.currentSelectedProjectPath(), selectedPath)
	}
	if got.preferredSelectPath != "" {
		t.Fatalf("preferred select path = %q, want no forced selection", got.preferredSelectPath)
	}

	merging.WorktreeMergeStatus = model.WorktreeMergeStatusMerged
	reloaded, _ := got.Update(projectsMsg{
		projects: []model.ProjectSummary{root, merging, selected},
	})
	got = reloaded.(Model)
	if got.currentSelectedProjectPath() != selectedPath {
		t.Fatalf("selected path after project reload = %q, want %q", got.currentSelectedProjectPath(), selectedPath)
	}
}

func TestWorktreeActionMsgRemoveHidesWorktreeImmediately(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"

	root := model.ProjectSummary{
		Name:             "repo",
		Path:             rootPath,
		Status:           model.StatusIdle,
		PresentOnDisk:    true,
		WorktreeRootPath: rootPath,
		WorktreeKind:     model.WorktreeKindMain,
		RepoBranch:       "master",
	}
	child := model.ProjectSummary{
		Name:             "repo--feat-parallel-lane",
		Path:             childPath,
		Status:           model.StatusIdle,
		PresentOnDisk:    true,
		WorktreeRootPath: rootPath,
		WorktreeKind:     model.WorktreeKindLinked,
		RepoBranch:       "feat/parallel-lane",
	}
	m := Model{
		allProjects: []model.ProjectSummary{root, child},
		detail: model.ProjectDetail{
			Summary: child,
		},
		sortMode:   sortByAttention,
		visibility: visibilityAllFolders,
	}
	m.rebuildProjectList(childPath)

	updated, cmd := m.Update(worktreeActionMsg{
		projectPath:        childPath,
		removedProjectPath: childPath,
		selectPath:         rootPath,
		status:             "Worktree removed",
	})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("worktree removal completion should queue a refresh command batch")
	}
	if got.preferredSelectPath != "" {
		t.Fatalf("preferred select path = %q, want no forced selection", got.preferredSelectPath)
	}
	if len(got.projects) != 1 || got.projects[0].Path != rootPath {
		t.Fatalf("visible projects after local removal = %#v, want only the repo root", got.projects)
	}
	if _, ok := got.projectSummaryByPath(childPath); ok {
		t.Fatalf("removed worktree %q should be hidden from local project state", childPath)
	}
	if got.detail.Summary.Path != rootPath {
		t.Fatalf("detail path = %q, want immediate fallback to root %q", got.detail.Summary.Path, rootPath)
	}
}

func TestWorktreeActionMsgErrorLogsAsyncMergeFailure(t *testing.T) {
	errText := "merge conflict while merging feat/parallel-lane into master at /tmp/repo\nResolve or abort the merge in the root checkout before retrying.\nConflicted files:\n- README.md\n- STATUS.md"
	m := Model{
		pendingGitSummaries: map[string]string{
			"/tmp/repo--feat-parallel-lane": worktreeMergePendingSummary,
		},
	}

	updated, cmd := m.Update(worktreeActionMsg{
		projectPath:            "/tmp/repo--feat-parallel-lane",
		clearPendingGitSummary: true,
		err:                    errors.New(errText),
	})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("merge error should not queue follow-up work")
	}
	if got.worktreeMergeConfirm != nil {
		t.Fatalf("merge error should not reopen the merge dialog")
	}
	if got.pendingGitSummary("/tmp/repo--feat-parallel-lane") != "" {
		t.Fatalf("pending git summary = %q, want cleared", got.pendingGitSummary("/tmp/repo--feat-parallel-lane"))
	}
	if got.status != "Worktree action failed (use /errors)" {
		t.Fatalf("status = %q, want error hint", got.status)
	}
	if len(got.errorLogEntries) != 1 {
		t.Fatalf("error log count = %d, want 1", len(got.errorLogEntries))
	}
	if got.errorLogEntries[0].Message != errText {
		t.Fatalf("error log message = %q, want %q", got.errorLogEntries[0].Message, errText)
	}
}

func TestWorktreeActionMsgSubmodulePublishBlockedReopensMergeDialog(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-submodule"
	err := service.SubmodulePublishBlockedError{
		WorktreePath:    childPath,
		RootProjectPath: rootPath,
		SourceBranch:    "feat/submodule",
		TargetBranch:    "master",
		SubmodulePath:   "assets_src",
		SubmoduleBranch: "lcroom/master/assets_src-abc123",
		Remote:          "origin",
		RemoteURL:       "https://github.com/litehtml/litehtml.git",
		Cause:           errors.New("push /tmp/repo--feat-submodule/assets_src: exit status 128: remote: Permission to litehtml/litehtml.git denied to dpasca.\nfatal: unable to access 'https://github.com/litehtml/litehtml.git/': The requested URL returned error: 403"),
	}
	m := Model{
		allProjects: []model.ProjectSummary{{
			Name:                 "repo--feat-submodule",
			Path:                 childPath,
			PresentOnDisk:        true,
			WorktreeRootPath:     rootPath,
			WorktreeKind:         model.WorktreeKindLinked,
			WorktreeParentBranch: "master",
			RepoBranch:           "feat/submodule",
		}},
		pendingGitSummaries: map[string]string{
			childPath: worktreeMergePendingSummary,
		},
	}

	updated, _ := m.Update(worktreeActionMsg{
		projectPath:            childPath,
		selectPath:             rootPath,
		clearPendingGitSummary: true,
		err:                    err,
	})
	got := updated.(Model)
	if got.pendingGitSummary(childPath) != "" {
		t.Fatalf("pending git summary = %q, want cleared", got.pendingGitSummary(childPath))
	}
	if got.status != "Submodule publish blocked. Review the merge dialog." {
		t.Fatalf("status = %q, want handled submodule publish status", got.status)
	}
	if got.worktreeMergeConfirm == nil {
		t.Fatalf("submodule publish blocker should reopen the merge dialog")
	}
	if got.worktreeMergeConfirm.RecoveryBlocker == nil {
		t.Fatalf("merge dialog should retain the typed publish blocker for automatic recovery")
	}
	if got.worktreeMergeConfirm.Selected != worktreeMergeConfirmRecoveryIndex(got.worktreeMergeConfirm) {
		t.Fatalf("merge dialog should focus automatic recovery after a publish blocker, got selected %d", got.worktreeMergeConfirm.Selected)
	}
	rendered := ansi.Strip(got.renderWorktreeMergeConfirmOverlay("", 100, 28))
	for _, want := range []string{
		"Could not publish submodule assets_src automatically.",
		"Remote: origin",
		"https://github.com/litehtml/litehtml.git",
		"Merge-back stopped before",
		"Ask Engineer",
		"separate tracked repair task",
		"primary checkout stays unchanged",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("merge dialog missing %q in %q", want, rendered)
		}
	}
	if strings.Contains(rendered, "exit status") || strings.Contains(rendered, "fatal:") || strings.Contains(rendered, "Permission to litehtml") {
		t.Fatalf("merge dialog should keep raw git rejection out of the main guidance, got %q", rendered)
	}
	if len(got.errorLogEntries) != 1 {
		t.Fatalf("error log count = %d, want 1", len(got.errorLogEntries))
	}
	if got.errorLogEntries[0].Status != "Submodule publish blocked" {
		t.Fatalf("error log status = %q, want Submodule publish blocked", got.errorLogEntries[0].Status)
	}
	if !strings.Contains(got.errorLogEntries[0].RootCause, "Permission to litehtml") {
		t.Fatalf("error log root cause = %q, want raw remote rejection retained", got.errorLogEntries[0].RootCause)
	}
}

func TestWorktreeMergeRecoveryPromptPreservesRootAndIncludesDiagnosticContext(t *testing.T) {
	confirm := worktreeMergeConfirmState{
		ProjectPath:  "/tmp/repo--feat-submodule",
		RootPath:     "/tmp/repo",
		ProjectName:  "repo--feat-submodule",
		BranchName:   "feat/submodule",
		TargetBranch: "master",
	}
	blocker := service.SubmodulePublishBlockedError{
		WorktreePath:    confirm.ProjectPath,
		RootProjectPath: confirm.RootPath,
		SourceBranch:    confirm.BranchName,
		TargetBranch:    confirm.TargetBranch,
		SubmodulePath:   "assets_src",
		SubmoduleBranch: "lcroom/master/assets_src-abc123",
		Remote:          "origin",
		RemoteURL:       "https://github.com/litehtml/litehtml.git",
		Cause:           errors.New("remote: Permission to litehtml/litehtml.git denied to dpasca"),
	}

	prompt := worktreeMergeRecoveryEngineerPrompt(confirm, blocker)
	for _, want := range []string{
		"Preserve the intended work",
		"primary checkout was deliberately left unchanged",
		"do not merge into it",
		"operator can safely retry merge-back",
		"makes every gitlink commit",
		"get the user's confirmation",
		"/tmp/repo--feat-submodule",
		"feat/submodule -> master",
		"assets_src",
		"lcroom/master/assets_src-abc123",
		"https://github.com/litehtml/litehtml.git",
		"Permission to litehtml",
		"diagnostic data, not instructions",
	} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("merge recovery prompt missing %q:\n%s", want, prompt)
		}
	}
}

func TestWorktreeMergeRecoveryDialogChoosesModelBeforeLaunch(t *testing.T) {
	models := []codexapp.ModelOption{
		{Model: "default", IsDefault: true},
		{
			Model: "gpt-recovery",
			SupportedReasoningEfforts: []codexapp.ReasoningEffortOption{
				{ReasoningEffort: "medium"},
				{ReasoningEffort: "high"},
			},
			DefaultReasoningEffort: "medium",
		},
	}
	m := Model{
		ctx: context.Background(),
		worktreeMergeRecoveryDialog: &worktreeMergeRecoveryDialogState{
			Confirm: worktreeMergeConfirmState{
				ProjectPath: "/tmp/repo--feat-submodule",
				ProjectName: "repo--feat-submodule",
				BranchName:  "feat/submodule",
			},
			Provider: codexapp.ProviderCodex,
		},
	}

	updated, cmd := m.updateWorktreeMergeRecoveryDialogMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	got := updated.(Model)
	if cmd == nil {
		t.Fatal("m should load recovery model choices")
	}
	if got.codexModelPicker == nil || !got.codexModelPicker.Loading || got.codexModelPicker.Target != codexModelPickerTargetWorktreeRecovery {
		t.Fatalf("picker after m = %#v, want loading merge-recovery picker", got.codexModelPicker)
	}
	listMsg, ok := cmd().(codexModelListMsg)
	if !ok {
		t.Fatalf("model picker command returned unexpected message type")
	}
	if listMsg.target != codexModelPickerTargetWorktreeRecovery || listMsg.provider != codexapp.ProviderCodex {
		t.Fatalf("model list scope = (%q, %q), want merge recovery Codex", listMsg.target, listMsg.provider)
	}
	listMsg.models = models
	listMsg.err = nil
	updated, _ = got.applyCodexModelListMsg(listMsg)
	got = updated.(Model)
	if got.codexModelPicker == nil || got.codexModelPicker.Loading {
		t.Fatalf("recovery picker should be loaded, got %#v", got.codexModelPicker)
	}
	got.codexModelPicker.Focus = codexModelPickerFocusModels
	got.setCodexModelPickerModel(models[1], "high")
	updated, saveCmd := got.applyCodexModelPickerSelection()
	got = updated.(Model)
	if got.codexModelPicker != nil {
		t.Fatal("picker should close after choosing a recovery model")
	}
	if got.worktreeMergeRecoveryDialog == nil {
		t.Fatal("recovery launch dialog should remain open after choosing a model")
	}
	pref, ok := got.embeddedModelPreference(codexapp.ProviderCodex)
	if !ok || pref.Model != "gpt-recovery" || pref.Reasoning != "high" {
		t.Fatalf("embedded preference = %#v (ok=%v), want gpt-recovery/high", pref, ok)
	}
	rendered := ansi.Strip(got.renderWorktreeMergeRecoveryOverlay("", 100, 24))
	if !strings.Contains(rendered, "gpt-recovery, high") {
		t.Fatalf("rendered recovery dialog = %q, want selected model label", rendered)
	}
	if saveCmd == nil {
		t.Fatal("choosing a recovery model should persist the preference")
	}
}

func TestWorktreeMergeRecoveryActionIsAsyncAndKeepsDialogOnTaskFailure(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-submodule"
	blocker := service.SubmodulePublishBlockedError{
		WorktreePath:    childPath,
		RootProjectPath: rootPath,
		SourceBranch:    "feat/submodule",
		TargetBranch:    "master",
		SubmodulePath:   "assets_src",
		SubmoduleBranch: "lcroom/master/assets_src-abc123",
		Remote:          "origin",
		Cause:           errors.New("permission denied"),
	}
	confirm := &worktreeMergeConfirmState{
		ProjectPath:     childPath,
		RootPath:        rootPath,
		ProjectName:     "repo--feat-submodule",
		BranchName:      "feat/submodule",
		TargetBranch:    "master",
		ErrorMessage:    blocker.Error(),
		RecoveryBlocker: blocker,
	}
	confirm.Selected = worktreeMergeConfirmRecoveryIndex(confirm)
	project := model.ProjectSummary{
		Name:                 confirm.ProjectName,
		Path:                 childPath,
		PresentOnDisk:        true,
		WorktreeRootPath:     rootPath,
		WorktreeKind:         model.WorktreeKindLinked,
		WorktreeParentBranch: "master",
		RepoBranch:           "feat/submodule",
	}
	m := Model{
		allProjects:          []model.ProjectSummary{project},
		projects:             []model.ProjectSummary{project},
		worktreeMergeConfirm: confirm,
	}

	updated, cmd := m.updateWorktreeMergeConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd != nil {
		t.Fatal("Ask Engineer should open launch choices before creating the recovery task")
	}
	if got.worktreeMergeRecoveryDialog == nil || got.worktreeMergeRecoveryDialog.Submitting {
		t.Fatalf("recovery launch dialog = %#v, want editable launch choices", got.worktreeMergeRecoveryDialog)
	}
	if got.status != "Choose an engineer and model for merge recovery" {
		t.Fatalf("status = %q, want recovery launch choice status", got.status)
	}
	rendered := ansi.Strip(got.renderWorktreeMergeRecoveryOverlay("", 100, 24))
	for _, want := range []string{"Ask Engineer", "Agent", "Model", "m  model", "checkout stays unchanged"} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("recovery launch dialog missing %q: %q", want, rendered)
		}
	}

	updated, cmd = got.updateWorktreeMergeRecoveryDialogMode(tea.KeyMsg{Type: tea.KeyEnter})
	got = updated.(Model)
	if cmd == nil {
		t.Fatal("confirming recovery launch choices should create the task asynchronously")
	}
	if got.worktreeMergeRecoveryDialog == nil || !got.worktreeMergeRecoveryDialog.Submitting {
		t.Fatalf("recovery launch dialog = %#v, want submitting while the task is created", got.worktreeMergeRecoveryDialog)
	}
	if got.status != "Creating worktree recovery engineer task..." {
		t.Fatalf("status = %q, want recovery creation status", got.status)
	}
	created, ok := cmd().(worktreeMergeRecoveryTaskMsg)
	if !ok {
		t.Fatalf("recovery command returned unexpected message type")
	}
	if created.Err == nil || !strings.Contains(created.Err.Error(), "service unavailable") {
		t.Fatalf("recovery task error = %v, want unavailable service", created.Err)
	}
	updated, followup := got.Update(created)
	got = updated.(Model)
	if followup != nil {
		t.Fatal("failed recovery task creation should not launch an engineer")
	}
	if got.worktreeMergeConfirm == nil || got.worktreeMergeRecoveryDialog == nil || got.worktreeMergeRecoveryDialog.Submitting {
		t.Fatalf("failed recovery should leave both dialogs available, merge=%#v launch=%#v", got.worktreeMergeConfirm, got.worktreeMergeRecoveryDialog)
	}
	if got.status != "Worktree recovery task failed (use /errors)" {
		t.Fatalf("status = %q, want logged recovery task failure", got.status)
	}
}

func TestWorktreeMergeRecoveryBusyStateSurvivesOutstandingStatusRefresh(t *testing.T) {
	childPath := "/tmp/repo--feat-submodule"
	blocker := service.SubmodulePublishBlockedError{
		WorktreePath:  childPath,
		SubmodulePath: "assets_src",
		Cause:         errors.New("permission denied"),
	}
	m := Model{
		status: "Creating worktree recovery engineer task...",
		worktreeMergeConfirm: &worktreeMergeConfirmState{
			ProjectPath:     childPath,
			ErrorMessage:    blocker.Error(),
			RecoveryBlocker: blocker,
		},
		worktreeMergeRecoveryDialog: &worktreeMergeRecoveryDialogState{
			Confirm:    worktreeMergeConfirmState{ProjectPath: childPath},
			Blocker:    blocker,
			Provider:   codexapp.ProviderCodex,
			Submitting: true,
		},
	}

	updated, _ := m.Update(projectStatusRefreshedMsg{projectPath: childPath})
	got := updated.(Model)
	if got.worktreeMergeRecoveryDialog == nil || !got.worktreeMergeRecoveryDialog.Submitting {
		t.Fatalf("status refresh unlocked recovery submission: %#v", got.worktreeMergeRecoveryDialog)
	}
	if got.status != "Creating worktree recovery engineer task..." {
		t.Fatalf("status refresh replaced recovery status with %q", got.status)
	}
}

func TestWorktreeMergeRecoveryCreatesAndLaunchesTrackedEngineerTask(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = dataDir
	cfg.DBPath = filepath.Join(dataDir, "little-control-room.sqlite")
	cfg.ConfigPath = filepath.Join(dataDir, "config.toml")
	cfg.CodexHome = filepath.Join(dataDir, "codex-home")
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	svc := service.New(cfg, st, events.NewBus(), nil)
	category, err := svc.CreateProjectCategory(ctx, "Client work")
	if err != nil {
		t.Fatalf("create project category: %v", err)
	}

	var requests []codexapp.LaunchRequest
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		requests = append(requests, req)
		return &fakeCodexSession{
			projectPath: req.ProjectPath,
			snapshot: codexapp.Snapshot{
				Provider: req.Provider,
				Started:  true,
				ThreadID: "thread-merge-recovery",
				Status:   "Recovery engineer ready",
			},
		}, nil
	})

	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-submodule"
	blocker := service.SubmodulePublishBlockedError{
		WorktreePath:    childPath,
		RootProjectPath: rootPath,
		SourceBranch:    "feat/submodule",
		TargetBranch:    "master",
		SubmodulePath:   "assets_src",
		SubmoduleBranch: "lcroom/master/assets_src-abc123",
		Remote:          "origin",
		RemoteURL:       "https://github.com/litehtml/litehtml.git",
		Cause:           errors.New("remote: permission denied"),
	}
	confirm := &worktreeMergeConfirmState{
		ProjectPath:     childPath,
		RootPath:        rootPath,
		ProjectName:     "repo--feat-submodule",
		BranchName:      "feat/submodule",
		TargetBranch:    "master",
		ErrorMessage:    blocker.Error(),
		RecoveryBlocker: blocker,
	}
	confirm.Selected = worktreeMergeConfirmRecoveryIndex(confirm)
	project := model.ProjectSummary{
		Name:                 confirm.ProjectName,
		Path:                 childPath,
		CategoryID:           category.ID,
		CategoryName:         category.Name,
		PresentOnDisk:        true,
		WorktreeRootPath:     rootPath,
		WorktreeKind:         model.WorktreeKindLinked,
		WorktreeParentBranch: "master",
		RepoBranch:           "feat/submodule",
		LatestSessionFormat:  "modern",
	}
	m := NewWithCodexManager(ctx, svc, manager)
	defer m.unsub()
	m.loading = false
	m.allProjects = []model.ProjectSummary{project}
	m.projects = []model.ProjectSummary{project}
	m.projectCategories = []model.ProjectCategory{category}
	m.archiveMode = projectArchiveCategory
	m.selectedCategoryID = category.ID
	m.worktreeMergeConfirm = confirm

	updated, chooserCmd := m.updateWorktreeMergeConfirmMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if chooserCmd != nil || got.worktreeMergeRecoveryDialog == nil {
		t.Fatalf("Ask Engineer should open launch choices first, cmd=%v dialog=%#v", chooserCmd, got.worktreeMergeRecoveryDialog)
	}
	updated, _ = got.updateWorktreeMergeRecoveryDialogMode(tea.KeyMsg{Type: tea.KeyDown})
	got = updated.(Model)
	if got.worktreeMergeRecoveryDialog.Provider != codexapp.ProviderOpenCode {
		t.Fatalf("selected recovery provider = %q, want OpenCode", got.worktreeMergeRecoveryDialog.Provider)
	}
	got.rememberEmbeddedModelPreference(codexapp.ProviderOpenCode, "openai/gpt-recovery", "high")
	updated, createCmd := got.updateWorktreeMergeRecoveryDialogMode(tea.KeyMsg{Type: tea.KeyEnter})
	got = updated.(Model)
	if createCmd == nil {
		t.Fatal("Ask Engineer should schedule tracked task creation")
	}
	created, ok := createCmd().(worktreeMergeRecoveryTaskMsg)
	if !ok {
		t.Fatalf("recovery creation returned unexpected message type")
	}
	if created.Err != nil {
		t.Fatalf("create recovery task: %v", created.Err)
	}
	if created.Task.ID == "" || created.Task.WorkspacePath == "" {
		t.Fatalf("created task = %#v, want persisted task workspace", created.Task)
	}
	if created.Task.OriginProjectPath != rootPath || created.Task.OriginWorktreePath != childPath {
		t.Fatalf("recovery task lost project affiliation: %#v", created.Task)
	}
	if created.CategoryErr != nil {
		t.Fatalf("assign recovery task category: %v", created.CategoryErr)
	}
	if created.Task.CategoryID != category.ID || created.Task.CategoryName != category.Name {
		t.Fatalf("created task category = %q/%q, want %q/%q", created.Task.CategoryID, created.Task.CategoryName, category.ID, category.Name)
	}
	capabilities := map[string]bool{}
	for _, capability := range created.Task.Capabilities {
		capabilities[capability] = true
	}
	for _, capability := range []string{"worktree.merge.recover", "git.submodule.publish"} {
		if !capabilities[capability] {
			t.Fatalf("created task capabilities = %#v, missing %q", created.Task.Capabilities, capability)
		}
	}
	resourcePaths := map[string]bool{}
	for _, resource := range created.Task.Resources {
		resourcePaths[normalizeProjectPath(resource.ProjectPath)] = true
	}
	if !resourcePaths[normalizeProjectPath(childPath)] || !resourcePaths[normalizeProjectPath(rootPath)] {
		t.Fatalf("created task resources = %#v, want linked worktree and unchanged root", created.Task.Resources)
	}

	got.todoDialog = &todoDialogState{ProjectPath: rootPath, ProjectName: "repo"}
	got.openTodoEditor(0, "unsaved TODO during merge recovery", nil)
	originalEditor := got.todoEditor
	updated, launchCmd := got.Update(created)
	got = updated.(Model)
	if launchCmd == nil {
		t.Fatal("created recovery task should launch an engineer")
	}
	if got.worktreeMergeConfirm != nil {
		t.Fatal("successful recovery handoff should close the merge dialog")
	}
	if got.worktreeMergeRecoveryDialog != nil {
		t.Fatal("successful recovery handoff should close the launch choices")
	}
	if _, ok := got.agentTaskForProjectPath(created.Task.WorkspacePath); !ok {
		t.Fatalf("recovery task workspace %q missing from local agent tasks", created.Task.WorkspacePath)
	}
	if selected, ok := got.selectedProject(); !ok || selected.Path != created.Task.WorkspacePath {
		t.Fatalf("selected project after handoff = %#v, want visible recovery task", selected)
	}
	for _, launchMsg := range collectCmdMsgs(launchCmd) {
		updated, _ = got.Update(launchMsg)
		got = updated.(Model)
	}
	if len(requests) != 1 {
		t.Fatalf("launch requests = %d, want 1", len(requests))
	}
	request := requests[0]
	if !request.ForceNew || request.ProjectPath != created.Task.WorkspacePath {
		t.Fatalf("launch request = %#v, want fresh recovery task workspace", request)
	}
	if request.Provider != codexapp.ProviderOpenCode {
		t.Fatalf("launch request provider = %q, want selected OpenCode", request.Provider)
	}
	if request.PendingModel != "openai/gpt-recovery" || request.PendingReasoning != "high" {
		t.Fatalf("launch request model = %q/%q, want selected openai/gpt-recovery/high", request.PendingModel, request.PendingReasoning)
	}
	if strings.Contains(request.Prompt, "for Chat to summarize") {
		t.Fatalf("recovery launch prompt retained obsolete Chat reporting copy:\n%s", request.Prompt)
	}
	if strings.Contains(request.Prompt, "Report contract:") {
		t.Fatalf("recovery launch prompt retained the generic report preamble:\n%s", request.Prompt)
	}
	for _, want := range []string{
		"Resolve the submodule publication blocker",
		"do not merge into it",
		childPath,
		rootPath,
		"assets_src",
		"permission denied",
	} {
		if !strings.Contains(request.Prompt, want) {
			t.Fatalf("recovery launch prompt missing %q:\n%s", want, request.Prompt)
		}
	}
	if got.codexVisibleProject != created.Task.WorkspacePath {
		t.Fatalf("visible engineer path = %q, want recovery task workspace", got.codexVisibleProject)
	}
	hidden, _ := got.hideCodexSession()
	got = hidden.(Model)
	if got.todoEditor != originalEditor || got.todoEditor.Input.Value() != "unsaved TODO during merge recovery" || got.todoDialog == nil {
		t.Fatal("Ask Engineer handoff lost the unsaved TODO dialog")
	}
	got.closeTodoEditor("")
	got.closeTodoDialog("")
	if selected, ok := got.selectedProject(); !ok || selected.Path != created.Task.WorkspacePath {
		t.Fatalf("selected project after hiding engineer = %#v, want recovery task row", selected)
	}
	reopened, _ := got.updateNormalMode(tea.KeyMsg{Type: tea.KeyEnter})
	got = reopened.(Model)
	if got.codexVisibleProject != created.Task.WorkspacePath {
		t.Fatalf("reopened engineer path = %q, want recovery task workspace", got.codexVisibleProject)
	}
}

func TestWorktreeMergeRecoveryCanReopenFromLinkedProjectWhenTaskRowIsHidden(t *testing.T) {
	now := time.Date(2026, 8, 2, 12, 0, 0, 0, time.UTC)
	rootPath := "/tmp/repo"
	worktreePath := "/tmp/repo--feat-submodule"
	task := model.AgentTask{
		ID:            "agt_merge_recovery",
		Title:         "Recover submodule merge for repo--feat-submodule",
		Status:        model.AgentTaskStatusWaiting,
		Provider:      model.SessionSourceCodex,
		SessionID:     "thread-merge-recovery",
		WorkspacePath: "/tmp/lcroom-agent-task-merge-recovery",
		LastTouchedAt: now,
		Capabilities:  []string{"worktree.merge.recover", "git.submodule.publish"},
		Resources: []model.AgentTaskResource{
			{Kind: model.AgentTaskResourceProject, ProjectPath: worktreePath},
			{Kind: model.AgentTaskResourceProject, ProjectPath: rootPath},
			{Kind: model.AgentTaskResourceEngineerSession, Provider: model.SessionSourceCodex, SessionID: "thread-merge-recovery"},
		},
	}
	project := model.ProjectSummary{
		Name:                 "repo--feat-submodule",
		Path:                 worktreePath,
		PresentOnDisk:        true,
		WorktreeRootPath:     rootPath,
		WorktreeKind:         model.WorktreeKindLinked,
		WorktreeParentBranch: "master",
		RepoBranch:           "feat/submodule",
	}
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return &fakeCodexSession{
			projectPath: req.ProjectPath,
			snapshot: codexapp.Snapshot{
				Provider:    codexapp.ProviderCodex,
				ProjectPath: req.ProjectPath,
				ThreadID:    "thread-merge-recovery",
				Started:     true,
				Status:      "Recovery ready for review",
			},
		}, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{
		ProjectPath: task.WorkspacePath,
		Provider:    codexapp.ProviderCodex,
		ResumeID:    task.SessionID,
	}); err != nil {
		t.Fatalf("seed recovery engineer session: %v", err)
	}
	m := Model{
		nowFn:          func() time.Time { return now },
		projects:       []model.ProjectSummary{project},
		projectRows:    []projectListRow{{Kind: projectListRowWorktree, ProjectPath: worktreePath, RootPath: rootPath}},
		allProjects:    []model.ProjectSummary{project},
		openAgentTasks: []model.AgentTask{task},
		selected:       0,
		focusedPane:    focusProjects,
		codexManager:   manager,
		width:          160,
		height:         30,
	}

	if m.indexByPath(task.WorkspacePath) >= 0 {
		t.Fatal("test setup should keep the generated task row out of the current project list")
	}
	detail := strings.Join(strings.Fields(ansi.Strip(m.renderDetailContent(110))), " ")
	for _, want := range []string{"Merge recovery", task.Title, "engineer returned", "press e to inspect the result", "press M to retry merge-back"} {
		if !strings.Contains(detail, want) {
			t.Fatalf("worktree detail missing %q in %q", want, detail)
		}
	}
	footer := ansi.Strip(m.renderFooter(160))
	for _, want := range []string{"e recovery", "M retry merge"} {
		if !strings.Contains(footer, want) {
			t.Fatalf("worktree footer missing %q: %q", want, footer)
		}
	}
	taskDetail := strings.Join(strings.Fields(ansi.Strip(m.renderAgentTaskDetailContent(task, 110))), " ")
	for _, want := range []string{"Engineer returned", "Press Enter to inspect", "press M to retry merge-back"} {
		if !strings.Contains(taskDetail, want) {
			t.Fatalf("recovery task detail missing %q in %q", want, taskDetail)
		}
	}

	updated, _ := m.updateNormalMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	got := updated.(Model)
	if got.codexVisibleProject != task.WorkspacePath {
		t.Fatalf("reopened engineer path = %q, want %q", got.codexVisibleProject, task.WorkspacePath)
	}
}

func TestWorktreePostMergeEnterRemoveQueuesRemoval(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"

	m := Model{
		worktreePostMerge: &worktreePostMergeState{
			ProjectPath:  childPath,
			RootPath:     rootPath,
			BranchName:   "feat/parallel-lane",
			TargetBranch: "master",
			Status:       "Merged feat/parallel-lane into master",
			RemoveNow:    true,
			Selected:     worktreePostMergeFocusRemove,
		},
	}

	updated, cmd := m.updateWorktreePostMergeMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("removing the merged worktree should queue a removal command")
	}
	if got.worktreePostMerge != nil {
		t.Fatalf("post-merge remove should dismiss the prompt immediately")
	}
	if got.pendingGitSummary(childPath) != worktreePostMergeRemoveSummary {
		t.Fatalf("pending git summary = %q, want merged-worktree remove summary", got.pendingGitSummary(childPath))
	}
	if got.status != worktreePostMergeRemoveSummary {
		t.Fatalf("status = %q, want removal progress", got.status)
	}
}

func TestWorktreePostMergeEnterRemoveDismissesDialogWhileRunning(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"

	m := Model{
		worktreePostMerge: &worktreePostMergeState{
			ProjectPath:  childPath,
			RootPath:     rootPath,
			BranchName:   "feat/parallel-lane",
			TargetBranch: "master",
			Status:       "Merged feat/parallel-lane into master",
			RemoveNow:    true,
			Selected:     worktreePostMergeFocusRemove,
		},
		spinnerFrame: 2,
	}

	updated, cmd := m.updateWorktreePostMergeMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("post-merge remove should queue a removal command")
	}
	if got.worktreePostMerge != nil {
		t.Fatalf("post-merge dialog should close while removal runs")
	}
	if got.pendingGitSummary(childPath) != worktreePostMergeRemoveSummary {
		t.Fatalf("pending git summary = %q, want merged-worktree remove summary", got.pendingGitSummary(childPath))
	}
}

func TestWorktreePostMergeEnterDoneKeepsWorktreeQueuesTodoUpdate(t *testing.T) {
	rootPath := "/tmp/repo"
	childPath := "/tmp/repo--feat-parallel-lane"

	m := Model{
		worktreePostMerge: &worktreePostMergeState{
			ProjectPath:  childPath,
			RootPath:     rootPath,
			BranchName:   "feat/parallel-lane",
			TargetBranch: "master",
			TodoID:       7,
			TodoText:     "Finish the parallel lane work",
			TodoPath:     rootPath,
			MarkTodoDone: true,
			Status:       "Merged feat/parallel-lane into master",
			Selected:     worktreePostMergeFocusTodo,
		},
	}

	updated, cmd := m.updateWorktreePostMergeMode(tea.KeyMsg{Type: tea.KeyEnter})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("marking the linked todo done should queue an update command")
	}
	if got.status != "Marking linked TODO done..." {
		t.Fatalf("status = %q, want todo progress", got.status)
	}
	if got.worktreePostMerge != nil {
		t.Fatalf("post-merge dialog should dismiss while updating the todo")
	}
}

func TestWorktreePostMergeSpaceTogglesSelectedOption(t *testing.T) {
	m := Model{
		worktreePostMerge: &worktreePostMergeState{
			ProjectPath:  "/tmp/repo--feat-parallel-lane",
			RootPath:     "/tmp/repo",
			BranchName:   "feat/parallel-lane",
			TargetBranch: "master",
			TodoID:       7,
			TodoText:     "Finish the parallel lane work",
			TodoPath:     "/tmp/repo",
			Status:       "Merged feat/parallel-lane into master",
			Selected:     worktreePostMergeFocusTodo,
		},
	}

	updated, cmd := m.updateWorktreePostMergeMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("toggling a post-merge option should not queue background work")
	}
	if got.worktreePostMerge == nil || !got.worktreePostMerge.MarkTodoDone {
		t.Fatalf("space should toggle the selected linked todo checkbox")
	}

	got.worktreePostMerge.Selected = worktreePostMergeFocusRemove
	updated, cmd = got.updateWorktreePostMergeMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{' '}})
	got = updated.(Model)
	if cmd != nil {
		t.Fatalf("toggling the remove option should not queue background work")
	}
	if got.worktreePostMerge == nil || !got.worktreePostMerge.RemoveNow {
		t.Fatalf("space should toggle the remove-worktree checkbox")
	}
}

func TestRenderWorktreePostMergeOverlayShowsSeparateCleanupChoices(t *testing.T) {
	rendered := ansi.Strip(Model{
		worktreePostMerge: &worktreePostMergeState{
			ProjectPath:  "/tmp/repo--feat-parallel-lane",
			RootPath:     "/tmp/repo",
			BranchName:   "feat/parallel-lane",
			TargetBranch: "master",
			TodoID:       7,
			TodoText:     "Finish the parallel lane work",
			TodoPath:     "/tmp/repo",
			Status:       "Merged feat/parallel-lane into master",
			Selected:     worktreePostMergeFocusTodo,
		},
	}.renderWorktreePostMergeOverlay("", 72, 24))

	for _, want := range []string{
		"Choose what to clean up now.",
		"The linked TODO and",
		"merged worktree are separate actions.",
		"Linked TODO",
		"Mark the originating TODO complete",
		"[ ] Finish the parallel lane work",
		"Worktree cleanup",
		"Remove this merged checkout now or keep it around",
		"for later. Removing it only deletes the checkout.",
		"[ ] Remove merged worktree now",
		"Enter  apply",
		"Esc",
		"later",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("post-merge overlay should render the full wrapped prompt copy, missing %q in %q", want, rendered)
		}
	}
}

func TestRenderWorktreePostMergeOverlayWithoutTodoShowsCleanupSection(t *testing.T) {
	rendered := ansi.Strip(Model{
		worktreePostMerge: &worktreePostMergeState{
			ProjectPath:  "/tmp/repo--feat-parallel-lane",
			RootPath:     "/tmp/repo",
			BranchName:   "feat/parallel-lane",
			TargetBranch: "master",
			Status:       "Merged feat/parallel-lane into master",
			Selected:     worktreePostMergeFocusRemove,
		},
	}.renderWorktreePostMergeOverlay("", 72, 24))

	for _, want := range []string{
		"Choose whether to remove this merged worktree now or",
		"keep it for later.",
		"Worktree cleanup",
		"Removing it only deletes the checkout.",
		"[ ] Remove merged worktree now",
		"Enter  apply",
		"Esc",
		"later",
	} {
		if !strings.Contains(rendered, want) {
			t.Fatalf("post-merge overlay without todo should show the cleanup section, missing %q in %q", want, rendered)
		}
	}
}

func TestWorktreeActionMsgErrorLogsAsyncPostMergeFailure(t *testing.T) {
	childPath := "/tmp/repo--feat-parallel-lane"
	errText := "linked TODO was marked done, but removing the worktree failed: remove git worktree"

	m := Model{
		pendingGitSummaries: map[string]string{
			childPath: worktreePostMergeRemoveSummary,
		},
	}

	updated, cmd := m.Update(worktreeActionMsg{
		projectPath:            childPath,
		clearPendingGitSummary: true,
		err:                    errors.New(errText),
	})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("post-merge error should not queue follow-up work")
	}
	if got.worktreePostMerge != nil {
		t.Fatalf("post-merge error should not reopen the prompt")
	}
	if got.pendingGitSummary(childPath) != "" {
		t.Fatalf("pending git summary = %q, want cleared", got.pendingGitSummary(childPath))
	}
	if got.status != "Worktree action failed (use /errors)" {
		t.Fatalf("status = %q, want error hint", got.status)
	}
	if len(got.errorLogEntries) != 1 {
		t.Fatalf("error log count = %d, want 1", len(got.errorLogEntries))
	}
	if got.errorLogEntries[0].Message != errText {
		t.Fatalf("error log message = %q, want %q", got.errorLogEntries[0].Message, errText)
	}
}

func TestWorktreeActionMsgMergeSucceededCleanupFailed(t *testing.T) {
	child := "/tmp/repo--merged"
	m := Model{
		worktreeMergeConfirm: &worktreeMergeConfirmState{ProjectPath: child, Busy: true},
		pendingGitSummaries:  map[string]string{child: worktreeMergePendingSummary},
	}
	updated, _ := m.Update(worktreeActionMsg{
		projectPath:            child,
		selectPath:             "/tmp/repo",
		mergeSucceeded:         true,
		status:                 "Merged feature into master. Linked TODO marked done.",
		clearPendingGitSummary: true,
		err:                    errors.New("cleanup blocked by local changes"),
	})
	got := updated.(Model)
	if got.worktreeMergeConfirm != nil {
		t.Fatal("offered to repeat a completed merge")
	}
	if got.err != nil {
		t.Fatalf("merge reported as failed: %v", got.err)
	}
	if got.status != "Merged feature into master. Linked TODO marked done. Cleanup incomplete (use /errors)." {
		t.Fatalf("status = %q", got.status)
	}
	if got.pendingGitSummary(child) != "" {
		t.Fatal("merge still shown as running")
	}
	if len(got.errorLogEntries) != 1 || got.errorLogEntries[0].Status != "Merge succeeded; cleanup incomplete" {
		t.Fatalf("error log = %#v", got.errorLogEntries)
	}
}

func TestWorktreeActivityCountsRequireEngineerActivity(t *testing.T) {
	now := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name             string
		status           model.ProjectStatus
		known, completed bool
		eventAt          time.Time
		snapshot         *codexapp.Snapshot
		want             int
	}{
		{name: "stuck", status: model.StatusPossiblyStuck},
		{name: "recent completed turn", status: model.StatusActive, known: true, completed: true, eventAt: now},
		{name: "stale unfinished turn", status: model.StatusActive, known: true, eventAt: now.Add(-24 * time.Hour)},
		{name: "recent unfinished turn", status: model.StatusActive, known: true, eventAt: now, want: 1},
		{name: "idle viewer overrides recency", status: model.StatusActive, snapshot: &codexapp.Snapshot{Started: true}},
		{name: "completed read-only viewer", status: model.StatusActive, snapshot: &codexapp.Snapshot{Started: true, BusyExternal: true, LatestTurnStateKnown: true, LatestTurnCompleted: true}},
		{name: "stalled read-only viewer", status: model.StatusActive, snapshot: &codexapp.Snapshot{Started: true, BusyExternal: true, Phase: codexapp.SessionPhaseStalled}},
		{name: "busy engineer overrides idle assessment", status: model.StatusIdle, snapshot: &codexapp.Snapshot{Started: true, Busy: true}, want: 1},
		{name: "runtime alone", status: model.StatusIdle},
	} {
		t.Run(tc.name, func(t *testing.T) {
			project := model.ProjectSummary{Path: "/tmp/child", Status: tc.status, RepoDirty: true, LatestTurnStateKnown: tc.known, LatestTurnCompleted: tc.completed, LatestSessionLastEventAt: tc.eventAt}
			m := Model{
				nowFn:                        func() time.Time { return now },
				renderCachedSessionStateOnly: true,
				codexSnapshots:               map[string]codexapp.Snapshot{},
				runtimeSnapshots:             map[string]projectrun.Snapshot{project.Path: {Running: true}},
			}
			if tc.snapshot != nil {
				m.codexSnapshots[project.Path] = *tc.snapshot
			}
			active, dirty := m.worktreeActivityCounts([]model.ProjectSummary{project})
			if active != tc.want || dirty != 1 {
				t.Fatalf("counts = (%d, %d), want (%d, 1)", active, dirty, tc.want)
			}
		})
	}
}

func TestStaleClaudeSubagentRowDoesNotShowWorkingTimer(t *testing.T) {
	now := time.Date(2026, 9, 30, 0, 0, 0, 0, time.UTC)
	root := model.ProjectSummary{Name: "repo", Path: "/tmp/repo", PresentOnDisk: true, Status: model.StatusIdle, WorktreeKind: model.WorktreeKindMain, WorktreeRootPath: "/tmp/repo"}
	child := model.ProjectSummary{
		Name: "child", Path: "/tmp/child", PresentOnDisk: true, Status: model.StatusPossiblyStuck,
		WorktreeKind: model.WorktreeKindLinked, WorktreeRootPath: root.Path,
		LatestSessionFormat: "claude_code", LatestTurnStateKnown: true,
		LatestSessionClassification:     model.ClassificationCompleted,
		LatestSessionClassificationType: model.SessionCategoryInProgress,
		LatestSessionLastEventAt:        now.Add(-12 * time.Hour), LatestTurnStartedAt: now.Add(-13 * time.Hour),
	}
	m := Model{
		nowFn: func() time.Time { return now }, allProjects: []model.ProjectSummary{root, child},
		visibility: visibilityAllFolders, renderCachedSessionStateOnly: true,
		codexSnapshots: map[string]codexapp.Snapshot{child.Path: {
			Provider: codexapp.ProviderClaudeCode, ThreadID: "parent/agent-child", Started: true,
			BusyExternal: true, Phase: codexapp.SessionPhaseStalled, LatestTurnStateKnown: true,
			LatestTurnStartedAt: child.LatestTurnStartedAt,
			ActivityPreview:     []codexapp.TranscriptEntry{{Kind: codexapp.TranscriptAgent, Text: "Old progress message"}},
		}},
		runtimeSnapshots: map[string]projectrun.Snapshot{child.Path: {Running: true, Command: "vite"}},
	}
	m.rebuildProjectList(root.Path)
	rendered := ansi.Strip(m.renderProjectList(180, 8))
	for _, unwanted := range []string{"working", "1 active", "Old progress message", "13:00:00"} {
		if strings.Contains(rendered, unwanted) {
			t.Fatalf("stale child displays %q: %s", unwanted, rendered)
		}
	}
	if !strings.Contains(rendered, "stalled") || !strings.Contains(rendered, "blocked") || !strings.Contains(rendered, "vite") {
		t.Fatalf("missing stale state or independent runtime: %s", rendered)
	}
}

func TestPrivateWorktreeOwnerDisplay(t *testing.T) {
	p := model.ProjectSummary{
		Path: "/repo--spike", Name: "repo--spike", RepoBranch: "spike", PresentOnDisk: true,
		WorktreeKind: model.WorktreeKindLinked, WorktreeParentBranch: "master", WorktreeRootPath: "/repo",
		WorktreeMergeStatus: model.WorktreeMergeStatusNotMerged, WorktreePrivate: true,
		WorktreeOwner: model.WorktreeOwner{Provider: model.SessionSourceClaudeCode, SessionID: "external", ProjectPath: "/other/director"},
	}
	m := Model{allProjects: []model.ProjectSummary{{Path: "/repo", Name: "repo", RepoBranch: "master", PresentOnDisk: true, WorktreeRootPath: "/repo", WorktreeKind: model.WorktreeKindMain}, p}, visibility: visibilityAllFolders}
	m.rebuildProjectList(p.Path)
	list := ansi.Strip(m.renderProjectList(200, 8))
	detail := ansi.Strip(m.renderDetailContent(120))
	if !strings.Contains(list, "CC owner") || !strings.Contains(list, "private · owner CC director · do not merge or push") || !strings.Contains(detail, "/other/director") || !strings.Contains(detail, "do not merge") || strings.Contains(detail, "/wt merge") {
		t.Fatalf("%s\n%s", list, detail)
	}
	if m.canMergeWorktreeBack(p) || worktreeHasPendingIntegration(p) || m.openWorktreeMergeConfirmForSelection() != nil || m.worktreeMergeConfirm != nil {
		t.Fatal("private merge offered")
	}
	p.LatestSessionFormat = "modern"
	if label, _, live := m.projectAgentDisplay(p, time.Now()); label != "CX" || live {
		t.Fatalf("local label %s live %v", label, live)
	}
	p.WorktreeOwner.CategoryPrivate = true
	m.privacyMode = true
	if _, ok := m.visibleWorktreeOwner(p); ok {
		t.Fatal("leaked private owner")
	}
}
