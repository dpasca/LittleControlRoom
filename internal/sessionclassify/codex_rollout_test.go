package sessionclassify

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"lcroom/internal/control"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/store"
)

const rolloutPrompt = `{"type":"event_msg","payload":{"type":"user_message","message":"Review the update."}}` + "\n"

func writeCompressedRollout(t *testing.T, path, body string) {
	t.Helper()
	encoder, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer encoder.Close()
	if err := os.WriteFile(path+".zst", encoder.EncodeAll([]byte(body), nil), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCompressedCodexSnapshotMatchesPlainRollout(t *testing.T) {
	padding := `{"type":"tool","text":"` + strings.Repeat("x", codexTailBytes+75) + `"}` + "\n"
	end := `{"timestamp":"2026-03-05T09:04:12Z","type":"event_msg","payload":{"type":"task_complete"}}` + "\n"
	for _, tc := range []struct{ name, body string }{
		{"small", rolloutPrompt + end},
		{"tail", padding + padding + rolloutPrompt + end},
		{"head", rolloutPrompt + padding + end},
		{"between windows", padding + rolloutPrompt + padding + end},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			path := filepath.Join(t.TempDir(), "rollout.jsonl")
			request := model.SessionClassification{SessionFile: path, SessionFormat: "modern"}
			session := model.SessionEvidence{SessionFile: path, Format: "modern"}
			if err := os.WriteFile(path, []byte(tc.body), 0o600); err != nil {
				t.Fatal(err)
			}
			want, err := ExtractSnapshot(ctx, request, session, GitStatusSnapshot{})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			writeCompressedRollout(t, path, tc.body)
			got, err := ExtractSnapshot(ctx, request, session, GitStatusSnapshot{})
			if err != nil || !reflect.DeepEqual(got, want) || !got.LatestTurnCompleted {
				t.Fatalf("compressed snapshot = %+v, %v, want %+v", got, err, want)
			}
			if err := RecoverSessionTurnStateContext(ctx, &session); err != nil || !session.LatestTurnCompleted {
				t.Fatalf("turn recovery: %+v, %v", session, err)
			}
			if _, err := ExtractPreview(ctx, session); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unexpected plain file after reading archive: %v", err)
			}
		})
	}
}

func TestCodexRolloutPrefersPlainAndReportsCorruption(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path+".zst", []byte("corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readCodexTailLines(t.Context(), path); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("corrupt archive error = %v", err)
	}
	if err := os.WriteFile(path, []byte(rolloutPrompt), 0o600); err != nil {
		t.Fatal(err)
	}
	if lines, err := readCodexTailLines(t.Context(), path); err != nil || len(lines) != 1 {
		t.Fatalf("plain rollout: %v, %v", lines, err)
	}
}

func TestCodexRolloutCancellation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	writeCompressedRollout(t, path, rolloutPrompt)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := openCodexRollout(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	cancel()
	if _, err := stream.Read(make([]byte, 32)); !errors.Is(err, context.Canceled) {
		t.Fatalf("read after cancellation = %v", err)
	}
}

func TestQueueProjectWithControlOperationAndArchivedRollout(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	path := filepath.Join(root, "rollout.jsonl")
	st, err := store.Open(filepath.Join(root, "test.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	state := model.ProjectState{
		Path: root, Name: "test", Status: model.StatusActive, UpdatedAt: now, LastActivity: now,
		Sessions: []model.SessionEvidence{{
			ProjectPath: root, SessionID: "test-session", Format: "modern", SessionFile: path,
			LastEventAt: now, SnapshotHash: "stale",
		}},
	}
	if err := st.UpsertProjectState(ctx, state); err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(ctx, root, model.SessionSourceCodex, "key", "test-session"); err != nil {
		t.Fatal(err)
	}
	args, err := json.Marshal(control.TodoAddInput{RequestID: "action", ProjectPath: root, Text: "Check history"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateControlOperation(ctx, control.Operation{
		ID: "action", Provider: "codex", SessionKey: "key", ProjectPath: root,
		Invocation: control.Invocation{Capability: control.CapabilityTodoAdd, Args: args},
	})
	if err != nil {
		t.Fatal(err)
	}
	manager := NewManager(st, events.NewBus(), Options{Client: &fakeClassifier{}})
	if queued, err := manager.QueueProject(ctx, state); err != nil || queued {
		t.Fatalf("missing rollout queued = %v, error = %v, want skip", queued, err)
	}
	writeCompressedRollout(t, path, rolloutPrompt)
	if queued, err := manager.QueueProject(ctx, state); err != nil || !queued {
		t.Fatalf("compressed rollout queued = %v, error = %v, want success", queued, err)
	}
}
