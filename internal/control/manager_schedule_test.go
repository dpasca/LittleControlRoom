package control

import (
	"testing"
	"time"
)

func TestManagerScheduleLocalCalendarDST(t *testing.T) {
	after := time.Date(2026, 3, 7, 8, 0, 0, 0, time.UTC)
	input := ManagerScheduleInput{Timezone: "America/New_York", LocalTime: "02:30"}
	got := NextManagerSlot(input, after)
	want := time.Date(2026, 3, 9, 6, 30, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("spring DST slot = %v, want %v", got, want)
	}
	after = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	input.LocalTime = "01:30"
	first := NextManagerSlot(input, after)
	second := NextManagerSlot(input, first)
	want = time.Date(2026, 11, 2, 6, 30, 0, 0, time.UTC)
	if first.Day() != 1 || !second.Equal(want) {
		t.Fatalf("fall repeated hour was scheduled twice or skipped: %v then %v", first, second)
	}
}
