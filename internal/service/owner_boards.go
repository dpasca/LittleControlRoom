package service

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"time"

	"lcroom/internal/config"
	"lcroom/internal/control"
	"lcroom/internal/model"
	"lcroom/internal/ownerboard"
	"lcroom/internal/store"
)

const ownerBoardRefreshInterval = 15 * time.Second

type OwnerBoardStatus struct {
	ID            string              `json:"id"`
	Title         string              `json:"title"`
	ProjectPath   string              `json:"project_path"`
	URL           string              `json:"url"`
	Availability  string              `json:"availability"`
	Problem       string              `json:"problem,omitempty"`
	LastCheckedAt time.Time           `json:"last_checked_at,omitzero"`
	LastSeenAt    time.Time           `json:"last_seen_at,omitzero"`
	Director      OwnerBoardDirector  `json:"director"`
	ReviewWatch   string              `json:"review_watch"`
	OpenCards     []ownerboard.Card   `json:"open_cards"`
	Receipts      []OwnerBoardReceipt `json:"receipts"`
}

type OwnerBoardDirector struct {
	State       string              `json:"state"`
	ProjectPath string              `json:"project_path,omitempty"`
	Provider    model.SessionSource `json:"provider,omitempty"`
	SessionID   string              `json:"session_id,omitempty"`
}

type OwnerBoardReceipt struct {
	CurrentWatch bool      `json:"-"`
	ItemID       string    `json:"item_id"`
	Title        string    `json:"title"`
	URL          string    `json:"url"`
	EventID      string    `json:"event_id,omitempty"`
	Review       string    `json:"review"`
	Delivery     string    `json:"delivery"`
	RequestedAt  time.Time `json:"requested_at,omitzero"`
	ReviewedAt   time.Time `json:"reviewed_at,omitzero"`
}

// OwnerBoards projects the same configured inventory for the owner page and
// Palace. The caller supplies projects it may expose, including retained
// boards whose worktree is currently offline.
func (s *Service) OwnerBoards(ctx context.Context, boards []config.OwnerBoard, visible map[string]bool) ([]OwnerBoardStatus, error) {
	entries := make([]config.OwnerBoard, 0, len(boards))
	for _, board := range boards {
		if visible[board.ProjectPath] {
			entries = append(entries, board)
		}
	}
	statuses := make([]OwnerBoardStatus, len(entries))
	failures := make([]error, len(entries))
	if len(entries) == 0 {
		return statuses, nil
	}

	// One reader refreshes the inventory at a time. Individual board reads
	// overlap, so availability checks do not stack when several boards are down.
	s.ownerBoardRefreshMu.Lock()
	defer s.ownerBoardRefreshMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var workers sync.WaitGroup
	for i, board := range entries {
		workers.Go(func() {
			statuses[i], failures[i] = s.ownerBoardStatus(ctx, board, visible)
		})
	}
	workers.Wait()
	for _, err := range failures {
		if err != nil {
			return nil, err
		}
	}
	return statuses, nil
}

func (s *Service) ownerBoardStatus(ctx context.Context, board config.OwnerBoard, visible map[string]bool) (OwnerBoardStatus, error) {
	observation, err := s.observeOwnerBoard(ctx, board)
	if err != nil {
		return OwnerBoardStatus{}, err
	}
	watch, err := s.store.OwnerBoardWatch(ctx, board.ProjectPath, board.ID)
	if err != nil {
		return OwnerBoardStatus{}, err
	}
	director, err := s.ownerBoardDirector(ctx, board, watch, visible)
	if err != nil {
		return OwnerBoardStatus{}, err
	}
	events, err := s.store.ListOwnerBoardReceipts(ctx, board.ProjectPath, board.ID)
	if err != nil {
		return OwnerBoardStatus{}, err
	}

	status := OwnerBoardStatus{
		ID: board.ID, Title: board.Title, ProjectPath: board.ProjectPath, URL: board.URL,
		Availability: "online", Problem: observation.Problem,
		LastCheckedAt: observation.LastCheckedAt, LastSeenAt: observation.LastSeenAt,
		Director: director, ReviewWatch: "unregistered",
		OpenCards: make([]ownerboard.Card, 0), Receipts: make([]OwnerBoardReceipt, 0),
	}
	if observation.Problem != "" {
		status.Availability = "unavailable"
	}
	if watch.ID != "" {
		status.ReviewWatch = string(watch.State)
	}
	status.addCardsAndReceipts(observation.Cards, events, watch.ID, time.Now())
	return status, nil
}

func (s *Service) observeOwnerBoard(ctx context.Context, board config.OwnerBoard) (store.OwnerBoardObservation, error) {
	key := board.ProjectPath + "\n" + board.URL + "\n" + strconv.FormatBool(board.LegacyAcceptance)
	observation, err := s.store.GetOwnerBoardObservation(ctx, board.ID, key)
	if err != nil {
		return observation, err
	}
	if elapsed := time.Since(observation.LastCheckedAt); elapsed >= 0 && elapsed < ownerBoardRefreshInterval {
		return observation, nil
	}
	cards, readErr := ownerboard.ReadAcceptance(ctx, board.URL, board.LegacyAcceptance)
	if err := ctx.Err(); err != nil {
		return observation, err
	}

	observation.LastCheckedAt = time.Now().UTC().Truncate(time.Second)
	if readErr != nil {
		observation.Problem = fmt.Sprintf("Board could not be read: %v", readErr)
	} else {
		observation.Problem = ""
		observation.Cards = cards
		observation.LastSeenAt = observation.LastCheckedAt
	}
	return observation, s.store.SaveOwnerBoardObservation(ctx, board.ID, key, observation)
}

func (s *Service) ownerBoardDirector(ctx context.Context, board config.OwnerBoard, watch control.BoardWatch, visible map[string]bool) (OwnerBoardDirector, error) {
	ref := store.EngineerSessionRef{
		ProjectPath: board.ProjectPath,
		Provider:    model.SessionSource(board.DirectorProvider),
		SessionID:   board.DirectorSessionID,
	}
	if watch.ID != "" {
		ref.Provider = model.SessionSource(watch.Provider)
		ref.SessionID = watch.TargetSessionID
	}
	if ref.SessionID == "" {
		return OwnerBoardDirector{State: "unassigned"}, nil
	}
	current, pending, err := s.store.ResolveEngineerSessionSuccessor(ctx, ref)
	if err != nil {
		return OwnerBoardDirector{}, err
	}
	if !visible[current.ProjectPath] {
		return OwnerBoardDirector{State: "unavailable"}, nil
	}
	director := OwnerBoardDirector{
		State: "assigned", ProjectPath: current.ProjectPath, Provider: current.Provider, SessionID: current.SessionID,
	}
	if pending {
		director.State = "handoff_pending"
		return director, nil
	}
	_, found, err := s.store.FindProjectSessionEvidence(ctx, current.ProjectPath, current.Provider, current.SessionID)
	if !found {
		director.State = "session_unobserved"
	}
	return director, err
}

func (status *OwnerBoardStatus) addCardsAndReceipts(cards []ownerboard.Card, events []control.BoardWatchEventStatus, watchID string, now time.Time) {
	titles := make(map[string]string, len(cards))
	for _, card := range cards {
		titles[card.ID] = card.Title
		if !card.AnswerSaved {
			status.OpenCards = append(status.OpenCards, card)
		}
	}
	hasReceipt := make(map[string]bool, len(events))
	for _, event := range events {
		hasReceipt[event.ItemID] = true
		title := titles[event.ItemID]
		if title == "" {
			title = event.ItemID
		}
		review := "awaiting_review"
		switch event.State {
		case control.BoardWatchEventReviewed:
			review = "reviewed"
		case control.BoardWatchEventCanceled:
			review = "canceled"
		}
		status.Receipts = append(status.Receipts, OwnerBoardReceipt{
			ItemID: event.ItemID, Title: title, URL: ownerboard.CardURL(status.URL, event.ItemID),
			CurrentWatch: watchID != "" && event.WatchID == watchID,
			EventID:      event.EventID, Review: review, Delivery: event.Delivery(now),
			RequestedAt: event.EventCreatedAt, ReviewedAt: event.ReviewedAt,
		})
	}
	for _, card := range cards {
		if card.AnswerSaved && !hasReceipt[card.ID] {
			status.Receipts = append(status.Receipts, OwnerBoardReceipt{
				ItemID: card.ID, Title: card.Title, URL: card.URL, Review: "unknown", Delivery: "unknown",
			})
		}
	}
}
