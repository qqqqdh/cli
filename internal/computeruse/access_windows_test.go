package computeruse

import "testing"

func TestTextTarget(t *testing.T) {
	// A missing window must never qualify a Document for replacement.
	for role, want := range map[int32]bool{50004: true, 50000: false, 50030: false, -1: false} {
		if got := (*object)(nil).textTarget(window{}, role); got != want {
			t.Errorf("role %d: got %t, want %t", role, got, want)
		}
	}
}
