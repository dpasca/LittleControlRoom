package scanner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// The fake Git and its child both keep the scanner's pipes open. Even if
// a regression prevents cleanup, these fixtures exit by themselves.
func TestGitStatusLifetime(t *testing.T) {
	if repo := os.Getenv("LCR_TEST_GIT_PARENT"); repo != "" {
		_, _ = ReadGitCheckoutStatus(context.Background(), repo)
		return
	}
	for _, mode := range []string{"cancel", "deadline", "host exit", "launcher exits"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			repo := filepath.Join(dir, "a dir; $(exit 14) 'quoted'")
			t.Setenv("LCR_TEST_DIR", dir)
			t.Setenv("LCR_TEST_REPO", repo)
			t.Setenv("LCR_TEST_MODE", mode)
			t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
			const script = `#!/bin/sh
set -eu
[ "$1" = -C ] && [ "$2" = "$LCR_TEST_REPO" ] && [ "$3" = status ] && [ "$GIT_OPTIONAL_LOCKS" = 0 ] || exit 14
trap '' TERM
/bin/sleep 15 &
echo "$$ $!" > "$LCR_TEST_DIR/started"
if [ "$LCR_TEST_MODE" = 'launcher exits' ]; then exit 0; fi
wait
`
			if err := os.WriteFile(filepath.Join(dir, "git"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if mode == "deadline" {
				var stop context.CancelFunc
				ctx, stop = context.WithTimeout(ctx, 2*time.Second)
				defer stop()
			}
			done := make(chan error, 1)
			var host *exec.Cmd
			if mode == "host exit" {
				host = exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGitStatusLifetime$")
				host.Env = append(os.Environ(), "LCR_TEST_GIT_PARENT="+repo)
				if err := host.Start(); err != nil {
					t.Fatal(err)
				}
				go func() { done <- host.Wait() }()
			} else {
				go func() {
					_, err := ReadGitCheckoutStatus(ctx, repo)
					done <- err
				}()
			}
			var group, child int
			for until := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
				data, _ := os.ReadFile(filepath.Join(dir, "started"))
				if n, _ := fmt.Sscan(string(data), &group, &child); n == 2 && group > 1 && child > 1 {
					break
				}
				if time.Now().After(until) {
					t.Fatal("fixture never started")
				}
			}
			if pg, err := syscall.Getpgid(child); err != nil || pg != group || pg == syscall.Getpgrp() {
				t.Fatalf("helper outside isolated Git group: %d / %d (%v)", pg, group, err)
			}
			switch mode {
			case "host exit":
				if err := host.Process.Kill(); err != nil {
					t.Fatal(err)
				}
			case "cancel":
				cancel()
			}
			select {
			case err := <-done:
				want := map[string]error{
					"cancel":         context.Canceled,
					"deadline":       context.DeadlineExceeded,
					"launcher exits": exec.ErrWaitDelay,
				}[mode]
				if err == nil || want != nil && !errors.Is(err, want) {
					t.Fatalf("got %v, want %v", err, want)
				}
			case <-time.After(4 * time.Second):
				t.Fatal("Git pipes held scanner open")
			}
			for until := time.Now().Add(3 * time.Second); syscall.Kill(-group, 0) != syscall.ESRCH; time.Sleep(20 * time.Millisecond) {
				if time.Now().After(until) {
					t.Fatalf("Git group %d survived %s", group, mode)
				}
			}
		})
	}
}
