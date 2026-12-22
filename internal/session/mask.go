package session

import (
	"regexp"
	"strings"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Patterns marked fold run on ASCII-lowercased text: JavaScript's /i does not fold
// letters such as U+017F into ASCII, while Go's (?i) does. Offsets stay the same.
var (
	keyBlock = regexp.MustCompile(`-----begin ([a-z0-9 ]*private key)-----`)
	secrets  = []struct {
		re     *regexp.Regexp
		fold   bool
		prefix bool // keep the first group
		min    int  // UTF-16 length of the second group
		suffix string
	}{
		{re: regexp.MustCompile(`\b(?:eyJ[\w-]+\.[\w-]+\.[\w-]+|xox[baprs]-[\w-]+)\b`)},
		{re: regexp.MustCompile(`(\b[\w+.-]+://)[^/@` + jscompat.Space + `]+@`), fold: true, prefix: true, suffix: "@"},
		{re: regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|AKIA[A-Z0-9]{16})\b`)},
		{re: regexp.MustCompile(`(\bbearer[` + jscompat.Space + `]+)[a-z0-9._~+/=-]{8,}`), fold: true, prefix: true},
		{re: regexp.MustCompile(`(\b(?:[\w-]*api[_-]?key|password|[\w-]*token|client_secret)["']?[` + jscompat.Space + `]*[:=][` + jscompat.Space + `]*["']?)([^"',;}{` + jscompat.Space + `]+)`), fold: true, prefix: true, min: 6},
	}
)

// Mask removes credentials the way mask in src/guard.js does.
func Mask(text string) string {
	text = maskKeys(text)
	for _, s := range secrets {
		in := text
		if s.fold {
			in = jscompat.LowerASCII(text)
		}
		var b strings.Builder
		last := 0
		for _, m := range s.re.FindAllStringSubmatchIndex(in, -1) {
			if s.min > 0 && jscompat.Len(text[m[4]:m[5]]) < s.min {
				continue
			}
			b.WriteString(text[last:m[0]])
			if s.prefix {
				b.WriteString(text[m[2]:m[3]])
			}
			b.WriteString("[REDACTED]" + s.suffix)
			last = m[1]
		}
		text = b.String() + text[last:]
	}
	return text
}

// maskKeys drops a private key up to its matching end line, or the rest of the text.
func maskKeys(text string) string {
	low := jscompat.LowerASCII(text)
	var b strings.Builder
	for {
		m := keyBlock.FindStringSubmatchIndex(low)
		if m == nil {
			return b.String() + text
		}
		b.WriteString(text[:m[0]] + "[PRIVATE KEY REMOVED]")
		end := "-----end " + low[m[2]:m[3]] + "-----"
		i := strings.Index(low[m[1]:], end)
		if i < 0 {
			return b.String()
		}
		at := m[1] + i + len(end)
		text, low = text[at:], low[at:]
	}
}
