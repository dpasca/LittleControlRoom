package browserctl

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
