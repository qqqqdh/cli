package proc

import (
	"syscall"

	"golang.org/x/sys/windows"
)

func queueWorkerAttrs() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP}
}
