package store

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
)

func TestProjectSessionProviderSwitchKeepsOriginalDeadline(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "test.sqlite")
	st, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	switchedAt := time.Now().Truncate(time.Second).Add(-72 * time.Hour)
	project := model.ProjectState{Path: t.TempDir(), PresentOnDisk: true, InScope: true}
	project.Sessions = []model.SessionEvidence{
		{SessionID: "director", Format: "claude_code", LastEventAt: switchedAt.Add(-time.Hour)},
	}
	if err := st.UpsertProjectState(ctx, project); err != nil {
		t.Fatal(err)
	}
	project.Sessions = append(project.Sessions, model.SessionEvidence{
		SessionID: "new", Format: "modern", StartedAt: switchedAt, LastEventAt: switchedAt.Add(time.Hour),
	})
	if err := st.UpsertProjectState(ctx, project); err != nil {
		t.Fatal(err)
	}
	if err := st.SetProjectLastOpenedSessionSource(ctx, project.Path, model.SessionSourceClaudeCode); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	project.Sessions[1].LastEventAt = switchedAt.Add(70 * time.Hour)
	if err := st.UpsertProjectState(ctx, project); err != nil {
		t.Fatal(err)
	}
	message, err := st.CreateEngineerMessage(ctx, control.EngineerMessage{
		ProjectPath: project.Path, Provider: control.ProviderClaudeCode, TargetSessionID: "director",
		SessionMode: control.SessionModeResumeOrNew, Prompt: "Review when ready.",
	})
	if err != nil {
		t.Fatal(err)
	}
	summary, err := st.GetProjectSummary(ctx, project.Path, false)
	if err != nil {
		t.Fatal(err)
	}
	if summary.PreviousSessionSource != model.SessionSourceClaudeCode || !summary.SessionProviderSwitchedAt.Equal(switchedAt) ||
		summary.LastOpenedProviderSessionID != "director" || !slices.Equal(summary.PendingTargetSessionSources, []model.SessionSource{model.SessionSourceClaudeCode}) {
		t.Fatalf("summary lost its switch, saved choice, or pending target: %+v", summary)
	}
	if _, err := st.RecordEngineerMessageState(ctx, message.ID, control.EngineerMessageDelivered, "director", "Delivered", nil); err != nil {
		t.Fatal(err)
	}
	summary, err = st.GetProjectSummary(ctx, project.Path, false)
	if err != nil || len(summary.PendingTargetSessionSources) != 0 {
		t.Fatalf("delivered message still counted as pending: %v, %v", summary.PendingTargetSessionSources, err)
	}
}

func TestProjectSessionProviderSwitchBackfillsFromExistingHistory(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "test.sqlite")
	st, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	at := time.Now().Truncate(time.Second).Add(-7 * 24 * time.Hour)
	project := model.ProjectState{Path: t.TempDir(), PresentOnDisk: true, InScope: true, Sessions: []model.SessionEvidence{
		{SessionID: "new", Format: "modern", StartedAt: at, LastEventAt: at.Add(72 * time.Hour)},
		{SessionID: "director", Format: "claude_code", LastEventAt: at.Add(-time.Hour)},
	}}
	if err := st.UpsertProjectState(ctx, project); err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"observed_session_source", "previous_session_source", "session_provider_switched_at"} {
		if _, err := st.db.ExecContext(ctx, "ALTER TABLE projects DROP COLUMN "+column); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	summary, err := st.GetProjectSummary(ctx, project.Path, false)
	if err != nil || summary.PreviousSessionSource != model.SessionSourceClaudeCode || !summary.SessionProviderSwitchedAt.Equal(at) {
		t.Fatalf("migrated provider switch = %s at %v, err=%v", summary.PreviousSessionSource, summary.SessionProviderSwitchedAt, err)
	}
}
