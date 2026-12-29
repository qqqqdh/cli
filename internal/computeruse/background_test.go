package computeruse

import (
	"context"
	"errors"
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
	if !errors.Is(s.check(101), errActive) || !errors.Is(s.check(202), errActive) || !errors.Is(BindBackground(ctx, "refresh"), errActive) {
		t.Fatal("lost transient activation")
	}
	if background(BackgroundPlan(ctx)).check(101) != nil {
		t.Fatal("cross plan state")
	}
}
