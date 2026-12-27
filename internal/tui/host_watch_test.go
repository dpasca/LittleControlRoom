package tui

import (
	"strings"
	"testing"
	"time"

	"lcroom/internal/hostwatch"
)

func TestHostAlertPrivacyAndRefresh(t *testing.T) {
	now := time.Now()
	m := Model{nowFn: func() time.Time { return now }, hostWatch: hostwatch.Snapshot{At: now, AudioKnown: true, Orphans: 21, CPUKnown: true, Hot: []hostwatch.Process{{PID: 12, Name: "daemon", CPU: 151, Since: now.Add(-6 * time.Minute)}}}}
	if m.requestHostWatch(now) != nil || !strings.Contains(m.renderTopCPUUsageSegment(), "coreaudiod") {
		t.Fatal("missing warning or sampled too often")
	}
	m.cpuDialog = &cpuDialogState{}
	if view := m.renderCPUDialogContent(110, 24); !strings.Contains(view, "PID 12") || !strings.Contains(view, "21 sessions") {
		t.Fatal(view)
	}
	m.privacyMode = true
	if view := m.renderCPUDialogContent(110, 24); strings.Contains(view, "daemon") || strings.Contains(view, "coreaudiod") || !strings.Contains(view, "2 host alerts") {
		t.Fatal(view)
	}
	now = now.Add(time.Minute)
	if len(m.hostWarnings()) != 0 || m.requestHostWatch(now) == nil || m.requestHostWatch(now) != nil {
		t.Fatal("stale warning or overlapping probe")
	}
}
