package service

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"lcroom/internal/codexstate"
)

type storagePressureLevel uint8

const (
	storageHealthy storagePressureLevel = iota
	storageLow
	storageHardStop
)

type StorageHeadroom struct {
	Space            DiskSpace
	Area             string
	ReviewCandidates int
	ReviewWorkspace  string
	level            storagePressureLevel
}

func (h StorageHeadroom) Label() string {
	if h.level == storageHardStop {
		return "Disk hard stop"
	}
	return "Low disk headroom"
}

func storageHardStopBytes(space DiskSpace) uint64 {
	return min(5*gib, space.Low/4)
}

// Keep one alert at each level until the volume reaches its existing recovery
// target. A failed sample does not reset the incident.
func updateStoragePressure(previous storagePressureLevel, space DiskSpace) (storagePressureLevel, bool) {
	switch {
	case space.Available >= space.Target:
		return storageHealthy, false
	case space.Available < storageHardStopBytes(space):
		return storageHardStop, previous < storageHardStop
	case space.Available < space.Low:
		return max(previous, storageLow), previous == storageHealthy
	default:
		return previous, false
	}
}

func (s *Service) CachedStorageHeadroom() (StorageHeadroom, bool) {
	if s != nil {
		if headroom := s.storageHeadroom.Load(); headroom != nil {
			return *headroom, true
		}
	}
	return StorageHeadroom{}, false
}

func (s *Service) sampleStorageHeadroom(ctx context.Context, incidents map[uint64]storagePressureLevel) {
	cfg := s.Config()
	samples := make(map[uint64]StorageHeadroom)
	sample := func(path, area string) (uint64, bool) {
		if strings.TrimSpace(path) == "" || ctx.Err() != nil {
			return 0, false
		}
		info, err := os.Stat(path)
		if err != nil {
			return 0, false
		}
		device := uint64(info.Sys().(*syscall.Stat_t).Dev)
		if _, ok := samples[device]; ok {
			return device, true
		}
		space, err := DiskSpaceAt(path)
		if err != nil {
			return 0, false
		}
		samples[device] = StorageHeadroom{Space: space, Area: area}
		return device, true
	}
	sample(filepath.Dir(cfg.DBPath), "LCR data")
	sample(os.TempDir(), "temporary files")
	sample(os.Getenv("GOTMPDIR"), "Go temporary files")
	sample(os.Getenv("GOCACHE"), "Go cache")
	if cache, err := os.UserCacheDir(); err == nil {
		sample(cache, "user caches")
	}
	sample(codexstate.ResolveHomeRoot(cfg.CodexHome), "Codex data")
	sample(cfg.ClaudeCodeHome, "Claude Code data")
	sample(cfg.OpenCodeHome, "OpenCode data")
	for _, path := range cfg.IncludePaths {
		sample(path, "project storage")
	}

	// These are candidate workspaces on the affected device, not a claim of
	// usable bytes. Deletion still needs the existing per-directory checks.
	if policy, err := loadStorageCleanupPolicy(cfg.DataDir); err == nil && len(policy.WorktreeOutputs) > 0 && s.store != nil {
		if projects, err := s.store.ListProjects(ctx, false); err == nil {
			now := time.Now()
			for _, project := range projects {
				if !project.PresentOnDisk || project.WorktreePrivate || project.CategoryPrivate || project.WorktreeOwner.CategoryPrivate ||
					len(policy.WorktreeOutputs[canonicalRepositoryPath(project.WorktreeRootPath)]) == 0 {
					continue
				}
				if device, ok := sample(project.Path, "approved worktree outputs"); ok && outputCleanupEligible(project, now) {
					headroom := samples[device]
					headroom.ReviewCandidates++
					name := strings.Map(func(r rune) rune {
						if unicode.IsControl(r) {
							return ' '
						}
						return r
					}, filepath.Base(project.Path))
					if headroom.ReviewWorkspace == "" || name < headroom.ReviewWorkspace {
						headroom.ReviewWorkspace = name
					}
					samples[device] = headroom
				}
			}
		}
	}
	if ctx.Err() != nil {
		return
	}
	var worst *StorageHeadroom
	var worstDevice uint64
	for device, sample := range samples {
		level, alert := updateStoragePressure(incidents[device], sample.Space)
		if level == storageHealthy {
			delete(incidents, device)
			continue
		}
		incidents[device] = level
		sample.level = storageLow
		if sample.Space.Available < storageHardStopBytes(sample.Space) {
			sample.level = storageHardStop
		}
		if alert {
			log.Printf("%s on %s (device %d): %.1f GiB physically available, recovery target %.1f GiB. %d approved worktree candidates to check. Review Storage before starting a heavy job.",
				sample.Label(), sample.Area, device, float64(sample.Space.Available)/gib, float64(sample.Space.Target)/gib, sample.ReviewCandidates)
		}
		if worst == nil || sample.level > worst.level || (sample.level == worst.level &&
			(sample.Space.Available < worst.Space.Available || (sample.Space.Available == worst.Space.Available && device < worstDevice))) {
			value := sample
			worst, worstDevice = &value, device
		}
	}
	s.storageHeadroom.Store(worst)
}
