package backoff

import (
	"testing"
	"time"
)

func TestNext(t *testing.T) {
	for _, c := range []struct {
		step   int
		active bool
		want   int
	}{
		{0, true, 0},
		{3, true, 0},
		{0, false, 1},
		{3, false, 4},
		{9, false, 10},
	} {
		if got := Next(c.step, c.active); got != c.want {
			t.Errorf("Next(%d, %v) = %d, want %d", c.step, c.active, got, c.want)
		}
	}
}

func TestInterval(t *testing.T) {
	schedule := []time.Duration{5 * time.Minute, 10 * time.Minute, 20 * time.Minute, 30 * time.Minute, time.Hour}
	for _, c := range []struct {
		step int
		want time.Duration
	}{
		{0, 5 * time.Minute},
		{1, 10 * time.Minute},
		{2, 20 * time.Minute},
		{3, 30 * time.Minute},
		{4, time.Hour},
		{5, time.Hour},
		{100, time.Hour},
	} {
		if got := Interval(schedule, c.step); got != c.want {
			t.Errorf("Interval(%d) = %v, want %v", c.step, got, c.want)
		}
	}
}
