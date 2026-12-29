package computeruse

import (
	"context"
	"errors"
	"sync"
)

type backgroundKey struct{}
type backgroundState struct {
	mu        sync.Mutex
	windows   map[string]uintptr
	target    uintptr
	activated bool
}

var errActive = errors.New("대상 창이 전경으로 전환되어 중단했습니다. 이미 전송된 작업은 결과를 확인하세요")

// BackgroundPlan scopes a watch to one plan. Never expose HWNDs to a tool.
func BackgroundPlan(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundKey{}, &backgroundState{})
}

func background(ctx context.Context) *backgroundState {
	state, _ := ctx.Value(backgroundKey{}).(*backgroundState)
	return state
}

// BindBackground runs before the read-only inspect subprocess starts.
func BindBackground(ctx context.Context, token string) error {
	s := background(ctx)
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	h := s.windows[token]
	if h == 0 || s.target != 0 && s.target != h {
		return stale
	}
	s.target = h
	if s.activated {
		return errActive
	}
	return nil
}

func (s *backgroundState) check(active uintptr) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.target != 0 && s.target == active {
		s.activated = true
	}
	if s.activated {
		return errActive
	}
	return nil
}
