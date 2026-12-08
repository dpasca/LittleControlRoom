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
	retainedUncertain       = "Unverified session tree or ownership"
	retainedFolderChanged   = "Folder changed or could not be verified"
	retainedUnattributed    = "No unique Codex index entry"
	retainedOther           = "Files outside LCR session cleanup"

	inStaleCategory    = "existing"
	inOrphanedCategory = "recorded"
	inMissingCategory  = "missing"
)

type CodexCleanupOverview struct {
	Audits   map[CodexCleanupCategory]CodexCleanupAudit
	Retained []CodexCleanupRetainedGroup
}

type codexCleanupInventory struct {
	home         string
	storage      CodexCleanupStorage
	threads      []codexstate.Thread
	spawnParents map[string]string
	records      map[string]store.DeletedWorktreeRecord
	protected    map[string]bool
	inspected    map[string]codexCleanupInspection
}

type codexCleanupInspection struct {
	file       CodexCleanupRolloutFile
	fileErr    error
	lineage    codexstate.ThreadLineage
	lineageErr error
}

func (input codexCleanupInventory) inspectThread(thread codexstate.Thread) codexCleanupInspection {
	if inspection, exists := input.inspected[thread.ID]; exists {
		return inspection
	}
	file, err := inspectCleanupRolloutFile(input.home, thread.ID, thread.RolloutPath)
	inspection := codexCleanupInspection{file: file, fileErr: err}
	if err == nil {
		inspection.lineage, inspection.lineageErr = codexstate.ReadThreadLineage(file.Path, thread.ID)
	}
	if input.inspected != nil {
		input.inspected[thread.ID] = inspection
	}
	return inspection
}

func (s *Service) readCodexCleanupInventory(ctx context.Context, includeMissing, measureStorage bool) (codexCleanupInventory, error) {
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
	if includeMissing {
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
	for _, category := range []CodexCleanupCategory{CodexCleanupOrphaned, CodexCleanupStale, CodexCleanupMissing} {
		settings := options
		settings.Category = category
		if category != CodexCleanupStale {
			settings.InactiveDays = 0
		}
		audit, err := auditCodexCleanupInventory(ctx, settings, input, true)
		if err != nil {
			return CodexCleanupOverview{}, err
		}
		combined.Groups = append(combined.Groups, audit.Groups...)
		for id, reason := range audit.retainedReasons {
			combined.retainedReasons[id] = reason
		}
		audit.retainedReasons = nil
		audit.Storage.files = nil
		result.Audits[category] = audit
	}
	result.Retained = buildCodexCleanupRetained(combined, input.threads, input.records, input.home)
	return result, ctx.Err()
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
		return retainedFolderChanged
	}
	if _, known := cleanupPathDevice(home); !known {
		return retainedFolderChanged
	}
	return ""
}
