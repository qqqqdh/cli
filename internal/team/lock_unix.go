//go:build !windows

package team

import (
	"os"

	"golang.org/x/sys/unix"
)

func lockTeam(f *os.File) error { return unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB) }
