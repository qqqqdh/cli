package provider

import (
	"context"
	"slices"
	"sync"
)

// slots limits how many Runs start provider processes at once (/lite).
// Waiting does not count toward a Run's timeout. A limit of 0 means no limit.
var slots struct {
	mu      sync.Mutex
	limit   int
	running int
	waiters []chan struct{}
}

// SetLimit sets the number of concurrent provider Runs. Raising or removing
// the limit starts waiting Runs at once.
func SetLimit(n int) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	slots.limit = max(n, 0)
	grantLocked()
}

// Load reports the limit and how many Runs are running and waiting.
func Load() (limit, running, waiting int) {
	slots.mu.Lock()
	defer slots.mu.Unlock()
	return slots.limit, slots.running, len(slots.waiters)
}

func grantLocked() {
	for len(slots.waiters) > 0 && (slots.limit == 0 || slots.running < slots.limit) {
		slots.running++
		close(slots.waiters[0])
		slots.waiters = slots.waiters[1:]
	}
}

func acquire(ctx context.Context) (func(), error) {
	release := sync.OnceFunc(func() {
		slots.mu.Lock()
		defer slots.mu.Unlock()
		slots.running--
		grantLocked()
	})
	slots.mu.Lock()
	if slots.limit == 0 || slots.running < slots.limit {
		slots.running++
		slots.mu.Unlock()
		return release, nil
	}
	ch := make(chan struct{})
	slots.waiters = append(slots.waiters, ch)
	slots.mu.Unlock()
	select {
	case <-ch:
		return release, nil
	case <-ctx.Done():
		slots.mu.Lock()
		if i := slices.Index(slots.waiters, ch); i >= 0 {
			slots.waiters = slices.Delete(slots.waiters, i, i+1)
			slots.mu.Unlock()
			return nil, context.Cause(ctx)
		}
		slots.mu.Unlock()
		release() // granted while cancelling: give the slot back
		return nil, context.Cause(ctx)
	}
}
