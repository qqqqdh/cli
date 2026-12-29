package computeruse

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

// Read only the current HWND. Do not activate, identify or send input to it.
func TestBackgroundActiveHandle(t *testing.T) {
	if os.Getenv("OC_CHECK_FOREGROUND") != "1" {
		t.Skip()
	}
	h, _, _ := foreground.Call()
	if h == 0 {
		t.Skip("no foreground")
	}
	parent := BackgroundPlan(context.Background())
	s := background(parent)
	s.windows = map[string]uintptr{"fixture": h}
	if err := BindBackground(parent, "fixture"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := WatchPlan(parent)
	defer cancel()
	for range 100 {
		time.Sleep(5 * time.Millisecond)
		if errors.Is(s.check(0), errActive) {
			if !errors.Is(check(ctx), errActive) {
				t.Fatal("activation not enforced")
			}
			return
		}
	}
	t.Fatal("activation not observed")
}
