package agent

import (
	"fmt"
	"strings"
	"testing"
)

func TestTurns(t *testing.T) {
	var q Turns
	push := func(text string, priority bool) {
		t.Helper()
		if err := q.Submit(text, priority); err != nil {
			t.Fatal(err)
		}
	}
	take := func(want string) *Turn {
		t.Helper()
		r := q.Next(t.Context())
		if r == nil || r.Text != want || !q.Accepts(r) {
			t.Fatalf("want %q, got %v", want, r)
		}
		return r
	}
	push("first", false)
	one := take("first")
	push("A", false)
	push("B", false)
	q.Pause()
	if !q.Accepts(one) {
		t.Fatal("pause interrupted active request")
	}
	push("urgent", true)
	if q.Accepts(one) || one.Context.Err() == nil || q.Next(t.Context()) != nil {
		t.Fatal("overlapping requests")
	}
	q.Finish(one, false)
	next := take("urgent")
	q.Finish(one, true)
	if !q.Accepts(next) {
		t.Fatal("stale completion")
	}
	q.Finish(next, false)
	if q.Next(t.Context()) != nil {
		t.Fatal("priority lost pause")
	}
	for _, cmd := range []string{"first 2", "edit 1 한국어", "remove 2", "resume"} {
		if err := q.Command(cmd); err != nil {
			t.Fatal(err)
		}
	}
	next = take("한국어")
	for i := 0; i < 8; i++ {
		push(fmt.Sprint(i), false)
	}
	if q.Submit("overflow", true) == nil || !q.Accepts(next) {
		t.Fatal("full queue cancelled active request")
	}
	q.Interrupt(false)
	q.Finish(next, false)
	if q.Next(t.Context()) != nil || len(q.Items) != 8 {
		t.Fatal("Esc did not hold")
	}
	q.Interrupt(true)
	if len(q.Items) != 0 {
		t.Fatal("Ctrl+X did not clear")
	}
	for _, s := range []string{"/queue", " #note", "!exit", "  "} {
		if q.Submit(s, false) == nil {
			t.Fatal(s)
		}
	}
	q.Restore("/run", []string{"!cmd", "normal"})
	if q.Next(t.Context()) != nil || !strings.HasPrefix(q.Items[0], "복구된 요청 검토") || q.Command("edit 2 /run") == nil {
		t.Fatal("replayed command")
	}
}
