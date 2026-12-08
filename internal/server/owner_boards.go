package server

import (
	"bytes"
	_ "embed"
	"html/template"
	"net/http"
	"time"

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
	SchemaVersion int                        `json:"schema_version"`
	AsOf          time.Time                  `json:"as_of"`
	Boards        []service.OwnerBoardStatus `json:"boards"`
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
