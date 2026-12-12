package service

import (
	"context"
	"log"
	"path/filepath"
	"strings"
	"time"

	"lcroom/internal/config"
	"lcroom/internal/model"
	"lcroom/internal/store"
)

const (
	chatSearchIndexInterval    = 30 * time.Second
	chatSearchBackfillInterval = 2 * time.Second
	chatSearchIndexPassBudget  = 8 * time.Second
	chatSearchCatchUpBudget    = 1500 * time.Millisecond
	chatSearchStartupDelay     = 5 * time.Second
)

// StartChatSearchIndexer keeps the cross-session chat search index current.
// Each pass reads only transcript bytes appended since the previous pass and
// is time-boxed, so a first backfill of old history is spread over many short
// passes, newest sessions first.
func (s *Service) StartChatSearchIndexer(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	timer := time.NewTimer(chatSearchStartupDelay)
	defer timer.Stop()
	backfill := model.ChatSearchIndexReport{}
	backfilling := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		report, err := s.refreshChatSearchIndex(ctx, time.Time{}, chatSearchIndexPassBudget, true)
		if err != nil && ctx.Err() == nil {
			log.Printf("Chat search index: %v", err)
		}
		next := chatSearchIndexInterval
		if report.BudgetExhausted {
			next = chatSearchBackfillInterval
			if !backfilling {
				backfilling = true
				backfill = model.ChatSearchIndexReport{}
				log.Printf("Chat search index: indexing %d pending sessions in the background", report.Pending)
			}
		}
		if backfilling {
			backfill.Indexed += report.Indexed
			backfill.MessagesAdded += report.MessagesAdded
			backfill.BytesRead += report.BytesRead
			backfill.Failed += report.Failed
			backfill.Duration += report.Duration
			if !report.BudgetExhausted {
				backfilling = false
				log.Printf("Chat search index: caught up (%d sessions, %d messages, %.1f MB read, %s of indexing work, %d unreadable)",
					backfill.Indexed, backfill.MessagesAdded, float64(backfill.BytesRead)/(1<<20), backfill.Duration.Round(time.Second), backfill.Failed)
			}
		}
		timer.Reset(next)
	}
}

// refreshChatSearchIndex runs one bounded indexing pass. With wait false it
// returns immediately when another pass is already running.
func (s *Service) refreshChatSearchIndex(ctx context.Context, since time.Time, budget time.Duration, wait bool) (model.ChatSearchIndexReport, error) {
	if wait {
		s.chatSearchMu.Lock()
	} else if !s.chatSearchMu.TryLock() {
		return model.ChatSearchIndexReport{}, nil
	}
	defer s.chatSearchMu.Unlock()
	return s.store.RefreshChatSearchIndex(ctx, store.ChatSearchRefreshOptions{ActiveSince: since, Budget: budget})
}

// SearchChats first folds in recent transcript changes (briefly, and only when
// no background pass is running), then queries the persisted index. Callers
// set HidePrivate from their privacy mode; configured project-name exclusions
// apply when the request has no explicit predicate.
func (s *Service) SearchChats(ctx context.Context, req model.ChatSearchRequest) (model.ChatSearchResponse, error) {
	catchUpSince := req.ActiveSince
	if catchUpSince.IsZero() {
		catchUpSince = time.Now().AddDate(0, 0, -model.DefaultChatSearchWindowDays)
	}
	if _, err := s.refreshChatSearchIndex(ctx, catchUpSince, chatSearchCatchUpBudget, false); err != nil && ctx.Err() == nil {
		log.Printf("Chat search catch-up: %v", err)
	}
	if req.ExcludeProject == nil {
		patterns := s.Config().ExcludeProjectPatterns
		if len(patterns) > 0 {
			req.ExcludeProject = func(name, path string) bool {
				return ChatSearchProjectExcluded(name, path, patterns)
			}
		}
	}
	return s.store.SearchChats(ctx, req)
}

// ChatSearchProjectExcluded mirrors the mobile server's project-name
// exclusion: the display name, or the folder name when it differs.
func ChatSearchProjectExcluded(name, path string, patterns []string) bool {
	if config.ProjectNameExcluded(name, patterns) {
		return true
	}
	base := filepath.Base(filepath.Clean(path))
	if strings.EqualFold(strings.TrimSpace(base), strings.TrimSpace(name)) {
		return false
	}
	return config.ProjectNameExcluded(base, patterns)
}

// ChatSearchActiveSince converts a day window into the request cutoff; zero
// or negative days mean all sessions.
func ChatSearchActiveSince(now time.Time, days int) time.Time {
	if days <= 0 {
		return time.Time{}
	}
	return now.AddDate(0, 0, -days)
}
