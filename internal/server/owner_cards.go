package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"lcroom/internal/events"
	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
	"lcroom/internal/projectbrief"
	"lcroom/internal/uisurface"
)

// The read-only inventory exposes links and status to Palace, never answers,
// notes, filenames, or provider session identifiers.
type ownerCardLink struct {
	ID      string `json:"id"`
	Project string `json:"project_path"`
	Kind    string `json:"kind"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Due     string `json:"due,omitempty"`
	URL     string `json:"url"`
}

func allowBoardRequest(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	site := r.Header.Get("Sec-Fetch-Site")
	if !mobileAuthRemoteIsLoopback(r.RemoteAddr) || !ListenAddressIsLoopback(r.Host) ||
		(site != "" && site != "same-origin" && site != "none") || !sameOrigin(r) {
		http.Error(w, "Open the review desk on the LCR host.", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Server) handleOwnerCards(w http.ResponseWriter, r *http.Request) {
	if !allowBoardRequest(w, r) {
		return
	}
	if r.Header.Get("X-LCR-Board") != "1" {
		http.Error(w, "Use /boards", http.StatusForbidden)
		return
	}
	projects, err := s.visibleBriefProjects(r.Context(), s.svc.Config())
	if err != nil {
		http.Error(w, "Cannot check project visibility", 500)
		return
	}
	inbox := r.URL.Query().Get("inbox") == "1"
	list := s.svc.Store().OwnerCards
	if inbox {
		list = s.svc.Store().OpenOwnerCards
	}
	cards, err := list(r.Context(), uisurface.CardPaths(projects))
	if err != nil {
		http.Error(w, "Cannot read reviews", 500)
		return
	}
	visible := make(map[string]bool)
	for _, c := range cards {
		visible[c.ID] = true
	}
	for i, c := range cards {
		if !visible[c.DependsOn] {
			cards[i].DependsOn = ""
		}
	}
	payload := map[string]any{"cards": cards}
	if inbox {
		controls, err := s.deskControls(r, projects)
		if err != nil {
			http.Error(w, "Cannot verify pending confirmations", 500)
			return
		}
		legacy, err := s.svc.Store().ListProjectBriefs(r.Context(), uisurface.CardPaths(projects))
		hasLegacy := false
		for _, b := range legacy {
			var saved struct{ Text model.ProjectBriefText }
			if json.Unmarshal(b.Payload, &saved) != nil || saved.Text.Needs != nil {
				hasLegacy = true
				break
			}
		}
		var direct []string
		if id := r.Header.Get("X-LCR-Reply-Session"); id != "" {
			for _, c := range cards {
				if s.directChat(r, c) {
					direct = append(direct, c.ID)
				}
			}
		}
		writeJSON(w, map[string]any{"direct": direct, "compatibility": err != nil || hasLegacy || len(s.svc.Config().OwnerBoards) > 0, "cards": cards, "controls": controls, "user": s.svc.Config().UserLabel()})
		return
	}
	if r.URL.Query().Get("desk") == "1" {
		ctx := r.Context()
		st := s.svc.Store()
		paths := map[string]bool{}
		for _, path := range uisurface.CardPaths(projects) {
			paths[path] = true
		}

		followups := make(chan *ownerboard.Followups, 1)
		dir := s.svc.Config().DataDir
		go func() { followups <- deskFollowups(ctx, dir, projects) }()
		briefs, err := projectbrief.OpenNeeds(ctx, st, projects)
		if err != nil {
			payload["retained_paths"] = uisurface.CardPaths(projects)
		} else {
			payload["briefs"] = briefs
		}
		controls, err := s.deskControls(r, projects)
		if err != nil {
			payload["retained_paths"] = uisurface.CardPaths(projects)
		} else {
			payload["requests"] = controls
		}
		// Match the inventory's retained board coverage, including offline checkouts.
		for _, p := range projects {
			if !p.WorktreePrivate {
				paths[p.Path] = true
			}
		}
		boards, err := s.svc.OwnerBoards(ctx, s.svc.Config().OwnerBoards, paths)
		if err != nil {
			payload["retained_paths"] = uisurface.CardPaths(projects)
		} else {
			payload["boards"] = boards
		}
		if len(briefs) > 0 {
			payload["desk_links"] = deskBriefLinks(briefs, cards, boards, readDeskAliases(dir))
		}
		if feed := <-followups; feed != nil {
			payload["followups"] = feed
		}

	}
	writeJSON(w, payload)
}

func (s *Server) visibleOwnerCard(w http.ResponseWriter, r *http.Request) (ownerboard.Entry, bool) {
	ctx := r.Context()
	st, cfg := s.svc.Store(), s.svc.Config()
	card, err := st.OwnerCard(ctx, r.PathValue("id"))
	if err == nil {
		p, err := st.GetProjectSummary(ctx, card.Project, false)
		if err == nil && !p.WorktreePrivate && !(p.CategoryPrivate && cfg.PrivacyMode) && !uisurface.ProjectHidden(p, cfg.ExcludeProjectPatterns) {
			return card, true
		}
	}
	http.NotFound(w, r)
	return ownerboard.Entry{}, false
}

func (s *Server) handleOwnerMedia(w http.ResponseWriter, r *http.Request) {
	if !allowBoardRequest(w, r) {
		return
	}
	card, ok := s.visibleOwnerCard(w, r)
	if !ok {
		return
	}
	i, err := strconv.Atoi(r.PathValue("index"))
	if err != nil || i < 0 || i >= len(card.Attachments) || i >= len(card.Media) {
		http.NotFound(w, r)
		return
	}
	f, meta, err := card.Attachments[i].Open(card.Project)
	if err != nil {
		http.Error(w, "Preview unavailable", 410)
		return
	}
	defer f.Close()
	if meta != card.Media[i] {
		http.Error(w, "Preview changed", 409)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	w.Header().Set("Content-Type", meta.Type)
	http.ServeContent(w, r, "preview", time.Time{}, f)
}

func validDeskSubmission(w http.ResponseWriter, r *http.Request) bool {
	if !allowBoardRequest(w, r) {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if !strings.EqualFold(r.Header.Get("Origin"), scheme+"://"+r.Host) || r.Header.Get("X-LCR-Board") != "1" || r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "Submit from the local review desk.", http.StatusForbidden)
		return false
	}
	return true
}

func (s *Server) reviewSubmission(w http.ResponseWriter, r *http.Request) (ownerboard.Entry, bool) {
	if !validDeskSubmission(w, r) {
		return ownerboard.Entry{}, false
	}
	return s.visibleOwnerCard(w, r)
}

func (s *Server) handleOwnerComment(w http.ResponseWriter, r *http.Request) {
	card, ok := s.reviewSubmission(w, r)
	if !ok {
		return
	}
	var note struct {
		Comment  string `json:"comment"`
		Sequence int    `json:"sequence"`
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	d.DisallowUnknownFields()
	if d.Decode(&note) != nil || ensureJSONEOF(d) != nil || strings.TrimSpace(note.Comment) == "" || note.Sequence < 1 {
		http.Error(w, "Enter a comment.", 400)
		return
	}
	if err := s.svc.Store().CommentOwnerCard(r.Context(), card.ID, note.Comment, note.Sequence); err != nil {
		http.Error(w, "Comment not confirmed. Refresh and check the saved feedback.", 409)
		return
	}
	writeJSON(w, map[string]any{"saved": true, "id": card.ID})
}

// Only explicit replies in the original local channel can skip the extra
// dialog. Revalidate the live identity at submission, without a cached fallback.
func (s *Server) directChat(r *http.Request, c ownerboard.Entry) bool {
	if c.Impact != "" || len(c.Attachments) > 0 || len(c.Notes) > 0 || len(c.Questions) != 1 || !s.svc.Config().MobileInputEnabled {
		return false
	}
	s.mobileLiveMu.Lock()
	live := s.liveSessions
	s.mobileLiveMu.Unlock()
	if live == nil {
		return false
	}
	snap, ok := live.TrySessionSnapshot(c.Project)
	if !ok || snap.Closed || !snap.Started || snap.ThreadID == "" || snap.ProjectPath != c.Project {
		return false
	}
	current := uisurface.BuildLiveEngineerSession(snap, time.Now())
	return current.ID == r.Header.Get("X-LCR-Reply-Session") && c.AuthorSessionID == snap.ThreadID && string(c.AuthorProvider) == current.Provider
}

func (s *Server) handleOwnerAnswer(w http.ResponseWriter, r *http.Request) {
	card, ok := s.reviewSubmission(w, r)
	if !ok {
		return
	}
	var answer ownerboard.Answer
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
	d.DisallowUnknownFields()
	if d.Decode(&answer) != nil || ensureJSONEOF(d) != nil || card.ValidateAnswer(answer) != nil {
		http.Error(w, "Check your choices and comment.", http.StatusBadRequest)
		return
	}
	if r.Header.Get("X-LCR-Reply-Session") != "" && (!s.directChat(r, card) || answer.Comment != "") {
		http.Error(w, "Open the current decision before confirming.", 409)
		return
	}
	if err := s.svc.Store().AnswerOwnerCard(r.Context(), card.ID, answer); err != nil {
		http.Error(w, "Could not confirm this answer. Refresh to check the saved decision and media.", http.StatusConflict)
		return
	}
	writeJSON(w, map[string]any{"saved": true, "id": card.ID})
}

type deskControl struct {
	ID        int64     `json:"id"`
	Project   string    `json:"project"`
	Title     string    `json:"title"`
	Since     time.Time `json:"since"`
	Route     string    `json:"route"`
	Operation string    `json:"-"`
}

func (s *Server) deskControls(r *http.Request, projects []model.ProjectSummary) ([]deskControl, error) {
	blocks, err := s.svc.Store().HumanBlocks(r.Context())
	if err != nil || len(blocks) == 0 {
		return nil, err
	}
	paths, _, err := s.attentionScope(r.Context(), s.svc.Config(), projects)
	if err != nil {
		return nil, err
	}
	var controls []deskControl
	hidden := 0
	for _, b := range blocks {
		if !paths[b.Project] {
			if strings.HasPrefix(b.Request, "control:") {
				hidden++
			}
			continue
		}
		var op string
		route := "alt+w in LCR"
		if id, ok := strings.CutPrefix(b.Request, "control:"); ok {
			op, route = id, "ctrl+g in LCR"
		}
		controls = append(controls, deskControl{ID: b.ID, Project: b.Project, Title: b.Message, Operation: op, Since: b.Since, Route: route})
	}
	if hidden > 0 {
		controls = append(controls, deskControl{Title: fmt.Sprintf("Hidden or retired projects · %d pending", hidden), Route: "ctrl+g in LCR"})
	}
	return controls, nil
}

// Request the existing exact Ctrl+G dialog. No web request can approve an operation.
func (s *Server) handleDeskControl(w http.ResponseWriter, r *http.Request) {
	if !validDeskSubmission(w, r) {
		return
	}
	projects, err := s.visibleBriefProjects(r.Context(), s.svc.Config())
	if err != nil {
		http.Error(w, "Cannot verify project", 500)
		return
	}
	controls, err := s.deskControls(r, projects)
	if err != nil {
		http.Error(w, "Cannot verify confirmation", 500)
		return
	}
	for _, c := range controls {
		if c.ID > 0 && strconv.FormatInt(c.ID, 10) == r.PathValue("id") {
			s.svc.Bus().Publish(events.Event{Type: events.ControlReviewRequested, At: time.Now(), ProjectPath: c.Project, Payload: map[string]string{"operation_id": c.Operation, "block_id": strconv.FormatInt(c.ID, 10)}})
			writeJSON(w, map[string]bool{"requested": true})
			return
		}
	}
	http.Error(w, "Confirmation no longer available. Refresh the desk.", 409)
}

// A board link, operator mapping or changed author needs reconciliation.
// Never manufacture a vote by interpreting a title or a chat transcript.
func (s *Server) migrateDesk(ctx context.Context) error {
	cfg := s.svc.Config()
	projects, err := s.visibleBriefProjects(ctx, cfg)
	if err != nil {
		return err
	}
	briefs, err := projectbrief.OpenNeeds(ctx, s.svc.Store(), projects)
	if err != nil {
		return err
	}
	aliases := readDeskAliases(cfg.DataDir)
	for _, b := range briefs {
		if _, linked := briefAlias(b, aliases); linked {
			continue
		}
		if err := s.svc.Store().BindLegacyBrief(ctx, b); err != nil {
			return err
		}
	}
	return nil
}

// Both origins must lead to visible projects. Resolve nested workers once,
// denying cycles and explicit exclusions even for inventory-listed workspaces.
func deskPaths(projects []model.ProjectSummary, all map[string]model.ProjectSummary, tasks []model.AgentTask, private bool, patterns []string) map[string]bool {
	roots, paths := map[string]bool{}, map[string]bool{}
	for _, p := range uisurface.CardPaths(projects) {
		roots[p] = true
	}
	for _, p := range all {
		if !roots[p.Path] || p.WorktreePrivate || p.Archived || !p.InScope || private && p.CategoryPrivate || uisurface.ProjectHidden(p, patterns) {
			paths[p.Path] = false
		}
	}
	parents := map[string][]string{}
	for _, t := range tasks {
		w := t.WorkspacePath
		if w == "" {
			continue
		}
		if private && t.CategoryPrivate || uisurface.ProjectHidden(model.ProjectSummary{Path: w, Name: t.Title}, patterns) {
			paths[w] = false
		}
		for _, p := range []string{t.OriginProjectPath, t.OriginWorktreePath} {
			if p != "" && p != w {
				parents[w] = append(parents[w], p)
			}
		}
	}
	var allowed func(string) bool
	allowed = func(path string) bool {
		if ok, known := paths[path]; known {
			return ok
		}
		paths[path] = false
		for _, origin := range parents[path] {
			if !allowed(origin) {
				return false
			}
		}
		paths[path] = roots[path] || len(parents[path]) != 0
		return paths[path]
	}
	for path := range roots {
		allowed(path)
	}
	for path := range parents {
		allowed(path)
	}
	return paths
}
