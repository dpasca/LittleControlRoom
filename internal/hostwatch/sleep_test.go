package hostwatch

import (
	"context"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestSleepGuardArguments(t *testing.T) {
	want := []string{"/usr/bin/caffeinate", "-s", "-w", strconv.Itoa(os.Getpid())}
	if got := caffeinateCommand(t.Context()).Args; !slices.Equal(got, want) {
		t.Fatalf("unexpected assertion or host: %q", got)
	}
}

func waitForGuard(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("sleep guard transition timed out")
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestSleepGuardLifecycle(t *testing.T) {
	// First exercise a launch failure and an early exit. Each retry must
	// wait for the next sample. No power assertion is made by this test.
	var starts int
	command := func(ctx context.Context) *exec.Cmd {
		starts++
		switch starts {
		case 1:
			return exec.CommandContext(ctx, "/nonexistent/lcr-test-guard")
		case 2:
			return exec.CommandContext(ctx, "true")
		default:
			return exec.CommandContext(ctx, "sleep", "60")
		}
	}
	testGuard(t, command, false)
	if starts != 4 {
		t.Fatalf("started %d helpers, want 4", starts)
	}
}

// Optional live probe. Match only the helper owned by this test so an
// unrelated assertion on the same machine cannot mask a failure.
func TestSleepGuardMac(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("LCR_TEST_MAC_SLEEP") != "1" {
		t.Skip("requires a Mac on mains power")
	}
	testGuard(t, caffeinateCommand, true)
}

func assertionPresent(t *testing.T, pid int) bool {
	t.Helper()
	out, err := exec.Command("/usr/bin/pmset", "-g", "assertions").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "pid "+strconv.Itoa(pid)+"(caffeinate)") {
			if !strings.Contains(line, "PreventSystemSleep") {
				t.Fatalf("unexpected assertion: %s", line)
			}
			t.Log(line)
			return true
		}
	}
	return false
}

func testGuard(t *testing.T, command func(context.Context) *exec.Cmd, live bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var g SleepGuard
	ticks := make(chan time.Time)
	done := make(chan struct{})
	samples := make(chan RunningWork, 1)
	samples <- RunningWork{}
	go func() {
		defer close(done)
		g.watch(ctx, func() RunningWork { return <-samples }, ticks, command)
	}()
	sample := func(next RunningWork) {
		t.Helper()
		samples <- next
		select {
		case ticks <- time.Now():
		case <-time.After(5 * time.Second):
			t.Fatal("monitor stopped sampling")
		}
	}
	sample(RunningWork{Turns: 1})
	if !live {
		waitForGuard(t, func() bool { return g.Status().Error != "" })
		sample(RunningWork{Turns: 1})
		waitForGuard(t, func() bool { return g.Status().Error == "caffeinate stopped" })
		sample(RunningWork{Turns: 1})
	}
	waitForGuard(t, func() bool { return g.Status().PID > 0 })
	first := g.Status().PID
	if live {
		waitForGuard(t, func() bool { return assertionPresent(t, first) })
	}
	for _, next := range []RunningWork{{Turns: 2, Processes: 1}, {BackgroundJobs: 1}, {Processes: 1}} {
		sample(next)
		waitForGuard(t, func() bool { return g.Status().RunningWork == next })
		if g.Status().PID != first {
			t.Fatal("helper replaced during continuous work")
		}
	}
	sample(RunningWork{})
	waitForGuard(t, func() bool { return g.Status() == (SleepStatus{}) })
	if live {
		waitForGuard(t, func() bool { return !assertionPresent(t, first) })
	}
	sample(RunningWork{Processes: 1})
	waitForGuard(t, func() bool { return g.Status().PID > 0 })
	last := g.Status().PID
	if live {
		waitForGuard(t, func() bool { return assertionPresent(t, last) })
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("guard did not stop on shutdown")
	}
	if g.Status() != (SleepStatus{}) || (live && assertionPresent(t, last)) {
		t.Fatal("guard survived shutdown")
	}
}
