package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"lcroom/internal/codexstate"

	"golang.org/x/sys/unix"
)

type codexCleanupRolloutScope struct {
	home     string
	roots    [2]string
	resolved [2]string
	parents  map[string]codexCleanupRolloutParent
}

type codexCleanupRolloutParent struct {
	path string
	info os.FileInfo
}

type codexCleanupRolloutVersion struct {
	device, inode uint64
	size          int64
	modified      unix.Timespec
	changed       unix.Timespec
}

func readCodexCleanupRolloutVersion(path string) (codexCleanupRolloutVersion, error) {
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		return codexCleanupRolloutVersion{}, err
	}
	if stat.Mode&unix.S_IFMT != unix.S_IFREG {
		return codexCleanupRolloutVersion{}, fmt.Errorf("thread rollout is not a regular file")
	}
	return codexCleanupRolloutVersion{uint64(stat.Dev), stat.Ino, stat.Size, stat.Mtim, stat.Ctim}, nil
}

func newCodexCleanupRolloutScope(home string, cacheParents bool) codexCleanupRolloutScope {
	scope := codexCleanupRolloutScope{home: normalizeCleanupPath(codexstate.ResolveHomeRoot(home))}
	for index, name := range [...]string{"sessions", "archived_sessions"} {
		root := filepath.Join(scope.home, name)
		scope.roots[index] = root
		scope.resolved[index], _ = filepath.EvalSymlinks(root)
	}
	if cacheParents {
		scope.parents = make(map[string]codexCleanupRolloutParent)
	}
	return scope
}

func (s codexCleanupRolloutScope) inspect(threadID, path string) (CodexCleanupRolloutFile, error) {
	path = normalizeCleanupPath(codexstate.NormalizeRolloutPath(s.home, path))
	if s.home == "" || !filepath.IsAbs(path) {
		return CodexCleanupRolloutFile{}, fmt.Errorf("thread rollout path is unavailable")
	}
	if !insideCodexRolloutRoots(path, s.roots) {
		return CodexCleanupRolloutFile{}, fmt.Errorf("thread rollout is outside Codex session storage")
	}
	version, err := readCodexCleanupRolloutVersion(path)
	if err != nil {
		return CodexCleanupRolloutFile{}, fmt.Errorf("inspect thread rollout: %w", err)
	}
	canonicalPath, err := s.resolve(path)
	if err != nil {
		return CodexCleanupRolloutFile{}, fmt.Errorf("resolve thread rollout path: %w", err)
	}
	if !insideCodexRolloutRoots(canonicalPath, s.resolved) {
		return CodexCleanupRolloutFile{}, fmt.Errorf("resolved thread rollout is outside Codex session storage")
	}
	return CodexCleanupRolloutFile{
		ThreadID: strings.TrimSpace(threadID),
		Path:     path,
		Size:     version.size,
		ModTime:  time.Unix(version.modified.Unix()),
		version:  version,
	}, nil
}

func (s codexCleanupRolloutScope) resolve(path string) (string, error) {
	if s.parents == nil {
		// The final deletion boundary always resolves the live path.
		return filepath.EvalSymlinks(path)
	}
	parent := filepath.Dir(path)
	info, err := os.Stat(parent)
	if err != nil {
		return "", err
	}
	saved, exists := s.parents[parent]
	if !exists || !os.SameFile(saved.info, info) {
		resolved, err := filepath.EvalSymlinks(parent)
		if err != nil {
			return "", err
		}
		saved = codexCleanupRolloutParent{path: resolved, info: info}
		s.parents[parent] = saved
	}
	return filepath.Join(saved.path, filepath.Base(path)), nil
}

func insideCodexRolloutRoots(path string, roots [2]string) bool {
	for _, root := range roots {
		if root != "" && strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
