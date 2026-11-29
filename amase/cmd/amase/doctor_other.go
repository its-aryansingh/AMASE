//go:build !windows && !linux

package main

import "context"

func listDoctorProcesses(_ context.Context) ([]doctorProcess, error) {
	return nil, errStrayCheckUnsupported
}
