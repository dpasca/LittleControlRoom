package server

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func listenExclusive(ctx context.Context, addr string) (net.Listener, error) {
	var lc net.ListenConfig
	listener, err := lc.Listen(ctx, "tcp", addr)
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			_, port, _ := net.SplitHostPort(addr)
			if _, owner, _ := inspectPort(ctx, port, ""); owner != "" {
				return nil, fmt.Errorf("%w (%s)", err, owner)
			}
		}
		return nil, err
	}

	// The OS can accept several binds on one numeric port, especially across
	// wildcard and explicit addresses on macOS. Check after binding so another
	// LCR starting concurrently cannot pass the check while our socket is open.
	tcp := listener.(*net.TCPListener)
	port := strconv.Itoa(tcp.Addr().(*net.TCPAddr).Port)
	raw, err := tcp.SyscallConn()
	if err == nil {
		var fd string
		err = raw.Control(func(value uintptr) {
			fd = strconv.FormatUint(uint64(value), 10)
		})
		if err == nil {
			err = verifyPortOwner(ctx, port, fd)
		}
	}
	if err != nil {
		_ = listener.Close()
		return nil, err
	}
	return listener, nil
}

func verifyPortOwner(ctx context.Context, port, fd string) error {
	found, owner, err := inspectPort(ctx, port, fd)
	switch {
	case err != nil:
		return fmt.Errorf("verify TCP port %s ownership: %w", port, err)
	case owner != "":
		return fmt.Errorf("TCP port %s already in use by %s: %w", port, owner, syscall.EADDRINUSE)
	case !found:
		return fmt.Errorf("verify TCP port %s ownership: listener absent from lsof output", port)
	default:
		return nil
	}
}

func inspectPort(ctx context.Context, port, localFD string) (found bool, owner string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "lsof", "-nP", "-a", "-iTCP:"+port, "-sTCP:LISTEN", "-Fpcf").Output()
	if err != nil {
		return false, "", err
	}
	localPID := strconv.Itoa(os.Getpid())
	var pid, command string
	for _, line := range strings.Split(string(out), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			pid, command = line[1:], ""
		case 'c':
			command = line[1:]
		case 'f':
			if pid == localPID && line[1:] == localFD {
				found = true
			} else if owner == "" {
				owner = fmt.Sprintf("%s (PID %s)", command, pid)
			}
		}
	}
	return found, owner, nil
}
