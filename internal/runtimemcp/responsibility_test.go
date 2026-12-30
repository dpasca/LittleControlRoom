package runtimemcp

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/agentquery"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/projectrun"
	"lcroom/internal/store"
)

func TestRuntimeMCPManagerSetupAndLookupWithoutReinjection(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	callerPath := filepath.Join(dir, "caller")
	managerPath := filepath.Join(dir, "resources")
	st, err := store.Open(filepath.Join(dir, "host", "lcr.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	for _, path := range []string{callerPath, managerPath} {
		if err := st.UpsertProjectState(ctx, model.ProjectState{Path: path, Name: filepath.Base(path), InScope: true, PresentOnDisk: true, UpdatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.BindEngineerSession(ctx, managerPath, model.SessionSourceClaudeCode, "manager-key", "manager-session"); err != nil {
		t.Fatal(err)
	}

	// Managed sessions run with portfolio query and control scope.
	newSession := func(project, key string) (*Server, string) {
		t.Helper()
		server, err := New(Options{
			ProjectPath: project, Provider: "claude_code", SessionKey: key,
			QueryScope: agentquery.ScopePortfolio, ControlScope: control.AuthorityScopePortfolio,
			Store: st, Manager: projectrun.NewManager(),
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = server.manager.CloseAll() })
		response, ok := server.handle(ctx, rpcRequest{JSONRPC: "2.0", ID: json.RawMessage(`1`), Method: "initialize", Params: json.RawMessage(`{"protocolVersion":"2024-11-05"}`)})
		if !ok {
			t.Fatal("initialize returned no response")
		}
		return server, mustJSON(t, response.Result)
	}
	lookup := func(server *Server) map[string]any {
		t.Helper()
		result := callRuntimeToolForMap(t, server, "run_lcr_query", `{"query":"responsibility.lookup","arguments":{"role":"resource_manager"}}`)
		return result["responsibility"].(map[string]any)
	}

	// A first-time user says "we need to manage resources": the startup
	// guidance points to the managers topic, which names the lookup and the
	// designate control.
	session, instructions := newSession(callerPath, "caller-key")
	if !strings.Contains(instructions, "managed or watched, such as resources, read managers") {
		t.Fatalf("managed guidance does not point to the managers topic: %s", instructions)
	}
	knowledge := callRuntimeToolForMap(t, session, "run_lcr_query", `{"query":"knowledge.get","arguments":{"topic":"managers"}}`)
	if markdown := fmt.Sprint(knowledge["markdown"]); !strings.Contains(markdown, "responsibility.lookup") || !strings.Contains(markdown, "responsibility.designate") {
		t.Fatalf("managers topic = %#v", knowledge)
	}
	if catalog := mustJSON(t, callRuntimeToolForMap(t, session, "list_lcr_queries", `{"domain":"responsibility"}`)); !strings.Contains(catalog, "responsibility.lookup") {
		t.Fatalf("responsibility query catalog = %s", catalog)
	}
	if catalog := mustJSON(t, callRuntimeToolForMap(t, session, "list_control_capabilities", `{"domain":"responsibility"}`)); !strings.Contains(catalog, "responsibility.designate") || !strings.Contains(catalog, "responsibility.revoke") {
		t.Fatalf("responsibility control catalog = %s", catalog)
	}
	if record := lookup(session); record["state"] != "unknown" {
		t.Fatalf("default lookup = %#v", record)
	}

	// The agent fills in the details; the operator approves once.
	if expected := lookup(session)["expected"]; mustJSON(t, expected) != `{"state":"absent"}` {
		t.Fatalf("expected for a new role = %#v", expected)
	}
	args := fmt.Sprintf(`{"capability":"responsibility.designate","request_id":"rm-1","arguments":{"role":"resource_manager","project_path":%q,"scope":"Observes disk, memory and CPU headroom on the Mac and the NucBox. Observer only.","audience":{"kind":"visible_portfolio"},"expected":{"state":"absent"}}}`, managerPath)
	proposed := callRuntimeToolForMap(t, session, "propose_control_operation", args)
	id := proposed["operation"].(map[string]any)["id"].(string)
	operation, err := st.GetControlOperation(ctx, id)
	if err != nil || operation.Status != control.OperationProposed || operation.Confirmed || proposed["requires_new_user_turn"] != true {
		t.Fatalf("designation bypassed confirmation: %#v, %v", proposed, err)
	}
	if record := lookup(session); record["state"] != "unknown" {
		t.Fatalf("lookup before confirmation = %#v", record)
	}
	var input control.ResponsibilityDesignateInput
	if err := json.Unmarshal(operation.Invocation.Args, &input); err != nil || input.ExpiresInDays != control.ResponsibilityDefaultDays {
		t.Fatalf("stored invocation = %s, %v", operation.Invocation.Args, err)
	}
	// What the host runs after the operator confirms.
	if _, err := st.DesignateResponsibility(ctx, input.NewResponsibility(time.Now()), input.Expected); err != nil {
		t.Fatal(err)
	}
	if record := lookup(session); record["state"] != "active" || record["status"].(map[string]any)["state"] != "missing" {
		t.Fatalf("same session after confirmation = %#v", record)
	}

	manager, _ := newSession(managerPath, "manager-key")
	brief := callRuntimeToolForMap(t, manager, "record_project_brief", `{"goal":"Watch headroom","now":"Mac 120 GB free; NucBox 40 GB free.","needs":null,"next":"Keep watching"}`)
	if brief["saved"] != true {
		t.Fatalf("manager brief = %#v", brief)
	}
	record := lookup(session)
	if status := record["status"].(map[string]any); status["state"] != "current" || status["now"] != "Mac 120 GB free; NucBox 40 GB free." {
		t.Fatalf("same session after the manager's brief = %#v", status)
	}
	if contact := record["contact"].(map[string]any); contact["provider"] != "claude_code" || contact["project_path"] != managerPath {
		t.Fatalf("contact = %#v", contact)
	}

	resumed, resumedInstructions := newSession(callerPath, "caller-key")
	if resumedInstructions != instructions {
		t.Fatalf("resumed guidance changed with responsibility state:\n%s\n%s", instructions, resumedInstructions)
	}
	for _, injected := range []string{managerPath, "NucBox", "Mac 120 GB"} {
		if strings.Contains(resumedInstructions, injected) {
			t.Fatalf("responsibility state %q was injected into session guidance", injected)
		}
	}
	if record := lookup(resumed); record["state"] != "active" || record["status"].(map[string]any)["state"] != "current" {
		t.Fatalf("resumed session = %#v", record)
	}

	// Every revoke waits for the operator, including the manager's own, and
	// is bound to the designation it was proposed against.
	expected := mustJSON(t, record["expected"])
	revokeArgs := fmt.Sprintf(`{"capability":"responsibility.revoke","arguments":{"role":"resource_manager","expected":%s}}`, expected)
	var queued []string
	for name, server := range map[string]*Server{"caller": session, "manager": manager} {
		proposal := callRuntimeToolForMap(t, server, "propose_control_operation", revokeArgs)
		if proposal["requires_new_user_turn"] != true || proposal["terminal"] != false || proposal["state"] != nil {
			t.Fatalf("%s revoke = %#v", name, proposal)
		}
		queued = append(queued, proposal["operation"].(map[string]any)["id"].(string))
	}
	if lookup(session)["state"] != "active" {
		t.Fatal("a revoke proposal changed the registry")
	}
	// The operator confirms one; the other is now stale and changes nothing.
	for i, id := range queued {
		operation, err := st.GetControlOperation(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		var revoke control.ResponsibilityRevokeInput
		if err := json.Unmarshal(operation.Invocation.Args, &revoke); err != nil {
			t.Fatal(err)
		}
		_, err = st.RevokeResponsibility(ctx, revoke.Role, revoke.Expected, time.Now())
		if (i == 0) != (err == nil) {
			t.Fatalf("confirmed revoke %d: %v", i, err)
		}
	}
	for name, server := range map[string]*Server{"same": session, "resumed": resumed} {
		if record := lookup(server); record["state"] != "revoked" || record["contact"] != nil {
			t.Fatalf("%s session after revocation = %#v", name, record)
		}
	}
}

func TestRuntimeMCPManagerScheduleRequiresOneExplicitApproval(t *testing.T) {
	ctx := t.Context()
	path := t.TempDir()
	st, err := store.Open(filepath.Join(t.TempDir(), "schedule.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Now()
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: path, Name: "Manager", InScope: true, PresentOnDisk: true}); err != nil {
		t.Fatal(err)
	}
	role, err := st.DesignateResponsibility(ctx, control.Responsibility{
		Role: "integration_manager", ProjectPath: path, Scope: "Read-only Git review",
		DesignatedAt: now, ExpiresAt: now.AddDate(0, 0, 30),
		Audience: control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceVisiblePortfolio},
	}, control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.BindEngineerSession(ctx, path, model.SessionSourceClaudeCode, "manager", "exact-session"); err != nil {
		t.Fatal(err)
	}
	server, err := New(Options{
		ProjectPath: path, Provider: "claude_code", SessionKey: "manager",
		QueryScope: agentquery.ScopePortfolio, ControlScope: control.AuthorityScopePortfolio,
		Store: st, Manager: projectrun.NewManager(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer server.manager.CloseAll()
	args := fmt.Sprintf(`{"capability":"responsibility.schedule","request_id":"weekly-approval","arguments":{"role":%q,"project_path":%q,"revision":%d,"provider":"claude_code","session_id":"exact-session","duty":"Read Git refs","local_time":"09:00","timezone":"Asia/Tokyo","days":7,"auto_resume":true}}`, role.Role, path, role.Revision)
	proposal := callRuntimeToolForMap(t, server, "propose_control_operation", args)
	id := proposal["operation"].(map[string]any)["id"].(string)
	op, err := st.GetControlOperation(ctx, id)
	if err != nil || op.Status != control.OperationProposed || op.Confirmed || proposal["requires_new_user_turn"] != true {
		t.Fatalf("schedule bypassed confirmation: %#v, %v", proposal, err)
	}
	if items, err := st.ListManagerSchedules(ctx, path); err != nil || len(items) != 0 {
		t.Fatalf("schedule created before approval: %+v, %v", items, err)
	}
	var spec control.ManagerScheduleInput
	if err := json.Unmarshal(op.Invocation.Args, &spec); err != nil {
		t.Fatal(err)
	}
	// The host writes this exact invocation after confirmation.
	if err := st.CreateManagerSchedule(ctx, id, spec, now); err != nil {
		t.Fatal(err)
	}
	listed := callRuntimeToolForMap(t, server, "run_lcr_query", `{"query":"engineer.wakeup_list","arguments":{}}`)
	schedules := listed["manager_schedules"].([]any)
	if len(schedules) != 1 || schedules[0].(map[string]any)["schedule_id"] != id || schedules[0].(map[string]any)["auto_resume"] != true {
		t.Fatalf("approved schedule absent from MCP: %+v", listed)
	}
	lookup := callRuntimeToolForMap(t, server, "run_lcr_query", `{"query":"responsibility.lookup","arguments":{"role":"integration_manager"}}`)
	guide := lookup["responsibility"].(map[string]any)["review_guidance"]
	topic := callRuntimeToolForMap(t, server, "run_lcr_query", `{"query":"knowledge.get","arguments":{"topic":"integration-review"}}`)
	if guide == nil || guide != topic["markdown"] || schedules[0].(map[string]any)["duty"] != spec.Duty {
		t.Fatal("expected current built-in guide alongside the original approved duty")
	}
	inventory := callRuntimeToolForMap(t, server, "run_lcr_query", `{"query":"project.list","arguments":{"view":"git"}}`)
	row := inventory["projects"].([]any)[0].(map[string]any)
	if row["path"] != path || row["git"] == nil || row["latest_summary"] != nil {
		t.Fatalf("unexpected Git inventory: %+v", row)
	}
	// Use a real queued delivery with a slot in the current minute.
	if !server.integrationManager() {
		t.Fatal("missing integration review tool")
	}
	if err := st.StopManagerSchedule(ctx, id, "cancel"); err != nil {
		t.Fatal(err)
	}
	spec.LocalTime, spec.Timezone = now.UTC().Format("15:04"), "UTC"
	target := t.TempDir()
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: target, Name: "pending", InScope: true, PresentOnDisk: true, RepoDirty: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateManagerSchedule(ctx, "fixture", spec, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := st.ManagerScheduleTick(ctx, now, nil); err != nil {
		t.Fatal(err)
	}
	msg, found, err := st.FindEngineerMessageByOperation(ctx, control.ManagerOccurrenceOperation("fixture", now.UTC().Truncate(time.Minute)))
	if err != nil || !found {
		t.Fatal(msg, err)
	}
	if _, ok, err := st.ClaimEngineerMessage(ctx, msg.ID, spec.SessionID); err != nil || !ok {
		t.Fatal(err)
	}
	if _, err := st.RecordEngineerMessageState(ctx, msg.ID, control.EngineerMessageDelivered, spec.SessionID, "delivered", nil); err != nil {
		t.Fatal(err)
	}
	checklist := callRuntimeToolForMap(t, server, integrationReviewName, "{}")
	if checklist["run"] != msg.ID || len(checklist["items"].([]any)) != 1 {
		t.Fatal(checklist)
	}
	report := callRuntimeToolForMap(t, server, integrationReviewName, fmt.Sprintf(`{"run":%q,"entries":[{"path":%q,"owner":"director","state":"held","evidence":"explicit local hold","retry":"hold released"}]}`, msg.ID, target))
	if fmt.Sprint(report["coverage"].(map[string]any)["missing"]) != "0" {
		t.Fatal(report)
	}
	id = "fixture"
	stop := callRuntimeToolForMap(t, server, "propose_control_operation", fmt.Sprintf(`{"capability":"responsibility.schedule_stop","arguments":{"schedule_id":%q,"action":"cancel"}}`, id))
	if stop["requires_new_user_turn"] != true {
		t.Fatalf("unexpected stop proposal: %+v", stop)
	}
}
