package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

func benchCPUModel() string {
	data, err := os.ReadFile("/proc/cpuinfo")
	if err == nil {
		for line := range strings.SplitSeq(string(data), "\n") {
			key, value, _ := strings.Cut(line, ":")
			switch strings.TrimSpace(key) {
			case "model name", "Hardware":
				if value = strings.TrimSpace(value); value != "" {
					return value
				}
			}
		}
	}
	return "unavailable"
}

func benchResidentBytes() (uint64, error) {
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0, err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if value, ok := strings.CutPrefix(line, "VmRSS:"); ok {
			fields := strings.Fields(value)
			if len(fields) != 2 || fields[1] != "kB" {
				return 0, fmt.Errorf("unexpected VmRSS: %s", value)
			}
			kib, err := strconv.ParseUint(fields[0], 10, 54)
			return kib * 1024, err
		}
	}
	return 0, errors.New("VmRSS is absent from /proc/self/status")
}
