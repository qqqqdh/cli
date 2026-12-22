package tools

import (
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/dlclark/regexp2"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// This follows the minimatch options that Node's fs.glob uses. The glob tool refuses
// "..", ":" and absolute patterns and turns backslashes into slashes, so escapes,
// numeric braces and drive letters cannot occur here.

// globPart is one path segment: **, a plain name or a pattern.
type globPart struct {
	raw      string
	globstar bool
	name     *string
	match    func(string) bool
}

func (p *globPart) test(s string) bool {
	switch {
	case p == nil:
		return false
	case p.globstar:
		return true
	case p.name != nil:
		return *p.name == s
	}
	return p.match(s)
}

func parseGlobs(pattern string) ([][]*globPart, error) {
	if pattern == "" {
		return nil, nil
	}
	var sets [][]string
	seen := map[string]bool{}
	for _, s := range expandBraces(strings.ReplaceAll(pattern, `\`, "/"), true) {
		if !seen[s] {
			seen[s] = true
			parts := slashes.Split(s, -1)
			// Braces such as {.,x}. or {,a}/** could still build a path outside the folder.
			// 2.0.22 then searches the parent or the whole drive.
			if !slices.Contains(parts, "..") && (parts[0] != "" || len(parts) == 1) {
				sets = append(sets, tidy(parts))
			}
		}
	}
	for i := range sets {
		for j := i + 1; j < len(sets); j++ {
			if m := mergeParts(sets[i], sets[j]); m != nil {
				sets[i], sets[j] = nil, m
				break
			}
		}
	}
	var out [][]*globPart
	for _, set := range sets {
		if len(set) == 0 {
			continue
		}
		parts := make([]*globPart, len(set))
		for i, raw := range set {
			p, err := parsePart(raw)
			if err != nil {
				return nil, err
			}
			parts[i] = p
		}
		out = append(out, parts)
	}
	return out, nil
}

var slashes = regexp.MustCompile(`/+`)

// tidy drops repeated ** and the "." and empty segments in the middle.
func tidy(in []string) []string {
	var out []string
	for i, p := range in {
		if p == "**" && len(out) > 0 && out[len(out)-1] == "**" || i > 0 && i < len(in)-1 && (p == "." || p == "") {
			continue
		}
		out = append(out, p)
	}
	if len(out) == 2 && out[0] == "." && (out[1] == "." || out[1] == "") {
		out = out[:1]
	}
	return out
}

func mergeParts(a, b []string) []string {
	var out []string
	ai, bi, which := 0, 0, ""
	for ai < len(a) && bi < len(b) {
		x, y := a[ai], b[bi]
		switch {
		case x == y:
			out = append(out, x)
			ai++
			bi++
		case x == "**" && ai+1 < len(a) && y == a[ai+1]:
			out = append(out, x)
			ai++
		case y == "**" && bi+1 < len(b) && x == b[bi+1]:
			out = append(out, y)
			bi++
		case x == "*" && y != "" && y[0] != '.' && y != "**" && which != "b":
			which = "a"
			out = append(out, x)
			ai++
			bi++
		case y == "*" && x != "" && x[0] != '.' && x != "**" && which != "a":
			which = "b"
			out = append(out, y)
			ai++
			bi++
		default:
			return nil
		}
	}
	if len(a) != len(b) {
		return nil
	}
	return out
}

const maxExpansions = 100000

func balanced(s string) (pre, body, post string, ok bool) {
	open := strings.IndexByte(s, '{')
	for open >= 0 {
		depth := 0
		for i := open; i < len(s); i++ {
			switch s[i] {
			case '{':
				depth++
			case '}':
				if depth--; depth == 0 {
					return s[:open], s[open+1 : i], s[i+1:], true
				}
			}
		}
		next := strings.IndexByte(s[open+1:], '{') // this one never closes
		if next < 0 {
			break
		}
		open += 1 + next
	}
	return "", "", "", false
}

func commaParts(s string) []string {
	var out []string
	depth, from := 0, 0
	for i := range len(s) {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[from:i])
				from = i + 1
			}
		}
	}
	return append(out, s[from:])
}

func expandBraces(s string, top bool) []string {
	pre, body, post, ok := balanced(s)
	if !ok || top && strings.HasPrefix(s, "{}") && !strings.Contains(s[2:], "{") {
		return []string{s}
	}
	tails := []string{""}
	if post != "" {
		tails = expandBraces(post, false)
	}
	var heads []string
	parts := commaParts(body)
	switch {
	case strings.HasSuffix(pre, "$"):
		heads = []string{"{" + body + "}"}
	case !strings.Contains(body, ","):
		return expandRest(pre+"{"+body+"}", tails)
	case len(parts) == 1: // {{a,b}}
		for _, x := range expandBraces(parts[0], false) {
			heads = append(heads, "{"+x+"}")
		}
	default:
		for _, x := range parts {
			heads = append(heads, expandBraces(x, false)...)
		}
	}
	var out []string
	for _, h := range heads {
		for _, t := range tails {
			if x := pre + h + t; len(out) < maxExpansions && (!top || x != "") {
				out = append(out, x)
			}
		}
	}
	return out
}

func expandRest(head string, tails []string) (out []string) {
	for _, t := range tails {
		out = append(out, head+t)
	}
	return
}

// A segment is a sequence of plain text and extglob groups such as !(a|b).
type globNode struct {
	text string
	kind byte
	alts [][]globNode
}

func parseNodes(s string, i int, group bool) (alts [][]globNode, end int, closed bool) {
	var seq []globNode
	from, class := i, -1 // class: where an open [ is; it hides ) and | even when it never closes
	flush := func(to int) {
		if to > from {
			seq = append(seq, globNode{text: s[from:to]})
		}
	}
	for i < len(s) {
		c := s[i]
		if class >= 0 {
			if c == ']' && i > class+1 && !(i == class+2 && (s[i-1] == '!' || s[i-1] == '^')) {
				class = -1
			}
			i++
			continue
		}
		if c == '[' {
			class = i
			i++
			continue
		}
		if strings.IndexByte("!?+*@", c) >= 0 && i+1 < len(s) && s[i+1] == '(' {
			inner, next, ok := parseNodes(s, i+2, true)
			if !ok { // never closed: the rest is ordinary text
				i = len(s)
				break
			}
			flush(i)
			seq = append(seq, globNode{kind: c, alts: inner})
			i, from = next, next
			continue
		}
		if group && (c == '|' || c == ')') {
			flush(i)
			alts, seq = append(alts, seq), nil
			from = i + 1
			if c == ')' {
				return alts, i + 1, true
			}
		}
		i++
	}
	flush(i)
	return append(alts, seq), i, !group
}

const (
	anyChar     = "[^/]"
	noDot       = `(?!\.)`
	noTraversal = `(?!(?:^|/)\.\.?(?:$|/))`
)

var (
	qmarks   = regexp.MustCompile(`^\?+([^+@!?*\[(]*)$`)
	onlyStar = regexp.MustCompile(`^\*+$`)
)

func parsePart(raw string) (*globPart, error) {
	p := &globPart{raw: raw, globstar: raw == "**"}
	if p.globstar {
		return p, nil
	}
	alts, _, _ := parseNodes(raw, 0, false)
	src, name, magic := renderSeq(alts[0], true, true, false, "")
	if !magic {
		p.name = &name
		return p, nil
	}
	nocase := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	if m := qmarks.FindStringSubmatch(raw); m != nil { // ? is one UTF-16 unit
		n, ext := jscompat.Len(raw), m[1]
		p.match = func(f string) bool {
			if nocase {
				return jscompat.Len(f) == n && f[0] != '.' && strings.HasSuffix(jscompat.Lower(f), jscompat.Lower(ext))
			}
			return jscompat.Len(f) == n && f[0] != '.' && strings.HasSuffix(f, ext)
		}
		return p, nil
	}
	opt := regexp2.RegexOptions(regexp2.None)
	if nocase {
		opt = regexp2.IgnoreCase
	}
	re, err := regexp2.Compile(`^`+src+`\z`, opt)
	if err != nil {
		return nil, err
	}
	p.match = func(f string) bool { ok, _ := re.MatchString(f); return ok }
	return p, nil
}

// renderSeq returns the regular expression, the unescaped text and whether a pattern
// is involved. tail is what follows the sequence, which a negated group has to see.
func renderSeq(seq []globNode, start, end, dot bool, tail string) (src, name string, magic bool) {
	for i := len(seq) - 1; i >= 0; i-- {
		n := seq[i]
		first := start
		for _, before := range seq[:i] {
			first = first && before.kind == '!'
		}
		if n.kind == 0 {
			s, text, m := renderText(n.text, start && end && len(seq) == 1)
			src, name, magic = s+src, text+name, magic || m
			continue
		}
		magic = true
		src = renderGroup(n, first, end && i == len(seq)-1, dot, src+tail) + src
	}
	if start && len(seq) > 0 && seq[0].kind == 0 && !(len(seq) == 1 && seq[0].text == ".") {
		open := func(i int) bool { return len(src) > i && src[i] == '[' }
		switch {
		case strings.HasPrefix(src, `\.`) && open(2), strings.HasPrefix(src, `\.\.`) && open(4):
			src = noTraversal + src
		case dot && open(0):
			src = noTraversal + src
		case !dot && open(0):
			src = noDot + src
		}
	}
	return
}

func renderGroup(n globNode, start, end, dot bool, tail string) string {
	join := func(dot bool, suffix string) string {
		var out []string
		for _, alt := range n.alts {
			s, _, _ := renderSeq(alt, start, end && len(n.alts) == 1, dot, tail)
			if s != "" || suffix != "" || !(start && end) {
				out = append(out, s+suffix)
			}
		}
		return strings.Join(out, "|")
	}
	guard := ""
	if start && !dot {
		guard = noDot
	}
	if n.kind == '!' {
		if len(n.alts) == 1 && len(n.alts[0]) == 0 {
			return guard + anyChar + "+?"
		}
		return "(?:(?!(?:" + join(dot, tail+`(?:$|/)`) + "))" + guard + anyChar + "*?)"
	}
	body := join(dot, "")
	switch n.kind {
	case '@':
		return "(?:" + body + ")"
	case '?':
		return "(?:" + body + ")?"
	}
	if loose := join(true, ""); loose != body { // only the first repetition may not start with a dot
		s := "(?:(?:" + body + ")(?:" + loose + ")*?)"
		if n.kind == '*' {
			s += "?"
		}
		return s
	}
	return "(?:" + body + ")" + string(n.kind)
}

func renderText(s string, whole bool) (src, name string, magic bool) {
	var b, plain strings.Builder
	for i := 0; i < len(s); {
		switch c := s[i]; c {
		case '*':
			for i < len(s) && s[i] == '*' {
				i++
			}
			b.WriteString(anyChar)
			if whole && onlyStar.MatchString(s) {
				b.WriteString("+?")
			} else {
				b.WriteString("*?")
			}
			magic = true
			continue
		case '?':
			b.WriteString(anyChar)
			magic = true
			i++
			continue
		case '[':
			if re, text, n, m := parseClass(s, i); n > 0 {
				b.WriteString(re)
				plain.WriteString(text)
				magic = magic || m
				i += n
				continue
			}
		}
		n := 1
		for i+n < len(s) && s[i+n]&0xc0 == 0x80 {
			n++
		}
		b.WriteString(regexp2.Escape(s[i : i+n]))
		plain.WriteString(s[i : i+n])
		i += n
	}
	return b.String(), plain.String(), magic
}

var posix = map[string]struct {
	set string
	neg bool
}{
	"[:alnum:]": {`\p{L}\p{Nl}\p{Nd}`, false}, "[:alpha:]": {`\p{L}\p{Nl}`, false}, "[:ascii:]": {`\x00-\x7f`, false},
	"[:blank:]": {`\p{Zs}\t`, false}, "[:cntrl:]": {`\p{Cc}`, false}, "[:digit:]": {`\p{Nd}`, false}, "[:graph:]": {`\p{Z}\p{C}`, true},
	"[:lower:]": {`\p{Ll}`, false}, "[:print:]": {`\p{C}`, false}, "[:punct:]": {`\p{P}`, false}, "[:space:]": {`\p{Z}\t\r\n\v\f`, false},
	"[:upper:]": {`\p{Lu}`, false}, "[:word:]": {`\p{L}\p{Nl}\p{Nd}\p{Pc}`, false}, "[:xdigit:]": {"A-Fa-f0-9", false},
}

// parseClass reads a [...] set at i. n is 0 when it is not one.
func parseClass(s string, at int) (src, text string, n int, magic bool) {
	const never = `(?!)`
	esc := func(r rune) string {
		if strings.ContainsRune(`[]\-^`, r) {
			return `\` + string(r)
		}
		return string(r)
	}
	in := []rune(s[at:])
	has := func(i int, want string) bool { return strings.HasPrefix(string(in[min(i, len(in)):]), want) }
	var ranges, negs []string
	single := rune(-1)
	negate, started, closed := false, false, false
	i, from := 1, rune(-1)
scan:
	for i < len(in) {
		c := in[i]
		if (c == '!' || c == '^') && i == 1 {
			negate = true
			i++
			continue
		}
		if c == ']' && started {
			i++
			closed = true
			break
		}
		started = true
		if c == '[' {
			for name, p := range posix {
				if !has(i, name) {
					continue
				}
				if from >= 0 {
					return never, "", len(s) - at, true
				}
				i += len(name)
				if p.neg {
					negs = append(negs, p.set)
				} else {
					ranges = append(ranges, p.set)
				}
				single = -1
				continue scan
			}
		}
		switch {
		case from >= 0:
			if c > from {
				ranges, single = append(ranges, esc(from)+"-"+esc(c)), -1
			} else if c == from {
				ranges, single = append(ranges, esc(c)), c
			}
			from = -1
			i++
		case has(i+1, "-]"):
			ranges, single = append(ranges, esc(c)+`\-`), -1
			i += 2
		case has(i+1, "-"):
			from = c
			i += 2
		default:
			ranges, single = append(ranges, esc(c)), c
			i++
		}
	}
	if !closed {
		return "", "", 0, false
	}
	n = len(string(in[:i]))
	if len(ranges)+len(negs) == 0 {
		return never, "", len(s) - at, true
	}
	if len(ranges) == 1 && len(negs) == 0 && single >= 0 && !negate {
		return regexp2.Escape(string(single)), string(single), n, false
	}
	not, opposite := "", "^"
	if negate {
		not, opposite = "^", ""
	}
	pos, neg := "["+not+strings.Join(ranges, "")+"]", "["+opposite+strings.Join(negs, "")+"]"
	switch {
	case len(negs) == 0:
		return pos, "", n, true
	case len(ranges) == 0:
		return neg, "", n, true
	}
	return "(" + pos + "|" + neg + ")", "", n, true
}
