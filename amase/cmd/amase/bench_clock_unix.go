//go:build !windows

package main

import "time"

func newBenchClock() (benchClock, error) {
	origin := time.Now()
	return benchClock{
		name: "Go monotonic clock", frequency: int64(time.Second),
		tick: func() int64 { return time.Since(origin).Nanoseconds() },
	}, nil
}
