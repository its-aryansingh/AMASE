package main

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"
)

func benchCPUModel() string {
	subkey, _ := syscall.UTF16PtrFromString(`HARDWARE\DESCRIPTION\System\CentralProcessor\0`)
	var key syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_LOCAL_MACHINE, subkey, 0, syscall.KEY_QUERY_VALUE, &key); err != nil {
		return "unavailable"
	}
	defer syscall.RegCloseKey(key)
	name, _ := syscall.UTF16PtrFromString("ProcessorNameString")
	var data [256]uint16
	size := uint32(unsafe.Sizeof(data))
	var kind uint32
	if err := syscall.RegQueryValueEx(key, name, nil, &kind, (*byte)(unsafe.Pointer(&data[0])), &size); err != nil || kind != syscall.REG_SZ {
		return "unavailable"
	}
	return strings.TrimSpace(syscall.UTF16ToString(data[:]))
}

// PROCESS_MEMORY_COUNTERS from psapi.h. SIZE_T fields are pointer-sized.
type benchMemoryCounters struct {
	size, pageFaultCount                     uint32
	peakWorkingSetSize, workingSetSize       uintptr
	quotaPeakPagedPool, quotaPagedPool       uintptr
	quotaPeakNonPagedPool, quotaNonPagedPool uintptr
	pagefileUsage, peakPagefileUsage         uintptr
}

func benchResidentBytes() (uint64, error) {
	getMemoryInfo := syscall.NewLazyDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")
	if err := getMemoryInfo.Find(); err != nil {
		return 0, err
	}
	process, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0, err
	}
	mem := benchMemoryCounters{size: uint32(unsafe.Sizeof(benchMemoryCounters{}))}
	ok, _, callErr := getMemoryInfo.Call(uintptr(process), uintptr(unsafe.Pointer(&mem)), uintptr(mem.size))
	if ok == 0 {
		return 0, fmt.Errorf("GetProcessMemoryInfo: %w", callErr)
	}
	return uint64(mem.workingSetSize), nil
}

func newBenchClock() (benchClock, error) {
	kernel := syscall.NewLazyDLL("kernel32.dll")
	frequency := kernel.NewProc("QueryPerformanceFrequency")
	if err := frequency.Find(); err != nil {
		return benchClock{}, err
	}
	var hz int64
	ok, _, err := frequency.Call(uintptr(unsafe.Pointer(&hz)))
	if ok == 0 || hz <= 0 {
		return benchClock{}, fmt.Errorf("QueryPerformanceFrequency: %w", err)
	}
	counter := kernel.NewProc("QueryPerformanceCounter")
	if err := counter.Find(); err != nil {
		return benchClock{}, err
	}
	return benchClock{
		name: "QueryPerformanceCounter", frequency: hz,
		tick: func() int64 {
			var ticks int64
			// On supported Windows versions this succeeds for a valid pointer.
			counter.Call(uintptr(unsafe.Pointer(&ticks)))
			return ticks
		},
	}, nil
}
