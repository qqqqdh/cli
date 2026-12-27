package jscompat

import "testing"

func TestModernVT(t *testing.T) {
	for in, want := range map[string]string{
		"left\x1b]a b한\u009cright":             "leftright",
		"\x1b]title\x1b\\text\x1b[38:2:1:2:3m": "text",
		"\x1b]a\x07b\x1b]c\x07d":               "bd",
		"한글\nabc":                              "한글\nabc",
	} {
		if got := StripVT(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}
