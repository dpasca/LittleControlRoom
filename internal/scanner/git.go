package scanner

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type GitFingerprint struct {
	HeadHash     string
	RecentHashes []string
}

type GitRepoStatus struct {
	Head        string
	Upstream    string
	Dirty       bool
	HasRemote   bool
	HasUpstream bool
	Ahead       int
	Behind      int
	Branch      string
	Changes     []GitChange
	Submodules  []GitSubmoduleStatus
}

type GitSubmoduleStatus struct {
	Path        string
	Dirty       bool
	HasRemote   bool
	HasUpstream bool
	Ahead       int
	Behind      int
	Branch      string
	// Unpushed is independent of Ahead: another remote branch may contain HEAD.
	Unpushed bool
}

type GitWorktreeKind string

const (
	GitWorktreeKindNone   GitWorktreeKind = ""
	GitWorktreeKindMain   GitWorktreeKind = "main"
	GitWorktreeKindLinked GitWorktreeKind = "linked"
)

type GitWorktreeInfo struct {
	RootPath     string
	TopLevelPath string
	Kind         GitWorktreeKind
	LastActivity time.Time
	IsSubmodule  bool
}

type GitWorktree struct {
	Path           string
	Branch         string
	Head           string
	IsMain         bool
	Detached       bool
	LockedReason   string
	PrunableReason string
}

type GitChange struct {
	Path         string
	OriginalPath string
	Code         string
	Kind         GitChangeKind
	Staged       bool
	Unstaged     bool
	Untracked    bool
	IsSubmodule  bool

	SubmoduleCommitChanged bool
	SubmoduleModified      bool
	SubmoduleUntracked     bool
}

type GitChangeKind string

const (
	GitChangeModified  GitChangeKind = "modified"
	GitChangeAdded     GitChangeKind = "added"
	GitChangeDeleted   GitChangeKind = "deleted"
	GitChangeRenamed   GitChangeKind = "renamed"
	GitChangeCopied    GitChangeKind = "copied"
	GitChangeType      GitChangeKind = "type_changed"
	GitChangeUnmerged  GitChangeKind = "unmerged"
	GitChangeUntracked GitChangeKind = "untracked"
	GitChangeUnknown   GitChangeKind = "unknown"
)

func (c GitChange) ParentCommitEligible() bool {
	if !c.IsSubmodule {
		return true
	}
	switch c.Kind {
	case GitChangeAdded, GitChangeDeleted, GitChangeRenamed, GitChangeCopied, GitChangeType, GitChangeUnmerged, GitChangeUntracked:
		return true
	}
	return c.Staged || c.SubmoduleCommitChanged
}

func (c GitChange) SubmoduleWorktreeDirty() bool {
	return c.IsSubmodule && (c.SubmoduleModified || c.SubmoduleUntracked)
}

func (s GitRepoStatus) StagedChanges() []GitChange {
	out := make([]GitChange, 0, len(s.Changes))
	for _, change := range s.Changes {
		if change.Staged {
			out = append(out, change)
		}
	}
	return out
}

func (s GitRepoStatus) UnstagedChanges() []GitChange {
	out := make([]GitChange, 0, len(s.Changes))
	for _, change := range s.Changes {
		if change.Unstaged {
			out = append(out, change)
		}
	}
	return out
}

func (s GitRepoStatus) UntrackedChanges() []GitChange {
	out := make([]GitChange, 0, len(s.Changes))
	for _, change := range s.Changes {
		if change.Untracked {
			out = append(out, change)
		}
	}
	return out
}

func (s GitRepoStatus) SubmoduleDirtyCount() int {
	count := 0
	for _, submodule := range s.Submodules {
		if submodule.Dirty {
			count++
		}
	}
	return count
}

func (s GitRepoStatus) SubmoduleUnpushedCount() int {
	count := 0
	for _, submodule := range s.Submodules {
		if submodule.Unpushed {
			count++
		}
	}
	return count
}

func ReadGitFingerprint(ctx context.Context, path string) (GitFingerprint, error) {
	out, err := gitReadOnlyOutput(ctx, "-C", path, "rev-list", "--max-count=3", "HEAD")
	if err != nil {
		return GitFingerprint{}, fmt.Errorf("read git fingerprint for %s: %w", path, err)
	}

	lines := strings.Fields(strings.TrimSpace(string(out)))
	if len(lines) == 0 {
		return GitFingerprint{}, fmt.Errorf("read git fingerprint for %s: no commits", path)
	}

	return GitFingerprint{
		HeadHash:     lines[0],
		RecentHashes: lines,
	}, nil
}

func ReadGitRepoStatus(ctx context.Context, path string) (GitRepoStatus, error) {
	status, err := ReadGitCheckoutStatus(ctx, path)
	if err != nil {
		return GitRepoStatus{}, err
	}
	status.Submodules = readGitSubmoduleStatuses(ctx, path)
	return status, nil
}

func readGitStatus(ctx context.Context, path, untracked string) (GitRepoStatus, error) {
	out, err := gitReadOnlyOutput(ctx, "-C", path, "status", "--porcelain=v2", "--branch", "--untracked-files="+untracked)
	if err != nil {
		return GitRepoStatus{}, fmt.Errorf("read git repo status for %s: %w", path, err)
	}
	return parseGitRepoStatusOutput(string(out)), nil
}

// ReadGitChangeList expands untracked directories in the same status call.
// Only expose the fields that don't require remote or child checkout probes.
func ReadGitChangeList(ctx context.Context, path string) (string, []GitChange, error) {
	status, err := readGitStatus(ctx, path, "all")
	return status.Branch, status.Changes, err
}

// ReadGitCheckoutStatus reads the checkout status without probing its submodules.
func ReadGitCheckoutStatus(ctx context.Context, path string) (GitRepoStatus, error) {
	status, err := readGitStatus(ctx, path, "normal")
	if err != nil {
		return GitRepoStatus{}, err
	}
	if status.HasUpstream {
		return status, nil
	}

	remoteOut, err := gitReadOnlyOutput(ctx, "-C", path, "remote")
	if err != nil {
		return GitRepoStatus{}, fmt.Errorf("read git remotes for %s: %w", path, err)
	}
	status.HasRemote = len(strings.Fields(strings.TrimSpace(string(remoteOut)))) > 0
	return status, nil
}

func readGitSubmoduleStatuses(ctx context.Context, path string) []GitSubmoduleStatus {
	paths := readConfiguredSubmodulePaths(ctx, path)
	if len(paths) == 0 {
		return nil
	}
	out := make([]GitSubmoduleStatus, 0, len(paths))
	for _, submodulePath := range paths {
		childPath := filepath.Join(path, filepath.FromSlash(submodulePath))
		// An uninitialized submodule must not inherit its parent's Git status.
		if _, err := os.Lstat(filepath.Join(childPath, ".git")); err != nil {
			continue
		}
		status, err := ReadGitCheckoutStatus(ctx, childPath)
		if err != nil {
			continue
		}
		unpushed := status.Ahead > 0
		if status.HasRemote && (status.Ahead > 0 || !status.HasUpstream) {
			// Keep the upstream warning if publication cannot be checked. This
			// uses cached remote refs only; scanning never fetches from the network.
			if published, err := GitHeadPublished(ctx, childPath); err == nil {
				unpushed = !published
			}
		}
		out = append(out, GitSubmoduleStatus{
			Path:        submodulePath,
			Dirty:       status.Dirty,
			HasRemote:   status.HasRemote,
			HasUpstream: status.HasUpstream,
			Ahead:       status.Ahead,
			Behind:      status.Behind,
			Branch:      status.Branch,
			Unpushed:    unpushed,
		})
	}
	return out
}

// GitHeadPublished reports whether a cached remote-tracking ref contains HEAD.
// Local branches and tags do not establish that a commit has been published.
func GitHeadPublished(ctx context.Context, path string) (bool, error) {
	out, err := gitReadOnlyOutput(ctx, "-C", path, "for-each-ref", "--contains", "HEAD", "--count=1", "--format=%(refname)", "refs/remotes")
	if err != nil {
		return false, fmt.Errorf("check published HEAD for %s: %w", path, err)
	}
	return strings.TrimSpace(string(out)) != "", nil
}

func readConfiguredSubmodulePaths(ctx context.Context, path string) []string {
	gitmodulesPath := filepath.Join(path, ".gitmodules")
	if info, err := os.Stat(gitmodulesPath); err != nil || info.IsDir() {
		return nil
	}
	out, err := gitReadOnlyOutput(ctx, "-C", path, "config", "--file", ".gitmodules", "--get-regexp", `^submodule\..*\.path$`)
	if err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	var paths []string
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, " ", 2)
		if len(parts) != 2 {
			continue
		}
		submodulePath := filepath.ToSlash(filepath.Clean(filepath.FromSlash(strings.TrimSpace(parts[1]))))
		if submodulePath == "" || submodulePath == "." || strings.HasPrefix(submodulePath, "../") || strings.HasPrefix(submodulePath, "/") {
			continue
		}
		if _, ok := seen[submodulePath]; ok {
			continue
		}
		seen[submodulePath] = struct{}{}
		paths = append(paths, submodulePath)
	}
	sort.Strings(paths)
	return paths
}

func ReadGitDirty(ctx context.Context, path string) (bool, error) {
	status, err := ReadGitRepoStatus(ctx, path)
	if err != nil {
		return false, err
	}
	return status.Dirty, nil
}

func ReadGitWorktreeInfo(ctx context.Context, path string) (GitWorktreeInfo, error) {
	lines, err := readGitLines(ctx, path, "rev-parse", "--show-toplevel", "--path-format=absolute", "--git-common-dir", "--absolute-git-dir", "--show-superproject-working-tree")
	if err != nil {
		if fallback, fallbackErr := readGitWorktreeInfoFromGitFile(path); fallbackErr == nil {
			return fallback, nil
		}
		return GitWorktreeInfo{}, fmt.Errorf("read git worktree info for %s: %w", path, err)
	}
	if len(lines) < 3 {
		if fallback, fallbackErr := readGitWorktreeInfoFromGitFile(path); fallbackErr == nil {
			return fallback, nil
		}
		return GitWorktreeInfo{}, fmt.Errorf("read git worktree info for %s: expected 3 lines, got %d", path, len(lines))
	}

	topLevel := filepath.Clean(strings.TrimSpace(lines[0]))
	commonDir := filepath.Clean(strings.TrimSpace(lines[1]))
	gitDir := filepath.Clean(strings.TrimSpace(lines[2]))
	if topLevel == "" || commonDir == "" {
		return GitWorktreeInfo{}, fmt.Errorf("read git worktree info for %s: missing paths", path)
	}

	rootPath := filepath.Dir(commonDir)
	kind := GitWorktreeKindLinked
	if gitDir == commonDir || rootPath == topLevel {
		kind = GitWorktreeKindMain
		rootPath = topLevel
	}
	lastActivity := time.Time{}
	if kind == GitWorktreeKindLinked {
		lastActivity = readGitWorktreeActivity(topLevel, gitDir)
	}
	return GitWorktreeInfo{
		RootPath:     rootPath,
		TopLevelPath: topLevel,
		Kind:         kind,
		LastActivity: lastActivity,
		IsSubmodule:  len(lines) > 3 || isSubmoduleGitDir(commonDir),
	}, nil
}

// A submodule's linked worktrees (including retained merge checkouts) may have
// no superproject working tree. Their common Git directory still identifies
// the owning repository, even after its checkout has disappeared.
func isSubmoduleGitDir(commonDir string) bool {
	for parent := filepath.Dir(commonDir); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
		if filepath.Base(parent) != ".git" {
			continue
		}
		rel, err := filepath.Rel(parent, commonDir)
		if err != nil {
			return false
		}
		parts := strings.Split(rel, string(filepath.Separator))
		return (len(parts) >= 2 && parts[0] == "modules") ||
			(len(parts) >= 4 && parts[0] == "worktrees" && parts[2] == "modules")
	}
	return false
}

// readGitWorktreeActivity uses checkout-local metadata so commits, switches,
// staging, and checkout creation count even without a session at this cwd.
// Shared refs and the admin gitdir back-pointer are excluded: unrelated work
// and read-only Git commands can update them. Our status reads disable optional
// index refreshes with GIT_OPTIONAL_LOCKS=0.
func readGitWorktreeActivity(topLevel, gitDir string) time.Time {
	lastActivity := time.Time{}
	for i, path := range []string{
		filepath.Join(topLevel, ".git"),
		filepath.Join(gitDir, "HEAD"),
		filepath.Join(gitDir, "index"),
		filepath.Join(gitDir, "logs", "HEAD"),
	} {
		info, err := os.Stat(path)
		if i >= 2 && os.IsNotExist(err) {
			continue // Unborn checkouts or disabled/expired reflogs.
		}
		if err != nil || !info.Mode().IsRegular() {
			return time.Time{}
		}
		if modifiedAt := info.ModTime().UTC().Truncate(time.Second); modifiedAt.After(lastActivity) {
			lastActivity = modifiedAt
		}
	}
	return lastActivity
}

func readGitWorktreeInfoFromGitFile(path string) (GitWorktreeInfo, error) {
	gitPath := filepath.Join(path, ".git")
	info, err := os.Stat(gitPath)
	if err != nil {
		return GitWorktreeInfo{}, err
	}
	if info.IsDir() {
		return GitWorktreeInfo{}, fmt.Errorf("%s is a directory", gitPath)
	}

	content, err := os.ReadFile(gitPath)
	if err != nil {
		return GitWorktreeInfo{}, err
	}
	line := strings.TrimSpace(string(content))
	const prefix = "gitdir:"
	if !strings.HasPrefix(line, prefix) {
		return GitWorktreeInfo{}, fmt.Errorf("%s does not contain a gitdir pointer", gitPath)
	}

	gitDir := strings.TrimSpace(strings.TrimPrefix(line, prefix))
	if gitDir == "" {
		return GitWorktreeInfo{}, fmt.Errorf("%s contains an empty gitdir pointer", gitPath)
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(path, gitDir)
	}
	gitDir = filepath.Clean(gitDir)
	worktreesDir := filepath.Dir(gitDir)
	commonDir := filepath.Dir(worktreesDir)
	if filepath.Base(worktreesDir) != "worktrees" || filepath.Base(commonDir) != ".git" {
		return GitWorktreeInfo{}, fmt.Errorf("%s does not point at a linked worktree admin dir", gitPath)
	}

	rootPath := filepath.Clean(filepath.Dir(commonDir))
	if rootPath == "" || rootPath == "." {
		return GitWorktreeInfo{}, fmt.Errorf("%s resolves to an empty worktree root", gitPath)
	}
	return GitWorktreeInfo{
		RootPath:     rootPath,
		TopLevelPath: filepath.Clean(path),
		Kind:         GitWorktreeKindLinked,
	}, nil
}

func ListGitWorktrees(ctx context.Context, path string) ([]GitWorktree, error) {
	out, err := gitReadOnlyOutput(ctx, "-C", path, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, fmt.Errorf("list git worktrees for %s: %w", path, err)
	}
	worktrees := parseGitWorktreeListOutput(string(out))
	if len(worktrees) == 0 {
		if info, infoErr := ReadGitWorktreeInfo(ctx, path); infoErr == nil && strings.TrimSpace(info.RootPath) != "" {
			return []GitWorktree{{
				Path:   info.RootPath,
				IsMain: true,
			}}, nil
		}
	}
	return worktrees, nil
}

func ReadGitRemoteDefaultBranch(ctx context.Context, path string) (string, error) {
	branch, err := readGitSingleLine(ctx, path, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return "", fmt.Errorf("read git remote default branch for %s: %w", path, err)
	}
	branch = strings.TrimSpace(strings.TrimPrefix(branch, "origin/"))
	if branch == "" {
		return "", fmt.Errorf("read git remote default branch for %s: origin/HEAD is empty", path)
	}
	return branch, nil
}

func readGitSingleLine(ctx context.Context, path string, args ...string) (string, error) {
	lines, err := readGitLines(ctx, path, args...)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(strings.Join(lines, "\n")), nil
}

func readGitLines(ctx context.Context, path string, args ...string) ([]string, error) {
	fullArgs := append([]string{"-C", path}, args...)
	out, err := gitReadOnlyOutput(ctx, fullArgs...)
	if err != nil {
		return nil, err
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return nil, nil
	}
	lines := strings.Split(raw, "\n")
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	return lines, nil
}

// Direct callers (including worktree checks) may have no deadline. Keep
// tighter budgets from the scanner or a project brief.
const gitReadTimeout = 15 * time.Second

func gitReadOnlyOutput(parent context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(parent, gitReadTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = gitReadOnlyEnv(os.Environ())
	// A helper can outlive Git while holding its output pipes open.
	cmd.WaitDelay = time.Second
	out, err := runGitRead(cmd)
	if err != nil && ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err == nil {
		return out, nil
	}
	exitErr, ok := err.(*exec.ExitError)
	if !ok {
		return out, err
	}
	stderr := strings.TrimSpace(string(exitErr.Stderr))
	if stderr == "" {
		return out, err
	}
	return out, fmt.Errorf("%w: %s", err, stderr)
}

func gitReadOnlyEnv(env []string) []string {
	out := make([]string, 0, len(env)+1)
	replaced := false
	for _, entry := range env {
		if strings.HasPrefix(entry, "GIT_OPTIONAL_LOCKS=") {
			if !replaced {
				out = append(out, "GIT_OPTIONAL_LOCKS=0")
				replaced = true
			}
			continue
		}
		out = append(out, entry)
	}
	if !replaced {
		out = append(out, "GIT_OPTIONAL_LOCKS=0")
	}
	return out
}

func parseGitWorktreeListOutput(out string) []GitWorktree {
	blocks := strings.Split(strings.TrimSpace(out), "\n\n")
	worktrees := make([]GitWorktree, 0, len(blocks))
	for index, block := range blocks {
		block = strings.TrimSpace(block)
		if block == "" {
			continue
		}
		entry := GitWorktree{IsMain: index == 0}
		for _, line := range strings.Split(block, "\n") {
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "worktree "):
				entry.Path = filepath.Clean(strings.TrimSpace(strings.TrimPrefix(line, "worktree ")))
			case strings.HasPrefix(line, "HEAD "):
				entry.Head = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
			case strings.HasPrefix(line, "branch "):
				entry.Branch = strings.TrimSpace(strings.TrimPrefix(line, "branch refs/heads/"))
			case line == "detached":
				entry.Detached = true
			case strings.HasPrefix(line, "locked"):
				entry.LockedReason = strings.TrimSpace(strings.TrimPrefix(line, "locked"))
			case strings.HasPrefix(line, "prunable"):
				entry.PrunableReason = strings.TrimSpace(strings.TrimPrefix(line, "prunable"))
			}
		}
		if entry.Path == "" {
			continue
		}
		worktrees = append(worktrees, entry)
	}
	return worktrees
}

func parseGitRepoStatusOutput(out string) GitRepoStatus {
	status := GitRepoStatus{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "# ") {
			switch {
			case strings.HasPrefix(line, "# branch.oid "):
				status.Head = strings.TrimPrefix(line, "# branch.oid ")
			case strings.HasPrefix(line, "# branch.head "):
				status.Branch = strings.TrimSpace(strings.TrimPrefix(line, "# branch.head "))
			case strings.HasPrefix(line, "# branch.upstream "):
				status.Upstream = strings.TrimPrefix(line, "# branch.upstream ")
				status.HasUpstream = true
				status.HasRemote = true
			case strings.HasPrefix(line, "# branch.ab "):
				var ahead, behind int
				if _, err := fmt.Sscanf(line, "# branch.ab +%d -%d", &ahead, &behind); err == nil {
					status.Ahead = ahead
					status.Behind = behind
				}
			}
			continue
		}
		change, ok := parseGitChangeLine(line)
		if !ok {
			continue
		}
		status.Dirty = true
		status.Changes = append(status.Changes, change)
	}
	return status
}

func parseGitChangeLine(line string) (GitChange, bool) {
	switch {
	case strings.HasPrefix(line, "? "):
		path := strings.TrimSpace(strings.TrimPrefix(line, "? "))
		if path == "" {
			return GitChange{}, false
		}
		return GitChange{
			Path:      path,
			Code:      "??",
			Kind:      GitChangeUntracked,
			Untracked: true,
			Unstaged:  true,
		}, true
	case strings.HasPrefix(line, "1 "):
		return parseOrdinaryGitChange(line)
	case strings.HasPrefix(line, "2 "):
		return parseRenamedGitChange(line)
	case strings.HasPrefix(line, "u "):
		return parseUnmergedGitChange(line)
	default:
		return GitChange{}, false
	}
}

func parseOrdinaryGitChange(line string) (GitChange, bool) {
	fields := strings.Fields(line)
	if len(fields) < 9 {
		return GitChange{}, false
	}
	return buildGitChange(fields[1], fields[2], fields[8], "", false), true
}

func parseRenamedGitChange(line string) (GitChange, bool) {
	parts := strings.SplitN(line, "\t", 2)
	if len(parts) != 2 {
		return GitChange{}, false
	}
	header := strings.Fields(parts[0])
	if len(header) < 9 {
		return GitChange{}, false
	}
	target := strings.TrimSpace(parts[1])
	if target == "" {
		return GitChange{}, false
	}
	return buildGitChange(header[1], header[2], target, header[len(header)-1], true), true
}

func parseUnmergedGitChange(line string) (GitChange, bool) {
	fields := strings.Fields(line)
	if len(fields) < 11 {
		return GitChange{}, false
	}
	change := buildGitChange(fields[1], fields[2], fields[10], "", false)
	change.Kind = GitChangeUnmerged
	change.Code = strings.ToUpper(fields[1])
	change.Staged = true
	change.Unstaged = true
	return change, true
}

func buildGitChange(xy, submoduleState, path, originalPath string, renamed bool) GitChange {
	indexCode, worktreeCode := splitXY(xy)
	kind := gitChangeKind(indexCode, worktreeCode, renamed)
	isSubmodule, commitChanged, modified, untracked := parseGitSubmoduleState(submoduleState)
	change := GitChange{
		Path:         path,
		OriginalPath: originalPath,
		Code:         gitChangeCode(indexCode, worktreeCode),
		Kind:         kind,
		IsSubmodule:  isSubmodule,

		SubmoduleCommitChanged: commitChanged,
		SubmoduleModified:      modified,
		SubmoduleUntracked:     untracked,
	}
	if kind == GitChangeUntracked {
		change.Untracked = true
		change.Unstaged = true
		return change
	}
	change.Staged = indexCode != '.'
	change.Unstaged = worktreeCode != '.'
	return change
}

func parseGitSubmoduleState(token string) (bool, bool, bool, bool) {
	if len(token) != 4 || token[0] != 'S' {
		return false, false, false, false
	}
	return true, token[1] == 'C', token[2] == 'M', token[3] == 'U'
}

func splitXY(xy string) (byte, byte) {
	if len(xy) < 2 {
		return '.', '.'
	}
	return xy[0], xy[1]
}

func gitChangeKind(indexCode, worktreeCode byte, renamed bool) GitChangeKind {
	switch {
	case renamed || indexCode == 'R' || worktreeCode == 'R':
		return GitChangeRenamed
	case indexCode == 'C' || worktreeCode == 'C':
		return GitChangeCopied
	case indexCode == 'A' || worktreeCode == 'A':
		return GitChangeAdded
	case indexCode == 'D' || worktreeCode == 'D':
		return GitChangeDeleted
	case indexCode == 'T' || worktreeCode == 'T':
		return GitChangeType
	case indexCode == 'U' || worktreeCode == 'U':
		return GitChangeUnmerged
	case indexCode == '?' || worktreeCode == '?':
		return GitChangeUntracked
	case indexCode == 'M' || worktreeCode == 'M':
		return GitChangeModified
	default:
		return GitChangeUnknown
	}
}

func gitChangeCode(indexCode, worktreeCode byte) string {
	if indexCode == '?' && worktreeCode == '?' {
		return "??"
	}
	if indexCode == '.' {
		return string([]byte{worktreeCode})
	}
	if worktreeCode == '.' {
		return string([]byte{indexCode})
	}
	return string([]byte{indexCode, worktreeCode})
}
