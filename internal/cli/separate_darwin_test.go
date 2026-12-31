package cli

import (
	"encoding/gob"
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestSeparateTUIJobRequiresLivePID(t *testing.T) {
	if pid, err := listedPID("{\n\t\"PID\" = 245;\n}"); err != nil || pid != 245 {
		t.Fatalf("pid %d: %v", pid, err)
	}
	for _, line := range []string{`"LastExitStatus" = 245;`, `"PID" = 0;`, `"PID" = 1;`, `"PID" = -123;`, `"PID" = malformed;`} {
		if _, err := listedPID(line); err == nil {
			t.Errorf("accepted %q", line)
		}
	}
}

func terminalConnection(t *testing.T) (*net.UnixConn, *net.UnixConn) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "lcr-tty-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(dir) })
	addr := &net.UnixAddr{Name: filepath.Join(dir, "host"), Net: "unix"}
	l, err := net.ListenUnix("unix", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	client, err := net.DialUnix("unix", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	server, err := l.AcceptUnix()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	client.SetDeadline(time.Now().Add(5 * time.Second))
	return client, server
}

func TestSeparateTUIAuthenticatesBothPeers(t *testing.T) {
	client, server := terminalConnection(t)
	for _, c := range []*net.UnixConn{client, server} {
		if err := checkPeer(c, os.Getpid()); err != nil {
			t.Fatal(err)
		}
		if err := checkPeer(c, os.Getpid()+1); err == nil {
			t.Fatal("accepted a different PID")
		}
	}
}

func TestSeparateTUIHandoff(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "fake-lcroom")
	if err := os.WriteFile(script, []byte(`#!/bin/sh
test -f ./fake-lcroom || exit 5
read line
printf '%s|%s|%s|%s' "$1" "$2" "$MARKER" "$line"
exit 37
`), 0700); err != nil {
		t.Fatal(err)
	}
	in, err := os.CreateTemp(dir, "input")
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	if _, err := in.WriteString("input\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	out, err := os.CreateTemp(dir, "output")
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	client, server := terminalConnection(t)
	done := make(chan int, 1)
	go func() { done <- serveTUI(server, script) }()
	if _, _, err := client.WriteMsgUnix([]byte{1}, unix.UnixRights(int(in.Fd()), int(out.Fd()), int(out.Fd())), nil); err != nil {
		t.Fatal(err)
	}
	request := tuiLaunch{Dir: dir, Args: []string{"one argument"}, Env: []string{"MARKER=fixture"}}
	if err := gob.NewEncoder(client).Encode(request); err != nil {
		t.Fatal(err)
	}
	var status [2]byte
	if _, err := io.ReadFull(client, status[:]); err != nil || status != [2]byte{1, 37} {
		t.Fatalf("ready and exit status %v: %v", status, err)
	}
	if code := <-done; code != 0 {
		t.Fatalf("supervisor exit %d", code)
	}
	if b, err := os.ReadFile(out.Name()); err != nil || string(b) != "tui|one argument|fixture|input" {
		t.Fatalf("unexpected TUI launch %q: %v", b, err)
	}
}

func TestSeparateTUIRefusesMissingTerminalDescriptors(t *testing.T) {
	client, server := terminalConnection(t)
	if _, err := client.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if serveTUI(server, "/usr/bin/true") == 0 {
		t.Fatal("started without the terminal streams")
	}
}
