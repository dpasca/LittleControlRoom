package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
	"lcroom/internal/service"
)

func TestDeskBriefLinks(t *testing.T) {
	const path = "/studio"
	ref := model.BoardItemRef{BoardID: "preview", ItemID: "question-1", ViewRevision: "rev1"}
	when := time.Now().UTC()
	dir := t.TempDir()
	raw, err := json.Marshal([]deskAlias{{CheckoutPath: path, RecordedAt: when, BoardItemRef: ref}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "owner-desk-links.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"paired", "offline", "unpaired", "legacy", "changed brief", "conflicting aliases", "changed version", "different card", "same id other board", "other checkout", "other author", "other provider", "handoff pending", "closed", "private board", "private brief", "missing revision"} {
		t.Run(name, func(t *testing.T) {
			b := &model.ProjectBrief{Provider: model.SessionSourceCodex, AuthorSessionID: "exact-session", CheckoutPath: path, RecordedAt: when, ProjectBriefText: model.ProjectBriefText{Needs: &model.ProjectBriefNeeds{Question: "Independent text", BoardItem: &ref}}}
			board := service.OwnerBoardStatus{ID: "preview", ProjectPath: path, Availability: "online", Director: service.OwnerBoardDirector{State: "assigned", Provider: model.SessionSourceCodex, SessionID: "exact-session", ProjectPath: path}, OpenCards: []ownerboard.Card{{ID: "question-1", ViewRevision: "rev1", Title: "Same title"}}}
			var aliases []deskAlias
			match := false
			switch name {
			case "paired":
				match = true
			case "offline":
				board.Availability = "unavailable"
				match = true
			case "unpaired":
				b.Needs.BoardItem = nil
				b.Needs.Question = "Same title"
			case "legacy", "changed brief", "conflicting aliases":
				b.Needs.BoardItem = nil
				aliases = readDeskAliases(dir)
				match = name == "legacy"
				if name == "changed brief" {
					b.RecordedAt = when.Add(time.Nanosecond)
				}
				if name == "conflicting aliases" {
					aliases = append(aliases, aliases[0])
				}
			case "changed version":
				board.OpenCards[0].ViewRevision = "rev2"
			case "different card":
				board.OpenCards[0].ID = "question-2"
			case "same id other board":
				board.ID = "other"
			case "other checkout":
				board.ProjectPath = "/other"
			case "other author":
				b.AuthorSessionID = "someone-else"
			case "other provider":
				b.Provider = model.SessionSourceClaudeCode
			case "handoff pending":
				board.Director.State = "handoff_pending"
			case "closed":
				board.OpenCards = nil
			case "missing revision":
				board.OpenCards[0].ViewRevision = ""
			}
			boards := []service.OwnerBoardStatus{board}
			briefs := []*model.ProjectBrief{b}
			if name == "private board" {
				boards = nil
			}
			if name == "private brief" {
				briefs = nil
			}
			got := deskBriefLinks(briefs, boards, aliases)
			if (len(got) == 1) != match || match && got[path] != ref {
				t.Fatal(got)
			}
			encoded, _ := json.Marshal(b)
			if strings.Contains(string(encoded), "exact-session") {
				t.Fatal("exposed author id")
			}
		})
	}
}
