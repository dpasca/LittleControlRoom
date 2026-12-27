package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"lcroom/internal/config"
	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/projectrun"
	"lcroom/internal/service"
	"lcroom/internal/sessionclassify"
	"lcroom/internal/uisurface"

	"github.com/gorilla/websocket"
)

type Server struct {
	deskOnly            bool
	svc                 *service.Service
	configPath          string
	liveSessions        LiveSessionSource
	runtimeManager      *projectrun.Manager
	mobileAuth          *MobileAuth
	mobileLiveMu        sync.Mutex
	mobileLiveSnapshots map[string]mobileLiveSnapshot
	mobileInputMu       sync.Mutex
	mobileInputRequests map[string]time.Time
}

type RunningServer struct {
	httpServer *http.Server
	listener   net.Listener
	address    string
	done       chan struct{}

	mu  sync.RWMutex
	err error
}

const DefaultListenAddress = config.DefaultMobileListenAddress

//go:embed web
var mobileWebFiles embed.FS

func New(svc *service.Service) *Server {
	s := &Server{svc: svc}
	if svc != nil {
		s.configPath = svc.Config().ConfigPath
	}
	return s
}

func (s *Server) WithMobileAuth(auth *MobileAuth) *Server {
	if s != nil {
		s.mobileAuth = auth
	}
	return s
}

// WithRuntimeManager shares the TUI's managed runtime registry with the
// mobile console. Sharing the same manager keeps both views consistent and
// prevents the phone from starting a second, invisible runtime registry.
func (s *Server) WithRuntimeManager(manager *projectrun.Manager) *Server {
	if s != nil {
		s.runtimeManager = manager
	}
	return s
}

func ValidateListenAddress(addr string) error {
	return config.ValidateMobileListenAddress(addr)
}

func ListenAddressIsLoopback(addr string) bool {
	return config.MobileListenAddressIsLoopback(addr)
}

// StartDesk exposes only the loopback desk when the mobile interface is disabled.
func (s *Server) StartDesk(ctx context.Context) (*RunningServer, error) {
	local := New(s.svc)
	local.deskOnly = true
	return local.Start(ctx, "127.0.0.1:0")
}

func (s *Server) Start(ctx context.Context, addr string) (*RunningServer, error) {
	if err := ValidateListenAddress(addr); err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	listener, err := listenExclusive(ctx, strings.TrimSpace(addr))
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", addr, err)
	}

	if s.svc != nil && s.svc.Store() != nil {
		go func() {
			if err := s.migrateDesk(ctx); err != nil {
				log.Printf("Decision desk migration incomplete, retained previous requests: %v", err)
			}
		}()
	}
	httpServer := &http.Server{
		Addr:              listener.Addr().String(),
		Handler:           s.Handler(ctx),
		ReadHeaderTimeout: 5 * time.Second,
	}
	running := &RunningServer{
		httpServer: httpServer,
		listener:   listener,
		address:    listener.Addr().String(),
		done:       make(chan struct{}),
	}

	go func() {
		err := httpServer.Serve(listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		running.mu.Lock()
		running.err = err
		running.mu.Unlock()
		close(running.done)
	}()

	go func() {
		select {
		case <-ctx.Done():
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := running.Shutdown(shutdownCtx); err != nil {
				_ = running.Close()
			}
		case <-running.done:
		}
	}()

	return running, nil
}

func (s *Server) Run(ctx context.Context, addr string) error {
	running, err := s.Start(ctx, addr)
	if err != nil {
		return err
	}
	return running.Wait()
}

func (s *RunningServer) Address() string {
	if s == nil {
		return ""
	}
	return s.address
}

func (s *RunningServer) URL() string {
	if s == nil || strings.TrimSpace(s.address) == "" {
		return ""
	}
	return "http://" + s.address
}

func (s *RunningServer) Done() <-chan struct{} {
	if s == nil {
		done := make(chan struct{})
		close(done)
		return done
	}
	return s.done
}

func (s *RunningServer) Wait() error {
	if s == nil {
		return nil
	}
	<-s.done
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.err
}

func (s *RunningServer) Shutdown(ctx context.Context) error {
	if s == nil || s.httpServer == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return s.httpServer.Shutdown(ctx)
}

func (s *RunningServer) Close() error {
	if s == nil || s.httpServer == nil {
		return nil
	}
	return s.httpServer.Close()
}

func (s *Server) Handler(ctx context.Context) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/boards", s.handleOwnerBoards)
	mux.HandleFunc("POST /api/owner-controls/{id}/open", s.handleDeskControl)
	mux.HandleFunc("GET /api/owner-cards", s.handleOwnerCards)
	mux.HandleFunc("GET /api/owner-cards/{id}/media/{index}", s.handleOwnerMedia)
	mux.HandleFunc("POST /api/owner-cards/{id}/answer", s.handleOwnerAnswer)
	mux.HandleFunc("POST /api/owner-cards/{id}/comment", s.handleOwnerComment)
	mux.HandleFunc("/api/owner-boards", s.handleOwnerBoards)
	if s.deskOnly {
		for _, name := range []string{"owner-boards.js", "owner-boards.css", "owner-desk-sw.js"} {
			mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				http.ServeFileFS(w, r, mobileWebFiles, "web/"+name)
			})
		}
		return securityHeaders(mux)
	}
	mux.HandleFunc("/health", s.handleHealth)
	mux.HandleFunc("/api/mobile/auth/status", s.handleMobileAuthStatus)
	mux.HandleFunc("/api/mobile/auth/pair", s.handleMobileAuthPair)
	mux.HandleFunc("/api/mobile/auth/logout", s.handleMobileAuthLogout)
	mux.Handle("/projects", s.protectMobile(http.HandlerFunc(s.handleProjects)))
	mux.Handle("/projects/detail", s.protectMobile(http.HandlerFunc(s.handleProjectDetail)))
	mux.Handle("/api/mobile/human-blocks", s.protectMobile(http.HandlerFunc(s.handleHumanBlocks)))
	mux.Handle("/api/mobile/dashboard", s.protectMobile(http.HandlerFunc(s.handleMobileDashboard)))
	mux.Handle("/api/mobile/search", s.protectMobile(http.HandlerFunc(s.handleChatSearch)))
	mux.Handle("/api/mobile/projects/detail", s.protectMobile(http.HandlerFunc(s.handleMobileProjectDetail)))
	mux.Handle("/api/mobile/projects/sessions", s.protectMobile(http.HandlerFunc(s.handleMobileProjectSessions)))
	mux.Handle("/api/mobile/projects/sidebar", s.protectMobile(http.HandlerFunc(s.handleMobileProjectSidebar)))
	mux.Handle("/api/mobile/projects/todos", s.protectMobile(http.HandlerFunc(s.handleMobileProjectTodos)))
	mux.Handle("/api/mobile/projects/todos/action", s.protectMobile(http.HandlerFunc(s.handleMobileProjectTodoAction)))
	mux.Handle("/api/mobile/projects/runtime", s.protectMobile(http.HandlerFunc(s.handleMobileProjectRuntime)))
	mux.Handle("/api/mobile/projects/runtime/action", s.protectMobile(http.HandlerFunc(s.handleMobileProjectRuntimeAction)))
	mux.Handle("/api/mobile/commands/suggestions", s.protectMobile(http.HandlerFunc(s.handleMobileCommandSuggestions)))
	mux.Handle("/api/mobile/commands/execute", s.protectMobile(http.HandlerFunc(s.handleMobileCommandExecute)))
	mux.Handle("/api/mobile/sessions/detail", s.protectMobile(http.HandlerFunc(s.handleMobileSessionDetail)))
	mux.Handle("/api/mobile/sessions/stream", s.protectMobile(http.HandlerFunc(s.handleMobileSessionStream)))
	mux.Handle("/api/mobile/sessions/input", s.protectMobile(http.HandlerFunc(s.handleMobileSessionInput)))
	mux.HandleFunc("/assets/operator-station.png", handleOperatorStationAsset)
	mux.Handle("/events/ws", s.protectMobile(s.handleEventsWS(ctx)))

	webRoot, err := fs.Sub(mobileWebFiles, "web")
	if err != nil {
		panic(fmt.Sprintf("mobile web assets: %v", err))
	}
	webHandler := http.FileServer(http.FS(webRoot))
	mux.Handle("/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		webHandler.ServeHTTP(w, r)
	}))
	return securityHeaders(mux)
}

func (s *Server) protectMobile(next http.Handler) http.Handler {
	if s == nil || s.mobileAuth == nil {
		return next
	}
	return s.mobileAuth.Protect(next)
}

func (s *Server) handleMobileAuthStatus(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	writeJSON(w, s.mobileAuth.status(r))
}

func (s *Server) handleMobileAuthPair(w http.ResponseWriter, r *http.Request) {
	s.mobileAuth.pair(w, r)
}

func (s *Server) handleMobileAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.mobileAuth.logout(w, r)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	health := map[string]string{"status": "ok"}
	if s.configPath != "" && mobileAuthRemoteIsLoopback(r.RemoteAddr) {
		health["config_path"] = s.configPath
	}
	writeJSON(w, health)
}

func (s *Server) handleProjects(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	includeHistorical := false
	switch strings.ToLower(strings.TrimSpace(r.URL.Query().Get("historical"))) {
	case "1", "true", "yes", "y":
		includeHistorical = true
	}

	cfg := s.svc.Config()
	projects, err := s.visibleBriefProjects(r.Context(), cfg)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	visible := make([]model.ProjectSummary, 0, len(projects))
	for _, project := range projects {
		if includeHistorical || (project.InScope && !project.Archived) {
			visible = append(visible, project)
		}
	}
	s.populateProjectBriefs(r.Context(), projects, visible)
	if mobileAuthRemoteIsLoopback(r.RemoteAddr) && len(cfg.OwnerBoards) > 0 {
		writeJSON(w, projectsWithOwnerBoardLinks(visible, cfg.OwnerBoards))
		return
	}
	writeJSON(w, visible)
}

func (s *Server) handleProjectDetail(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	path := r.URL.Query().Get("path")
	if path == "" {
		http.Error(w, "missing path query param", http.StatusBadRequest)
		return
	}
	detail, err := s.svc.Store().GetProjectDetail(r.Context(), path, 50)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	cfg := s.svc.Config()
	if projectSummaryHidden(detail.Summary, cfg.ExcludeProjectPatterns) || (cfg.PrivacyMode && detail.Summary.CategoryPrivate) {
		http.Error(w, "project not found", http.StatusNotFound)
		return
	}
	writeJSON(w, detail)
}

func (s *Server) handleMobileDashboard(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	cfg := s.svc.Config()
	projects, err := s.visibleBriefProjects(r.Context(), cfg)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	categories, err := s.svc.Store().ListProjectCategories(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	visible := filterMobileDashboardProjects(projects)
	s.populateProjectBriefs(r.Context(), projects, visible)
	now := time.Now()
	surface := uisurface.BuildDashboard(visible, categories, uisurface.BuildOptions{
		Now:             now,
		StuckThreshold:  sessionclassify.EffectiveAssessmentStallThreshold(cfg.ActiveThreshold, cfg.StuckThreshold),
		HidePrivate:     cfg.PrivacyMode,
		IncludeArchived: true,
	})
	surface.LiveSessions = s.mobileDashboardLiveSessions(surface.Projects, now)
	writeJSON(w, surface)
}

func filterMobileDashboardProjects(projects []model.ProjectSummary) []model.ProjectSummary {
	filtered := make([]model.ProjectSummary, 0, len(projects))
	for _, project := range projects {
		if project.Archived || project.InScope || project.ManuallyAdded {
			filtered = append(filtered, project)
		}
	}
	return filtered
}

func (s *Server) handleMobileProjectDetail(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	path := strings.TrimSpace(r.URL.Query().Get("path"))
	if path == "" {
		http.Error(w, "missing path query param", http.StatusBadRequest)
		return
	}
	detail, err := s.svc.Store().GetProjectDetail(r.Context(), path, 0)
	if err != nil {
		http.Error(w, "project not found", http.StatusNotFound)
		return
	}
	cfg := s.svc.Config()
	if projectSummaryHidden(detail.Summary, cfg.ExcludeProjectPatterns) || (cfg.PrivacyMode && detail.Summary.CategoryPrivate) {
		http.Error(w, "project not found", http.StatusNotFound)
		return
	}
	writeJSON(w, uisurface.BuildProjectDetail(detail, uisurface.BuildOptions{
		Now:            time.Now(),
		StuckThreshold: sessionclassify.EffectiveAssessmentStallThreshold(cfg.ActiveThreshold, cfg.StuckThreshold),
	}))
}

func (s *Server) handleEventsWS(ctx context.Context) http.HandlerFunc {
	upgrader := websocket.Upgrader{
		CheckOrigin: sameOrigin,
	}

	return func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()

		evtCh, unsub := s.svc.Bus().Subscribe(256)
		defer unsub()

		for {
			select {
			case <-ctx.Done():
				_ = conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "server shutting down"))
				return
			case evt, ok := <-evtCh:
				if !ok {
					return
				}
				if err := conn.WriteJSON(evt); err != nil {
					return
				}
			}
		}
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		http.Error(w, fmt.Sprintf("encode response: %v", err), http.StatusInternalServerError)
	}
}

func requireGET(w http.ResponseWriter, r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	w.Header().Set("Allow", http.MethodGet)
	http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	return false
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src 'self' ws: wss:; img-src 'self' data:; style-src 'self'; script-src 'self'; base-uri 'none'; frame-ancestors 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func sameOrigin(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(parsed.Host, r.Host)
}

func filterProjectSummariesByName(projects []model.ProjectSummary, excludeProjectPatterns []string) []model.ProjectSummary {
	if len(projects) == 0 || len(excludeProjectPatterns) == 0 {
		return projects
	}
	filtered := make([]model.ProjectSummary, 0, len(projects))
	for _, project := range projects {
		if projectSummaryHidden(project, excludeProjectPatterns) {
			continue
		}
		filtered = append(filtered, project)
	}
	return filtered
}

func filterPrivateProjectSummaries(projects []model.ProjectSummary) []model.ProjectSummary {
	filtered := make([]model.ProjectSummary, 0, len(projects))
	for _, project := range projects {
		if !project.CategoryPrivate {
			filtered = append(filtered, project)
		}
	}
	return filtered
}

func projectSummaryHidden(project model.ProjectSummary, excludeProjectPatterns []string) bool {
	if config.ProjectNameExcluded(project.Name, excludeProjectPatterns) {
		return true
	}
	base := filepath.Base(filepath.Clean(project.Path))
	if strings.EqualFold(strings.TrimSpace(base), strings.TrimSpace(project.Name)) {
		return false
	}
	return config.ProjectNameExcluded(base, excludeProjectPatterns)
}

var _ = events.Event{}

func (s *Server) handleHumanBlocks(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	ctx := r.Context()
	cfg := s.svc.Config()
	projects, err := s.visibleBriefProjects(ctx, cfg)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	st := s.svc.Store()
	blocks, err := st.HumanBlocks(ctx)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	visible, tasks, err := s.attentionScope(ctx, cfg, projects)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	restrict := cfg.PrivacyMode || len(cfg.ExcludeProjectPatterns) > 0
	results := []map[string]any{}
	now := time.Now()
	for _, t := range tasks {
		activity, err := st.AgentTaskActivity(ctx, t, now)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		t = t.DisplayState(activity, blocks)
		status, review := t.Status, t.ReviewState()
		results = append(results, map[string]any{"id": t.ID, "title": t.Title, "origin_project": t.OriginProjectPath, "origin_worktree": t.OriginWorktreePath, "status": status, "review_state": review, "activity": activity})
	}
	pending := blocks[:0]
	for _, b := range blocks {
		if !restrict || visible[b.Project] {
			pending = append(pending, b)
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, map[string]any{"human_blocks": pending, "agent_tasks": results})
}

func (s *Server) attentionScope(ctx context.Context, cfg config.AppConfig, projects []model.ProjectSummary) (map[string]bool, []model.AgentTask, error) {
	visible := map[string]bool{}
	for _, p := range projects {
		visible[p.Path] = true
	}
	tasks, err := s.svc.Store().ListAgentTasks(ctx, model.AgentTaskFilter{})
	if err != nil {
		return nil, nil, err
	}
	restrict := cfg.PrivacyMode || len(cfg.ExcludeProjectPatterns) > 0
	allowed := tasks[:0]
	for _, t := range tasks {
		if (cfg.PrivacyMode && t.CategoryPrivate) || (restrict && ((t.OriginProjectPath != "" && !visible[t.OriginProjectPath]) || (t.OriginWorktreePath != "" && !visible[t.OriginWorktreePath]))) {
			delete(visible, t.WorkspacePath)
			continue
		}
		visible[t.WorkspacePath] = true
		allowed = append(allowed, t)
	}
	return visible, allowed, nil
}
