package main

import (
	"context"
	"sync"
	"time"
	"weak"
)

// The last background plan whose every step was sent. Memory only and owned by
// one chat, so /macro can store it as a template only when the user asks.
type completedDesktop struct {
	owner weak.Pointer[chat]
	until time.Time
	plan  desktopPlan
}

var lastDesktop struct {
	sync.Mutex
	entry completedDesktop
}

// recordDesktopRun keeps a copy after a full background run. Partial, failed,
// canceled and physical runs keep the previous entry. A risky run clears it so
// an older plan is never offered as the one just performed.
func (m *chat) recordDesktopRun(ctx context.Context, p desktopPlan, physical bool, sent int, err error) {
	if physical || err != nil || sent != len(p.Actions) || len(p.Actions) == 0 || ctx.Err() != nil {
		return
	}
	entry := completedDesktop{weak.Make(m), time.Now().Add(10 * time.Minute), copyDesktopPlan(p)}
	if riskyDesktop.MatchString(p.Window) {
		entry = completedDesktop{}
	}
	for _, a := range p.Actions {
		if label, _ := a["control"].(string); riskyDesktop.MatchString(label) {
			entry = completedDesktop{}
		}
	}
	lastDesktop.Lock()
	lastDesktop.entry = entry
	lastDesktop.Unlock()
}

// lastCompletedDesktop returns a copy of this chat's last full background run
// within ten minutes. Values are as sent. The caller must confirm before saving.
func (m *chat) lastCompletedDesktop() (desktopPlan, bool) {
	lastDesktop.Lock()
	e := lastDesktop.entry
	lastDesktop.Unlock()
	if e.owner.Value() != m || time.Now().After(e.until) {
		return desktopPlan{}, false
	}
	return copyDesktopPlan(e.plan), true
}

func copyDesktopPlan(p desktopPlan) desktopPlan {
	out := desktopPlan{Window: p.Window}
	for _, a := range p.Actions {
		step := make(map[string]any, len(a))
		for k, v := range a {
			step[k] = v
		}
		out.Actions = append(out.Actions, step)
	}
	return out
}
