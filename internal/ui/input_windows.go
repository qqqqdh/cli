package ui

import (
	"bufio"
	"io"
	"os"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/windows"
)

// Retain terminal mode handling but use the VT byte reader, whose buffers
// belong to the receiver. The Win32 record reader reuses its backing array.
type consoleInput struct {
	io.ReadWriteCloser
	fd    uintptr
	mu    sync.Mutex
	input *bufio.Reader
}

func (c *consoleInput) Fd() uintptr { return c.fd }

// Allow Bubble Tea to cancel its final terminal query even on a silent console.
func (c *consoleInput) Read(b []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.input.Buffered() == 0 {
		state, err := windows.WaitForSingleObject(windows.Handle(c.Fd()), 120)
		if err != nil || state == uint32(windows.WAIT_TIMEOUT) {
			return 0, err
		}
	}
	return c.input.Read(b)
}

func NewProgram(m tea.Model, opts ...tea.ProgramOption) *tea.Program {
	var mode uint32
	if windows.GetConsoleMode(windows.Handle(os.Stdin.Fd()), &mode) == nil {
		// Read a whole Go console batch (up to 10,000 UTF-16 units) before
		// polling again. A short read can otherwise strand UTF-8 bytes in os.File.
		input := &consoleInput{ReadWriteCloser: os.Stdin, fd: os.Stdin.Fd(), input: bufio.NewReaderSize(os.Stdin, 64<<10)}
		opts = append([]tea.ProgramOption{tea.WithInput(input)}, opts...)
	}
	return tea.NewProgram(m, opts...)
}

// The VT stream does not carry Windows console resize records.
func Run(p *tea.Program) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		var prev windows.SmallRect
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				var info windows.ConsoleScreenBufferInfo
				if windows.GetConsoleScreenBufferInfo(windows.Handle(os.Stdout.Fd()), &info) == nil && info.Window != prev {
					r := info.Window
					prev = r
					p.Send(tea.WindowSizeMsg{Width: int(r.Right-r.Left) + 1, Height: int(r.Bottom-r.Top) + 1})
				}
			}
		}
	}()
	_, err := p.Run()
	return err
}
