//go:build darwin || linux

package projectrun

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestTerminateManagedCommandIgnoresAlreadyExitedProcessGroup(t *testing.T) {
	cmd := &exec.Cmd{Process: &os.Process{Pid: 1 << 30}}
	configureManagedCommand(cmd)

	if err := terminateManagedCommand(cmd); err != nil {
		t.Fatalf("terminate exited command: %v", err)
	}
}

func TestTerminateManagedCommandAcceptsExitedUnreapedProcessGroup(t *testing.T) {
	cmd := exec.Command("sh", "-c", "exit 0")
	configureManagedCommand(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Wait() })
	time.Sleep(200 * time.Millisecond)

	if err := terminateManagedCommand(cmd); err != nil {
		t.Fatalf("terminate exited, unreaped command: %v", err)
	}
}
