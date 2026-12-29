package main

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/team"
	ui "github.com/qqqqdh/ollacode/internal/ui/text"
)

type teamMonitor struct {
	team.Progress
	selected        int
	changes, typing bool
	draft, notice   string
}
type monitorTick struct{ board *teamMonitor }

func (b *teamMonitor) tick() tea.Cmd {
	return tea.Tick(time.Second, func(time.Time) tea.Msg { return monitorTick{b} })
}
func (b *teamMonitor) append(text string) {
	b.draft = jscompat.Cut(b.draft+strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text), 1000)
}
func (b *teamMonitor) key(m *chat, k tea.KeyPressMsg) bool {
	key := k.String()
	if b.typing {
		switch key {
		case "esc", "ctrl+c":
			b.typing = false
		case "enter":
			b.typing = false
			if b.Status != "작업 중" {
				b.notice = "작업 종료 · 전송 취소"
				break
			}
			note, err := team.Post(m.media.home, m.media.dir, b.ID, b.Rows[b.selected].Name, b.draft)
			if err != nil {
				note = err.Error()
			}
			b.notice = note
		case "backspace":
			if r := []rune(b.draft); len(r) > 0 {
				b.draft = string(r[:len(r)-1])
			}
		default:
			b.append(k.Text)
		}
		return true
	}
	switch key {
	case "tab":
		b.selected = (b.selected + 1) % len(b.Rows)
	case "d", "D":
		b.changes = !b.changes
	case "i", "I", "p", "P":
		if b.Status == "작업 중" {
			b.typing = true
			b.draft = ""
			if key == "p" || key == "P" {
				b.draft = "우선 처리 요청 · "
			}
		}
	default:
		return false
	}
	return true
}
func (b *teamMonitor) view(width int) tea.View {
	var rows []string
	done := 0
	for i, w := range b.Rows {
		label, state := w.Name, "대기"
		if w.Provider != w.Name {
			label += " → " + w.Provider
		}
		switch {
		case w.Error != "":
			state = "실패 · " + w.Error
		case w.Ended > 0:
			state = "완료"
			done++
		case w.Started > 0:
			state = "진행 중"
		}
		if w.Started > 0 {
			end := w.Ended
			if end == 0 {
				end = time.Now().UnixMilli()
			}
			state = fmt.Sprintf("%ds · %s", max(0, end-w.Started)/1000, state)
		}
		mark := "  "
		if i == b.selected {
			mark = "› "
		}
		if len(w.Pending) > 0 {
			state = fmt.Sprintf("미확인 %d · 미해결 %d · %s", w.Unconfirmed, len(w.Pending), state)
		}
		rows = append(rows, mark+label+" · "+state)
	}
	w := b.Rows[b.selected]
	detail := w.Task
	if b.changes {
		detail = w.Changes
		if detail == "" {
			detail = "변경 집계 대기 중"
		}
	}
	hint := "Tab 전환 · D 변경 · Esc 중단"
	if b.Status == "작업 중" {
		hint += " · I 지시 · P 우선 요청"
	}
	if b.typing {
		hint = "Enter 전송 · Esc 취소"
		detail = "→ " + w.Name + " " + b.draft + "│"
	}
	lines := []string{fmt.Sprintf("TEAM %s · %s · 완료 %d/%d", b.ID, b.Status, done, len(b.Rows))}
	lines = append(lines, rows...)
	if !b.typing && !b.changes {
		lines = append(lines, w.Pending[:min(len(w.Pending), 4)]...)
		if len(w.Pending) > 4 {
			lines = append(lines, fmt.Sprintf("+%d · /team show %s", len(w.Pending)-4, b.ID))
		}
	}
	lines = append(lines, detail, b.Message, b.notice, hint)
	for i, line := range lines {
		if width > 0 {
			lines[i] = ui.Fit(clean(line), width-1)
		} else {
			lines[i] = clean(line)
		}
	}
	return tea.NewView(strings.Join(lines, "\n"))
}
