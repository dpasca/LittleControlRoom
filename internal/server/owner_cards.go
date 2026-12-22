package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
	"lcroom/internal/projectbrief"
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

func visibleCardPaths(projects []model.ProjectSummary) []string {
	var paths []string
	for _, p := range projects {
		if p.InScope && !p.Archived && !p.WorktreePrivate {
			paths = append(paths, p.Path)
		}
	}
	return paths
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
	cards, err := s.svc.Store().OwnerCards(r.Context(), visibleCardPaths(projects))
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
	if r.URL.Query().Get("desk") == "1" {
		ctx := r.Context()
		st := s.svc.Store()
		paths := map[string]bool{}
		for _, path := range visibleCardPaths(projects) {
			paths[path] = true
		}

		followups := make(chan *ownerboard.Followups, 1)
		dir := s.svc.Config().DataDir
		go func() { followups <- deskFollowups(ctx, dir, projects) }()
		briefs, err := projectbrief.OpenNeeds(ctx, st, projects)
		if err != nil {
			payload["retained_paths"] = visibleCardPaths(projects)
		} else {
			payload["briefs"] = briefs
		}
		blocks, err := st.HumanBlocks(ctx)
		if err != nil {
			payload["retained_paths"] = visibleCardPaths(projects)
		} else {
			var requests []map[string]any
			for _, b := range blocks {
				if !paths[b.Project] {
					continue
				}
				// Request is the host's typed record key, not message text.
				route := "alt+w in LCR"
				if strings.HasPrefix(b.Request, "control:") {
					route = "ctrl+g in LCR"
				}
				requests = append(requests, map[string]any{"id": b.ID, "project": b.Project, "title": b.Message, "since": b.Since, "route": route})
			}
			payload["requests"] = requests
		}
		// Match the inventory's retained board coverage, including offline checkouts.
		for _, p := range projects {
			if !p.WorktreePrivate {
				paths[p.Path] = true
			}
		}
		boards, err := s.svc.OwnerBoards(ctx, s.svc.Config().OwnerBoards, paths)
		if err != nil {
			payload["retained_paths"] = visibleCardPaths(projects)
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
		if err == nil && !p.WorktreePrivate && !(p.CategoryPrivate && cfg.PrivacyMode) && !projectSummaryHidden(p, cfg.ExcludeProjectPatterns) {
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

func (s *Server) reviewSubmission(w http.ResponseWriter, r *http.Request) (ownerboard.Entry, bool) {
	if !allowBoardRequest(w, r) {
		return ownerboard.Entry{}, false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if !strings.EqualFold(r.Header.Get("Origin"), scheme+"://"+r.Host) || r.Header.Get("X-LCR-Board") != "1" || r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "Submit from the local review desk.", http.StatusForbidden)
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
	if err := s.svc.Store().AnswerOwnerCard(r.Context(), card.ID, answer); err != nil {
		http.Error(w, "Could not confirm this answer. Refresh to check the saved decision and media.", http.StatusConflict)
		return
	}
	writeJSON(w, map[string]any{"saved": true, "id": card.ID})
}
