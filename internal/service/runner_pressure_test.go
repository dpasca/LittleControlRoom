package service

import (
	"fmt"
	"lcroom/internal/control"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRunnerPressureFreshBoundedData(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "runner-pressure.json")
	now := time.Now().UTC().Truncate(time.Second)
	if !RunnerPressure(dir, now).Incomplete {
		t.Fatal("missing feed reported healthy")
	}
	for _, tc := range []struct {
		age   time.Duration
		flags string
		want  control.PressureSample
	}{
		{time.Minute, `"disk_low":false,"cpu_high":true,"memory_pressure":false`, control.PressureSample{Alert: true}},
		{time.Minute, `"disk_low":false,"cpu_high":false,"memory_pressure":false`, control.PressureSample{}},
		{time.Hour, `"disk_low":true,"cpu_high":true,"memory_pressure":true`, control.PressureSample{Incomplete: true}},
		{-time.Minute, `"disk_low":true,"cpu_high":true,"memory_pressure":true`, control.PressureSample{Incomplete: true}},
		{0, `"disk_low":true`, control.PressureSample{Incomplete: true}},
	} {
		data := fmt.Sprintf(`{"sampled_at":%q,%s}`, now.Add(-tc.age).Format(time.RFC3339), tc.flags)
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if got := RunnerPressure(dir, now); got != tc.want {
			t.Fatal(data, got)
		}
	}
	if err := os.WriteFile(path, make([]byte, 1025), 0600); err != nil {
		t.Fatal(err)
	}
	if !RunnerPressure(dir, now).Incomplete {
		t.Fatal("oversize feed accepted")
	}
}
