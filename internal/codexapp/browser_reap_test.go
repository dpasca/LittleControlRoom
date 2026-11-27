//go:build darwin || linux

package codexapp

import (
	"os/exec"
	"testing"

	"lcroom/internal/browserctl"
)

func TestReapManagedBrowserAfterProviderExitPassesProviderProcessGroup(t *testing.T) {
	original := managedBrowserSessionReaper
	t.Cleanup(func() { managedBrowserSessionReaper = original })
	type call struct {
		dataDir, sessionKey string
		pgid                int
	}
	var calls []call
	managedBrowserSessionReaper = func(dataDir, sessionKey string, pgid int, _ func(browserctl.ManagedProfileRelease, error)) {
		calls = append(calls, call{dataDir, sessionKey, pgid})
	}

	cmd := exec.Command("/bin/sh", "-c", "exit 0")
	configureAppServerCommand(cmd)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	reapManagedBrowserAfterProviderExit("/tmp/lcr-data", " session-a ", cmd)
	reapManagedBrowserAfterProviderExit("/tmp/lcr-data", "", cmd)
	reapManagedBrowserAfterProviderExit("/tmp/lcr-data", "session-b", nil)

	if len(calls) != 1 {
		t.Fatalf("reaper calls = %#v, want one for the session with a browser key", calls)
	}
	if got := calls[0]; got.dataDir != "/tmp/lcr-data" || got.sessionKey != "session-a" || got.pgid != cmd.Process.Pid {
		t.Fatalf("reaper call = %#v, want provider group %d", got, cmd.Process.Pid)
	}

	shared := exec.Command("/bin/sh", "-c", "exit 0")
	if err := shared.Run(); err != nil {
		t.Fatal(err)
	}
	reapManagedBrowserAfterProviderExit("", "session-c", shared)
	if got := calls[len(calls)-1]; got.pgid != 0 || got.dataDir != browserctl.EffectiveDataDir("") {
		t.Fatalf("reaper call for a provider in LCR's group = %#v, want pgid 0 and default data dir", got)
	}
}
