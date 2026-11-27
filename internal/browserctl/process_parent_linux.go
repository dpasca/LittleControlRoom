//go:build linux

package browserctl

import (
	"os"
	"strconv"
	"strings"
)

// processParentAndGroup reads one process's parent and process group from
// /proc. Monitors call it on fast probes, so it must not fork `ps`.
func processParentAndGroup(pid int) (int, int, bool) {
	if pid <= 0 {
		return 0, 0, false
	}
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, 0, false
	}
	// The command name is parenthesized and may contain spaces; the fixed
	// fields start after its final closing parenthesis.
	text := string(raw)
	end := strings.LastIndexByte(text, ')')
	if end < 0 || end+2 > len(text) {
		return 0, 0, false
	}
	fields := strings.Fields(text[end+2:])
	if len(fields) < 3 {
		return 0, 0, false
	}
	ppid, err := strconv.Atoi(fields[1])
	if err != nil {
		return 0, 0, false
	}
	pgid, err := strconv.Atoi(fields[2])
	if err != nil {
		return 0, 0, false
	}
	return ppid, pgid, true
}
