package tui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"lcroom/internal/codexapp"
	"lcroom/internal/commands"
	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/service"
	"lcroom/internal/store"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

type tuiScratchTaskTitleAssessorFunc func(context.Context, service.ScratchTaskTitleAssessmentInput) (service.ScratchTaskTitleAssessment, error)

func (f tuiScratchTaskTitleAssessorFunc) AssessScratchTaskTitle(ctx context.Context, input service.ScratchTaskTitleAssessmentInput) (service.ScratchTaskTitleAssessment, error) {
	return f(ctx, input)
}

func TestDispatchNewTaskCommandOpensProviderDialogBeforeCreate(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.ScratchRoot = filepath.Join(t.TempDir(), "tasks")
	svc := service.New(cfg, st, events.NewBus(), nil)
	m := New(ctx, svc)

	updated, cmd := m.dispatchCommand(commands.Invocation{
		Kind:   commands.KindNewTask,
		Prompt: "answer Sarah about API docs",
	})
	got := updated.(Model)
	if cmd == nil || got.codexLaunchDefault == nil || !got.codexLaunchDefault.loading {
		t.Fatal("/new-task should look up the Codex default before confirmation")
	}
	if _, err := os.Stat(cfg.ScratchRoot); !os.IsNotExist(err) {
		t.Fatalf("scratch root should be absent before confirmation, stat error = %v", err)
	}
	if got.newTaskDialog == nil {
		t.Fatalf("/new-task should open the provider dialog")
	}
	if got.newTaskDialog.Provider != codexapp.ProviderCodex {
		t.Fatalf("default dialog provider = %q, want Codex", got.newTaskDialog.Provider)
	}
	category, err := st.CreateProjectCategory(ctx, "Private")
	if err != nil {
		t.Fatalf("create category: %v", err)
	}
	oldTask := model.ProjectSummary{
		Path: filepath.Join(cfg.ScratchRoot, "old-task"), Name: "Old task",
		Kind: model.ProjectKindScratchTask, CategoryID: category.ID, PresentOnDisk: true, InScope: true, ManuallyAdded: true,
	}
	got.archiveMode = projectArchiveCategory
	got.selectedCategoryID = category.ID
	got.projectCategories = []model.ProjectCategory{category}
	got.allProjects = []model.ProjectSummary{oldTask}
	got.rebuildProjectList(oldTask.Path)
	got.projectsReloadInFlight = true
	if !strings.Contains(got.status, "New task dialog open") {
		t.Fatalf("status = %q, want dialog status", got.status)
	}

	updated, cmd = got.updateNewTaskDialogMode(tea.KeyMsg{Type: tea.KeyEnter})
	got = updated.(Model)
	if cmd == nil {
		t.Fatalf("Enter should start scratch task creation")
	}
	if got.status != "Creating scratch task..." {
		t.Fatalf("status = %q, want creation status", got.status)
	}

	rawMsg := cmd()
	msg, ok := rawMsg.(newTaskResultMsg)
	if !ok {
		t.Fatalf("command returned %T, want newTaskResultMsg", rawMsg)
	}
	if msg.err != nil {
		t.Fatalf("create scratch task error: %v", msg.err)
	}
	if msg.result.TaskName != "answer Sarah about API docs" {
		t.Fatalf("task name = %q, want request-derived name", msg.result.TaskName)
	}

	updated, _ = got.applyNewTaskResultMsg(msg)
	got = updated.(Model)
	if got.newTaskDialog == nil || !got.newTaskDialog.Submitting {
		t.Fatal("dialog should keep Enter from opening the old row while the list refreshes")
	}
	stale := projectsMsg{projects: []model.ProjectSummary{oldTask}, categories: []model.ProjectCategory{category}}
	updated, reload := got.Update(stale)
	got = updated.(Model)
	if reload == nil || got.currentSelectedProjectPath() != oldTask.Path {
		t.Fatalf("stale snapshot selection = %q, reload scheduled = %v", got.currentSelectedProjectPath(), reload != nil)
	}
	updated, cmd = got.Update(tea.KeyMsg{Type: tea.KeyEnter})
	got = updated.(Model)
	if cmd != nil || got.newTaskDialog == nil {
		t.Fatal("Enter should stay in the busy dialog until the new row is visible")
	}
	fresh := stale
	newTask, err := st.GetProjectSummary(ctx, msg.result.TaskPath, false)
	if err != nil {
		t.Fatalf("read created task: %v", err)
	}
	fresh.projects = append(fresh.projects, newTask)
	updated, _ = got.Update(fresh)
	got = updated.(Model)
	if got.newTaskDialog != nil || got.currentSelectedProjectPath() != msg.result.TaskPath {
		t.Fatalf("fresh snapshot should close the dialog and select %q, selected %q", msg.result.TaskPath, got.currentSelectedProjectPath())
	}
	if got.status != "Scratch task created and added to the list; Enter opens Codex" {
		t.Fatalf("status = %q, want created status", got.status)
	}
	if provider, ok := got.embeddedLaunchProviderOverride(msg.result.TaskPath); !ok || provider != codexapp.ProviderCodex {
		t.Fatalf("launch provider override = (%q, %v), want Codex true", provider, ok)
	}
}

func TestNewTaskDialogAssignsSelectedCategory(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	category, err := st.CreateProjectCategory(ctx, "Client")
	if err != nil {
		t.Fatalf("CreateProjectCategory() error = %v", err)
	}
	cfg := config.Default()
	cfg.ScratchRoot = filepath.Join(t.TempDir(), "tasks")
	svc := service.New(cfg, st, events.NewBus(), nil)
	m := New(ctx, svc)
	m.projectCategories = []model.ProjectCategory{category}
	m.archiveMode = projectArchiveCategory
	m.selectedCategoryID = category.ID

	updated, cmd := m.dispatchCommand(commands.Invocation{
		Kind:   commands.KindNewTask,
		Prompt: "answer Sarah about API docs",
	})
	got := updated.(Model)
	updated, cmd = got.updateNewTaskDialogMode(tea.KeyMsg{Type: tea.KeyEnter})
	got = updated.(Model)
	if cmd == nil {
		t.Fatalf("Enter should start scratch task creation")
	}
	rawMsg := cmd()
	msg, ok := rawMsg.(newTaskResultMsg)
	if !ok {
		t.Fatalf("command returned %T, want newTaskResultMsg", rawMsg)
	}
	if msg.err != nil {
		t.Fatalf("create scratch task error: %v", msg.err)
	}

	summary, err := st.GetProjectSummary(ctx, msg.result.TaskPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary() error = %v", err)
	}
	if summary.CategoryID != category.ID || summary.CategoryName != "Client" {
		t.Fatalf("category = %q/%q, want %q/Client", summary.CategoryID, summary.CategoryName, category.ID)
	}
}

func TestNewTaskDialogUsesMainCategoryFromArchivedTab(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	category, err := st.CreateProjectCategory(ctx, "Client")
	if err != nil {
		t.Fatalf("CreateProjectCategory() error = %v", err)
	}
	cfg := config.Default()
	cfg.ScratchRoot = filepath.Join(t.TempDir(), "tasks")
	svc := service.New(cfg, st, events.NewBus(), nil)
	m := New(ctx, svc)
	m.projectCategories = []model.ProjectCategory{category}
	m.archiveMode = projectArchiveArchived
	m.selectedCategoryID = category.ID

	updated, _ := m.dispatchCommand(commands.Invocation{
		Kind:   commands.KindNewTask,
		Prompt: "answer Sarah about API docs",
	})
	got := updated.(Model)
	updated, cmd := got.updateNewTaskDialogMode(tea.KeyMsg{Type: tea.KeyEnter})
	got = updated.(Model)
	if cmd == nil {
		t.Fatalf("Enter should start scratch task creation")
	}
	rawMsg := cmd()
	msg, ok := rawMsg.(newTaskResultMsg)
	if !ok {
		t.Fatalf("command returned %T, want newTaskResultMsg", rawMsg)
	}
	if msg.err != nil {
		t.Fatalf("create scratch task error: %v", msg.err)
	}

	summary, err := st.GetProjectSummary(ctx, msg.result.TaskPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary() error = %v", err)
	}
	if summary.CategoryID != "" || summary.CategoryName != "" {
		t.Fatalf("category = %q/%q, want Main from archived tab", summary.CategoryID, summary.CategoryName)
	}
}

func TestDispatchNewTaskCommandCanPreselectAssistant(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.ScratchRoot = filepath.Join(t.TempDir(), "tasks")
	svc := service.New(cfg, st, events.NewBus(), nil)
	m := New(ctx, svc)

	updated, cmd := m.dispatchCommand(commands.Invocation{
		Kind:      commands.KindNewTask,
		Prompt:    "answer Sarah about API docs",
		Assistant: "opencode",
	})
	got := updated.(Model)
	if got.newTaskDialog == nil {
		t.Fatalf("/new-task with assistant should open the provider dialog")
	}
	if got.newTaskDialog.Provider != codexapp.ProviderOpenCode {
		t.Fatalf("dialog provider = %q, want OpenCode", got.newTaskDialog.Provider)
	}

	updated, cmd = got.updateNewTaskDialogMode(tea.KeyMsg{Type: tea.KeyEnter})
	got = updated.(Model)
	if cmd == nil {
		t.Fatalf("Enter should start scratch task creation")
	}

	rawMsg := cmd()
	msg, ok := rawMsg.(newTaskResultMsg)
	if !ok {
		t.Fatalf("command returned %T, want newTaskResultMsg", rawMsg)
	}
	if msg.err != nil {
		t.Fatalf("create scratch task error: %v", msg.err)
	}

	updated, _ = got.applyNewTaskResultMsg(msg)
	got = updated.(Model)
	provider, ok := got.embeddedLaunchProviderOverride(msg.result.TaskPath)
	if !ok || provider != codexapp.ProviderOpenCode {
		t.Fatalf("launch provider override = (%q, %v), want OpenCode true", provider, ok)
	}
	if got.preferredEmbeddedProviderForProject(model.ProjectSummary{Path: msg.result.TaskPath}) != codexapp.ProviderOpenCode {
		t.Fatalf("fresh scratch task should prefer the explicit assistant")
	}
	summary, err := st.GetProjectSummary(ctx, msg.result.TaskPath, false)
	if err != nil {
		t.Fatalf("GetProjectSummary() error = %v", err)
	}
	if summary.PreferredSessionSource != model.SessionSourceOpenCode {
		t.Fatalf("persisted preferred source = %q, want %q", summary.PreferredSessionSource, model.SessionSourceOpenCode)
	}
	if fresh := (Model{}).preferredEmbeddedProviderForProject(summary); fresh != codexapp.ProviderOpenCode {
		t.Fatalf("fresh model preferred provider = %q, want OpenCode", fresh)
	}
	updated, _ = got.Update(projectsMsg{projects: []model.ProjectSummary{summary}})
	got = updated.(Model)
	if !strings.Contains(got.status, "Enter opens OpenCode") || got.currentSelectedProjectPath() != summary.Path {
		t.Fatalf("status = %q, selection = %q, want OpenCode launch hint and new task selected", got.status, got.currentSelectedProjectPath())
	}
}

func TestNewTaskDialogDefaultsToLastUsedProvider(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.ScratchRoot = filepath.Join(t.TempDir(), "tasks")
	svc := service.New(cfg, st, events.NewBus(), nil)
	m := New(ctx, svc)
	m.rememberEmbeddedProvider(codexapp.ProviderClaudeCode)

	updated, _ := m.dispatchCommand(commands.Invocation{
		Kind:   commands.KindNewTask,
		Prompt: "answer Sarah about API docs",
	})
	got := updated.(Model)
	if got.newTaskDialog == nil {
		t.Fatalf("/new-task should open the provider dialog")
	}
	if got.newTaskDialog.Provider != codexapp.ProviderClaudeCode {
		t.Fatalf("dialog provider = %q, want last-used Claude Code", got.newTaskDialog.Provider)
	}
	if got.newTaskDialog.ProviderDefaultLabel != "last used" {
		t.Fatalf("default label = %q, want last used", got.newTaskDialog.ProviderDefaultLabel)
	}
}

func TestNewTaskDialogUsesVerticalProviderSelection(t *testing.T) {
	t.Parallel()

	m := Model{
		newTaskDialog: &newTaskDialogState{
			Request:  "answer Sarah about API docs",
			Provider: codexapp.ProviderCodex,
		},
	}

	updated, cmd := m.updateNewTaskDialogMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'j'}})
	got := updated.(Model)
	if cmd != nil {
		t.Fatalf("j should only move the agent selection")
	}
	if got.newTaskDialog.Provider != codexapp.ProviderOpenCode {
		t.Fatalf("provider after j = %q, want OpenCode", got.newTaskDialog.Provider)
	}

	updated, _ = got.updateNewTaskDialogMode(tea.KeyMsg{Type: tea.KeyDown})
	got = updated.(Model)
	if got.newTaskDialog.Provider != codexapp.ProviderClaudeCode {
		t.Fatalf("provider after down = %q, want Claude Code", got.newTaskDialog.Provider)
	}

	updated, _ = got.updateNewTaskDialogMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'k'}})
	got = updated.(Model)
	if got.newTaskDialog.Provider != codexapp.ProviderOpenCode {
		t.Fatalf("provider after k = %q, want OpenCode", got.newTaskDialog.Provider)
	}

	updated, _ = got.updateNewTaskDialogMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	got = updated.(Model)
	if got.newTaskDialog.Provider != codexapp.ProviderOpenCode {
		t.Fatalf("provider after a = %q, want unchanged OpenCode", got.newTaskDialog.Provider)
	}

	rendered := ansi.Strip(got.renderNewTaskContent(72))
	if !strings.Contains(rendered, "↑↓/j/k") {
		t.Fatalf("rendered dialog = %q, want vertical selection hint", rendered)
	}
	if strings.Contains(rendered, "a/A") {
		t.Fatalf("rendered dialog = %q, should not advertise a/A agent cycling", rendered)
	}
	if !strings.Contains(rendered, "m") || !strings.Contains(rendered, "model") {
		t.Fatalf("rendered dialog = %q, want model picker hint", rendered)
	}
}

func TestNewTaskDialogModelPickerSavesProviderPreference(t *testing.T) {
	t.Parallel()

	models := []codexapp.ModelOption{
		{
			ID:                     "gpt-5",
			Model:                  "gpt-5",
			DisplayName:            "GPT-5",
			DefaultReasoningEffort: "medium",
			SupportedReasoningEfforts: []codexapp.ReasoningEffortOption{
				{ReasoningEffort: "medium", Description: "Balanced"},
				{ReasoningEffort: "high", Description: "More deliberate"},
			},
			IsDefault: true,
		},
		{
			ID:                     "gpt-5-codex",
			Model:                  "gpt-5-codex",
			DisplayName:            "GPT-5 Codex",
			DefaultReasoningEffort: "medium",
			SupportedReasoningEfforts: []codexapp.ReasoningEffortOption{
				{ReasoningEffort: "medium", Description: "Balanced"},
				{ReasoningEffort: "high", Description: "More deliberate"},
			},
		},
	}
	session := &fakeCodexSession{
		projectPath: "/tmp/live-codex",
		snapshot: codexapp.Snapshot{
			Provider:        codexapp.ProviderCodex,
			Started:         true,
			Model:           "gpt-5",
			ReasoningEffort: "medium",
		},
		models: models,
	}
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return session, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{Provider: codexapp.ProviderCodex, ProjectPath: session.projectPath}); err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	m := Model{
		codexManager: manager,
		newTaskDialog: &newTaskDialogState{
			Request:  "answer Sarah about API docs",
			Provider: codexapp.ProviderCodex,
		},
	}

	updated, cmd := m.updateNewTaskDialogMode(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'m'}})
	got := updated.(Model)
	if cmd == nil {
		t.Fatalf("m should load model choices")
	}
	if got.codexModelPicker == nil || !got.codexModelPicker.Loading || got.codexModelPicker.Target != codexModelPickerTargetNewTask {
		t.Fatalf("picker after m = %#v, want loading New Task picker", got.codexModelPicker)
	}
	rawMsg := cmd()
	listMsg, ok := rawMsg.(codexModelListMsg)
	if !ok {
		t.Fatalf("cmd() returned %T, want codexModelListMsg", rawMsg)
	}
	if listMsg.target != codexModelPickerTargetNewTask || listMsg.provider != codexapp.ProviderCodex {
		t.Fatalf("model list scope = (%q, %q), want New Task Codex", listMsg.target, listMsg.provider)
	}

	updated, _ = got.applyCodexModelListMsg(listMsg)
	got = updated.(Model)
	if got.codexModelPicker == nil || got.codexModelPicker.Loading {
		t.Fatalf("picker should be loaded, got %#v", got.codexModelPicker)
	}
	got.codexModelPicker.Focus = codexModelPickerFocusModels
	got.setCodexModelPickerModel(models[1], "high")
	updated, cmd = got.applyCodexModelPickerSelection()
	got = updated.(Model)
	if got.codexModelPicker != nil {
		t.Fatalf("picker should close after applying")
	}
	if got.newTaskDialog == nil {
		t.Fatalf("new task dialog should remain open")
	}
	pref, ok := got.embeddedModelPreference(codexapp.ProviderCodex)
	if !ok || pref.Model != "gpt-5-codex" || pref.Reasoning != "high" {
		t.Fatalf("embedded preference = %#v (ok=%v), want gpt-5-codex/high", pref, ok)
	}
	rendered := ansi.Strip(got.renderNewTaskContent(88))
	if !strings.Contains(rendered, "gpt-5-codex, high") {
		t.Fatalf("rendered dialog = %q, want selected model label", rendered)
	}
	if cmd == nil {
		t.Fatalf("applying a new preference should return a save command")
	}
}

func TestNewTaskDialogLCAgentReadinessUsesSavedXiaomiKey(t *testing.T) {
	t.Parallel()

	settings := config.EditableSettingsFromAppConfig(config.Default())
	settings.LCAgentProvider = "xiaomi"
	settings.XiaomiAPIKey = "test-xiaomi-key"
	settings.XiaomiBaseURL = config.AIBackendXiaomi.DefaultOpenAICompatibleBaseURL()
	m := Model{
		settingsBaseline: &settings,
		newTaskDialog: &newTaskDialogState{
			Request:  "check Xiaomi-backed LC agent setup",
			Provider: codexapp.ProviderLCAgent,
		},
	}

	rendered := ansi.Strip(m.renderNewTaskContent(88))
	if !strings.Contains(rendered, "LCAgent - ready") {
		t.Fatalf("rendered dialog = %q, want ready LCAgent state", rendered)
	}
	if !strings.Contains(rendered, "Xiaomi API key saved") {
		t.Fatalf("rendered dialog = %q, want saved Xiaomi key detail", rendered)
	}
	if strings.Contains(rendered, "XIAOMI_API_KEY is not configured") {
		t.Fatalf("rendered dialog = %q, should not claim saved Xiaomi key is missing", rendered)
	}
}

func TestVisibleScratchTaskPromptAutoRenamesTemporaryTask(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.ScratchRoot = filepath.Join(t.TempDir(), "tasks")
	svc := service.New(cfg, st, events.NewBus(), nil)
	svc.SetScratchTaskTitleAssessor(tuiScratchTaskTitleAssessorFunc(func(_ context.Context, input service.ScratchTaskTitleAssessmentInput) (service.ScratchTaskTitleAssessment, error) {
		if input.LatestUserPrompt != "Fix API docs login" {
			t.Fatalf("latest prompt = %q, want submitted prompt", input.LatestUserPrompt)
		}
		return service.ScratchTaskTitleAssessment{
			CandidateTitle: "Fix API docs login",
			Quality:        "high",
			Confidence:     0.9,
			Adopt:          true,
			KeepWatching:   false,
			Reason:         "specific implementation task",
			Model:          "unit-title-model",
		}, nil
	}))
	created, err := svc.CreateScratchTask(ctx, service.CreateScratchTaskRequest{})
	if err != nil {
		t.Fatalf("CreateScratchTask() error = %v", err)
	}

	session := &fakeCodexSession{
		projectPath: created.TaskPath,
		snapshot: codexapp.Snapshot{
			Provider: codexapp.ProviderCodex,
			Started:  true,
		},
	}
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return session, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: created.TaskPath}); err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	m := New(ctx, svc)
	m.codexManager = manager
	m.codexVisibleProject = created.TaskPath
	cmd := m.submitVisibleCodexCmd(codexDraft{Text: "Fix API docs login"})
	if cmd == nil {
		t.Fatalf("submitVisibleCodexCmd() returned nil")
	}
	rawMsg := cmd()
	msg, ok := rawMsg.(codexActionMsg)
	if !ok {
		t.Fatalf("command returned %T, want codexActionMsg", rawMsg)
	}
	if msg.err != nil {
		t.Fatalf("codex action error = %v", msg.err)
	}
	if !msg.renamedTask {
		t.Fatalf("renamedTask = false, want scratch task auto-rename")
	}

	detail, err := st.GetProjectDetail(ctx, created.TaskPath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() error = %v", err)
	}
	if detail.Summary.Name != "Fix API docs login" {
		t.Fatalf("stored name = %q, want prompt title", detail.Summary.Name)
	}
	content, err := os.ReadFile(filepath.Join(created.TaskPath, "TASK.md"))
	if err != nil {
		t.Fatalf("read TASK.md: %v", err)
	}
	if got := string(content); !strings.Contains(got, "# Fix API docs login") {
		t.Fatalf("TASK.md = %q, want renamed heading", got)
	}
}

func TestVisibleScratchTaskVagueFollowUpUsesEarlierPromptIntent(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.ScratchRoot = filepath.Join(t.TempDir(), "tasks")
	svc := service.New(cfg, st, events.NewBus(), nil)
	initialPrompt := "Find what is wasting disk space and ask before deleting anything."
	followUp := "Okay, let's clear the first batch."
	svc.SetScratchTaskTitleAssessor(tuiScratchTaskTitleAssessorFunc(func(_ context.Context, input service.ScratchTaskTitleAssessmentInput) (service.ScratchTaskTitleAssessment, error) {
		want := []string{initialPrompt, followUp}
		if strings.Join(input.UserPromptHistory, "\n") != strings.Join(want, "\n") {
			t.Fatalf("prompt history = %#v, want %#v", input.UserPromptHistory, want)
		}
		return service.ScratchTaskTitleAssessment{
			CandidateTitle: "Recover Disk Space Safely",
			Quality:        "high",
			Confidence:     0.95,
			Adopt:          true,
			Reason:         "initial prompt contains the task intent",
			Model:          "unit-title-model",
		}, nil
	}))
	created, err := svc.CreateScratchTask(ctx, service.CreateScratchTaskRequest{})
	if err != nil {
		t.Fatalf("CreateScratchTask() error = %v", err)
	}

	session := &fakeCodexSession{
		projectPath: created.TaskPath,
		snapshot: codexapp.Snapshot{
			Provider: codexapp.ProviderCodex,
			Started:  true,
			Entries: []codexapp.TranscriptEntry{
				{Kind: codexapp.TranscriptUser, Text: initialPrompt},
			},
		},
	}
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return session, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: created.TaskPath}); err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	m := New(ctx, svc)
	m.codexManager = manager
	m.codexVisibleProject = created.TaskPath
	msg, ok := m.submitVisibleCodexCmd(codexDraft{Text: followUp})().(codexActionMsg)
	if !ok {
		t.Fatalf("submit command returned unexpected message")
	}
	if msg.err != nil {
		t.Fatalf("codex action error = %v", msg.err)
	}
	if !msg.renamedTask {
		t.Fatal("vague follow-up should rename from earlier prompt intent")
	}
	detail, err := st.GetProjectDetail(ctx, created.TaskPath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() error = %v", err)
	}
	if detail.Summary.Name != "Recover Disk Space Safely" {
		t.Fatalf("stored name = %q, want history-derived title", detail.Summary.Name)
	}
}

func TestOpeningTemporaryScratchTaskBackfillsNameFromTranscript(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.ScratchRoot = filepath.Join(t.TempDir(), "tasks")
	svc := service.New(cfg, st, events.NewBus(), nil)
	prompt := "Find what is wasting disk space and ask before deleting anything."
	svc.SetScratchTaskTitleAssessor(tuiScratchTaskTitleAssessorFunc(func(_ context.Context, input service.ScratchTaskTitleAssessmentInput) (service.ScratchTaskTitleAssessment, error) {
		if len(input.UserPromptHistory) != 1 || input.UserPromptHistory[0] != prompt {
			t.Fatalf("prompt history = %#v, want transcript prompt", input.UserPromptHistory)
		}
		return service.ScratchTaskTitleAssessment{
			CandidateTitle: "Recover Disk Space Safely",
			Quality:        "high",
			Confidence:     0.95,
			Adopt:          true,
			Reason:         "transcript contains concrete task intent",
			Model:          "unit-title-model",
		}, nil
	}))
	created, err := svc.CreateScratchTask(ctx, service.CreateScratchTaskRequest{})
	if err != nil {
		t.Fatalf("CreateScratchTask() error = %v", err)
	}

	session := &fakeCodexSession{
		projectPath: created.TaskPath,
		snapshot: codexapp.Snapshot{
			Provider: codexapp.ProviderCodex,
			Started:  true,
			Entries: []codexapp.TranscriptEntry{
				{Kind: codexapp.TranscriptUser, Text: prompt},
			},
		},
	}
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return session, nil
	})
	m := New(ctx, svc)
	m.codexManager = manager
	cmd := m.openCodexSessionCmd(codexapp.LaunchRequest{ProjectPath: created.TaskPath})
	if cmd == nil {
		t.Fatal("openCodexSessionCmd() returned nil")
	}
	msg, ok := cmd().(codexSessionOpenedMsg)
	if !ok {
		t.Fatal("open command returned unexpected message")
	}
	if msg.err != nil {
		t.Fatalf("open error = %v", msg.err)
	}
	if !msg.renamedTask {
		t.Fatal("opening temporary task should backfill its title")
	}
}

func TestVisibleScratchTaskPromptAutoRenameUsesTextAroundCollapsedPaste(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	cfg := config.Default()
	cfg.ScratchRoot = filepath.Join(t.TempDir(), "tasks")
	svc := service.New(cfg, st, events.NewBus(), nil)
	svc.SetScratchTaskTitleAssessor(tuiScratchTaskTitleAssessorFunc(func(_ context.Context, input service.ScratchTaskTitleAssessmentInput) (service.ScratchTaskTitleAssessment, error) {
		if input.LatestUserPrompt != "summarize the failing config" {
			t.Fatalf("latest prompt = %q, want prompt text around collapsed paste", input.LatestUserPrompt)
		}
		return service.ScratchTaskTitleAssessment{
			CandidateTitle: "summarize the failing config",
			Quality:        "high",
			Confidence:     0.9,
			Adopt:          true,
			KeepWatching:   false,
			Reason:         "specific summary task",
			Model:          "unit-title-model",
		}, nil
	}))
	created, err := svc.CreateScratchTask(ctx, service.CreateScratchTaskRequest{})
	if err != nil {
		t.Fatalf("CreateScratchTask() error = %v", err)
	}

	session := &fakeCodexSession{
		projectPath: created.TaskPath,
		snapshot: codexapp.Snapshot{
			Provider: codexapp.ProviderCodex,
			Started:  true,
		},
	}
	manager := codexapp.NewManagerWithFactory(func(req codexapp.LaunchRequest, notify func()) (codexapp.Session, error) {
		return session, nil
	})
	if _, _, err := manager.Open(codexapp.LaunchRequest{ProjectPath: created.TaskPath}); err != nil {
		t.Fatalf("Open() error = %v", err)
	}

	pasted := strings.Repeat("raw log line that should not become the title\n", codexLargePasteLineThreshold-1) + "raw log line that should not become the title"
	token := codexPastedTextComposerToken(1, pasted)
	draft := codexDraft{
		Text: token + " summarize the failing config",
		PastedTexts: []codexPastedText{
			{Token: token, Text: pasted},
		},
	}

	m := New(ctx, svc)
	m.codexManager = manager
	m.codexVisibleProject = created.TaskPath
	cmd := m.submitVisibleCodexCmd(draft)
	if cmd == nil {
		t.Fatalf("submitVisibleCodexCmd() returned nil")
	}
	rawMsg := cmd()
	msg, ok := rawMsg.(codexActionMsg)
	if !ok {
		t.Fatalf("command returned %T, want codexActionMsg", rawMsg)
	}
	if msg.err != nil {
		t.Fatalf("codex action error = %v", msg.err)
	}
	if !msg.renamedTask {
		t.Fatalf("renamedTask = false, want scratch task auto-rename")
	}
	if len(session.submissions) != 1 {
		t.Fatalf("submissions = %d, want 1", len(session.submissions))
	}
	if got := session.submissions[0].TranscriptDisplayText(); got != pasted+" summarize the failing config" {
		t.Fatalf("display text should echo the expanded paste, got %q", got)
	}

	detail, err := st.GetProjectDetail(ctx, created.TaskPath, 5)
	if err != nil {
		t.Fatalf("GetProjectDetail() error = %v", err)
	}
	if detail.Summary.Name != "summarize the failing config" {
		t.Fatalf("stored name = %q, want prompt text around paste", detail.Summary.Name)
	}
	if strings.Contains(detail.Summary.Name, "pasted") || strings.Contains(detail.Summary.Name, "raw log line") {
		t.Fatalf("stored name = %q, should not use paste placeholder or pasted body", detail.Summary.Name)
	}
}

func TestCodexDraftTitleTextFallsBackToExpandedPasteOnlyPrompt(t *testing.T) {
	t.Parallel()

	pasted := "Fix chart legend on mobile\nUse the attached reproduction notes"
	token := codexPastedTextComposerToken(1, pasted)
	draft := codexDraft{
		Text: token,
		PastedTexts: []codexPastedText{
			{Token: token, Text: pasted},
		},
	}

	got := draft.titleText()
	if got != pasted {
		t.Fatalf("title text = %q, want expanded paste text", got)
	}
	if strings.Contains(got, "pasted]") {
		t.Fatalf("title text = %q, should not use collapsed paste placeholder", got)
	}
}
