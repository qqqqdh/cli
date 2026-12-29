package provider

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAgyColdStart(t *testing.T) {
	b := newBox(t)
	start := b.Start
	entered, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	defer unblock()
	var calls atomic.Int32
	b.Start = func(c Command) (Process, error) {
		if calls.Add(1) == 1 {
			close(entered)
		}
		<-release
		return start(c)
	}
	probe := func(ctx context.Context) error { _, err := b.launcher(ctx, "antigravity", Model, ""); return err }
	done := make(chan error, 8)
	go func() { done <- probe(t.Context()) }()
	select {
	case <-entered:
	case e := <-done:
		t.Fatal(e)
	case <-time.After(30 * time.Second):
		t.Fatal("no probe")
	}
	for range 7 {
		go func() { done <- probe(t.Context()) }()
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(probe(ctx), context.Canceled) {
		t.Fatal("cancelled waiter")
	}
	unblock()
	for range 8 {
		if e := <-done; e != nil {
			t.Fatal(e)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("started %d probes", calls.Load())
	}
}
func TestAgyFailedProbeNotCached(t *testing.T) {
	b := newBox(t)
	b.env = []string{"FAKE_HELP=--bad"}
	if _, err := b.launcher(t.Context(), "antigravity", Model, ""); err == nil {
		t.Fatal("missing flags accepted")
	}
	b.env = nil
	if _, err := b.launcher(t.Context(), "antigravity", Model, ""); err != nil {
		t.Fatal(err)
	}
}
