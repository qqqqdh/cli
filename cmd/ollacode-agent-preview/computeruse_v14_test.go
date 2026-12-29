package main

import (
	"errors"
	"strings"
	"testing"
)

func TestDesktopIntentV14(t *testing.T) {
	b := desktopBinding{room: "Lab", choices: []desktopChoice{{"Grow", "button", "invoke"}, {"Shrink", "button", "invoke"}, {"Aisle", "edit", "set"}, {"Seat", "edit", "set"}}}
	for _, tc := range []struct {
		goal, raw string
		ok        bool
	}{
		{"Grow 두 번", `[{"id":1},{"id":2}]`, false},
		{"Grow 두 단계", `[{"id":2},{"id":2}]`, false},
		{"Grow 2회", `[{"id":1}]`, false},
		{"Grow 한 번 더", `[{"id":1},{"id":1}]`, true},
		{"Grow 한 번 더", `[{"id":1}]`, false},
		{"Grow 다음 Shrink", `[{"id":2},{"id":1}]`, false},
		{"Grow 다음 Shrink", `[{"id":1}]`, false},
		{"Grow 다음 Shrink", `[{"id":1},{"id":2}]`, true},
		{"Aisle에는 Red, Seat에 417", `[{"id":3,"text":"417"},{"id":4,"text":"Red"}]`, false},
		{"Aisle에는 Red, Seat에 417", `[{"id":3,"text":"Red"},{"id":4,"text":"417"}]`, true},
		{"Seat에 417", `[{"id":4,"text":"41"}]`, false},
	} {
		p, e := b.decode(tc.raw)
		if e != nil {
			t.Fatal(e)
		}
		if e = verifyBoundIntent(tc.goal, &b, p); (e == nil) != tc.ok {
			t.Errorf("%s: %v", tc.goal, e)
		}
	}
	if _, e := b.decode("[]"); !errors.Is(e, emptyDesktop) {
		t.Fatal(e)
	}
	if _, e := b.decode("null"); errors.Is(e, emptyDesktop) {
		t.Fatal(e)
	}
}
func TestDesktopFilterV14(t *testing.T) {
	var input []desktopChoice
	for _, l := range []string{"Sign In", "닫기", "Toggle", "toggle", "Reload and Enable Extensions", "Chart (Ctrl+B)"} {
		input = append(input, desktopChoice{l, "button", "invoke"})
	}
	b := desktopBinding{choices: filterDesktop("차트", input)}
	if len(b.choices) != 1 || b.choices[0].Label != "Chart (Ctrl+B)" || strings.Contains(b.prompt("차트"), "Ctrl") || len(filterDesktop("닫기", input)) != 2 {
		t.Fatal(b)
	}
	if desktopBudget(b.prompt("차트"), &b) > 128 || desktopBudget(b.prompt(strings.Repeat("데이터", 100)), &b) != 768 {
		t.Fatal("budget")
	}
}
func TestDesktopRecipeV14(t *testing.T) {
	m := &chat{}
	b := desktopBinding{room: "Lab", window: "w1", tab: "t", choices: []desktopChoice{{"Seat", "edit", "set"}}}
	goal := "Lab에서 Seat에 417"
	key := desktopKey("ollama", goal, &b)
	p, e := b.decode(`[{"id":1,"text":"417"}]`)
	if e != nil {
		t.Fatal(e)
	}
	m.rememberDesktop(key, goal, &b, p)
	if q, ok := m.recallDesktop(key, goal, &b); !ok || q.Actions[0]["text"] != "417" {
		t.Fatal(q)
	}
	if _, ok := (&chat{}).recallDesktop(key, goal, &b); ok {
		t.Fatal("cross session")
	}
	if key == desktopKey("ollama", goal+"0", &b) || key == desktopKey("claude", goal, &b) {
		t.Fatal("key")
	}
	b.tab = "other"
	if key == desktopKey("ollama", goal, &b) {
		t.Fatal("tab")
	}
	b.tab = "t"
	b.choices[0].Label = "Other"
	if key == desktopKey("ollama", goal, &b) {
		t.Fatal("choices")
	}
}
