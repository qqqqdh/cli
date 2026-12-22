package proc

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"sync"
	"time"
)

// StreamSpec describes a program that is talked to while it runs. A nil Env inherits
// the environment of this process.
type StreamSpec struct {
	Name   string
	Args   []string
	Dir    string
	Env    []string
	Stderr io.Writer // may be nil
}

// Stream is a running program. Write goes to its standard input.
type Stream struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	out    *io.PipeReader
	outEnd *io.PipeWriter
	errs   *gate
	errEnd chan struct{}

	mu      sync.Mutex
	tree    *tree // nil once the program has been killed or has ended
	stopped chan struct{}
}

// gate stops passing on output once it is shut, so that nothing is written to the
// caller's writer after Wait returned.
type gate struct {
	mu sync.Mutex
	w  io.Writer
}

func (g *gate) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.w != nil {
		g.w.Write(p) // a failing writer must not block the program
	}
	return len(p), nil
}

func (g *gate) shut() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.w = nil
}

func Start(s StreamSpec) (*Stream, error) {
	cmd := exec.Command(s.Name, s.Args...)
	cmd.Dir, cmd.Env = s.Dir, s.Env
	outR, outW, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		return nil, errors.Join(err, outR.Close(), outW.Close())
	}
	cmd.Stdout, cmd.Stderr = outW, errW
	in, err := cmd.StdinPipe()
	var tr *tree
	if err == nil {
		tr, err = start(cmd)
	}
	outW.Close()
	errW.Close()
	if err != nil {
		outR.Close()
		errR.Close()
		return nil, err
	}
	p := &Stream{cmd: cmd, in: in, errs: &gate{w: s.Stderr}, errEnd: make(chan struct{}), tree: tr, stopped: make(chan struct{})}
	p.out, p.outEnd = io.Pipe()
	// The program's pipes are read by goroutines that own them: closing a pipe that is
	// being read can block on Windows, and a program that left the tree may keep it open.
	go func() {
		io.Copy(p.outEnd, outR)
		p.outEnd.Close()
		outR.Close()
	}()
	go func() {
		io.Copy(p.errs, errR)
		errR.Close()
		close(p.errEnd)
	}()
	return p, nil
}

func (p *Stream) Write(b []byte) (int, error) { return p.in.Write(b) }
func (p *Stream) CloseInput() error           { return p.in.Close() }

// Stdout ends when everything holding it has ended, or shortly after Stop.
func (p *Stream) Stdout() io.Reader { return p.out }

// Stop ends the program with everything it started. It may be called at any time.
func (p *Stream) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.stopped:
		return
	default:
	}
	close(p.stopped)
	if p.tree != nil {
		p.tree.kill()
		p.tree = nil
	}
	time.AfterFunc(grace, func() { p.outEnd.Close() })
}

// Wait returns the exit code, or -1 when a signal ended the program. It is called once,
// after Stdout ended or after Stop. All of Stderr has been written when it returns.
func (p *Stream) Wait() (int, error) {
	err := p.cmd.Wait()
	p.mu.Lock()
	if p.tree != nil { // ended by itself; what it left running on purpose may go on
		p.tree.release()
		p.tree = nil
	}
	p.mu.Unlock()
	select {
	case <-p.errEnd:
	case <-time.After(grace):
	}
	p.errs.shut()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = nil
	}
	return p.cmd.ProcessState.ExitCode(), err
}
