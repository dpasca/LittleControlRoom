package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/service"
)

// For already recorded briefs only. An operator-reviewed mapping is tied to
// one exact brief snapshot. A new brief must carry its own structured link.
type deskAlias struct {
	CheckoutPath string    `json:"checkout_path"`
	RecordedAt   time.Time `json:"recorded_at"`
	model.BoardItemRef
}

func readDeskAliases(dir string) []deskAlias {
	if dir == "" {
		return nil
	}
	path := filepath.Join(dir, "owner-desk-links.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64<<10 {
		return nil
	}
	body, err := os.ReadFile(path)
	var aliases []deskAlias
	if err != nil || json.Unmarshal(body, &aliases) != nil {
		return nil
	}
	return aliases
}

// Bind only after both inputs have passed the desk's visibility checks.
// Neither a shared project nor similar wording is evidence of identity.
func deskBriefLinks(briefs []*model.ProjectBrief, boards []service.OwnerBoardStatus, aliases []deskAlias) map[string]model.BoardItemRef {
	result := make(map[string]model.BoardItemRef)
	for _, b := range briefs {
		if b.Needs == nil || b.Needs.Check != nil || b.AuthorSessionID == "" || b.RecordedAt.IsZero() {
			continue
		}
		ref := b.Needs.BoardItem
		if ref == nil {
			for i := range aliases {
				a := &aliases[i]
				if a.CheckoutPath != b.CheckoutPath || !a.RecordedAt.Equal(b.RecordedAt) {
					continue
				}
				if ref != nil {
					ref = nil
					break
				}
				ref = &a.BoardItemRef
			}
		}
		if ref == nil || !control.ValidBoardIdentifier(ref.ViewRevision) {
			continue
		}
		for _, board := range boards {
			d := board.Director
			if board.ID != ref.BoardID || board.ProjectPath != b.CheckoutPath || d.State != "assigned" ||
				d.ProjectPath != b.CheckoutPath || d.Provider != b.Provider || d.SessionID != b.AuthorSessionID {
				continue
			}
			for _, c := range board.OpenCards {
				if c.ID == ref.ItemID && !c.AnswerSaved && c.ViewRevision == ref.ViewRevision {
					result[b.CheckoutPath] = *ref
				}
			}
		}
	}
	return result
}
