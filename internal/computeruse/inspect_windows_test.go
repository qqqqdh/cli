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

func TestDesktopActionRoles(t *testing.T) {
	for role := range roles {
		want := role == 50000 || role == 50011 || role == 50005 || role == 50004 || role == 50030
		if actionRole(role) != want {
			t.Fatal(role)
		}
	}
}
