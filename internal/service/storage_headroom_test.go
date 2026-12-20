package service

import "testing"

func TestStorageHeadroomAlertsOncePerLevelUntilRecovery(t *testing.T) {
	var incident storagePressureLevel
	for _, step := range []struct {
		free  uint64
		want  storagePressureLevel
		alert bool
	}{
		{45, storageHealthy, false},
		{39, storageLow, true},
		{25, storageLow, false},
		{4, storageHardStop, true},
		{1, storageHardStop, false},
		{20, storageHardStop, false},
		{50, storageHardStop, false},
		{60, storageHealthy, false},
		{4, storageHardStop, true},
		{2, storageHardStop, false},
	} {
		next, alert := updateStoragePressure(incident, DiskSpace{Available: step.free * gib, Low: 40 * gib, Target: 60 * gib})
		if next != step.want || alert != step.alert {
			t.Fatalf("at %d GiB got level %d alert %t, want level %d alert %t", step.free, next, alert, step.want, step.alert)
		}
		incident = next
	}
	if got := storageHardStopBytes(DiskSpace{Low: 4 * gib}); got != gib {
		t.Fatalf("small volume hard stop = %d, want %d", got, gib)
	}
}
