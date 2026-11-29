//go:build windows

package main

import (
	"context"
	"fmt"
	"syscall"
	"unsafe"
)

const th32csSnapProcess = 0x00000002

type winProcessEntry32 struct {
	size                uint32
	cntUsage            uint32
	th32ProcessID       uint32
	th32DefaultHeapID   uintptr
	th32ModuleID        uint32
	cntThreads          uint32
	th32ParentProcessID uint32
	pcPriClassBase      int32
	dwFlags             uint32
	szExeFile           [260]uint16
}

func listDoctorProcesses(_ context.Context) ([]doctorProcess, error) {
	kernel := syscall.NewLazyDLL("kernel32.dll")
	createSnapshot := kernel.NewProc("CreateToolhelp32Snapshot")
	first := kernel.NewProc("Process32FirstW")
	next := kernel.NewProc("Process32NextW")
	for _, p := range []*syscall.LazyProc{createSnapshot, first, next} {
		if err := p.Find(); err != nil {
			return nil, fmt.Errorf("process snapshot unavailable: %w", err)
		}
	}

	snap, _, callErr := createSnapshot.Call(th32csSnapProcess, 0)
	if snap == uintptr(syscall.InvalidHandle) {
		return nil, fmt.Errorf("process snapshot: %w", callErr)
	}
	defer syscall.CloseHandle(syscall.Handle(snap))

	var procs []doctorProcess
	var entry winProcessEntry32
	for proc := first; ; proc = next {
		entry.size = uint32(unsafe.Sizeof(entry))
		ok, _, err := proc.Call(snap, uintptr(unsafe.Pointer(&entry)))
		if ok == 0 {
			if err == syscall.ERROR_NO_MORE_FILES {
				break
			}
			return nil, fmt.Errorf("enumerate processes: %w", err)
		}
		procs = append(procs, doctorProcess{
			PID:  int(entry.th32ProcessID),
			PPID: int(entry.th32ParentProcessID),
			Name: syscall.UTF16ToString(entry.szExeFile[:]),
		})
	}
	return procs, nil
}
