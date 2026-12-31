//go:build !darwin

package cli

import (
	"fmt"
	"os"
)

func separateTUI(_ []string) int {
	fmt.Fprintln(os.Stderr, "tui-separate requires macOS and launchd")
	return 2
}
