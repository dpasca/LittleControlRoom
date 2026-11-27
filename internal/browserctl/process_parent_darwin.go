//go:build darwin

package browserctl

import "golang.org/x/sys/unix"

// processParentAndGroup reads one process's parent and process group through
// sysctl. Monitors call it on fast probes, so it must not fork `ps`.
func processParentAndGroup(pid int) (int, int, bool) {
	if pid <= 0 {
		return 0, 0, false
	}
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info == nil || int(info.Proc.P_pid) != pid {
		return 0, 0, false
	}
	return int(info.Eproc.Ppid), int(info.Eproc.Pgid), true
}
