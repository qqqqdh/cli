package jscompat

import (
	"math/big"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf16"
)

// Space is the content of a character class equal to JavaScript's \s.
const Space = `\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

var spaces = regexp.MustCompile("[" + Space + "]+")

func IsSpace(r rune) bool { return r == 0xfeff || r != 0x85 && unicode.IsSpace(r) }

// Trim matches String.prototype.trim.
func Trim(s string) string { return strings.TrimFunc(s, IsSpace) }

// Collapse matches s.replace(/\s+/g, ' ').
func Collapse(s string) string { return spaces.ReplaceAllString(s, " ") }

// Len counts UTF-16 units like String.prototype.length.
func Len(s string) int {
	n := 0
	for _, r := range s {
		n += max(1, utf16.RuneLen(r))
	}
	return n
}

// Cut matches s.slice(0, n), except that it drops a surrogate pair that would be split.
func Cut(s string, n int) string {
	for i, r := range s {
		if n -= max(1, utf16.RuneLen(r)); n < 0 {
			return s[:i]
		}
	}
	return s
}

// OneLine matches oneLine in src/ui.js.
func OneLine(s string, limit int) string {
	s = Trim(Collapse(s))
	if Len(s) > limit {
		return Cut(s, limit-1) + "…"
	}
	return s
}

// Lower matches String.prototype.toLowerCase, including its two special cases.
func Lower(s string) string {
	runes := []rune(s)
	var b strings.Builder
	for i, r := range runes {
		switch {
		case r == 'İ':
			b.WriteString("i̇")
		case r == 'Σ' && i > 0 && unicode.IsLetter(runes[i-1]) && (i+1 == len(runes) || !unicode.IsLetter(runes[i+1])):
			b.WriteRune('ς')
		default:
			b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

// LowerASCII lowers only A-Z and keeps byte offsets, for JavaScript's /i without /u.
func LowerASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// Fixed matches Number.prototype.toFixed for non-negative finite numbers: ties round up.
func Fixed(x float64, digits int) string {
	r := new(big.Rat).SetFloat64(x)
	if r == nil {
		return "NaN"
	}
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(digits)), nil)
	r.Mul(r, new(big.Rat).SetInt(scale)).Add(r, big.NewRat(1, 2))
	n := new(big.Int).Div(r.Num(), r.Denom())
	return new(big.Rat).SetFrac(n, scale).FloatString(digits)
}
