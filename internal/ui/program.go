package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/preview"
)

// Trace records what the screen applied and drew. Nil disables it.
type Trace func(kind string, e preview.Event)

type program struct {
	s     *Screen
	trace Trace
	last  preview.Event
}

// New builds the Bubble Tea program for s.
func New(s *Screen, trace Trace, opts ...tea.ProgramOption) *tea.Program {
	// Windows consoles report the unchanged size again right after start, and
	// Bubble Tea clears the whole screen for every report.
	var size tea.WindowSizeMsg
	filter := func(_ tea.Model, msg tea.Msg) tea.Msg {
		if v, ok := msg.(tea.WindowSizeMsg); ok {
			if v == size {
				return nil
			}
			size = v
		}
		return msg
	}
	return tea.NewProgram(&program{s: s, trace: trace}, append([]tea.ProgramOption{tea.WithFPS(60), tea.WithFilter(filter)}, opts...)...)
}

func (p *program) Init() tea.Cmd { return nil }

func (p *program) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, text := "", ""
	switch v := msg.(type) {
	case preview.Event:
		p.s.Apply(v)
		p.last = v
		if p.trace != nil {
			p.trace("apply", v)
		}
		return p, nil
	case tea.WindowSizeMsg:
		p.s.Resize(v.Width, v.Height-1)
		return p, nil
	case tea.KeyPressMsg:
		switch k := v.String(); k {
		case "ctrl+c", "ctrl+d":
			key = "quit"
		case "ctrl+u":
			key = "clear"
		case "backspace":
			key = "erase"
		case "enter", "esc", "tab", "pgup", "pgdown", "end", "left", "right", "up", "down":
			key = k
		case "space":
			key, text = "text", " "
		default:
			if v.Text == "" {
				return p, nil
			}
			key, text = "text", v.Text
		}
	case tea.PasteMsg:
		key, text = "text", v.Content
	case tea.MouseWheelMsg:
		switch v.Button {
		case tea.MouseWheelUp:
			key = "wheelup"
		case tea.MouseWheelDown:
			key = "wheeldown"
		}
	}
	if key != "" && !p.s.Key(key, text) {
		return p, tea.Quit
	}
	return p, nil
}

var palette = map[string]string{"cyan": "36", "white": "37", "gray": "90", "green": "32", "red": "31", "yellow": "33"}

func (p *program) View() tea.View {
	rows, x, y := p.s.View()
	var b strings.Builder
	for i, r := range rows {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("\x1b[" + palette[r.Color] + "m" + r.Text + "\x1b[0m")
	}
	view := tea.NewView(b.String())
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	if x >= 0 {
		view.Cursor = tea.NewCursor(x, y)
		view.Cursor.Shape = tea.CursorBar
	}
	if p.trace != nil && p.last.RunID != "" {
		p.trace("view", p.last)
	}
	return view
}
