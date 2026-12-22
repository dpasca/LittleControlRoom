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
			got := deskBriefLinks(briefs, nil, boards, aliases)
			if (len(got) == 1) != match || match && (len(got[path].Items) != 1 || got[path].Items[0] != ref) {
				t.Fatal(got)
			}
			encoded, _ := json.Marshal(b)
			if strings.Contains(string(encoded), "exact-session") {
				t.Fatal("exposed author id")
			}
		})
	}
}

func TestDeskNativeLink(t *testing.T) {
	brief := &model.ProjectBrief{Provider: model.SessionSourceCodex, AuthorSessionID: "author", CheckoutPath: "/one", RecordedAt: time.Now().UTC(),
		ProjectBriefText: model.ProjectBriefText{Needs: &model.ProjectBriefNeeds{OwnerCardID: "card_A"}}}
	card := ownerboard.Entry{Project: "/one", ID: "card_A", AuthorProvider: brief.Provider, AuthorSessionID: "author", Spec: ownerboard.Spec{Kind: "decision"}}
	for _, name := range []string{"paired", "other provider", "other checkout", "other author", "new version", "answered", "lagging", "upcoming", "hidden", "alias", "changed brief", "ambiguous"} {
		t.Run(name, func(t *testing.T) {
			c, b := card, *brief
			var aliases []deskAlias
			switch name {
			case "other provider":
				c.AuthorProvider = model.SessionSourceClaudeCode
			case "other checkout":
				c.Project = "/another"
			case "other author":
				c.AuthorSessionID = "other"
			case "new version":
				c.ID = "card_B"
			case "answered", "lagging":
				c.Answer = &ownerboard.Answer{}
				c.Answered = b.RecordedAt.Add(-time.Minute)
				if name == "lagging" {
					c.Answered = b.RecordedAt.Add(time.Minute)
				}
			case "upcoming":
				c.Kind = "upcoming"
			case "alias", "changed brief", "ambiguous":
				b.Needs = &model.ProjectBriefNeeds{}
				aliases = []deskAlias{{CheckoutPath: b.CheckoutPath, RecordedAt: b.RecordedAt, OwnerCardID: c.ID}}
				if name == "changed brief" {
					b.RecordedAt = b.RecordedAt.Add(time.Second)
				}
				if name == "ambiguous" {
					aliases[0].BoardID = "board"
				}
			}
			cards := []ownerboard.Entry{c}
			if name == "hidden" {
				cards = nil
			}
			got := deskBriefLinks([]*model.ProjectBrief{&b}, cards, nil, aliases)
			if (got[b.CheckoutPath].OwnerCardID == c.ID) != (name == "paired" || name == "alias" || name == "lagging") {
				t.Fatal(got)
			}
		})
	}
}

func TestDeskHostRelayAndCombinedBrief(t *testing.T) {
	b := &model.ProjectBrief{Provider: model.SessionSourceCodex, AuthorSessionID: "author", CheckoutPath: "/one", RecordedAt: time.Now().UTC(),
		ProjectBriefText: model.ProjectBriefText{Needs: &model.ProjectBriefNeeds{}}}
	source := service.OwnerBoardStatus{ID: "source", ProjectPath: "/one", Director: service.OwnerBoardDirector{ProjectPath: "/one", Provider: b.Provider, SessionID: "author", State: "assigned"}}
	dst := service.OwnerBoardStatus{ID: "target", ProjectPath: "/two", Director: service.OwnerBoardDirector{ProjectPath: "/two", Provider: b.Provider, SessionID: "recipient", State: "assigned"},
		OpenCards: []ownerboard.Card{{ID: "first", ViewRevision: "v1"}, {ID: "second", ViewRevision: "v1"}}}
	a := deskAlias{CheckoutPath: b.CheckoutPath, RecordedAt: b.RecordedAt, TargetCheckout: "/two", TargetSession: "recipient", TargetProvider: b.Provider,
		BoardItemRef: model.BoardItemRef{BoardID: "target", ItemID: "first", ViewRevision: "v1"}, AlsoItemIDs: []string{"second"}}
	check := func(want int) {
		t.Helper()
		got := deskBriefLinks([]*model.ProjectBrief{b}, nil, []service.OwnerBoardStatus{source, dst}, []deskAlias{a})
		if len(got["/one"].Items) != want {
			t.Fatal(got)
		}
	}
	check(2)
	dst.OpenCards[1].AnswerSaved = true
	check(0)
	a.AlsoItemIDs = nil
	check(1)
	source.Director.State = "pending"
	check(0)
	source.Director.State = "assigned"
	dst.Director.SessionID = "replacement"
	check(0)
	dst.Director.SessionID = "recipient"
	b.Needs.BoardItem = &a.BoardItemRef
	check(0)
}

func TestDeskReviewedBriefNeedsExactCurrentEvidence(t *testing.T) {
	now := time.Now().UTC()
	for _, name := range []string{"reviewed", "missing mapping", "new brief", "offline", "new owner", "old watch", "paused", "different event", "different item", "not delivered", "unreviewed", "old request", "reopened", "ambiguous", "mixed link"} {
		t.Run(name, func(t *testing.T) {
			b := &model.ProjectBrief{Provider: model.SessionSourceCodex, AuthorSessionID: "session", CheckoutPath: "/studio", RecordedAt: now, ProjectBriefText: model.ProjectBriefText{Needs: &model.ProjectBriefNeeds{Question: "Check the clip?"}}}
			a := deskAlias{CheckoutPath: b.CheckoutPath, RecordedAt: now, BoardItemRef: model.BoardItemRef{BoardID: "demo", ItemID: "clip"}, ReviewEventID: "event", ReviewItemID: "decision:clip"}
			board := service.OwnerBoardStatus{ID: "demo", ProjectPath: b.CheckoutPath, URL: "http://127.0.0.1:1234/", Availability: "online", ReviewWatch: "active", Director: service.OwnerBoardDirector{State: "assigned", Provider: b.Provider, SessionID: b.AuthorSessionID, ProjectPath: b.CheckoutPath}}
			r := service.OwnerBoardReceipt{CurrentWatch: true, ItemID: a.ReviewItemID, EventID: a.ReviewEventID, Delivery: "delivered", Review: "reviewed", RequestedAt: now.Add(time.Minute), ReviewedAt: now.Add(time.Hour)}
			switch name {
			case "missing mapping":
				a = deskAlias{}
			case "new brief":
				b.RecordedAt = now.Add(time.Second)
			case "offline":
				board.Availability = "unavailable"
			case "new owner":
				board.Director.SessionID = "other"
			case "old watch":
				r.CurrentWatch = false
			case "paused":
				board.ReviewWatch = "paused"
			case "different event":
				r.EventID = "other"
			case "different item":
				r.ItemID = "other"
			case "not delivered":
				r.Delivery = "expired"
			case "unreviewed":
				r.Review = "awaiting_review"
			case "old request":
				r.RequestedAt = now.Add(-time.Minute)
			case "reopened":
				board.OpenCards = []ownerboard.Card{{ID: "clip"}}
			case "ambiguous":
				board.Receipts = []service.OwnerBoardReceipt{r}
			case "mixed link":
				a.ViewRevision = "v1"
			}
			board.Receipts = append(board.Receipts, r)
			got := deskBriefLinks([]*model.ProjectBrief{b}, nil, []service.OwnerBoardStatus{board}, []deskAlias{a})[b.CheckoutPath].Receipt
			if name == "reviewed" {
				if got == nil || got.EventID != "event" || got.URL != board.URL+"#clip" {
					t.Fatal(got)
				}
			} else if got != nil {
				t.Fatal("hid unverified question", got)
			}
		})
	}
}
