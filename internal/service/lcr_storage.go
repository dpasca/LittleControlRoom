package service

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	LCRStallCaptureDirectory = "stall-captures"
	LCRStallCaptureDays      = 30
	lcrStorageScanTimeout    = 15 * time.Second
)

type LCRStorageUsage struct {
	Available        bool
	Partial          bool
	TotalBytes       int64
	WorkspaceBytes   int64
	RecoveryBytes    int64
	DiagnosticsBytes int64
}

// MeasureLCRStorage reads the configured data directory. Symlinks to provider
// storage and directories on other volumes stay outside this inventory.
func (s *Service) MeasureLCRStorage(ctx context.Context) LCRStorageUsage {
	ctx, cancel := context.WithTimeout(ctx, lcrStorageScanTimeout)
	defer cancel()
	return measureLCRStorage(ctx, s.Config().DataDir)
}

func measureLCRStorage(ctx context.Context, dataDir string) LCRStorageUsage {
	usage := LCRStorageUsage{}
	if !filepath.IsAbs(dataDir) {
		return usage
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return usage
	}
	defer root.Close()
	rootInfo, err := root.Stat(".")
	if err != nil {
		return usage
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return usage
	}
	usage.Available = true
	type inode struct{ device, number uint64 }
	links := make(map[inode]bool)
	device := uint64(rootInfo.Sys().(*syscall.Stat_t).Dev)
	walk := func(name string) {
		err := fs.WalkDir(root.FS(), name, func(_ string, entry fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil {
				usage.Partial = true
				return nil
			}
			if entry.Type()&fs.ModeSymlink != 0 {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				usage.Partial = true
				return nil
			}
			stat := info.Sys().(*syscall.Stat_t)
			if uint64(stat.Dev) != device {
				if info.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			if !info.Mode().IsRegular() {
				return nil
			}
			if stat.Nlink > 1 {
				key := inode{device, stat.Ino}
				if links[key] {
					return nil
				}
				links[key] = true
			}
			bytes := stat.Blocks * 512
			usage.TotalBytes += bytes
			switch name {
			case LCRStallCaptureDirectory, "crash-dumps":
				usage.DiagnosticsBytes += bytes
			case "internal-workspaces":
				usage.WorkspaceBytes += bytes
			case "worktree-recoveries", "worktree-recovery-archives":
				usage.RecoveryBytes += bytes
			}
			return nil
		})
		usage.Partial = usage.Partial || err != nil
	}
	// The workspaces can dwarf every other folder. Measure the smaller LCR
	// stores first so their sizes are available even if the scan times out.
	workspaces := false
	for _, entry := range entries {
		if entry.Type()&fs.ModeSymlink != 0 {
			continue
		}
		if entry.Name() == "internal-workspaces" {
			workspaces = true
			continue
		}
		if ctx.Err() != nil {
			usage.Partial = true
			break
		}
		walk(entry.Name())
	}
	if workspaces {
		walk("internal-workspaces")
	}
	return usage
}

// expireLCRStallCaptures removes only complete or partially written captures
// in LCR's own format. Other data in the same directory is left to its owner.
func expireLCRStallCaptures(ctx context.Context, dataDir string, now time.Time, checkOpen func(context.Context, string) error) (int64, error) {
	if !filepath.IsAbs(dataDir) {
		return 0, nil
	}
	path := filepath.Join(dataDir, LCRStallCaptureDirectory)
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 0, fmt.Errorf("stall captures path is not a directory")
	}
	dataInfo, err := os.Stat(dataDir)
	if err != nil {
		return 0, err
	}
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Dev != dataInfo.Sys().(*syscall.Stat_t).Dev || int(stat.Uid) != os.Getuid() {
		return 0, fmt.Errorf("stall captures directory is outside the local LCR data scope")
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return 0, fmt.Errorf("stall captures directory changed while opening it")
	}
	entries, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return 0, err
	}
	cutoff := now.Add(-LCRStallCaptureDays * 24 * time.Hour)
	device := uint64(stat.Dev)
	var bytes int64
	var firstErr error
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return bytes, err
		}
		prefix, suffix, found := strings.Cut(entry.Name(), "-stall")
		captured, parseErr := time.ParseInLocation("20060102-150405.000", prefix, now.Location())
		if !entry.IsDir() || !found || parseErr != nil || captured.After(cutoff) {
			continue
		}
		if suffix != "" {
			duration, err := time.ParseDuration(strings.TrimPrefix(suffix, "-"))
			if !strings.HasPrefix(suffix, "-") || err != nil || duration < 0 {
				continue
			}
		}
		reclaimed, err := expireStallCapture(ctx, root, entry.Name(), device, cutoff, checkOpen)
		bytes += reclaimed
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return bytes, firstErr
}

func expireStallCapture(ctx context.Context, root *os.Root, name string, device uint64, cutoff time.Time, checkOpen func(context.Context, string) error) (int64, error) {
	dirInfo, err := root.Lstat(name)
	if err != nil || !dirInfo.IsDir() || dirInfo.ModTime().After(cutoff) {
		return 0, nil
	}
	stat := dirInfo.Sys().(*syscall.Stat_t)
	if uint64(stat.Dev) != device || int(stat.Uid) != os.Getuid() {
		return 0, nil
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return 0, err
	}
	defer dir.Close()
	info, err := dir.Stat(".")
	if err != nil || !os.SameFile(dirInfo, info) {
		return 0, fmt.Errorf("stall capture changed while opening it")
	}
	files, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return 0, err
	}
	before := make([]fs.FileInfo, 0, len(files))
	for _, file := range files {
		switch file.Name() {
		case "goroutines.txt", "block.txt", "mutex.txt", "summary.json":
		default:
			return 0, nil
		}
		info, err := file.Info()
		if err != nil {
			return 0, err
		}
		if !info.Mode().IsRegular() || info.ModTime().After(cutoff) {
			return 0, nil
		}
		stat := info.Sys().(*syscall.Stat_t)
		if stat.Nlink != 1 || uint64(stat.Dev) != device || int(stat.Uid) != os.Getuid() {
			return 0, nil
		}
		before = append(before, info)
	}
	if len(before) == 0 {
		return 0, nil
	}
	if err := checkOpen(ctx, filepath.Join(root.Name(), name)); err != nil {
		var inUse *WorktreeProcessesInUseError
		if errors.As(err, &inUse) {
			return 0, nil
		}
		return 0, err
	}
	current, err := root.Lstat(name)
	if err != nil || !os.SameFile(dirInfo, current) || !dirInfo.ModTime().Equal(current.ModTime()) {
		return 0, fmt.Errorf("stall capture changed while checking open files")
	}
	var removed int64
	for _, file := range before {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		info, err := dir.Lstat(file.Name())
		if err != nil || !os.SameFile(file, info) || file.Size() != info.Size() || !file.ModTime().Equal(info.ModTime()) {
			return removed, fmt.Errorf("stall capture file changed during cleanup")
		}
		if err := dir.Remove(file.Name()); err != nil {
			return removed, err
		}
		removed += info.Sys().(*syscall.Stat_t).Blocks * 512
	}
	return removed, root.Remove(name)
}
