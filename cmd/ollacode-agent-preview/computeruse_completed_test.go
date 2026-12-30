package main

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestCompletedDesktop(t *testing.T) {
	m, other := &chat{}, &chat{}
	plan := desktopPlan{Window: "Demo", Actions: []map[string]any{
		{"action": "set", "control": "City", "text": "서울"},
		{"action": "invoke", "control": "Search"},
	}}
	ctx := t.Context()

	m.recordDesktopRun(ctx, plan, false, len(plan.Actions), nil)
	got, ok := m.lastCompletedDesktop()
	if !ok || !reflect.DeepEqual(got, plan) {
		t.Fatal(got, ok)
	}
	got.Actions[0]["text"] = "changed"
	plan.Actions[1]["control"] = "changed"
	if again, _ := m.lastCompletedDesktop(); again.Actions[0]["text"] != "서울" || again.Actions[1]["control"] != "Search" {
		t.Fatal("stored plan shares maps with callers", again)
	}
	plan.Actions[1]["control"] = "Search"
	if _, ok := other.lastCompletedDesktop(); ok {
		t.Fatal("another chat read the plan")
	}

	// Anything short of every step sent keeps the previous success.
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	partial := desktopPlan{Window: "Demo", Actions: []map[string]any{{"action": "invoke", "control": "Next"}}}
	for _, c := range []struct {
		ctx      context.Context
		physical bool
		n        int
		err      error
	}{
		{ctx, false, 0, nil},
		{ctx, false, 1, errors.New("stopped")},
		{ctx, true, 1, nil},
		{canceled, false, 1, nil},
	} {
		m.recordDesktopRun(c.ctx, partial, c.physical, c.n, c.err)
		if got, _ := m.lastCompletedDesktop(); got.Window != "Demo" || len(got.Actions) != 2 {
			t.Fatal("recorded an incomplete run", c, got)
		}
	}

	// A risky success is not kept and also hides the older one.
	risky := desktopPlan{Window: "Demo", Actions: []map[string]any{{"action": "set", "control": "비밀번호", "text": "x"}}}
	m.recordDesktopRun(ctx, risky, false, 1, nil)
	if got, ok := m.lastCompletedDesktop(); ok {
		t.Fatal("risky or stale plan returned", got)
	}

	m.recordDesktopRun(ctx, plan, false, 2, nil)
	lastDesktop.Lock()
	lastDesktop.entry.until = time.Now().Add(-time.Second)
	lastDesktop.Unlock()
	if _, ok := m.lastCompletedDesktop(); ok {
		t.Fatal("expired plan returned")
	}
}
