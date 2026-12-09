package service

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestLCRStorageInventoryMeasuresAllocatedFilesWithoutFollowingLinks(t *testing.T) {
	dataDir := t.TempDir()
	files := []string{
		"internal-workspaces/build/output",
		"worktree-recovery-archives/task/worktree.tar",
		"stall-captures/capture/goroutines.txt",
	}
	var sizes []int64
	for _, name := range files {
		path := filepath.Join(dataDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("allocated fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		sizes = append(sizes, info.Sys().(*syscall.Stat_t).Blocks*512)
	}
	if err := os.Symlink(filepath.Join(dataDir, "internal-workspaces"), filepath.Join(dataDir, "symlink")); err != nil {
		t.Fatal(err)
	}
	hardLink := filepath.Join(dataDir, "internal-workspaces", "another-link")
	if err := os.Link(filepath.Join(dataDir, files[0]), hardLink); err != nil {
		t.Fatal(err)
	}
	usage := measureLCRStorage(context.Background(), dataDir)
	if !usage.Available || usage.Partial || usage.TotalBytes != sizes[0]+sizes[1]+sizes[2] ||
		usage.WorkspaceBytes != sizes[0] || usage.RecoveryBytes != sizes[1] || usage.DiagnosticsBytes != sizes[2] {
		t.Fatalf("unexpected storage usage: %+v", usage)
	}
}

func TestLCRStallCaptureRetentionKeepsRecentOpenAndUnknownFiles(t *testing.T) {
	dataDir := t.TempDir()
	root := filepath.Join(dataDir, LCRStallCaptureDirectory)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	makeCapture := func(age int, file string) string {
		t.Helper()
		at := now.Add(-time.Duration(age) * 24 * time.Hour)
		path := filepath.Join(root, at.Format("20060102-150405.000")+"-stall-3s")
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		item := filepath.Join(path, file)
		if err := os.WriteFile(item, []byte("diagnostic data"), 0600); err != nil {
			t.Fatal(err)
		}
		for _, target := range []string{item, path} {
			if err := os.Chtimes(target, at, at); err != nil {
				t.Fatal(err)
			}
		}
		return path
	}
	expired := makeCapture(40, "goroutines.txt")
	recent := makeCapture(5, "goroutines.txt")
	inUse := makeCapture(42, "mutex.txt")
	unknown := makeCapture(43, "user-file.txt")
	before, err := os.Stat(filepath.Join(expired, "goroutines.txt"))
	if err != nil {
		t.Fatal(err)
	}
	reclaimed, err := expireLCRStallCaptures(context.Background(), dataDir, now, func(_ context.Context, path string) error {
		if path == inUse {
			return &WorktreeProcessesInUseError{Path: path}
		}
		return nil
	})
	if err != nil || reclaimed != before.Sys().(*syscall.Stat_t).Blocks*512 {
		t.Fatalf("retention reclaimed %d bytes, error %v", reclaimed, err)
	}
	if _, err := os.Lstat(expired); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expired diagnostic remains: %v", err)
	}
	for _, path := range []string{recent, inUse, unknown} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatalf("retention removed protected file %s: %v", path, err)
		}
	}
}
