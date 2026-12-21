package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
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
	writeJSON(w, map[string]any{"cards": cards})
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

func (s *Server) handleOwnerAnswer(w http.ResponseWriter, r *http.Request) {
	if !allowBoardRequest(w, r) {
		return
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if !strings.EqualFold(r.Header.Get("Origin"), scheme+"://"+r.Host) || r.Header.Get("X-LCR-Board") != "1" || r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "Submit from the local review desk.", http.StatusForbidden)
		return
	}
	card, ok := s.visibleOwnerCard(w, r)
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
