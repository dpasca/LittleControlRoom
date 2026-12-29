package agentquery

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/projectbrief"
	"lcroom/internal/store"
)

type responsibilityFixture struct {
	t          *testing.T
	db         *store.Store
	now        time.Time
	manager    string // designated manager root checkout
	managerWT  string // linked worktree of the manager repository
	caller     string
	callerTask string // linked worktree of the caller repository
	outsider   string
	fleet      string // another stable project
	private    string // private-category manager checkout
	untracked  string
}

func newResponsibilityFixture(t *testing.T) *responsibilityFixture {
	t.Helper()
	dir := t.TempDir()
	repos := filepath.Join(dir, "repos")
	db, err := store.Open(filepath.Join(dir, "lcr.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f := &responsibilityFixture{
		t: t, db: db, now: time.Now().UTC().Truncate(time.Second),
		manager: filepath.Join(repos, "resources"), managerWT: filepath.Join(repos, "resources-wt"),
		caller: filepath.Join(repos, "caller"), callerTask: filepath.Join(repos, "caller-task"),
		outsider: filepath.Join(repos, "outsider"), fleet: filepath.Join(repos, "fleet"),
		private: filepath.Join(repos, "private-manager"), untracked: filepath.Join(repos, "untracked"),
	}
	roots := map[string]string{f.managerWT: f.manager, f.callerTask: f.caller}
	for _, path := range []string{f.manager, f.managerWT, f.caller, f.callerTask, f.outsider, f.fleet, f.private} {
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		state := model.ProjectState{Path: path, Name: filepath.Base(path), InScope: true, PresentOnDisk: true, UpdatedAt: f.now}
		if root := roots[path]; root != "" {
			state.WorktreeKind, state.WorktreeRootPath = model.WorktreeKindLinked, root
		}
		if err := db.UpsertProjectState(t.Context(), state); err != nil {
			t.Fatal(err)
		}
		if err := db.BindEngineerSession(t.Context(), path, model.SessionSourceClaudeCode, filepath.Base(path)+"-key", filepath.Base(path)+"-session"); err != nil {
			t.Fatal(err)
		}
	}
	category, err := db.CreateProjectCategory(t.Context(), "Private")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SetProjectCategoryPrivate(t.Context(), category.Name, true); err != nil {
		t.Fatal(err)
	}
	if err := db.SetResourceCategory(t.Context(), model.CategoryResourceProject, f.private, category.ID); err != nil {
		t.Fatal(err)
	}
	return f
}

// designate stores what an operator-confirmed responsibility.designate
// stores, bound to whatever designation the role currently has.
func (f *responsibilityFixture) designate(role, manager string, days int, audience control.ResponsibilityAudience) control.Responsibility {
	f.t.Helper()
	input, err := control.NormalizeResponsibilityDesignateInput(control.ResponsibilityDesignateInput{
		Role: role, ProjectPath: manager, Scope: "Observes disk, memory and CPU headroom. Observer only.", Audience: audience,
		Expected: control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent}, ExpiresInDays: days})
	if err != nil {
		f.t.Fatal(err)
	}
	if current, err := f.db.GetResponsibility(f.t.Context(), role); err == nil {
		input.Expected = control.ExpectedFor(current)
	}
	record, err := f.db.DesignateResponsibility(f.t.Context(), input.NewResponsibility(f.now), input.Expected)
	if err != nil {
		f.t.Fatal(err)
	}
	return record
}

func (f *responsibilityFixture) revoke(role string) control.Responsibility {
	f.t.Helper()
	current, err := f.db.GetResponsibility(f.t.Context(), role)
	if err != nil {
		f.t.Fatal(err)
	}
	record, err := f.db.RevokeResponsibility(f.t.Context(), role, control.ExpectedFor(current), f.now)
	if err != nil {
		f.t.Fatal(err)
	}
	return record
}

var everyone = control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio}

func expectedJSON(path string, revision int64) map[string]any {
	return map[string]any{"state": "designated", "project_path": path, "revision": float64(revision)}
}

var unknownRecord = func(role string) map[string]any {
	return map[string]any{"role": role, "state": "unknown", "expected": map[string]any{"state": "absent"}}
}

func (f *responsibilityFixture) executor(origin string, disclosure DisclosurePolicy) *Executor {
	f.t.Helper()
	executor, err := NewExecutor(Options{
		Reader: f.db, OriginProjectPath: origin, Scope: ScopePortfolio, Disclosure: disclosure,
		Now: func() time.Time { return f.now },
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return executor
}

func (f *responsibilityFixture) lookup(executor *Executor, args string) map[string]any {
	f.t.Helper()
	result, err := executor.Execute(f.t.Context(), QueryResponsibilityLookup, json.RawMessage(args))
	if err != nil {
		f.t.Fatalf("lookup %s: %v", args, err)
	}
	// Round-trip through JSON as the MCP and native adapters do.
	var decoded map[string]any
	if err := json.Unmarshal([]byte(mustMarshal(f.t, result)), &decoded); err != nil {
		f.t.Fatal(err)
	}
	return decoded
}

func (f *responsibilityFixture) role(executor *Executor, role string) map[string]any {
	f.t.Helper()
	result := f.lookup(executor, fmt.Sprintf(`{"role":%q}`, role))
	record, _ := result["responsibility"].(map[string]any)
	if record == nil || record["role"] != role {
		f.t.Fatalf("lookup %q = %#v", role, result)
	}
	return record
}

func (f *responsibilityFixture) brief(checkout, sessionKey, now string) error {
	writer := projectbrief.Writer{Store: f.db, CheckoutPath: checkout, Provider: model.SessionSourceClaudeCode, SessionKey: sessionKey}
	_, err := writer.Record(f.t.Context(), model.ProjectBriefText{Goal: "Watch headroom", Now: now, Next: "Keep watching"})
	return err
}

// registryOnly hides every Reader extension so the lookup sees a surface
// without a responsibility registry, or with one that fails.
type registryOnly struct {
	Reader
	err error
}

func (r registryOnly) ListResponsibilities(context.Context) ([]control.Responsibility, error) {
	return nil, r.err
}

func TestResponsibilityLookupDefaultsToNoRecordsAndExplicitUnavailability(t *testing.T) {
	f := newResponsibilityFixture(t)
	executor := f.executor(f.caller, "")
	result := f.lookup(executor, `{}`)
	if result["freshness"] != "persisted_snapshot" || result["count"] != float64(0) ||
		!reflect.DeepEqual(result["registry"], map[string]any{"state": "available"}) {
		t.Fatalf("default list = %#v", result)
	}
	if record := f.role(executor, "resource_manager"); !reflect.DeepEqual(record, unknownRecord("resource_manager")) {
		t.Fatalf("default lookup = %#v", record)
	}

	noRegistry, err := NewExecutor(Options{Reader: struct{ Reader }{f.db}, OriginProjectPath: f.caller, Scope: ScopePortfolio})
	if err != nil {
		t.Fatal(err)
	}
	result = f.lookup(noRegistry, `{"role":"resource_manager"}`)
	if result["registry"].(map[string]any)["state"] != "unavailable" || result["responsibility"].(map[string]any)["state"] != "unavailable" {
		t.Fatalf("surface without a registry = %#v", result)
	}

	// An old database without the table: the error detail reaches only a
	// trusted host surface.
	broken := registryOnly{Reader: f.db, err: errors.New("no such table: responsibilities")}
	for origin, wantDetail := range map[string]bool{f.caller: false, "": true} {
		disclosure := DisclosurePolicy("")
		if origin == "" {
			disclosure = DisclosureHost
		}
		executor, err := NewExecutor(Options{Reader: broken, OriginProjectPath: origin, Scope: ScopePortfolio, Disclosure: disclosure})
		if err != nil {
			t.Fatal(err)
		}
		registry := f.lookup(executor, `{}`)["registry"].(map[string]any)
		if registry["state"] != "unavailable" || !strings.Contains(fmt.Sprint(registry["error"]), "restart LCR") || (registry["detail"] != nil) != wantDetail {
			t.Fatalf("broken registry for origin %q = %#v", origin, registry)
		}
	}
}

func TestResponsibilityLookupIsFreshInSameAndResumedSessions(t *testing.T) {
	f := newResponsibilityFixture(t)
	session := f.executor(f.caller, "")
	if record := f.role(session, "resource_manager"); record["state"] != "unknown" {
		t.Fatalf("before designation = %#v", record)
	}

	f.designate("resource_manager", f.manager, 0, everyone)
	record := f.role(session, "resource_manager")
	if record["state"] != "active" || record["authority"] != "discovery_only" || !strings.Contains(fmt.Sprint(record["scope"]), "Observer only") ||
		record["expires_at"] != formatTime(f.now.AddDate(0, 0, 90)) || record["revision"] != float64(1) ||
		!reflect.DeepEqual(record["expected"], expectedJSON(f.manager, 1)) || !reflect.DeepEqual(record["audience"], map[string]any{"kind": "visible_portfolio"}) {
		t.Fatalf("same session after designation = %#v", record)
	}
	if manager := record["manager"].(map[string]any); !reflect.DeepEqual(manager, map[string]any{"project_path": f.manager, "name": "resources"}) {
		t.Fatalf("manager = %#v", manager)
	}
	contact := record["contact"].(map[string]any)
	if contact["project_path"] != f.manager || contact["method"] != "engineer.send_prompt" || contact["follow_current_session"] != true || contact["provider"] != nil {
		t.Fatalf("contact before any session evidence = %#v", contact)
	}
	if status := record["status"].(map[string]any); status["state"] != "missing" || status["reason"] != "no_brief_recorded" {
		t.Fatalf("status before brief = %#v", status)
	}

	if err := f.brief(f.manager, "resources-key", "Mac 120 GB free; NucBox 40 GB free."); err != nil {
		t.Fatal(err)
	}
	record = f.role(session, "resource_manager")
	if status := record["status"].(map[string]any); status["state"] != "current" || status["now"] != "Mac 120 GB free; NucBox 40 GB free." || status["source"] != "manager_project_brief" {
		t.Fatalf("status after brief = %#v", status)
	}
	if contact := record["contact"].(map[string]any); contact["provider"] != string(control.ProviderClaudeCode) || contact["provider_source"] != "manager_brief" {
		t.Fatalf("contact after the manager's brief = %#v", contact)
	}

	resumed := f.executor(f.caller, "")
	if record := f.role(resumed, "resource_manager"); record["state"] != "active" || record["status"].(map[string]any)["state"] != "current" {
		t.Fatalf("resumed session = %#v", record)
	}

	f.revoke("resource_manager")
	for name, executor := range map[string]*Executor{"same": session, "resumed": resumed} {
		want := map[string]any{"role": "resource_manager", "state": "revoked", "revoked_at": formatTime(f.now), "expected": expectedJSON(f.manager, 2)}
		if record := f.role(executor, "resource_manager"); !reflect.DeepEqual(record, want) {
			t.Fatalf("%s session after revocation = %#v", name, record)
		}
	}

	// Designating again moves and renews the role for every session.
	f.designate("resource_manager", f.fleet, 7, everyone)
	if record := f.role(session, "resource_manager"); record["state"] != "active" || record["manager"].(map[string]any)["project_path"] != f.fleet ||
		record["revision"] != float64(3) || record["status"].(map[string]any)["state"] != "missing" {
		t.Fatalf("same session after re-designation = %#v", record)
	}
}

func TestResponsibilityLookupHidesPrivateManagersLikeAbsentRoles(t *testing.T) {
	f := newResponsibilityFixture(t)
	f.designate("resource_manager", f.manager, 0, everyone)
	f.designate("private_watch", f.private, 0, everyone)

	caller := f.executor(f.caller, "")
	list := f.lookup(caller, `{}`)
	if list["count"] != float64(1) || list["responsibilities"].([]any)[0].(map[string]any)["role"] != "resource_manager" {
		t.Fatalf("caller list = %#v", list)
	}
	if encoded := mustMarshal(t, list); strings.Contains(encoded, "private_watch") || strings.Contains(encoded, f.private) {
		t.Fatalf("caller list leaked the private manager: %s", encoded)
	}
	assertLooksAbsent(t, f, caller, "private_watch")

	// The private manager's own session keeps its origin exception; host
	// surfaces follow privacy mode.
	if record := f.role(f.executor(f.private, ""), "private_watch"); record["state"] != "active" {
		t.Fatalf("private manager's own lookup = %#v", record)
	}
	if record := f.role(f.executor("", DisclosureHidePrivate), "private_watch"); record["state"] != "unknown" {
		t.Fatalf("privacy-mode host lookup = %#v", record)
	}
	if host := f.lookup(f.executor("", DisclosureHost), `{}`); host["count"] != float64(2) {
		t.Fatalf("host list = %#v", host)
	}
	// A revoked hidden record stays hidden too.
	f.revoke("private_watch")
	assertLooksAbsent(t, f, caller, "private_watch")
}

// assertLooksAbsent checks that a role's lookup is byte-for-byte the answer for
// a role that was never designated.
func assertLooksAbsent(t *testing.T, f *responsibilityFixture, executor *Executor, role string) {
	t.Helper()
	absent := f.lookup(executor, `{"role":"no_such_role"}`)
	hidden := f.lookup(executor, fmt.Sprintf(`{"role":%q}`, role))
	if strings.ReplaceAll(mustMarshal(t, hidden), role, "no_such_role") != mustMarshal(t, absent) {
		t.Fatalf("%s differs from an absent role:\n%s\n%s", role, mustMarshal(t, hidden), mustMarshal(t, absent))
	}
}

func TestResponsibilityLookupFailsClosedWithoutACurrentTrackedManager(t *testing.T) {
	f := newResponsibilityFixture(t)
	f.designate("untracked_watch", f.untracked, 0, everyone)
	f.designate("resource_manager", f.manager, 0, everyone)
	f.designate("fleet_watch", f.fleet, 0, everyone)
	f.revoke("fleet_watch")
	if err := f.db.SetForgotten(t.Context(), f.fleet, true); err != nil {
		t.Fatal(err)
	}
	if err := f.brief(f.manager, "resources-key", "Mac 120 GB free."); err != nil {
		t.Fatal(err)
	}

	for name, executor := range map[string]*Executor{
		"caller": f.executor(f.caller, ""), "host": f.executor("", DisclosureHost), "privacy-mode host": f.executor("", DisclosureHidePrivate),
	} {
		// Never tracked, and forgotten after revocation: no state, contact or
		// existence leaks on any surface.
		assertLooksAbsent(t, f, executor, "untracked_watch")
		assertLooksAbsent(t, f, executor, "fleet_watch")
		if list := f.lookup(executor, `{}`); list["count"] != float64(1) {
			t.Fatalf("%s list = %#v", name, list)
		}
	}

	// Forgetting, archiving or moving the manager out of scope hides an active
	// role at once, with its brief and contact.
	caller := f.executor(f.caller, "")
	for name, change := range map[string]func(bool){
		"forgotten": func(on bool) {
			if err := f.db.SetForgotten(t.Context(), f.manager, on); err != nil {
				t.Fatal(err)
			}
		},
		"out of scope": func(on bool) {
			if err := f.db.UpsertProjectState(t.Context(), model.ProjectState{Path: f.manager, Name: "resources", InScope: !on, PresentOnDisk: true, UpdatedAt: f.now}); err != nil {
				t.Fatal(err)
			}
		},
	} {
		change(true)
		assertLooksAbsent(t, f, caller, "resource_manager")
		change(false)
		if record := f.role(caller, "resource_manager"); record["state"] != "active" {
			t.Fatalf("after %s was undone = %#v", name, record)
		}
	}
}

func TestResponsibilityLookupHonorsTheOperatorSelectedAudience(t *testing.T) {
	f := newResponsibilityFixture(t)
	f.designate("resource_manager", f.manager, 0, control.ResponsibilityAudience{
		Kind: control.ResponsibilityAudienceProjects, ProjectPaths: []string{f.caller, f.private}})

	caller := f.role(f.executor(f.caller, ""), "resource_manager")
	if caller["state"] != "active" || !reflect.DeepEqual(caller["audience"], map[string]any{"kind": "projects", "project_paths": []any{f.caller}}) {
		t.Fatalf("caller in the audience = %#v", caller)
	}
	// Exact project identity: a linked worktree of the caller is a separate
	// project, and other projects see nothing.
	for _, origin := range []string{f.callerTask, f.outsider} {
		executor := f.executor(origin, "")
		assertLooksAbsent(t, f, executor, "resource_manager")
		if list := f.lookup(executor, `{}`); list["count"] != float64(0) || strings.Contains(mustMarshal(t, list), f.manager) {
			t.Fatalf("%s list = %#v", origin, list)
		}
	}
	// The manager's own sessions and the trusted host surface always see it.
	if record := f.role(f.executor(f.manager, ""), "resource_manager"); record["state"] != "active" {
		t.Fatalf("manager's own lookup = %#v", record)
	}
	host := f.role(f.executor("", DisclosureHost), "resource_manager")
	if host["state"] != "active" || len(host["audience"].(map[string]any)["project_paths"].([]any)) != 2 {
		t.Fatalf("host lookup = %#v", host)
	}
	// The private audience member sees the role (it is in the audience and the
	// manager is not private), and only paths it may itself see.
	if record := f.role(f.executor(f.private, ""), "resource_manager"); record["state"] != "active" || len(record["audience"].(map[string]any)["project_paths"].([]any)) != 2 {
		t.Fatalf("private audience member = %#v", record)
	}
	// Widening the audience is an explicit, confirmed re-designation.
	f.designate("resource_manager", f.manager, 0, everyone)
	if record := f.role(f.executor(f.outsider, ""), "resource_manager"); record["state"] != "active" || record["revision"] != float64(2) {
		t.Fatalf("outsider after visible_portfolio = %#v", record)
	}
}

func TestResponsibilityLookupReportsExpiryAndStatusFreshness(t *testing.T) {
	f := newResponsibilityFixture(t)
	f.designate("resource_manager", f.manager, 2, everyone)
	if err := f.brief(f.manager, "resources-key", "Mac 120 GB free."); err != nil {
		t.Fatal(err)
	}
	session := f.executor(f.caller, "")
	status := f.role(session, "resource_manager")["status"].(map[string]any)
	if status["state"] != "current" || status["max_age_seconds"] != float64(86400) || status["newer_session"] != false {
		t.Fatalf("current status = %#v", status)
	}

	f.now = f.now.Add(25 * time.Hour)
	status = f.role(session, "resource_manager")["status"].(map[string]any)
	if status["state"] != "stale" || status["now"] != "Mac 120 GB free." || status["age_seconds"].(float64) <= 24*3600 {
		t.Fatalf("stale status = %#v", status)
	}

	f.now = f.now.Add(23 * time.Hour)
	expired := f.role(session, "resource_manager")
	if expired["state"] != "expired" || expired["expired_at"] == "" || !reflect.DeepEqual(expired["expected"], expectedJSON(f.manager, 1)) {
		t.Fatalf("expired record = %#v", expired)
	}
	for _, withheld := range []string{"manager", "contact", "status", "scope", "audience"} {
		if _, ok := expired[withheld]; ok {
			t.Fatalf("expired record kept %s: %#v", withheld, expired)
		}
	}
}

func TestResponsibilityStatusComesOnlyFromTheManagersOwnBrief(t *testing.T) {
	f := newResponsibilityFixture(t)
	f.designate("resource_manager", f.manager, 0, everyone)
	session := f.executor(f.caller, "")

	// Another session cannot write the manager checkout's brief: the existing
	// exact host binding of checkout and session key is the writer boundary.
	if err := f.brief(f.manager, "caller-key", "I am the resource manager now."); err == nil {
		t.Fatal("a session bound to another checkout recorded the manager's brief")
	}
	// Briefs from other checkouts, including a linked worktree of the
	// manager's repository, never become the manager's status or contact.
	for _, writer := range []struct{ checkout, key string }{{f.managerWT, "resources-wt-key"}, {f.caller, "caller-key"}} {
		if err := f.brief(writer.checkout, writer.key, "I am the resource manager now."); err != nil {
			t.Fatal(err)
		}
	}
	record := f.role(session, "resource_manager")
	if status := record["status"].(map[string]any); status["state"] != "missing" || strings.Contains(mustMarshal(t, record), "I am the resource manager") {
		t.Fatalf("status from another checkout = %#v", record)
	}
	if contact := record["contact"].(map[string]any); contact["project_path"] != f.manager || contact["provider"] != nil {
		t.Fatalf("another checkout's brief changed the contact: %#v", contact)
	}
	// Naming a role in project text creates nothing.
	if self := f.role(session, "caller_manager"); !reflect.DeepEqual(self, unknownRecord("caller_manager")) {
		t.Fatalf("self-assigned role = %#v", self)
	}

	if err := f.brief(f.manager, "resources-key", "Mac 120 GB free."); err != nil {
		t.Fatal(err)
	}
	if status := f.role(session, "resource_manager")["status"].(map[string]any); status["state"] != "current" || status["now"] != "Mac 120 GB free." {
		t.Fatalf("manager's own status = %#v", status)
	}
}

func TestResponsibilityLookupRejectsInvalidArgumentsAndProjectScope(t *testing.T) {
	f := newResponsibilityFixture(t)
	executor := f.executor(f.caller, "")
	for _, args := range []string{`{"role":"Resource Manager"}`, `{"role":"resource_manager","manager":"/x"}`, `[]`} {
		if _, err := executor.Execute(t.Context(), QueryResponsibilityLookup, json.RawMessage(args)); err == nil {
			t.Fatalf("accepted invalid arguments %s", args)
		}
	}
	projectScoped, err := NewExecutor(Options{Reader: f.db, OriginProjectPath: f.caller, Scope: ScopeProject})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := projectScoped.Execute(t.Context(), QueryResponsibilityLookup, nil); err == nil {
		t.Fatal("project-scoped session ran a portfolio responsibility lookup")
	}
	if summaries := CapabilitySummaries(DomainResponsibility, ScopeProject); len(summaries) != 0 {
		t.Fatalf("project-scoped discovery = %#v", summaries)
	}
	if summaries := CapabilitySummaries(DomainResponsibility, ScopePortfolio); len(summaries) != 1 || summaries[0].Name != QueryResponsibilityLookup {
		t.Fatalf("portfolio discovery = %#v", summaries)
	}
}

func TestIntegrationManagerReceivesSharedGuideOnlyWhileActive(t *testing.T) {
	f := newResponsibilityFixture(t)
	const role = control.IntegrationManagerRole
	f.designate(role, f.manager, 10, everyone)
	manager := f.executor(f.manager, DisclosureOriginProject)
	guide, err := manager.Execute(t.Context(), QueryKnowledgeGet, json.RawMessage(`{"topic":"integration-review"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.role(manager, role)["review_guidance"]; got == nil || got != guide["markdown"] {
		t.Fatal("manager did not receive the current knowledge topic")
	}
	for _, path := range []string{f.caller, f.managerWT} {
		if f.role(f.executor(path, DisclosureOriginProject), role)["review_guidance"] != nil {
			t.Fatalf("instructions sent outside manager checkout: %s", path)
		}
	}
	f.revoke(role)
	if f.role(manager, role)["review_guidance"] != nil {
		t.Fatal("revoked manager received instructions")
	}
}
