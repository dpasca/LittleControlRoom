package service

import (
	"context"
	"errors"
	"log"
	"time"
)

// The foreground project, UI refresh loop and scan schedule do not govern
// delivery. Serve mode can also pick up outstanding requests after restart.
func (s *Service) StartHumanBlockNotices(ctx context.Context) {
	timer := time.NewTicker(2 * time.Second)
	defer timer.Stop()
	for {
		if err := s.deliverHumanBlockNotices(ctx); err != nil && ctx.Err() == nil {
			log.Printf("Human block delivery: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

func (s *Service) deliverHumanBlockNotices(ctx context.Context) error {
	blocks, err := s.store.HumanBlocks(ctx)
	if err != nil {
		return err
	}
	var problems error
	for _, b := range blocks {
		problems = errors.Join(problems, s.store.QueueHumanBlockNotices(ctx, b))
	}
	return problems
}
