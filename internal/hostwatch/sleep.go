package hostwatch

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"sync/atomic"
	"time"
)

type RunningWork struct {
	Turns, BackgroundJobs, Processes int
}

type SleepStatus struct {
	RunningWork
	PID   int
	Error string
}

// SleepGuard owns one helper across all working projects. The UI only
// reads the last sample, never the managers or the process itself.
type SleepGuard struct {
	status atomic.Pointer[SleepStatus]
}

func (g *SleepGuard) Status() SleepStatus {
	if s := g.status.Load(); s != nil {
		return *s
	}
	return SleepStatus{}
}

func caffeinateCommand(ctx context.Context) *exec.Cmd {
	// macOS enforces AC-only even across power changes. No display, idle
	// user or disk assertions. -w also handles an unclean host exit.
	return exec.CommandContext(ctx, "/usr/bin/caffeinate", "-s", "-w", strconv.Itoa(os.Getpid()))
}

// Run is started only by the macOS interactive host.
func (g *SleepGuard) Run(ctx context.Context, sample func() RunningWork) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	g.watch(ctx, sample, ticker.C, caffeinateCommand)
}

func (g *SleepGuard) watch(ctx context.Context, sample func() RunningWork, ticks <-chan time.Time, command func(context.Context) *exec.Cmd) {
	var helper *exec.Cmd
	var exited <-chan error
	stop := func() {
		if helper != nil {
			_ = helper.Process.Kill()
			<-exited
			helper, exited = nil, nil
		}
		g.status.Store(nil)
	}
	defer stop()

	for ctx.Err() == nil {
		work := sample()
		if work == (RunningWork{}) {
			stop()
		} else if helper == nil {
			cmd := command(ctx)
			if err := cmd.Start(); err != nil {
				g.status.Store(&SleepStatus{RunningWork: work, Error: err.Error()})
			} else {
				done := make(chan error, 1)
				go func() { done <- cmd.Wait() }()
				helper, exited = cmd, done
			}
		}
		if helper != nil {
			g.status.Store(&SleepStatus{RunningWork: work, PID: helper.Process.Pid})
		}
		select {
		case <-ctx.Done():
			return
		case <-ticks:
		case err := <-exited:
			helper, exited = nil, nil
			reason := "caffeinate stopped"
			if err != nil {
				reason = err.Error()
			}
			g.status.Store(&SleepStatus{RunningWork: work, Error: reason})
			// A failing helper must never cause a rapid respawn loop.
			select {
			case <-ctx.Done():
				return
			case <-ticks:
			}
		}
	}
}
