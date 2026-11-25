package backoff

import "time"

func Next(step int, active bool) int {
	if active {
		return 0
	}
	return step + 1
}

func Interval(schedule []time.Duration, step int) time.Duration {
	return schedule[min(step, len(schedule)-1)]
}
