//go:build !windows

package session

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Other systems store the raw key and rely on file permissions, as 2.0.22 does.
func protect(b []byte) ([]byte, error)   { return b, nil }
func unprotect(b []byte) ([]byte, error) { return b, nil }

func restrict(dir string) error { return os.Chmod(dir, 0o700) }

func alive(pid int) bool { return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) }

func hideWindow(*exec.Cmd) {}
