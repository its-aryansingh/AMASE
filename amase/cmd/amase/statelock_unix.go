//go:build unix

package main

import (
	"errors"
	"os"
	"syscall"
)

// lockFile takes a non-blocking exclusive flock; the kernel drops it when
// the process exits, so a crashed daemon never leaves a stale lock.
func lockFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, errStateLocked
		}
		return nil, err
	}
	return f, nil
}
