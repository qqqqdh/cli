//go:build !windows

package tools

import "syscall"

const nonblock = syscall.O_NONBLOCK
