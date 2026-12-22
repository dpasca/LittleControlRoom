package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
	"lcroom/internal/service"
)

// For already recorded briefs only. An operator-reviewed mapping is tied to
// one exact brief snapshot. A new brief must carry its own structured link.
type deskAlias struct {
	CheckoutPath string    `json:"checkout_path"`
	RecordedAt   time.Time `json:"recorded_at"`
	model.BoardItemRef
	OwnerCardID    string              `json:"owner_card_id,omitempty"`
	AlsoItemIDs    []string            `json:"also_item_ids,omitempty"`
	TargetCheckout string              `json:"target_checkout,omitempty"`
	TargetProvider model.SessionSource `json:"target_provider,omitempty"`
	TargetSession  string              `json:"target_session,omitempty"`
}

// Send the browser only matched, visible identities, never session identifiers.
type deskLink struct {
	RecordedAt  time.Time            `json:"recorded_at"`
	OwnerCardID string               `json:"owner_card_id,omitempty"`
	Items       []model.BoardItemRef `json:"items,omitempty"`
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

func briefAlias(b *model.ProjectBrief, aliases []deskAlias) (deskAlias, bool) {
	if b.Needs == nil || b.Needs.Check != nil || b.AuthorSessionID == "" || b.Provider == "" || b.RecordedAt.IsZero() {
		return deskAlias{}, false
	}
	if b.Needs.BoardItem != nil {
		return deskAlias{BoardItemRef: *b.Needs.BoardItem}, b.Needs.OwnerCardID == ""
	}
	if b.Needs.OwnerCardID != "" {
		return deskAlias{OwnerCardID: b.Needs.OwnerCardID}, true
	}
	var match deskAlias
	for _, a := range aliases {
		if a.CheckoutPath == b.CheckoutPath && a.RecordedAt.Equal(b.RecordedAt) {
			if !match.RecordedAt.IsZero() {
				return deskAlias{}, false
			}
			match = a
		}
	}
	return match, !match.RecordedAt.IsZero()
}

func assigned(boards []service.OwnerBoardStatus, path string, provider model.SessionSource, session string) bool {
	for _, board := range boards {
		d := board.Director
		if board.ProjectPath == path && d.State == "assigned" && d.ProjectPath == path && d.Provider == provider && d.SessionID == session {
			return true
		}
	}
	return false
}

// A host-reviewed relay must pin both the source brief and the destination
// director. A brief writer can only link within their own checkout.
func (a deskAlias) boardItems(b *model.ProjectBrief, boards []service.OwnerBoardStatus) []model.BoardItemRef {
	path, provider, session := b.CheckoutPath, b.Provider, b.AuthorSessionID
	if a.TargetCheckout != "" || a.TargetProvider != "" || a.TargetSession != "" {
		if a.TargetCheckout == "" || a.TargetProvider == "" || a.TargetSession == "" || !assigned(boards, path, provider, session) {
			return nil
		}
		path, provider, session = a.TargetCheckout, a.TargetProvider, a.TargetSession
	}
	if !control.ValidBoardIdentifier(a.ViewRevision) {
		return nil
	}
	for _, board := range boards {
		d := board.Director
		if board.ID != a.BoardID || board.ProjectPath != path || d.ProjectPath != path || d.State != "assigned" || d.Provider != provider || d.SessionID != session {
			continue
		}
		open := map[string]bool{}
		for _, c := range board.OpenCards {
			if !c.AnswerSaved && c.ViewRevision == a.ViewRevision {
				open[c.ID] = true
			}
		}
		var items []model.BoardItemRef
		for _, id := range append([]string{a.ItemID}, a.AlsoItemIDs...) {
			if !open[id] {
				return nil
			}
			delete(open, id)
			items = append(items, model.BoardItemRef{BoardID: a.BoardID, ItemID: id, ViewRevision: a.ViewRevision})
		}
		return items
	}
	return nil
}

func deskBriefLinks(briefs []*model.ProjectBrief, cards []ownerboard.Entry, boards []service.OwnerBoardStatus, aliases []deskAlias) map[string]deskLink {
	result := make(map[string]deskLink)
	for _, b := range briefs {
		a, ok := briefAlias(b, aliases)
		if !ok {
			continue
		}
		if a.OwnerCardID == "" {
			if items := a.boardItems(b, boards); len(items) > 0 {
				result[b.CheckoutPath] = deskLink{RecordedAt: b.RecordedAt, Items: items}
			}
			continue
		}
		if a.BoardItemRef != (model.BoardItemRef{}) || len(a.AlsoItemIDs) != 0 || a.TargetCheckout != "" || a.TargetSession != "" || a.TargetProvider != "" {
			continue
		}
		for _, c := range cards {
			// An older, explicitly paired brief follows a saved answer to History.
			// Withdrawals and later requests do not establish an answer.
			resolved := c.Answer != nil && b.RecordedAt.Before(c.Answered)
			if c.ID == a.OwnerCardID && c.Project == b.CheckoutPath && c.AuthorProvider == b.Provider &&
				c.AuthorSessionID == b.AuthorSessionID && c.Kind != "upcoming" && (c.State() == "open" || resolved) {
				result[b.CheckoutPath] = deskLink{RecordedAt: b.RecordedAt, OwnerCardID: c.ID}
			}
		}
	}
	return result
}
