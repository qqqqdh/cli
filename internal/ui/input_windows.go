package ui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
	"golang.org/x/sys/windows"
	"os"
	"time"
)

// Retain terminal mode handling but use the VT byte reader, whose buffers
// belong to the receiver. The Win32 record reader reuses its backing array.
type consoleInput struct{ term.File }

// Allow Bubble Tea to cancel its final terminal query even on a silent console.
func (c consoleInput) Read(b []byte) (int, error) {
	state, err := windows.WaitForSingleObject(windows.Handle(c.Fd()), 120)
	if err != nil || state == uint32(windows.WAIT_TIMEOUT) {
		return 0, err
	}
	return c.File.Read(b)
}

func NewProgram(m tea.Model, opts ...tea.ProgramOption) *tea.Program {
	if term.IsTerminal(os.Stdin.Fd()) {
		opts = append([]tea.ProgramOption{tea.WithInput(consoleInput{os.Stdin})}, opts...)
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
