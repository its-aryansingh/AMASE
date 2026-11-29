package codex

import (
	"errors"
	"fmt"
	"os/exec"
	"syscall"
	"unsafe"
)

const (
	createSuspended                   = 0x00000004
	jobObjectExtendedLimitInformation = 9
	jobObjectLimitKillOnJobClose      = 0x00002000
	snapshotThreads                   = 0x00000004
	threadSuspendResume               = 0x00000002
	processSetQuota                   = 0x00000100
)

var (
	kernel32           = syscall.NewLazyDLL("kernel32.dll")
	createJobObject    = kernel32.NewProc("CreateJobObjectW")
	setJobInformation  = kernel32.NewProc("SetInformationJobObject")
	assignProcessToJob = kernel32.NewProc("AssignProcessToJobObject")
	terminateJobObject = kernel32.NewProc("TerminateJobObject")
	thread32First      = kernel32.NewProc("Thread32First")
	thread32Next       = kernel32.NewProc("Thread32Next")
	openThread         = kernel32.NewProc("OpenThread")
	resumeThread       = kernel32.NewProc("ResumeThread")
)

type jobBasicLimits struct {
	perProcessUserTimeLimit int64
	perJobUserTimeLimit     int64
	limitFlags              uint32
	minimumWorkingSetSize   uintptr
	maximumWorkingSetSize   uintptr
	activeProcessLimit      uint32
	affinity                uintptr
	priorityClass           uint32
	schedulingClass         uint32
}

type jobExtendedLimits struct {
	basic jobBasicLimits
	// Windows aligns the basic structure to eight bytes on 32-bit systems.
	_                                  [8 - unsafe.Sizeof(uintptr(0))]byte
	ioCounters                         [6]uint64
	processMemoryLimit, jobMemoryLimit uintptr
	peakProcessMemory, peakJobMemory   uintptr
}

func startProcess(cmd *exec.Cmd) (func() error, error) {
	handle, _, err := createJobObject.Call(0, 0)
	if handle == 0 {
		return nil, fmt.Errorf("create job object: %w", err)
	}
	closeJob := func() error { return syscall.CloseHandle(syscall.Handle(handle)) }
	info := jobExtendedLimits{basic: jobBasicLimits{limitFlags: jobObjectLimitKillOnJobClose}}
	if ok, _, err := setJobInformation.Call(handle, jobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)); ok == 0 {
		return nil, errors.Join(fmt.Errorf("set job limits: %w", err), closeJob())
	}

	// Assign the launcher before it can spawn a descendant. os/exec releases
	// the initial thread handle, so reopen that thread while it is suspended.
	cmd.SysProcAttr.CreationFlags |= createSuspended
	if err := cmd.Start(); err != nil {
		return nil, errors.Join(err, closeJob())
	}
	if err := attachProcess(handle, uint32(cmd.Process.Pid)); err != nil {
		jobErr := closeJob()
		killErr := cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, errors.Join(err, jobErr, killErr)
	}
	return func() error {
		if ok, _, err := terminateJobObject.Call(handle, 1); ok == 0 {
			return errors.Join(fmt.Errorf("terminate job object: %w", err), closeJob())
		}
		return closeJob()
	}, nil
}

func attachProcess(job uintptr, pid uint32) error {
	process, err := syscall.OpenProcess(processSetQuota|syscall.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return fmt.Errorf("open launcher process: %w", err)
	}
	defer syscall.CloseHandle(process)
	if ok, _, err := assignProcessToJob.Call(job, uintptr(process)); ok == 0 {
		return fmt.Errorf("assign launcher to job: %w", err)
	}
	return resumeProcessThread(pid)
}

type threadEntry struct {
	size, usage, id, ownerPID   uint32
	basePriority, deltaPriority int32
	flags                       uint32
}

func resumeProcessThread(pid uint32) error {
	snapshot, err := syscall.CreateToolhelp32Snapshot(snapshotThreads, 0)
	if err != nil {
		return fmt.Errorf("snapshot launcher threads: %w", err)
	}
	defer syscall.CloseHandle(snapshot)
	var entry threadEntry
	for next := thread32First; ; next = thread32Next {
		entry.size = uint32(unsafe.Sizeof(entry))
		if ok, _, err := next.Call(uintptr(snapshot), uintptr(unsafe.Pointer(&entry))); ok == 0 {
			return fmt.Errorf("find suspended launcher thread: %w", err)
		}
		if entry.ownerPID == pid {
			break
		}
	}
	thread, _, err := openThread.Call(threadSuspendResume, 0, uintptr(entry.id))
	if thread == 0 {
		return fmt.Errorf("open suspended launcher thread: %w", err)
	}
	defer syscall.CloseHandle(syscall.Handle(thread))
	if previous, _, err := resumeThread.Call(thread); uint32(previous) == ^uint32(0) {
		return fmt.Errorf("resume launcher thread: %w", err)
	}
	return nil
}
