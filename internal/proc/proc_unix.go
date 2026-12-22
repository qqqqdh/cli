//go:build !windows

package proc

import (
	"os/exec"
	"syscall"
)

// tree is a process group led by the command.
type tree struct{ pid int }

func start(cmd *exec.Cmd) (*tree, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &tree{cmd.Process.Pid}, nil
}

func (t *tree) kill()    { syscall.Kill(-t.pid, syscall.SIGKILL) }
func (t *tree) release() {}
