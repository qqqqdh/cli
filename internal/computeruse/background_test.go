package computeruse

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestBackgroundGuard(t *testing.T) {
	if err := BindBackground(context.Background(), "none"); err != nil {
		t.Fatal(err)
	}
	ctx := BackgroundPlan(context.Background())
	s := background(ctx)
	s.windows = map[string]uintptr{"initial": 101, "refresh": 101, "other": 202}
	if BindBackground(ctx, "missing") == nil || BindBackground(ctx, "initial") != nil || BindBackground(ctx, "refresh") != nil || BindBackground(ctx, "other") == nil {
		t.Fatal("binding")
	}
	if s.check(202) != nil || s.check(0) != nil {
		t.Fatal("unrelated change")
	}
	BackgroundPhase(ctx, "1. inspect")
	BackgroundPhase(ctx, "1. invoke")
	first := s.check(101)
	if first == nil || !strings.Contains(first.Error(), "직전 1. inspect · 현재 1. invoke") || BackgroundPhase(ctx, "2. windows") != first || s.check(101) != first {
		t.Fatal(first)
	}
	if !errors.Is(s.check(101), errActive) || !errors.Is(s.check(202), errActive) || !errors.Is(BindBackground(ctx, "refresh"), errActive) {
		t.Fatal("lost transient activation")
	}
	if background(BackgroundPlan(ctx)).check(101) != nil {
		t.Fatal("cross plan state")
	}
}
