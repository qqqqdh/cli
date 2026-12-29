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

// Fixed results, so they hold whichever Node version is installed.
func TestStripVT(t *testing.T) {
	for in, want := range map[string]string{
		"":                    "",
		"한글 😀\n":              "한글 😀\n",
		"\x1b[1;31m빨강\x1b[0m": "빨강",
		"\u009b31m빨강":         "빨강",
		"\x1b[38:5:196m빨강":    "빨강",
		"\x1b]0;창 제목\x07본문":   "본문",
		"\x1b]0;a\nb\x1b\\본문": "본문",
		"\x1b]8;;http://a.b/?c=d\u009c링크\x1b]8;;\x07.": "링크.",
		// Only an OSC sequence reaches for the terminator.
		"\x1b[\x1b\\본문": "\x1b[\x1b\\본문",
		// Without a terminator the text stays.
		"\x1b] 제목": "\x1b] 제목",
	} {
		if got := StripVT(in); got != want {
			t.Errorf("%q\n got %q\nwant %q", in, got, want)
		}
	}
}
