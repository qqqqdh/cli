package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

type output struct {
	turn       *agent.Turn
	kind, text string
}
type completed struct {
	turn *agent.Turn
	stop string
	err  error
}
type askFunc func(*agent.Turn, func(string, string)) (string, error)

type chat struct {
	ctx              context.Context
	turns            agent.Turns
	current          *agent.Turn
	ask              askFunc
	send             func(tea.Msg)
	draft            []rune
	cursor           int
	transcript, note string
	rows, top        int
	reviewing        bool
	quitting         bool
}

func interactive(ctx context.Context, out io.Writer, ask askFunc) error {
	m := &chat{ctx: ctx, ask: ask}
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithOutput(out))
	m.send = p.Send
	_, err := p.Run()
	m.turns.Interrupt(true)
	return err
}

func (m *chat) Init() tea.Cmd { return nil }

func (m *chat) start() tea.Cmd {
	if m.current != nil {
		return nil
	}
	t := m.turns.Next(m.ctx)
	if t == nil {
		return nil
	}
	m.current = t
	if m.transcript != "" {
		m.transcript += "\n\n"
	}
	m.transcript += "› " + t.Text + "\n"
	m.note = ""
	ask, send := m.ask, m.send
	return func() tea.Msg {
		stop, err := ask(t, func(kind, s string) {
			if t.Context.Err() == nil {
				send(output{t, kind, s})
			}
		})
		return completed{t, stop, err}
	}
}

func (m *chat) insert(s string) {
	after := append([]rune(nil), m.draft[m.cursor:]...)
	m.draft = append(m.draft[:m.cursor], []rune(s)...)
	m.cursor = len(m.draft)
	m.draft = append(m.draft, after...)
}

func (m *chat) submit(priority bool) tea.Cmd {
	text := jscompat.Trim(string(m.draft))
	if text == "" {
		return nil
	}
	var err error
	m.note = ""
	switch {
	case text == "/pending":
		m.note = fmt.Sprintf("예약 %d건", len(m.turns.Items))
		for i, s := range m.turns.Items {
			m.note += fmt.Sprintf("\n%d · %s", i+1, jscompat.OneLine(s, 80))
		}
	case strings.HasPrefix(text, "/pending "):
		err = m.turns.Command(jscompat.Trim(strings.TrimPrefix(text, "/pending ")))
	default:
		err = m.turns.Submit(text, priority)
	}
	if err != nil {
		m.note = err.Error()
		return nil
	}
	m.draft = nil
	m.cursor = 0
	return m.start()
}

func (m *chat) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.rows = max(1, v.Height-4)
	case output:
		if !m.turns.Accepts(v.turn) {
			return m, nil
		}
		switch v.kind {
		case "text":
			m.transcript += v.text
			m.note = ""
		case "busy":
			m.note = v.text
		case "warning", "info":
			m.transcript += "\n" + v.text + "\n"
		}
	case completed:
		if v.turn != m.current {
			return m, nil
		}
		if m.turns.Accepts(v.turn) {
			m.note = ""
			if v.err != nil {
				m.note = v.err.Error()
			}
		} else {
			m.note = "중단됨"
		}
		m.turns.Finish(v.turn, v.err != nil || v.stop != "")
		m.current = nil
		if m.quitting {
			return m, tea.Quit
		}
		return m, m.start()
	case tea.PasteMsg:
		m.insert(v.Content)
	case tea.KeyPressMsg:
		if m.quitting {
			return m, nil
		}
		switch v.String() {
		case "ctrl+d":
			m.quitting = true
			m.turns.Interrupt(true)
			if m.current == nil {
				return m, tea.Quit
			}
		case "esc", "ctrl+c":
			m.turns.Interrupt(false)
		case "ctrl+x":
			m.turns.Interrupt(true)
		case "ctrl+p":
			m.turns.Pause()
		case "pgup", "pgdown", "end":
			rows := max(1, m.rows)
			bottom := max(0, strings.Count(m.transcript, "\n")+1-rows)
			if !m.reviewing {
				m.top = bottom
			}
			switch v.String() {
			case "pgup":
				m.top = max(0, m.top-rows)
			case "pgdown":
				m.top = min(bottom, m.top+rows)
			case "end":
				m.top = bottom
			}
			m.reviewing = m.top < bottom
		case "ctrl+u":
			m.draft = nil
			m.cursor = 0
		case "left":
			m.cursor = max(0, m.cursor-1)
		case "right":
			m.cursor = min(len(m.draft), m.cursor+1)
		case "backspace":
			if m.cursor > 0 {
				m.draft = append(m.draft[:m.cursor-1], m.draft[m.cursor:]...)
				m.cursor--
			}
		case "enter", "tab":
			return m, m.submit(v.String() == "tab")
		case "space":
			m.insert(" ")
		default:
			if v.Text != "" {
				m.insert(v.Text)
			}
		}
	}
	return m, nil
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, jscompat.StripVT(s))
}

func (m *chat) View() tea.View {
	status := "대기"
	if m.turns.Paused {
		status = "보류"
	}
	history := m.transcript
	if m.rows > 0 {
		lines := strings.Split(history, "\n")
		top := max(0, len(lines)-m.rows)
		if m.reviewing {
			top = min(top, m.top)
			status = "기록 조회 · End로 복귀 · " + status
		}
		history = strings.Join(lines[top:min(top+m.rows, len(lines))], "\n")
	}
	line := string(m.draft[:m.cursor]) + "│" + string(m.draft[m.cursor:])
	return tea.NewView(fmt.Sprintf("%s\n%s\n%s %d건 · Enter 전송/예약 · Tab 우선 · Esc 중단 · Ctrl+P 보류 · Ctrl+X 취소 · Ctrl+D 종료\n› %s",
		clean(history), clean(m.note), status, len(m.turns.Items), clean(line)))
}
