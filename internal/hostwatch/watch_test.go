package hostwatch

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestAllUsersAndManagedTrees(t *testing.T) {
	row := func(pid, ppid, group int, cpu float64) string {
		return fmt.Sprintf("%d %d %d %.1f 1331200 Sun Dec 27 17:57:11 2026 /system path/coreaudiod\n", pid, ppid, group, cpu)
	}
	data := row(1, 0, 1, 1) + row(2, 1, 2, 100) + row(3, 1, 3, 200) + row(4, 3, 4, 375) + row(5, 1, 6, 399) + row(7, 5, 7, 371) + row(8, 1, 8, 400) + row(9, 8, 9, 500)
	for i := 10; i < 60; i++ {
		data += row(i, 1, 3, 800)
	}
	data += row(99, 1, 99, 270.1)
	hot, ok := processes(data, map[int]struct{}{3: {}}, map[int]struct{}{3: {}, 6: {}}, 8)
	if !ok || len(hot) != 1 || hot[0].PID != 99 || hot[0].Name != "coreaudiod" || hot[0].RSSKiB != 1331200 {
		t.Fatal(hot, ok)
	}
	for _, bad := range []string{"", "partial", data + "bad"} {
		if _, ok := processes(bad, nil, nil, 8); ok {
			t.Fatal("incomplete ps accepted")
		}
	}
}

func TestSustainedCPU(t *testing.T) {
	at := time.Unix(10000, 0)
	var prev Snapshot
	for i := 0; i <= 10; i++ {
		s := Snapshot{At: at.Add(time.Duration(i) * Interval), CPUKnown: true, Hot: []Process{{PID: 77, Started: "A", Name: "service", CPU: 376, RSSKiB: 10240}}}
		s.track(prev)
		if (len(s.Incidents()) > 0) != (i == 10) {
			t.Fatalf("tick %d: %+v", i, s)
		}
		prev = s
	}
	if !strings.Contains(prev.Incidents()[0].Detail, "10.0 MiB RSS") {
		t.Fatal(prev.Incidents())
	}
	for _, tc := range []struct {
		gap   time.Duration
		start string
		lost  bool
	}{{time.Minute, "A", false}, {Interval, "B", false}, {Interval, "A", true}} {
		s := Snapshot{At: prev.At.Add(tc.gap), CPUKnown: true, Hot: []Process{{PID: 77, Name: "service", Started: tc.start, CPU: 280}}}
		p := prev
		p.CPUKnown = !tc.lost
		s.track(p)
		if !s.Hot[0].Since.Equal(s.At) || len(s.Incidents()) != 0 {
			t.Fatal("inferred continuity", tc)
		}
	}
}

func TestAudioAssertions(t *testing.T) {
	const header = "Listed by owning process:\n"
	const session = " pid 32(coreaudiod): [0x1] PreventUserIdleSystemSleep\n   Created for PID: 87.\n"
	for _, n := range []int{0, 20, 21, 264} {
		calls := 0
		count, ok := countOrphans(header+strings.Repeat(session, n)+" pid 32(coreaudiod): [0x2] test\n Created for PID: 19.\n pid 32(coreaudiod): [0x3]\n pid 1(other): [0x4]\n Created for PID: 87.\n", func(pid int) bool { calls++; return pid == 87 })
		if !ok || count != n || calls > 2 {
			t.Fatal(count, ok, calls)
		}
		if (len((Snapshot{Orphans: count, AudioKnown: ok}).Incidents()) > 0) != (n > 20) {
			t.Fatal(n)
		}
	}
	for _, bad := range []string{"", header + strings.Replace(session, "87.", "bad", 1)} {
		if _, ok := countOrphans(bad, func(int) bool { return false }); ok {
			t.Fatal("invalid assertions counted as clear")
		}
	}
}

// Optional, read-only smoke probe. Never inject an alert into the running host.
func TestMacHostSample(t *testing.T) {
	if runtime.GOOS != "darwin" || os.Getenv("LCR_TEST_HOST_SAMPLE") != "1" {
		t.Skip("requires local process visibility")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s := Sample(ctx, Snapshot{}, nil, nil)
	t.Logf("%s CPU known=%v candidates=%d audio known=%v orphans=%d", s.At.Format(time.RFC3339), s.CPUKnown, len(s.Hot), s.AudioKnown, s.Orphans)
	if !s.CPUKnown || !s.AudioKnown || pidGone(os.Getpid()) || pidGone(1) {
		t.Fail()
	}
}
