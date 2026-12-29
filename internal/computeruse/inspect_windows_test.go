package computeruse

import (
	"context"
	"math"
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

func TestDesktopExcelState(t *testing.T) {
	if !(excelState{1, 100}).valid() || !(excelState{3, 400}).valid() || (excelState{0, 100}).valid() || (excelState{2, 9}).valid() || (excelState{4, 100}).valid() {
		t.Fatal("excel state bounds")
	}
}

func TestDesktopExcelVariant(t *testing.T) {
	if excelInteger(5, math.Float64bits(125)) != 125 || excelInteger(3, 2) != 2 || excelInteger(2, 3) != 3 {
		t.Fatal("numeric variant")
	}
	for _, n := range []float64{0, -1, 100.5, 401, math.NaN(), math.Inf(1)} {
		if excelInteger(5, math.Float64bits(n)) != 0 {
			t.Fatal(n)
		}
	}
}
