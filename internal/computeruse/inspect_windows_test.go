package computeruse

import (
	"context"
	"testing"
	"time"
)

func TestDesktopInspectTimeoutUnlock(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	_, err := Run(ctx, Request{Action: "inspect", Window: "w0000000000000000"})
	if err == nil || len(busy) != 0 {
		t.Fatalf("inspect err=%v busy=%d", err, len(busy))
	}
}
