//go:build darwin || linux

package codexapp

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func configureAppServerCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func terminateAppServerCommand(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if cmd.SysProcAttr != nil && cmd.SysProcAttr.Setpgid {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == nil || errors.Is(err, syscall.ESRCH) {
			return nil
		}
		if !errors.Is(err, syscall.EPERM) {
			return err
		}
		// Darwin reports EPERM when every group member has exited but the leader
		// is not reaped yet, as when Close follows an Interrupt that already
		// killed the group. Signaling the leader directly succeeds in that case
		// and still fails when permission is genuinely denied.
	}
	if err := cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return nil
}

// providerProcessGroupID returns the process group LCR created for a provider
// process, or 0 when it shares LCR's group.
func providerProcessGroupID(cmd *exec.Cmd) int {
	if cmd == nil || cmd.Process == nil || cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setpgid {
		return 0
	}
	return cmd.Process.Pid
}
