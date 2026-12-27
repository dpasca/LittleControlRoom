package hostwatch

import "syscall"

// Signal 0 probes existence without sending a signal. EPERM is a live PID.
func pidGone(pid int) bool { return syscall.Kill(pid, 0) == syscall.ESRCH }
