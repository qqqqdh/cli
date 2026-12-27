//go:build !windows

package main

import (
	"golang.org/x/sys/unix"
	"os"
)

func lockInstall(f *os.File, exclusive bool) error {
	flags := unix.LOCK_SH
	if exclusive {
		flags = unix.LOCK_EX
	}
	return unix.Flock(int(f.Fd()), flags|unix.LOCK_NB)
}
