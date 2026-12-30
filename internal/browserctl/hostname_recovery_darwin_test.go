package browserctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestRestartAcrossHostnameChange(t *testing.T) {
	for _, tc := range []string{"orphan", "foreign", "other session", "missing origin", "other boot", "different PID", "reused PID", "live lease", "live holder", "competition", "bad session", "lock replaced", "owner replaced", "bad timestamp", "inspection failed", "unparseable", "different directory"} {
		t.Run(tc, func(t *testing.T) {
			state := ManagedPlaywrightState{SessionKey: "requester", ProfileKey: "isolated-fixture-profile", Provider: "codex", ProjectPath: "/example"}
			data, dir := managedLifetimeDataDir(t, state.ProfileKey, state)
			app := filepath.Join(dir, "Preferences")
			if err := os.WriteFile(app, []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := reserveManagedBrowserLaunchForSession(dir, state.SessionKey, []string{"--user-data-dir=" + dir}); err != nil {
				t.Fatal(err)
			}
			owner, ok := readManagedBrowserLaunchRecord(dir)
			if !ok || owner.LocalOrigin == "" {
				t.Fatal("missing local launch identity")
			}
			now := time.Now()
			owner.Host = "old-name.local"
			owner.PID = 99999999
			owner.LaunchedAt = now.Add(-2 * time.Minute)
			if tc == "reused PID" {
				owner.PID = os.Getpid()
			}
			if tc == "live lease" {
				owner.LaunchedAt = now.Add(-time.Second)
			}
			lock := filepath.Join(dir, "SingletonLock")
			target := fmt.Sprintf("%s-%d", owner.Host, owner.PID)
			switch tc {
			case "foreign":
				target = "unrelated.local-99999999"
			case "unparseable":
				target = "unknown"
			case "different PID":
				owner.PID--
			case "other session":
				owner.SessionKey = "other"
			case "missing origin":
				owner.LocalOrigin = ""
			case "other boot":
				owner.LocalOrigin = "different"
			case "different directory":
				owner.LocalOrigin = localLaunchOrigin(t.TempDir())
			case "competition", "bad session":
				other := ManagedPlaywrightState{SessionKey: "other", ProfileKey: state.ProfileKey, MCPPID: os.Getpid()}
				if tc == "bad session" {
					other.SessionKey = ""
				}
				if err := writeManagedPlaywrightStateFor(data, "other", other); err != nil {
					t.Fatal(err)
				}
			}
			owner.ExpiresAt = owner.LaunchedAt.Add(time.Minute)
			ownerPath := filepath.Join(dir, managedBrowserLaunchOwnerFile)
			putOwner := func() {
				b, err := json.Marshal(owner)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(ownerPath, b, 0600); err != nil {
					t.Fatal(err)
				}
			}
			putOwner()
			putLock := func() {
				if err := os.Symlink(target, lock); err != nil {
					t.Fatal(err)
				}
				stamp := unix.NsecToTimespec(owner.LaunchedAt.Add(time.Second).UnixNano())
				if tc == "bad timestamp" {
					stamp = unix.NsecToTimespec(now.UnixNano())
				}
				if err := unix.UtimesNanoAt(unix.AT_FDCWD, lock, []unix.Timespec{stamp, stamp}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
					t.Fatal(err)
				}
			}
			putLock()
			if err := os.Symlink(app, filepath.Join(dir, "SingletonSocket")); err != nil {
				t.Fatal(err)
			}
			prev := managedProcessTable
			t.Cleanup(func() { managedProcessTable = prev })
			managedProcessTable = func() ([]managedProcessInfo, error) {
				// All recovery checks must run inside the guarded launch reservation.
				f, err := os.Open(filepath.Join(dir, ".lcr-launch.lock"))
				if err != nil {
					t.Fatal(err)
				}
				defer f.Close()
				if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); !errors.Is(err, unix.EWOULDBLOCK) {
					t.Fatalf("launch mutex not held: %v", err)
				}
				switch tc {
				case "inspection failed":
					return nil, errors.New("fixture")
				case "live holder":
					return []managedProcessInfo{{PID: 111, Args: "chromium --user-data-dir=" + dir}}, nil
				case "lock replaced":
					if err := os.Rename(lock, lock+".prior"); err != nil {
						t.Fatal(err)
					}
					putLock() // Same target text, different inode.
				case "owner replaced":
					owner.SessionKey = "replacement"
					putOwner()
				}
				return nil, nil
			}
			result, err := RestartManagedPlaywrightSessionBrowser(data, state.SessionKey)
			if tc == "orphan" {
				if err != nil || strings.Join(result.RemovedSingletonFiles, ",") != "SingletonLock" {
					t.Fatal(result, err)
				}
				if _, err := os.Lstat(lock); !os.IsNotExist(err) {
					t.Fatal("lock survived", err)
				}
				if err := checkManagedBrowserProfileOwner(dir); err != nil {
					t.Fatal(err)
				}
			} else {
				link, readErr := os.Readlink(lock)
				if err == nil || readErr != nil || link != target || len(result.RemovedSingletonFiles) != 0 {
					t.Fatal(result, err, link, readErr)
				}
			}
			b, readErr := os.ReadFile(app)
			if readErr != nil || string(b) != "keep" || len(result.Terminated) != 0 {
				t.Fatal("changed profile data or terminated process")
			}
			if s, err := os.Readlink(filepath.Join(dir, "SingletonSocket")); err != nil || s != app {
				t.Fatal("changed unrelated link")
			}
		})
	}
}

func TestRestartResumedTaskAfterHostnameChange(t *testing.T) {
	for _, tc := range []string{
		"retired launcher", "inactive launcher", "idle unrelated lock",
		"other conversation", "no conversation", "other checkout", "other provider", "project profile",
		"unknown suffix", "missing launcher", "conflicting launcher", "busy launcher", "live parent",
		"live PID", "competing process", "changed lock", "replaced record", "other boot", "busy unrelated lock", "missing state",
	} {
		t.Run(tc, func(t *testing.T) {
			const conversation = "original-conversation"
			s := ManagedPlaywrightState{SessionKey: "new-launcher", ProjectPath: "/checkout", Provider: "claude_code", Policy: DefaultPolicy()}
			s.ProfileKey = ManagedProfileKey(s.Policy, s.Provider, s.ProjectPath, conversation, "") + "-chrome"
			id := conversation
			switch tc {
			case "other conversation":
				id = "different"
			case "no conversation":
				id = ""
			case "other checkout":
				s.ProjectPath = "/other"
			case "other provider":
				s.Provider = "codex"
			case "project profile":
				s.Policy.IsolationScope = IsolationScopeProject
				s.ProfileKey = ManagedProfileKey(s.Policy, s.Provider, s.ProjectPath, id, "") + "-chrome"
			case "unknown suffix":
				s.ProfileKey += "-extra"
			}
			data, dir := managedLifetimeDataDir(t, s.ProfileKey, s)
			launch := managedBrowserLaunchOwner{
				LocalOrigin: localLaunchOrigin(dir), SessionKey: "old-launcher", Host: "old-host",
				PID: 99999999, ParentPID: 99999998, LaunchedAt: time.Now().Add(-2 * time.Minute),
			}
			launch.ExpiresAt = launch.LaunchedAt.Add(time.Minute)
			switch tc {
			case "missing launcher":
				launch.SessionKey = ""
			case "other boot":
				launch.LocalOrigin = "unknown"
			case "live parent":
				launch.ParentPID = os.Getpid()
			case "live PID":
				launch.PID = os.Getpid()
			case "inactive launcher", "conflicting launcher", "busy launcher":
				prior := s
				prior.SessionKey = launch.SessionKey
				if tc == "conflicting launcher" {
					prior.ProfileKey = "other"
				}
				if tc == "busy launcher" {
					prior.MCPPID = os.Getpid()
				}
				if err := writeManagedPlaywrightStateFor(data, prior.SessionKey, prior); err != nil {
					t.Fatal(err)
				}
			case "idle unrelated lock", "busy unrelated lock", "missing state":
				path := managedPlaywrightStateLockPath(data, "unrelated")
				f, err := lockManagedPlaywrightState(path)
				if err != nil {
					t.Fatal(err)
				}
				if tc == "busy unrelated lock" {
					defer unlockManagedPlaywrightState(f)
				} else {
					unlockManagedPlaywrightState(f)
				}
				if tc == "missing state" {
					if err := os.WriteFile(filepath.Join(filepath.Dir(path), "browser-launcher.sh"), nil, 0600); err != nil {
						t.Fatal(err)
					}
				}
			}
			writeLaunchRecord(t, dir, launch)
			lock := filepath.Join(dir, "SingletonLock")
			target := fmt.Sprintf("%s-%d", launch.Host, launch.PID)
			if err := os.Symlink(target, lock); err != nil {
				t.Fatal(err)
			}
			stamp := unix.NsecToTimespec(launch.LaunchedAt.Add(time.Second).UnixNano())
			if err := unix.UtimesNanoAt(unix.AT_FDCWD, lock, []unix.Timespec{stamp, stamp}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				t.Fatal(err)
			}
			oldTable, oldSignal := managedProcessTable, managedBrowserSignal
			t.Cleanup(func() { managedProcessTable, managedBrowserSignal = oldTable, oldSignal })
			managedBrowserSignal = func(int, syscall.Signal) error { t.Fatal("signal on a resumed launcher"); return nil }
			managedProcessTable = func() ([]managedProcessInfo, error) {
				switch tc {
				case "competing process":
					return []managedProcessInfo{{PID: 123, Args: "chrome --user-data-dir=" + dir}}, nil
				case "changed lock":
					if err := os.Rename(lock, lock+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(target, lock); err != nil {
						t.Fatal(err)
					}
				case "replaced record":
					record := filepath.Join(dir, managedBrowserLaunchOwnerFile)
					if err := os.Rename(record, record+".old"); err != nil {
						t.Fatal(err)
					}
					writeLaunchRecord(t, dir, launch)
				}
				return nil, nil
			}
			got, err := RestartManagedBrowserForConversation(data, s.SessionKey, id)
			link, readErr := os.Readlink(lock)
			if tc == "retired launcher" || tc == "inactive launcher" || tc == "idle unrelated lock" {
				if err != nil || !os.IsNotExist(readErr) || strings.Join(got.RemovedSingletonFiles, ",") != "SingletonLock" {
					t.Fatal(got, err, readErr)
				}
			} else if err == nil || link != target || readErr != nil || len(got.RemovedSingletonFiles) != 0 {
				t.Fatal("unsafe release", got, err, readErr)
			}
		})
	}
}

func TestRestartLiveBrowserAfterHostnameChange(t *testing.T) {
	for _, tc := range []string{"same session", "browser removes lock", "PID reused", "different parent", "unknown browser", "other profile", "second holder", "session changed", "lock changed", "lock replaced on exit", "shutdown refused"} {
		t.Run(tc, func(t *testing.T) {
			state := ManagedPlaywrightState{SessionKey: "requester", ProfileKey: "isolated-live", Provider: "claude_code", ProjectPath: "/example", MCPPID: os.Getpid()}
			data, dir := managedLifetimeDataDir(t, state.ProfileKey, state)
			profile := dir
			if tc == "other profile" {
				profile = t.TempDir()
			}
			var pid int
			var owner managedBrowserLaunchOwner
			if tc == "same session" {
				// Exercise the real guard -> exec transition and macOS kernel
				// birth time, using a temporary process instead of Chrome.
				t.Setenv("LCR_TEST_BROWSER_LAUNCHER", "1")
				cmd := exec.Command(os.Args[0], "-test.run=^TestManagedBrowserLauncherProcess$", "--",
					ManagedBrowserLaunchCommand, "/bin/sh", profile, "--session-key", state.SessionKey, "--",
					"-c", "echo ready; "+fakeBrowserLoop(false), "fake-chromium", "--user-data-dir="+profile)
				cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
				stdout, err := cmd.StdoutPipe()
				if err != nil {
					t.Fatal(err)
				}
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				pid = cmd.Process.Pid
				done := make(chan struct{})
				go func() { _ = cmd.Wait(); close(done) }()
				t.Cleanup(func() { _ = cmd.Process.Kill(); <-done })
				var ready string
				if _, err := fmt.Fscanln(stdout, &ready); err != nil || ready != "ready" {
					t.Fatal(ready, err)
				}
				var ok bool
				owner, ok = readManagedBrowserLaunchRecord(dir)
				if !ok || owner.PID != pid || !matchesGuardedProcess(owner) {
					t.Fatal("guarded exec identity lost", owner)
				}
			} else {
				pid = startFakeManagedBrowser(t, profile, false)
				owner = managedBrowserLaunchOwner{LocalOrigin: localLaunchOrigin(dir), PID: pid, ParentPID: os.Getpid(), SessionKey: state.SessionKey, LaunchedAt: time.Now()}
			}
			state.BrowserPID = pid
			if tc == "unknown browser" {
				state.BrowserPID = 0
			}
			if tc == "different parent" {
				state.MCPPID++
			}
			putState := func() {
				if err := writeManagedPlaywrightStateFor(data, state.SessionKey, state); err != nil {
					t.Fatal(err)
				}
			}
			putState()
			if tc == "same session" {
				writeRecycledLauncher(t, data, state.ProfileKey)
			}
			owner.Host = "previous-name.local"
			if tc == "PID reused" {
				owner.LaunchedAt = owner.LaunchedAt.Add(-time.Hour)
			}
			owner.ExpiresAt = owner.LaunchedAt.Add(time.Minute)
			b, err := json.Marshal(owner)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, managedBrowserLaunchOwnerFile), b, 0600); err != nil {
				t.Fatal(err)
			}
			lock := filepath.Join(dir, "SingletonLock")
			target := fmt.Sprintf("%s-%d", owner.Host, pid)
			if err := os.Symlink(target, lock); err != nil {
				t.Fatal(err)
			}
			stamp := unix.NsecToTimespec(owner.LaunchedAt.Add(time.Second).UnixNano())
			if err := unix.UtimesNanoAt(unix.AT_FDCWD, lock, []unix.Timespec{stamp, stamp}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				t.Fatal(err)
			}
			oldNow, oldTable, oldLookup, oldSignal := managedLaunchNow, managedProcessTable, managedProcessLookup, managedBrowserSignal
			t.Cleanup(func() {
				managedLaunchNow, managedProcessTable, managedProcessLookup, managedBrowserSignal = oldNow, oldTable, oldLookup, oldSignal
			})
			managedLaunchNow = func() time.Time { return time.Now().Add(2 * time.Minute) }
			calls, signals := 0, 0
			replaceLock := func() {
				if err := os.Remove(lock); err != nil {
					t.Fatal(err)
				}
				if tc != "browser removes lock" {
					if err := os.Symlink("elsewhere-1234", lock); err != nil {
						t.Fatal(err)
					}
				}
			}
			managedProcessTable = func() ([]managedProcessInfo, error) {
				calls++
				if calls == 2 && (tc == "lock replaced on exit" || tc == "browser removes lock") {
					replaceLock()
				}
				ps, err := oldTable()
				if calls == 1 {
					ps = append(ps, managedProcessInfo{PID: 99999999, PPID: pid, PGID: pid, Args: "helper --type=renderer --user-data-dir=" + dir})
					if tc == "second holder" {
						ps = append(ps, managedProcessInfo{PID: 99999998, Args: "chrome --user-data-dir=" + dir})
					}
				}
				return ps, err
			}
			managedProcessLookup = func(id int) (managedProcessInfo, bool, error) {
				if tc == "lock changed" {
					replaceLock()
				}
				if tc == "session changed" {
					state.MCPPID++
					putState()
				}
				return oldLookup(id)
			}
			managedBrowserSignal = func(id int, sig syscall.Signal) error {
				if id != pid || sig != syscall.SIGTERM {
					t.Fatalf("unexpected signal %d to %d", sig, id)
				}
				signals++
				if tc == "shutdown refused" {
					return syscall.EPERM
				}
				return oldSignal(id, sig)
			}
			got, err := RestartManagedPlaywrightSessionBrowser(data, state.SessionKey)
			if tc == "same session" || tc == "browser removes lock" {
				if err != nil || signals != 1 || len(got.Terminated) != 1 || !got.Terminated[0].Graceful || got.Terminated[0].Forced || !processGone(pid) {
					t.Fatal(got, signals, err)
				}
				if _, err := os.Lstat(lock); !os.IsNotExist(err) {
					t.Fatal("lock survived", err)
				}
				stored, err := ReadManagedPlaywrightState(data, state.SessionKey)
				if err != nil || stored.BrowserPID != 0 || stored.MCPPID != state.MCPPID {
					t.Fatal(stored, err)
				}
				if (tc == "same session") != (len(got.RemovedSingletonFiles) == 1) {
					t.Fatal(got)
				}
				return
			}
			if err == nil || len(got.RemovedSingletonFiles) > 0 {
				t.Fatal("unsafe release", got)
			}
			if tc == "lock changed" || tc == "lock replaced on exit" {
				target = "elsewhere-1234"
			}
			if current, _ := os.Readlink(lock); current != target {
				t.Fatal("changed lock", current)
			}
			if tc != "shutdown refused" && tc != "lock replaced on exit" && signals != 0 {
				t.Fatal("signalled on ambiguity")
			}
			if tc != "lock replaced on exit" && processGone(pid) {
				t.Fatal("unexpected exit")
			}
		})
	}
}

func writeRecycledLauncher(t *testing.T, data, profile string) ManagedPlaywrightState {
	t.Helper()
	old := time.Now().Add(-24 * time.Hour)
	s := ManagedPlaywrightState{SessionKey: "prior", ProfileKey: profile, OwnerPID: os.Getpid(), UpdatedAt: old}
	if err := writeManagedPlaywrightStateFor(data, s.SessionKey, s); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(managedPlaywrightRootDir(data), "sessions", s.SessionKey, "state.json")
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCompetingRestartSessionPIDReuse(t *testing.T) {
	data, _ := managedLifetimeDataDir(t, "fixture")
	s := writeRecycledLauncher(t, data, "fixture")
	if competingRestartSession(data, s) {
		t.Fatal("unrelated reused owner PID blocked recovery")
	}
	s.MCPPID, s.OwnerPID = s.OwnerPID, 0
	if competingRestartSession(data, s) {
		t.Fatal("unrelated reused MCP PID blocked recovery")
	}
	s.BrowserPID = os.Getpid()
	if !competingRestartSession(data, s) {
		t.Fatal("ignored live browser")
	}
	s.BrowserPID = 0
	old := s.UpdatedAt
	for _, stamp := range []time.Time{{}, time.Now(), managedProcessStart(os.Getpid())} {
		s.UpdatedAt = stamp
		if !competingRestartSession(data, s) {
			t.Fatal("ignored ambiguous or live launcher")
		}
	}
	s.UpdatedAt = old
	if err := writeManagedPlaywrightStateFor(data, s.SessionKey, s); err != nil {
		t.Fatal(err)
	}
	if !competingRestartSession(data, s) {
		t.Fatal("ignored fresh state file")
	}
}
