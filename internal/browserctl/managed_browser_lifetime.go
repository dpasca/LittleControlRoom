package browserctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Managed Chromium is launched by Playwright as its own process-group leader,
// so killing an embedded session's process group never reaches it. These
// helpers tie the browser's lifetime back to its session: a browser whose
// automation owner is gone is closed instead of holding its profile.

const (
	// ManagedBrowserTerminateGrace is how long Chromium may take to shut down
	// after SIGTERM. A graceful exit flushes cookies and logins to the profile.
	ManagedBrowserTerminateGrace = 5 * time.Second

	managedBrowserKillWait            = 2 * time.Second
	managedBrowserTerminatePoll       = 50 * time.Millisecond
	managedBrowserSessionExitWait     = 5 * time.Second
	managedBrowserSessionExitWaitPoll = 100 * time.Millisecond
)

type ManagedBrowserOwnerState string

const (
	// ManagedBrowserOwnerAttached means the process that launched the browser
	// is still its parent, so an automation connection may still exist.
	ManagedBrowserOwnerAttached ManagedBrowserOwnerState = "attached"
	// ManagedBrowserOwnerOrphaned means the launching MCP server or worker is
	// gone. Nothing can drive the browser any more; it only holds the profile.
	ManagedBrowserOwnerOrphaned ManagedBrowserOwnerState = "orphaned"
)

// ManagedBrowserInstance describes one running managed Chromium main process.
type ManagedBrowserInstance struct {
	PID          int                      `json:"pid"`
	PPID         int                      `json:"ppid"`
	PGID         int                      `json:"pgid"`
	Age          time.Duration            `json:"-"`
	AgeSeconds   int64                    `json:"age_seconds"`
	ProfileKey   string                   `json:"profile_key"`
	ProfileDir   string                   `json:"profile_dir"`
	SessionKey   string                   `json:"session_key,omitempty"`
	Provider     string                   `json:"provider,omitempty"`
	ProjectPath  string                   `json:"project_path,omitempty"`
	LaunchMode   ManagedLaunchMode        `json:"launch_mode,omitempty"`
	Hidden       bool                     `json:"hidden"`
	Owner        ManagedBrowserOwnerState `json:"owner"`
	OwnerReason  string                   `json:"owner_reason,omitempty"`
	DebugPort    int                      `json:"debug_port,omitempty"`
	ProcessCount int                      `json:"process_count"`
	Executable   string                   `json:"executable,omitempty"`
}

func (b ManagedBrowserInstance) Orphaned() bool {
	return b.Owner == ManagedBrowserOwnerOrphaned
}

// ManagedBrowserTermination reports how one browser was stopped.
type ManagedBrowserTermination struct {
	PID                   int      `json:"pid"`
	PGID                  int      `json:"pgid,omitempty"`
	Reason                string   `json:"reason,omitempty"`
	Graceful              bool     `json:"graceful"`
	Forced                bool     `json:"forced"`
	AlreadyGone           bool     `json:"already_gone,omitempty"`
	RemovedSingletonFiles []string `json:"removed_singleton_files,omitempty"`
}

// ManagedProfileRelease reports what was done to free one managed profile.
type ManagedProfileRelease struct {
	ProfileDir            string                      `json:"profile_dir"`
	Terminated            []ManagedBrowserTermination `json:"terminated,omitempty"`
	RemovedSingletonFiles []string                    `json:"removed_singleton_files,omitempty"`
	// LiveHolder is a browser that still belongs to a live owner and was
	// therefore left running.
	LiveHolder *ManagedBrowserInstance `json:"live_holder,omitempty"`
}

type managedProcessInfo struct {
	PID     int
	PPID    int
	PGID    int
	State   string
	Elapsed time.Duration
	Args    string
}

func (p managedProcessInfo) zombie() bool {
	return strings.HasPrefix(strings.TrimSpace(p.State), "Z")
}

var (
	managedProcessTable          = readManagedProcessTable
	managedProcessLookup         = readManagedProcess
	managedBrowserSignal         = func(pid int, sig syscall.Signal) error { return syscall.Kill(pid, sig) }
	managedBrowserTerminateGrace = ManagedBrowserTerminateGrace
	managedBrowserReaps          sync.WaitGroup
)

// ProcessParentPID returns a live process's parent without forking `ps` where
// the platform allows it.
func ProcessParentPID(pid int) (int, bool) {
	ppid, _, ok := processParentAndGroup(pid)
	return ppid, ok
}

func readManagedProcessTable() ([]managedProcessInfo, error) {
	raw, err := exec.Command("ps", "-axww", "-o", "pid=,ppid=,pgid=,stat=,etime=,args=").Output()
	if err != nil {
		return nil, err
	}
	return parseManagedProcessTable(string(raw)), nil
}

// readManagedProcess inspects one PID. ok=false means the process is gone; an
// error means it could not be inspected and callers must not assume either way.
func readManagedProcess(pid int) (managedProcessInfo, bool, error) {
	if pid <= 0 {
		return managedProcessInfo{}, false, nil
	}
	if !processIsAlive(pid) {
		return managedProcessInfo{}, false, nil
	}
	raw, err := exec.Command("ps", "-ww", "-o", "pid=,ppid=,pgid=,stat=,etime=,args=", "-p", strconv.Itoa(pid)).Output()
	for _, process := range parseManagedProcessTable(string(raw)) {
		if process.PID == pid {
			return process, true, nil
		}
	}
	if !processIsAlive(pid) {
		return managedProcessInfo{}, false, nil
	}
	if err == nil {
		err = fmt.Errorf("process %d is not listed by ps", pid)
	}
	return managedProcessInfo{}, false, fmt.Errorf("inspect process %d: %w", pid, err)
}

func parseManagedProcessTable(raw string) []managedProcessInfo {
	lines := strings.Split(raw, "\n")
	out := make([]managedProcessInfo, 0, len(lines))
	for _, line := range lines {
		fields := strings.Fields(line)
		if len(fields) < 6 {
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
		pgid, err := strconv.Atoi(fields[2])
		if err != nil {
			continue
		}
		// Re-slice the original line so arguments keep their inner spacing.
		args := line
		for i := 0; i < 5; i++ {
			args = strings.TrimLeft(args, " \t")
			cut := strings.IndexAny(args, " \t")
			if cut < 0 {
				args = ""
				break
			}
			args = args[cut:]
		}
		out = append(out, managedProcessInfo{
			PID:     pid,
			PPID:    ppid,
			PGID:    pgid,
			State:   fields[3],
			Elapsed: parsePSElapsed(fields[4]),
			Args:    strings.TrimSpace(args),
		})
	}
	return out
}

// parsePSElapsed parses ps etime values in the form [[dd-]hh:]mm:ss.
func parsePSElapsed(raw string) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	days := 0
	if day, rest, ok := strings.Cut(raw, "-"); ok {
		value, err := strconv.Atoi(day)
		if err != nil {
			return 0
		}
		days = value
		raw = rest
	}
	parts := strings.Split(raw, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0
	}
	values := make([]int, len(parts))
	for i, part := range parts {
		value, err := strconv.Atoi(part)
		if err != nil {
			return 0
		}
		values[i] = value
	}
	hours, minutes, seconds := 0, values[0], values[1]
	if len(values) == 3 {
		hours, minutes, seconds = values[0], values[1], values[2]
	}
	return time.Duration(days)*24*time.Hour +
		time.Duration(hours)*time.Hour +
		time.Duration(minutes)*time.Minute +
		time.Duration(seconds)*time.Second
}

// managedBrowserProfileArg extracts the --user-data-dir value from a browser's
// command line. Playwright always passes it as one --user-data-dir=<path> arg.
func managedBrowserProfileArg(args string) string {
	const flag = "--user-data-dir="
	start := strings.Index(args, flag)
	if start < 0 {
		return ""
	}
	value := args[start+len(flag):]
	// The next Chromium switch ends the value; a managed profile path is LCR's
	// own directory and does not contain " --".
	if end := strings.Index(value, " --"); end >= 0 {
		value = value[:end]
	}
	return strings.TrimSpace(value)
}

// isManagedBrowserMainProcess reports whether a process is the Chromium main
// process for the given profile. Helpers (renderer, GPU, ...) carry --type=.
func isManagedBrowserMainProcess(process managedProcessInfo, profileDir string) bool {
	if process.PID <= 0 || process.zombie() {
		return false
	}
	profileDir = strings.TrimSpace(profileDir)
	if profileDir == "" {
		return false
	}
	if strings.Contains(process.Args, " --type=") {
		return false
	}
	value := managedBrowserProfileArg(process.Args)
	return value != "" && sameManagedProfilePath(value, profileDir)
}

func sameManagedProfilePath(left, right string) bool {
	left, right = filepath.Clean(strings.TrimSpace(left)), filepath.Clean(strings.TrimSpace(right))
	if left == right {
		return true
	}
	resolve := func(path string) (string, bool) {
		abs, err := filepath.Abs(path)
		if err != nil {
			return "", false
		}
		real, err := filepath.EvalSymlinks(abs)
		if err != nil {
			return "", false
		}
		return real, true
	}
	resolvedLeft, okLeft := resolve(left)
	resolvedRight, okRight := resolve(right)
	return okLeft && okRight && resolvedLeft == resolvedRight
}

// processMayReferenceProfile is deliberately loose: a live PID that does not
// even mention the profile's unique directory name cannot be its browser, so
// a SingletonLock naming it is stale (the PID was reused).
func processMayReferenceProfile(process managedProcessInfo, profileDir string) bool {
	name := filepath.Base(filepath.Clean(strings.TrimSpace(profileDir)))
	return name != "" && name != "." && strings.Contains(process.Args, name)
}

func managedBrowserDebugPort(args string) int {
	const flag = "--remote-debugging-port="
	start := strings.Index(args, flag)
	if start < 0 {
		return 0
	}
	value := args[start+len(flag):]
	if end := strings.IndexAny(value, " \t"); end >= 0 {
		value = value[:end]
	}
	port, err := strconv.Atoi(value)
	if err != nil || port <= 0 {
		return 0
	}
	return port
}

// classifyManagedBrowserOwner decides whether a browser's launcher is gone.
// Playwright spawns Chromium directly, so its launcher is its parent until the
// parent exits and the kernel reparents it (to PID 1 on macOS).
func classifyManagedBrowserOwner(process managedProcessInfo, record managedBrowserLaunchOwner, recordOK bool) (ManagedBrowserOwnerState, string) {
	if process.PPID <= 1 {
		return ManagedBrowserOwnerOrphaned, "its MCP server or worker exited; the browser was reparented to PID 1"
	}
	if recordOK && record.PID == process.PID && record.ParentPID > 1 && process.PPID != record.ParentPID {
		return ManagedBrowserOwnerOrphaned, fmt.Sprintf("its launcher (PID %d) exited", record.ParentPID)
	}
	return ManagedBrowserOwnerAttached, ""
}

func readManagedBrowserLaunchRecord(profileDir string) (managedBrowserLaunchOwner, bool) {
	raw, err := os.ReadFile(filepath.Join(profileDir, managedBrowserLaunchOwnerFile))
	if err != nil {
		return managedBrowserLaunchOwner{}, false
	}
	var record managedBrowserLaunchOwner
	if json.Unmarshal(raw, &record) != nil || record.PID <= 0 {
		return managedBrowserLaunchOwner{}, false
	}
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(record.Host) != strings.TrimSpace(host) {
		return managedBrowserLaunchOwner{}, false
	}
	return record, true
}

// TerminateManagedBrowser stops one managed Chromium: SIGTERM first so the
// profile is flushed (logins survive), then SIGKILL for its whole process
// group. It refuses a PID that is no longer that profile's browser.
func TerminateManagedBrowser(pid int, profileDir string) (ManagedBrowserTermination, error) {
	return terminateManagedBrowser(pid, profileDir, managedBrowserTerminateGrace)
}

func terminateManagedBrowser(pid int, profileDir string, grace time.Duration) (ManagedBrowserTermination, error) {
	result := ManagedBrowserTermination{PID: pid}
	process, alive, err := managedProcessLookup(pid)
	if err != nil {
		return result, err
	}
	if !alive || process.zombie() {
		result.AlreadyGone = true
		result.RemovedSingletonFiles, _ = cleanStaleManagedPlaywrightSingletonFiles(profileDir)
		return result, nil
	}
	if !isManagedBrowserMainProcess(process, profileDir) {
		return result, fmt.Errorf("process %d is not the managed browser for %s", pid, profileDir)
	}
	result.PGID = process.PGID
	groupLeader := process.PGID == process.PID && process.PGID > 1

	if err := managedBrowserSignal(pid, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return result, fmt.Errorf("send SIGTERM to browser %d: %w", pid, err)
	}
	result.Graceful = waitManagedProcessExit(pid, grace)
	if !result.Graceful {
		result.Forced = true
	}
	// Helpers normally exit with the main process; a group kill reaps any that
	// did not, and is the only signal that reaches a stuck main process.
	if groupLeader {
		if err := managedBrowserSignal(-process.PGID, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) && !result.Graceful {
			return result, fmt.Errorf("kill browser process group %d: %w", process.PGID, err)
		}
	} else if !result.Graceful {
		if err := managedBrowserSignal(pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
			return result, fmt.Errorf("kill browser %d: %w", pid, err)
		}
	}
	if !result.Graceful && !waitManagedProcessExit(pid, managedBrowserKillWait) {
		return result, fmt.Errorf("browser %d did not exit after SIGKILL", pid)
	}
	result.RemovedSingletonFiles, _ = cleanStaleManagedPlaywrightSingletonFiles(profileDir)
	return result, nil
}

func waitManagedProcessExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if !processIsAlive(pid) {
			return true
		}
		if !time.Now().Before(deadline) {
			// The parent may not have reaped it yet; a zombie has exited.
			process, alive, err := managedProcessLookup(pid)
			return err == nil && (!alive || process.zombie())
		}
		time.Sleep(managedBrowserTerminatePoll)
	}
}

type managedProfileReleaseOptions struct {
	// callerParentPID is set by the launch guard. A live browser launched by
	// the same parent that is launching again has been abandoned by it:
	// Playwright keeps one persistent context per profile.
	callerParentPID int
}

// ReleaseOrphanedManagedBrowserProfile prepares a profile for use: it closes a
// holder whose owner is gone and clears a stale SingletonLock. A browser that
// still belongs to a live owner is left alone and reported as LiveHolder.
func ReleaseOrphanedManagedBrowserProfile(profileDir string) (ManagedProfileRelease, error) {
	return releaseManagedBrowserProfile(profileDir, managedProfileReleaseOptions{})
}

func releaseManagedBrowserProfile(profileDir string, opts managedProfileReleaseOptions) (ManagedProfileRelease, error) {
	profileDir = strings.TrimSpace(profileDir)
	release := ManagedProfileRelease{ProfileDir: profileDir}
	if profileDir == "" {
		return release, fmt.Errorf("managed Playwright profile dir required")
	}
	record, recordOK := readManagedBrowserLaunchRecord(profileDir)
	lockPID := 0
	if target, ok := singletonLockTarget(filepath.Join(profileDir, "SingletonLock")); ok {
		if host, pid, ok := parseSingletonLockTarget(target); ok {
			if localHost, err := os.Hostname(); err == nil && strings.TrimSpace(host) == strings.TrimSpace(localHost) {
				lockPID = pid
			}
		}
	}
	candidates := []int{}
	if lockPID > 0 {
		candidates = append(candidates, lockPID)
	}
	if recordOK && record.PID != lockPID {
		candidates = append(candidates, record.PID)
	}

	var errs []error
	staleLock := false
	for _, pid := range candidates {
		process, alive, err := managedProcessLookup(pid)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !alive || process.zombie() {
			continue
		}
		if !isManagedBrowserMainProcess(process, profileDir) {
			// A reused PID cannot keep a dead browser's lock alive. A launch
			// reservation (the guard just before exec) names the profile.
			if pid == lockPID && !processMayReferenceProfile(process, profileDir) {
				staleLock = true
			}
			continue
		}
		owner, reason := classifyManagedBrowserOwner(process, record, recordOK)
		if owner == ManagedBrowserOwnerAttached && opts.callerParentPID > 1 && process.PPID == opts.callerParentPID {
			owner, reason = ManagedBrowserOwnerOrphaned, fmt.Sprintf("its launcher (PID %d) is launching a new browser for the same profile, so it lost track of this one", process.PPID)
		}
		if owner == ManagedBrowserOwnerAttached {
			holder := managedBrowserInstanceFromProcess(process, profileDir, record, recordOK)
			release.LiveHolder = &holder
			continue
		}
		termination, err := terminateManagedBrowser(pid, profileDir, managedBrowserTerminateGrace)
		termination.Reason = reason
		if err != nil {
			errs = append(errs, err)
			continue
		}
		release.Terminated = append(release.Terminated, termination)
		release.RemovedSingletonFiles = appendUniqueStrings(release.RemovedSingletonFiles, termination.RemovedSingletonFiles...)
	}
	if staleLock {
		removed, err := removeManagedPlaywrightSingletonFilesIfTarget(profileDir, lockPID)
		if err != nil {
			errs = append(errs, err)
		}
		release.RemovedSingletonFiles = appendUniqueStrings(release.RemovedSingletonFiles, removed...)
	}
	removed, err := cleanStaleManagedPlaywrightSingletonFiles(profileDir)
	if err != nil {
		errs = append(errs, err)
	}
	release.RemovedSingletonFiles = appendUniqueStrings(release.RemovedSingletonFiles, removed...)
	return release, errors.Join(errs...)
}

// removeManagedPlaywrightSingletonFilesIfTarget removes Chromium's singleton
// files only while the lock still names the PID that was found to be stale.
func removeManagedPlaywrightSingletonFilesIfTarget(profileDir string, pid int) ([]string, error) {
	target, ok := singletonLockTarget(filepath.Join(profileDir, "SingletonLock"))
	if !ok {
		return nil, nil
	}
	if _, lockPID, ok := parseSingletonLockTarget(target); !ok || lockPID != pid {
		return nil, nil
	}
	return removeManagedPlaywrightSingletonFiles(profileDir)
}

func appendUniqueStrings(values []string, additions ...string) []string {
	for _, addition := range additions {
		found := false
		for _, value := range values {
			if value == addition {
				found = true
				break
			}
		}
		if !found {
			values = append(values, addition)
		}
	}
	return values
}

func managedPlaywrightProfilesDir(dataDir string) string {
	return filepath.Join(managedPlaywrightRootDir(dataDir), "profiles")
}

func managedPlaywrightProfileDir(dataDir, profileKey string) string {
	return filepath.Join(managedPlaywrightProfilesDir(dataDir), strings.TrimSpace(profileKey))
}

func managedBrowserInstanceFromProcess(process managedProcessInfo, profileDir string, record managedBrowserLaunchOwner, recordOK bool) ManagedBrowserInstance {
	owner, reason := classifyManagedBrowserOwner(process, record, recordOK)
	instance := ManagedBrowserInstance{
		PID:         process.PID,
		PPID:        process.PPID,
		PGID:        process.PGID,
		Age:         process.Elapsed,
		AgeSeconds:  int64(process.Elapsed / time.Second),
		ProfileKey:  filepath.Base(profileDir),
		ProfileDir:  profileDir,
		Owner:       owner,
		OwnerReason: reason,
		DebugPort:   managedBrowserDebugPort(process.Args),
		Executable:  firstProcessArg(process.Args),
	}
	if recordOK && record.PID == process.PID {
		instance.SessionKey = strings.TrimSpace(record.SessionKey)
	}
	return instance
}

// managedBrowserSessionIndex attributes running browsers to session states.
type managedBrowserSessionIndex struct {
	bySession map[string]ManagedPlaywrightState
	byProfile map[string][]ManagedPlaywrightState
}

func loadManagedBrowserSessionIndex(dataDir string) managedBrowserSessionIndex {
	index := managedBrowserSessionIndex{
		bySession: map[string]ManagedPlaywrightState{},
		byProfile: map[string][]ManagedPlaywrightState{},
	}
	entries, err := os.ReadDir(filepath.Join(managedPlaywrightRootDir(dataDir), "sessions"))
	if err != nil {
		return index
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		state, err := ReadManagedPlaywrightState(dataDir, entry.Name())
		if err != nil || state.SessionKey == "" {
			continue
		}
		index.bySession[state.SessionKey] = state
		index.byProfile[state.ProfileKey] = append(index.byProfile[state.ProfileKey], state)
	}
	for key := range index.byProfile {
		states := index.byProfile[key]
		sort.SliceStable(states, func(i, j int) bool { return states[i].UpdatedAt.After(states[j].UpdatedAt) })
	}
	return index
}

// attribute fills in the session that owns a browser. The launch record is
// exact; otherwise prefer the session whose MCP server is the browser's
// parent, then one that recorded this PID, then the last user of the profile.
func (index managedBrowserSessionIndex) attribute(instance *ManagedBrowserInstance) {
	if instance == nil {
		return
	}
	var chosen ManagedPlaywrightState
	found := false
	recordedKey := strings.TrimSpace(instance.SessionKey)
	if recordedKey != "" {
		chosen, found = index.bySession[recordedKey]
	}
	states := index.byProfile[instance.ProfileKey]
	if !found && instance.Owner == ManagedBrowserOwnerAttached {
		for _, state := range states {
			if state.MCPPID > 0 && state.MCPPID == instance.PPID {
				chosen, found = state, true
				break
			}
		}
	}
	if !found {
		for _, state := range states {
			if state.BrowserPID == instance.PID {
				chosen, found = state, true
				break
			}
		}
	}
	if !found && len(states) > 0 {
		chosen, found = states[0], true
	}
	if !found {
		return
	}
	instance.SessionKey = chosen.SessionKey
	if recordedKey != "" {
		// The launch record names the owner exactly, even if its state is gone.
		instance.SessionKey = recordedKey
	}
	instance.Provider = chosen.Provider
	instance.ProjectPath = chosen.ProjectPath
	instance.LaunchMode = chosen.LaunchMode
	instance.Hidden = chosen.Hidden
}

// ListManagedBrowsers returns every running managed Chromium main process
// under the data dir, attributed to its project and session where known.
func ListManagedBrowsers(dataDir string) ([]ManagedBrowserInstance, error) {
	processes, err := managedProcessTable()
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}
	profilesDir := filepath.Clean(managedPlaywrightProfilesDir(dataDir))
	groupSizes := map[int]int{}
	for _, process := range processes {
		groupSizes[process.PGID]++
	}
	records := map[string]managedBrowserLaunchOwner{}
	recordOK := map[string]bool{}
	var instances []ManagedBrowserInstance
	for _, process := range processes {
		if strings.Contains(process.Args, " --type=") {
			continue
		}
		profileDir := managedBrowserProfileArg(process.Args)
		if profileDir == "" || !sameManagedProfilePath(filepath.Dir(profileDir), profilesDir) {
			continue
		}
		profileDir = filepath.Clean(profileDir)
		if !isManagedBrowserMainProcess(process, profileDir) {
			continue
		}
		if _, seen := recordOK[profileDir]; !seen {
			records[profileDir], recordOK[profileDir] = readManagedBrowserLaunchRecord(profileDir)
		}
		instance := managedBrowserInstanceFromProcess(process, profileDir, records[profileDir], recordOK[profileDir])
		if process.PGID == process.PID {
			instance.ProcessCount = groupSizes[process.PGID]
		} else {
			instance.ProcessCount = 1
		}
		instances = append(instances, instance)
	}
	if len(instances) == 0 {
		return nil, nil
	}
	index := loadManagedBrowserSessionIndex(dataDir)
	for i := range instances {
		index.attribute(&instances[i])
	}
	sort.SliceStable(instances, func(i, j int) bool {
		if instances[i].Orphaned() != instances[j].Orphaned() {
			return instances[i].Orphaned()
		}
		if instances[i].Age != instances[j].Age {
			return instances[i].Age > instances[j].Age
		}
		return instances[i].PID < instances[j].PID
	})
	return instances, nil
}

// CloseManagedBrowser closes one running managed browser chosen by PID, for
// example from the TUI browser list. Only LCR-managed profiles are accepted.
func CloseManagedBrowser(dataDir string, pid int) (ManagedBrowserTermination, error) {
	process, alive, err := managedProcessLookup(pid)
	if err != nil {
		return ManagedBrowserTermination{PID: pid}, err
	}
	if !alive || process.zombie() {
		return ManagedBrowserTermination{PID: pid, AlreadyGone: true}, nil
	}
	profileDir := filepath.Clean(managedBrowserProfileArg(process.Args))
	if profileDir == "." || !sameManagedProfilePath(filepath.Dir(profileDir), managedPlaywrightProfilesDir(dataDir)) {
		return ManagedBrowserTermination{PID: pid}, fmt.Errorf("process %d is not a Little Control Room managed browser", pid)
	}
	termination, err := terminateManagedBrowser(pid, profileDir, managedBrowserTerminateGrace)
	termination.Reason = "closed by request"
	if err != nil {
		return termination, err
	}
	clearManagedBrowserFromSessionStates(dataDir, filepath.Base(profileDir), pid)
	return termination, nil
}

// clearManagedBrowserFromSessionStates detaches a stopped browser from every
// session state that recorded it, so reveal and attention flows stop offering
// a window that no longer exists.
func clearManagedBrowserFromSessionStates(dataDir, profileKey string, pid int) {
	if pid <= 0 {
		return
	}
	index := loadManagedBrowserSessionIndex(dataDir)
	for _, state := range index.byProfile[profileKey] {
		if state.BrowserPID != pid {
			continue
		}
		sessionKey := state.SessionKey
		_ = WithManagedPlaywrightStateLock(dataDir, sessionKey, func() error {
			latest, err := ReadManagedPlaywrightState(dataDir, sessionKey)
			if err != nil || latest.BrowserPID != pid {
				return nil
			}
			latest.BrowserPID = 0
			latest.BrowserAppPath = ""
			latest.BrowserAppName = ""
			latest.BrowserExecutable = ""
			latest.RevealSupported = false
			latest.UpdatedAt = time.Now().UTC()
			return writeManagedPlaywrightStateFor(dataDir, sessionKey, latest)
		})
	}
}

// ReapOrphanedManagedBrowsers closes every managed browser whose owner is gone.
func ReapOrphanedManagedBrowsers(dataDir string) ([]ManagedBrowserTermination, error) {
	instances, err := ListManagedBrowsers(dataDir)
	if err != nil {
		return nil, err
	}
	var terminated []ManagedBrowserTermination
	var errs []error
	for _, instance := range instances {
		if !instance.Orphaned() {
			continue
		}
		termination, err := terminateManagedBrowser(instance.PID, instance.ProfileDir, managedBrowserTerminateGrace)
		termination.Reason = instance.OwnerReason
		if err != nil {
			errs = append(errs, err)
			continue
		}
		terminated = append(terminated, termination)
		clearManagedBrowserFromSessionStates(dataDir, instance.ProfileKey, instance.PID)
	}
	return terminated, errors.Join(errs...)
}

// ReapManagedPlaywrightSession runs after an embedded session's provider
// process exits. It waits briefly for the provider's process group (which
// contains the MCP servers) to disappear, then closes the session profile's
// browser if its owner is gone. A browser of another live session that shares
// the profile is left alone.
func ReapManagedPlaywrightSession(dataDir, sessionKey string, providerPGID int) (ManagedProfileRelease, error) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return ManagedProfileRelease{}, nil
	}
	state, err := ReadManagedPlaywrightState(dataDir, sessionKey)
	if errors.Is(err, os.ErrNotExist) {
		return ManagedProfileRelease{}, nil
	}
	if err != nil {
		return ManagedProfileRelease{}, err
	}
	if strings.TrimSpace(state.ProfileKey) == "" {
		return ManagedProfileRelease{}, nil
	}
	waitManagedProcessGroupExit(providerPGID, managedBrowserSessionExitWait)
	profileDir := managedPlaywrightProfileDir(dataDir, state.ProfileKey)
	release, err := ReleaseOrphanedManagedBrowserProfile(profileDir)
	for _, termination := range release.Terminated {
		clearManagedBrowserFromSessionStates(dataDir, state.ProfileKey, termination.PID)
	}
	return release, err
}

// ReapManagedPlaywrightSessionAsync runs ReapManagedPlaywrightSession in the
// background; WaitForManagedBrowserReaps lets shutdown wait for it.
func ReapManagedPlaywrightSessionAsync(dataDir, sessionKey string, providerPGID int, report func(ManagedProfileRelease, error)) {
	if strings.TrimSpace(sessionKey) == "" {
		return
	}
	managedBrowserReaps.Add(1)
	go func() {
		defer managedBrowserReaps.Done()
		release, err := ReapManagedPlaywrightSession(dataDir, sessionKey, providerPGID)
		if report != nil {
			report(release, err)
		}
	}()
}

// WaitForManagedBrowserReaps waits up to timeout for background session reaps.
// settle first gives providers that were just killed time to be waited on and
// schedule their reap.
func WaitForManagedBrowserReaps(settle, timeout time.Duration) bool {
	if settle > 0 {
		if settle > timeout {
			settle = timeout
		}
		time.Sleep(settle)
		timeout -= settle
	}
	done := make(chan struct{})
	go func() {
		managedBrowserReaps.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(timeout):
		return false
	}
}

func waitManagedProcessGroupExit(pgid int, timeout time.Duration) {
	if pgid <= 1 {
		return
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		err := syscall.Kill(-pgid, 0)
		if errors.Is(err, syscall.ESRCH) {
			return
		}
		time.Sleep(managedBrowserSessionExitWaitPoll)
	}
}

// ManagedBrowserRestart reports the outcome of a session's restart request.
type ManagedBrowserRestart struct {
	SessionKey            string                      `json:"session_key"`
	ProfileDir            string                      `json:"profile_dir"`
	Terminated            []ManagedBrowserTermination `json:"terminated,omitempty"`
	RemovedSingletonFiles []string                    `json:"removed_singleton_files,omitempty"`
	HeldBy                *ManagedBrowserInstance     `json:"held_by,omitempty"`
}

// RestartManagedPlaywrightSessionBrowser closes the browser holding a
// session's profile when it belongs to that session (including one its own MCP
// server lost track of) or when its owner is gone. The next Playwright call
// launches a fresh browser on the same profile, so logins persist.
func RestartManagedPlaywrightSessionBrowser(dataDir, sessionKey string) (ManagedBrowserRestart, error) {
	return RestartManagedBrowserForConversation(dataDir, sessionKey, "")
}

// RestartManagedBrowserForConversation also accepts the runtime's stable
// conversation identity. Only orphan recovery on a resumed task uses it.
func RestartManagedBrowserForConversation(dataDir, sessionKey, conversationID string) (ManagedBrowserRestart, error) {
	sessionKey = strings.TrimSpace(sessionKey)
	restart := ManagedBrowserRestart{SessionKey: sessionKey}
	if sessionKey == "" {
		return restart, fmt.Errorf("managed browser session key required")
	}
	state, err := ReadManagedPlaywrightState(dataDir, sessionKey)
	if err != nil {
		return restart, fmt.Errorf("read managed browser state: %w", err)
	}
	if state.SessionKey != sessionKey || state.ProfileKey == "" || !filepath.IsLocal(state.ProfileKey) || state.ProfileKey == "." || filepath.Base(state.ProfileKey) != state.ProfileKey || strings.TrimSpace(state.ProfileKey) != state.ProfileKey {
		return restart, fmt.Errorf("managed browser state for session %s has no valid profile", sessionKey)
	}
	profileDir := managedPlaywrightProfileDir(dataDir, state.ProfileKey)
	restart.ProfileDir = profileDir
	// Serialize the ownership check and release with guarded Chromium launches.
	info, err := os.Lstat(profileDir)
	if err != nil || !info.IsDir() {
		return restart, fmt.Errorf("managed browser profile unavailable")
	}
	lock, err := lockManagedPlaywrightState(filepath.Join(profileDir, ".lcr-launch.lock"))
	if err != nil {
		return restart, err
	}
	defer unlockManagedPlaywrightState(lock)
	if handled, err := recoverRenamedHost(dataDir, state, conversationID, &restart); handled || err != nil {
		return restart, err
	}

	processes, err := managedProcessTable()
	if err != nil {
		return restart, fmt.Errorf("list processes: %w", err)
	}
	record, recordOK := readManagedBrowserLaunchRecord(profileDir)
	var errs []error
	for _, process := range processes {
		if !isManagedBrowserMainProcess(process, profileDir) {
			continue
		}
		instance := managedBrowserInstanceFromProcess(process, profileDir, record, recordOK)
		ownedBySession := (instance.SessionKey == sessionKey) ||
			(state.MCPPID > 1 && process.PPID == state.MCPPID) ||
			(state.OwnerPID > 1 && process.PPID == state.OwnerPID)
		if instance.Owner == ManagedBrowserOwnerAttached && !ownedBySession {
			loadManagedBrowserSessionIndex(dataDir).attribute(&instance)
			restart.HeldBy = &instance
			continue
		}
		reason := instance.OwnerReason
		if reason == "" {
			reason = "restart requested by its session"
		}
		termination, err := terminateManagedBrowser(process.PID, profileDir, managedBrowserTerminateGrace)
		termination.Reason = reason
		if err != nil {
			errs = append(errs, err)
			continue
		}
		restart.Terminated = append(restart.Terminated, termination)
		restart.RemovedSingletonFiles = appendUniqueStrings(restart.RemovedSingletonFiles, termination.RemovedSingletonFiles...)
		clearManagedBrowserFromSessionStates(dataDir, state.ProfileKey, process.PID)
	}
	release, err := releaseManagedBrowserProfile(profileDir, managedProfileReleaseOptions{})
	if err != nil {
		errs = append(errs, err)
	}
	restart.Terminated = append(restart.Terminated, release.Terminated...)
	restart.RemovedSingletonFiles = appendUniqueStrings(restart.RemovedSingletonFiles, release.RemovedSingletonFiles...)
	if restart.HeldBy == nil && release.LiveHolder != nil {
		holder := *release.LiveHolder
		loadManagedBrowserSessionIndex(dataDir).attribute(&holder)
		restart.HeldBy = &holder
	}
	if restart.HeldBy == nil {
		if err := checkManagedBrowserProfileOwner(profileDir); err != nil {
			errs = append(errs, fmt.Errorf("managed browser profile still blocked: %w", err))
		}
	}
	return restart, errors.Join(errs...)
}
