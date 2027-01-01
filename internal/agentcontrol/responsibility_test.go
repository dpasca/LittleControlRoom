package agentcontrol

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/store"
)

func TestResponsibilityProposalsAreConfirmedVisibleAndBound(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "responsibility.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	manager, caller, outsider, secret := t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	for _, p := range []string{manager, caller, outsider, secret} {
		if err := st.UpsertProjectState(ctx, model.ProjectState{Path: p, Name: filepath.Base(p), PresentOnDisk: true, InScope: true}); err != nil {
			t.Fatal(err)
		}
	}
	category, err := st.CreateProjectCategory(ctx, "Private")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProjectCategoryPrivate(ctx, "Private", true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetResourceCategory(ctx, model.CategoryResourceProject, secret, category.ID); err != nil {
		t.Fatal(err)
	}
	executor := func(origin string, scope control.AuthorityScope) *Executor {
		e, err := NewExecutor(Options{Store: st, OriginProjectPath: origin, Scope: scope, Source: "claude_code", Provider: "claude_code", SessionKey: filepath.Base(origin) + "-key"})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	absent := control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent}
	onlyCaller := control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceProjects, ProjectPaths: []string{caller}}
	designate := func(e *Executor, path string, audience control.ResponsibilityAudience, expected control.ResponsibilityExpected) (map[string]any, error) {
		args, _ := json.Marshal(control.ResponsibilityDesignateInput{Role: "resource_manager", ProjectPath: path, Scope: "Observes disk, memory and CPU headroom.", Audience: audience, Expected: expected})
		return e.Propose(ctx, string(control.CapabilityResponsibilityDesignate), args, "")
	}
	revoke := func(e *Executor, expected control.ResponsibilityExpected) (map[string]any, error) {
		args, _ := json.Marshal(control.ResponsibilityRevokeInput{Role: "resource_manager", Expected: expected})
		return e.Propose(ctx, string(control.CapabilityResponsibilityRevoke), args, "")
	}
	waiting := func(report map[string]any) bool {
		operation, ok := report["operation"].(control.Operation)
		return ok && operation.Status == control.OperationProposed && !operation.Confirmed &&
			report["requires_new_user_turn"] == true && report["terminal"] == false
	}
	wantErr := func(name string, err error, want string) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: err = %v, want %q", name, err, want)
		}
	}
	callerSession := executor(caller, control.AuthorityScopePortfolio)

	_, err = designate(executor(manager, control.AuthorityScopeProject), manager, onlyCaller, absent)
	wantErr("project scope", err, "requires portfolio scope")
	_, err = designate(callerSession, filepath.Join(caller, "untracked"), onlyCaller, absent)
	wantErr("missing manager", err, "not a current tracked LCR project")
	_, err = designate(callerSession, secret, onlyCaller, absent)
	wantErr("private manager", err, "not a current tracked LCR project")
	_, err = designate(callerSession, manager, control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceProjects, ProjectPaths: []string{secret}}, absent)
	wantErr("private audience project", err, "audience project")
	_, err = designate(callerSession, manager, control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceProjects, ProjectPaths: []string{filepath.Join(caller, "gone")}}, absent)
	wantErr("untracked audience project", err, "audience project")
	_, err = designate(callerSession, manager, onlyCaller, control.ResponsibilityExpected{State: control.ResponsibilityExpectDesignated, ProjectPath: manager, Revision: 1})
	wantErr("bound to a missing designation", err, errResponsibilityNotVisible.Error())
	report, err := designate(callerSession, manager, onlyCaller, absent)
	if err != nil || !waiting(report) {
		t.Fatalf("designation = %#v, %v; want operator confirmation", report, err)
	}
	if list, _ := st.ListResponsibilities(ctx); len(list) != 0 {
		t.Fatalf("a proposal wrote the registry before confirmation: %#v", list)
	}

	// The operator confirms; only the caller project (and the manager) may see it.
	now := time.Now()
	record, err := st.DesignateResponsibility(ctx, control.Responsibility{Role: "resource_manager", ProjectPath: manager, Scope: "s", Audience: onlyCaller, DesignatedAt: now, ExpiresAt: now.Add(time.Hour)}, absent)
	if err != nil {
		t.Fatal(err)
	}
	current := control.ExpectedFor(record)
	stale := control.ResponsibilityExpected{State: control.ResponsibilityExpectDesignated, ProjectPath: manager, Revision: record.Revision + 1}

	outsiderSession := executor(outsider, control.AuthorityScopePortfolio)
	_, err = revoke(outsiderSession, current)
	wantErr("revoke outside the audience", err, errResponsibilityNotVisible.Error())
	_, err = designate(outsiderSession, outsider, onlyCaller, current)
	wantErr("re-designation outside the audience", err, errResponsibilityNotVisible.Error())
	if report, err := designate(outsiderSession, outsider, onlyCaller, absent); err != nil || !waiting(report) {
		t.Fatalf("a hidden role must look absent at proposal time: %#v, %v", report, err)
	}

	_, err = revoke(callerSession, stale)
	wantErr("stale revoke", err, "expected does not match")
	_, err = designate(callerSession, manager, onlyCaller, absent)
	wantErr("absent-bound designation of a visible role", err, "expected does not match")
	for name, e := range map[string]*Executor{"caller": callerSession, "manager's own session": executor(manager, control.AuthorityScopePortfolio)} {
		report, err := revoke(e, current)
		if err != nil || !waiting(report) {
			t.Fatalf("%s revoke = %#v, %v; want operator confirmation", name, report, err)
		}
	}
	if got, _ := st.GetResponsibility(ctx, "resource_manager"); !got.RevokedAt.IsZero() || got.Revision != record.Revision {
		t.Fatalf("a revoke proposal changed the registry: %#v", got)
	}

	// A manager that is no longer tracked fails closed like an absent role.
	if err := st.SetForgotten(ctx, manager, true); err != nil {
		t.Fatal(err)
	}
	_, err = revoke(callerSession, current)
	wantErr("revoke with an untracked manager", err, errResponsibilityNotVisible.Error())
}

func TestManagerScheduleMoveNeedsOneBoundConfirmation(t *testing.T) {
	ctx := t.Context()
	st, err := store.Open(filepath.Join(t.TempDir(), "schedule.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	manager, outsider := t.TempDir(), t.TempDir()
	for _, p := range []string{manager, outsider} {
		if err := st.UpsertProjectState(ctx, model.ProjectState{Path: p, Name: "test", PresentOnDisk: true, InScope: true}); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	role, err := st.DesignateResponsibility(ctx, control.Responsibility{Role: "daily_manager", ProjectPath: manager, Scope: "read",
		Audience:     control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceProjects, ProjectPaths: []string{manager}},
		DesignatedAt: now, ExpiresAt: now.Add(7 * 24 * time.Hour)}, control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old", "new"} {
		if err := st.BindEngineerSession(ctx, manager, model.SessionSourceCodex, id+"-key", id); err != nil {
			t.Fatal(err)
		}
	}
	spec := control.ManagerScheduleInput{Role: role.Role, ProjectPath: manager, Revision: role.Revision, Provider: control.ProviderCodex, SessionID: "old", Duty: "Read only", LocalTime: now.UTC().Add(time.Hour).Format("15:04"), Timezone: "UTC", Days: 3}
	if err := st.CreateManagerSchedule(ctx, "daily", spec, now); err != nil {
		t.Fatal(err)
	}
	executor := func(path string) *Executor {
		e, err := NewExecutor(Options{Store: st, OriginProjectPath: path, Scope: control.AuthorityScopePortfolio, Source: "codex", Provider: "codex", SessionKey: "agent-key"})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := executor(manager)
	create, _ := json.Marshal(spec)
	if _, err = e.Propose(ctx, "responsibility.schedule", create, "create"); err == nil || !strings.Contains(err.Error(), "schedule_move") {
		t.Fatal("redundant confirmation", err)
	}
	input := control.ManagerScheduleMoveInput{ID: "daily", Provider: spec.Provider, FromSessionID: "old", SessionID: "new"}
	args, _ := json.Marshal(input)
	const action = "responsibility.schedule_move"
	if _, err := executor(outsider).Propose(ctx, action, args, "outside"); err == nil {
		t.Fatal("outside audience")
	}
	for _, extra := range []string{`"review":{}`, `"days":10`, `"duty":"different"`, `"auto_resume":true`} {
		if _, err := e.Propose(ctx, action, json.RawMessage(strings.TrimSuffix(string(args), "}")+","+extra+"}"), "invalid"); err == nil {
			t.Fatal(extra)
		}
	}
	var op control.Operation
	for range 2 {
		result, err := e.Propose(ctx, action, args, "move-request")
		if err != nil {
			t.Fatal(err)
		}
		got := result["operation"].(control.Operation)
		if got.Status != control.OperationProposed || got.Confirmed || result["requires_new_user_turn"] != true || (op.ID != "" && op.ID != got.ID) {
			t.Fatal(result)
		}
		op = got
	}
	var move control.ManagerScheduleMoveInput
	if err := json.Unmarshal(op.Invocation.Args, &move); err != nil || move.Review == nil || move.Review.Spec != spec || move.RequestID != op.ID {
		t.Fatal(move, err)
	}
	if got, err := st.ManagerSchedule(ctx, "daily"); err != nil || got.SessionID != "old" {
		t.Fatal(got, err)
	}
}
