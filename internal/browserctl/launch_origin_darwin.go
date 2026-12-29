package browserctl

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

func managedProcessStart(pid int) time.Time {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil || info == nil || int(info.Proc.P_pid) != pid {
		return time.Time{}
	}
	return time.Unix(info.Proc.P_starttime.Unix())
}

// The launcher writes its reservation immediately before exec, preserving
// the PID and kernel start time. A later birth means the PID was reused.
func matchesGuardedProcess(owner managedBrowserLaunchOwner) bool {
	info, err := unix.SysctlKinfoProc("kern.proc.pid", owner.PID)
	if err != nil || info == nil || int(info.Proc.P_pid) != owner.PID ||
		int(info.Eproc.Ppid) != owner.ParentPID || int(info.Eproc.Pgid) != owner.PID {
		return false
	}
	start := time.Unix(info.Proc.P_starttime.Unix())
	age := owner.LaunchedAt.Sub(start)
	return age >= 0 && age <= 10*time.Second
}

// A hostname can change on a network transition. Bind the guarded launch
// to this boot and this local directory without persisting the boot ID.
func localLaunchOrigin(profile string) string {
	boot, err := unix.Sysctl("kern.bootsessionuuid")
	if err != nil || boot == "" {
		return ""
	}
	var fs unix.Statfs_t
	var st unix.Stat_t
	if unix.Statfs(profile, &fs) != nil || fs.Flags&unix.MNT_LOCAL == 0 ||
		unix.Lstat(profile, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR || int(st.Uid) != os.Geteuid() {
		return ""
	}
	path, err := filepath.EvalSymlinks(profile)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d:%s", boot, st.Dev, st.Ino, path))))
}
