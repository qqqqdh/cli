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
	panel            *page
	job              *modelJob
	windows          map[string]int
	defaultWindow    int
	nav              navigation
	bindings         map[string]string
	history          *history
	usage            usageLog
	dialog           *approval
	preview          []string
	width, page      int
	turns            agent.Turns
	current          *agent.Turn
	retry            *retryRequest
	ask              askFunc
	send             func(tea.Msg)
	draft            []rune
	cursor           int
	transcript, note string
	thinking         string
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
	if m.job != nil {
		m.job.cancel()
	}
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
	m.retry = &retryRequest{text: t.Text}
	if m.media != nil {
		m.media.active, m.media.staged = m.media.staged, nil
		m.retry.images = m.media.active
	}
	if m.editor != nil {
		m.a.Execute = m.editor.executor(t, m.send)
	}
	if m.transcript != "" {
		m.transcript += "\n\n"
	}
	m.transcript += "› " + t.Text + "\n"
	m.note = ""
	ask, send, usage := m.ask, m.send, m.usage
	return func() tea.Msg {
		stop, err := usage.ask(ask, t, func(kind, s string) {
			if t.Context.Err() == nil {
				send(output{t, kind, s})
			}
		})
		return completed{t, stop, err}
	}
}

func (m *chat) insert(s string) {
	m.nav.selected, m.nav.offset, m.nav.dismissed = 0, 0, false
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
	m.note = ""
	var cmd tea.Cmd
	var err error
	if text[0] == '/' {
		cmd, err = m.dispatch(text)
	} else {
		err = m.turns.Submit(text, priority)
		if err == nil {
			cmd = m.start()
		}
	}
	if err != nil {
		m.nav.dismissed = true
		m.note = err.Error()
		return nil
	}
	m.remember(text)
	m.setDraft("")
	m.nav.offset = 0
	return cmd
}

func (m *chat) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.rows = max(1, v.Height-4)
		m.width = max(2, v.Width)
		m.layoutApproval()
	case modelResult:
		m.finishModel(v)
	case clipResult:
		m.finishClip(v)
	case *approval:
		if m.turns.Accepts(v.turn) {
			m.panel = nil
		}
		m.showApproval(v)
	case output:
		if !m.turns.Accepts(v.turn) {
			return m, nil
		}
		if v.kind != "thinking" {
			m.thinking = ""
		}
		switch v.kind {
		case "thinking":
			// Keep a bounded status preview out of the transcript and saved answer.
			tail := []rune(m.thinking + v.text)
			limit := max(1, min(160, m.cols()/2-4))
			m.thinking = string(tail[max(0, len(tail)-limit):])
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
		m.thinking = ""
		if m.turns.Accepts(v.turn) {
			m.note = ""
			if v.err != nil {
				m.note = v.err.Error()
			}
		} else {
			m.note = "중단됨"
		}
		if m.turns.Accepts(v.turn) && v.err == nil && v.stop == "" {
			m.retry = nil
		} else if m.retry != nil {
			if m.note != "" {
				m.note += " · "
			}
			m.note += "/retry 재시도"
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
		if m.job != nil {
			return m, nil
		}
		if m.panel != nil && m.panel.filter != "" {
			m.filterPage(v.Content)
			return m, nil
		}
		if m.dialog == nil && m.menu == nil && m.panel == nil && !m.quitting {
			m.insert(v.Content)
		}
	case tea.KeyPressMsg:
		if m.quitting {
			return m, nil
		}
		if m.job != nil {
			switch v.String() {
			case "esc", "ctrl+c", "ctrl+x", "ctrl+d":
				m.job.cancel()
				m.note = "중단 중"
				if v.String() != "ctrl+x" && v.String() != "ctrl+d" {
					return m, nil
				}
			default:
				return m, nil
			}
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
		} else if v.String() == "ctrl+y" && m.panel != nil && m.panel.confirm != nil {
			confirm := m.panel.confirm
			m.panel = nil
			return m, confirm()
		} else if m.navigationKey(v) {
			return m, nil
		}
		switch v.String() {
		case "ctrl+d":
			return m, m.closeChat()
		case "esc", "ctrl+c":
			m.turns.Interrupt(false)
		case "ctrl+g":
			m.manageImages()
		case "ctrl+x":
			m.retry = nil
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

func (m *chat) closeChat() tea.Cmd {
	// Capture the active request before cancellation. An earlier
	// explicit Ctrl+X or Esc must not be undone by closing the UI.
	if m.history != nil && m.history.dirty {
		if err := m.save(); err != nil {
			m.exitErr = err
			return tea.Quit
		}
	}
	m.quitting = true
	if err := m.journal(); err != nil {
		m.note = err.Error()
		m.quitting = false
		return nil
	}
	m.turns.Interrupt(m.history == nil)
	if m.current == nil {
		return tea.Quit
	}
	return nil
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
	if m.panel != nil {
		return m.pageView()
	}
	if opts := m.choices(); len(opts) > 0 || m.nav.searching {
		return m.choiceView(opts)
	}
	status := m.state()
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
	note := m.note
	if m.thinking != "" {
		note = "추론 · " + jscompat.Collapse(m.thinking)
	}
	line := string(m.draft[:m.cursor]) + "│" + string(m.draft[m.cursor:])
	return tea.NewView(fmt.Sprintf("%s\n%s\n%s %d건 · F1 홈 · / 명령 · Enter 전송/예약 · Tab 우선 · Esc 중단 · Ctrl+P 보류 · Ctrl+X 취소 · Ctrl+D 종료\n› %s",
		clean(history), clean(note), status, len(m.turns.Items), clean(line)))
}
