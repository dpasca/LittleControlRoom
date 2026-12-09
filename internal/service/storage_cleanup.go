package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"lcroom/internal/browserctl"
	"lcroom/internal/codexstate"
	"lcroom/internal/events"
	"lcroom/internal/model"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/sys/unix"
)

const (
	gib                      = 1 << 30
	storageCleanupInterval   = time.Minute
	storageCleanupIdleWindow = time.Hour
	storageCleanupTimeout    = 2 * time.Minute
)

type DiskSpace struct {
	Available uint64
	Low       uint64
	Target    uint64
}

func DiskSpaceAt(path string) (DiskSpace, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return DiskSpace{}, err
	}
	capacity := uint64(stat.Blocks) * uint64(stat.Bsize)
	return DiskSpace{
		Available: uint64(stat.Bavail) * uint64(stat.Bsize),
		Low:       min(40*gib, capacity/10),
		Target:    min(60*gib, capacity/100*15),
	}, nil
}

type codexRetentionPolicy struct {
	MaxGiB    int64 `toml:"max_gib"`
	StaleDays int   `toml:"stale_days"`
}

type storageCleanupPolicy struct {
	WorktreeOutputs map[string][]string
	CodexSessions   *codexRetentionPolicy
}

func loadStorageCleanupPolicy(dataDir string) (storageCleanupPolicy, error) {
	var policy storageCleanupPolicy
	if dataDir == "" {
		return policy, nil
	}
	path := filepath.Join(dataDir, "storage-cleanup.toml")
	file, err := os.Open(path)
	if os.IsNotExist(err) {
		return policy, nil
	}
	if err != nil {
		return policy, err
	}
	defer file.Close()
	var config struct {
		WorktreeOutputs []struct {
			Repository  string   `toml:"repository"`
			Directories []string `toml:"directories"`
		} `toml:"worktree_outputs"`
		CodexSessions *codexRetentionPolicy `toml:"codex_sessions"`
	}
	if err := toml.NewDecoder(file).DisallowUnknownFields().Decode(&config); err != nil {
		return policy, fmt.Errorf("read %s: %w", path, err)
	}
	if codex := config.CodexSessions; codex != nil {
		if codex.MaxGiB <= 0 || codex.MaxGiB > (1<<63-1)/gib {
			return policy, fmt.Errorf("%s: codex_sessions.max_gib must be a positive representable size", path)
		}
		switch codex.StaleDays {
		case 0, 7, 14, 30, 90:
		default:
			return policy, fmt.Errorf("%s: codex_sessions.stale_days must be 0, 7, 14, 30 or 90", path)
		}
	}
	outputs := make(map[string][]string)
	for _, entry := range config.WorktreeOutputs {
		repo := filepath.Clean(entry.Repository)
		if !filepath.IsAbs(repo) || repo == string(filepath.Separator) || len(entry.Directories) == 0 {
			return policy, fmt.Errorf("%s: worktree outputs need an absolute repository path and one or more directories", path)
		}
		// Use the actual primary checkout path recorded by Git. A policy path
		// may use a system alias such as /var, but must never match by name.
		repo = canonicalRepositoryPath(repo)
		if _, duplicate := outputs[repo]; duplicate {
			return policy, fmt.Errorf("%s: duplicate repository %q", path, repo)
		}
		for _, name := range entry.Directories {
			if !filepath.IsLocal(name) || filepath.Clean(name) != name || name == "." || strings.ContainsAny(name, "*?[]") {
				return policy, fmt.Errorf("%s: invalid relative output directory %q", path, name)
			}
			for _, part := range strings.Split(name, string(filepath.Separator)) {
				if strings.EqualFold(part, ".git") {
					return policy, fmt.Errorf("%s: Git metadata cannot be a disposable directory: %q", path, name)
				}
			}
		}
		outputs[repo] = entry.Directories
	}
	return storageCleanupPolicy{WorktreeOutputs: outputs, CodexSessions: config.CodexSessions}, nil
}

// RunStorageCleanup belongs to the interactive host which owns turn and runtime
// admission. It does not share the project scan loop or require a scan to finish.
func (s *Service) RunStorageCleanup(ctx context.Context) {
	if s.Config().AllowMultipleInstances {
		return
	}
	pressured := make(map[uint64]bool)
	lastIssue := ""
	var lastDiagnosticCleanup time.Time
	for ctx.Err() == nil {
		s.sampleCodexDiskSpace()
		if now := time.Now(); now.Sub(lastDiagnosticCleanup) >= 24*time.Hour {
			lastDiagnosticCleanup = now
			pass, cancel := context.WithTimeout(ctx, storageCleanupTimeout)
			reclaimed, err := expireLCRStallCaptures(pass, s.Config().DataDir, now, checkRemovalProcesses)
			cancel()
			if reclaimed > 0 {
				log.Printf("LCR storage cleanup reclaimed %.1f MiB from expired stall captures", float64(reclaimed)/(1<<20))
			}
			if err != nil && ctx.Err() == nil {
				log.Printf("LCR storage cleanup could not finish aging out stall captures: %v", err)
			}
		}
		pass, cancel := context.WithTimeout(ctx, storageCleanupTimeout)
		issue := s.reclaimWorktreeOutputs(pass, pressured, DiskSpaceAt)
		cancel()
		if issue != lastIssue && issue != "" && ctx.Err() == nil {
			log.Print(issue)
		}
		lastIssue = issue
		timer := time.NewTimer(storageCleanupInterval)
		select {
		case <-ctx.Done():
			stopTimer(timer)
			return
		case <-timer.C:
		}
	}
}

func (s *Service) sampleCodexDiskSpace() {
	space, err := DiskSpaceAt(codexstate.ResolveHomeRoot(s.Config().CodexHome))
	if err != nil {
		s.codexDiskSpace.Store(nil)
		return
	}
	s.codexDiskSpace.Store(&space)
}

func (s *Service) CachedCodexDiskSpace() (DiskSpace, bool) {
	if s != nil {
		if space := s.codexDiskSpace.Load(); space != nil {
			return *space, true
		}
	}
	return DiskSpace{}, false
}

func (s *Service) reclaimWorktreeOutputs(ctx context.Context, pressured map[uint64]bool, spaceAt func(string) (DiskSpace, error)) string {
	cfg := s.Config()
	policy, err := loadStorageCleanupPolicy(cfg.DataDir)
	if err != nil {
		return fmt.Sprintf("Storage cleanup stopped: %v", err)
	}
	// Always monitor the database volume. Also check the volumes of worktrees
	// using approved output directories, even when the database volume is fine.
	volumes := make(map[uint64]DiskSpace)
	sample := func(path string) (uint64, error) {
		info, err := os.Stat(path)
		if err != nil {
			return 0, err
		}
		device := uint64(info.Sys().(*syscall.Stat_t).Dev)
		if _, ok := volumes[device]; ok {
			return device, nil
		}
		space, err := spaceAt(path)
		if err == nil {
			volumes[device] = space
			pressured[device] = space.Available < space.Low || (pressured[device] && space.Available < space.Target)
		}
		return device, err
	}
	if _, err := sample(filepath.Dir(cfg.DBPath)); err != nil {
		return fmt.Sprintf("Storage cleanup could not measure the database volume: %v", err)
	}
	now := time.Now()
	var candidates []model.ProjectSummary
	if len(policy.WorktreeOutputs) > 0 {
		projects, err := s.store.ListProjects(ctx, false)
		if err != nil {
			return fmt.Sprintf("Storage cleanup could not load worktrees: %v", err)
		}
		for _, project := range projects {
			if !project.PresentOnDisk || project.WorktreeKind != model.WorktreeKindLinked || len(policy.WorktreeOutputs[canonicalRepositoryPath(project.WorktreeRootPath)]) == 0 {
				continue
			}
			device, err := sample(project.Path)
			if err != nil || !pressured[device] {
				continue
			}
			if outputCleanupEligible(project, now) {
				candidates = append(candidates, project)
			}
		}
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].LastActivity.Before(candidates[j].LastActivity)
	})
	var problem error
	var checked, blocked int
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			break
		}
		path := candidate.Path
		device, err := sample(path)
		if err != nil || !pressured[device] {
			continue
		}
		dirs := policy.WorktreeOutputs[canonicalRepositoryPath(candidate.WorktreeRootPath)]
		checked++
		removed, err := s.reclaimWorktreeOutputDirs(ctx, candidate, dirs)
		if err != nil {
			blocked++
			if problem == nil {
				problem = fmt.Errorf("%s: %w", path, err)
			}
		}
		if len(removed) == 0 {
			continue
		}
		before := volumes[device].Available
		delete(volumes, device)
		if _, err := sample(path); err != nil {
			return fmt.Sprintf("Storage cleanup removed %q from %s but could not remeasure the volume: %v", removed, path, err)
		}
		after := volumes[device].Available
		log.Printf("Storage cleanup removed %q from %s. Volume available before %d bytes, after %d bytes.", removed, path, before, after)
	}
	var low []string
	for device, space := range volumes {
		if pressured[device] {
			low = append(low, fmt.Sprintf("volume %d: %.1f GiB available, %.1f GiB target", device, float64(space.Available)/gib, float64(space.Target)/gib))
		}
	}
	if len(low) == 0 {
		return ""
	}
	sort.Strings(low)
	detail := fmt.Sprintf("Disk pressure persists (%s). Checked %d of %d eligible worktrees, with %d blocked or incomplete.", strings.Join(low, ", "), checked, len(candidates), blocked)
	if problem != nil {
		detail += " First blocker: " + problem.Error()
	}
	if len(policy.WorktreeOutputs) == 0 {
		detail += " No operator-approved worktree output directories in storage-cleanup.toml."
	}
	return detail
}

func outputCleanupEligible(project model.ProjectSummary, now time.Time) bool {
	_, _, eligible := evaluateStaleWorktreeCleanupCandidate(project, now, storageCleanupIdleWindow)
	return eligible && project.HasRecordedSession() && project.WorktreeInitialBranch != "" &&
		project.RepoBranch == project.WorktreeInitialBranch && project.RepoBranch != project.WorktreeParentBranch
}

func (s *Service) reserveOutputCleanup(ctx context.Context, path string) (func(), error) {
	s.repositoryMu.Lock()
	defer s.repositoryMu.Unlock()
	if s.storageCleanupPath != "" {
		return nil, fmt.Errorf("another storage cleanup is in progress")
	}
	if err := s.checkRepositoryOwner(ctx, path, "", ""); err != nil {
		return nil, err
	}
	if err := s.repositoryWritersIdle(ctx, path); err != nil {
		return nil, err
	}
	for _, snapshot := range s.repositoryEngineers() {
		if snapshot.Closed || !repositoryPathsOverlap(snapshot.ProjectPath, path) {
			continue
		}
		switch snapshot.BrowserActivity.Normalize().State {
		case browserctl.SessionActivityStateActive, browserctl.SessionActivityStateWaitingForUser:
			return nil, fmt.Errorf("embedded browser still uses the checkout")
		}
	}
	s.storageCleanupPath = path
	return func() {
		s.repositoryMu.Lock()
		s.storageCleanupPath = ""
		s.repositoryMu.Unlock()
	}, nil
}

func (s *Service) reclaimWorktreeOutputDirs(ctx context.Context, candidate model.ProjectSummary, dirs []string) ([]string, error) {
	path := candidate.Path
	expected, err := removalPathIdentity(path)
	if err != nil {
		return nil, err
	}
	var present []string
	for _, dir := range dirs {
		if _, err := os.Lstat(filepath.Join(path, dir)); err == nil {
			present = append(present, dir)
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}
	if len(present) == 0 {
		return nil, nil
	}
	unlock, err := s.lockGitWrite(ctx, candidate.WorktreeRootPath)
	if err != nil {
		return nil, err
	}
	defer unlock()
	release, err := s.reserveOutputCleanup(ctx, path)
	if err != nil {
		return nil, err
	}
	defer release()
	if err := s.RefreshProjectStatusWithOptions(ctx, path, ScanOptions{SkipLinkedWorktreeStatusRefresh: true}); err != nil {
		return nil, err
	}
	current, err := s.store.GetTrackedProjectSummary(ctx, path)
	if err != nil {
		return nil, err
	}
	if current.WorktreeRootPath != candidate.WorktreeRootPath || !outputCleanupEligible(current, time.Now()) {
		return nil, fmt.Errorf("checkout ownership, Git state or completion evidence changed")
	}
	if err := checkOutputCleanupGit(ctx, current); err != nil {
		return nil, err
	}
	if err := checkRemovalProcesses(ctx, path); err != nil {
		return nil, err
	}
	unlockProjectState, err := s.lockProjectStateMutationContext(ctx, path)
	if err != nil {
		return nil, err
	}
	defer unlockProjectState()
	latest, err := s.store.GetTrackedProjectSummary(ctx, path)
	if err != nil {
		return nil, err
	}
	if !outputCleanupEligible(latest, time.Now()) || latest.WorktreeRootPath != current.WorktreeRootPath ||
		latest.WorktreeInitialBranch != current.WorktreeInitialBranch || latest.WorktreeParentBranch != current.WorktreeParentBranch ||
		!latest.LatestSessionLastEventAt.Equal(current.LatestSessionLastEventAt) || latest.LatestSessionID != current.LatestSessionID {
		return nil, fmt.Errorf("worktree changed before generated output cleanup")
	}
	// Open the directory after the process probe so our own handle does not
	// appear to be a writer. Only the originally inspected checkout qualifies.
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	actual, err := root.Stat(".")
	if err != nil || !os.SameFile(expected, actual) {
		return nil, fmt.Errorf("checkout was replaced during storage cleanup")
	}

	var removed []string
	var issues []error
	for _, dir := range present {
		if err := reclaimIgnoredOutputDir(ctx, root, path, dir); err != nil {
			issues = append(issues, fmt.Errorf("%s: %w", dir, err))
			continue
		}
		removed = append(removed, dir)
	}
	if len(removed) > 0 {
		now := time.Now()
		if err := s.store.AddEvent(ctx, model.StoredEvent{At: now, ProjectPath: path, Type: string(events.ActionApplied), Payload: fmt.Sprintf("storage_cleanup: removed %q", removed)}); err != nil {
			issues = append(issues, fmt.Errorf("record storage cleanup: %w", err))
		}
	}
	return removed, errors.Join(issues...)
}

func checkOutputCleanupGit(ctx context.Context, project model.ProjectSummary) error {
	path, repo := project.Path, project.WorktreeRootPath
	if samePath(path, repo) || removalPathWithin(repo, path) {
		return fmt.Errorf("worktree overlaps the primary repository")
	}
	gitDir, err := storageGitOutput(ctx, path, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	registrations, err := storageGitOutput(ctx, repo, "rev-parse", "--path-format=absolute", "--git-path", "worktrees")
	if err != nil {
		return err
	}
	if !samePath(filepath.Dir(gitDir), registrations) {
		return fmt.Errorf("checkout is outside the expected Git worktree registrations")
	}
	if _, ok := ownedDeletionRegistration(gitDir, filepath.Join(path, ".git")); !ok {
		return fmt.Errorf("Git worktree registration has no reciprocal identity")
	}
	if _, err := os.Lstat(filepath.Join(gitDir, "locked")); !os.IsNotExist(err) {
		return fmt.Errorf("worktree registration is locked or cannot be checked")
	}
	branch, err := storageGitOutput(ctx, path, "symbolic-ref", "HEAD")
	if err != nil || branch != "refs/heads/"+project.WorktreeInitialBranch {
		return fmt.Errorf("worktree branch changed or could not be verified")
	}
	status, err := storageGitOutput(ctx, path, "status", "--porcelain=v1", "--untracked-files=all", "--ignore-submodules=none")
	if err != nil || status != "" {
		return fmt.Errorf("worktree has local changes or its status could not be verified")
	}
	_, err = storageGitOutput(ctx, repo, "merge-base", "--is-ancestor", branch, "refs/heads/"+project.WorktreeParentBranch)
	if err != nil {
		return fmt.Errorf("worktree HEAD is not a verified ancestor of the recorded parent: %w", err)
	}
	return nil
}

func storageGitOutput(ctx context.Context, path string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-optional-locks", "--no-replace-objects", "-c", "core.fsmonitor=false", "-C", path}, args...)...)
	for _, env := range os.Environ() {
		if !strings.HasPrefix(env, "GIT_") {
			cmd.Env = append(cmd.Env, env)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1")
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

func reclaimIgnoredOutputDir(ctx context.Context, checkout *os.Root, path, dir string) error {
	device, err := deletionFilesystem(checkout)
	if err != nil {
		return err
	}
	parent := checkout
	for _, name := range strings.Split(filepath.Dir(dir), string(filepath.Separator)) {
		if name == "." {
			break
		}
		next, _, err := openStorageOutputChild(parent, name, device)
		if err != nil {
			return err
		}
		defer next.Close()
		if _, err := next.Lstat(".git"); !os.IsNotExist(err) {
			return fmt.Errorf("output path enters a nested Git checkout")
		}
		if _, err := next.Lstat("HEAD"); !os.IsNotExist(err) {
			if _, err := next.Lstat("objects"); !os.IsNotExist(err) {
				return fmt.Errorf("output path enters a possible bare Git repository")
			}
		}
		parent = next
	}
	name := filepath.Base(dir)
	tree, info, err := openStorageOutputChild(parent, name, device)
	if err != nil {
		return err
	}
	defer tree.Close()
	tracked, err := storageGitOutput(ctx, path, "ls-files", "--cached", "-z", "--", ":(literal,icase)"+dir)
	if err != nil || tracked != "" {
		return fmt.Errorf("directory contains tracked paths or its index entries could not be verified")
	}
	if _, err := storageGitOutput(ctx, path, "check-ignore", "--quiet", "--", dir+"/"); err != nil {
		return fmt.Errorf("Git does not confirm that the directory is ignored")
	}
	checkIdentity := func() error {
		current, err := checkout.Lstat(dir)
		if err != nil {
			return err
		}
		anchored, err := parent.Lstat(name)
		if err != nil || !os.SameFile(info, current) || !os.SameFile(current, anchored) {
			return fmt.Errorf("output directory was replaced during cleanup")
		}
		return nil
	}
	boundary := func(rel string, entry os.FileInfo) error {
		name := filepath.Base(rel)
		if strings.EqualFold(name, ".git") || (!entry.IsDir() && !entry.Mode().IsRegular() && entry.Mode()&os.ModeSymlink == 0) {
			return fmt.Errorf("protected Git metadata or special file at %s", rel)
		}
		if entry.IsDir() && strings.EqualFold(name, "objects") {
			if _, err := tree.Lstat(filepath.Join(filepath.Dir(rel), "HEAD")); !os.IsNotExist(err) {
				return fmt.Errorf("possible bare Git repository at %s", filepath.Dir(rel))
			}
		}
		return nil
	}
	if err := checkIdentity(); err != nil {
		return err
	}
	if err := walkDeletionTree(ctx, tree, device, "", false, boundary); err != nil {
		return err
	}
	if err := checkIdentity(); err != nil {
		return err
	}
	if err := walkDeletionTree(ctx, tree, device, "", true, boundary); err != nil {
		return fmt.Errorf("generated output cleanup incomplete: %w", err)
	}
	if err := checkIdentity(); err != nil {
		return err
	}
	if err := parent.Remove(name); err != nil {
		return err
	}
	_, err = checkout.Lstat(dir)
	if !os.IsNotExist(err) {
		return fmt.Errorf("could not verify removal of the output directory")
	}
	return nil
}

func openStorageOutputChild(parent *os.Root, name string, device deletionFilesystemID) (*os.Root, os.FileInfo, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("%s is not a plain directory", name)
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, nil, err
	}
	opened, err := child.Stat(".")
	if err == nil && !os.SameFile(opened, info) {
		err = fmt.Errorf("%s changed while opening it", name)
	}
	if err == nil {
		mount, mountErr := deletionFilesystem(child)
		err = mountErr
		if err == nil && mount != device {
			err = fmt.Errorf("%s is on a different mount", name)
		}
	}
	if err != nil {
		child.Close()
		return nil, nil, err
	}
	return child, info, nil
}
