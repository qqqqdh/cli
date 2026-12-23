// Package text mirrors the column and wrapping rules of the 2.0.22 guide.
package text

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// These ranges intentionally follow src/ui.js, including emoji presentation.
func columns(r rune) int {
	switch {
	case r < 32, r >= 0x7f && r < 0xa0, r >= 0x300 && r <= 0x36f, r == 0x200d, r >= 0xfe00 && r <= 0xfe0f:
		return 0
	case r >= 0x1100 && r <= 0x115f, r >= 0x2e80 && r <= 0xa4cf, r >= 0xac00 && r <= 0xd7a3,
		r >= 0xf900 && r <= 0xfaff, r >= 0xfe30 && r <= 0xfe4f, r >= 0xff00 && r <= 0xff60,
		r >= 0xffe0 && r <= 0xffe6, r >= 0x1f300 && r <= 0x1f64f, r >= 0x1f900 && r <= 0x1f9ff, r >= 0x20000 && r <= 0x3fffd:
		return 2
	}
	return 1
}

func Width(s string) int {
	n := 0
	for _, r := range jscompat.StripVT(s) {
		n += columns(r)
	}
	return n
}

// Fit returns plain text suitable for composing a terminal row.
func Fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = jscompat.StripVT(s)
	n, cut := 0, len(s)
	for i, r := range s {
		n += columns(r)
		if n >= width && cut == len(s) {
			cut = i
		}
		if n > width {
			return s[:cut] + "…"
		}
	}
	return s
}

func PadEnd(s string, width int) string { return s + strings.Repeat(" ", max(0, width-Width(s))) }

func CompactPath(path string, width int) string {
	if home, err := os.UserHomeDir(); err == nil && (path == home || strings.HasPrefix(path, home+string(filepath.Separator))) {
		path = "~" + path[len(home):]
	}
	if Width(path) <= width {
		return path
	}
	chars := []rune(path)
	tail, n := len(chars), 0
	for tail > 0 && n+columns(chars[tail-1]) <= width*65/100 {
		tail--
		n += columns(chars[tail])
	}
	return Fit(path, width-n) + string(chars[tail:])
}

func WrapWords(s string, width int) []string {
	width = max(8, width)
	var lines []string
	for line := range strings.SplitSeq(jscompat.StripVT(s), "\n") {
		if Width(line) <= width {
			lines = append(lines, line)
			continue
		}
		row := ""
		for _, word := range strings.FieldsFunc(line, jscompat.IsSpace) {
			if strings.TrimSpace(row) != "" {
				if Width(row)+1+Width(word) > width {
					lines = append(lines, row)
					row = "  "
				} else {
					row += " "
				}
			}
			space := width - Width(row)
			if Width(word) > space && strings.ContainsAny(word, "/\\") {
				row += CompactPath(word, space)
				continue
			}
			n := Width(row)
			for _, r := range word {
				if n+columns(r) > width {
					lines = append(lines, row)
					row = "  "
					n = 2
				}
				row += string(r)
				n += columns(r)
			}
		}
		lines = append(lines, row)
	}
	return lines
}
