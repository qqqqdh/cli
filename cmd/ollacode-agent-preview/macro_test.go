package main

import (
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/egress"
)

func TestMacroArgs(t *testing.T) {
	got, err := macroArgs(`--거래처 "인천 상사 \"본점\"" --날짜 2026-12-30`)
	if err != nil || !reflect.DeepEqual(got, map[string]string{"거래처": `인천 상사 "본점"`, "날짜": "2026-12-30"}) {
		t.Fatal(got, err)
	}
	if got, err := macroArgs(""); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	for _, bad := range []string{`거래처 x`, `--a`, `--a "x`, `--a 1 --a 2`, `--a "줄\n바꿈"`, "--a " + strings.Repeat("가", 201), `--a-b x`} {
		if _, err := macroArgs(bad); err == nil {
			t.Fatal("accepted " + bad)
		}
	}
}

func TestMacroFillAndText(t *testing.T) {
	p, err := parseLocalDesktop(`주문 창에서 거래처에 "{거래처}" 입력; 메모에 "{거래처}·{날짜} 건" 입력; 저장 클릭`)
	if err != nil {
		t.Fatal(err)
	}
	if v := macroVars(p); !reflect.DeepEqual(v, []string{"거래처", "날짜"}) {
		t.Fatal(v)
	}
	if _, err := macroFill(p, map[string]string{"거래처": "a"}); err == nil {
		t.Fatal("missing variable accepted")
	}
	if _, err := macroFill(p, map[string]string{"거래처": "a", "날짜": "b", "오타": "c"}); err == nil {
		t.Fatal("unknown variable accepted")
	}
	filled, err := macroFill(p, map[string]string{"거래처": `인천 "상사"; 본점`, "날짜": "12-30"})
	if err != nil || filled.Actions[1]["text"] != `인천 "상사"; 본점·12-30 건` || p.Actions[0]["text"] != "{거래처}" {
		t.Fatal(filled, err)
	}
	text, err := macroText(filled)
	if err != nil {
		t.Fatal(err)
	}
	if back, _ := parseLocalDesktop(text); !reflect.DeepEqual(back, filled) {
		t.Fatalf("round trip changed the plan\n%s", text)
	}
	for _, task := range []string{`주문 창에서 삭제 클릭`, `결제 창에서 카드에 "1" 입력`, `로그인 창에서 비밀번호에 "x" 입력`, `메일 창에서 Send 클릭`} {
		p, err := parseLocalDesktop(task)
		if err != nil {
			t.Fatal(task, err)
		}
		if task == `결제 창에서 카드에 "1" 입력` {
			if err := macroCheck(p); err != nil {
				t.Fatal("a set in a payment window is not a payment", err)
			}
			continue
		}
		if err := macroCheck(p); err == nil {
			t.Fatal("risky step saved: " + task)
		}
	}
}

// The last completed plan is offered, shown with its real values, and saved
// only after confirmation.
func TestMacroSaveLast(t *testing.T) {
	last, dispatch := macroLastRun, macroDispatch
	t.Cleanup(func() { macroLastRun, macroDispatch = last, dispatch })
	var sent []string
	macroDispatch = func(_ *chat, text string) (tea.Cmd, error) { sent = append(sent, text); return nil, nil }
	m := nativeChat(t)

	macroLastRun = nil
	if _, err := m.dispatch("/macro save 직전"); err == nil || !strings.Contains(err.Error(), "Computer Use 통합") {
		t.Fatal(err)
	}
	var plan desktopPlan
	have := false
	macroLastRun = func(*chat) (desktopPlan, bool) {
		if !have {
			return desktopPlan{}, false
		}
		p, _ := parseLocalDesktop(`주문 창에서 거래처에 "인천상사" 입력; 메모에 "인천상사 12-30" 입력; 저장 클릭`)
		plan = p
		return p, true
	}
	if _, err := m.dispatch("/macro save 직전"); err == nil || !strings.Contains(err.Error(), "직전 성공 절차가 없습니다") {
		t.Fatal(err)
	}
	have = true
	if _, err := m.dispatch(`/macro save 직전 --거래처 "없는상사"`); err == nil {
		t.Fatal("value missing from the plan accepted")
	}
	m.panel = nil
	if _, err := m.dispatch(`/macro save 직전 --거래처 "인천상사"`); err != nil || m.panel == nil || m.panel.confirm == nil {
		t.Fatal(err)
	}
	shown := strings.Join(m.panel.lines, "\n")
	for _, s := range []string{"창 · 주문", `1. 거래처에 "{거래처}" 입력`, `2. 메모에 "{거래처} 12-30" 입력`, "3. 저장 클릭", "변수 · 거래처", "실제로 입력한 그대로"} {
		if !strings.Contains(shown, s) {
			t.Fatalf("missing %q\n%s", s, shown)
		}
	}
	if _, err := desktopTemplate(m.media.home, "직전", nil); err == nil {
		t.Fatal("saved before confirmation")
	}
	m.panel.confirm()
	if _, err := m.dispatch(`/macro run 직전 --거래처 "부산상회"`); err != nil || sent[len(sent)-1] != `/computeruse --local 주문 창에서 거래처에 "부산상회" 입력; 메모에 "부산상회 12-30" 입력; 저장 클릭` {
		t.Fatal(err, sent)
	}
	if plan.Actions[0]["text"] != "{거래처}" {
		t.Fatal("the copy from macroLastRun is what gets edited")
	}

	// A plan that pressed a risky button is not offered.
	macroLastRun = func(*chat) (desktopPlan, bool) {
		p, _ := parseLocalDesktop(`메일 창에서 받는 사람에 "a@b" 입력; 보내기 클릭`)
		p.Actions[1]["control"] = "Send"
		return p, true
	}
	if _, err := m.dispatch("/macro save 메일"); err == nil {
		t.Fatal("risky plan offered for saving")
	}
}

func TestMacroCommand(t *testing.T) {
	t.Cleanup(func() { egress.Set(false, nil) })
	dispatch := macroDispatch
	t.Cleanup(func() { macroDispatch = dispatch })
	var sent []string
	macroDispatch = func(_ *chat, text string) (tea.Cmd, error) { sent = append(sent, text); return nil, nil }
	m := nativeChat(t)

	nativeRun(t, m, `/macro save 거래처입력 주문 창에서 거래처에 "{거래처}" 입력; 저장 클릭`)
	if !strings.Contains(m.note, "변수 거래처") {
		t.Fatal(m.note)
	}
	if got := nativeRun(t, m, "/macro show 거래처입력"); !strings.Contains(got, "창 · 주문") || !strings.Contains(got, `1. 거래처에 "{거래처}" 입력`) || !strings.Contains(got, "2. 저장 클릭") || !strings.Contains(got, "변수 · 거래처") {
		t.Fatal(got)
	}
	if _, err := m.dispatch(`/macro run 거래처입력 --거래처 "인천상사"`); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0] != `/computeruse --local 주문 창에서 거래처에 "인천상사" 입력; 저장 클릭` {
		t.Fatalf("%q", sent)
	}
	if _, err := m.dispatch("/macro run 거래처입력"); err == nil || len(sent) != 1 {
		t.Fatal("ran without the variable")
	}
	if _, err := m.dispatch(`/macro save 정리 주문 창에서 삭제 클릭`); err == nil {
		t.Fatal("risky macro saved")
	}
	if _, err := m.dispatch(`/macro save 거래처입력 주문 창에서 저장 클릭`); err == nil {
		t.Fatal("overwrote without --update")
	}

	// The same store as /computeruse: a template saved there runs here.
	if err := m.desktopTemplates("--save", `메모 메모장 창에서 텍스트 편집기에 "314" 입력`); err != nil {
		t.Fatal(err)
	}
	if _, err := m.dispatch("/macro run 메모"); err != nil || sent[len(sent)-1] != `/computeruse --local 메모장 창에서 텍스트 편집기에 "314" 입력` {
		t.Fatal(err, sent)
	}
	if got := nativeRun(t, m, "/macro list"); !strings.Contains(got, "거래처입력") || !strings.Contains(got, "메모") {
		t.Fatal(got)
	}

	// Real dispatch: /private strict stops the run at the /computeruse gate.
	macroDispatch = dispatch
	nativeRun(t, m, "/private strict")
	if _, err := m.dispatch(`/macro run 거래처입력 --거래처 "인천상사"`); err == nil || !strings.Contains(err.Error(), "/private strict") {
		t.Fatal(err)
	}
	if _, err := m.dispatch("/macro"); err == nil {
		t.Fatal("empty accepted")
	}
}
