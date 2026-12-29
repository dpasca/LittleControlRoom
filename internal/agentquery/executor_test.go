package agentquery

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"lcroom/internal/bossrun"
	"lcroom/internal/demorecord"
	"lcroom/internal/model"
)

func TestCapabilityCatalogFiltersByScopeAndDefersSchemas(t *testing.T) {
	projectQueries := CapabilitySummaries(DomainProject, ScopeProject)
	if len(projectQueries) == 0 {
		t.Fatal("project query catalog is empty")
	}
	for _, query := range projectQueries {
		if query.Name == QueryProjectSearch {
			t.Fatalf("project-scoped catalog exposed portfolio query: %#v", query)
		}
	}
	if capability, ok := CapabilityByName(QueryProjectDetail); !ok || capability.InputSchema == nil || capability.OutputSchema == nil {
		t.Fatalf("project.detail = %#v, %t; want full schemas", capability, ok)
	}
	recordingQueries := CapabilitySummaries(DomainDemoRecording, ScopeProject)
	if len(recordingQueries) != 1 || recordingQueries[0].Name != QueryDemoRecordingLatest {
		t.Fatalf("project-scoped demo recording catalog = %#v", recordingQueries)
	}
}

func TestExecutorDemoRecordingLatestGatesPackagePath(t *testing.T) {
	origin := "/repos/origin"
	reader := newFakeReader([]model.ProjectSummary{{Path: origin, Name: "Origin", InScope: true}})
	recording := demorecord.Resource{
		ID:            "rec_demo",
		Status:        demorecord.RecordingStatusActive,
		PackagePath:   "/recordings/demo.lcrdemo",
		StartedAt:     time.Unix(80, 0),
		DurationMS:    20_000,
		FormatVersion: demorecord.FormatVersion,
		FrameCount:    42,
		Association: demorecord.Association{
			ProjectPath: origin,
			Provider:    "codex",
			SessionID:   "thread-demo",
		},
		UpdatedAt: time.Unix(99, 0),
	}
	source := fakeDemoRecordingReader{recording: recording, found: true}

	projectExecutor, err := NewExecutor(Options{
		Reader:            reader,
		OriginProjectPath: origin,
		Scope:             ScopeProject,
		DemoRecordings:    source,
		Now:               func() time.Time { return time.Unix(100, 0) },
	})
	if err != nil {
		t.Fatal(err)
	}
	sanitized, err := projectExecutor.Execute(t.Context(), QueryDemoRecordingLatest, nil)
	if err != nil {
		t.Fatal(err)
	}
	sanitizedRecording := sanitized["recording"].(map[string]any)
	if sanitizedRecording["id"] != "rec_demo" || sanitizedRecording["status"] != demorecord.RecordingStatusActive {
		t.Fatalf("sanitized recording metadata = %#v", sanitizedRecording)
	}
	if _, leaked := sanitizedRecording["package_path"]; leaked {
		t.Fatalf("project-scoped recording leaked package path: %#v", sanitizedRecording)
	}
	if disclosure := sanitized["path_disclosure"].(map[string]any); disclosure["authorized"] != false || disclosure["basis"] != "withheld" {
		t.Fatalf("sanitized disclosure = %#v", disclosure)
	}
	association := sanitizedRecording["association"].(map[string]any)
	if association["project_path"] != origin || association["session_id"] != "thread-demo" {
		t.Fatalf("origin association = %#v", association)
	}

	portfolioExecutor := mustDemoRecordingExecutor(t, reader, origin, ScopePortfolio, source, nil)
	authorized, err := portfolioExecutor.Execute(t.Context(), QueryDemoRecordingLatest, nil)
	if err != nil {
		t.Fatal(err)
	}
	authorizedRecording := authorized["recording"].(map[string]any)
	if authorizedRecording["package_path"] != recording.PackagePath {
		t.Fatalf("portfolio recording = %#v, want package path", authorizedRecording)
	}
	if disclosure := authorized["path_disclosure"].(map[string]any); disclosure["basis"] != "portfolio_scope" {
		t.Fatalf("portfolio disclosure = %#v", disclosure)
	}
}

func TestExecutorDemoRecordingPathAcceptsOnlyHostProvidedGrants(t *testing.T) {
	origin := "/repos/origin"
	reader := newFakeReader([]model.ProjectSummary{{Path: origin, Name: "Origin", InScope: true}})
	recording := demorecord.Resource{
		ID:            "rec_granted",
		Status:        demorecord.RecordingStatusFinalized,
		PackagePath:   "/recordings/granted.lcrdemo",
		StartedAt:     time.Unix(80, 0),
		CompletedAt:   time.Unix(90, 0),
		DurationMS:    10_000,
		FormatVersion: demorecord.FormatVersion,
	}
	source := fakeDemoRecordingReader{recording: recording, found: true}
	for _, basis := range []DemoRecordingPathGrantBasis{
		DemoRecordingGrantExplicitAttachment,
		DemoRecordingGrantOperatorConfirmation,
	} {
		t.Run(string(basis), func(t *testing.T) {
			executor := mustDemoRecordingExecutor(t, reader, origin, ScopeProject, source, []DemoRecordingPathGrant{{
				RecordingID: recording.ID,
				Basis:       basis,
			}})
			result, err := executor.Execute(t.Context(), QueryDemoRecordingLatest, nil)
			if err != nil {
				t.Fatal(err)
			}
			resource := result["recording"].(map[string]any)
			if resource["package_path"] != recording.PackagePath {
				t.Fatalf("granted recording = %#v", resource)
			}
			if disclosure := result["path_disclosure"].(map[string]any); disclosure["basis"] != string(basis) {
				t.Fatalf("grant disclosure = %#v", disclosure)
			}
		})
	}
	if _, err := NewExecutor(Options{
		Reader:            reader,
		OriginProjectPath: origin,
		Scope:             ScopeProject,
		DemoRecordings:    source,
		RecordingGrants: []DemoRecordingPathGrant{{
			RecordingID: recording.ID,
			Basis:       "caller_claim",
		}},
	}); err == nil {
		t.Fatal("untrusted recording path grant unexpectedly accepted")
	}
}

func TestExecutorPortfolioListHidesPrivateProjectsAndPaginates(t *testing.T) {
	origin := "/repos/private-origin"
	reader := newFakeReader([]model.ProjectSummary{
		{Path: origin, Name: "Origin", InScope: true, CategoryPrivate: true, AttentionScore: 40},
		{Path: "/repos/private-other", Name: "Other secret", InScope: true, CategoryPrivate: true, AttentionScore: 30},
		{Path: "/repos/public-a", Name: "Public A", InScope: true, AttentionScore: 20},
		{Path: "/repos/public-b", Name: "Public B", InScope: true, AttentionScore: 10},
	})
	executor := mustExecutor(t, reader, origin, ScopePortfolio)

	first, err := executor.Execute(t.Context(), QueryProjectList, json.RawMessage(`{"limit":1}`))
	if err != nil {
		t.Fatal(err)
	}
	if first["total"] != 3 || first["truncated"] != true {
		t.Fatalf("first page = %#v, want three visible projects and truncation", first)
	}
	projects := first["projects"].([]map[string]any)
	if len(projects) != 1 || projects[0]["path"] != origin {
		t.Fatalf("first projects = %#v, want private originating project", projects)
	}
	if strings.Contains(mustMarshal(t, first), "private-other") {
		t.Fatalf("private non-origin project leaked: %#v", first)
	}

	secondArgs, _ := json.Marshal(map[string]any{"limit": 2, "cursor": first["next_cursor"]})
	second, err := executor.Execute(t.Context(), QueryProjectList, secondArgs)
	if err != nil {
		t.Fatal(err)
	}
	if second["count"] != 2 || second["truncated"] != false {
		t.Fatalf("second page = %#v, want final two visible projects", second)
	}
}

func TestExecutorProjectScopeAndPrivateDisclosureBoundary(t *testing.T) {
	origin := "/repos/origin"
	other := "/repos/other"
	reader := newFakeReader([]model.ProjectSummary{
		{Path: origin, Name: "Origin", InScope: true, CategoryPrivate: true},
		{Path: other, Name: "Other", InScope: true},
		{Path: "/repos/secret", Name: "Secret", InScope: true, CategoryPrivate: true},
	})
	reader.details[origin] = model.ProjectDetail{Summary: reader.projects[origin]}
	executor := mustExecutor(t, reader, origin, ScopeProject)

	listed, err := executor.Execute(t.Context(), QueryProjectList, nil)
	if err != nil {
		t.Fatal(err)
	}
	if listed["total"] != 1 {
		t.Fatalf("project-scoped list = %#v, want origin only", listed)
	}
	if _, err := executor.Execute(t.Context(), QueryProjectDetail, json.RawMessage(`{"project_path":"/repos/other"}`)); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("cross-project detail error = %v, want scope rejection", err)
	}
	if _, err := executor.Execute(t.Context(), QueryPortfolioOverview, nil); err == nil || !strings.Contains(err.Error(), "requires portfolio") {
		t.Fatalf("portfolio overview error = %v, want scope rejection", err)
	}
	if _, err := executor.Execute(t.Context(), QuerySessionList, json.RawMessage(`{"include_completed":true}`)); err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("schema mismatch error = %v, want strict unknown-field rejection", err)
	}
}

func TestExecutorAssessmentsFilterPrivateProjectContent(t *testing.T) {
	origin := "/repos/origin"
	reader := newFakeReader([]model.ProjectSummary{
		{Path: origin, Name: "Origin", InScope: true},
		{Path: "/repos/public", Name: "Public", InScope: true},
		{Path: "/repos/private", Name: "Private", InScope: true, CategoryPrivate: true},
	})
	reader.assessments = []model.SessionClassification{
		{ProjectPath: "/repos/public", SessionID: "public-session", Summary: "public result", UpdatedAt: time.Unix(20, 0)},
		{ProjectPath: "/repos/private", SessionID: "private-session", Summary: "private result", UpdatedAt: time.Unix(30, 0)},
	}
	executor := mustExecutor(t, reader, origin, ScopePortfolio)
	result, err := executor.Execute(t.Context(), QueryAssessmentList, nil)
	if err != nil {
		t.Fatal(err)
	}
	if result["total"] != 1 || strings.Contains(mustMarshal(t, result), "private result") {
		t.Fatalf("assessment result = %#v, want only public content", result)
	}
}

func TestExecutorRechecksProjectPrivacyOnDetailRead(t *testing.T) {
	origin := "/repos/origin"
	other := "/repos/other"
	reader := newFakeReader([]model.ProjectSummary{
		{Path: origin, Name: "Origin", InScope: true},
		{Path: other, Name: "Other", InScope: true},
	})
	reader.details[other] = model.ProjectDetail{
		Summary: model.ProjectSummary{Path: other, Name: "Other", InScope: true, CategoryPrivate: true},
		Todos:   []model.TodoItem{{ProjectPath: other, Text: "newly private content"}},
	}
	executor := mustExecutor(t, reader, origin, ScopePortfolio)

	for _, query := range []Name{QueryProjectDetail, QueryTodoList, QuerySessionList} {
		_, err := executor.Execute(t.Context(), query, json.RawMessage(`{"project_path":"/repos/other"}`))
		if err == nil || !strings.Contains(err.Error(), "became hidden") {
			t.Fatalf("%s error = %v, want fail-closed privacy recheck", query, err)
		}
	}
}

func TestExecutorHostDisclosureMatchesChatPrivacyMode(t *testing.T) {
	reader := newFakeReader([]model.ProjectSummary{
		{Path: "/repos/public", Name: "Public", InScope: true},
		{Path: "/repos/private", Name: "Private", InScope: true, CategoryPrivate: true},
	})
	visible, err := NewExecutor(Options{
		Reader:     reader,
		Scope:      ScopePortfolio,
		Disclosure: DisclosureHost,
	})
	if err != nil {
		t.Fatalf("NewExecutor(host) error = %v", err)
	}
	visibleResult, err := visible.Execute(t.Context(), QueryProjectList, nil)
	if err != nil {
		t.Fatalf("host project list: %v", err)
	}
	if visibleResult["total"] != 2 || visibleResult["privacy_filter"] != "host_visibility_private_categories_included" {
		t.Fatalf("host result = %#v", visibleResult)
	}

	hidden, err := NewExecutor(Options{
		Reader:     reader,
		Scope:      ScopePortfolio,
		Disclosure: DisclosureHidePrivate,
	})
	if err != nil {
		t.Fatalf("NewExecutor(hide private) error = %v", err)
	}
	hiddenResult, err := hidden.Execute(t.Context(), QueryProjectList, nil)
	if err != nil {
		t.Fatalf("private project list: %v", err)
	}
	if hiddenResult["total"] != 1 || hiddenResult["privacy_filter"] != "private_categories_hidden" {
		t.Fatalf("hidden result = %#v", hiddenResult)
	}
}

type fakeReader struct {
	projects    map[string]model.ProjectSummary
	projectList []model.ProjectSummary
	details     map[string]model.ProjectDetail
	assessments []model.SessionClassification
	tasks       map[string]model.AgentTask
	goalRuns    map[string]bossrun.GoalRecord
}

type fakeDemoRecordingReader struct {
	recording demorecord.Resource
	found     bool
	err       error
}

func (r fakeDemoRecordingReader) Latest(context.Context) (demorecord.Resource, bool, error) {
	return r.recording, r.found, r.err
}

func newFakeReader(projects []model.ProjectSummary) *fakeReader {
	reader := &fakeReader{
		projects:    map[string]model.ProjectSummary{},
		projectList: append([]model.ProjectSummary(nil), projects...),
		details:     map[string]model.ProjectDetail{},
		tasks:       map[string]model.AgentTask{},
		goalRuns:    map[string]bossrun.GoalRecord{},
	}
	for _, project := range projects {
		reader.projects[project.Path] = project
		reader.details[project.Path] = model.ProjectDetail{Summary: project}
	}
	return reader
}

func (r *fakeReader) ListProjects(_ context.Context, includeHistorical bool) ([]model.ProjectSummary, error) {
	projects := make([]model.ProjectSummary, 0, len(r.projectList))
	for _, project := range r.projectList {
		if !includeHistorical && (!project.InScope || project.Archived) {
			continue
		}
		projects = append(projects, project)
	}
	return projects, nil
}

func (r *fakeReader) GetProjectSummary(_ context.Context, path string, _ bool) (model.ProjectSummary, error) {
	project, ok := r.projects[path]
	if !ok {
		return model.ProjectSummary{}, errors.New("project not found")
	}
	return project, nil
}

func (r *fakeReader) GetProjectDetail(_ context.Context, path string, _ int) (model.ProjectDetail, error) {
	detail, ok := r.details[path]
	if !ok {
		return model.ProjectDetail{}, errors.New("project not found")
	}
	return detail, nil
}

func (r *fakeReader) ListSessionClassifications(_ context.Context, projectPath, sessionID string) ([]model.SessionClassification, error) {
	items := make([]model.SessionClassification, 0, len(r.assessments))
	for _, assessment := range r.assessments {
		if projectPath != "" && assessment.ProjectPath != projectPath {
			continue
		}
		if sessionID != "" && assessment.SessionID != sessionID && assessment.RawSessionID != sessionID {
			continue
		}
		items = append(items, assessment)
	}
	return items, nil
}

func (r *fakeReader) ListAgentTasks(_ context.Context, _ model.AgentTaskFilter) ([]model.AgentTask, error) {
	items := make([]model.AgentTask, 0, len(r.tasks))
	for _, task := range r.tasks {
		items = append(items, task)
	}
	return items, nil
}

func (r *fakeReader) GetAgentTask(_ context.Context, id string) (model.AgentTask, error) {
	task, ok := r.tasks[id]
	if !ok {
		return model.AgentTask{}, errors.New("task not found")
	}
	return task, nil
}

func (r *fakeReader) ListGoalRuns(_ context.Context, _ int) ([]bossrun.GoalRecord, error) {
	items := make([]bossrun.GoalRecord, 0, len(r.goalRuns))
	for _, run := range r.goalRuns {
		items = append(items, run)
	}
	return items, nil
}

func (r *fakeReader) GetGoalRun(_ context.Context, id string) (bossrun.GoalRecord, error) {
	run, ok := r.goalRuns[id]
	if !ok {
		return bossrun.GoalRecord{}, errors.New("goal run not found")
	}
	return run, nil
}

func mustExecutor(t *testing.T, reader Reader, origin string, scope Scope) *Executor {
	t.Helper()
	executor, err := NewExecutor(Options{
		Reader:            reader,
		OriginProjectPath: origin,
		Scope:             scope,
		Now:               func() time.Time { return time.Unix(100, 0) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return executor
}

func mustDemoRecordingExecutor(t *testing.T, reader Reader, origin string, scope Scope, source DemoRecordingReader, grants []DemoRecordingPathGrant) *Executor {
	t.Helper()
	executor, err := NewExecutor(Options{
		Reader:            reader,
		OriginProjectPath: origin,
		Scope:             scope,
		DemoRecordings:    source,
		RecordingGrants:   grants,
		Now:               func() time.Time { return time.Unix(100, 0) },
	})
	if err != nil {
		t.Fatal(err)
	}
	return executor
}

func mustMarshal(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func TestGitInventoryPagesKeepQuietProjectsAndRespectScope(t *testing.T) {
	projects := []model.ProjectSummary{
		{Path: "/z", InScope: true, RepoSyncStatus: model.RepoSyncAhead, RepoAheadCount: 16, LatestSessionSummary: "private details"},
		{Path: "/hidden", InScope: true, CategoryPrivate: true},
		{Path: "/archived", Archived: true},
		{Path: "/b", InScope: true, WorktreeKind: model.WorktreeKindLinked, WorktreeRootPath: "/z", WorktreePrivate: true},
		{Path: "/absent", InScope: true},
	}
	reader := newFakeReader(projects)
	e := mustExecutor(t, reader, "/z", ScopePortfolio)
	cursor := ""
	for i, path := range []string{"/absent", "/b", "/z"} {
		args, _ := json.Marshal(map[string]any{"view": "git", "limit": 1, "cursor": cursor})
		page, err := e.Execute(t.Context(), QueryProjectList, args)
		if err != nil || page["total"] != 3 || page["count"] != 1 || page["truncated"] != (i < 2) {
			t.Fatalf("page %d: %v, %v", i, page, err)
		}
		row := page["projects"].([]map[string]any)[0]
		if row["path"] != path || row["latest_summary"] != nil || row["brief"] != nil || row["present_on_disk"] == nil {
			t.Fatalf("unexpected Git record %#v", row)
		}
		if path == "/z" && row["git"].(map[string]any)["ahead_count"] != 16 ||
			path == "/b" && row["worktree"].(map[string]any)["private_local_only"] != true {
			t.Fatalf("lost review evidence %#v", row)
		}
		cursor, _ = page["next_cursor"].(string)
		// An attention reorder must not move paths between inventory pages.
		reader.projectList[0], reader.projectList[4] = reader.projectList[4], reader.projectList[0]
	}
	scoped := mustExecutor(t, reader, "/z", ScopeProject)
	if page, err := scoped.Execute(t.Context(), QueryProjectList, json.RawMessage(`{"view":"git"}`)); err != nil || page["total"] != 1 {
		t.Fatalf("project-only inventory = %v, %v", page, err)
	}
	if _, err := e.Execute(t.Context(), QueryProjectList, json.RawMessage(`{"view":"unknown"}`)); err == nil {
		t.Fatal("invalid view accepted")
	}
}
