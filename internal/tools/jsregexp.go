package tools

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dlclark/regexp2"
	"github.com/dlclark/regexp2/syntax"
)

// The grep tool promises JavaScript regular expressions. Go's own engine has no
// lookaround or backreferences, so patterns run on regexp2 after the spots where
// JavaScript (without the u flag) and .NET syntax differ have been rewritten.
const (
	jsSpace    = `\t\n\v\f\r \u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\ufeff`
	jsNotSpace = `\x00-\x08\x0e-\x1f!-\u009f\u00a1-\u167f\u1681-\u1fff\u200b-\u2027\u202a-\u202e\u2030-\u205e\u2060-\u2fff\u3001-\ufefe\uff00-` + "\U0010ffff"
)

var (
	quantifier = regexp.MustCompile(`^\{\d+(,\d*)?\}`)
	groupHead  = regexp.MustCompile(`^\(\?(:|=|!|<=|<!|<[\p{L}_$][\p{L}\p{N}_$]*>|-?i:)`)
	backref    = regexp.MustCompile(`^[1-9]\d*`)
	octal      = regexp.MustCompile(`^(?:[0-3][0-7]{0,2}|[4-7][0-7]?)`)
	hex2       = regexp.MustCompile(`^[0-9A-Fa-f]{2}`)
	hex4       = regexp.MustCompile(`^[0-9A-Fa-f]{4}`)
)

type matcher func(line string) (bool, error)

func compileJS(pattern string, ignoreCase bool) (matcher, error) {
	flags, opt := "", regexp2.RegexOptions(regexp2.ECMAScript)
	if ignoreCase {
		flags, opt = "i", opt|regexp2.IgnoreCase
	} else if !strings.ContainsAny(pattern, `\^$.|?*+()[]{}`) {
		return func(line string) (bool, error) { return strings.Contains(line, pattern), nil }, nil
	}
	fail := func(why string) error {
		return fmt.Errorf("Invalid regular expression: /%s/%s: %s", pattern, flags, why)
	}
	src, why := translate(pattern)
	if why != "" {
		return nil, fail(why)
	}
	re, err := regexp2.Compile(src, opt)
	if err != nil {
		return nil, fail(jsReason(err))
	}
	re.MatchTimeout = 5 * time.Second
	return func(line string) (bool, error) {
		ok, err := re.MatchString(line)
		if err != nil {
			return false, errors.New("정규식 검사 시간 초과 · 패턴을 단순하게 바꾸세요.")
		}
		return ok, nil
	}, nil
}

// jsReason uses V8's wording where the cause is the same.
func jsReason(err error) string {
	var pe *syntax.Error
	if errors.As(err, &pe) {
		switch pe.Code {
		case syntax.ErrMissingParen:
			return "Unterminated group"
		case syntax.ErrUnexpectedParen:
			return "Unmatched ')'"
		case syntax.ErrUnterminatedBracket:
			return "Unterminated character class"
		case syntax.ErrMissingRepeatArgument, syntax.ErrInvalidRepeatOp:
			return "Nothing to repeat"
		case syntax.ErrReversedCharRange:
			return "Range out of order in character class"
		case syntax.ErrInvalidRepeatSize:
			return "numbers out of order in {} quantifier"
		}
	}
	return err.Error()
}

func literal(r rune) string {
	if strings.ContainsRune(`\^$.|?*+()[]{}-#`, r) {
		return `\` + string(r)
	}
	return string(r)
}

func translate(p string) (out, why string) {
	groups, named := countGroups(p)
	var b strings.Builder
	inClass, afterSet := false, false // afterSet: the previous class atom was \w and the like
	const (
		none = iota // nothing before a quantifier, or something that cannot take one
		atom
		behind
	)
	last := none
	var open []int // what each open group becomes once it is closed
	for i := 0; i < len(p); {
		rest := p[i:]
		r := []rune(rest[:min(len(rest), 4)])[0]
		if r == '\\' {
			n, s, set, err := escape(rest[1:], inClass, groups, named)
			if err != "" {
				return "", err
			}
			b.WriteString(s)
			afterSet = set
			if !inClass {
				last = atom
				if n == 1 && (rest[1] == 'b' || rest[1] == 'B') {
					last = none
				}
			}
			i += 1 + n
			continue
		}
		width := len(string(r))
		if inClass {
			switch {
			case r == ']':
				inClass, last = false, atom
				b.WriteByte(']')
			case r == '-' && !afterSet && !(len(rest) > 2 && rest[1] == '\\' && strings.IndexByte("dDwWsS", rest[2]) >= 0):
				b.WriteByte('-')
			default:
				b.WriteString(literal(r))
			}
			afterSet = false
			i += width
			continue
		}
		quantified := ""
		switch r {
		case '*', '+', '?':
			quantified = rest[:1]
		case '{':
			quantified = quantifier.FindString(rest)
		}
		if quantified != "" {
			switch last {
			case none:
				return "", "Nothing to repeat"
			case behind:
				return "", "Invalid quantifier"
			}
			if strings.HasPrefix(rest[len(quantified):], "?") {
				quantified += "?"
			}
			b.WriteString(quantified)
			last = none
			i += len(quantified)
			continue
		}
		last = atom
		switch r {
		case '[':
			switch {
			case strings.HasPrefix(rest, "[]"):
				b.WriteString("(?!)")
				width = 2
			case strings.HasPrefix(rest, "[^]"):
				b.WriteString("[\x00-\U0010ffff]")
				width = 3
			case strings.HasPrefix(rest, "[^"):
				b.WriteString("[^")
				width, inClass = 2, true
			default:
				b.WriteByte('[')
				inClass = true
			}
			afterSet = false
		case '.':
			b.WriteString(`[^\n\r\u2028\u2029]`)
		case '(':
			closed := atom
			if strings.HasPrefix(rest, "(?") {
				head := groupHead.FindString(rest)
				if head == "" {
					return "", "Invalid group"
				}
				b.WriteString(head)
				width = len(head)
				if head == "(?<=" || head == "(?<!" {
					closed = behind
				}
			} else {
				b.WriteByte('(')
			}
			open, last = append(open, closed), none
		case ')':
			if len(open) == 0 {
				return "", "Unmatched ')'"
			}
			last, open = open[len(open)-1], open[:len(open)-1]
			b.WriteByte(')')
		case '^', '$', '|':
			last = none
			b.WriteRune(r)
		case '{', '}', ']':
			b.WriteString(literal(r))
		default:
			b.WriteRune(r)
		}
		i += width
	}
	if inClass {
		return "", "Unterminated character class"
	}
	if len(open) > 0 {
		return "", "Unterminated group"
	}
	return b.String(), ""
}

// escape translates what follows a backslash and reports how many bytes it used.
func escape(s string, inClass bool, groups int, named bool) (n int, out string, set bool, why string) {
	if s == "" {
		return 0, "", false, `\ at end of pattern`
	}
	code := func(n int, v uint64) (int, string, bool, string) { return n, fmt.Sprintf(`\u%04x`, v), false, "" }
	switch c := s[0]; c {
	case 'd', 'D', 'w', 'W':
		return 1, `\` + s[:1], true, ""
	case 's', 'S':
		body := jsSpace
		if c == 'S' {
			body = jsNotSpace
		}
		if !inClass {
			body = "[" + body + "]"
		}
		return 1, body, true, ""
	case 'b':
		if inClass {
			return code(1, 8)
		}
		// regexp2 counts every Unicode letter as part of a word; JavaScript only ASCII.
		return 1, `(?:(?<=\w)(?!\w)|(?<!\w)(?=\w))`, false, ""
	case 'B':
		if !inClass {
			return 1, `(?:(?<=\w)(?=\w)|(?<!\w)(?!\w))`, false, ""
		}
	case 't', 'n', 'v', 'f', 'r':
		return 1, `\` + s[:1], false, ""
	case 'x':
		if h := hex2.FindString(s[1:]); h != "" {
			v, _ := strconv.ParseUint(h, 16, 32)
			return code(3, v)
		}
	case 'u':
		if h := hex4.FindString(s[1:]); h != "" {
			v, _ := strconv.ParseUint(h, 16, 32)
			if v >= 0xd800 && v < 0xdc00 && strings.HasPrefix(s[5:], `\u`) {
				if l, err := strconv.ParseUint(hex4.FindString(s[7:]), 16, 32); err == nil && l >= 0xdc00 && l < 0xe000 {
					return 11, literal(rune(0x10000 + (v-0xd800)<<10 + l - 0xdc00)), false, ""
				}
			}
			return code(5, v)
		}
	case 'c':
		if len(s) > 1 && (s[1]|0x20) >= 'a' && (s[1]|0x20) <= 'z' {
			return code(2, uint64(s[1]&31))
		}
		return 0, `\\`, false, ""
	case 'k':
		if named && !inClass {
			if end := strings.IndexByte(s, '>'); strings.HasPrefix(s, "k<") && end > 0 {
				return end + 1, `\` + s[:end+1], false, ""
			}
			return 0, "", false, "Invalid named reference"
		}
	}
	if d := backref.FindString(s); d != "" && !inClass {
		if v, err := strconv.Atoi(d); err == nil && v <= groups {
			return len(d), `(?:\` + d + `)`, false, ""
		}
	}
	if o := octal.FindString(s); o != "" {
		v, _ := strconv.ParseUint(o, 8, 32)
		return code(len(o), v)
	}
	r := []rune(s)[0]
	return len(string(r)), literal(r), false, ""
}

func countGroups(p string) (n int, named bool) {
	inClass := false
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\\':
			i++
		case '[':
			inClass = true
		case ']':
			inClass = false
		case '(':
			if inClass {
				continue
			}
			rest := p[i:]
			isName := strings.HasPrefix(rest, "(?<") && !strings.HasPrefix(rest, "(?<=") && !strings.HasPrefix(rest, "(?<!")
			if !strings.HasPrefix(rest, "(?") || isName {
				n++
			}
			named = named || isName
		}
	}
	return
}
