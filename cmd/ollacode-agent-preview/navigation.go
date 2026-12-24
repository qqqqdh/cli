package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/session"
	ui "github.com/qqqqdh/ollacode/internal/ui/text"
)

type page struct {
	title, topic string
	help         bool
	pick         func(int)
	confirm      func() tea.Cmd
	confirmLabel string
	filter       string
	change       *editor
	lines        []string
	top          int
}

func (m *chat) cols() int {
	if m.width == 0 {
		return 80
	}
	return max(1, m.width-1)
}
func (m *chat) pageSize() int {
	if m.rows == 0 {
		return 16
	}
	return m.rows
}
func (m *chat) pageLines() []string {
	p, w := m.panel, m.cols()
	if e := p.change; e != nil {
		return editLines(e.file, e.before, e.after, w+1)
	}
	if p.help {
		rows := guide(w, p.topic, true)
		if p.topic == "" {
			rows = append([]string{"· 미지원   /sessions 별도 지원"}, rows...)
		} else if c := lookup(strings.TrimPrefix(p.topic, "/")); c != nil {
			switch c.name {
			case "resume", "recover", "sessions":
				rows = append(rows, "--save · /sessions · /resume ID · /recover 번호")
			case "archive":
				rows = append(rows, ui.WrapWords("--save · Enter 보기 · Ctrl+Y 새 대화로 복사", w)...)
			case "fork":
				rows = append(rows, "--save · /fork [이름]")
			case "retry":
				rows = append(rows, ui.WrapWords("Ctrl+Y 재시도 · Enter 또는 Esc 취소", w)...)
			case "image":
				rows = append(rows, "--mentions · /image 경로", "--clipboard · /image")
			case "undo":
				rows = append(rows, "--edit 경로")
			case "changes":
				rows = ui.WrapWords("/changes\n최근 편집 한 건 보기 · 읽기 전용", w)
			case "model":
				rows = ui.WrapWords("/model [설치된 이름]\n로컬 Ollama만 지원 · ↑↓ 선택 · Enter 적용 · 현재 실행에만 적용", w)
			case "budget", "usage":
				rows = append(rows, ui.WrapWords("--usage 필요 · 미리보기 전용 사용량 기록 · 예산은 요청마다 초기화", w)...)
			case "window":
				rows = append(rows, "/window 2048~2000000 | default · 현재 실행에만 적용")
			case "bind":
				rows = append(rows, "현재 실행에만 적용")
			}
		}
		return rows
	}
	var rows []string
	for _, line := range p.lines {
		rows = append(rows, ui.WrapWords(clean(line), w)...)
	}
	return rows
}
func (m *chat) pageView() tea.View {
	if m.panel.pick != nil {
		return m.pickerView()
	}
	rows := m.pageLines()
	n := m.pageSize()
	top := min(m.panel.top, max(0, len(rows)-n))
	end := min(top+n, len(rows))
	title := m.panel.title
	if m.panel.filter != "" {
		title += " · 검색 › " + m.panel.topic + "│"
	}
	out := []string{title}
	out = append(out, rows[top:end]...)
	if m.panel.confirm != nil {
		out = append(out, "Ctrl+Y "+m.panel.confirmLabel+" · Esc 닫기 · PgUp/PgDn")
	} else {
		out = append(out, fmt.Sprintf("Esc 닫기 · %d/%d · PgUp/PgDn", end, len(rows)))
	}
	return m.renderLines(out)
}
func (m *chat) pickerView() tea.View {
	p, n := m.panel, m.pageSize()
	first := max(0, min(p.top-n/2, len(p.lines)-n))
	rows := []string{p.title}
	for i := first; i < min(first+n, len(p.lines)); i++ {
		mark := "  "
		if i == p.top {
			mark = "› "
		}
		rows = append(rows, mark+p.lines[i])
	}
	rows = append(rows, fmt.Sprintf("↑↓ 선택 · Enter 확인 · Esc 취소 · %d/%d", p.top+1, len(p.lines)))
	return m.renderLines(rows)
}

func (m *chat) renderLines(lines []string) tea.View {
	for i, s := range lines {
		lines[i] = ui.Fit(clean(s), m.cols())
	}
	return tea.NewView(strings.Join(lines, "\n"))
}
func (m *chat) pageKey(k string) bool {
	if k == "enter" && m.panel.pick != nil {
		p := m.panel
		m.panel = nil
		p.pick(p.top)
		return true
	}
	if k == "esc" || k == "enter" || k == "q" || k == "ctrl+c" {
		m.panel = nil
		return true
	}
	if k == "ctrl+d" || k == "ctrl+x" {
		m.panel = nil
		return false
	}
	p, n := m.panel, m.pageSize()
	var last int
	if p.pick != nil {
		last = len(p.lines) - 1
	} else {
		last = max(0, len(m.pageLines())-n)
	}
	p.top = min(p.top, last)
	switch k {
	case "up":
		p.top--
	case "down":
		p.top++
	case "pgup":
		p.top -= n
	case "pgdown":
		p.top += n
	case "home":
		p.top = 0
	case "end":
		p.top = last
	}
	p.top = max(0, min(last, p.top))
	return true
}

type navigation struct {
	inputs               []string
	offset, selected     int
	saved                string
	searching, dismissed bool
}

func (m *chat) inputs() []string {
	if m.history != nil && m.history.input != nil {
		return m.history.input.Items
	}
	return m.nav.inputs
}
func (m *chat) remember(s string) {
	if m.history != nil && m.history.input != nil {
		if err := m.history.input.Add(s); err != nil {
			m.note += "\n입력 기록 저장 실패 · " + err.Error()
		}
		return
	}
	a := slices.DeleteFunc(m.nav.inputs, func(prev string) bool { return s == prev })
	a = append(a, s)
	m.nav.inputs = a[max(0, len(a)-500):]
}
func (m *chat) setDraft(s string) {
	m.draft = []rune(s)
	m.cursor = len(m.draft)
	m.nav.selected = 0
	m.nav.dismissed = true
}
func (m *chat) recall(delta int) {
	input := m.inputs()
	if m.nav.offset == 0 {
		m.nav.saved = string(m.draft)
	}
	m.nav.offset = max(0, min(len(input), m.nav.offset+delta))
	if m.nav.offset == 0 {
		m.setDraft(m.nav.saved)
	} else {
		m.setDraft(input[len(input)-m.nav.offset])
	}
}

type choice struct {
	value, label string
	needsArg     bool
}

func (m *chat) choices() []choice {
	var out []choice
	if m.nav.searching {
		q := strings.ToLower(string(m.draft))
		for _, s := range slices.Backward(m.inputs()) {
			if strings.Contains(strings.ToLower(s), q) {
				out = append(out, choice{s, jscompat.OneLine(session.Mask(s), 100), false})
				if len(out) == 50 {
					break
				}
			}
		}
		return out
	}
	if m.nav.dismissed || m.cursor != len(m.draft) || m.cursor == 0 || m.draft[0] != '/' {
		return nil
	}
	q := string(m.draft[1:])
	if strings.IndexFunc(q, jscompat.IsSpace) >= 0 {
		return nil
	}
	for _, c := range matches(q) {
		desc := c.desc
		if c.name == "model" {
			desc = "로컬 Ollama 모델 선택 · 현재 실행에만 적용"
		}
		if c.run == nil {
			desc = "미지원 · " + desc
		}
		out = append(out, choice{"/" + c.name, "/" + c.name + "  " + desc, c.needsArg})
	}
	return out
}
func (m *chat) choiceView(opts []choice) tea.View {
	title := "명령 · ↑↓ 선택 · Tab 완성 · Esc 닫기"
	if m.nav.searching {
		title = "입력 검색 · Enter 불러오기 · Esc 취소"
	}
	rows := []string{title}
	n := min(m.pageSize(), 8)
	first := max(0, m.nav.selected-n+1)
	if len(opts) == 0 {
		rows = append(rows, "일치하는 입력이 없습니다.")
	}
	for i := first; i < min(len(opts), first+n); i++ {
		prefix := "  "
		if i == m.nav.selected {
			prefix = "› "
		}
		rows = append(rows, prefix+opts[i].label)
	}
	rows = append(rows, "› "+strings.ReplaceAll(string(m.draft), "\n", " ⏎ ")+"│")
	return m.renderLines(rows)
}

func (m *chat) filterPage(s string) {
	m.filterPageTo(m.panel.topic + strings.ReplaceAll(clean(s), "\n", " "))
}
func (m *chat) filterPageTo(q string) {
	name := m.panel.filter
	_, err := showCommand(m, name, q)
	if err != nil {
		m.note = err.Error()
	}
}

func (m *chat) navigationKey(key tea.KeyPressMsg) bool {
	k := key.String()
	if m.panel != nil {
		if m.panel.filter != "" {
			switch {
			case k == "backspace":
				q := []rune(m.panel.topic)
				if len(q) > 0 {
					m.filterPageTo(string(q[:len(q)-1]))
				}
				return true
			case k == "ctrl+u":
				m.filterPageTo("")
				return true
			case k == "space":
				m.filterPage(" ")
				return true
			case key.Text != "" && key.Mod&(tea.ModCtrl|tea.ModAlt) == 0 && key.Code != tea.KeyEnter:
				m.filterPage(key.Text)
				return true
			}
		}
		return m.pageKey(k)
	}
	if k == "ctrl+r" {
		if !m.nav.searching {
			m.nav.saved = string(m.draft)
		}
		m.nav.searching = true
		m.nav.selected, m.nav.offset = 0, 0
		return true
	}
	if k == "ctrl+d" || k == "ctrl+x" || k == "ctrl+c" {
		m.nav.searching = false
		return false
	}
	if !m.nav.searching {
		action := actions[m.bindings[k]]
		switch k {
		case "f1":
			action = "home"
		case "ctrl+o":
			action = "logs"
		case "ctrl+f":
			action = "find"
		case "alt+enter", "shift+enter":
			m.insert("\n")
			return true
		}
		if action != "" {
			if _, err := m.dispatch("/" + action); err != nil {
				m.note = err.Error()
			}
			return true
		}
	}
	opts := m.choices()
	if len(opts) > 0 || m.nav.searching {
		switch k {
		case "esc":
			if m.nav.searching {
				m.setDraft(m.nav.saved)
			}
			m.nav.searching = false
			m.nav.dismissed = true
			return true
		case "up", "down", "home", "end", "tab", "enter":
			if len(opts) == 0 {
				return true
			}
			n := len(opts)
			sel := min(m.nav.selected, n-1)
			switch k {
			case "up":
				sel = (sel + n - 1) % n
			case "down":
				sel = (sel + 1) % n
			case "home":
				sel = 0
			case "end":
				sel = n - 1
			default:
				item := opts[sel]
				if m.nav.searching {
					m.setDraft(item.value)
					m.nav.searching = false
					return true
				}
				if k == "enter" && string(m.draft) == "/" && sel == 0 {
					return false
				}
				// A partial name can fill the input, never silently invoke a command.
				if k == "tab" || item.needsArg || string(m.draft) != item.value {
					m.setDraft(item.value + " ")
					return true
				}
				return false
			}
			m.nav.selected = sel
			return true
		}
	} else if k == "up" || k == "down" {
		step := 1
		if k == "down" {
			step = -1
		}
		m.recall(step)
		return true
	}
	if k == "left" || k == "right" || k == "backspace" || k == "ctrl+u" {
		m.nav.selected, m.nav.offset, m.nav.dismissed = 0, 0, false
	}
	return false
}
