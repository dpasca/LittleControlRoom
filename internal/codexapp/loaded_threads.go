package codexapp

import (
	"sort"
	"strings"
)

// LoadedThreadIDs returns every Codex thread held by an LCR-managed app-server
// session. Callers should use it from background work because taking a complete
// manager snapshot may wait for a session lock.
func LoadedThreadIDs(manager *Manager) []string {
	return LoadedSessionIDs(manager, ProviderCodex)
}

// LoadedSessionIDs includes foreground and parallel sessions; call off the UI path.
func LoadedSessionIDs(manager *Manager, provider Provider) []string {
	if manager == nil {
		return nil
	}
	manager.mu.Lock()
	sessions := make([]Session, 0, len(manager.sessions)+len(manager.parallelSessions))
	for _, session := range manager.sessions {
		sessions = append(sessions, session)
	}
	for _, session := range manager.parallelSessions {
		sessions = append(sessions, session)
	}
	manager.mu.Unlock()
	set := make(map[string]struct{})
	for _, session := range sessions {
		snapshot := sessionStateSnapshot(session)
		if snapshot.Provider.Normalized() != provider.Normalized() || snapshot.Closed {
			continue
		}
		if threadID := strings.TrimSpace(snapshot.ThreadID); threadID != "" {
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
