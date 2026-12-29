package main

import (
	"strings"
	"testing"
)

func TestDesktopLocalV15(t *testing.T) {
	p, err := parseLocalDesktop(`Demo 창에서 Line에는 "가;나" 넣고 Apply 클릭하고 Finish 눌러줘`)
	if err != nil || len(p.Actions) != 3 || p.Actions[0]["text"] != "가;나" || p.Actions[1]["control"] != "Apply" || p.Actions[2]["control"] != "Finish" {
		t.Fatal(p, err)
	}
	for _, g := range []string{`Demo 창에서 Line에 "yes" 넣고`, `Demo 창에서 Line에 "yes" 입력하고 다른 작업`, `Demo 창에서 Apply 누르고`} {
		if _, err := parseLocalDesktop(g); err == nil {
			t.Fatal(g)
		}
	}
}
func TestDesktopValuesV15(t *testing.T) {
	m := &chat{}
	b := desktopBinding{room: "Box", window: "1", tab: "aa", choices: []desktopChoice{{"Name", "edit", "set"}, {"Place", "edit", "set"}}}
	goal := `Box에서 Name에 "Jan" Place에 "Port"`
	key := func(g string) [32]byte { return desktopKey("ollama", g, &b) }
	p, err := b.decode(`[{"id":1,"text":"Jan"},{"id":2,"text":"Port"}]`)
	if err != nil {
		t.Fatal(err)
	}
	m.rememberDesktop(key(goal), goal, &b, p)
	fresh := `Box에서 Name에 "하늘" Place에 "M"`
	q, ok := m.recallDesktop(key(fresh), fresh, &b)
	if !ok || q.Actions[0]["text"] != "하늘" || q.Actions[1]["text"] != "M" {
		t.Fatal(q)
	}
	for _, g := range []string{fresh + " delete", strings.Replace(fresh, "하늘", "password", 1), strings.Replace(fresh, "Name", "Place", 1), strings.Replace(fresh, "하늘", "", 1)} {
		if _, ok := m.recallDesktop(key(g), g, &b); ok {
			t.Fatal(g)
		}
	}
	if strings.Contains(b.ollamaPrompt(goal), "Box") || !strings.Contains(b.ollamaPrompt(goal), `1 "Name"`) {
		t.Fatal("prompt")
	}
}
func TestDesktopGuardV15(t *testing.T) {
	b := desktopBinding{room: "Lab", choices: []desktopChoice{{"Print", "button", "invoke"}, {"Title", "edit", "set"}}}
	for _, tc := range []struct {
		goal, raw string
		ok        bool
	}{
		{"Print 클릭", `[{"id":1},{"id":1}]`, false},
		{"Print 클릭", `[{"id":1}]`, true},
		{"392로 바꾸고 Print 클릭", `[{"id":1}]`, false},
		{`"blue"로 바꾼 뒤 Print 클릭`, `[{"id":1}]`, false},
		{`"Print" 2회 클릭`, `[{"id":1},{"id":1}]`, true},
		{"인쇄를 눌러줘", `[{"id":1}]`, true},
		{"문서 전부 392로 변경", `[{"id":1}]`, false},
		{"문서 전부 392로 변경", `[{"id":2,"text":"392"},{"id":1}]`, false},
		{"Print 세 번 클릭", `[{"id":1},{"id":1},{"id":1}]`, true},
	} {
		p, e := b.decode(tc.raw)
		if e != nil {
			t.Fatal(e)
		}
		if e = verifyBoundIntent(tc.goal, &b, p); (e == nil) != tc.ok {
			t.Errorf("%s: %v", tc.goal, e)
		}
	}
}
