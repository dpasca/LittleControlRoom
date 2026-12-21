package codexapp

import (
	"errors"
	"testing"
)

func TestPromptDeliveryKeepsProviderThatOpenedBeforeLaunch(t *testing.T) {
	director := &fakeSession{projectPath: "/project", snapshot: Snapshot{
		Provider: ProviderClaudeCode, ThreadID: "director", Started: true,
	}}
	created := 0
	manager := NewManagerWithFactory(func(LaunchRequest, func()) (Session, error) {
		created++
		return director, nil
	})
	if _, _, err := manager.Open(LaunchRequest{ProjectPath: "/project", Provider: ProviderClaudeCode}); err != nil {
		t.Fatal(err)
	}
	_, _, err := manager.Open(LaunchRequest{
		ProjectPath: "/project", Provider: ProviderCodex, ForceNew: true, KeepExistingProvider: true, Prompt: "Review the project.",
	})
	if !errors.Is(err, ErrSessionChanged) || director.closed || created != 1 {
		t.Fatalf("delivery changed the director: error=%v closed=%t created=%d", err, director.closed, created)
	}
}

func TestCurrentSessionDeliveryDoesNotLaunchOrReplace(t *testing.T) {
	for _, tc := range []struct {
		name     string
		snapshot *Snapshot
	}{
		{"missing", nil},
		{"replaced", &Snapshot{Provider: ProviderCodex, ThreadID: "replacement", Started: true}},
		{"closed", &Snapshot{Provider: ProviderCodex, ThreadID: "expected", Started: true, Closed: true}},
		{"provider changed", &Snapshot{Provider: ProviderClaudeCode, ThreadID: "expected", Started: true}},
		{"matching", &Snapshot{Provider: ProviderCodex, ThreadID: "expected", Started: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			created := 0
			live := &fakeSession{projectPath: "/project"}
			if tc.snapshot != nil {
				live.snapshot = *tc.snapshot
			}
			manager := NewManagerWithFactory(func(LaunchRequest, func()) (Session, error) { created++; return live, nil })
			if tc.snapshot != nil {
				if _, _, err := manager.Open(LaunchRequest{ProjectPath: "/project", Provider: tc.snapshot.Provider}); err != nil {
					t.Fatal(err)
				}
			}
			before := created
			_, _, err := manager.Open(LaunchRequest{ProjectPath: "/project", Provider: ProviderCodex, ResumeID: "expected", RequireResumeID: true, RequireLiveSession: true, Prompt: "Checkpoint"})
			matching := tc.name == "matching"
			if matching && err != nil {
				t.Fatal(err)
			}
			if !matching && !errors.Is(err, ErrCurrentSessionUnavailable) {
				t.Fatalf("error=%v", err)
			}
			if created != before || live.closed || (len(live.submitted) != 0 && !matching) {
				t.Fatalf("delivery changed a conversation: created=%d closed=%v submitted=%v", created, live.closed, live.submitted)
			}
			if matching && len(live.submitted) != 1 {
				t.Fatal("matching current session did not receive the message")
			}
		})
	}
}

type managerResumeSession struct{ *fakeSession }

func (s managerResumeSession) SubmitInput(input Submission) error {
	unlock, err := beginManagedSubmission(nil, input)
	if err != nil {
		return err
	}
	defer unlock()
	return s.fakeSession.SubmitInput(input)
}
func TestExactIdleColdWake(t *testing.T) {
	for _, tc := range []string{"resume", "revoked", "stop during resume", "replaced", "busy", "other provider", "missing"} {
		t.Run(tc, func(t *testing.T) {
			session := managerResumeSession{&fakeSession{projectPath: "/manager", snapshot: Snapshot{Provider: ProviderClaudeCode, ThreadID: "approved", Started: true}}}
			checks, opens := 0, 0
			manager := NewManagerWithFactory(func(req LaunchRequest, _ func()) (Session, error) {
				opens++
				if !launchRequestInitialInput(req).Empty() || req.ResumeID != "approved" || !req.RequireResumeID || req.ForceNew {
					t.Fatal("unsafe initial request")
				}
				switch tc {
				case "replaced":
					session.snapshot.ThreadID = "other"
				case "busy":
					session.snapshot.BusyExternal = true
				case "other provider":
					session.snapshot.Provider = ProviderCodex
				case "missing":
					return nil, ErrSessionChanged
				}
				return session, nil
			})
			req := LaunchRequest{ProjectPath: "/manager", Provider: ProviderClaudeCode, ResumeID: "approved", RequireResumeID: true, RequireLiveIdle: true, RequireExactIdleThread: true, Prompt: "Read status", SubmissionCheck: func() error {
				checks++
				if tc == "revoked" || tc == "stop during resume" && checks > 1 {
					return errors.New("stopped")
				}
				return nil
			}}
			_, _, err := manager.Open(req)
			if tc == "resume" {
				if err != nil || checks != 2 || len(session.submitted) != 1 || session.submitted[0] != "Read status" {
					t.Fatalf("checks %d submitted %v error %v", checks, session.submitted, err)
				}
			} else if err == nil || len(session.submitted) != 0 || (tc == "revoked" && opens > 0) || opens > 1 {
				t.Fatalf("opens %d submitted %v err %v", opens, session.submitted, err)
			}
		})
	}
}
