package codexapp

import (
	"errors"
	"strings"
	"testing"
)

// Drive the real Claude stream state machine and submission path, without
// launching a CLI. The watch has no completion receipt during the entire test.
func TestClaudeOwnerAnswerDuringBackgroundCommand(t *testing.T) {
	for _, tc := range []string{"deliver", "parent woke", "card closed", "replacement", "model pending", "no live stream"} {
		t.Run(tc, func(t *testing.T) {
			s, stdin := managedClaudeTestSession()
			s.sessionID = "director"
			s.projectPath = t.TempDir()
			s.dataDir = t.TempDir()
			opens := 0
			m := NewManagerWithFactory(func(LaunchRequest, func()) (Session, error) { opens++; return s, nil })
			if _, _, err := m.Open(LaunchRequest{ProjectPath: s.projectPath, Provider: ProviderClaudeCode}); err != nil {
				t.Fatal(err)
			}
			s.handleClaudeStdoutLine(`{"type":"system","subtype":"task_started","task_id":"watch","task_type":"local_bash","is_backgrounded":true}`)
			checks := 0
			closed := errors.New("card already closed")
			req := LaunchRequest{
				ProjectPath: s.projectPath, Provider: ProviderClaudeCode, ResumeID: "director", Prompt: "Owner review saved. Read owner_card card_example.",
				RequireLiveSession: true, RequireResumeID: true, RequireLiveIdle: true, RequireExactIdleThread: true,
				BackgroundOwnerAnswer: true, SubmissionCheck: func() error {
					checks++
					if checks == 2 {
						switch tc {
						case "parent woke":
							s.handleClaudeStdoutLine(`{"type":"system","subtype":"session_state_changed","state":"running"}`)
						case "card closed":
							return closed
						}
					}
					return nil
				},
			}
			if _, _, err := m.Open(req); !errors.Is(err, ErrCurrentSessionUnavailable) || len(stdin.writes) != 0 {
				t.Fatal("steered running parent", err)
			}
			for _, line := range []string{
				`{"type":"assistant","message":{"id":"done","content":[{"type":"text","text":"Watching"}],"stop_reason":"end_turn"}}`,
				`{"type":"result","subtype":"success","user_message_uuid":"first"}`,
				`{"type":"command_lifecycle","command_uuid":"first","state":"completed"}`,
				`{"type":"system","subtype":"session_state_changed","state":"idle"}`,
			} {
				s.handleClaudeStdoutLine(line)
			}
			if !CanWakeClaudeParent(s.StateSnapshot(), req.ResumeID) {
				t.Fatal("idle parent missed")
			}
			strict := req
			strict.BackgroundOwnerAnswer = false
			if _, _, err := m.Open(strict); !errors.Is(err, ErrCurrentSessionUnavailable) {
				t.Fatal("unrelated idle gate changed", err)
			}
			switch tc {
			case "replacement":
				req.ResumeID = "different"
			case "model pending":
				s.pendingModel = "new"
			case "no live stream":
				s.stdin = nil
			}
			_, reused, err := m.Open(req)
			if len(s.savedInputs) != 0 {
				t.Fatal("owner wake was converted to a resendable manual draft")
			}
			if opens != 1 {
				t.Fatal("launched a different session")
			}
			if tc != "deliver" {
				if err == nil || len(stdin.writes) != 0 {
					t.Fatal("unsafe submission", tc, err)
				}
				if tc == "card closed" && !errors.Is(err, closed) {
					t.Fatal("lost final validation", err)
				}
				return
			}
			if err != nil || !reused || checks != 2 || len(stdin.writes) != 1 || !strings.Contains(stdin.writes[0], "card_example") || stdin.closed || s.runningBackgroundTaskCountLocked() != 1 || s.pendingSubmissions != 1 {
				t.Fatalf("answer failed while watch running: %v checks=%d writes=%d", err, checks, len(stdin.writes))
			}
			if _, _, err = m.Open(req); !errors.Is(err, ErrCurrentSessionUnavailable) || len(stdin.writes) != 1 {
				t.Fatal("accepted a second wake while parent busy", err)
			}
		})
	}
}
