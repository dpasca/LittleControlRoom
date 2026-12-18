package store

import (
	"path/filepath"
	"testing"

	"lcroom/internal/model"
)

func TestWorktreeOwnerIndependentOfLocalSession(t *testing.T) {
	ctx := t.Context()
	st, err := Open(filepath.Join(t.TempDir(), "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	save := func(p model.ProjectState) {
		t.Helper()
		if err := st.UpsertProjectState(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	checkout := model.ProjectState{Path: "/repo--test", WorktreeKind: model.WorktreeKindLinked, WorktreeOriginTodoID: 42}
	save(checkout)
	read := func() model.ProjectSummary {
		t.Helper()
		p, err := st.GetTrackedProjectSummary(ctx, checkout.Path)
		if err != nil {
			t.Fatal(err)
		}
		if p.HasRecordedSession() {
			t.Fatal("owner incorrectly counted as local activity")
		}
		return p
	}
	dispatch := model.EngineerDispatch{OriginOperationID: "dispatch", TodoID: 42, WorkerProjectPath: checkout.Path, WorkerProvider: model.SessionSourceCodex, CallerProvider: model.SessionSourceClaudeCode, CallerProjectPath: "/director", CallerSessionKey: "key", CallerSessionID: "caller"}
	if _, err := st.CreateEngineerDispatch(ctx, dispatch); err != nil {
		t.Fatal(err)
	}
	if p := read(); p.WorktreeOwner.ProjectPath != "/director" || p.WorktreeOwner.SessionID != "caller" {
		t.Fatal(p.WorktreeOwner)
	}
	manual := model.ProjectState{Path: "/other", Sessions: []model.SessionEvidence{{Source: model.SessionSourceClaudeCode, RawSessionID: "Other-ID", SessionID: "claude_code:Other-ID"}}}
	save(manual)
	if err := st.SetWorktreePrivate(ctx, manual.Path, true); err == nil {
		t.Fatal("accepted a non-linked project")
	}
	if err := st.SetWorktreeOwner(ctx, checkout.Path, "claude_code:Other-ID"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetWorktreeOwner(ctx, checkout.Path, "unknown"); err == nil {
		t.Fatal("accepted an unknown session")
	}
	if err := st.SetWorktreePrivate(ctx, checkout.Path, true); err != nil {
		t.Fatal(err)
	}
	manual.Sessions = nil
	save(manual)
	save(checkout)
	if p := read(); !p.WorktreePrivate || p.WorktreeOwner.SessionID != "Other-ID" || p.WorktreeOwner.ProjectPath != "/other" {
		t.Fatal(p.WorktreeOwner, p.WorktreePrivate)
	}
	if err := st.SetWorktreeOwner(ctx, checkout.Path, ""); err != nil {
		t.Fatal(err)
	}
	if p := read(); !p.WorktreePrivate || p.WorktreeOwner.SessionID != "caller" {
		t.Fatal(p.WorktreeOwner)
	}
	checkout.WorktreeOriginTodoID = 43
	save(checkout)
	if p := read(); p.WorktreeOwner.ProjectPath != "" {
		t.Fatal("attributed a different TODO", p.WorktreeOwner)
	}
}
