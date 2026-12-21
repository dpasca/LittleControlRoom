package tui

import (
	"time"

	"lcroom/internal/control"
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
	if source == control.WatchHostAndRunner {
		runner := service.RunnerPressure(dir, now)
		sample.Alert = sample.Alert || runner.Alert
		sample.Incomplete = sample.Incomplete || runner.Incomplete
	}
	return sample
}
