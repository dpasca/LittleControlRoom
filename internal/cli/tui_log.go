package cli

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// A direct stderr write moves the cursor without updating Bubble Tea's
// screen state. Capture fd 2 as well as the Go logger so native diagnostics
// and subprocess startup messages also stay out of the dashboard.
func captureTUILog(dataDir string) (func(), error) {
	dir := filepath.Join(dataDir, "crash-dumps")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(dir, time.Now().Format("20060102-150405")+"-tui-*.log")
	if err != nil {
		return nil, err
	}

	const stderrFD = 2
	savedFD, err := unix.FcntlInt(uintptr(stderrFD), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		_ = file.Close()
		_ = os.Remove(file.Name())
		return nil, fmt.Errorf("save stderr: %w", err)
	}
	savedStderr := os.NewFile(uintptr(savedFD), "original stderr")
	if err := unix.Dup2(int(file.Fd()), stderrFD); err != nil {
		_ = savedStderr.Close()
		_ = file.Close()
		_ = os.Remove(file.Name())
		return nil, fmt.Errorf("redirect stderr: %w", err)
	}

	previous := log.Writer()
	log.SetOutput(file)
	return func() {
		defer savedStderr.Close()
		if err := unix.Dup2(savedFD, stderrFD); err != nil {
			fmt.Fprintf(savedStderr, "restore stderr: %v\n", err)
		}
		log.SetOutput(previous)
		info, statErr := file.Stat()
		closeErr := file.Close()
		if statErr == nil && info.Size() == 0 && closeErr == nil {
			_ = os.Remove(file.Name())
			return
		}
		fmt.Fprintf(savedStderr, "TUI diagnostic log: %s\n", file.Name())
		if closeErr != nil {
			fmt.Fprintf(savedStderr, "close TUI diagnostic log: %v\n", closeErr)
		}
	}, nil
}
