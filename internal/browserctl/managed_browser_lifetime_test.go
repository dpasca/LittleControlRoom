package browserctl

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParsePSElapsed(t *testing.T) {
	for raw, want := range map[string]time.Duration{
		"02:49":       2*time.Minute + 49*time.Second,
		"12:47:57":    12*time.Hour + 47*time.Minute + 57*time.Second,
		"01-00:53:08": 24*time.Hour + 53*time.Minute + 8*time.Second,
		"":            0,
		"garbage":     0,
	} {
		if got := parsePSElapsed(raw); got != want {
			t.Errorf("parsePSElapsed(%q) = %s, want %s", raw, got, want)
		}
	}
}

func TestParseManagedProcessTableKeepsArgumentSpacing(t *testing.T) {
	processes := parseManagedProcessTable("  398 11676   398 Ss   01-01:02:16 /Apps/Google Chrome.app/Contents/MacOS/Google Chrome --user-data-dir=/p/profiles/k --remote-debugging-port=57656\n")
	if len(processes) != 1 {
		t.Fatalf("processes = %#v", processes)
	}
	got := processes[0]
	if got.PID != 398 || got.PPID != 11676 || got.PGID != 398 || got.State != "Ss" || got.Elapsed != 25*time.Hour+2*time.Minute+16*time.Second {
		t.Fatalf("process = %#v", got)
	}
	if got.Args != "/Apps/Google Chrome.app/Contents/MacOS/Google Chrome --user-data-dir=/p/profiles/k --remote-debugging-port=57656" {
		t.Fatalf("args = %q", got.Args)
	}
	if managedBrowserProfileArg(got.Args) != "/p/profiles/k" || managedBrowserDebugPort(got.Args) != 57656 {
		t.Fatalf("profile/port parse failed for %q", got.Args)
	}
	if !isManagedBrowserMainProcess(got, "/p/profiles/k") {
		t.Fatal("main browser process not recognized")
	}
	helper := got
	helper.Args += " --type=renderer"
	if isManagedBrowserMainProcess(helper, "/p/profiles/k") {
		t.Fatal("renderer helper treated as the main browser process")
	}
}

func TestTerminateManagedBrowserStopsGracefullyWithTERM(t *testing.T) {
	profile := t.TempDir()
	pid := startFakeManagedBrowser(t, profile, false)
	writeSingletonLockFor(t, profile, pid)

	result, err := terminateManagedBrowser(pid, profile, 3*time.Second)
	if err != nil {
		t.Fatalf("terminate: %v", err)
	}
	if !result.Graceful || result.Forced || result.PGID != pid {
		t.Fatalf("result = %#v, want graceful TERM exit of group leader", result)
	}
	if !processGone(pid) {
		t.Fatal("browser still running")
	}
	if strings.Join(result.RemovedSingletonFiles, ",") != "SingletonLock" {
		t.Fatalf("removed singleton files = %#v", result.RemovedSingletonFiles)
	}
}

func TestTerminateManagedBrowserKillsProcessGroupWhenTERMIsIgnored(t *testing.T) {
	profile := t.TempDir()
	pid := startFakeManagedBrowser(t, profile, true)

	result, err := terminateManagedBrowser(pid, profile, 200*time.Millisecond)
	if err != nil {
		t.Fatalf("terminate: %v", err)
	}
	if result.Graceful || !result.Forced {
		t.Fatalf("result = %#v, want forced group kill", result)
	}
	if !processGone(pid) {
		t.Fatal("browser still running after SIGKILL")
	}
}

func TestTerminateManagedBrowserRefusesProcessThatIsNotTheProfileBrowser(t *testing.T) {
	profile := t.TempDir()
	other := startFakeManagedBrowser(t, t.TempDir(), false)
	if _, err := terminateManagedBrowser(other, profile, time.Second); err == nil {
		t.Fatal("terminated a browser for a different profile")
	}
	if processGone(other) {
		t.Fatal("unrelated browser was stopped")
	}
}

func TestReleaseClosesOrphanedHolderAndClearsItsLock(t *testing.T) {
	profile := t.TempDir()
	pid := startFakeManagedBrowser(t, profile, false)
	writeSingletonLockFor(t, profile, pid)
	withOrphanedPPID(t, pid)

	release, err := ReleaseOrphanedManagedBrowserProfile(profile)
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	if len(release.Terminated) != 1 || release.Terminated[0].PID != pid || !strings.Contains(release.Terminated[0].Reason, "PID 1") {
		t.Fatalf("terminated = %#v", release.Terminated)
	}
	if release.LiveHolder != nil {
		t.Fatalf("live holder = %#v", release.LiveHolder)
	}
	if !processGone(pid) {
		t.Fatal("orphaned browser still running")
	}
	if _, err := os.Lstat(filepath.Join(profile, "SingletonLock")); !os.IsNotExist(err) {
		t.Fatalf("stale SingletonLock kept: %v", err)
	}
}

func TestReleaseClearsSingletonLockOfReusedPID(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "0123456789abcdef01234567")
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	// The test process is alive but is not a browser on this profile.
	writeSingletonLockFor(t, profile, os.Getpid())

	release, err := ReleaseOrphanedManagedBrowserProfile(profile)
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	if strings.Join(release.RemovedSingletonFiles, ",") != "SingletonLock" || len(release.Terminated) != 0 {
		t.Fatalf("release = %#v", release)
	}
}

func TestReleaseClosesHolderAbandonedByTheSameLauncher(t *testing.T) {
	profile := t.TempDir()
	// The test process plays the MCP server: it is the browser's parent and
	// is now launching again for the same persistent profile.
	pid := startFakeManagedBrowser(t, profile, false)
	writeSingletonLockFor(t, profile, pid)

	release, err := releaseManagedBrowserProfile(profile, managedProfileReleaseOptions{callerParentPID: os.Getpid()})
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	if len(release.Terminated) != 1 || !strings.Contains(release.Terminated[0].Reason, "lost track") {
		t.Fatalf("terminated = %#v", release.Terminated)
	}
	if !processGone(pid) {
		t.Fatal("abandoned browser still running")
	}
}

func TestReleaseTreatsBrowserReparentedAwayFromRecordedLauncherAsOrphaned(t *testing.T) {
	profile := t.TempDir()
	pid, parent := startFakeManagedBrowserUnderParent(t, profile)
	writeSingletonLockFor(t, profile, pid)
	host, _ := os.Hostname()
	// A subreaper adopted the browser: its parent is alive but is no longer
	// the launcher that the guard recorded.
	writeLaunchRecord(t, profile, managedBrowserLaunchOwner{Host: host, PID: pid, ParentPID: parent + 100000, SessionKey: "s1"})

	release, err := ReleaseOrphanedManagedBrowserProfile(profile)
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	if len(release.Terminated) != 1 || !strings.Contains(release.Terminated[0].Reason, "launcher") {
		t.Fatalf("terminated = %#v", release.Terminated)
	}
}

func TestReleaseKeepsBrowserOfAnotherLiveOwner(t *testing.T) {
	profile := t.TempDir()
	pid, parent := startFakeManagedBrowserUnderParent(t, profile)
	writeSingletonLockFor(t, profile, pid)
	host, _ := os.Hostname()
	writeLaunchRecord(t, profile, managedBrowserLaunchOwner{Host: host, PID: pid, ParentPID: parent, SessionKey: "other-session"})

	release, err := releaseManagedBrowserProfile(profile, managedProfileReleaseOptions{callerParentPID: os.Getpid()})
	if err != nil {
		t.Fatalf("release: %v", err)
	}
	if len(release.Terminated) != 0 || release.LiveHolder == nil || release.LiveHolder.SessionKey != "other-session" {
		t.Fatalf("release = %#v", release)
	}
	if processGone(pid) {
		t.Fatal("another session's browser was closed")
	}
}

func managedLifetimeDataDir(t *testing.T, profileKey string, states ...ManagedPlaywrightState) (string, string) {
	t.Helper()
	dataDir := t.TempDir()
	profile := managedPlaywrightProfileDir(dataDir, profileKey)
	if err := os.MkdirAll(profile, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, state := range states {
		if err := writeManagedPlaywrightStateFor(dataDir, state.SessionKey, state); err != nil {
			t.Fatal(err)
		}
	}
	return dataDir, profile
}

func TestListManagedBrowsersReportsProjectSessionOwnerAndAge(t *testing.T) {
	dataDir, profile := managedLifetimeDataDir(t, "profile-a", ManagedPlaywrightState{
		SessionKey:  "session-a",
		ProfileKey:  "profile-a",
		Provider:    "claude_code",
		ProjectPath: "/repos/social_manager",
		LaunchMode:  ManagedLaunchModeBackground,
		MCPPID:      os.Getpid(),
	})
	pid := startFakeManagedBrowser(t, profile, false)
	// A browser outside this data dir's profiles must not be listed.
	startFakeManagedBrowser(t, t.TempDir(), false)

	browsers, err := ListManagedBrowsers(dataDir)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(browsers) != 1 {
		t.Fatalf("browsers = %#v", browsers)
	}
	got := browsers[0]
	if got.PID != pid || got.PGID != pid || got.SessionKey != "session-a" || got.ProjectPath != "/repos/social_manager" ||
		got.Provider != "claude_code" || got.Owner != ManagedBrowserOwnerAttached || got.DebugPort != 9333 || got.ProfileKey != "profile-a" {
		t.Fatalf("browser = %#v", got)
	}
	if got.ProcessCount < 1 {
		t.Fatalf("process count = %d", got.ProcessCount)
	}
}

func TestReapOrphanedManagedBrowsersClosesOnlyOrphans(t *testing.T) {
	dataDir, orphanProfile := managedLifetimeDataDir(t, "profile-orphan", ManagedPlaywrightState{SessionKey: "dead", ProfileKey: "profile-orphan"})
	liveProfile := managedPlaywrightProfileDir(dataDir, "profile-live")
	if err := os.MkdirAll(liveProfile, 0o755); err != nil {
		t.Fatal(err)
	}
	orphan := startFakeManagedBrowser(t, orphanProfile, false)
	live := startFakeManagedBrowser(t, liveProfile, false)
	withOrphanedPPID(t, orphan)
	if err := writeManagedPlaywrightStateFor(dataDir, "dead", ManagedPlaywrightState{SessionKey: "dead", ProfileKey: "profile-orphan", BrowserPID: orphan}); err != nil {
		t.Fatal(err)
	}

	terminated, err := ReapOrphanedManagedBrowsers(dataDir)
	if err != nil {
		t.Fatalf("reap: %v", err)
	}
	if len(terminated) != 1 || terminated[0].PID != orphan {
		t.Fatalf("terminated = %#v", terminated)
	}
	if !processGone(orphan) || processGone(live) {
		t.Fatalf("orphan gone=%v live gone=%v", processGone(orphan), processGone(live))
	}
	state, err := ReadManagedPlaywrightState(dataDir, "dead")
	if err != nil || state.BrowserPID != 0 {
		t.Fatalf("orphan session state = %#v, %v; want browser detached", state, err)
	}
}

func TestRestartManagedPlaywrightSessionBrowserClosesOnlyItsOwnBrowser(t *testing.T) {
	profileKey := "shared-profile"
	dataDir, profile := managedLifetimeDataDir(t, profileKey)
	pid, mcp := startFakeManagedBrowserUnderParent(t, profile)
	for _, state := range []ManagedPlaywrightState{
		{SessionKey: "owner", ProfileKey: profileKey, ProjectPath: "/repo", MCPPID: mcp, BrowserPID: pid},
		// The other session shares the project-scoped profile.
		{SessionKey: "other", ProfileKey: profileKey, ProjectPath: "/repo", MCPPID: 999999, BrowserPID: pid},
	} {
		if err := writeManagedPlaywrightStateFor(dataDir, state.SessionKey, state); err != nil {
			t.Fatal(err)
		}
	}

	held, err := RestartManagedPlaywrightSessionBrowser(dataDir, "other")
	if err != nil {
		t.Fatalf("restart other: %v", err)
	}
	if len(held.Terminated) != 0 || held.HeldBy == nil || held.HeldBy.SessionKey != "owner" || processGone(pid) {
		t.Fatalf("restart by other session = %#v (gone=%v), want browser kept and owner named", held, processGone(pid))
	}

	restarted, err := RestartManagedPlaywrightSessionBrowser(dataDir, "owner")
	if err != nil {
		t.Fatalf("restart owner: %v", err)
	}
	if len(restarted.Terminated) != 1 || restarted.Terminated[0].PID != pid || !restarted.Terminated[0].Graceful || restarted.HeldBy != nil {
		t.Fatalf("restart by owner = %#v", restarted)
	}
	if !processGone(pid) {
		t.Fatal("browser still running after restart")
	}
	state, err := ReadManagedPlaywrightState(dataDir, "owner")
	if err != nil || state.BrowserPID != 0 || state.RevealSupported {
		t.Fatalf("owner state = %#v, %v", state, err)
	}
}

func TestReapManagedPlaywrightSessionClosesOrphanAfterProviderExit(t *testing.T) {
	profileKey := "session-profile"
	dataDir, profile := managedLifetimeDataDir(t, profileKey, ManagedPlaywrightState{SessionKey: "s1", ProfileKey: profileKey})
	pid := startFakeManagedBrowser(t, profile, false)
	writeSingletonLockFor(t, profile, pid)
	withOrphanedPPID(t, pid)

	release, err := ReapManagedPlaywrightSession(dataDir, "s1", 0)
	if err != nil {
		t.Fatalf("reap: %v", err)
	}
	if len(release.Terminated) != 1 || !processGone(pid) {
		t.Fatalf("release = %#v gone=%v", release, processGone(pid))
	}
	if _, err := ReapManagedPlaywrightSession(dataDir, "missing-session", 0); err != nil {
		t.Fatalf("reap without state = %v, want no-op", err)
	}
}

func TestCloseManagedBrowserRejectsBrowsersOutsideTheDataDir(t *testing.T) {
	dataDir, profile := managedLifetimeDataDir(t, "p1", ManagedPlaywrightState{SessionKey: "s1", ProfileKey: "p1"})
	outside := startFakeManagedBrowser(t, t.TempDir(), false)
	if _, err := CloseManagedBrowser(dataDir, outside); err == nil || processGone(outside) {
		t.Fatalf("closed a browser outside the managed profiles (err=%v)", err)
	}
	inside := startFakeManagedBrowser(t, profile, false)
	if err := writeManagedPlaywrightStateFor(dataDir, "s1", ManagedPlaywrightState{SessionKey: "s1", ProfileKey: "p1", BrowserPID: inside, RevealSupported: true}); err != nil {
		t.Fatal(err)
	}
	result, err := CloseManagedBrowser(dataDir, inside)
	if err != nil || !result.Graceful || !processGone(inside) {
		t.Fatalf("close = %#v, %v", result, err)
	}
	if state, _ := ReadManagedPlaywrightState(dataDir, "s1"); state.BrowserPID != 0 {
		t.Fatalf("session state still names closed browser: %#v", state)
	}
}

func TestManagedPlaywrightCleanupRecordsReapedBrowsers(t *testing.T) {
	original := managedPlaywrightOrphanReaper
	t.Cleanup(func() { managedPlaywrightOrphanReaper = original })
	managedPlaywrightOrphanReaper = func(string) ([]ManagedBrowserTermination, error) {
		return []ManagedBrowserTermination{{PID: 4242, Graceful: true}}, nil
	}
	result, err := cleanupManagedPlaywrightStateAt(t.TempDir(), DefaultManagedPlaywrightCleanupPolicy(), time.Now().UTC())
	if err != nil {
		t.Fatalf("cleanup: %v", err)
	}
	if result.ReapedBrowserCount != 1 || len(result.ReapedBrowserPIDs) != 1 || result.ReapedBrowserPIDs[0] != 4242 {
		t.Fatalf("cleanup result = %#v", result)
	}
}

func writeLaunchRecord(t *testing.T, profile string, record managedBrowserLaunchOwner) {
	t.Helper()
	if record.ExpiresAt.IsZero() {
		record.ExpiresAt = time.Now().Add(-time.Minute)
	}
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(profile, managedBrowserLaunchOwnerFile), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}
