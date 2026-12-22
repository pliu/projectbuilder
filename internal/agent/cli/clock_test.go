package cli

import (
	"testing"
	"time"
)

func TestNextClockRepeatedHour(t *testing.T) {
	zone, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 10, 25, 0, 25, 0, 0, time.UTC).In(zone)
	if got := NextClock("15:04", "02:30", now); got.Sub(now) != 5*time.Minute {
		t.Errorf("at %s, got %s, wait %s", now, got, got.Sub(now))
	}
}
