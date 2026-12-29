package main

import "testing"

func TestVerdicts(t *testing.T) {
	for _, id := range ids {
		if _, err := reproduced(id, nil); err == nil {
			t.Errorf("%s accepted missing evidence", id)
		}
	}
	for _, tc := range []struct {
		ms         float64
		alive, bad bool
	}{{6000, false, false}, {6001, false, true}, {3000, true, true}} {
		bad, err := reproduced("QA-09", map[string]any{"actualReturnMs": tc.ms, "grandchildAliveAfterReturn": tc.alive})
		if err != nil || bad != tc.bad {
			t.Fatal(tc, bad, err)
		}
	}
}
