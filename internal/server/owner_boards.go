package server

import (
	"bytes"
	_ "embed"
	"html/template"
	"net/http"
	"time"

	"lcroom/internal/config"
	"lcroom/internal/model"
	"lcroom/internal/service"
)

//go:embed templates/owner_boards.html
var ownerBoardsHTML string

var ownerBoardsTemplate = template.Must(template.New("owner-boards").Funcs(template.FuncMap{
	"label": ownerBoardLabel,
	"timestamp": func(t time.Time) string {
		return t.Local().Format("2 Jan 15:04 MST")
	},
}).Parse(ownerBoardsHTML))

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
	if r.URL.Path != "/boards" {
		cards, err := s.svc.Store().OwnerCards(r.Context(), visibleCardPaths(projects))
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
	var rendered bytes.Buffer
	if err := ownerBoardsTemplate.Execute(&rendered, inventory); err != nil {
		http.Error(w, "Could not render owner boards.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(rendered.Bytes())
}

func ownerBoardLabel(value string) string {
	switch value {
	case "decision":
		return "Decision"
	case "check":
		return "Playtest or check"
	case "owner_action":
		return "Action"
	case "assigned":
		return "Director assigned"
	case "handoff_pending":
		return "Director handoff in progress"
	case "session_unobserved":
		return "Director session missing from LCR"
	case "unassigned":
		return "No director assigned"
	case "unavailable":
		return "Director unavailable"
	case "active":
		return "Review notifications active"
	case "attention":
		return "Review watch needs attention"
	case "unregistered":
		return "Review notifications unregistered"
	case "awaiting_review":
		return "Awaiting director review"
	case "reviewed":
		return "Reviewed"
	case "canceled":
		return "Canceled"
	case "queued", "pending_enqueue", "queued_waiting":
		return "Notification queued"
	case "delivering":
		return "Notification delivering"
	case "delivered":
		return "Notification delivered"
	case "expired":
		return "Notification expired"
	case "failed":
		return "Notification failed"
	case "not_sent":
		return "Notification unsent"
	default:
		return value
	}
}
