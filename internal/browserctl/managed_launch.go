package browserctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const ManagedBrowserLaunchCommand = "playwright-browser-launch"

// PrepareManagedBrowserExecutable interposes at each Chromium launch, including
// launches retried inside Playwright MCP. A startup-only profile check cannot
// protect a browser that outlives its original automation connection.
func PrepareManagedBrowserExecutable(paths ManagedPlaywrightPaths, executable string) (string, error) {
	if strings.TrimSpace(executable) == "" {
		return "", nil
	}
	helper, err := os.Executable()
	if err != nil {
		return "", err
	}
	return writeManagedBrowserLauncher(paths, executable, helper)
}

func writeManagedBrowserLauncher(paths ManagedPlaywrightPaths, executable, helper string) (string, error) {
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	sessionArgs := ""
	if sessionKey := strings.TrimSpace(paths.SessionKey); sessionKey != "" {
		sessionArgs = " --session-key " + quote(sessionKey)
	}
	script := "#!/bin/sh\nexec " + quote(helper) + " " + ManagedBrowserLaunchCommand + " " +
		quote(executable) + " " + quote(paths.ProfileDir) + sessionArgs + " -- \"$@\"\n"
	path := filepath.Join(paths.SessionDir, "browser-launcher.sh")
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		return "", fmt.Errorf("write managed browser launcher: %w", err)
	}
	return path, nil
}

// RunManagedBrowserLaunch preserves Chromium's PID, descriptors, signals, and
// argument boundaries by replacing this helper rather than spawning a child.
func RunManagedBrowserLaunch(args []string, stderr io.Writer) int {
	executable, profileDir, sessionKey, browserArgs, ok := parseManagedBrowserLaunchArgs(args)
	if !ok {
		fmt.Fprintln(stderr, "managed browser launcher requires an executable, profile directory, and --")
		return 2
	}
	if err := reserveManagedBrowserLaunchForSession(profileDir, sessionKey, browserArgs); err != nil {
		// This marker deliberately differs from Chromium's singleton error.
		// Playwright MCP retries that error with up to five browser launches,
		// each of which can open a tab and activate the live owner.
		fmt.Fprintf(stderr, "LCR_BROWSER_LAUNCH_BLOCKED: %v. Existing browser preserved; stop this browser batch. If this session's own browser stopped responding, call the lcr_runtime restart_browser tool instead of killing processes; otherwise another live session is using this browser profile.\n", err)
		return 1
	}
	if err := syscall.Exec(executable, append([]string{executable}, browserArgs...), os.Environ()); err != nil {
		fmt.Fprintf(stderr, "managed browser launch: %v\n", err)
		return 1
	}
	return 0
}

// parseManagedBrowserLaunchArgs accepts `<executable> <profile> [--session-key
// <key>] -- <browser args...>`. Launcher scripts written before the session
// key existed omit it.
func parseManagedBrowserLaunchArgs(args []string) (string, string, string, []string, bool) {
	if len(args) < 3 || args[0] == "" || args[1] == "" {
		return "", "", "", nil, false
	}
	if args[2] == "--" {
		return args[0], args[1], "", args[3:], true
	}
	if len(args) >= 5 && args[2] == "--session-key" && args[4] == "--" {
		return args[0], args[1], strings.TrimSpace(args[3]), args[5:], true
	}
	return "", "", "", nil, false
}

var managedLaunchNow = time.Now

const managedBrowserLaunchOwnerFile = ".lcr-launch-owner.json"

// managedBrowserLaunchOwner records the latest guarded launch on a profile.
// PID is the exec'd browser itself. ExpiresAt bounds only the startup
// reservation; ParentPID and SessionKey identify the browser's owner for as
// long as that PID holds the profile.
type managedBrowserLaunchOwner struct {
	LocalOrigin string    `json:"local_origin,omitempty"`
	Host        string    `json:"host"`
	PID         int       `json:"pid"`
	ParentPID   int       `json:"parent_pid,omitempty"`
	SessionKey  string    `json:"session_key,omitempty"`
	LaunchedAt  time.Time `json:"launched_at,omitempty"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func reserveManagedBrowserLaunch(profileDir string, args []string) error {
	return reserveManagedBrowserLaunchForSession(profileDir, "", args)
}

func reserveManagedBrowserLaunchForSession(profileDir, sessionKey string, args []string) error {
	// Reserve the exec PID before Chromium creates SingletonLock. This closes
	// the gap where two simultaneous first launches would both see no owner.
	lock, err := lockManagedPlaywrightState(filepath.Join(profileDir, ".lcr-launch.lock"))
	if err != nil {
		return err
	}
	defer unlockManagedPlaywrightState(lock)
	if err := checkManagedBrowserLaunchArgs(profileDir, args); err != nil {
		return err
	}
	// Close a holder whose MCP server or worker is gone, or one that this same
	// launcher abandoned (Playwright keeps one persistent context per profile,
	// so a relaunch from the same parent means it lost track of the old one).
	release, releaseErr := releaseManagedBrowserProfile(profileDir, managedProfileReleaseOptions{callerParentPID: os.Getppid()})
	if err := checkManagedBrowserProfileOwner(profileDir); err != nil {
		if holder := release.LiveHolder; holder != nil && strings.TrimSpace(holder.SessionKey) != "" {
			return fmt.Errorf("%w (owned by managed browser session %s)", err, holder.SessionKey)
		}
		if releaseErr != nil {
			return fmt.Errorf("%w; %v", err, releaseErr)
		}
		return err
	}
	host, err := os.Hostname()
	if err != nil {
		return err
	}
	now := managedLaunchNow()
	owner, err := json.Marshal(managedBrowserLaunchOwner{
		LocalOrigin: localLaunchOrigin(profileDir),
		Host:        host,
		PID:         os.Getpid(),
		ParentPID:   os.Getppid(),
		SessionKey:  strings.TrimSpace(sessionKey),
		LaunchedAt:  now.UTC(),
		ExpiresAt:   now.Add(time.Minute),
	})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(profileDir, managedBrowserLaunchOwnerFile), owner, 0o600)
}

func checkManagedBrowserLaunchProfile(profileDir string, args []string) error {
	if err := checkManagedBrowserLaunchArgs(profileDir, args); err != nil {
		return err
	}
	return checkManagedBrowserProfileOwner(profileDir)
}

func checkManagedBrowserLaunchArgs(profileDir string, args []string) error {
	// Check the actual Chromium profile argument as well as the launcher's
	// pinned profile, so a later configuration change cannot bypass the guard.
	profiles := 0
	for i := 0; i < len(args); i++ {
		value, found := strings.CutPrefix(args[i], "--user-data-dir=")
		if args[i] == "--user-data-dir" && i+1 < len(args) {
			i++
			value, found = args[i], true
		}
		if found {
			profiles++
			if filepath.Clean(value) != filepath.Clean(profileDir) {
				return fmt.Errorf("browser profile does not match the managed profile")
			}
		}
	}
	if profiles != 1 {
		return fmt.Errorf("browser launch requires exactly one managed profile argument")
	}
	return nil
}

func checkManagedBrowserProfileOwner(profileDir string) error {
	localHost, err := os.Hostname()
	if err != nil {
		return fmt.Errorf("cannot verify browser profile host: %w", err)
	}
	raw, err := os.ReadFile(filepath.Join(profileDir, managedBrowserLaunchOwnerFile))
	if err == nil {
		var owner managedBrowserLaunchOwner
		if json.Unmarshal(raw, &owner) != nil || owner.PID <= 0 || owner.ExpiresAt.IsZero() {
			return fmt.Errorf("cannot verify the managed browser launch owner")
		}
		// This lease only covers startup. Chromium's own singleton protects
		// the running browser thereafter. Expiry prevents a failed launch's
		// old PID from blocking the profile after the OS reuses that PID.
		if managedLaunchNow().Before(owner.ExpiresAt) {
			if owner.Host != localHost {
				return fmt.Errorf("cannot verify the managed browser launch host")
			}
			if processIsAlive(owner.PID) {
				return fmt.Errorf("browser profile is already held by live process %d", owner.PID)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("cannot inspect managed browser launch ownership: %w", err)
	}
	lockPath := filepath.Join(profileDir, "SingletonLock")
	target, err := os.Readlink(lockPath)
	if err != nil {
		targetBytes, readErr := os.ReadFile(lockPath)
		if errors.Is(readErr, os.ErrNotExist) {
			return nil
		}
		if readErr != nil {
			return fmt.Errorf("cannot inspect browser profile ownership: %w", readErr)
		}
		target = string(targetBytes)
	}
	host, pid, ok := parseSingletonLockTarget(target)
	if !ok {
		return fmt.Errorf("browser profile has an unrecognized ownership lock")
	}
	if host != localHost {
		return fmt.Errorf("browser profile is owned by another host or ownership cannot be verified")
	}
	if processIsAlive(pid) {
		return fmt.Errorf("browser profile is already held by live process %d", pid)
	}
	return nil
}
