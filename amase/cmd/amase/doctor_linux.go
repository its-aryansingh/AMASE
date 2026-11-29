//go:build linux

package main

import "context"

func listDoctorProcesses(_ context.Context) ([]doctorProcess, error) {
	return parseProcDir("/proc")
}
