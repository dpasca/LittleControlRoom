package tui

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"lcroom/internal/control"
	"lcroom/internal/hostwatch"
	"lcroom/internal/service"
)

// Called by the mailbox command only for due watches. Reuse the dashboard's
// CPU and disk signals without invoking an agent, shell or remote command.
func (m Model) sampleManagerPressure(source string) control.PressureSample {
	now := time.Now()
	dir := m.appDataDir()
	disk, err := service.DiskSpaceAt(dir)
	_, low := m.svc.CachedStorageHeadroom()
	cpu := m.cpuSnapshot
	fresh := cpu.LogicalCPUs > 0 && !cpu.ScannedAt.After(now) && now.Sub(cpu.ScannedAt) < time.Minute
	memory, known := service.HostMemoryPressure()
	sample := control.PressureSample{
		Alert:      low || disk.Available < disk.Low || fresh && cpuSnapshotTotalIsHot(cpu) || memory,
		Incomplete: err != nil || !fresh || !known,
	}
	if source == control.WatchHostIncidents {
		host := m.hostWatch
		sample.Host = &host
		// While a single process sustains the overload, do not also wake on
		// aggregate CPU for that same condition. Disk and memory remain independent.
		if m.hostWatch.Fresh(now) && len(m.hostWatch.Hot) > 0 {
			for _, p := range m.hostWatch.Hot {
				for _, current := range cpu.Processes {
					if current.PID == p.PID && current.CPU > 100 {
						cpu.TotalCPU -= current.CPU
						break
					}
				}
			}
			sample.Alert = low || disk.Available < disk.Low || memory || fresh && cpuSnapshotTotalIsHot(cpu)
		}
		sample.Incomplete = sample.Incomplete || !m.hostWatch.Fresh(now) || !m.hostWatch.AudioKnown || !m.hostWatch.CPUKnown
	}
	if source == control.WatchHostAndRunner {
		runner := service.RunnerPressure(dir, now)
		sample.Alert = sample.Alert || runner.Alert
		sample.Incomplete = sample.Incomplete || runner.Incomplete
	}
	return sample
}

// Share the CPU refresh trigger, but never block the dashboard scan or the
// mailbox on ps/pmset. The command captures immutable input only.
func (m *Model) requestHostWatch(now time.Time) tea.Cmd {
	if m.hostWatchBusy || (!now.Before(m.hostWatch.At) && now.Sub(m.hostWatch.At) < hostwatch.Interval) {
		return nil
	}
	m.hostWatchBusy = true
	pids, groups := m.managedRuntimeProcessSets()
	prev := m.hostWatch
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return hostwatch.Sample(ctx, prev, pids, groups)
	}
}

func (m Model) hostWarnings() []string {
	if !m.hostWatch.Fresh(m.currentTime()) {
		return nil
	}
	incidents := m.hostWatch.Incidents()
	if len(incidents) > 0 && m.privacyMode {
		return []string{fmt.Sprintf("%d host alerts", len(incidents))}
	}
	var lines []string
	for _, alert := range incidents {
		lines = append(lines, alert.Detail)
	}
	return lines
}
