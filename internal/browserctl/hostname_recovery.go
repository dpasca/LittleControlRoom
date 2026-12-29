package browserctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// recoverRenamedHost is exclusively for explicit restart under .lcr-launch.lock.
// A hostname mismatch needs same-boot launch evidence even for a live PID.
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
		!managedLaunchNow().After(owner.ExpiresAt) || before.ModTime().Before(owner.LaunchedAt) || before.ModTime().After(owner.ExpiresAt) {
		return blocked("startup reservation still active or inconsistent with the lock")
	}

	// Under the launch mutex, distinguish the exact session's live Chromium
	// tree from other users of this profile. After a graceful exit repeat
	// the checks before releasing any lock that Chrome left behind.
	closed := false
	for {
		processes, err := managedProcessTable()
		if err != nil {
			return blocked("cannot check running browsers")
		}
		live, helpers := false, false
		for _, p := range processes {
			if p.PID == pid {
				if closed || !matchesSessionBrowser(p, state, owner, dir) {
					return blocked("live PID does not match the session's guarded browser")
				}
				live = true
				continue
			}
			if !closed && p.PPID == pid && p.PGID == pid && strings.Contains(p.Args, " --type=") {
				helpers = true
				continue // Chromium helpers of this exact process group
			}
			if isManagedBrowserMainProcess(p, dir) || (p.PID != state.MCPPID && p.PID != state.OwnerPID && processMayReferenceProfile(p, dir)) {
				return blocked("live process may own the profile")
			}
		}
		if helpers && !live {
			return blocked("browser helpers still reference this process group")
		}
		if live {
			p, alive, err := managedProcessLookup(pid)
			if err != nil || !alive || !matchesSessionBrowser(p, state, owner, dir) {
				return blocked("browser identity changed during restart")
			}
		}
		if !exclusiveRestartSession(dataDir, state) {
			return blocked("competing or unverifiable browser session")
		}
		latest, err := os.ReadFile(ownerPath)
		if err != nil || string(latest) != string(raw) || owner.LocalOrigin != localLaunchOrigin(dir) {
			return blocked("launch evidence changed during restart")
		}
		current, linkErr := os.Readlink(path)
		after, err := os.Lstat(path)
		if closed && errors.Is(err, os.ErrNotExist) && errors.Is(linkErr, os.ErrNotExist) {
			return true, checkManagedBrowserProfileOwner(dir)
		}
		if err != nil || linkErr != nil || !os.SameFile(before, after) || current != target || !before.ModTime().Equal(after.ModTime()) {
			return blocked("lock changed during restart")
		}
		if !live {
			if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				return blocked("PID still present or unverifiable")
			}
			break
		}
		// Recheck immediately before signalling. No group kill, escalation,
		// or general profile cleanup on a changed hostname.
		if !matchesGuardedProcess(owner) {
			return blocked("cannot confirm the original browser process")
		}
		if err := managedBrowserSignal(pid, syscall.SIGTERM); err != nil {
			return blocked("could not request graceful browser shutdown")
		}
		if !waitManagedProcessExit(pid, managedBrowserTerminateGrace) {
			return blocked("browser did not exit gracefully")
		}
		closed = true
		restart.Terminated = append(restart.Terminated, ManagedBrowserTermination{
			PID: pid, PGID: pid, Graceful: true, Reason: "session restart after local hostname change",
		})
		defer clearManagedBrowserFromSessionStates(dataDir, state.ProfileKey, pid)
	}
	// Unlink only the proven orphan. Chromium manages its own socket and
	// cookie on startup. Never follow or remove their targets.
	if err := os.Remove(path); err != nil {
		return true, err
	}
	restart.RemovedSingletonFiles = []string{"SingletonLock"}
	return true, checkManagedBrowserProfileOwner(dir)
}

func matchesSessionBrowser(p managedProcessInfo, state ManagedPlaywrightState, owner managedBrowserLaunchOwner, dir string) bool {
	return p.PID == owner.PID && p.PID == state.BrowserPID && p.PGID == p.PID &&
		p.PPID == owner.ParentPID && p.PPID == state.MCPPID &&
		isManagedBrowserMainProcess(p, dir) && strings.Count(p.Args, " --user-data-dir") == 1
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
		} else if state.ProfileKey == expected.ProfileKey && competingRestartSession(dataDir, state) {
			return false
		}
	}
	return found
}

// Old Playwright session files outlive their launchers. Only discount a
// launcher PID if the kernel proves it was assigned after both timestamps.
// Never relax browser ownership, lock checks or cleanup protections.
func competingRestartSession(dataDir string, state ManagedPlaywrightState) bool {
	if processIsAlive(state.BrowserPID) {
		return true
	}
	for _, pid := range []int{state.OwnerPID, state.MCPPID} {
		if !processIsAlive(pid) {
			continue
		}
		path := filepath.Join(managedPlaywrightRootDir(dataDir), "sessions", state.SessionKey, "state.json")
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || state.UpdatedAt.IsZero() || info.ModTime().IsZero() {
			return true
		}
		start := managedProcessStart(pid)
		if !start.After(state.UpdatedAt.Add(time.Second)) || !start.After(info.ModTime().Add(time.Second)) {
			return true
		}
	}
	return false
}
