package browserctl

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"lcroom/internal/brand"
	"lcroom/internal/keyedmutex"
)

type ManagedLaunchMode string

const (
	ManagedLaunchModeHeadless   ManagedLaunchMode = "headless"
	ManagedLaunchModeHeaded     ManagedLaunchMode = "headed"
	ManagedLaunchModeBackground ManagedLaunchMode = "background"
)

type ManagedPlaywrightPaths struct {
	DataDir      string
	RootDir      string
	SessionDir   string
	StatePath    string
	OutputDir    string
	ProfileDir   string
	ProfileKey   string
	SessionKey   string
	ProjectPath  string
	Provider     string
	LaunchMode   ManagedLaunchMode
	CreatedAtUTC time.Time
}

type ManagedPlaywrightState struct {
	SessionKey              string               `json:"session_key"`
	ProfileKey              string               `json:"profile_key"`
	Provider                string               `json:"provider"`
	ProjectPath             string               `json:"project_path"`
	LaunchMode              ManagedLaunchMode    `json:"launch_mode"`
	Policy                  Policy               `json:"policy"`
	OwnerPID                int                  `json:"owner_pid,omitempty"`
	MCPPID                  int                  `json:"mcp_pid"`
	BrowserPID              int                  `json:"browser_pid"`
	BrowserAppPath          string               `json:"browser_app_path"`
	BrowserAppName          string               `json:"browser_app_name"`
	BrowserExecutable       string               `json:"browser_executable"`
	ProfileBackupPath       string               `json:"profile_backup_path,omitempty"`
	ProfileRecoveryReason   string               `json:"profile_recovery_reason,omitempty"`
	ProfilePreflightWarning string               `json:"profile_preflight_warning,omitempty"`
	SignInCardID            string               `json:"sign_in_card_id,omitempty"`
	Hidden                  bool                 `json:"hidden"`
	ScreenshotLeases        map[string]time.Time `json:"screenshot_leases,omitempty"`
	AudioMode               string               `json:"audio_mode,omitempty"`
	AudioAllowed            bool                 `json:"audio_allowed,omitempty"`
	RevealSupported         bool                 `json:"reveal_supported"`
	UpdatedAt               time.Time            `json:"updated_at"`
}

type ManagedBrowserProcess struct {
	PID            int
	PPID           int
	Command        string
	Args           string
	AppPath        string
	AppName        string
	ExecutablePath string
}

var (
	managedPlaywrightStateRevealer   = RevealManagedPlaywrightState
	managedPlaywrightStateLocks      keyedmutex.Locker
	managedPlaywrightVisibilityLocks keyedmutex.Locker
	managedPlaywrightProcessHider    = HideManagedBrowserProcess
	managedPlaywrightMacScriptRunner = runBoundedMacApplicationScript
)

const (
	managedPlaywrightMacScriptTimeout   = 4 * time.Second
	managedPlaywrightMacScriptWaitDelay = 250 * time.Millisecond
	managedPlaywrightHideEnforcement    = 250 * time.Millisecond
)

type macApplicationCommandFactory func(context.Context, string, ...string) *exec.Cmd

type osProcessSnapshot struct {
	PID     int
	PPID    int
	Command string
	Args    string
}

func (m ManagedLaunchMode) Normalize() ManagedLaunchMode {
	switch strings.TrimSpace(strings.ToLower(string(m))) {
	case string(ManagedLaunchModeHeaded):
		return ManagedLaunchModeHeaded
	case string(ManagedLaunchModeBackground):
		return ManagedLaunchModeBackground
	default:
		return ManagedLaunchModeHeadless
	}
}

func DefaultDataDir() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return filepath.Join(".", brand.DataDirName)
	}
	return filepath.Join(home, brand.DataDirName)
}

func EffectiveDataDir(raw string) string {
	clean := strings.TrimSpace(raw)
	if clean == "" {
		return DefaultDataDir()
	}
	return filepath.Clean(clean)
}

func NewManagedSessionKey() string {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return strconv.FormatInt(time.Now().UnixNano(), 36) + "-" + hex.EncodeToString(raw[:])
}

func ManagedProfileKey(policy Policy, provider, projectPath, resumeID, sessionKey string) string {
	policy = policy.Normalize()
	provider = strings.TrimSpace(strings.ToLower(provider))
	projectPath = filepath.Clean(strings.TrimSpace(projectPath))
	resumeID = strings.TrimSpace(resumeID)
	sessionKey = strings.TrimSpace(sessionKey)

	scopeSeed := sessionKey
	if policy.IsolationScope == IsolationScopeProject {
		scopeSeed = projectPath
	} else if resumeID != "" {
		scopeSeed = resumeID
	}
	sum := sha256.Sum256([]byte(provider + "\x00" + projectPath + "\x00" + scopeSeed))
	return hex.EncodeToString(sum[:12])
}

func ManagedLaunchModeForPolicy(policy Policy) ManagedLaunchMode {
	normalized := policy.Normalize()
	if normalized.ManagementMode != ManagementModeManaged {
		return ManagedLaunchModeHeadless
	}
	if normalized.DefaultBrowserMode == BrowserModeHeaded {
		return ManagedLaunchModeHeaded
	}
	if runtime.GOOS == "darwin" && normalized.LoginMode == LoginModePromote {
		return ManagedLaunchModeBackground
	}
	return ManagedLaunchModeHeadless
}

func ManagedPlaywrightPathsFor(dataDir, provider, projectPath, sessionKey, profileKey string, mode ManagedLaunchMode) (ManagedPlaywrightPaths, error) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return ManagedPlaywrightPaths{}, fmt.Errorf("managed Playwright session key required")
	}
	profileKey = strings.TrimSpace(profileKey)
	if profileKey == "" {
		return ManagedPlaywrightPaths{}, fmt.Errorf("managed Playwright profile key required")
	}
	rootDir := filepath.Join(EffectiveDataDir(dataDir), "browser", "playwright")
	paths := ManagedPlaywrightPaths{
		DataDir:      EffectiveDataDir(dataDir),
		RootDir:      rootDir,
		SessionDir:   filepath.Join(rootDir, "sessions", sessionKey),
		StatePath:    filepath.Join(rootDir, "sessions", sessionKey, "state.json"),
		OutputDir:    filepath.Join(rootDir, "sessions", sessionKey, "output"),
		ProfileDir:   filepath.Join(rootDir, "profiles", profileKey),
		ProfileKey:   profileKey,
		SessionKey:   sessionKey,
		ProjectPath:  filepath.Clean(strings.TrimSpace(projectPath)),
		Provider:     strings.TrimSpace(strings.ToLower(provider)),
		LaunchMode:   mode.Normalize(),
		CreatedAtUTC: time.Now().UTC(),
	}
	if err := withManagedPlaywrightCleanupLock(paths.DataDir, func() error {
		for _, dir := range []string{paths.SessionDir, paths.OutputDir, paths.ProfileDir} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return ManagedPlaywrightPaths{}, err
	}
	return paths, nil
}

func ReadManagedPlaywrightState(dataDir, sessionKey string) (ManagedPlaywrightState, error) {
	statePath := filepath.Join(EffectiveDataDir(dataDir), "browser", "playwright", "sessions", strings.TrimSpace(sessionKey), "state.json")
	raw, err := os.ReadFile(statePath)
	if err != nil {
		return ManagedPlaywrightState{}, err
	}
	var state ManagedPlaywrightState
	if err := json.Unmarshal(raw, &state); err != nil {
		return ManagedPlaywrightState{}, err
	}
	return state.Normalize(), nil
}

func MarkManagedPlaywrightStateRevealed(dataDir, sessionKey string) (ManagedPlaywrightState, error) {
	var updated ManagedPlaywrightState
	err := withManagedPlaywrightVisibilityLock(dataDir, func() error {
		return WithManagedPlaywrightStateLock(dataDir, sessionKey, func() error {
			previous, err := ReadManagedPlaywrightState(dataDir, sessionKey)
			if err != nil {
				return err
			}
			updated, err = markManagedPlaywrightStateRevealedLocked(dataDir, sessionKey)
			if err != nil {
				return err
			}
			if err := writeManagedPlaywrightForegroundState(dataDir, updated); err != nil {
				_ = writeManagedPlaywrightStateFor(dataDir, sessionKey, previous)
				return err
			}
			return nil
		})
	})
	return updated, err
}

func markManagedPlaywrightStateRevealedLocked(dataDir, sessionKey string) (ManagedPlaywrightState, error) {
	state, err := ReadManagedPlaywrightState(dataDir, sessionKey)
	if err != nil {
		return ManagedPlaywrightState{}, err
	}
	if err := managedPlaywrightRevealModeError(state); err != nil {
		return ManagedPlaywrightState{}, err
	}
	state.Hidden = false
	state.UpdatedAt = time.Now().UTC()
	if err := writeManagedPlaywrightStateFor(dataDir, sessionKey, state); err != nil {
		return ManagedPlaywrightState{}, err
	}
	return state.Normalize(), nil
}

// RevealManagedPlaywrightSession records the reveal intent before raising the
// browser so the background monitor cannot re-hide the window mid-handoff.
func RevealManagedPlaywrightSession(dataDir, sessionKey string) (ManagedPlaywrightState, error) {
	return revealManagedPlaywrightSession(dataDir, sessionKey, nil)
}

func revealManagedPlaywrightSession(dataDir, sessionKey string, login *signInCheck) (ManagedPlaywrightState, error) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return ManagedPlaywrightState{}, fmt.Errorf("managed browser session key required")
	}

	var revealed ManagedPlaywrightState
	err := withManagedPlaywrightVisibilityLock(dataDir, func() error {
		previousForeground, hadPreviousForeground, err := readManagedPlaywrightForegroundState(dataDir)
		if err != nil {
			return err
		}
		if login != nil {
			if other, active := activeManagedPlaywrightForegroundStateLocked(dataDir); active && other.SessionKey != sessionKey {
				return fmt.Errorf("another session has the foreground browser")
			}
		}
		return WithManagedPlaywrightStateLock(dataDir, sessionKey, func() error {
			previous, err := ReadManagedPlaywrightState(dataDir, sessionKey)
			if err != nil {
				return err
			}
			if login != nil {
				if err := login.check(dataDir, previous, true); err != nil {
					return err
				}
			}
			updated, err := markManagedPlaywrightStateRevealedLocked(dataDir, sessionKey)
			if err != nil {
				return err
			}
			revealed = updated
			if err := writeManagedPlaywrightForegroundState(dataDir, updated); err != nil {
				_ = writeManagedPlaywrightStateFor(dataDir, sessionKey, previous)
				return err
			}
			err = managedPlaywrightStateRevealer(updated)
			if err == nil && login != nil {
				err = login.check(dataDir, updated, false)
				if err == nil {
					revealed.SignInCardID = login.block.CardID
					err = writeManagedPlaywrightStateFor(dataDir, sessionKey, revealed)
				}
				if err == nil {
					err = login.confirm(login.fingerprint)
				}
			}
			if err != nil {
				restored := previous.Normalize()
				restored.UpdatedAt = time.Now().UTC()
				if restoreErr := writeManagedPlaywrightStateFor(dataDir, sessionKey, restored); restoreErr != nil {
					return fmt.Errorf("%w; restore managed browser state: %v", err, restoreErr)
				}
				if restoreErr := restoreManagedPlaywrightForegroundState(dataDir, previousForeground, hadPreviousForeground); restoreErr != nil {
					return fmt.Errorf("%w; restore managed browser foreground state: %v", err, restoreErr)
				}
				revealed = restored.Normalize()
				return err
			}
			if login != nil {
				return nil
			}
			// Reveal intent alone must not enable sound: macOS may still be
			// activating the window, or activation may fail altogether.
			revealed.AudioAllowed = true
			return writeManagedPlaywrightStateFor(dataDir, sessionKey, revealed)
		})
	})
	return revealed.Normalize(), err
}

// RequestManagedPlaywrightSessionHide returns a revealed background browser to
// its launch-time hidden state. The wrapper monitor performs the OS-level hide
// asynchronously, so accepting a follow-up prompt does not wait on macOS
// Accessibility. Clearing this session's foreground marker lets that monitor
// resume enforcement without weakening another session's active handoff.
func RequestManagedPlaywrightSessionHide(dataDir, sessionKey string) (ManagedPlaywrightState, bool, error) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return ManagedPlaywrightState{}, false, fmt.Errorf("managed browser session key required")
	}

	var updated ManagedPlaywrightState
	requested := false
	background := false
	err := withManagedPlaywrightVisibilityLock(dataDir, func() error {
		if err := WithManagedPlaywrightStateLock(dataDir, sessionKey, func() error {
			state, err := ReadManagedPlaywrightState(dataDir, sessionKey)
			if err != nil {
				return err
			}
			updated = state.Normalize()
			if updated.SignInCardID != "" || updated.LaunchMode != ManagedLaunchModeBackground {
				return nil
			}
			background = true
			if !updated.Hidden || updated.AudioAllowed {
				updated.Hidden = true
				updated.AudioAllowed = false
				updated.UpdatedAt = time.Now().UTC()
				if err := writeManagedPlaywrightStateFor(dataDir, sessionKey, updated); err != nil {
					return err
				}
				requested = true
			}
			return nil
		}); err != nil {
			return err
		}
		if !background {
			return nil
		}

		foreground, ok, err := readManagedPlaywrightForegroundState(dataDir)
		if err != nil {
			return err
		}
		if ok && foreground.SessionKey == sessionKey {
			if err := os.Remove(managedPlaywrightForegroundStatePath(dataDir)); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
		return nil
	})
	return updated.Normalize(), requested, err
}

// HideManagedPlaywrightSession hides one managed browser only when no live
// foreground handoff targets that exact browser process. All managed Chromium
// sessions commonly share one app bundle, so app identity alone is too broad:
// it would leave every background sibling visible while one handoff is open.
func HideManagedPlaywrightSession(dataDir, sessionKey string, browser ManagedBrowserProcess) (bool, error) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return false, fmt.Errorf("managed browser session key required")
	}
	if browser.PID <= 0 {
		return false, fmt.Errorf("managed browser pid required")
	}

	hidden := false
	err := withManagedPlaywrightVisibilityLock(dataDir, func() error {
		foreground, active := activeManagedPlaywrightForegroundStateLocked(dataDir)
		if active && managedForegroundBrowserMatches(foreground, browser) {
			return nil
		}
		return WithManagedPlaywrightStateLock(dataDir, sessionKey, func() error {
			state, err := ReadManagedPlaywrightState(dataDir, sessionKey)
			if err != nil {
				return err
			}
			if state.BrowserPID > 0 && state.BrowserPID != browser.PID {
				return nil
			}
			if managedScreenshotLeaseActive(state, time.Now()) {
				return nil
			}
			if err := managedPlaywrightProcessHider(browser.PID); err != nil {
				return err
			}
			state.BrowserPID = browser.PID
			state.BrowserAppPath = managedPlaywrightFirstNonEmpty(browser.AppPath, state.BrowserAppPath)
			state.BrowserAppName = managedPlaywrightFirstNonEmpty(browser.AppName, state.BrowserAppName)
			state.BrowserExecutable = managedPlaywrightFirstNonEmpty(browser.ExecutablePath, state.BrowserExecutable)
			state.Hidden = true
			state.AudioAllowed = false
			state.UpdatedAt = time.Now().UTC()
			if err := writeManagedPlaywrightStateFor(dataDir, sessionKey, state); err != nil {
				return err
			}
			hidden = true
			return nil
		})
	})
	return hidden, err
}

func managedForegroundBrowserMatches(foreground ManagedPlaywrightState, candidate ManagedBrowserProcess) bool {
	foregroundPID := foreground.Normalize().BrowserPID
	if foregroundPID > 0 && candidate.PID > 0 {
		return foregroundPID == candidate.PID
	}
	return managedBrowserApplicationsOverlap(foreground, candidate)
}

func managedPlaywrightRevealModeError(state ManagedPlaywrightState) error {
	normalized := state.Normalize()
	if normalized.LaunchMode != ManagedLaunchModeHeadless {
		return nil
	}
	return fmt.Errorf("managed browser session %s was launched headless and has no window to reveal; reconnect it with a revealable browser mode", normalized.SessionKey)
}

func shouldEnforceManagedPlaywrightHide(keepHidden, hiddenByLCR, stateHidden bool, lastAttempt, now time.Time) bool {
	if !keepHidden || (hiddenByLCR && !stateHidden) {
		return false
	}
	if lastAttempt.IsZero() {
		return true
	}
	elapsed := now.Sub(lastAttempt)
	return elapsed < 0 || elapsed >= managedPlaywrightHideEnforcement
}

func managedPlaywrightFirstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// WithManagedPlaywrightStateLock serializes managed browser state transitions
// across the app process and the playwright-mcp monitor process.
func WithManagedPlaywrightStateLock(dataDir, sessionKey string, fn func() error) error {
	if fn == nil {
		return nil
	}
	lockPath := managedPlaywrightStateLockPath(dataDir, sessionKey)
	unlockLocal := managedPlaywrightStateLocks.Lock(lockPath)
	defer unlockLocal()

	lockFile, err := lockManagedPlaywrightState(lockPath)
	if err != nil {
		return err
	}
	defer unlockManagedPlaywrightState(lockFile)
	return fn()
}

// withManagedPlaywrightVisibilityLock serializes cross-session browser
// visibility transitions. State locks remain per session; this lock only wraps
// OS-level hide/reveal handoffs and their shared foreground marker.
func withManagedPlaywrightVisibilityLock(dataDir string, fn func() error) error {
	if fn == nil {
		return nil
	}
	lockPath := managedPlaywrightVisibilityLockPath(dataDir)
	unlockLocal := managedPlaywrightVisibilityLocks.Lock(lockPath)
	defer unlockLocal()

	lockFile, err := lockManagedPlaywrightState(lockPath)
	if err != nil {
		return err
	}
	defer unlockManagedPlaywrightState(lockFile)
	return fn()
}

func managedPlaywrightStateLockPath(dataDir, sessionKey string) string {
	return filepath.Join(EffectiveDataDir(dataDir), "browser", "playwright", "sessions", strings.TrimSpace(sessionKey), "state.lock")
}

func managedPlaywrightVisibilityLockPath(dataDir string) string {
	return filepath.Join(EffectiveDataDir(dataDir), "browser", "playwright", "visibility.lock")
}

func managedPlaywrightForegroundStatePath(dataDir string) string {
	return filepath.Join(EffectiveDataDir(dataDir), "browser", "playwright", "foreground.json")
}

func readManagedPlaywrightForegroundState(dataDir string) (ManagedPlaywrightState, bool, error) {
	raw, err := os.ReadFile(managedPlaywrightForegroundStatePath(dataDir))
	if os.IsNotExist(err) {
		return ManagedPlaywrightState{}, false, nil
	}
	if err != nil {
		return ManagedPlaywrightState{}, false, err
	}
	var state ManagedPlaywrightState
	if err := json.Unmarshal(raw, &state); err != nil {
		return ManagedPlaywrightState{}, false, err
	}
	return state.Normalize(), true, nil
}

func writeManagedPlaywrightForegroundState(dataDir string, state ManagedPlaywrightState) error {
	state = state.Normalize()
	if state.SessionKey == "" {
		return fmt.Errorf("managed browser foreground session key required")
	}
	path := managedPlaywrightForegroundStatePath(dataDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	tempFile, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tempPath := tempFile.Name()
	defer func() {
		_ = tempFile.Close()
		_ = os.Remove(tempPath)
	}()
	if _, err := tempFile.Write(raw); err != nil {
		return err
	}
	if err := tempFile.Chmod(0o644); err != nil {
		return err
	}
	if err := tempFile.Close(); err != nil {
		return err
	}
	return os.Rename(tempPath, path)
}

func restoreManagedPlaywrightForegroundState(dataDir string, previous ManagedPlaywrightState, existed bool) error {
	if existed {
		return writeManagedPlaywrightForegroundState(dataDir, previous)
	}
	err := os.Remove(managedPlaywrightForegroundStatePath(dataDir))
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func activeManagedPlaywrightForegroundStateLocked(dataDir string) (ManagedPlaywrightState, bool) {
	marked, ok, err := readManagedPlaywrightForegroundState(dataDir)
	if err != nil || !ok || marked.SessionKey == "" {
		return ManagedPlaywrightState{}, false
	}

	var current ManagedPlaywrightState
	err = WithManagedPlaywrightStateLock(dataDir, marked.SessionKey, func() error {
		var readErr error
		current, readErr = ReadManagedPlaywrightState(dataDir, marked.SessionKey)
		return readErr
	})
	if err != nil {
		return ManagedPlaywrightState{}, false
	}
	current = current.Normalize()
	if current.Hidden || current.SessionKey != marked.SessionKey {
		return ManagedPlaywrightState{}, false
	}
	if marked.BrowserPID > 0 && current.BrowserPID != marked.BrowserPID {
		return ManagedPlaywrightState{}, false
	}
	pid := current.BrowserPID
	if pid <= 0 {
		pid = current.MCPPID
	}
	if !processIsAlive(pid) {
		return ManagedPlaywrightState{}, false
	}
	return current, true
}

func managedBrowserApplicationsOverlap(foreground ManagedPlaywrightState, candidate ManagedBrowserProcess) bool {
	compared := false
	for _, pair := range [][2]string{
		{foreground.BrowserAppPath, candidate.AppPath},
		{foreground.BrowserExecutable, candidate.ExecutablePath},
		{foreground.BrowserAppName, candidate.AppName},
	} {
		left := strings.TrimSpace(pair[0])
		right := strings.TrimSpace(pair[1])
		if left == "" || right == "" {
			continue
		}
		compared = true
		if strings.EqualFold(filepath.Clean(left), filepath.Clean(right)) {
			return true
		}
	}
	// If either process lacks app identity metadata, suppressing the hide is
	// safer than collapsing an active handoff.
	return !compared
}

func lockManagedPlaywrightState(lockPath string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, fmt.Errorf("create managed Playwright state lock directory: %w", err)
	}
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open managed Playwright state lock: %w", err)
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX); err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("lock managed Playwright state: %w", err)
	}
	return file, nil
}

func unlockManagedPlaywrightState(file *os.File) {
	if file == nil {
		return
	}
	_ = syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	_ = file.Close()
}

func WriteManagedPlaywrightState(paths ManagedPlaywrightPaths, state ManagedPlaywrightState) error {
	return writeManagedPlaywrightStateFile(paths.StatePath, state)
}

func writeManagedPlaywrightStateFor(dataDir, sessionKey string, state ManagedPlaywrightState) error {
	targetSessionKey := managedPlaywrightFirstNonEmpty(state.SessionKey, sessionKey)
	if targetSessionKey == "" {
		return fmt.Errorf("managed Playwright session key required")
	}
	statePath := filepath.Join(EffectiveDataDir(dataDir), "browser", "playwright", "sessions", targetSessionKey, "state.json")
	if err := os.MkdirAll(filepath.Dir(statePath), 0o755); err != nil {
		return err
	}
	return writeManagedPlaywrightStateFile(statePath, state)
}

func writeManagedPlaywrightStateFile(statePath string, state ManagedPlaywrightState) error {
	normalized := state.Normalize()
	if normalized.UpdatedAt.IsZero() {
		normalized.UpdatedAt = time.Now().UTC()
	}
	raw, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(statePath, raw, 0o644)
}

func (s ManagedPlaywrightState) Normalize() ManagedPlaywrightState {
	normalized := s
	normalized.SessionKey = strings.TrimSpace(normalized.SessionKey)
	normalized.ProfileKey = strings.TrimSpace(normalized.ProfileKey)
	normalized.Provider = strings.TrimSpace(strings.ToLower(normalized.Provider))
	normalized.ProjectPath = filepath.Clean(strings.TrimSpace(normalized.ProjectPath))
	normalized.BrowserAppPath = strings.TrimSpace(normalized.BrowserAppPath)
	normalized.BrowserAppName = strings.TrimSpace(normalized.BrowserAppName)
	normalized.BrowserExecutable = strings.TrimSpace(normalized.BrowserExecutable)
	normalized.ProfileBackupPath = strings.TrimSpace(normalized.ProfileBackupPath)
	normalized.ProfileRecoveryReason = strings.TrimSpace(normalized.ProfileRecoveryReason)
	normalized.ProfilePreflightWarning = strings.TrimSpace(normalized.ProfilePreflightWarning)
	normalized.LaunchMode = normalized.LaunchMode.Normalize()
	normalized.Policy = normalized.Policy.Normalize()
	normalized.RevealSupported = normalized.BrowserPID > 0 || normalized.BrowserAppPath != "" || normalized.BrowserAppName != ""
	return normalized
}

func RevealManagedPlaywrightState(state ManagedPlaywrightState) error {
	normalized := state.Normalize()
	if err := managedPlaywrightRevealModeError(normalized); err != nil {
		return err
	}
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("managed browser reveal is currently only supported on macOS")
	}
	switch {
	case normalized.BrowserPID > 0:
		return setMacApplicationProcessVisible(normalized.BrowserPID, true, true)
	case normalized.BrowserAppPath != "":
		return setMacApplicationNamedProcessVisible(macAppName(normalized.BrowserAppPath, normalized.BrowserAppName), true, true)
	case normalized.BrowserAppName != "":
		return setMacApplicationNamedProcessVisible(normalized.BrowserAppName, true, true)
	default:
		return fmt.Errorf("managed browser window is not available for this session yet")
	}
}

func HideManagedBrowserProcess(pid int) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	if pid <= 0 {
		return fmt.Errorf("managed browser pid required")
	}
	return setMacApplicationProcessVisible(pid, false, false)
}

func setMacApplicationProcessVisible(pid int, visible, frontmost bool) error {
	args, err := macApplicationProcessVisibilityScript(pid, visible, frontmost)
	if err != nil {
		return err
	}
	if err := managedPlaywrightMacScriptRunner(args, managedPlaywrightMacScriptTimeout); err != nil {
		return fmt.Errorf("set managed browser process %d visibility: %w", pid, err)
	}
	return nil
}

func macApplicationProcessVisibilityScript(pid int, visible, frontmost bool) ([]string, error) {
	if pid <= 0 {
		return nil, fmt.Errorf("managed browser pid required")
	}
	visibleLiteral := "$.kCFBooleanTrue"
	if visible {
		visibleLiteral = "$.kCFBooleanFalse"
	}
	lines := []string{
		`ObjC.import("Foundation");`,
		`ObjC.import("AppKit");`,
		`ObjC.import("ApplicationServices");`,
		`const pid = ` + strconv.Itoa(pid) + `;`,
		`const applicationElement = $.AXUIElementCreateApplication(pid);`,
		`function currentApplicationState() {`,
		`  const application = $.NSRunningApplication.runningApplicationWithProcessIdentifier(pid);`,
		`  if (!application) {`,
		`    return { application: null, terminated: true, finishedLaunching: false, activationPolicy: -1, active: false };`,
		`  }`,
		`  return {`,
		`    application: application,`,
		`    terminated: Boolean(application.terminated),`,
		`    finishedLaunching: Boolean(application.finishedLaunching),`,
		`    activationPolicy: Number(application.activationPolicy),`,
		`    active: Boolean(application.active),`,
		`  };`,
		`}`,
		`function applicationStateSummary(state) {`,
		`  return "terminated=" + state.terminated + ", finishedLaunching=" + state.finishedLaunching + ", activationPolicy=" + state.activationPolicy + ", active=" + state.active;`,
		`}`,
		`function setAXBoolean(attribute, value) {`,
		`  const cannotComplete = -25204;`,
		`  let status = 0;`,
		`  for (let attempt = 0; attempt < 3; attempt++) {`,
		`    status = Number($.AXUIElementSetAttributeValue(applicationElement, $(attribute), value));`,
		`    if (status === 0) {`,
		`      return;`,
		`    }`,
		`    if (status !== cannotComplete || attempt === 2) {`,
		`      break;`,
		`    }`,
		`    $.NSThread.sleepForTimeInterval(0.100);`,
		`  }`,
		`  throw new Error("failed to set " + attribute + " for browser PID " + pid + " (AXError " + status + ")");`,
		`}`,
	}
	if !visible {
		lines = append(lines,
			`function hideProcessWhenReady() {`,
			`  const state = currentApplicationState();`,
			`  const prohibited = Number($.NSApplicationActivationPolicyProhibited);`,
			`  if (!state.application || state.terminated) {`,
			`    throw new Error("managed browser process " + pid + " is not available for background hiding (" + applicationStateSummary(state) + ")");`,
			`  }`,
			`  const earlyHideAccepted = Boolean(state.application.hide);`,
			`  if (earlyHideAccepted || Boolean(state.application.hidden)) {`,
			`    return;`,
			`  }`,
			`  if (!state.finishedLaunching || !isFinite(state.activationPolicy) || state.activationPolicy < 0 || state.activationPolicy === prohibited) {`,
			`    throw new Error("managed browser process " + pid + " is not ready for background hiding (" + applicationStateSummary(state) + ")");`,
			`  }`,
			`  setAXBoolean("AXHidden", `+visibleLiteral+`);`,
			`}`,
			`hideProcessWhenReady();`,
		)
		return []string{"-l", "JavaScript", "-e", strings.Join(lines, "\n")}, nil
	}

	if frontmost {
		lines = append(lines, `let activationAccepted = false;`)
	}
	lines = append(lines,
		`function updateProcessVisibility() {`,
		`  setAXBoolean("AXHidden", `+visibleLiteral+`);`,
	)
	if frontmost {
		lines = append(lines,
			`  setAXBoolean("AXFrontmost", $.kCFBooleanTrue);`,
			`  const state = currentApplicationState();`,
			`  if (!state.application) {`,
			`    throw new Error("managed browser process " + pid + " is not running");`,
			`  }`,
			`  const activationOptions = $.NSApplicationActivateAllWindows | $.NSApplicationActivateIgnoringOtherApps;`,
			`  activationAccepted = Boolean(state.application.activateWithOptions(activationOptions));`,
			`  setAXBoolean("AXFrontmost", $.kCFBooleanTrue);`,
		)
	}
	lines = append(lines, `}`)
	if frontmost {
		lines = append(lines,
			`function revealAndVerifyInteractive() {`,
			`  let state = currentApplicationState();`,
			`  const prohibited = Number($.NSApplicationActivationPolicyProhibited);`,
			`  for (let attempt = 0; attempt < 4; attempt++) {`,
			`    updateProcessVisibility();`,
			`    $.NSThread.sleepForTimeInterval(0.150);`,
			`    state = currentApplicationState();`,
			`    if (state.application && !state.terminated && isFinite(state.activationPolicy) && state.activationPolicy >= 0 && state.activationPolicy !== prohibited && state.active) {`,
			`      return;`,
			`    }`,
			`  }`,
			`  throw new Error("managed browser process " + pid + " did not become interactive (" + applicationStateSummary(state) + ", activationAccepted=" + activationAccepted + ")");`,
			`}`,
			`revealAndVerifyInteractive();`,
		)
	} else {
		// AXHidden can report success while NSRunningApplication remains hidden.
		// Use AppKit's unhide (without activation) and verify the actual state
		// before allowing a screenshot to reach Chromium's compositor.
		// unhide's return value can be false even when the app becomes visible.
		lines = append(lines,
			`function unhideAndVerify() {`,
			`  for (let attempt = 0; attempt < 4; attempt++) {`,
			`    let state = currentApplicationState();`,
			`    if (!state.application || state.terminated) {`,
			`      throw new Error("managed browser process " + pid + " is not running");`,
			`    }`,
			`    state.application.unhide;`,
			`    $.NSThread.sleepForTimeInterval(0.150);`,
			`    state = currentApplicationState();`,
			`    if (state.application && !state.terminated && !Boolean(state.application.hidden)) {`,
			`      return;`,
			`    }`,
			`  }`,
			`  throw new Error("managed browser process " + pid + " remained hidden after unhide");`,
			`}`,
			`unhideAndVerify();`,
		)
	}
	return []string{"-l", "JavaScript", "-e", strings.Join(lines, "\n")}, nil
}

func setMacApplicationNamedProcessVisible(appName string, visible, frontmost bool) error {
	args, err := macApplicationNamedProcessVisibilityScript(appName, visible, frontmost)
	if err != nil {
		return err
	}
	if err := managedPlaywrightMacScriptRunner(args, managedPlaywrightMacScriptTimeout); err != nil {
		return fmt.Errorf("set managed browser application %q visibility: %w", strings.TrimSpace(appName), err)
	}
	if visible && frontmost {
		scheduleMacApplicationNamedProcessDelayedRaise(appName)
	}
	return nil
}

func macApplicationNamedProcessVisibilityScript(appName string, visible, frontmost bool) ([]string, error) {
	appName = strings.TrimSpace(appName)
	if appName == "" {
		return nil, fmt.Errorf("managed browser app name required")
	}
	visibleLiteral := "false"
	if visible {
		visibleLiteral = "true"
	}
	lines := []string{
		`tell application "System Events"`,
		`set targetProcess to first application process whose name is ` + appleScriptStringLiteral(appName),
		`set visible of targetProcess to ` + visibleLiteral,
	}
	if frontmost {
		lines = append(lines,
			`set frontmost of targetProcess to true`,
			`try`,
			`if (count of windows of targetProcess) > 0 then`,
			`perform action "AXRaise" of window 1 of targetProcess`,
			`end if`,
			`end try`,
			`set frontmost of targetProcess to true`,
		)
	}
	lines = append(lines, `end tell`)
	args := make([]string, 0, len(lines)*2)
	for _, line := range lines {
		args = append(args, "-e", line)
	}
	return args, nil
}

func scheduleMacApplicationNamedProcessDelayedRaise(appName string) {
	args, err := macApplicationNamedProcessDelayedRaiseScript(appName, 300*time.Millisecond)
	if err != nil {
		return
	}
	go func() {
		_ = managedPlaywrightMacScriptRunner(args, managedPlaywrightMacScriptTimeout)
	}()
}

func runBoundedMacApplicationScript(args []string, timeout time.Duration) error {
	return runBoundedMacApplicationScriptWithCommand(args, timeout, exec.CommandContext)
}

func runBoundedMacApplicationScriptWithCommand(args []string, timeout time.Duration, command macApplicationCommandFactory) error {
	if timeout <= 0 {
		return fmt.Errorf("macOS browser window command timeout must be positive")
	}
	if command == nil {
		return fmt.Errorf("macOS browser window command factory required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := command(ctx, "osascript", args...)
	if cmd == nil {
		return fmt.Errorf("macOS browser window command factory returned no command")
	}
	configureIsolatedProcessGroup(cmd)
	cmd.WaitDelay = managedPlaywrightMacScriptWaitDelay
	output, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	bestEffortKillProcessGroup(cmd)
	detail := strings.TrimSpace(string(output))
	if ctxErr := ctx.Err(); ctxErr != nil {
		if detail != "" {
			return fmt.Errorf("osascript timed out after %s: %w; output: %s", timeout, ctxErr, detail)
		}
		return fmt.Errorf("osascript timed out after %s: %w", timeout, ctxErr)
	}
	if detail != "" {
		return fmt.Errorf("osascript failed: %w; output: %s", err, detail)
	}
	return fmt.Errorf("osascript failed: %w", err)
}

func macApplicationNamedProcessDelayedRaiseScript(appName string, delay time.Duration) ([]string, error) {
	appName = strings.TrimSpace(appName)
	if appName == "" {
		return nil, fmt.Errorf("managed browser app name required")
	}
	if delay < 0 {
		delay = 0
	}
	delayLiteral := strconv.FormatFloat(delay.Seconds(), 'f', 3, 64)
	lines := []string{
		`delay ` + delayLiteral,
		`tell application "System Events"`,
		`set targetProcess to first application process whose name is ` + appleScriptStringLiteral(appName),
		`set visible of targetProcess to true`,
		`set frontmost of targetProcess to true`,
		`try`,
		`if (count of windows of targetProcess) > 0 then`,
		`perform action "AXRaise" of window 1 of targetProcess`,
		`end if`,
		`end try`,
		`delay 0.300`,
		`set visible of targetProcess to true`,
		`set frontmost of targetProcess to true`,
		`try`,
		`if (count of windows of targetProcess) > 0 then`,
		`perform action "AXRaise" of window 1 of targetProcess`,
		`end if`,
		`end try`,
		`end tell`,
	}
	args := make([]string, 0, len(lines)*2)
	for _, line := range lines {
		args = append(args, "-e", line)
	}
	return args, nil
}

func appleScriptStringLiteral(value string) string {
	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	return `"` + escaped + `"`
}

func DetectManagedBrowserProcess(rootPID int) (ManagedBrowserProcess, bool, error) {
	processes, err := processSnapshot()
	if err != nil {
		return ManagedBrowserProcess{}, false, err
	}
	descendants := descendantProcesses(processes, rootPID)
	if len(descendants) == 0 {
		return ManagedBrowserProcess{}, false, nil
	}

	bestScore := -1
	best := ManagedBrowserProcess{}
	for _, process := range descendants {
		candidate, ok := managedBrowserCandidate(process)
		if !ok {
			continue
		}
		score := managedBrowserCandidateScore(process, candidate)
		if score > bestScore {
			bestScore = score
			best = candidate
		}
	}
	if bestScore < 0 {
		return ManagedBrowserProcess{}, false, nil
	}
	return best, true, nil
}

func processSnapshot() ([]osProcessSnapshot, error) {
	cmd := exec.Command("ps", "-axo", "pid=,ppid=,comm=,args=")
	raw, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	lines := strings.Split(string(raw), "\n")
	out := make([]osProcessSnapshot, 0, len(lines))
	for _, line := range lines {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 4 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		ppid, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		command := fields[2]
		args := strings.Join(fields[3:], " ")
		out = append(out, osProcessSnapshot{
			PID:     pid,
			PPID:    ppid,
			Command: command,
			Args:    args,
		})
	}
	return out, nil
}

func descendantProcesses(processes []osProcessSnapshot, rootPID int) []osProcessSnapshot {
	if rootPID <= 0 || len(processes) == 0 {
		return nil
	}
	childrenByParent := make(map[int][]osProcessSnapshot)
	for _, process := range processes {
		childrenByParent[process.PPID] = append(childrenByParent[process.PPID], process)
	}
	var out []osProcessSnapshot
	queue := []int{rootPID}
	for len(queue) > 0 {
		parent := queue[0]
		queue = queue[1:]
		for _, child := range childrenByParent[parent] {
			out = append(out, child)
			queue = append(queue, child.PID)
		}
	}
	return out
}

func managedBrowserCandidate(process osProcessSnapshot) (ManagedBrowserProcess, bool) {
	args := strings.TrimSpace(process.Args)
	appPath := extractMacAppPath(args)
	processName := filepath.Base(strings.TrimSpace(process.Command))
	if appPath == "" && !strings.Contains(strings.ToLower(processName), "chrome") && !strings.Contains(strings.ToLower(processName), "chromium") {
		return ManagedBrowserProcess{}, false
	}
	return ManagedBrowserProcess{
		PID:            process.PID,
		PPID:           process.PPID,
		Command:        strings.TrimSpace(process.Command),
		Args:           args,
		AppPath:        appPath,
		AppName:        macAppName(appPath, processName),
		ExecutablePath: managedBrowserExecutablePath(process, appPath),
	}, true
}

func managedBrowserCandidateScore(process osProcessSnapshot, candidate ManagedBrowserProcess) int {
	score := 0
	argsLower := strings.ToLower(process.Args)
	nameLower := strings.ToLower(filepath.Base(process.Command))
	if candidate.AppPath != "" {
		score += 10
	}
	if !strings.Contains(argsLower, "--type=") {
		score += 5
	}
	if strings.Contains(nameLower, "helper") || strings.Contains(argsLower, "helper") {
		score -= 10
	}
	if strings.Contains(argsLower, "--remote-debugging-port=") {
		score += 4
	}
	return score
}

func extractMacAppPath(args string) string {
	start := strings.Index(args, ".app/Contents/MacOS/")
	if start < 0 {
		return ""
	}
	appEnd := start + len(".app")
	prefix := args[:appEnd]
	firstSlash := strings.Index(prefix, "/")
	if firstSlash < 0 {
		return ""
	}
	return prefix[firstSlash:]
}

func managedBrowserExecutablePath(process osProcessSnapshot, appPath string) string {
	args := strings.TrimSpace(process.Args)
	if executable := executablePathFromMacAppArgs(args, appPath); executable != "" {
		return executable
	}
	if executable := firstProcessArg(args); executable != "" {
		return executable
	}
	return strings.TrimSpace(process.Command)
}

func executablePathFromMacAppArgs(args, appPath string) string {
	appPath = strings.TrimSpace(appPath)
	if args == "" || appPath == "" {
		return ""
	}
	contentsPrefix := appPath + "/Contents/MacOS/"
	if !strings.HasPrefix(args, contentsPrefix) {
		return ""
	}
	appExecutable := filepath.Join(appPath, "Contents", "MacOS", macAppName(appPath, ""))
	if strings.HasPrefix(args, appExecutable) {
		if len(args) == len(appExecutable) || args[len(appExecutable)] == ' ' {
			return appExecutable
		}
	}
	rest := strings.TrimPrefix(args, contentsPrefix)
	if end := strings.Index(rest, " --"); end >= 0 {
		rest = rest[:end]
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return ""
	}
	return contentsPrefix + rest
}

func firstProcessArg(args string) string {
	args = strings.TrimSpace(args)
	if args == "" {
		return ""
	}
	if strings.HasPrefix(args, `"`) {
		rest := strings.TrimPrefix(args, `"`)
		if end := strings.Index(rest, `"`); end >= 0 {
			return strings.TrimSpace(rest[:end])
		}
	}
	fields := strings.Fields(args)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

func macAppName(appPath, fallback string) string {
	if strings.TrimSpace(appPath) == "" {
		return strings.TrimSpace(fallback)
	}
	base := filepath.Base(appPath)
	return strings.TrimSuffix(base, filepath.Ext(base))
}
