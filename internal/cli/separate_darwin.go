package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"
	"golang.org/x/sys/unix"
)

// The terminal process connects the TTY once and then waits. Starting the
// actual TUI under launchd moves its entire process tree out of the terminal
// application's coalition. Setpgid or setsid alone would not do that.
func separateTUI(args []string) int {
	exe, err := os.Executable()
	if err == nil {
		if args[0] == "internal-tui-host" {
			return hostTUI(exe, args[1:])
		}
		var code int
		code, err = connectTUI(exe, args[1:])
		if err == nil {
			return code
		}
	}
	fmt.Fprintln(os.Stderr, "Separate TUI:", err)
	return 1
}

func launchctl(args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "/bin/launchctl", args...).Output()
}

// Check both endpoints before transferring terminal descriptors or environment.
// The random socket lives in a 0700 directory and accepts just one connection.
func checkPeer(conn *net.UnixConn, pid int) error {
	raw, err := conn.SyscallConn()
	if err != nil {
		return err
	}
	var ok bool
	err = raw.Control(func(fd uintptr) {
		cred, e := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		got, p := unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
		ok = e == nil && p == nil && int(cred.Uid) == os.Getuid() && pid > 1 && got == pid
	})
	if err != nil || !ok {
		return errors.New("cannot verify the local launch partner")
	}
	return nil
}

func launchPID(label string) (int, error) {
	list, err := launchctl("list", label)
	if err != nil {
		return 0, fmt.Errorf("look up temporary job: %w", err)
	}
	return listedPID(string(list))
}

func listedPID(list string) (int, error) {
	for _, line := range strings.Split(list, "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), `"PID" = `); ok {
			if pid, err := strconv.Atoi(strings.TrimSuffix(value, ";")); err == nil && pid > 1 {
				return pid, nil
			}
			break
		}
	}
	return 0, errors.New("temporary job has no live PID")
}

type tuiLaunch struct {
	Dir, Label string
	Args, Env  []string
}

func connectTUI(exe string, args []string) (int, error) {
	if os.Geteuid() == 0 || !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stdout.Fd()) {
		return 1, errors.New("use a regular user account and an interactive terminal")
	}
	dir, err := os.Getwd()
	if err != nil {
		return 1, err
	}
	// Keep the socket name below the Darwin limit even with a long TMPDIR.
	temp, err := os.MkdirTemp("/tmp", "lcroom-tty-")
	if err != nil {
		return 1, err
	}
	// Remove the empty socket directory immediately after connecting, even
	// for a terminal that subsequently disappears without a signal.
	defer func() {
		if temp != "" {
			_ = os.Remove(temp)
		}
	}()
	path := filepath.Join(temp, "host")
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return 1, err
	}
	defer listener.Close()
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, syscall.SIGWINCH, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	defer signal.Stop(signals)
	label := "org.lcroom.tty." + rand.Text()
	if _, err := launchctl("submit", "-l", label, "--", exe, "internal-tui-host", path, strconv.Itoa(os.Getpid())); err != nil {
		return 1, fmt.Errorf("launchd did not accept the temporary job: %w", err)
	}
	defer func() {
		if _, err := launchctl("remove", label); err != nil {
			fmt.Fprintf(os.Stderr, "Could not confirm removal of temporary job %s: %v\n", label, err)
		}
	}()
	listener.SetDeadline(time.Now().Add(10 * time.Second))
	conn, err := listener.AcceptUnix()
	if err != nil {
		return 1, err
	}
	listener.Close()
	if os.Remove(temp) == nil {
		temp = ""
	}
	defer conn.Close()
	pid, err := launchPID(label)
	if err != nil {
		return 1, err
	}
	if err := checkPeer(conn, pid); err != nil {
		return 1, err
	}
	saved, err := term.GetState(os.Stdin.Fd())
	if err != nil {
		return 1, err
	}
	defer term.Restore(os.Stdin.Fd(), saved)
	conn.SetDeadline(time.Now().Add(10 * time.Second))
	if _, _, err := conn.WriteMsgUnix([]byte{1}, unix.UnixRights(0, 1, 2), nil); err != nil {
		return 1, err
	}
	if err := gob.NewEncoder(conn).Encode(tuiLaunch{Dir: dir, Label: label, Args: args, Env: os.Environ()}); err != nil {
		return 1, err
	}
	var status [1]byte
	if _, err := io.ReadFull(conn, status[:]); err != nil || status[0] != 1 {
		return 1, errors.New("launchd job could not start the TUI")
	}
	conn.SetDeadline(time.Time{})
	done := make(chan error, 1)
	go func() { _, err := io.ReadFull(conn, status[:]); done <- err }()
	for {
		select {
		case err := <-done:
			if err != nil {
				return 1, fmt.Errorf("lost connection to TUI: %w", err)
			}
			return int(status[0]), nil
		case sig := <-signals:
			if _, err := conn.Write([]byte{byte(sig.(syscall.Signal))}); err != nil {
				return 1, err
			}
		}
	}
}

// launchd owns this short-lived supervisor. It can start only this same
// executable's normal TUI, with the original project, provider and lease checks.
func hostTUI(exe string, args []string) int {
	if len(args) != 2 || os.Getppid() != 1 || os.Geteuid() == 0 {
		return 1
	}
	pid, err := strconv.Atoi(args[1])
	if err != nil {
		return 1
	}
	conn, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: args[0], Net: "unix"})
	if err != nil {
		return 1
	}
	defer conn.Close()
	if checkPeer(conn, pid) != nil {
		return 1
	}
	return serveTUI(conn, exe)
}

func serveTUI(conn *net.UnixConn, exe string) int {
	conn.SetDeadline(time.Now().Add(15 * time.Second))
	var tag [1]byte
	oob := make([]byte, unix.CmsgSpace(3*4))
	n, nn, flags, _, err := conn.ReadMsgUnix(tag[:], oob)
	if err != nil || n != 1 || tag[0] != 1 || flags&unix.MSG_CTRUNC != 0 {
		return 1
	}
	msgs, err := unix.ParseSocketControlMessage(oob[:nn])
	if err != nil || len(msgs) != 1 {
		return 1
	}
	fds, err := unix.ParseUnixRights(&msgs[0])
	if err != nil || len(fds) != 3 {
		return 1
	}
	var streams [3]*os.File
	for i, fd := range fds {
		unix.CloseOnExec(fd)
		streams[i] = os.NewFile(uintptr(fd), "terminal")
		defer streams[i].Close()
	}
	var request tuiLaunch
	reader := bufio.NewReader(conn)
	if err := gob.NewDecoder(reader).Decode(&request); err != nil {
		return 1
	}
	cmd := exec.Command(exe, append([]string{"tui"}, request.Args...)...)
	cmd.Dir, cmd.Env = request.Dir, request.Env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = streams[0], streams[1], streams[2]
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(streams[2], "Starting separate TUI:", err)
		return 1
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		conn.Close()
	}
	conn.SetDeadline(time.Time{})
	done := make(chan struct{})
	go func() {
		for {
			b, err := reader.ReadByte()
			if err != nil {
				cmd.Process.Signal(syscall.SIGTERM)
				select {
				case <-done:
				case <-time.After(15 * time.Second):
					cmd.Process.Kill()
				}
				return
			}
			switch sig := syscall.Signal(b); sig {
			case syscall.SIGWINCH, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP:
				cmd.Process.Signal(sig)
			}
		}
	}()
	_ = cmd.Wait()
	close(done)
	code := 1
	if cmd.ProcessState != nil && cmd.ProcessState.ExitCode() >= 0 {
		code = cmd.ProcessState.ExitCode()
	}
	if _, err := conn.Write([]byte{byte(code)}); err != nil && strings.HasPrefix(request.Label, "org.lcroom.tty.") {
		// If the terminal process was killed, it cannot remove the temporary
		// launchd entry. Never remove any job except this exact supervisor.
		if own, err := launchPID(request.Label); err == nil && own == os.Getpid() {
			_, _ = launchctl("remove", request.Label)
		}
	}
	return 0
}
