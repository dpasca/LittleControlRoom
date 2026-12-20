package boss

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/agentquery"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/store"
)

func TestHelpChatFindsManagersAndFollowsPrivacyMode(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	managerPath := filepath.Join(dir, "resources")
	st, err := store.Open(filepath.Join(dir, "lcr.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.UpsertProjectState(ctx, model.ProjectState{Path: managerPath, Name: "resources", InScope: true, PresentOnDisk: true, UpdatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	category, err := st.CreateProjectCategory(ctx, "Private")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetProjectCategoryPrivate(ctx, category.Name, true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetResourceCategory(ctx, model.CategoryResourceProject, managerPath, category.ID); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	// The audience names another project; Help Chat is the operator's own
	// surface and is limited only by privacy mode.
	audience := control.ResponsibilityAudience{Kind: control.ResponsibilityAudienceProjects, ProjectPaths: []string{filepath.Join(dir, "someone-else")}}
	if _, err := st.DesignateResponsibility(ctx, control.Responsibility{Role: "resource_manager", ProjectPath: managerPath, Scope: "Observes headroom.", Audience: audience, DesignatedAt: now, ExpiresAt: now.Add(time.Hour)},
		control.ResponsibilityExpected{State: control.ResponsibilityExpectAbsent}); err != nil {
		t.Fatal(err)
	}

	assistant := &Assistant{agentQueryReader: st}
	lookup := func(privacyMode bool) map[string]any {
		t.Helper()
		executor, err := assistant.helpChatAgentQueryExecutor(AssistantRequest{View: ViewContext{PrivacyMode: privacyMode}})
		if err != nil {
			t.Fatal(err)
		}
		result, err := executor.Execute(ctx, agentquery.QueryResponsibilityLookup, []byte(`{"role":"resource_manager"}`))
		if err != nil {
			t.Fatal(err)
		}
		return result["responsibility"].(map[string]any)
	}
	if record := lookup(false); record["state"] != "active" || record["manager"].(map[string]any)["project_path"] != managerPath {
		t.Fatalf("Help Chat lookup = %#v", record)
	}
	if record := lookup(true); record["state"] != "unknown" {
		t.Fatalf("privacy-mode Help Chat lookup = %#v", record)
	}

	prompt := strings.Join(strings.Fields(helpChatAgentSystemPrompt(AssistantRequest{HelpChat: true})), " ")
	for _, want := range []string{"read the managers knowledge topic", "responsibility.lookup", "stable tracked project", "propose responsibility.designate with an explicit audience and the expected value", "the user only approves"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("Help Chat prompt lacks %q", want)
		}
	}
}
