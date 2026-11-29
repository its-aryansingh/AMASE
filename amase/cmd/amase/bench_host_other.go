//go:build !windows && !linux

package main

import (
	"fmt"
	"runtime"
)

func benchCPUModel() string { return "unavailable" }

func benchResidentBytes() (uint64, error) {
	return 0, fmt.Errorf("RSS sampling is unsupported on %s", runtime.GOOS)
}
