//go:build unix

package scanner

import (
	"os"
	"os/exec"
	"runtime"
	"syscall"
)

func runGitRead(cmd *exec.Cmd) ([]byte, error) {
	if cmd.Err != nil {
		return nil, cmd.Err
	}
	// Git can fork helpers (including other Git processes). Never signal
	// the caller's group or select a process by name, path or a saved PID.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != syscall.ESRCH {
			return err
		}
		return os.ErrProcessDone
	}
	if runtime.GOOS != "darwin" || len(cmd.Args) < 4 || cmd.Args[3] != "status" {
		return cmd.Output()
	}

	// macOS has no parent-death signal. For status, keep a reader in
	// this new group until Output returns or the host dies. Its presence
	// pins the group ID even if Git exits before its helpers. The shell
	// execs the resolved Git directly and never parses repository data.
	r, w, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	defer w.Close()
	cmd.ExtraFiles = []*os.File{r}
	const watch = `
		( IFS= read -r line <&3 || kill -KILL -- "-$$" ) </dev/null >/dev/null 2>&1 &
		exec "$@" 3<&-
	`
	cmd.Args = append([]string{"sh", "-c", watch, "lcr-git-read", cmd.Path}, cmd.Args[1:]...)
	cmd.Path = "/bin/sh"
	return cmd.Output()
}
