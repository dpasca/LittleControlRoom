package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/service"
	"lcroom/internal/store"
	"lcroom/internal/uisurface"
)

func TestHandlerServesMobileAppAndSemanticDashboard(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dataDir := t.TempDir()
	st, err := store.Open(filepath.Join(dataDir, "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	now := time.Now().Add(-5 * time.Minute)
	projectPath := "/tmp/mobile-demo"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:          projectPath,
		Name:          "Mobile demo",
		PresentOnDisk: true,
		InScope:       true,
		Status:        model.StatusActive,
		LastActivity:  now,
		RepoBranch:    "mobile-interface",
		RepoDirty:     true,
		AttentionReason: []model.AttentionReason{
			{Code: "review", Text: "Review the mobile surface", Weight: 20},
		},
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}
	category, err := st.CreateProjectCategory(ctx, "Mobile")
	if err != nil {
		t.Fatalf("create category: %v", err)
	}
	if err := st.SetResourceCategory(ctx, model.CategoryResourceProject, projectPath, category.ID); err != nil {
		t.Fatalf("assign category: %v", err)
	}

	cfg := config.Default()
	cfg.DataDir = dataDir
	cfg.DBPath = filepath.Join(dataDir, "little-control-room.sqlite")
	svc := service.New(cfg, st, events.NewBus(), nil)
	handler := New(svc).WithLiveSessions(fakeLiveSessionSource{
		ok: true,
		snapshot: codexapp.Snapshot{
			Provider:       codexapp.ProviderCodex,
			ProjectPath:    projectPath,
			ThreadID:       "dashboard-live",
			Started:        true,
			Busy:           true,
			Phase:          codexapp.SessionPhaseRunning,
			LastActivityAt: now,
			Entries: []codexapp.TranscriptEntry{
				{Kind: codexapp.TranscriptAgent, Text: "Monitoring the live mobile channel."},
			},
		},
	}).Handler(ctx)

	appRequest := httptest.NewRequest(http.MethodGet, "/", nil)
	appResponse := httptest.NewRecorder()
	handler.ServeHTTP(appResponse, appRequest)
	if appResponse.Code != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", appResponse.Code)
	}
	if !strings.Contains(appResponse.Body.String(), "Little Control Room") {
		t.Fatalf("GET / did not return the mobile shell: %s", appResponse.Body.String())
	}
	for _, id := range []string{"attention-count", "active-count", "all-count", "dashboard-live-channels", "command-button", "session-action-deck", "session-project-summary", "quick-panel-dialog", "transcript-mode", "session-follow-button", "session-composer", "session-message", "session-send-button"} {
		if !strings.Contains(appResponse.Body.String(), `id="`+id+`"`) {
			t.Fatalf("GET / missing monitoring control %q", id)
		}
	}
	if appResponse.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("GET / should set a content security policy")
	}
	if got, want := appResponse.Header().Get("Cache-Control"), "no-store"; got != want {
		t.Fatalf("GET / cache control = %q, want %q", got, want)
	}

	cssRequest := httptest.NewRequest(http.MethodGet, "/app.css", nil)
	cssResponse := httptest.NewRecorder()
	handler.ServeHTTP(cssResponse, cssRequest)
	if cssResponse.Code != http.StatusOK {
		t.Fatalf("GET /app.css status = %d, want 200", cssResponse.Code)
	}
	if got, want := cssResponse.Header().Get("Cache-Control"), "no-store"; got != want {
		t.Fatalf("GET /app.css cache control = %q, want %q", got, want)
	}
	css := cssResponse.Body.String()
	transcriptRuleStart := strings.Index(css, ".transcript-entry-text {")
	if transcriptRuleStart < 0 {
		t.Fatal("mobile CSS is missing the transcript text rule")
	}
	transcriptRuleEnd := strings.Index(css[transcriptRuleStart:], "}")
	if transcriptRuleEnd < 0 {
		t.Fatal("mobile CSS transcript text rule is incomplete")
	}
	transcriptRule := css[transcriptRuleStart : transcriptRuleStart+transcriptRuleEnd]
	if strings.Contains(transcriptRule, "ui-monospace") || !strings.Contains(transcriptRule, "ui-sans-serif") {
		t.Fatalf("transcript text should use a proportional font stack: %s", transcriptRule)
	}
	if !strings.Contains(css, ".markdown-body table") || !strings.Contains(css, "width: max-content") {
		t.Fatal("mobile CSS should preserve readable, horizontally scrollable Markdown tables")
	}

	dashboardRequest := httptest.NewRequest(http.MethodGet, "/api/mobile/dashboard", nil)
	dashboardResponse := httptest.NewRecorder()
	handler.ServeHTTP(dashboardResponse, dashboardRequest)
	if dashboardResponse.Code != http.StatusOK {
		t.Fatalf("GET dashboard status = %d, body = %s", dashboardResponse.Code, dashboardResponse.Body.String())
	}
	var dashboard uisurface.DashboardSurface
	if err := json.Unmarshal(dashboardResponse.Body.Bytes(), &dashboard); err != nil {
		t.Fatalf("decode dashboard: %v", err)
	}
	if got, want := len(dashboard.Projects), 1; got != want {
		t.Fatalf("dashboard project count = %d, want %d", got, want)
	}
	if got, want := dashboard.Projects[0].CategoryName, "Mobile"; got != want {
		t.Fatalf("project category = %q, want %q", got, want)
	}
	if got, want := dashboard.Projects[0].Summary, "Working tree has local changes"; got != want {
		t.Fatalf("project summary = %q, want %q", got, want)
	}
	if got, want := len(dashboard.LiveSessions), 1; got != want {
		t.Fatalf("dashboard live session count = %d, want %d", got, want)
	}
	if got, want := dashboard.LiveSessions[0].ProjectName, "Mobile demo"; got != want {
		t.Fatalf("dashboard live session project = %q, want %q", got, want)
	}
	if !dashboard.LiveSessions[0].Live || dashboard.LiveSessions[0].Status.Label != "Working" {
		t.Fatalf("dashboard live session = %#v", dashboard.LiveSessions[0])
	}

	detailRequest := httptest.NewRequest(http.MethodGet, "/api/mobile/projects/detail?path="+projectPath, nil)
	detailResponse := httptest.NewRecorder()
	handler.ServeHTTP(detailResponse, detailRequest)
	if detailResponse.Code != http.StatusOK {
		t.Fatalf("GET detail status = %d, body = %s", detailResponse.Code, detailResponse.Body.String())
	}
	var detail uisurface.ProjectDetailSurface
	if err := json.Unmarshal(detailResponse.Body.Bytes(), &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if got, want := detail.Project.Path, projectPath; got != want {
		t.Fatalf("detail project path = %q, want %q", got, want)
	}
	for _, block := range detail.Blocks {
		if block.Label == "Attention" || block.Label == "Attention score" {
			t.Fatalf("detail surface contains redundant attention-total block: %#v", block)
		}
	}
}

func TestFilterMobileDashboardProjectsMatchesDesktopTabs(t *testing.T) {
	t.Parallel()
	projects := []model.ProjectSummary{
		{Path: "/tmp/scoped", InScope: true},
		{Path: "/tmp/manual", ManuallyAdded: true},
		{Path: "/tmp/archived", Archived: true},
		{Path: "/tmp/outside"},
	}

	filtered := filterMobileDashboardProjects(projects)
	if got, want := len(filtered), 3; got != want {
		t.Fatalf("filtered count = %d, want %d", got, want)
	}
	for i, want := range []string{"/tmp/scoped", "/tmp/manual", "/tmp/archived"} {
		if filtered[i].Path != want {
			t.Fatalf("filtered[%d].Path = %q, want %q", i, filtered[i].Path, want)
		}
	}
}

func TestHandlerRejectsPrivateProjectInPrivacyMode(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dataDir := t.TempDir()
	st, err := store.Open(filepath.Join(dataDir, "little-control-room.sqlite"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	projectPath := "/tmp/private-mobile-demo"
	if err := st.UpsertProjectState(ctx, model.ProjectState{
		Path:          projectPath,
		Name:          "Private mobile demo",
		PresentOnDisk: true,
		InScope:       true,
		Status:        model.StatusIdle,
		UpdatedAt:     time.Now(),
	}); err != nil {
		t.Fatalf("upsert project: %v", err)
	}
	category, err := st.CreateProjectCategory(ctx, "Private")
	if err != nil {
		t.Fatalf("create category: %v", err)
	}
	if _, err := st.SetProjectCategoryPrivate(ctx, category.Name, true); err != nil {
		t.Fatalf("mark category private: %v", err)
	}
	if err := st.SetResourceCategory(ctx, model.CategoryResourceProject, projectPath, category.ID); err != nil {
		t.Fatalf("assign category: %v", err)
	}

	cfg := config.Default()
	cfg.DataDir = dataDir
	cfg.DBPath = filepath.Join(dataDir, "little-control-room.sqlite")
	cfg.PrivacyMode = true
	handler := New(service.New(cfg, st, events.NewBus(), nil)).WithLiveSessions(fakeLiveSessionSource{
		ok: true,
		snapshot: codexapp.Snapshot{
			Provider:    codexapp.ProviderCodex,
			ProjectPath: projectPath,
			ThreadID:    "private-live",
			Started:     true,
			Busy:        true,
		},
	}).Handler(ctx)

	dashboardResponse := httptest.NewRecorder()
	handler.ServeHTTP(dashboardResponse, httptest.NewRequest(http.MethodGet, "/api/mobile/dashboard", nil))
	var dashboard uisurface.DashboardSurface
	if err := json.Unmarshal(dashboardResponse.Body.Bytes(), &dashboard); err != nil {
		t.Fatalf("decode dashboard: %v", err)
	}
	if len(dashboard.Projects) != 0 {
		t.Fatalf("private project leaked into dashboard: %#v", dashboard.Projects)
	}
	if len(dashboard.LiveSessions) != 0 {
		t.Fatalf("private live session leaked into dashboard: %#v", dashboard.LiveSessions)
	}

	detailResponse := httptest.NewRecorder()
	handler.ServeHTTP(detailResponse, httptest.NewRequest(http.MethodGet, "/api/mobile/projects/detail?path="+projectPath, nil))
	if detailResponse.Code != http.StatusNotFound {
		t.Fatalf("private detail status = %d, want 404", detailResponse.Code)
	}
}

func TestListenAddressValidation(t *testing.T) {
	t.Parallel()
	if err := ValidateListenAddress(DefaultListenAddress); err != nil {
		t.Fatalf("default listen address should be valid: %v", err)
	}
	if !ListenAddressIsLoopback(DefaultListenAddress) {
		t.Fatalf("default listen address should be loopback: %s", DefaultListenAddress)
	}
	if ListenAddressIsLoopback("0.0.0.0:7777") {
		t.Fatal("all-interface listen address should not be loopback")
	}
	if err := ValidateListenAddress("7777"); err == nil {
		t.Fatal("port-only listen address should be rejected")
	}
}

func TestStartBindsBeforeReturningAndStopsWithContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := config.Default()
	cfg.ConfigPath = filepath.Join(t.TempDir(), "config.toml")
	running, err := New(service.New(cfg, nil, events.NewBus(), nil)).Start(ctx, "127.0.0.1:0")
	if err != nil {
		cancel()
		t.Fatalf("start server: %v", err)
	}

	client := &http.Client{Timeout: 2 * time.Second}
	response, err := client.Get(running.URL() + "/health")
	if err != nil {
		cancel()
		t.Fatalf("GET health: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		cancel()
		t.Fatalf("GET health status = %d, want 200", response.StatusCode)
	}
	var health map[string]string
	if err := json.NewDecoder(response.Body).Decode(&health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if health["status"] != "ok" || health["config_path"] != cfg.ConfigPath {
		t.Fatalf("GET health = %v, want status ok and config path %q", health, cfg.ConfigPath)
	}

	cancel()
	select {
	case <-running.Done():
	case <-time.After(2 * time.Second):
		_ = running.Close()
		t.Fatal("server did not stop after context cancellation")
	}
	if err := running.Wait(); err != nil {
		t.Fatalf("wait for server: %v", err)
	}
}

func TestStartReportsBindConflictSynchronously(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve port: %v", err)
	}
	defer listener.Close()

	running, err := New(nil).Start(context.Background(), listener.Addr().String())
	if err == nil {
		_ = running.Close()
		t.Fatal("start on occupied port should fail")
	}
	if running != nil {
		t.Fatal("start on occupied port returned a running server")
	}
	if !strings.Contains(err.Error(), "listen on") {
		t.Fatalf("bind error = %q, want explicit listen context", err)
	}
	if owner := fmt.Sprintf("PID %d", os.Getpid()); !strings.Contains(err.Error(), owner) {
		t.Fatalf("bind error = %q, want listener %s", err, owner)
	}
}

func TestStartRejectsPortHeldOnAnotherAddress(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name    string
		network string
		owner   string
		address string
	}{
		{"IPv6 loopback", "tcp6", "[::1]:0", "127.0.0.1"},
		{"IPv6 wildcard", "tcp6", "[::]:0", "127.0.0.1"},
		{"wildcard", "tcp", ":0", "127.0.0.1"},
		{"IPv4 loopback", "tcp4", "127.0.0.1:0", "::1"},
		{"IPv4 wildcard", "tcp4", "0.0.0.0:0", "127.0.0.1"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.network == "tcp6" || test.address == "::1" {
				probe, err := net.Listen("tcp6", "[::1]:0")
				if err != nil && (errors.Is(err, syscall.EAFNOSUPPORT) || errors.Is(err, syscall.EADDRNOTAVAIL)) {
					t.Skipf("IPv6 unavailable: %v", err)
				}
				if err != nil {
					t.Fatalf("probe IPv6: %v", err)
				}
				_ = probe.Close()
			}
			owner, err := net.Listen(test.network, test.owner)
			if err != nil {
				t.Fatalf("start existing listener: %v", err)
			}
			defer owner.Close()
			_, port, _ := net.SplitHostPort(owner.Addr().String())
			addr := net.JoinHostPort(test.address, port)
			running, err := New(nil).Start(context.Background(), addr)
			if running != nil {
				_ = running.Close()
				t.Fatalf("started a second listener at %s while %s was listening", addr, owner.Addr())
			}
			if !errors.Is(err, syscall.EADDRINUSE) || !strings.Contains(err.Error(), fmt.Sprintf("PID %d", os.Getpid())) {
				t.Fatalf("start error = %v, want address-in-use with listener PID", err)
			}
		})
	}
}

func TestHealthOmitsConfigPathForLANClients(t *testing.T) {
	cfg := config.Default()
	handler := New(service.New(cfg, nil, events.NewBus(), nil)).Handler(context.Background())
	request := httptest.NewRequest(http.MethodGet, "/health", nil)
	request.RemoteAddr = "192.168.0.8:54321"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	var health map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &health); err != nil {
		t.Fatalf("decode health: %v", err)
	}
	if health["status"] != "ok" || health["config_path"] != "" {
		t.Fatalf("LAN health = %v, want status ok without config path", health)
	}
}

func TestMobileHumanBlocksEphemeralListener(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	cfg := config.Default()
	cfg.DataDir = dir
	cfg.ExcludeProjectPatterns = nil
	svc := service.New(cfg, st, events.NewBus(), nil)
	b := model.HumanBlock{Project: "/store-worker", Key: "browser", SessionID: "worker-session", Provider: "codex", Request: "browser:sign-in", Message: "Sign in to Apple", URL: "https://example.org/login", Since: time.Now()}
	if err := st.RequestHumanBlock(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	task, err := st.CreateAgentTask(t.Context(), model.CreateAgentTaskInput{ID: "agt_stream", Title: "store worker", WorkspacePath: b.Project, Provider: "codex", OriginProjectPath: "/game", OriginWorktreePath: "/game-release"})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RecordAgentTaskEngineerSession(t.Context(), task.ID, task.Provider, b.SessionID); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(New(svc).Handler(t.Context()))
	defer srv.Close()
	res, err := srv.Client().Get(srv.URL + "/api/mobile/human-blocks")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var payload struct {
		Blocks []model.HumanBlock `json:"human_blocks"`
		Tasks  []map[string]any   `json:"agent_tasks"`
	}
	if err := json.NewDecoder(res.Body).Decode(&payload); err != nil || len(payload.Blocks) != 1 || payload.Blocks[0].SessionID != b.SessionID || payload.Tasks == nil {
		t.Fatalf("%d %+v %v", res.StatusCode, payload, err)
	}
	if len(payload.Tasks) != 1 {
		t.Fatal(payload.Tasks)
	}
	record := payload.Tasks[0]
	if record["id"] != task.ID || record["origin_project"] != "/game" || record["origin_worktree"] != "/game-release" || record["status"] != "needs_owner" || record["review_state"] != "needs_owner" || record["activity"] == nil {
		t.Fatal(record)
	}
	res, err = srv.Client().Post(srv.URL+"/api/mobile/human-blocks", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatal(res.StatusCode)
	}
}
