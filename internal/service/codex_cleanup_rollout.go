package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"lcroom/internal/codexstate"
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
	info, err := os.Lstat(path)
	if err != nil {
		return CodexCleanupRolloutFile{}, fmt.Errorf("inspect thread rollout: %w", err)
	}
	if !info.Mode().IsRegular() {
		return CodexCleanupRolloutFile{}, fmt.Errorf("thread rollout is not a regular file")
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
		Size:     info.Size(),
		ModTime:  info.ModTime(),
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
