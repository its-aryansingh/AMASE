package codex

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func TestWindowsForcedCloseKillsDescendantHoldingStdio(t *testing.T) {
	a, spec := processCase(t, "spawn-descendant", "")
	a.CloseTimeout = 50 * time.Millisecond
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	s, err := a.StartSession(ctx, spec, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	rawPID, err := os.ReadFile(filepath.Join(spec.Workdir, "descendant.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.ParseUint(string(rawPID), 10, 32)
	if err != nil {
		t.Fatal(err)
	}
	const synchronize = 0x00100000
	child, err := syscall.OpenProcess(synchronize|syscall.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(child)
	if status, err := syscall.WaitForSingleObject(child, 0); err != nil || status != syscall.WAIT_TIMEOUT {
		t.Fatalf("descendant is not running before close: %d, %v", status, err)
	}
	defer syscall.TerminateProcess(child, 1)
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if status, err := syscall.WaitForSingleObject(child, 500); err != nil || status != syscall.WAIT_OBJECT_0 {
		t.Fatalf("descendant survived forced close: %d, %v", status, err)
	}
	if _, ok := <-s.Events(); ok {
		t.Fatal("event stream still open after process tree exited")
	}
}
