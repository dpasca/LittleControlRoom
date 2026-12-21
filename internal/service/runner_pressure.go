package service

import (
	"encoding/json"
	"io"
	"os"
	"time"

	"lcroom/internal/control"
)

// A runner may publish a small, atomic snapshot into the host's data folder.
// No paths, shell commands, or prompt content come from a project or feed.
func RunnerPressure(dir string, now time.Time) control.PressureSample {
	unknown := control.PressureSample{Incomplete: true}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return unknown
	}
	defer root.Close()
	const name = "runner-pressure.json"
	info, err := root.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1024 {
		return unknown
	}
	f, err := root.Open(name)
	if err != nil {
		return unknown
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1025))
	var sample struct {
		At     time.Time `json:"sampled_at"`
		Disk   *bool     `json:"disk_low"`
		CPU    *bool     `json:"cpu_high"`
		Memory *bool     `json:"memory_pressure"`
	}
	if err != nil || len(data) > 1024 || json.Unmarshal(data, &sample) != nil || sample.At.After(now) || now.Sub(sample.At) > control.PressureInterval ||
		sample.Disk == nil || sample.CPU == nil || sample.Memory == nil {
		return unknown
	}
	return control.PressureSample{Alert: *sample.Disk || *sample.CPU || *sample.Memory}
}
