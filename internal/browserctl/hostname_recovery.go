package browserctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// recoverRenamedHost is exclusively for explicit restart under .lcr-launch.lock.
// Never treat a foreign PID as a local termination target, even on a match.
func recoverRenamedHost(dataDir string, state ManagedPlaywrightState, restart *ManagedBrowserRestart) (bool, error) {
	dir := restart.ProfileDir
	path := filepath.Join(dir, "SingletonLock")
	before, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	target, ok := singletonLockTarget(path)
	host, pid, parsed := parseSingletonLockTarget(target)
	local, hostErr := os.Hostname()
	if err != nil || !ok || !parsed || hostErr != nil || local == "" {
		return true, errors.New("managed browser lock ownership cannot be verified")
	}
	if host == local {
		return false, nil
	}
	blocked := func(reason string) (bool, error) {
		return true, fmt.Errorf("managed browser profile still locked under another hostname: %s", reason)
	}
	if before.Mode()&os.ModeSymlink == 0 || pid <= 1 || pid > 1<<31-1 {
		return blocked("unknown lock format")
	}
	ownerPath := filepath.Join(dir, managedBrowserLaunchOwnerFile)
	ownerInfo, err := os.Lstat(ownerPath)
	if err != nil || !ownerInfo.Mode().IsRegular() || ownerInfo.Mode().Perm()&0077 != 0 || ownerInfo.Size() > 4096 {
		return blocked("missing or unsafe launch record")
	}
	raw, err := os.ReadFile(ownerPath)
	var owner managedBrowserLaunchOwner
	if err != nil || json.Unmarshal(raw, &owner) != nil || owner.Host != host || owner.PID != pid ||
		owner.SessionKey != state.SessionKey || owner.ParentPID <= 1 || (state.BrowserPID != 0 && state.BrowserPID != pid) ||
		owner.LocalOrigin == "" || owner.LocalOrigin != localLaunchOrigin(dir) {
		return blocked("no matching local launch evidence for this session and boot")
	}
	if owner.LaunchedAt.IsZero() || !owner.ExpiresAt.Equal(owner.LaunchedAt.Add(time.Minute)) ||
		!time.Now().After(owner.ExpiresAt) || before.ModTime().Before(owner.LaunchedAt) || before.ModTime().After(owner.ExpiresAt) {
		return blocked("startup reservation still active or inconsistent with the lock")
	}

	// Reject even unrelated PID reuse here. Only ESRCH proves absence.
	processes, err := managedProcessTable()
	if err != nil {
		return blocked("cannot check running browsers")
	}
	for _, p := range processes {
		if p.PID == pid || isManagedBrowserMainProcess(p, dir) || (p.PID != state.MCPPID && p.PID != state.OwnerPID && processMayReferenceProfile(p, dir)) {
			return blocked("live process may own the profile")
		}
	}
	if !exclusiveRestartSession(dataDir, state) {
		return blocked("competing or unverifiable browser session")
	}
	latest, err := os.ReadFile(ownerPath)
	if err != nil || string(latest) != string(raw) || owner.LocalOrigin != localLaunchOrigin(dir) ||
		!errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
		return blocked("launch evidence or PID changed during restart")
	}
	current, linkErr := os.Readlink(path)
	after, err := os.Lstat(path)
	if err != nil || linkErr != nil || !os.SameFile(before, after) || current != target || !before.ModTime().Equal(after.ModTime()) {
		return blocked("lock changed during restart")
	}
	// Unlink only the proven orphan. Chromium manages its own socket and
	// cookie on startup. Never follow or remove their targets.
	if err := os.Remove(path); err != nil {
		return true, err
	}
	restart.RemovedSingletonFiles = []string{"SingletonLock"}
	return true, checkManagedBrowserProfileOwner(dir)
}

func exclusiveRestartSession(dataDir string, expected ManagedPlaywrightState) bool {
	entries, err := os.ReadDir(filepath.Join(managedPlaywrightRootDir(dataDir), "sessions"))
	if err != nil {
		return false
	}
	found := false
	for _, entry := range entries {
		if entry.Type()&os.ModeSymlink != 0 {
			return false
		}
		if !entry.IsDir() {
			continue
		}
		state, err := ReadManagedPlaywrightState(dataDir, entry.Name())
		if err != nil || state.SessionKey != entry.Name() || state.ProfileKey == "" {
			return false
		}
		if state.SessionKey == expected.SessionKey {
			found = state.ProfileKey == expected.ProfileKey && state.Provider == expected.Provider &&
				state.ProjectPath == expected.ProjectPath && state.MCPPID == expected.MCPPID && state.OwnerPID == expected.OwnerPID &&
				state.BrowserPID == expected.BrowserPID
		} else if state.ProfileKey == expected.ProfileKey && managedPlaywrightStateIsActive(state) {
			return false
		}
	}
	return found
}
