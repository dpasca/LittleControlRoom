package tui

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"lcroom/internal/codexapp"
	"lcroom/internal/codexstate"
	"lcroom/internal/service"

	tea "github.com/charmbracelet/bubbletea"
)

type codexCleanupBatch struct {
	updates chan codexCleanupDeleteMsg
}

func (batch *codexCleanupBatch) next() tea.Cmd {
	return func() tea.Msg {
		msg, ok := <-batch.updates
		if !ok {
			return nil
		}
		return msg
	}
}

func (m *Model) startCodexCleanupBatch() tea.Cmd {
	dialog := m.codexCleanup
	parent := m.ctx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithCancel(parent)
	batch := &codexCleanupBatch{updates: make(chan codexCleanupDeleteMsg, 1)}
	progress := &atomic.Pointer[codexCleanupProgressSnapshot]{}
	dialog.Batch = batch
	dialog.Cancel = cancel
	dialog.Progress = progress
	dialog.GroupStartedAt = m.currentTime()
	queue := dialog.Queue
	svc, manager := m.svc, m.codexManager
	cachedLoaded := m.cachedLoadedCodexThreadIDs()
	currentLoaded := func() []string { return codexapp.LoadedSessionIDs(manager, codexapp.ProviderCodex) }

	publish := func(msg codexCleanupDeleteMsg) {
		msg.batch = batch
		// Keep delivering verification after Esc cancels this job. The host
		// context, unlike the job context, ends only when the TUI exits.
		select {
		case batch.updates <- msg:
		case <-parent.Done():
		}
	}
	run := func() tea.Msg {
		defer close(batch.updates)
		defer cancel()
		if svc == nil {
			publish(codexCleanupDeleteMsg{done: true, err: fmt.Errorf("service unavailable")})
			return nil
		}
		loaded := append(cachedLoaded, currentLoaded()...)
		requests := make([]service.DeleteCodexCleanupWorktreeRequest, 0, len(queue))
		for index, group := range queue {
			ids := make([]string, 0, len(group.Threads))
			for _, thread := range group.Threads {
				ids = append(ids, thread.ID)
			}
			requests = append(requests, service.DeleteCodexCleanupWorktreeRequest{
				Category:               group.Category,
				InactiveDays:           group.InactiveDays,
				IncludeNewest:          group.IncludeNewest,
				WorktreePath:           group.WorktreePath,
				RootProjectPath:        group.RootProjectPath,
				RootThreadIDs:          ids,
				Revision:               group.Revision,
				LoadedThreadIDs:        loaded,
				CurrentLoadedThreadIDs: currentLoaded,
				Progress: func(p service.CodexCleanupProgress) {
					progress.Store(&codexCleanupProgressSnapshot{CodexCleanupProgress: p, UpdatedAt: time.Now(), GroupIndex: index})
				},
			})
		}
		index := 0
		var orderErr error
		err := svc.DeleteCodexCleanupBatch(ctx, requests, func(request service.DeleteCodexCleanupWorktreeRequest, result service.DeleteCodexCleanupWorktreeResult, err error) {
			if index >= len(queue) || request.Category != queue[index].Category ||
				normalizeProjectPath(request.WorktreePath) != normalizeProjectPath(queue[index].WorktreePath) {
				orderErr = fmt.Errorf("cleanup could not match a result to the reviewed group")
				cancel()
				return
			}
			publish(codexCleanupDeleteMsg{group: queue[index], result: result, err: err})
			index++
		})
		finished := codexCleanupDeleteMsg{done: true, err: errors.Join(orderErr, err)}
		if space, err := service.DiskSpaceAt(codexstate.ResolveHomeRoot(svc.Config().CodexHome)); err == nil {
			finished.diskFreeAfter = &space.Available
		}
		publish(finished)
		return nil
	}
	return tea.Batch(run, batch.next())
}

func (m Model) applyCodexCleanupBatchUpdate(msg codexCleanupDeleteMsg) (tea.Model, tea.Cmd) {
	dialog := m.codexCleanup
	if dialog == nil || !dialog.Deleting || dialog.Batch != msg.batch {
		return m, nil
	}
	if !msg.done {
		dialog.Results = append(dialog.Results, codexCleanupDeleteResult{
			Group: msg.group, Result: msg.result, Canceled: errors.Is(msg.err, context.Canceled), Err: msg.err,
		})
		dialog.QueueIndex++
		dialog.GroupStartedAt = m.currentTime()
		return m, msg.batch.next()
	}
	if dialog.Cancel != nil {
		dialog.Cancel()
		dialog.Cancel = nil
	}
	dialog.Aborted = dialog.CancelRequested || errors.Is(msg.err, context.Canceled)
	dialog.CancelRequested = false
	dialog.Deleting = false
	dialog.Finished = true
	dialog.DiskFreeAfter = msg.diskFreeAfter
	if msg.err != nil && !dialog.Aborted {
		dialog.ErrorMessage = msg.err.Error()
	}
	reclaimed, _ := codexCleanupVerifiedTotal(dialog.Results)
	m.status = fmt.Sprintf("Codex cleanup report · %s verified reclaimed", formatCodexCleanupBytes(reclaimed))
	return m, nil
}
