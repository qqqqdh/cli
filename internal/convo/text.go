// Package convo prepares a conversation for a model: size estimates, summaries of old
// turns and long results, tool call checks and the queue of waiting requests. It ports
// context.js, economy.js, routing.js, toolCalls.js and pending.js of 2.0.22.
package convo

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// units is a JavaScript string. Cutting it can split a surrogate pair; the half becomes
// U+FFFD, which is also what a server reads from the text JavaScript sends.
type units []uint16

func toUnits(s string) units     { return utf16.Encode([]rune(s)) }
func (u units) String() string   { return string(utf16.Decode(u)) }
func isBreak(c uint16) bool      { return c == '\n' || c == '\r' || c == 0x2028 || c == 0x2029 }
func (u units) from(n int) units { return u[clamp(n, len(u)):] }

// clamp maps an index the way String.prototype.slice does.
func clamp(i, n int) int {
	if i < 0 {
		return max(0, n+i)
	}
	return min(i, n)
}

func (u units) slice(from, to int) units {
	from, to = clamp(from, len(u)), clamp(to, len(u))
	return u[from:max(from, to)]
}

// tokens is a rough size: a third of the UTF-8 length.
func tokens(s string) int { return (len(s) + 2) / 3 }

var notable = regexp.MustCompile(`error|failed|exception|warning|오류|실패|경고`)

// Excerpt keeps both ends and the diagnostic lines between them.
func Excerpt(text string, limit int) string {
	if len(text) <= limit { // the UTF-16 length is never longer
		return text
	}
	u := toUnits(text)
	if len(u) <= limit {
		return text
	}
	part := (limit - 6) / 3
	if part < 1 {
		return u.slice(0, limit).String()
	}
	body := u[part : len(u)-part]
	var hits []string
	used := 0
	for rest := body; len(rest) > 0 && used < part; {
		end := slices.IndexFunc(rest, isBreak)
		line := rest
		if end < 0 {
			rest = nil
		} else {
			line, rest = rest[:end], rest[end+1:]
		}
		if notable.MatchString(jscompat.LowerASCII(line.String())) {
			line = line.slice(0, part-used)
			hits = append(hits, line.String())
			used += len(line) + 1
		}
	}
	middle := strings.Join(hits, "\n")
	if len(hits) == 0 {
		at := (len(body) - part) / 2
		middle = body.slice(at, at+part).String()
	}
	return u[:part].String() + "\n…\n" + middle + "\n…\n" + u[len(u)-part:].String()
}

var severe = regexp.MustCompile(`\b(?:fatal|error|exception|failed|panic|exit (?:code |status )?[1-9][0-9]*)\b|오류|실패`)

// KeepDiagnostics adds the first and last error line of source when a summary omits them.
func KeepDiagnostics(summary, source string, limit int) string {
	first, last := "", ""
	for line := range strings.SplitSeq(source, "\n") {
		m := severe.FindStringIndex(jscompat.LowerASCII(line))
		if m == nil {
			continue
		}
		u := toUnits(line)
		start := max(0, len(toUnits(line[:m[0]]))-limit/4)
		last = jscompat.Trim(u.slice(start, start+limit).String())
		if first == "" {
			first = last
		}
	}
	var lines []string
	for _, line := range []string{first, last} {
		if line != "" && !strings.Contains(summary, line) && !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return summary
	}
	for i, line := range lines {
		lines[i] = toUnits(line).slice(0, limit/len(lines)).String()
	}
	return summary + "\n[원문 진단]\n" + strings.Join(lines, "\n")
}
