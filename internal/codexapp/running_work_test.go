package codexapp

import "testing"

func TestRunningWorkUsesLiveSessionsIncludingWorkers(t *testing.T) {
	claude := &claudeCodeSession{busy: true, managedStream: true, streamState: "idle",
		backgroundTasks: map[string]BackgroundTaskSnapshot{
			"command": {Status: "running"},
			"old":     {Status: "unresolved"},
		}}
	m := &Manager{
		sessions: map[string]Session{
			"idle":       &appServerSession{started: true},
			"worker":     &appServerSession{busy: true},
			"background": claude,
			"open":       &openCodeSession{busy: true},
		},
		parallelSessions: map[string]Session{"parallel": &lcagentSession{busy: true}},
	}
	check := func(wantTurns, wantJobs int) {
		t.Helper()
		if turns, jobs := m.RunningWork(); turns != wantTurns || jobs != wantJobs {
			t.Fatalf("got %d turns, %d jobs, want %d, %d", turns, jobs, wantTurns, wantJobs)
		}
	}
	check(3, 1)
	claude.streamState = "running"
	check(4, 1)
	claude.pendingApproval = &ApprovalRequest{}
	check(3, 1)
	delete(m.sessions, "worker")
	delete(m.sessions, "open")
	clear(m.parallelSessions)
	check(0, 1)
	delete(claude.backgroundTasks, "command")
	claude.pendingApproval = nil
	claude.streamState = "idle"
	check(0, 0)
}

func TestRunningWorkKeepsQuietCommandUntilCompletion(t *testing.T) {
	s := &appServerSession{started: true}
	s.markItemActiveLocked("turn", "command")
	s.stalled = true
	if working, _ := runningWork(s); !working {
		t.Fatal("quiet command lost protection while still running")
	}
	s.markItemCompletedLocked("command")
	s.clearBusyLocked("turn")
	if working, _ := runningWork(s); working {
		t.Fatal("completed command still counted")
	}
}

func TestRunningWorkExcludesIdleExternalAndWaitingSessions(t *testing.T) {
	for _, s := range []Session{
		&appServerSession{busy: true, closed: true},
		&appServerSession{busy: true, busyExternal: true},
		&appServerSession{busy: true, pendingApproval: &ApprovalRequest{}},
		&appServerSession{busy: true, pendingElicitation: &ElicitationRequest{}},
		&appServerSession{busy: true, pendingToolInput: &ToolInputRequest{}},
		&appServerSession{busy: true, stalled: true},
		&claudeCodeSession{started: true, managedStream: true, streamState: "idle"},
		&claudeCodeSession{busy: true, pendingSubmissions: 1, externalTurnActive: true},
		&claudeCodeSession{closed: true, backgroundTasks: map[string]BackgroundTaskSnapshot{"old": {Status: "running"}}},
		&openCodeSession{busy: true, busyExternal: true},
		&lcagentSession{busy: true, pendingToolInput: &ToolInputRequest{}},
	} {
		if turn, jobs := runningWork(s); turn || jobs != 0 {
			t.Errorf("%T incorrectly counted as working", s)
		}
	}
}
