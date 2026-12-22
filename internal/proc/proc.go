// Package proc runs child processes with one set of rules: a time limit,
// cancellation, whole-tree termination and bounded output.
package proc

import (
	"context"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

// Spec describes one command. A nil Env inherits the environment of this process.
type Spec struct {
	Name    string
	Args    []string
	Dir     string
	Env     []string
	Timeout time.Duration
	Limit   int // bytes of stdout and stderr kept, counted together from the start
}

type Result struct {
	Output    []byte
	Truncated bool
	Reason    string // "timeout" or "cancelled" when the command was stopped
	Code      int    // -1 when a signal ended the process
}

// How long to wait for the pipes after a kill. A process that left the tree may keep them open.
const grace = 2 * time.Second

type capture struct {
	mu      sync.Mutex
	buf     []byte
	left    int
	trimmed bool
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := min(len(p), c.left)
	c.buf = append(c.buf, p[:n]...)
	c.left -= n
	c.trimmed = c.trimmed || n < len(p)
	return len(p), nil
}

// Run starts the command and returns when it and everything holding its output has ended.
func Run(ctx context.Context, s Spec) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	r, w, err := os.Pipe()
	if err != nil {
		return Result{}, err
	}
	cmd := exec.Command(s.Name, s.Args...)
	cmd.Dir, cmd.Env = s.Dir, s.Env
	cmd.Stdout, cmd.Stderr = w, w
	tree, err := start(cmd)
	w.Close()
	if err != nil {
		r.Close()
		return Result{}, err
	}
	out := &capture{left: max(0, s.Limit)}
	done := make(chan struct{})
	go func() {
		// Closing a pipe that is being read can block on Windows, so the reader owns it.
		io.Copy(out, r)
		r.Close()
		cmd.Wait()
		close(done)
	}()
	timer := time.NewTimer(s.Timeout)
	defer timer.Stop()
	reason := ""
	select {
	case <-done:
	case <-timer.C:
		reason = "timeout"
	case <-ctx.Done():
		reason = "cancelled"
	}
	if reason == "" {
		tree.release()
	} else {
		tree.kill()
		select {
		case <-done:
		case <-time.After(grace):
		}
	}
	select {
	case <-done:
		return Result{Output: out.buf, Truncated: out.trimmed, Reason: reason, Code: cmd.ProcessState.ExitCode()}, nil
	default:
	}
	// Only a pipe still open after the grace period needs a synchronized snapshot.
	out.mu.Lock()
	defer out.mu.Unlock()
	return Result{Output: append([]byte(nil), out.buf...), Truncated: out.trimmed, Reason: reason, Code: -1}, nil
}
