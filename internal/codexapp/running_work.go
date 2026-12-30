package codexapp

func (m *Manager) managedSessions() []Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	sessions := make([]Session, 0, len(m.sessions)+len(m.parallelSessions))
	for _, session := range m.sessions {
		sessions = append(sessions, session)
	}
	for _, session := range m.parallelSessions {
		sessions = append(sessions, session)
	}
	return sessions
}

// RunningWork counts live turns (including agent-task workers) and provider
// jobs without reading transcripts, refreshing usage or consulting task rows.
// The manager lock must be released before taking any session lock.
func (m *Manager) RunningWork() (turns, jobs int) {
	for _, session := range m.managedSessions() {
		turn, background := runningWork(session)
		if turn {
			turns++
		}
		jobs += background
	}
	return turns, jobs
}

func runningWork(session Session) (bool, int) {
	switch s := session.(type) {
	case *appServerSession:
		s.mu.Lock()
		defer s.mu.Unlock()
		// A quiet command can outlast the stall timer or still be draining
		// when the turn ends. Its own completion clears the active item.
		working := s.compacting || (s.busy && (!s.stalled || len(s.activeItems) > 0))
		return !s.closed && !s.busyExternal && s.pendingApproval == nil && s.pendingToolInput == nil &&
			s.pendingElicitation == nil && working, 0
	case *claudeCodeSession:
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed || s.busyExternal || s.externalTurnActive || s.readOnlySubagent {
			return false, 0
		}
		// The parent can finish or ask for input while background jobs continue.
		turn := s.compacting || (s.busy && !s.parentAwaitingBackgroundTasksLocked() && s.phaseLocked() == SessionPhaseRunning)
		return turn && s.pendingApproval == nil && s.pendingToolInput == nil, s.runningBackgroundTaskCountLocked()
	case *openCodeSession:
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.phaseLocked() == SessionPhaseRunning && s.pendingApproval == nil && s.pendingToolInput == nil, 0
	case *lcagentSession:
		s.mu.Lock()
		defer s.mu.Unlock()
		return !s.closed && s.busy && s.pendingApproval == nil && s.pendingToolInput == nil, 0
	default:
		return false, 0
	}
}
