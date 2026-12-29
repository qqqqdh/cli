package main

import (
	"strings"
	"testing"
)

func TestDesktopMappingV16(t *testing.T) {
	b := desktopBinding{room: "Zone", choices: []desktopChoice{{"Zone", "edit", "set"}, {"Ticket", "edit", "set"}, {"Show pass", "button", "invoke"}}}
	p, err := b.decode(`[{"id":1,"text":"501"},{"id":3}]`)
	if err != nil {
		t.Fatal(err)
	}
	goal := "Zone에서 표 번호 칸에 501을 쓰고 Show pass를 눌러 줘"
	msg := mappingWarning(goal, b.choices, p)
	if !strings.Contains(msg, `"Zone" ← "501"`) || !strings.Contains(msg, "Ticket") || !strings.Contains(msg, "표 번호") {
		t.Fatal(msg)
	}
	if mappingWarning("Zone에서 Zone에 501", b.choices, p) != "" || mappingWarning(goal, b.choices[:1], p) != "" {
		t.Fatal("unexpected warning")
	}
}
