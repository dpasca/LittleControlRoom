package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/codexstate"
)

const (
	CodexCleanupRecentWindow         = 7 * 24 * time.Hour
	CodexCleanupDeletedWorktreeGrace = 7 * 24 * time.Hour
	defaultCodexCleanupAuditInterval = 24 * time.Hour
	codexCleanupVerificationTimeout  = 20 * time.Second
)

const codexCleanupReason = "LCR removed this linked worktree and its saved working directory is still missing"

type CodexCleanupCategory string

const (
	CodexCleanupOrphaned         CodexCleanupCategory = ""
	CodexCleanupStale            CodexCleanupCategory = "stale"
	CodexCleanupMissing          CodexCleanupCategory = "missing"
	codexCleanupConfirmedRemoval CodexCleanupCategory = "confirmed_worktree_removal"
)

func (c CodexCleanupCategory) Label() string {
	switch c {
	case CodexCleanupStale:
		return "Stale sessions"
	case CodexCleanupMissing:
		return "Missing folders"
	default:
		return "Orphaned worktrees"
	}
}

type CodexCleanupAuditOptions struct {
	Category            CodexCleanupCategory
	InactiveDays        int  // Zero uses the safe seven-day default.
	IncludeNewest       bool // Include old newest sessions in an explicitly reviewed stale cleanup.
	Now                 time.Time
	LoadedThreadIDs     []string
	removedWorktreePath string
	worktreePath        string // Restrict rollout inspection during confirmed batch revalidation.
}

type CodexCleanupExclusions struct {
	Newest         int
	Pinned         int
	Loaded         int
	Recent         int
	ExternalVolume int
	NoLCRRecord    int
	Uncertain      int
}

func (e CodexCleanupExclusions) Total() int {
	return e.Newest + e.Pinned + e.Loaded + e.Recent + e.ExternalVolume + e.NoLCRRecord + e.Uncertain
}

type CodexCleanupAudit struct {
	Category            CodexCleanupCategory
	InactiveDays        int
	IncludeNewest       bool
	AuditedAt           time.Time
	RecentCutoff        time.Time
	WorktreeGraceCutoff time.Time
	ScannedThreads      int
	MissingCWDThreads   int
	EligibleRootThreads int
	EligibleDescendants int
	RecoverableBytes    int64
	Groups              []CodexCleanupWorktreeGroup
	Excluded            CodexCleanupExclusions
	Storage             CodexCleanupStorage
	Retained            []CodexCleanupRetainedGroup
	retainedReasons     map[string]string
}

type CodexCleanupRetainedGroup struct {
	Name        string
	Path        string
	ProjectPath string
	Reason      string
	Bytes       int64
	Files       int
}

// Logical file sizes, matching the recoverable rollout estimate. Symlinks are
// not followed; concurrent changes or unreadable entries make this a partial snapshot.
type CodexCleanupStorage struct {
	TotalBytes        int64
	SessionBytes      int64
	Partial           bool
	files             map[string]int64
	sessionModifiedAt map[string]time.Time
}

func inspectCodexCleanupStorage(ctx context.Context, home string) CodexCleanupStorage {
	storage := CodexCleanupStorage{
		files:             make(map[string]int64),
		sessionModifiedAt: make(map[string]time.Time),
	}
	err := filepath.WalkDir(home, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			storage.Partial = true
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			storage.Partial = true
			return nil
		}
		storage.TotalBytes += info.Size()
		storage.files[filepath.Clean(path)] = info.Size()
		rel, err := filepath.Rel(home, path)
		if err == nil {
			top := strings.SplitN(rel, string(filepath.Separator), 2)[0]
			if top == "sessions" || top == "archived_sessions" {
				storage.SessionBytes += info.Size()
				storage.sessionModifiedAt[filepath.Clean(path)] = info.ModTime()
			}
		}
		return nil
	})
	storage.Partial = storage.Partial || err != nil
	return storage
}

type CodexCleanupAuditSnapshot struct {
	Audit       CodexCleanupAudit
	CompletedAt time.Time
	Error       string
}

type CodexCleanupWorktreeGroup struct {
	StorageIdentity  string // Provider storage root identity, when deletion is file-based.
	Provider         codexapp.Provider
	Category         CodexCleanupCategory
	InactiveDays     int
	IncludeNewest    bool
	TotalThreadCount int
	WorktreePath     string
	WorktreeName     string
	RootProjectPath  string
	Branch           string
	ParentBranch     string
	MissingSince     time.Time
	LastActivity     time.Time
	Reason           string
	RootThreadCount  int
	DescendantCount  int
	RecoverableBytes int64
	Revision         string
	Threads          []CodexCleanupThread
}

type CodexCleanupThread struct {
	ID               string
	Title            string
	GitSHA           string
	GitBranch        string
	GitOriginURL     string
	StartedAt        time.Time
	LastActivity     time.Time
	Archived         bool
	DescendantCount  int
	RecoverableBytes int64
	MemberIDs        []string
	RolloutFiles     []CodexCleanupRolloutFile
}

type CodexCleanupRolloutFile struct {
	Identity string // Device/inode identity for file-based cleanup.
	Digest   string // Claude content fingerprint; empty for Codex app-server artifacts.
	ThreadID string
	Path     string
	Size     int64
	ModTime  time.Time
	version  codexCleanupRolloutVersion
}

type DeleteCodexCleanupWorktreeRequest struct {
	Category        CodexCleanupCategory
	InactiveDays    int
	IncludeNewest   bool
	WorktreePath    string
	RootProjectPath string
	RootThreadIDs   []string
	Revision        string
	LoadedThreadIDs []string
	// Called off the UI path immediately before deletion, after the repeat audit.
	CurrentLoadedThreadIDs func() []string
	// Progress runs on the background caller; callbacks must return promptly.
	Progress func(CodexCleanupProgress)
	// Only the host's scheduled retention policy can supply a byte ceiling.
	automaticMaxBytes        int64
	confirmedWorktreeRemoval bool
}

type CodexCleanupProgress struct {
	Phase                  string
	HoldsRepositoryLock    bool
	CompletedRoots         int
	TotalRoots             int
	ActiveRoots            int
	VerifiedReclaimedBytes int64
}

type DeleteCodexCleanupWorktreeResult struct {
	WorktreePath           string
	RequestedRootThreads   int
	DeletedRootThreads     int
	DeletedDescendants     int
	SafetySkippedRoots     int
	ExpectedBytes          int64
	VerifiedReclaimedBytes int64
	Verified               bool
	DeletedThreadIDs       []string
}

type codexCleanupThreadNode struct {
	thread     codexstate.Thread
	lineage    codexstate.ThreadLineage
	rootID     string
	file       CodexCleanupRolloutFile
	lineageErr error
	safetyErr  error
	detached   bool
}

func (s *Service) AuditCodexSessionStorage(ctx context.Context, options CodexCleanupAuditOptions) (CodexCleanupAudit, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	input, err := s.readCodexCleanupInventory(ctx, options.Category == CodexCleanupMissing || options.IncludeNewest, options.Category != codexCleanupConfirmedRemoval)
	if err != nil {
		return CodexCleanupAudit{}, err
	}
	audit, err := auditCodexCleanupInventory(ctx, options, input, false)
	if err == nil && options.Category != codexCleanupConfirmedRemoval {
		audit.Retained = buildCodexCleanupRetained(audit, input.threads, input.records, input.home)
	}
	audit.Storage.files = nil
	audit.Storage.sessionModifiedAt = nil
	return audit, err
}

func auditCodexCleanupInventory(ctx context.Context, options CodexCleanupAuditOptions, input codexCleanupInventory, explain bool) (CodexCleanupAudit, error) {
	if options.IncludeNewest && options.Category != CodexCleanupStale {
		return CodexCleanupAudit{}, fmt.Errorf("including the newest session requires a stale session review")
	}
	days := options.InactiveDays
	switch options.Category {
	case CodexCleanupOrphaned:
		if days != 0 && days != 7 {
			return CodexCleanupAudit{}, fmt.Errorf("orphaned cleanup requires 7 days")
		}
		days = 7
	case CodexCleanupStale:
		if days == 0 {
			days = 7
		}
		if days != 7 && days != 14 && days != 30 && days != 90 {
			return CodexCleanupAudit{}, fmt.Errorf("invalid inactivity threshold: choose 7, 14, 30 or 90 days")
		}
	case codexCleanupConfirmedRemoval:
		if days != 0 || !filepath.IsAbs(options.removedWorktreePath) {
			return CodexCleanupAudit{}, fmt.Errorf("confirmed worktree cleanup requires an exact worktree path")
		}
	case CodexCleanupMissing:
		if days != 0 && days != CodexCleanupMissingDays {
			return CodexCleanupAudit{}, fmt.Errorf("missing-folder cleanup requires %d days", CodexCleanupMissingDays)
		}
		days = CodexCleanupMissingDays
	default:
		return CodexCleanupAudit{}, fmt.Errorf("unknown Codex cleanup category")
	}
	recentWindow := time.Duration(days) * 24 * time.Hour
	now := options.Now
	if now.IsZero() {
		now = time.Now()
	}
	audit := CodexCleanupAudit{
		Category: options.Category, InactiveDays: days, IncludeNewest: options.IncludeNewest, AuditedAt: now,
		RecentCutoff:        now.Add(-recentWindow),
		WorktreeGraceCutoff: now.Add(-CodexCleanupDeletedWorktreeGrace),
		Storage:             input.storage, ScannedThreads: len(input.threads),
	}
	if explain {
		audit.retainedReasons = make(map[string]string)
	}
	threads, recordsByPath, codexHome := input.threads, input.records, input.home
	loaded := stringSet(options.LoadedThreadIDs)
	spawnChildren := make(map[string][]string)
	for child, parent := range input.spawnParents {
		spawnChildren[parent] = append(spawnChildren[parent], child)
	}
	stale := options.Category == CodexCleanupStale
	unrecorded := options.Category == CodexCleanupMissing
	confirmedRemoval := options.Category == codexCleanupConfirmedRemoval
	orphaned := options.Category == CodexCleanupOrphaned || confirmedRemoval
	threadCounts := make(map[string]int)
	rolloutCounts := make(map[string]int, len(threads))

	candidateThreads := make([]codexstate.Thread, 0)
	candidateIDs := make(map[string]bool)
	threadsByID := make(map[string]codexstate.Thread, len(threads))
	relevantIDs := make(map[string]bool)
	descendantEvidenceByID := make(map[string]bool)
	folderPolicy := make(map[string]string)
	folderReason := func(cwd string) string {
		if confirmedRemoval && cwd != options.removedWorktreePath {
			return inOrphanedCategory
		}
		if reason, checked := folderPolicy[cwd]; checked {
			return reason
		}
		reason := cleanupFolderExclusion(options.Category, cwd, input)
		folderPolicy[cwd] = reason
		return reason
	}
	lineagePath := func(cwd string) bool {
		_, recorded := recordsByPath[cwd]
		return (recorded && (!confirmedRemoval || cwd == options.removedWorktreePath)) || folderReason(cwd) == ""
	}
	for _, thread := range threads {
		if err := ctx.Err(); err != nil {
			return audit, err
		}
		threadID := strings.TrimSpace(thread.ID)
		threadsByID[threadID] = thread
		cwd := normalizeCleanupPath(thread.CWD)
		threadCounts[cwd]++
		rolloutCounts[thread.RolloutPath]++
		if options.worktreePath == "" || cwd == options.worktreePath {
			reason := folderReason(cwd)
			if reason == "" {
				candidateThreads = append(candidateThreads, thread)
				candidateIDs[threadID] = true
				relevantIDs[threadID] = true
			} else if explain && !isOtherCleanupCategory(reason) {
				audit.retainedReasons[thread.ID] = reason
			}
		}
		sourceParent := codexstate.ThreadSourceParentID(thread.Source)
		if sourceParent != "" && sourceParent != input.spawnParents[threadID] {
			spawnChildren[sourceParent] = append(spawnChildren[sourceParent], threadID)
		}
		if strings.TrimSpace(thread.AgentRole) != "" || sourceParent != "" || input.spawnParents[threadID] != "" {
			descendantEvidenceByID[threadID] = true
			relevantIDs[threadID] = true
		}
	}
	if len(candidateThreads) == 0 {
		return audit, nil
	}

	nodes := make(map[string]*codexCleanupThreadNode, len(relevantIDs))
	independentMissingRollouts := make(map[string]bool)
	unknownByCWD := make(map[string]bool)
	missingByID := make(map[string]bool, len(candidateThreads))
	type pathInspection struct {
		missing bool
		err     error
	}
	pathInspections := make(map[string]pathInspection)
	unresolvedDescendantLineage := false
	for _, thread := range threads {
		if err := ctx.Err(); err != nil {
			return audit, err
		}
		threadID := strings.TrimSpace(thread.ID)
		if !relevantIDs[threadID] {
			continue
		}
		cwd := normalizeCleanupPath(thread.CWD)
		inspection, inspected := pathInspections[cwd]
		if !inspected {
			inspection.missing, inspection.err = cleanupPathMissing(cwd)
			pathInspections[cwd] = inspection
		}
		missing, inspectErr := inspection.missing, inspection.err
		if inspectErr != nil {
			unknownByCWD[cwd] = true
		}
		if missing && candidateIDs[threadID] {
			missingByID[threadID] = true
			audit.MissingCWDThreads++
		}

		node := &codexCleanupThreadNode{thread: thread}
		if inspectErr != nil || threadID == "" || cwd == "" || !filepath.IsAbs(cwd) {
			node.safetyErr = firstNonNil(inspectErr, fmt.Errorf("saved working directory is not an absolute local path"))
			unknownByCWD[cwd] = true
		}
		if !thread.PinnedKnown {
			node.safetyErr = firstNonNil(node.safetyErr, fmt.Errorf("Codex pin state is unavailable"))
			unknownByCWD[cwd] = true
		}
		if !thread.AgentRoleKnown {
			node.safetyErr = firstNonNil(node.safetyErr, fmt.Errorf("Codex agent-role state is unavailable"))
			unknownByCWD[cwd] = true
		}
		inspectionResult := input.inspectThread(thread)
		file, fileErr := inspectionResult.file, inspectionResult.fileErr
		if fileErr != nil {
			node.safetyErr = firstNonNil(node.safetyErr, fileErr)
			node.lineageErr = fileErr
			// An absent rollout for an old, independently indexed session has
			// no bytes to reclaim. When the native spawn graph also confirms
			// there is no incoming edge, its siblings can be checked separately.
			direct := thread.Source == "cli" || thread.Source == "vscode" || thread.Source == "exec"
			activity := thread.CleanupActivityAt()
			if errors.Is(fileErr, os.ErrNotExist) && input.spawnParents != nil && direct &&
				thread.AgentRoleKnown && !descendantEvidenceByID[threadID] &&
				!activity.IsZero() && !activity.After(audit.RecentCutoff) {
				independentMissingRollouts[threadID] = true
			} else {
				unknownByCWD[cwd] = true
			}
		} else {
			node.file = file
			if rolloutCounts[file.Path] > 1 {
				unknownByCWD[cwd] = true
			}
			lineage, lineageErr := inspectionResult.lineage, inspectionResult.lineageErr
			if lineageErr != nil || !lineage.Known {
				node.lineageErr = firstNonNil(lineageErr, fmt.Errorf("thread lineage is unavailable"))
				unknownByCWD[cwd] = true
			} else {
				node.lineage = lineage
			}
		}
		if node.lineageErr != nil && descendantEvidenceByID[threadID] {
			candidatePath, lineageComplete := indexedCleanupCandidatePath(threadID, threadsByID, input.spawnParents, lineagePath, make(map[string]bool))
			if candidatePath != "" {
				unknownByCWD[candidatePath] = true
			} else if !lineageComplete {
				unresolvedDescendantLineage = true
			}
		}
		nodes[threadID] = node
	}

	for threadID, node := range nodes {
		if independentMissingRollouts[threadID] {
			continue
		}
		if isDetachedCleanupDescendant(node, threadsByID, input.spawnParents) {
			node.detached = true
			continue
		}
		rootID, resolveErr := resolveCleanupRootID(threadID, nodes, candidateIDs, make(map[string]bool))
		if resolveErr != nil {
			node.lineageErr = firstNonNil(node.lineageErr, resolveErr)
			unknownByCWD[normalizeCleanupPath(node.thread.CWD)] = true
			if descendantEvidenceByID[threadID] {
				candidatePath, lineageComplete := indexedCleanupCandidatePath(threadID, threadsByID, input.spawnParents, lineagePath, make(map[string]bool))
				if candidatePath != "" {
					unknownByCWD[candidatePath] = true
				} else if !lineageComplete {
					unresolvedDescendantLineage = true
				}
			}
			continue
		}
		node.rootID = rootID
		if descendantEvidenceByID[threadID] {
			candidatePath, _ := indexedCleanupCandidatePath(threadID, threadsByID, input.spawnParents, lineagePath, make(map[string]bool))
			if candidatePath != "" {
				root := nodes[rootID]
				if root == nil || normalizeCleanupPath(root.thread.CWD) != candidatePath {
					node.lineageErr = fmt.Errorf("indexed and rollout descendant lineage disagree")
					unknownByCWD[candidatePath] = true
				}
			}
		}
	}
	membersByRoot := make(map[string][]*codexCleanupThreadNode)
	for _, node := range nodes {
		if node.lineageErr != nil || node.rootID == "" {
			continue
		}
		membersByRoot[node.rootID] = append(membersByRoot[node.rootID], node)
	}

	groupsByPath := make(map[string]*CodexCleanupWorktreeGroup)
	newestRoots := make(map[string]codexstate.Thread)
	for _, node := range nodes {
		if node.lineageErr == nil && node.lineage.IsRoot && node.rootID == node.thread.ID {
			cwd := normalizeCleanupPath(node.thread.CWD)
			previous, exists := newestRoots[cwd]
			if !exists || node.thread.LastActivity.After(previous.LastActivity) ||
				(node.thread.LastActivity.Equal(previous.LastActivity) && node.thread.ID > previous.ID) {
				newestRoots[cwd] = node.thread
			}
		}
	}
	retain := func(id, reason string) {
		if !explain {
			return
		}
		audit.retainedReasons[id] = reason
		for _, member := range membersByRoot[id] {
			audit.retainedReasons[member.thread.ID] = reason
		}
	}
	for _, thread := range candidateThreads {
		if err := ctx.Err(); err != nil {
			return audit, err
		}
		threadID := strings.TrimSpace(thread.ID)
		if !stale && !missingByID[threadID] {
			retain(threadID, retainedFolderChanged)
			continue
		}
		if stale && missingByID[threadID] {
			retain(threadID, retainedFolderChanged)
			continue
		}
		if stale && newestRoots[normalizeCleanupPath(thread.CWD)].ID == threadID {
			if !options.IncludeNewest {
				audit.Excluded.Newest++
				retain(threadID, retainedNewest)
				continue
			}
			if input.protected[normalizeCleanupPath(thread.CWD)] {
				audit.Excluded.Uncertain++
				retain(threadID, retainedProject)
				continue
			}
		}
		node := nodes[threadID]
		if node == nil || node.lineageErr != nil || node.safetyErr != nil {
			audit.Excluded.Uncertain++
			retain(threadID, retainedUncertain)
			continue
		}
		if node.detached {
			audit.Excluded.Uncertain++
			retain(threadID, retainedDetached)
			continue
		}
		if !node.lineage.IsRoot || node.rootID != threadID {
			continue
		}
		if descendantEvidenceByID[threadID] {
			audit.Excluded.Uncertain++
			retain(threadID, retainedUncertain)
			continue
		}
		cwd := normalizeCleanupPath(thread.CWD)
		record, ok := recordsByPath[cwd]
		if !ok && orphaned {
			audit.Excluded.NoLCRRecord++
			continue
		}
		if record.Pinned || thread.Pinned {
			audit.Excluded.Pinned++
			retain(threadID, retainedPinned)
			continue
		}
		if orphaned && (record.Archived || record.HasOpenTodo) {
			audit.Excluded.Uncertain++
			retain(threadID, retainedProject)
			continue
		}
		if pathOnExternalVolume(cwd, codexHome) || (orphaned && pathOnExternalVolume(record.RootPath, codexHome)) {
			audit.Excluded.ExternalVolume++
			retain(threadID, retainedExternal)
			continue
		}
		if orphaned && !confirmedRemoval && !record.MissingSince.IsZero() && record.MissingSince.After(audit.WorktreeGraceCutoff) {
			audit.Excluded.Recent++
			retain(threadID, retainedGrace)
			continue
		}
		if orphaned && !cleanupRootProjectCertain(record.RootPath, cwd) {
			audit.Excluded.Uncertain++
			retain(threadID, retainedRepository)
			continue
		}
		// Current Codex indexes can leave has_user_event at zero even when the
		// rollout contains structured user messages. Root and descendant identity
		// is established from rollout lineage above, so the index hint must not
		// make every otherwise safe tree ineligible.
		if unresolvedDescendantLineage || unknownByCWD[cwd] {
			audit.Excluded.Uncertain++
			reason := retainedUncertain
			if unresolvedDescendantLineage {
				reason = retainedUnresolvedIndex
			}
			retain(threadID, reason)
			continue
		}

		members := membersByRoot[threadID]
		candidate, exclusion := buildCleanupThreadCandidate(now, cwd, thread, members, loaded, codexHome, !stale, recentWindow)
		switch exclusion {
		case "pinned":
			audit.Excluded.Pinned++
			retain(threadID, retainedPinned)
			continue
		case "loaded":
			audit.Excluded.Loaded++
			retain(threadID, retainedLoaded)
			continue
		case "recent":
			audit.Excluded.Recent++
			retain(threadID, retainedRecent)
			continue
		case "external":
			audit.Excluded.ExternalVolume++
			retain(threadID, retainedExternal)
			continue
		case "uncertain":
			audit.Excluded.Uncertain++
			retain(threadID, retainedUncertain)
			continue
		}

		if !cleanupTreeCoversIndexedDescendants(threadID, candidate.MemberIDs, spawnChildren) {
			audit.Excluded.Uncertain++
			retain(threadID, retainedUncertain)
			continue
		}

		group := groupsByPath[cwd]
		if group == nil {
			group = &CodexCleanupWorktreeGroup{
				Category:         options.Category,
				InactiveDays:     days,
				IncludeNewest:    options.IncludeNewest,
				TotalThreadCount: threadCounts[cwd],
				WorktreePath:     cwd,
				WorktreeName:     firstNonEmptyTrimmed(record.Name, filepath.Base(cwd)),
				RootProjectPath:  normalizeCleanupPath(record.RootPath),
				Branch:           firstNonEmptyTrimmed(record.Branch, record.InitialBranch, thread.GitBranch),
				ParentBranch:     strings.TrimSpace(record.ParentBranch),
				MissingSince:     record.MissingSince,
				Reason:           codexCleanupReason,
			}
			if stale {
				group.RootProjectPath = cwd
				group.Reason = fmt.Sprintf("Inactive for at least %d days; newest root session and protected trees are kept", days)
				if options.IncludeNewest {
					group.Reason = fmt.Sprintf("Inactive for at least %d days; eligible newest sessions included", days)
				}
				group.MissingSince = time.Time{}
			} else if unrecorded {
				group.RootProjectPath = cwd
				group.Reason = "Local working folder is missing and the session tree is verified"
			}
			groupsByPath[cwd] = group
		}
		group.Threads = append(group.Threads, candidate)
		group.RootThreadCount++
		group.DescendantCount += candidate.DescendantCount
		group.RecoverableBytes += candidate.RecoverableBytes
		if group.LastActivity.IsZero() || candidate.LastActivity.After(group.LastActivity) {
			group.LastActivity = candidate.LastActivity
		}
	}

	paths := make([]string, 0, len(groupsByPath))
	for path := range groupsByPath {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		group := groupsByPath[path]
		sort.SliceStable(group.Threads, func(i, j int) bool {
			if group.Threads[i].LastActivity.Equal(group.Threads[j].LastActivity) {
				return group.Threads[i].ID < group.Threads[j].ID
			}
			return group.Threads[i].LastActivity.Before(group.Threads[j].LastActivity)
		})
		group.Revision = cleanupGroupRevision(*group)
		audit.EligibleRootThreads += group.RootThreadCount
		audit.EligibleDescendants += group.DescendantCount
		audit.RecoverableBytes += group.RecoverableBytes
		audit.Groups = append(audit.Groups, *group)
	}
	return audit, nil
}

const codexReviewAfterKey = "codex_orphan_review_after"

// CachedCodexReviewBytes is safe on the dashboard render path. Only the
// periodic orphan audit contributes to this hint, never a custom selection.
func (s *Service) CachedCodexReviewBytes(now time.Time) int64 {
	if now.Unix() < s.codexReviewAfter.Load() {
		return 0
	}
	return s.codexOrphanBytes.Load()
}

func (s *Service) loadCodexReviewDelay(ctx context.Context) {
	if s.store == nil {
		return
	}
	value, ok, err := s.store.RuntimeSetting(ctx, codexReviewAfterKey)
	if err != nil {
		log.Printf("Read Codex cleanup reminder: %v", err)
		return
	}
	if ok {
		if until, err := time.Parse(time.RFC3339, value); err == nil {
			// A manual review may have completed during startup.
			s.codexReviewAfter.CompareAndSwap(0, until.Unix())
		}
	}
}

// DeferCodexReview runs off the UI thread after a successful review screen load.
func (s *Service) DeferCodexReview(ctx context.Context, now time.Time) {
	until := now.UTC().Add(7 * 24 * time.Hour)
	s.codexReviewAfter.Store(until.Unix())
	if s.store != nil {
		if err := s.store.SetRuntimeSetting(ctx, codexReviewAfterKey, until.Format(time.RFC3339)); err != nil {
			log.Printf("Save Codex cleanup reminder: %v", err)
		}
	}
}

// StartCodexCleanupAuditor performs read-only periodic audits by default.
// Only an interactive host with live thread snapshots and a standing retention
// policy may also reclaim verified session trees over the configured ceiling.
func (s *Service) StartCodexCleanupAuditor(ctx context.Context, loadedThreadIDs func() []string) {
	if s == nil {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.loadCodexReviewDelay(ctx)
	for {
		options := CodexCleanupAuditOptions{}
		if loadedThreadIDs != nil {
			options.LoadedThreadIDs = append([]string(nil), loadedThreadIDs()...)
		}
		audit, err := s.AuditCodexSessionStorage(ctx, options)
		if err == nil && ctx.Err() == nil && loadedThreadIDs != nil && !s.Config().AllowMultipleInstances {
			policy, policyErr := loadStorageCleanupPolicy(s.Config().DataDir)
			switch {
			case policyErr != nil:
				log.Printf("Automatic Codex cleanup stopped: %v", policyErr)
			case policy.CodexSessions != nil:
				retention := *policy.CodexSessions
				cleanupCtx, cancel := context.WithTimeout(ctx, 20*time.Minute)
				removed := s.reclaimCodexSessionStorage(cleanupCtx, audit, retention.MaxGiB*gib, retention.StaleDays, loadedThreadIDs)
				cancel()
				if removed > 0 && ctx.Err() == nil {
					options.LoadedThreadIDs = append([]string(nil), loadedThreadIDs()...)
					audit, err = s.AuditCodexSessionStorage(ctx, options)
				}
			}
		}
		snapshot := CodexCleanupAuditSnapshot{
			Audit:       cloneCodexCleanupAudit(audit),
			CompletedAt: time.Now(),
		}
		if err != nil {
			snapshot.Error = err.Error()
			s.codexOrphanBytes.Store(0)
		} else {
			s.codexOrphanBytes.Store(audit.RecoverableBytes)
		}
		s.codexCleanupAuditMu.Lock()
		s.codexCleanupAuditLatest = snapshot
		s.codexCleanupAuditMu.Unlock()

		if ctx.Err() != nil {
			return
		}
		interval := s.codexCleanupAuditEvery
		if interval <= 0 {
			interval = defaultCodexCleanupAuditInterval
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			stopTimer(timer)
			return
		case <-timer.C:
		}
	}
}

func (s *Service) LastCodexCleanupAudit() CodexCleanupAuditSnapshot {
	if s == nil {
		return CodexCleanupAuditSnapshot{}
	}
	s.codexCleanupAuditMu.RLock()
	snapshot := s.codexCleanupAuditLatest
	s.codexCleanupAuditMu.RUnlock()
	snapshot.Audit = cloneCodexCleanupAudit(snapshot.Audit)
	return snapshot
}

func cloneCodexCleanupAudit(audit CodexCleanupAudit) CodexCleanupAudit {
	cloned := audit
	cloned.Retained = append([]CodexCleanupRetainedGroup(nil), audit.Retained...)
	cloned.Groups = make([]CodexCleanupWorktreeGroup, len(audit.Groups))
	for groupIndex, group := range audit.Groups {
		cloned.Groups[groupIndex] = group
		cloned.Groups[groupIndex].Threads = make([]CodexCleanupThread, len(group.Threads))
		for threadIndex, thread := range group.Threads {
			cloned.Groups[groupIndex].Threads[threadIndex] = thread
			cloned.Groups[groupIndex].Threads[threadIndex].MemberIDs = append([]string(nil), thread.MemberIDs...)
			cloned.Groups[groupIndex].Threads[threadIndex].RolloutFiles = append([]CodexCleanupRolloutFile(nil), thread.RolloutFiles...)
		}
	}
	return cloned
}

func buildCleanupThreadCandidate(now time.Time, cwd string, root codexstate.Thread, members []*codexCleanupThreadNode, loaded map[string]struct{}, codexHome string, requireMissing bool, recentWindow time.Duration) (CodexCleanupThread, string) {
	if len(members) == 0 {
		return CodexCleanupThread{}, "uncertain"
	}
	candidate := CodexCleanupThread{
		ID:           strings.TrimSpace(root.ID),
		Title:        firstNonEmptyTrimmed(root.Title, "Codex thread "+shortRecoveryID(root.ID)),
		GitSHA:       strings.TrimSpace(root.GitSHA),
		GitBranch:    strings.TrimSpace(root.GitBranch),
		GitOriginURL: strings.TrimSpace(root.GitOriginURL),
		StartedAt:    root.StartedAt,
		LastActivity: root.CleanupActivityAt(),
		Archived:     root.Archived,
	}
	seenMembers := make(map[string]struct{}, len(members))
	for _, member := range members {
		if member == nil || member.lineageErr != nil || member.safetyErr != nil || member.file.Path == "" {
			return CodexCleanupThread{}, "uncertain"
		}
		memberID := strings.TrimSpace(member.thread.ID)
		if _, ok := seenMembers[memberID]; ok {
			return CodexCleanupThread{}, "uncertain"
		}
		seenMembers[memberID] = struct{}{}
		if !member.thread.PinnedKnown {
			return CodexCleanupThread{}, "uncertain"
		}
		if member.thread.Pinned {
			return CodexCleanupThread{}, "pinned"
		}
		if _, ok := loaded[memberID]; ok {
			return CodexCleanupThread{}, "loaded"
		}
		indexActivity := member.thread.CleanupActivityAt()
		if indexActivity.IsZero() || indexActivity.After(now) || now.Sub(indexActivity) < recentWindow {
			return CodexCleanupThread{}, "recent"
		}
		if member.file.ModTime.IsZero() || member.file.ModTime.After(now) || now.Sub(member.file.ModTime) < recentWindow {
			return CodexCleanupThread{}, "recent"
		}
		if candidate.LastActivity.IsZero() || indexActivity.After(candidate.LastActivity) {
			candidate.LastActivity = indexActivity
		}
		if member.file.ModTime.After(candidate.LastActivity) {
			candidate.LastActivity = member.file.ModTime
		}
		memberCWD := normalizeCleanupPath(member.thread.CWD)
		if memberCWD != cwd {
			return CodexCleanupThread{}, "uncertain"
		}
		missing, err := cleanupPathMissing(memberCWD)
		if err != nil || missing != requireMissing {
			return CodexCleanupThread{}, "uncertain"
		}
		if !requireMissing {
			info, err := os.Stat(memberCWD)
			if err != nil || !info.IsDir() {
				return CodexCleanupThread{}, "uncertain"
			}
		}
		if pathOnExternalVolume(memberCWD, codexHome) {
			return CodexCleanupThread{}, "external"
		}
		if pathOnExternalVolume(member.file.Path, codexHome) {
			return CodexCleanupThread{}, "external"
		}
		candidate.MemberIDs = append(candidate.MemberIDs, memberID)
		candidate.RolloutFiles = append(candidate.RolloutFiles, member.file)
		candidate.RecoverableBytes += member.file.Size
	}
	sort.Strings(candidate.MemberIDs)
	sort.SliceStable(candidate.RolloutFiles, func(i, j int) bool {
		return candidate.RolloutFiles[i].ThreadID < candidate.RolloutFiles[j].ThreadID
	})
	candidate.DescendantCount = max(0, len(candidate.MemberIDs)-1)
	return candidate, ""
}

func resolveCleanupRootID(threadID string, nodes map[string]*codexCleanupThreadNode, candidateIDs map[string]bool, visiting map[string]bool) (string, error) {
	threadID = strings.TrimSpace(threadID)
	node := nodes[threadID]
	if node == nil || node.lineageErr != nil || !node.lineage.Known {
		return "", fmt.Errorf("thread lineage is incomplete")
	}
	if visiting[threadID] {
		return "", fmt.Errorf("thread lineage contains a cycle")
	}
	visiting[threadID] = true
	defer delete(visiting, threadID)

	if rootID := strings.TrimSpace(node.lineage.RootID); rootID != "" {
		if rootID == threadID {
			return rootID, nil
		}
		root := nodes[rootID]
		if root == nil {
			if candidateIDs[rootID] {
				return "", fmt.Errorf("thread root %s is unavailable", shortRecoveryID(rootID))
			}
			return rootID, nil
		}
		if root.lineageErr != nil || !root.lineage.IsRoot {
			return "", fmt.Errorf("thread root %s is unavailable", shortRecoveryID(rootID))
		}
		return rootID, nil
	}
	parentID := strings.TrimSpace(node.lineage.ParentID)
	if parentID == "" {
		return "", fmt.Errorf("thread parent is unavailable")
	}
	if nodes[parentID] == nil {
		if candidateIDs[parentID] {
			return parentID, nil
		}
		return "", fmt.Errorf("thread parent %s is unavailable", shortRecoveryID(parentID))
	}
	return resolveCleanupRootID(parentID, nodes, candidateIDs, visiting)
}

// Retain a child whose rollout and index independently identify the same
// absent parent. When the native graph has no way to reach that parent, the
// missing lineage does not invalidate the other roots in the working folder.
func isDetachedCleanupDescendant(node *codexCleanupThreadNode, threads map[string]codexstate.Thread, nativeParents map[string]string) bool {
	if nativeParents == nil || node.lineageErr != nil || !node.lineage.Known || node.lineage.RootID != "" {
		return false
	}
	parentID := node.lineage.ParentID
	if parentID == "" || codexstate.ThreadSourceParentID(node.thread.Source) != parentID {
		return false
	}
	if nativeParent := nativeParents[node.thread.ID]; nativeParent != "" && nativeParent != parentID {
		return false
	}
	_, present := threads[parentID]
	return !present && nativeParents[parentID] == ""
}

func indexedCleanupCandidatePath(threadID string, threads map[string]codexstate.Thread, nativeParents map[string]string, isCandidatePath func(string) bool, visiting map[string]bool) (string, bool) {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" || visiting[threadID] {
		return "", false
	}
	thread, exists := threads[threadID]
	if cwd := normalizeCleanupPath(thread.CWD); cwd != "" && isCandidatePath(cwd) {
		return cwd, true
	}
	sourceParent := codexstate.ThreadSourceParentID(thread.Source)
	nativeParent := nativeParents[threadID]
	if sourceParent != "" && nativeParent != "" && sourceParent != nativeParent {
		return "", false
	}
	parentID := firstNonEmptyTrimmed(nativeParent, sourceParent)
	if parentID == "" {
		// A dangling reference whose terminal id is absent from the thread
		// index and has no incoming native edge cannot lead to a selected root.
		// The dangling child itself still fails rollout lineage verification.
		return "", !exists || strings.TrimSpace(thread.AgentRole) == ""
	}
	visiting[threadID] = true
	defer delete(visiting, threadID)
	return indexedCleanupCandidatePath(parentID, threads, nativeParents, isCandidatePath, visiting)
}

func cleanupTreeCoversIndexedDescendants(root string, members []string, children map[string][]string) bool {
	if len(children[root]) == 0 {
		return true
	}
	unchecked := make(map[string]bool, len(members))
	for _, member := range members {
		unchecked[member] = member != root
	}
	pending := append([]string(nil), children[root]...)
	seen := make(map[string]bool)
	for len(pending) > 0 {
		last := len(pending) - 1
		id := pending[last]
		pending = pending[:last]
		if !unchecked[id] {
			return false
		}
		if !seen[id] {
			seen[id] = true
			pending = append(pending, children[id]...)
		}
	}
	return true
}

func inspectCleanupRolloutFile(codexHome, threadID, rolloutPath string) (CodexCleanupRolloutFile, error) {
	scope := newCodexCleanupRolloutScope(codexHome, false)
	return scope.inspect(threadID, rolloutPath)
}

func cleanupRootProjectCertain(rootPath, worktreePath string) bool {
	rootPath = normalizeCleanupPath(rootPath)
	worktreePath = normalizeCleanupPath(worktreePath)
	if rootPath == "" || worktreePath == "" || rootPath == worktreePath || !filepath.IsAbs(rootPath) {
		return false
	}
	info, err := os.Stat(rootPath)
	return err == nil && info.IsDir()
}

func cleanupPathMissing(path string) (bool, error) {
	path = normalizeCleanupPath(path)
	if path == "" {
		return false, fmt.Errorf("path is unavailable")
	}
	_, err := os.Lstat(path)
	if err == nil {
		return false, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	return false, err
}

func pathOnExternalVolume(path, codexHome string) bool {
	path = normalizeCleanupPath(path)
	if path == "" {
		return true
	}
	for _, root := range []string{"/Volumes", "/media", "/mnt", "/run/media"} {
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	pathVolume := strings.ToLower(filepath.VolumeName(path))
	homeVolume := strings.ToLower(filepath.VolumeName(normalizeCleanupPath(codexHome)))
	if pathVolume != "" && homeVolume != "" {
		return pathVolume != homeVolume
	}
	pathDevice, pathDeviceKnown := cleanupPathDevice(path)
	homeDevice, homeDeviceKnown := cleanupPathDevice(codexHome)
	return pathDeviceKnown && homeDeviceKnown && pathDevice != homeDevice
}

func cleanupPathDevice(path string) (uint64, bool) {
	path = normalizeCleanupPath(path)
	for path != "" {
		info, err := os.Stat(path)
		if err == nil {
			stat, ok := info.Sys().(*syscall.Stat_t)
			if !ok {
				return 0, false
			}
			return uint64(stat.Dev), true
		}
		if !errors.Is(err, os.ErrNotExist) {
			return 0, false
		}
		parent := filepath.Dir(path)
		if parent == path {
			return 0, false
		}
		path = parent
	}
	return 0, false
}

func normalizeCleanupPath(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		return ""
	}
	cleaned := filepath.Clean(path)
	if cleaned == "." {
		return ""
	}
	return cleaned
}

func cleanupGroupRevision(group CodexCleanupWorktreeGroup) string {
	hash := sha256.New()
	writeRevisionPart := func(value string) {
		_, _ = hash.Write([]byte(value))
		_, _ = hash.Write([]byte{0})
	}
	if group.Provider.Normalized() != codexapp.ProviderCodex {
		writeRevisionPart(string(group.Provider.Normalized()))
	}
	if group.StorageIdentity != "" {
		writeRevisionPart(group.StorageIdentity)
	}
	writeRevisionPart(group.WorktreePath)
	writeRevisionPart(string(group.Category))
	// Both cleanup views show REMOVE / KEEP counts in the final review.
	writeRevisionPart(fmt.Sprintf("%d", group.TotalThreadCount))
	if group.Category != CodexCleanupOrphaned {
		writeRevisionPart(fmt.Sprintf("%d", group.InactiveDays))
	}
	if group.IncludeNewest {
		writeRevisionPart("include-newest")
	}
	writeRevisionPart(group.RootProjectPath)
	writeRevisionPart(group.MissingSince.UTC().Format(time.RFC3339Nano))
	for _, thread := range group.Threads {
		writeRevisionPart(thread.ID)
		writeRevisionPart(thread.LastActivity.UTC().Format(time.RFC3339Nano))
		for _, file := range thread.RolloutFiles {
			if file.Identity != "" {
				writeRevisionPart(file.Identity)
			}
			if file.Digest != "" {
				writeRevisionPart(file.Digest)
			}
			writeRevisionPart(file.ThreadID)
			writeRevisionPart(file.Path)
			writeRevisionPart(fmt.Sprintf("%d", file.Size))
			writeRevisionPart(file.ModTime.UTC().Format(time.RFC3339Nano))
			if file.version != (codexCleanupRolloutVersion{}) {
				writeRevisionPart(fmt.Sprintf("%d:%d:%d:%d", file.version.device, file.version.inode, file.version.changed.Sec, file.version.changed.Nsec))
			}
		}
	}
	return fmt.Sprintf("%x", hash.Sum(nil))
}

func (s *Service) DeleteCodexCleanupWorktree(ctx context.Context, request DeleteCodexCleanupWorktreeRequest) (DeleteCodexCleanupWorktreeResult, error) {
	result := DeleteCodexCleanupWorktreeResult{WorktreePath: normalizeCleanupPath(request.WorktreePath)}
	if s == nil || s.store == nil {
		return result, fmt.Errorf("service unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	home := s.Config().CodexHome
	deleteThreads := func(ctx context.Context, ids []string, check func(context.Context, string) error, progress func(codexapp.ThreadDeleteProgress)) ([]string, error) {
		if s.codexThreadDeleter != nil {
			return s.codexThreadDeleter(ctx, home, ids, progress)
		}
		return codexapp.DeleteThreadsWithCheck(ctx, home, ids, check, progress)
	}
	return s.deleteCodexCleanupWorktree(ctx, home, request, deleteThreads, nil)
}

func (s *Service) deleteCodexCleanupWorktree(ctx context.Context, home string, request DeleteCodexCleanupWorktreeRequest, deleteThreads codexapp.CheckedThreadDelete, batchLineage codexCleanupLineageCache) (DeleteCodexCleanupWorktreeResult, error) {
	result := DeleteCodexCleanupWorktreeResult{WorktreePath: normalizeCleanupPath(request.WorktreePath)}
	rootProjectPath := normalizeCleanupPath(request.RootProjectPath)
	if result.WorktreePath == "" || rootProjectPath == "" || strings.TrimSpace(request.Revision) == "" {
		return result, fmt.Errorf("cleanup preview identity is required")
	}
	requestedIDs := sortedUniqueStrings(request.RootThreadIDs)
	result.RequestedRootThreads = len(requestedIDs)
	if len(requestedIDs) == 0 {
		return result, fmt.Errorf("explicit Codex thread selection is required")
	}
	unlockCleanup, err := s.codexCleanupDeleteLocks.LockContext(ctx, canonicalRepositoryPath(home))
	if err != nil {
		return result, fmt.Errorf("wait for another Codex session cleanup: %w", err)
	}
	defer unlockCleanup()
	progress := CodexCleanupProgress{Phase: "Waiting for repository operations", TotalRoots: len(requestedIDs)}
	publish := func() {
		if request.Progress != nil {
			request.Progress(progress)
		}
	}
	publish()

	// Background cleanup may overlap ordinary TUI use. Serialize against
	// creating or restoring another worktree in this repository family so the
	// missing-path safety evidence cannot change between the repeat audit and
	// the destructive app-server request.
	unlockWorktree, err := s.worktreeCreateLocks.LockContext(ctx, rootProjectPath)
	if err != nil {
		return result, fmt.Errorf("wait for repository worktree operations before Codex cleanup: %w", err)
	}
	progress.HoldsRepositoryLock = true
	defer func() {
		unlockWorktree()
		progress.HoldsRepositoryLock = false
		publish()
	}()

	progress.Phase = "Rechecking cleanup safety"
	publish()
	if request.IncludeNewest && request.automaticMaxBytes > 0 {
		return result, fmt.Errorf("automatic retention keeps the newest session per folder")
	}
	options := CodexCleanupAuditOptions{
		LoadedThreadIDs: request.LoadedThreadIDs,
		Category:        request.Category,
		InactiveDays:    request.InactiveDays,
		IncludeNewest:   request.IncludeNewest,
	}
	if request.Category == codexCleanupConfirmedRemoval {
		if !request.confirmedWorktreeRemoval {
			return result, fmt.Errorf("Codex cleanup requires a confirmed worktree removal")
		}
		options.removedWorktreePath = result.WorktreePath
	}
	var audit CodexCleanupAudit
	if batchLineage != nil {
		input, inventoryErr := s.readCodexCleanupInventory(ctx, options.Category == CodexCleanupMissing || options.IncludeNewest, false)
		if inventoryErr != nil {
			return result, &codexCleanupBatchUnavailable{fmt.Errorf("read Codex cleanup index: %w", inventoryErr)}
		}
		if input.home != home {
			return result, &codexCleanupBatchUnavailable{fmt.Errorf("Codex home changed during cleanup")}
		}
		input.lineageCache = batchLineage
		options.worktreePath = result.WorktreePath
		audit, err = auditCodexCleanupInventory(ctx, options, input, false)
	} else {
		audit, err = s.AuditCodexSessionStorage(ctx, options)
	}
	if err != nil {
		return result, fmt.Errorf("repeat Codex cleanup safety audit: %w", err)
	}
	if request.automaticMaxBytes > 0 {
		if audit.Storage.Partial {
			return result, fmt.Errorf("repeat Codex storage inventory was incomplete")
		}
		if audit.Storage.SessionBytes <= request.automaticMaxBytes {
			return result, errCodexRetentionUnderLimit
		}
	}
	var group CodexCleanupWorktreeGroup
	for _, candidate := range audit.Groups {
		if normalizeCleanupPath(candidate.WorktreePath) == result.WorktreePath {
			group = candidate
			break
		}
	}
	if group.WorktreePath == "" {
		return result, fmt.Errorf("selected worktree is no longer eligible; no sessions were deleted")
	}
	if normalizeCleanupPath(group.RootProjectPath) != rootProjectPath {
		return result, fmt.Errorf("cleanup preview changed; review the refreshed audit before deleting")
	}
	currentIDs := make([]string, 0, len(group.Threads))
	for _, thread := range group.Threads {
		currentIDs = append(currentIDs, thread.ID)
	}
	currentIDs = sortedUniqueStrings(currentIDs)
	if !equalStringSlices(requestedIDs, currentIDs) || strings.TrimSpace(request.Revision) != group.Revision {
		return result, fmt.Errorf("cleanup preview changed; review the refreshed audit before deleting")
	}
	if request.CurrentLoadedThreadIDs != nil {
		loaded := stringSet(request.CurrentLoadedThreadIDs())
		for _, thread := range group.Threads {
			for _, id := range thread.MemberIDs {
				if _, exists := loaded[id]; exists {
					return result, fmt.Errorf("selected session was loaded during the audit; refresh before deleting")
				}
			}
		}
	}
	if group.Category == CodexCleanupMissing {
		if reason := missingCleanupFolderExclusion(group.WorktreePath, codexstate.ResolveHomeRoot(home)); reason != "" {
			return result, fmt.Errorf("selected missing folder changed during audit; refresh before deleting")
		}
	}
	if err := revalidateCodexCleanupFiles(ctx, home, group); err != nil {
		return result, err
	}

	progress.Phase = "Starting Codex cleanup workers"
	publish()
	threadsByID := make(map[string]CodexCleanupThread, len(group.Threads))
	for _, thread := range group.Threads {
		threadsByID[thread.ID] = thread
	}
	if batchLineage != nil {
		sort.SliceStable(currentIDs, func(i, j int) bool {
			return threadsByID[currentIDs[i]].RecoverableBytes > threadsByID[currentIDs[j]].RecoverableBytes
		})
	}
	check := func(ctx context.Context, id string) error {
		tree, ok := threadsByID[id]
		if !ok {
			return fmt.Errorf("Codex conversation was not in the reviewed batch")
		}
		err := recheckCodexCleanupTree(ctx, home, group, tree, request.CurrentLoadedThreadIDs)
		if err != nil && ctx.Err() == nil {
			result.SafetySkippedRoots++
		}
		if err == nil {
			progress.Phase = "Waiting for Codex to delete session"
			publish()
		}
		return err
	}
	deletedIDs, deleteErr := deleteThreads(ctx, currentIDs, check, func(update codexapp.ThreadDeleteProgress) {
		if update.Rejected {
			progress.ActiveRoots = max(0, progress.ActiveRoots-1)
			publish()
			return
		}
		if !update.Completed {
			progress.Phase = "Checking session before deletion"
			progress.ActiveRoots++
			publish()
			return
		}
		progress.ActiveRoots = max(0, progress.ActiveRoots-1)
		progress.CompletedRoots++
		progress.Phase = "Verifying deleted session"
		publish()
		thread := threadsByID[update.ThreadID]
		// Check just this tree, avoiding a full-home inventory per response.
		verifyCtx, cancel := context.WithTimeout(ctx, codexCleanupVerificationTimeout)
		partial, _ := verifyCodexCleanupGroup(verifyCtx, home, CodexCleanupWorktreeGroup{Threads: []CodexCleanupThread{thread}, RecoverableBytes: thread.RecoverableBytes})
		cancel()
		progress.VerifiedReclaimedBytes += partial.VerifiedReclaimedBytes
		publish()
	})
	result.DeletedThreadIDs = append([]string(nil), deletedIDs...)
	result.ExpectedBytes = group.RecoverableBytes

	// Cancellation stops the destructive app-server client, but it must not skip
	// the postcondition check: the current thread/delete request may have reached
	// Codex just before its response was interrupted. Give verification its own
	// short bound so callers can report exactly what was already removed.
	verificationCtx, cancelVerification := context.WithTimeout(context.WithoutCancel(ctx), codexCleanupVerificationTimeout)
	defer cancelVerification()
	progress.Phase = "Verifying final storage"
	progress.ActiveRoots = 0
	publish()
	verifiedResult, verificationErr := verifyCodexCleanupGroup(verificationCtx, home, group)
	verifiedResult.WorktreePath = result.WorktreePath
	verifiedResult.DeletedThreadIDs = result.DeletedThreadIDs
	verifiedResult.SafetySkippedRoots = result.SafetySkippedRoots
	progress.VerifiedReclaimedBytes = verifiedResult.VerifiedReclaimedBytes
	publish()
	return verifiedResult, errors.Join(deleteErr, verificationErr)
}

func verifyCodexCleanupGroup(ctx context.Context, home string, group CodexCleanupWorktreeGroup) (DeleteCodexCleanupWorktreeResult, error) {
	result := DeleteCodexCleanupWorktreeResult{RequestedRootThreads: len(group.Threads), ExpectedBytes: group.RecoverableBytes}
	var ids []string
	for _, thread := range group.Threads {
		ids = append(ids, thread.MemberIDs...)
	}
	remainingSet, listErr := codexstate.ExistingThreadIDs(ctx, home, ids)
	verified := listErr == nil
	for _, thread := range group.Threads {
		treeVerified := listErr == nil
		for _, memberID := range thread.MemberIDs {
			if remainingSet[memberID] {
				treeVerified = false
			}
		}
		for _, file := range thread.RolloutFiles {
			info, statErr := os.Lstat(file.Path)
			switch {
			case errors.Is(statErr, os.ErrNotExist):
				result.VerifiedReclaimedBytes += file.Size
			case statErr != nil:
				treeVerified = false
			case info.Mode().IsRegular():
				treeVerified = false
			default:
				treeVerified = false
			}
		}
		if treeVerified {
			result.DeletedRootThreads++
			result.DeletedDescendants += thread.DescendantCount
		} else {
			verified = false
		}
	}
	result.Verified = verified &&
		result.DeletedRootThreads == result.RequestedRootThreads &&
		result.VerifiedReclaimedBytes == result.ExpectedBytes

	var verificationErr error
	if listErr != nil {
		verificationErr = fmt.Errorf("verify Codex thread index after deletion: %w", listErr)
	} else if !result.Verified {
		remainingThreads := 0
		for _, exists := range remainingSet {
			if exists {
				remainingThreads++
			}
		}
		verificationErr = fmt.Errorf("cleanup incomplete: %d Codex thread records remain; %d of %d rollout bytes verified reclaimed", remainingThreads, result.VerifiedReclaimedBytes, result.ExpectedBytes)
	}
	return result, verificationErr
}

func sortedUniqueStrings(values []string) []string {
	set := stringSet(values)
	out := make([]string, 0, len(set))
	for value := range set {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

func stringSet(values []string) map[string]struct{} {
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			set[value] = struct{}{}
		}
	}
	return set
}

func equalStringSlices(left, right []string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func firstNonNil(values ...error) error {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}
