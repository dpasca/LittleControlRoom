package service

import "golang.org/x/sys/unix"

func HostMemoryPressure() (alert, known bool) {
	level, err := unix.SysctlUint32("kern.memorystatus_vm_pressure_level")
	if err != nil {
		return false, false
	}
	// Darwin's normal, warning and critical pressure levels.
	return level == 2 || level == 4, level == 1 || level == 2 || level == 4
}
