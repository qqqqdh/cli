package main

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"
)

func TestConfirmLines(t *testing.T) {
	body := mappingWarning("OCWeb-1에서 소유자 칸에 431을 써 주세요",
		[]desktopChoice{{"Slot", "edit", "set"}, {"Owner", "edit", "set"}},
		desktopPlan{Window: "OCWeb-1", Actions: []map[string]any{{"action": "set", "control": "Slot", "text": "431"}}})
	lines := confirmLines("computeruse · 입력 대상 확인", body, 80)
	want := []string{
		"확인 · computeruse · 입력 대상 확인",
		`요청 "소유자 칸에 431을 써 주세요"`,
		`1. "Slot" ← "431" · 요청에 이 입력란 이름이 없습니다.`,
		`입력 후보 "Slot", "Owner"`,
		"위 입력 대상이 맞습니까?",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("%q", lines)
	}
}

func TestConfirmLinesUntrusted(t *testing.T) {
	rlo := string(rune(0x202e))
	lines := confirmLines("a\x1b]0;b\a", "x\x1b[2Jy\r\nz"+rlo+"q\t끝", 80)
	all := strings.Join(lines, "\n")
	for _, bad := range []string{"\x1b", "\a", "\r", rlo, "\t"} {
		if strings.Contains(all, bad) {
			t.Fatalf("raw %q in %q", bad, all)
		}
	}
	bs := string(rune(92))
	for _, shown := range []string{`a\x1b]0;b\a`, `x\x1b[2Jy`, "z" + bs + "u202eq" + bs + "t끝"} {
		if !strings.Contains(all, shown) {
			t.Fatalf("missing %q in %q", shown, all)
		}
	}
	if len(lines) != 3 {
		t.Fatalf("%q", lines)
	}
}

func TestConfirmLinesWrap(t *testing.T) {
	for _, row := range confirmLines("확인", strings.Repeat("가", 200), 40) {
		if uniseg.StringWidth(row) > 39 {
			t.Fatalf("%d %q", uniseg.StringWidth(row), row)
		}
	}
}

func TestConfirmDialog(t *testing.T) {
	for _, approve := range []bool{true, false} {
		m := &chat{ctx: t.Context()}
		_ = m.turns.Submit("request", false)
		m.current = m.turns.Next(m.ctx)
		m.Update(tea.WindowSizeMsg{Width: 70, Height: 12})
		req := &approval{turn: m.current, file: "computeruse · 입력 대상 확인", after: "요청 \"a\"\n1. \"Slot\" ← \"431\"", answer: make(chan bool, 1), confirm: true}
		m.Update(req)
		view := m.View().Content
		if !strings.Contains(view, "승인 요청") || strings.Contains(view, "편집 승인") || strings.Contains(view, "변경 전") ||
			strings.Contains(view, `\n`) || strings.Contains(view, `\"`) || !strings.Contains(view, `1. "Slot" ← "431"`) {
			t.Fatal(view)
		}
		if approve {
			m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
		} else {
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
		if len(req.answer) != 1 || <-req.answer != approve {
			t.Fatal("answer")
		}
	}
	m := &chat{ctx: t.Context()}
	_ = m.turns.Submit("request", false)
	m.current = m.turns.Next(m.ctx)
	m.Update(tea.WindowSizeMsg{Width: 70, Height: 12})
	m.Update(&approval{turn: m.current, file: "a.txt", before: "x", after: "y", answer: make(chan bool, 1)})
	if view := m.View().Content; !strings.Contains(view, "편집 승인") || !strings.Contains(view, "변경 전") {
		t.Fatal(view)
	}
}
