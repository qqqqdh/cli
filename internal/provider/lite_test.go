package provider

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestLiteSlots(t *testing.T) {
	t.Cleanup(func() { SetLimit(0) })
	SetLimit(1)
	var active, peak atomic.Int32
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			free, err := acquire(t.Context())
			if err != nil {
				t.Error(err)
				return
			}
			n := active.Add(1)
			for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
			}
			time.Sleep(20 * time.Millisecond)
			active.Add(-1)
			free()
			free() // a second release must not free another slot
		})
	}
	wg.Wait()
	if peak.Load() != 1 {
		t.Fatal("concurrent", peak.Load())
	}
	if limit, running, waiting := Load(); limit != 1 || running != 0 || waiting != 0 {
		t.Fatal(limit, running, waiting)
	}

	// A cancelled waiter leaves the queue; removing the limit starts the rest.
	hold, _ := acquire(t.Context())
	ctx, cancel := context.WithCancel(t.Context())
	gone := make(chan error, 1)
	go func() { _, err := acquire(ctx); gone <- err }()
	waitFor(t, func() bool { _, _, w := Load(); return w == 1 })
	cancel()
	if err := <-gone; err == nil {
		t.Fatal("cancelled waiter got a slot")
	}
	started := make(chan func(), 1)
	go func() { free, _ := acquire(t.Context()); started <- free }()
	waitFor(t, func() bool { _, _, w := Load(); return w == 1 })
	SetLimit(0)
	select {
	case free := <-started:
		free()
	case <-time.After(5 * time.Second):
		t.Fatal("waiter not released by SetLimit(0)")
	}
	hold()
	if _, running, waiting := Load(); running != 0 || waiting != 0 {
		t.Fatal(running, waiting)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Real Runs with the fake CLI: count provider processes alive at once.
func TestLiteRuns(t *testing.T) {
	t.Cleanup(func() { SetLimit(0) })
	measure := func(limit int) (int32, time.Duration) {
		SetLimit(limit)
		b := newBox(t)
		start := b.Start
		var active, peak atomic.Int32
		b.Start = func(c Command) (Process, error) {
			n := active.Add(1)
			for p := peak.Load(); n > p && !peak.CompareAndSwap(p, n); p = peak.Load() {
			}
			time.Sleep(150 * time.Millisecond) // keep the process slot busy
			p, err := start(c)
			if err != nil {
				active.Add(-1)
				return nil, err
			}
			return &tracked{p, func() { active.Add(-1) }}, nil
		}
		began := time.Now()
		var wg sync.WaitGroup
		for _, p := range []string{"codex", "claude", "codex"} {
			wg.Go(func() { _, _ = b.Run(t.Context(), p, Request{Prompt: "hi", Dir: b.home}) })
		}
		wg.Wait()
		return peak.Load(), time.Since(began)
	}
	freePeak, freeTime := measure(0)
	litePeak, liteTime := measure(1)
	t.Logf("processes at once: default %d in %v, lite %d in %v", freePeak, freeTime.Round(time.Millisecond), litePeak, liteTime.Round(time.Millisecond))
	if litePeak != 1 || freePeak < 2 {
		t.Fatal(freePeak, litePeak)
	}
}
