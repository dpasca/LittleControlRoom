package server

import (
	_ "embed"
	"net/http"
	"time"

	"lcroom/internal/config"
	"lcroom/internal/model"
	"lcroom/internal/service"
	"lcroom/internal/uisurface"
)

//go:embed templates/owner_boards.html
var ownerBoardsHTML string

type ownerBoardInventory struct {
	Cards         []ownerCardLink            `json:"cards,omitempty"`
	SchemaVersion int                        `json:"schema_version"`
	AsOf          time.Time                  `json:"as_of"`
	Boards        []service.OwnerBoardStatus `json:"boards"`
}

type ownerBoardLink struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

type projectWithOwnerBoardLinks struct {
	model.ProjectSummary
	OwnerBoards []ownerBoardLink `json:"owner_boards,omitempty"`
}

// Attach configured links without polling the boards. A board belongs to
// its exact checkout, even when that checkout is part of a worktree family.
func projectsWithOwnerBoardLinks(projects []model.ProjectSummary, boards []config.OwnerBoard) []projectWithOwnerBoardLinks {
	linksByPath := make(map[string][]ownerBoardLink, len(boards))
	for _, board := range boards {
		linksByPath[board.ProjectPath] = append(linksByPath[board.ProjectPath], ownerBoardLink{
			ID: board.ID, Title: board.Title, URL: board.URL,
		})
	}
	result := make([]projectWithOwnerBoardLinks, len(projects))
	for i, project := range projects {
		result[i] = projectWithOwnerBoardLinks{ProjectSummary: project, OwnerBoards: linksByPath[project.Path]}
	}
	return result
}

func (s *Server) handleOwnerBoards(w http.ResponseWriter, r *http.Request) {
	if !requireGET(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	// Acceptance board links and Palace both run on the host. Keep their
	// content on loopback, including when LCR also serves paired LAN clients.
	if !mobileAuthRemoteIsLoopback(r.RemoteAddr) {
		http.Error(w, "Owner boards are available on the LCR host.", http.StatusForbidden)
		return
	}
	// The decision page never waits for a legacy service or reads its receipts.
	if r.URL.Path == "/boards" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(ownerBoardsHTML))
		return
	}
	cfg := s.svc.Config()
	projects, err := s.visibleBriefProjects(r.Context(), cfg)
	if err != nil {
		http.Error(w, "Could not read projects for owner boards.", http.StatusInternalServerError)
		return
	}
	visible := make(map[string]bool, len(projects))
	for _, project := range projects {
		visible[project.Path] = true
	}
	boards, err := s.svc.OwnerBoards(r.Context(), cfg.OwnerBoards, visible)
	if err != nil {
		http.Error(w, "Could not read owner board status.", http.StatusInternalServerError)
		return
	}
	inventory := ownerBoardInventory{SchemaVersion: 1, AsOf: time.Now().UTC(), Boards: boards}
	cards, err := s.svc.Store().OwnerCards(r.Context(), uisurface.CardPaths(projects))
	if err != nil {
		http.Error(w, "Cannot read reviews", 500)
		return
	}
	for _, c := range cards {
		inventory.Cards = append(inventory.Cards, ownerCardLink{ID: c.ID, Project: c.Project, Kind: c.Kind, Title: c.Title, State: c.State(), Due: c.Due, URL: "/boards#" + c.ID})
	}
	writeJSON(w, inventory)
	return
}
