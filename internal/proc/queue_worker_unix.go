//go:build !windows

package proc

import "syscall"

func queueWorkerAttrs() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setsid: true}
}
