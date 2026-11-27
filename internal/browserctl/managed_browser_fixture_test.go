package browserctl

import (
	"bufio"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeBrowserLoop keeps a shell alive whose command line looks like a Chromium
// main process for the profile in its arguments. The caller chooses the TERM
// behaviour so graceful and forced shutdown paths both run real signals.
func fakeBrowserLoop(ignoreTERM bool) string {
	trap := `trap "exit 0" TERM`
	if ignoreTERM {
		trap = `trap "" TERM`
	}
	return trap + `; while :; do sleep 0.05; done`
}

// startFakeManagedBrowser starts a fake browser as a direct child of the test
// process, as its own process-group leader (Playwright spawns Chromium that way).
func startFakeManagedBrowser(t *testing.T, profileDir string, ignoreTERM bool) int {
	t.Helper()
	cmd := exec.Command("/bin/sh", "-c", fakeBrowserLoop(ignoreTERM), "fake-chromium", "--user-data-dir="+profileDir, "--remote-debugging-port=9333")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fake browser: %v", err)
	}
	pid := cmd.Process.Pid
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(-pid, syscall.SIGKILL)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})
	waitFakeBrowserVisible(t, pid)
	return pid
}

// startFakeManagedBrowserUnderParent starts a fake browser whose parent is a
// separate live shell, so it is attached to an owner other than the test.
func startFakeManagedBrowserUnderParent(t *testing.T, profileDir string) (browserPID, parentPID int) {
	t.Helper()
	// The owner's own command line must not look like a browser: it builds
	// the --user-data-dir= argument only for its child.
	cmd := exec.Command("/bin/sh", "-c", `/bin/sh -c "$1" fake-chromium "--user-data-dir=$2" & echo $!; wait`, "fake-owner",
		fakeBrowserLoop(false), profileDir)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start fake browser owner: %v", err)
	}
	parentPID = cmd.Process.Pid
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read fake browser pid: %v", err)
	}
	browserPID, err = strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("parse fake browser pid %q: %v", line, err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		_ = syscall.Kill(browserPID, syscall.SIGKILL)
		_ = syscall.Kill(-parentPID, syscall.SIGKILL)
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})
	waitFakeBrowserVisible(t, browserPID)
	return browserPID, parentPID
}

func waitFakeBrowserVisible(t *testing.T, pid int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if process, ok, err := readManagedProcess(pid); err == nil && ok && strings.Contains(process.Args, "--user-data-dir=") {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("fake browser %d never appeared in the process table", pid)
}

func writeSingletonLockFor(t *testing.T, profileDir string, pid int) {
	t.Helper()
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(host+"-"+strconv.Itoa(pid), profileDir+"/SingletonLock"); err != nil {
		t.Fatal(err)
	}
}

// withOrphanedPPID makes process lookups report the given PIDs as reparented
// to PID 1, which a test cannot arrange portably for a real process.
func withOrphanedPPID(t *testing.T, pids ...int) {
	t.Helper()
	orphaned := map[int]bool{}
	for _, pid := range pids {
		orphaned[pid] = true
	}
	originalLookup, originalTable := managedProcessLookup, managedProcessTable
	t.Cleanup(func() { managedProcessLookup, managedProcessTable = originalLookup, originalTable })
	managedProcessLookup = func(pid int) (managedProcessInfo, bool, error) {
		process, ok, err := originalLookup(pid)
		if ok && orphaned[pid] {
			process.PPID = 1
		}
		return process, ok, err
	}
	managedProcessTable = func() ([]managedProcessInfo, error) {
		processes, err := originalTable()
		for i := range processes {
			if orphaned[processes[i].PID] {
				processes[i].PPID = 1
			}
		}
		return processes, err
	}
}

func processGone(pid int) bool {
	if !processIsAlive(pid) {
		return true
	}
	process, ok, err := readManagedProcess(pid)
	return err == nil && (!ok || process.zombie())
}
