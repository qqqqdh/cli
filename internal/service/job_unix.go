//go:build !windows

package service

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockJob(f *os.File) error {
	return unix.Flock(int(f.Fd()), unix.LOCK_EX)
}

func unlockJob(f *os.File) {
	_ = unix.Flock(int(f.Fd()), unix.LOCK_UN)
}

func alive(pid int) bool {
	err := unix.Kill(pid, 0)
	return err == nil || err == unix.EPERM
}
