// Package ui is the Bubble Tea screen. It owns focus, draft, cursor and scroll
// position, and shows conversation state only as the engine reports it.
package ui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/qqqqdh/ollacode/internal/preview"
	"github.com/rivo/uniseg"
)

const maxRows = 6000

// Engine is the part of the conversation the screen may ask for.
type Engine interface {
	Submit(string) bool
	Interrupt(string)
	Cancel()
	Answer(runID string, allow bool)
}

type Screen struct {
	engine            Engine
	w, h              int
	model, sel        int
	offset, cur, step int
	draft             []rune
	menu              string
	rows              []preview.Row
	run, kind         string
	seq               int
	queued            int
	paused            bool
	Missing, Late     int
}

var models = []string{"Ollama / deepseek-r1:8b · off", "Codex / gpt-6.3-astra · medium", "Claude / sonnet · high", "Antigravity / gemini-4-neon-medium · medium"}

func NewScreen(e Engine) *Screen {
	s := &Screen{engine: e, model: 1}
	s.add([]preview.Row{{Color: "cyan", Text: "  작업 공간   /  demo  ·  main"},
		{Color: "white", Text: "  대화를 입력하거나 아래 명령을 실행하세요."},
		{Color: "gray", Text: "  /model  모델 선택     /team  병렬 진행     /edit  편집 승인"},
		{Color: "gray", Text: "  /history  긴 기록     /diff  변경 비교     /stream  응답 재생"}})
	return s
}

// plain makes text from files and tools safe to draw: tabs become spaces and
// control characters, which could carry terminal commands, are shown as a mark.
func plain(t string) string {
	if strings.IndexFunc(t, unicode.IsControl) < 0 {
		return t
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '�'
		}
		return r
	}, strings.ReplaceAll(t, "\t", "  "))
}

func (s *Screen) add(rows []preview.Row) {
	for _, r := range rows {
		s.rows = append(s.rows, preview.Row{Color: r.Color, Text: plain(r.Text)})
	}
	if extra := len(s.rows) - maxRows; extra > 0 {
		s.rows = append([]preview.Row(nil), s.rows[extra:]...)
	}
	if s.offset > 0 { // stay on what the reader is looking at
		s.offset = min(s.offset+len(rows), s.top())
	}
}

func (s *Screen) top() int { return max(0, len(s.rows)-max(1, s.h-7)) }

func (s *Screen) Resize(w, h int) {
	s.w, s.h = max(10, w), max(3, h)
	s.offset = min(s.offset, s.top())
}

// Apply folds one engine event into the screen. Events of a run that is not the
// current one are late and are dropped; a jump in Seq is counted as a loss.
func (s *Screen) Apply(e preview.Event) {
	if e.Type == "run:start" {
		s.run, s.kind, s.seq, s.step = e.RunID, e.Kind, 0, 0
	}
	if e.RunID != "" {
		if e.RunID != s.run {
			s.Late++
			return
		}
		if e.Seq != s.seq+1 {
			s.Missing += max(1, e.Seq-s.seq-1)
		}
		s.seq = e.Seq
	}
	switch e.Type {
	case "rows":
		s.add(e.Rows)
	case "text":
		s.step = e.Step
		if e.Step%5 == 1 {
			s.add([]preview.Row{{Color: "gray", Text: "  "}})
		}
		s.rows[len(s.rows)-1].Text += plain(e.Text)
	case "confirm":
		s.menu = "edit"
	case "open":
		s.menu, s.sel = e.Text, s.model
	case "queue":
		s.queued, s.paused = e.Queued, e.Paused
	case "run:end":
		s.run = ""
		if s.menu == "edit" {
			s.menu = ""
		}
	}
}

// Key handles one input. It reports false when the program should end.
func (s *Screen) Key(key, text string) bool {
	if key == "quit" {
		return false
	}
	if s.menu != "" && !strings.HasPrefix(key, "wheel") {
		s.menuKey(key, text)
		return true
	}
	page := max(1, s.h-8)
	switch key {
	case "wheelup":
		s.offset = min(s.top(), s.offset+3)
	case "pgup":
		s.offset = min(s.top(), s.offset+page)
	case "wheeldown":
		s.offset = max(0, s.offset-3)
	case "pgdown":
		s.offset = max(0, s.offset-page)
	case "end":
		s.offset, s.cur = 0, len(s.draft)
	case "left":
		s.cur = max(0, s.cur-1)
	case "right":
		s.cur = min(len(s.draft), s.cur+1)
	case "erase":
		if s.cur > 0 {
			s.draft = append(s.draft[:s.cur-1], s.draft[s.cur:]...)
			s.cur--
		}
	case "clear":
		s.draft, s.cur = nil, 0
	case "text":
		s.insert(text)
	case "esc":
		switch {
		case s.offset > 0:
			s.offset = 0
		case s.run != "":
			s.engine.Cancel()
		default:
			s.draft, s.cur = nil, 0
		}
	case "enter", "tab":
		t := strings.TrimSpace(string(s.draft))
		if t == "/exit" {
			return false
		}
		if t == "" {
			return true
		}
		if key == "tab" {
			s.engine.Interrupt(t)
		} else if !s.engine.Submit(t) {
			return true // the queue is full; keep the draft
		}
		s.draft, s.cur, s.offset = nil, 0, 0
	}
	return true
}

func (s *Screen) insert(text string) {
	clean := []rune(strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")))
	s.draft = append(s.draft[:s.cur:s.cur], append(clean, s.draft[s.cur:]...)...)
	s.cur += len(clean)
}

func (s *Screen) menuKey(key, text string) {
	switch s.menu {
	case "edit":
		if key == "esc" {
			s.menu = ""
			s.engine.Cancel()
		} else if key == "text" && (text == "y" || text == "n") {
			s.menu = ""
			s.engine.Answer(s.run, text == "y")
		}
	case "model":
		switch key {
		case "up":
			s.sel = (s.sel + len(models) - 1) % len(models)
		case "down":
			s.sel = (s.sel + 1) % len(models)
		case "enter":
			s.model, s.menu = s.sel, ""
		case "esc":
			s.menu = ""
		}
	default:
		if key == "esc" || key == "enter" {
			s.menu = ""
		}
	}
}

func clip(t string, w int) string {
	if uniseg.StringWidth(t) <= w {
		return t
	}
	g := uniseg.NewGraphemes(t)
	n, i := 0, 0
	for g.Next() {
		if n += g.Width(); n >= w {
			break
		}
		_, i = g.Positions()
	}
	return t[:i] + "…"
}

// tail keeps the end of t within w cells without splitting a character.
func tail(t string, w int) string {
	if r := []rune(t); len(r) > 4*w { // more than enough for one line
		t = string(r[len(r)-4*w:])
	}
	for uniseg.StringWidth(t) > w {
		_, rest, _, _ := uniseg.FirstGraphemeClusterInString(t, -1)
		t = rest
	}
	return t
}

// View returns the rows and the cell where the terminal cursor belongs. The real
// cursor is used, not a drawn one, because an IME places its window there.
// x is -1 while the cursor should be hidden.
func (s *Screen) View() (rows []preview.Row, x, y int) {
	if s.w == 0 { // drawing before the size is known would flash a wrong layout
		return nil, -1, 0
	}
	w := s.w - 1
	put := func(c, t string) { rows = append(rows, preview.Row{Color: c, Text: clip(t, w)}) }
	if s.h < 10 || w < 35 {
		put("yellow", "  창을 넓혀 주세요")
		return rows, -1, 0
	}
	put("cyan", " Ollacode   /   demo   ·   main   ·   UI LAB")
	put("white", " ● "+models[s.model])
	rule := strings.Repeat("─", w)
	put("gray", rule)
	body := s.rows[:len(s.rows)-min(s.offset, len(s.rows))]
	if s.menu == "model" {
		body = []preview.Row{{Color: "cyan", Text: "  모델 선택 · ↑↓ Enter"}}
		for i, m := range models {
			if i == s.sel {
				body = append(body, preview.Row{Color: "green", Text: " › " + m})
			} else {
				body = append(body, preview.Row{Color: "white", Text: "   " + m})
			}
		}
	} else if s.menu != "" {
		body = []preview.Row{{Color: "cyan", Text: "  src/calc.js   +1  −1"}, {Color: "red", Text: "  - return a / b"}, {Color: "green", Text: "  + return b === 0 ? null : a / b"}}
		if s.menu == "edit" {
			body = append(body, preview.Row{Color: "yellow", Text: "  파일 편집 승인 · y 허용 / n 거절"})
		}
	}
	height := s.h - 7
	body = body[max(0, len(body)-height):]
	for _, l := range body {
		put(l.Color, l.Text)
	}
	for range height - len(body) {
		put("gray", "")
	}
	busy := s.run != "" && s.kind != "approval"
	switch {
	case busy && s.kind == "stream":
		put("cyan", fmt.Sprintf("  진행 %02d/50  Claude %d%%  Codex %d%%  AGY %d%%", s.step, min(100, s.step*3), s.step*2, min(100, s.step*4)))
	case busy:
		put("cyan", "  read_file 실행 중")
	case s.offset > 0:
		put("yellow", fmt.Sprintf("  이전 기록 · %d줄 위 · End 복귀", s.offset))
	default:
		put("gray", "  매번 확인  ·  모의 작업  ·  /exit 종료")
	}
	put("gray", rule)
	left := " ❯ " + tail(strings.ReplaceAll(string(s.draft[:s.cur]), "\n", "↵"), w-6)
	x, y = uniseg.StringWidth(left), len(rows)
	put("white", left+strings.ReplaceAll(string(s.draft[s.cur:min(len(s.draft), s.cur+w)]), "\n", "↵"))
	label, hint := "대기", "휠 스크롤 · /model · /team · Esc 닫기"
	if s.paused {
		label, hint = "보류", "/resume 예약 재개"
	}
	if busy {
		hint = "Enter 예약 · Tab 중단 후 전송 · Esc 중단"
	}
	put("green", fmt.Sprintf("  %s %d  ·  %s", label, s.queued, hint))
	return rows, x, y
}
