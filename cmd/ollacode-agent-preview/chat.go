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
	a                *agent.Agent
	editor           *editor
	media            *media
	menu             *imageMenu
	history          *history
	dialog           *approval
	preview          []string
	width, page      int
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
	exitErr          error
}

func interactive(m *chat, out io.Writer) error {
	p := tea.NewProgram(m, tea.WithContext(m.ctx), tea.WithOutput(out))
	m.send = p.Send
	_, err := p.Run()
	m.media.cancel()
	m.turns.Interrupt(true)
	if err == nil {
		return m.exitErr
	}
	return err
}

func (m *chat) Init() tea.Cmd { return nil }

func (m *chat) start() tea.Cmd {
	if m.current == nil && m.history != nil && m.history.dirty {
		if err := m.save(); err != nil {
			m.turns.Pause()
			m.note = "저장 실패 · " + err.Error()
			return nil
		}
	}
	t := m.turns.Next(m.ctx)
	if t != nil {
		m.current = t
	}
	if err := m.journal(); err != nil {
		if t != nil {
			if m.media != nil {
				m.media.staged = nil
			}
			m.turns.Finish(t, true)
			m.current = nil
			m.turns.Items = append([]string{t.Text}, m.turns.Items...)
			m.turns.Pause()
		}
		m.note = "복구 기록 저장 실패 · " + err.Error()
		return nil
	}
	if t == nil {
		return nil
	}
	if m.media != nil {
		m.media.active, m.media.staged = m.media.staged, nil
	}
	if m.editor != nil {
		m.a.Execute = m.editor.executor(t, m.send)
	}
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
	var cmd tea.Cmd
	m.note = ""
	switch {
	case text == "/image" || strings.HasPrefix(text, "/image ") || text == "/attachments":
		cmd, err = m.imageCommand(text)
		if err == nil {
			m.draft = nil
			m.cursor = 0
			return cmd
		}
	case m.media != nil && len(m.media.staged) > 0 && (strings.HasPrefix(text, "/recover ") || strings.HasPrefix(text, "/resume ")):
		err = fmt.Errorf("대화 전환 전에 Ctrl+G로 대기 이미지를 제거하세요.")
	case text == "/undo" || text == "/sessions" || text == "/resume" || strings.HasPrefix(text, "/resume ") || text == "/recover" || strings.HasPrefix(text, "/recover "):
		err = m.local(text)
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
		m.width = max(2, v.Width)
		m.layoutApproval()
	case clipResult:
		m.finishClip(v)
	case *approval:
		m.showApproval(v)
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
		m.answer(false)
		m.turns.Finish(v.turn, v.err != nil || v.stop != "")
		if m.media != nil {
			m.media.active = nil
		}
		err := m.save()
		m.current = nil
		if err != nil {
			m.turns.Pause()
			m.note = "저장 실패 · " + err.Error()
		}
		if m.quitting {
			m.exitErr = err
			return m, tea.Quit
		}
		if err != nil {
			return m, nil
		}
		return m, m.start()
	case tea.PasteMsg:
		if m.dialog == nil && m.menu == nil && !m.quitting {
			m.insert(v.Content)
		}
	case tea.KeyPressMsg:
		if m.quitting {
			return m, nil
		}
		if m.menu != nil {
			if v.String() != "ctrl+d" && v.String() != "ctrl+x" {
				m.menuKey(v.String())
				return m, nil
			}
			m.menu = nil
		}
		if m.media != nil && m.media.loading != nil {
			switch v.String() {
			case "esc", "ctrl+c", "ctrl+x", "ctrl+d":
				m.media.cancel()
				m.note = "클립보드 읽기 취소"
			case "enter", "tab", "ctrl+g":
				return m, nil
			}
		}
		if m.dialog != nil {
			switch v.String() {
			case "ctrl+y":
				m.answer(true)
				return m, nil
			case "enter", "ctrl+n":
				m.answer(false)
				return m, nil
			case "pgup":
				m.page = max(0, m.page-1)
				return m, nil
			case "pgdown":
				m.page = min(m.page+1, m.lastPage())
				return m, nil
			case "esc", "ctrl+c", "ctrl+x", "ctrl+d":
				m.answer(false)
			default:
				return m, nil
			}
		}
		switch v.String() {
		case "ctrl+d":
			// Capture the active request before cancellation. An earlier
			// explicit Ctrl+X or Esc must not be undone by closing the UI.
			if m.history != nil && m.history.dirty {
				if err := m.save(); err != nil {
					m.exitErr = err
					return m, tea.Quit
				}
			}
			m.quitting = true
			if err := m.journal(); err != nil {
				m.note = err.Error()
				m.quitting = false
				return m, nil
			}
			m.turns.Interrupt(m.history == nil)
			if m.current == nil {
				return m, tea.Quit
			}
		case "esc", "ctrl+c":
			m.turns.Interrupt(false)
		case "ctrl+g":
			m.manageImages()
		case "ctrl+x":
			if m.media != nil {
				m.media.staged = nil
			}
			m.turns.Interrupt(true)
			if err := m.journal(); err != nil {
				m.note = err.Error()
			}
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
	if m.dialog != nil {
		return m.reviewView()
	}
	if m.menu != nil {
		return m.menuView()
	}
	status := "대기"
	if m.turns.Paused {
		status = "보류"
	}
	if m.media != nil && (len(m.media.staged) > 0 || m.media.mentions) {
		status = fmt.Sprintf("Ctrl+G 이미지 관리 · 대기 이미지 %d · %s", len(m.media.staged), status)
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
