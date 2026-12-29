package computeruse

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

type backgroundKey struct{}
type backgroundState struct {
	mu              sync.Mutex
	windows         map[string]uintptr
	target          uintptr
	phase, previous string
	activation      error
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
	return s.activation
}

// BackgroundPhase records fixed operation names only, never window or field contents.
func BackgroundPhase(ctx context.Context, phase string) error {
	s := background(ctx)
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activation == nil {
		s.previous, s.phase = s.phase, phase
	}
	return s.activation
}

func (s *backgroundState) check(active uintptr) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activation == nil && s.target != 0 && s.target == active {
		s.activation = fmt.Errorf("%w (감지 %s · 직전 %s · 현재 %s)", errActive, time.Now().UTC().Format(time.RFC3339Nano), s.previous, s.phase)
	}
	return s.activation
}
