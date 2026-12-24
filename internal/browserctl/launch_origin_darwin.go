package browserctl

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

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
