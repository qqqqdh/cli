package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
)

// Real recordDesktopRun -> lastCompletedDesktop -> /macro save -> template.
func TestMacroLastIntegration(t *testing.T) {
	a := agent.New(agent.Config{Interactive: true, Dir: t.TempDir(), Model: "llama3.1:8b", NumCtx: 4096})
	m := &chat{ctx: t.Context(), a: a, media: &media{home: config.Home(t.TempDir()), dir: a.Dir}, send: func(tea.Msg) {}}
	if err := m.initExtensions(); err != nil {
		t.Fatal(err)
	}
	defer m.ext.close()
	if err := m.macroSaveLast("직전", ""); err == nil {
		t.Fatal("nothing recorded yet")
	}
	plan, err := parseLocalDesktop(`주문 창에서 거래처에 "인천상사" 입력; 저장 클릭`)
	if err != nil {
		t.Fatal(err)
	}
	// A partial run is ignored; a full run is kept.
	m.recordDesktopRun(context.Background(), plan, false, 1, nil)
	if err := m.macroSaveLast("직전", ""); err == nil {
		t.Fatal("partial run offered")
	}
	m.recordDesktopRun(context.Background(), plan, false, 2, nil)
	m.panel = nil
	if err := m.macroSaveLast("직전", `--거래처 "인천상사"`); err != nil || m.panel == nil || m.panel.confirm == nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(m.panel.lines, "\n"), `1. 거래처에 "{거래처}" 입력`) {
		t.Fatal(m.panel.lines)
	}
	if _, err := desktopTemplate(m.media.home, "직전", nil); err == nil {
		t.Fatal("saved before confirmation")
	}
	m.panel.confirm()
	saved, err := desktopTemplate(m.media.home, "직전", nil)
	if err != nil || saved.Actions[0]["text"] != "{거래처}" || saved.Window != "주문" {
		t.Fatal(saved, err)
	}
	// The recorded copy was not changed by the variable substitution.
	again, ok := m.lastCompletedDesktop()
	if !ok || again.Actions[0]["text"] != "인천상사" {
		t.Fatal("record changed", again)
	}
	// Another chat cannot read this chat's run.
	other := &chat{ctx: t.Context(), a: a, media: m.media, send: func(tea.Msg) {}}
	if _, ok := other.lastCompletedDesktop(); ok {
		t.Fatal("visible from another chat")
	}
	// A failed run keeps the previous entry; a risky one clears it.
	m.recordDesktopRun(context.Background(), plan, false, 2, errors.New("x"))
	if _, ok := m.lastCompletedDesktop(); !ok {
		t.Fatal("failed run cleared the record")
	}
	risky, _ := parseLocalDesktop(`메일 창에서 받는 사람에 "a" 입력; 삭제 클릭`)
	m.recordDesktopRun(context.Background(), risky, false, 2, nil)
	if err := m.macroSaveLast("메일", ""); err == nil {
		t.Fatal("record not cleared by a risky run")
	}
}
