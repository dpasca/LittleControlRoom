package config

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"lcroom/internal/control"
)

const maxOwnerBoards = 32

// OwnerBoard identifies an acceptance board independently of the director
// session or review watch currently attached to it.
type OwnerBoard struct {
	ID                string           `toml:"id"`
	Title             string           `toml:"title"`
	ProjectPath       string           `toml:"project_path"`
	URL               string           `toml:"url"`
	LegacyAcceptance  bool             `toml:"legacy_acceptance,omitempty"`
	DirectorProvider  control.Provider `toml:"director_provider,omitempty"`
	DirectorSessionID string           `toml:"director_session_id,omitempty"`
}

func normalizeOwnerBoards(boards []OwnerBoard) error {
	if len(boards) > maxOwnerBoards {
		return fmt.Errorf("owner_boards allows at most %d boards", maxOwnerBoards)
	}
	seen := make(map[string]bool, len(boards))
	for i := range boards {
		board := &boards[i]
		if !control.ValidBoardIdentifier(board.ID) || seen[board.ID] {
			return fmt.Errorf("owner_boards[%d] needs a valid, unique id", i)
		}
		seen[board.ID] = true
		board.Title = strings.TrimSpace(board.Title)
		if board.Title == "" || len(board.Title) > 240 {
			return fmt.Errorf("owner board %q needs a title (at most 240 bytes)", board.ID)
		}
		if !filepath.IsAbs(board.ProjectPath) {
			return fmt.Errorf("owner board %q needs an absolute project_path", board.ID)
		}
		board.ProjectPath = filepath.Clean(board.ProjectPath)

		u, err := url.Parse(board.URL)
		if err != nil || !validOwnerBoardURL(u) {
			return fmt.Errorf("owner board %q needs an http:// loopback URL with an explicit port", board.ID)
		}
		u.Path = "/"
		board.URL = u.String()

		board.DirectorSessionID = strings.TrimSpace(board.DirectorSessionID)
		if board.DirectorProvider == "" && board.DirectorSessionID == "" {
			continue
		}
		if !control.ValidBoardIdentifier(board.DirectorSessionID) || !validBoardDirectorProvider(board.DirectorProvider) {
			return fmt.Errorf("owner board %q needs both an explicit director_provider and an exact director_session_id", board.ID)
		}
	}
	return nil
}

func validBoardDirectorProvider(provider control.Provider) bool {
	switch provider {
	case control.ProviderCodex, control.ProviderClaudeCode, control.ProviderOpenCode, control.ProviderLCAgent:
		return true
	default:
		return false
	}
}

func validOwnerBoardURL(u *url.URL) bool {
	if u == nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	port, err := strconv.Atoi(u.Port())
	return ip != nil && ip.IsLoopback() && err == nil && port > 0 && port <= 65535
}
