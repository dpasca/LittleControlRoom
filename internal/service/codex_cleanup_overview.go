package service

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"lcroom/internal/codexstate"
	"lcroom/internal/store"
)

const CodexCleanupMissingDays = 30

const (
	retainedNewest          = "Newest session in an existing folder"
	retainedPinned          = "Pinned sessions or projects"
	retainedLoaded          = "Loaded sessions"
	retainedRecent          = "Within the inactivity window"
	retainedGrace           = "Worktree deletion is less than 7 days old"
	retainedProject         = "Archived project or project with open work"
	retainedExternal        = "External volume"
	retainedUnresolvedIndex = "Unresolved parent links in the Codex index"
	retainedDetached        = "Spawned session has no saved parent"
	retainedUncertain       = "Unverified session tree or ownership"
	retainedFolderChanged   = "Folder changed or could not be verified"
	retainedMissingParent   = "Missing folder has no verified parent"
	retainedRepository      = "Recorded repository root is unavailable"
	retainedUnattributed    = "No unique Codex index entry"
	retainedDatabases       = "Codex state and history databases"
	retainedImages          = "Codex generated images"
	retainedOther           = "Files outside LCR session cleanup"

	inStaleCategory    = "existing"
	inOrphanedCategory = "recorded"
	inMissingCategory  = "missing"
)

type CodexCleanupOverview struct {
	Audits                      map[CodexCleanupCategory]CodexCleanupAudit
	Retained                    []CodexCleanupRetainedGroup
	InactiveSessionBytes7Days   int64
	InactiveSessionBytes30Days  int64
	UnknownSessionActivityBytes int64
}

type codexCleanupInventory struct {
	home         string
	rolloutScope codexCleanupRolloutScope
	storage      CodexCleanupStorage
	threads      []codexstate.Thread
	spawnParents map[string]string
	records      map[string]store.DeletedWorktreeRecord
	protected    map[string]bool
	inspected    map[string]codexCleanupInspection
	lineageCache codexCleanupLineageCache
}

type codexCleanupInspection struct {
	file       CodexCleanupRolloutFile
	fileErr    error
	lineage    codexstate.ThreadLineage
	lineageErr error
}

type codexCleanupCachedLineage struct {
	path    string
	version codexCleanupRolloutVersion
	lineage codexstate.ThreadLineage
}

// Scoped to one confirmed batch. Every audit still obtains the current index
// and checks the live file and its path before reusing parsed session metadata.
type codexCleanupLineageCache map[string]codexCleanupCachedLineage

func (input codexCleanupInventory) inspectThread(thread codexstate.Thread) codexCleanupInspection {
	if inspection, exists := input.inspected[thread.ID]; exists {
		return inspection
	}
	file, err := input.rolloutScope.inspect(thread.ID, thread.RolloutPath)
	inspection := codexCleanupInspection{file: file, fileErr: err}
	if err == nil {
		cached, exists := input.lineageCache[thread.ID]
		if exists && cached.path == file.Path && cached.version == file.version {
			inspection.lineage = cached.lineage
		} else {
			inspection.lineage, inspection.lineageErr = codexstate.ReadThreadLineage(file.Path, thread.ID)
			if input.lineageCache != nil && inspection.lineageErr == nil && inspection.lineage.Known {
				if after, err := readCodexCleanupRolloutVersion(file.Path); err == nil && after == file.version {
					input.lineageCache[thread.ID] = codexCleanupCachedLineage{file.Path, file.version, inspection.lineage}
				}
			}
		}
	}
	if input.inspected != nil {
		input.inspected[thread.ID] = inspection
	}
	return inspection
}

func (s *Service) readCodexCleanupInventory(ctx context.Context, includeProtectedPaths, measureStorage bool) (codexCleanupInventory, error) {
	input := codexCleanupInventory{}
	if s == nil || s.store == nil {
		return input, fmt.Errorf("service unavailable")
	}
	records, err := s.store.ListDeletedWorktreeRecords(ctx)
	if err != nil {
		return input, fmt.Errorf("load LCR deleted-worktree records: %w", err)
	}
	input.records = make(map[string]store.DeletedWorktreeRecord, len(records))
	for _, record := range records {
		if path := normalizeCleanupPath(record.Path); path != "" {
			input.records[path] = record
		}
	}
	if includeProtectedPaths {
		protected, err := s.store.ListSessionCleanupProtectedPaths(ctx)
		if err != nil {
			return input, fmt.Errorf("load protected LCR projects: %w", err)
		}
		input.protected = make(map[string]bool, len(protected))
		for _, path := range protected {
			input.protected[normalizeCleanupPath(path)] = true
		}
	}
	input.home = codexstate.ResolveHomeRoot(s.Config().CodexHome)
	input.rolloutScope = newCodexCleanupRolloutScope(input.home, true)
	if measureStorage {
		input.storage = inspectCodexCleanupStorage(ctx, input.home)
	}
	if err := ctx.Err(); err != nil {
		return input, err
	}
	input.threads, err = codexstate.ListThreadsIncludingUnknownCWD(ctx, input.home)
	if err != nil {
		return input, fmt.Errorf("load Codex thread index: %w", err)
	}
	input.spawnParents, err = codexstate.ThreadSpawnParents(ctx, input.home)
	if err != nil {
		return input, fmt.Errorf("load Codex thread spawn edges: %w", err)
	}
	return input, nil
}

func (s *Service) AuditCodexCleanupOverview(ctx context.Context, options CodexCleanupAuditOptions) (CodexCleanupOverview, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	input, err := s.readCodexCleanupInventory(ctx, true, true)
	if err != nil {
		return CodexCleanupOverview{}, err
	}
	input.inspected = make(map[string]codexCleanupInspection)
	if options.Now.IsZero() {
		options.Now = time.Now()
	}
	result := CodexCleanupOverview{Audits: make(map[CodexCleanupCategory]CodexCleanupAudit)}
	combined := CodexCleanupAudit{Storage: input.storage, retainedReasons: make(map[string]string)}
	categories := [...]CodexCleanupCategory{CodexCleanupOrphaned, CodexCleanupStale, CodexCleanupMissing}
	countsByPath := make(map[string]int)
	for _, category := range categories {
		settings := options
		settings.Category = category
		if category != CodexCleanupStale {
			settings.InactiveDays = 0
			settings.IncludeNewest = false
		}
		audit, err := auditCodexCleanupInventory(ctx, settings, input, true)
		if err != nil {
			return CodexCleanupOverview{}, err
		}
		for _, group := range audit.Groups {
			countsByPath[group.WorktreePath]++
		}
		for id, reason := range audit.retainedReasons {
			combined.retainedReasons[id] = reason
		}
		audit.retainedReasons = nil
		audit.Storage.files = nil
		audit.Storage.sessionModifiedAt = nil
		result.Audits[category] = audit
	}
	for _, category := range categories {
		audit := result.Audits[category]
		kept := audit.Groups[:0]
		for _, group := range audit.Groups {
			if countsByPath[group.WorktreePath] == 1 {
				kept = append(kept, group)
				continue
			}
			// The worktree changed state between mode audits. Hold its
			// sessions and count the files once in the retained breakdown.
			audit.EligibleRootThreads -= group.RootThreadCount
			audit.EligibleDescendants -= group.DescendantCount
			audit.RecoverableBytes -= group.RecoverableBytes
			audit.Excluded.Uncertain += group.RootThreadCount
			for _, thread := range group.Threads {
				for _, file := range thread.RolloutFiles {
					combined.retainedReasons[file.ThreadID] = retainedFolderChanged
				}
			}
		}
		clear(audit.Groups[len(kept):])
		audit.Groups = kept
		result.Audits[category] = audit
		combined.Groups = append(combined.Groups, kept...)
	}
	result.Retained = buildCodexCleanupRetained(combined, input.threads, input.records, input.home)
	result.measureSessionActivity(input, options.Now)
	return result, ctx.Err()
}

// Activity totals describe the time evidence for inventoried session bytes.
// Eligibility is decided separately for the complete session tree.
func (result *CodexCleanupOverview) measureSessionActivity(input codexCleanupInventory, now time.Time) {
	activityByRollout := make(map[string]time.Time, len(input.threads))
	for _, thread := range input.threads {
		path := filepath.Clean(thread.RolloutPath)
		activity := thread.CleanupActivityAt()
		if _, duplicate := activityByRollout[path]; duplicate {
			activity = time.Time{}
		}
		activityByRollout[path] = activity
	}
	weekCutoff := now.Add(-7 * 24 * time.Hour)
	monthCutoff := now.Add(-30 * 24 * time.Hour)
	for path, modifiedAt := range input.storage.sessionModifiedAt {
		bytes := input.storage.files[path]
		indexedAt := activityByRollout[path]
		if modifiedAt.IsZero() || indexedAt.IsZero() || modifiedAt.After(now) || indexedAt.After(now) {
			result.UnknownSessionActivityBytes += bytes
			continue
		}
		if !modifiedAt.After(weekCutoff) && !indexedAt.After(weekCutoff) {
			result.InactiveSessionBytes7Days += bytes
		}
		if !modifiedAt.After(monthCutoff) && !indexedAt.After(monthCutoff) {
			result.InactiveSessionBytes30Days += bytes
		}
	}
}

func isOtherCleanupCategory(reason string) bool {
	return reason == inStaleCategory || reason == inOrphanedCategory || reason == inMissingCategory
}

func cleanupFolderExclusion(category CodexCleanupCategory, cwd string, input codexCleanupInventory) string {
	_, recorded := input.records[cwd]
	if category == CodexCleanupOrphaned || category == codexCleanupConfirmedRemoval {
		if recorded {
			return ""
		}
		return inMissingCategory
	}
	if !filepath.IsAbs(cwd) {
		return retainedUnattributed
	}
	if info, err := os.Stat(cwd); err == nil && info.IsDir() {
		if category == CodexCleanupStale {
			return ""
		}
		return inStaleCategory
	}
	if category == CodexCleanupStale {
		return inMissingCategory
	}
	if recorded {
		return inOrphanedCategory
	}
	if input.protected[cwd] {
		return retainedProject
	}
	return missingCleanupFolderExclusion(cwd, input.home)
}

func missingCleanupFolderExclusion(cwd, home string) string {
	if missing, err := cleanupPathMissing(cwd); err != nil || !missing || !filepath.IsAbs(cwd) {
		return retainedFolderChanged
	}
	resolved := canonicalRepositoryPath(cwd)
	if pathOnExternalVolume(cwd, home) || pathOnExternalVolume(resolved, home) {
		return retainedExternal
	}
	// A present, local parent gives evidence that the path isn't simply on an
	// unavailable volume. Do not infer that an entire missing directory chain
	// is a deleted workspace.
	parent, err := os.Stat(filepath.Dir(cwd))
	if err != nil || !parent.IsDir() {
		return retainedMissingParent
	}
	if _, known := cleanupPathDevice(home); !known {
		return retainedFolderChanged
	}
	return ""
}
