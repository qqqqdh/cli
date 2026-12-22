package jscompat

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Normalize returns v as JSON.stringify(JSON.parse(text)) would print it. Data from
// other programs needs this before its length or text is compared with JavaScript.
func (v *Value) Normalize() *Value {
	if v == nil {
		return nil
	}
	out := &Value{kind: v.kind, raw: v.raw}
	switch v.kind {
	case Number:
		f, _ := strconv.ParseFloat(v.raw, 64)
		switch {
		case math.IsInf(f, 0):
			out.kind, out.raw = Null, "null"
		case f == 0:
			out.raw = "0"
		default:
			b, _ := json.Marshal(f) // the same notation as Number.prototype.toString
			out.raw = string(b)
		}
	case String:
		if strings.IndexByte(v.raw, '\\') >= 0 {
			out.raw = requote(v.raw)
		}
	case Array:
		for _, x := range v.items {
			out.items = append(out.items, x.Normalize())
		}
	case Object:
		out.byKey = make(map[string]*Value, len(v.keys))
		keys := v.Keys()
		sort.SliceStable(keys, func(i, j int) bool { // JavaScript lists array indexes first
			a, aok := index(keys[i])
			b, bok := index(keys[j])
			return aok && (!bok || a < b)
		})
		for _, k := range keys {
			out.set(k, v.byKey[k].Normalize())
		}
	}
	return out
}

func index(key string) (uint64, bool) {
	n, err := strconv.ParseUint(key, 10, 32)
	return n, err == nil && n < math.MaxUint32 && strconv.FormatUint(n, 10) == key
}

// requote rewrites escapes and keeps lone surrogates, which a Go string cannot hold.
func requote(raw string) string {
	var units []uint16
	for i := 1; i < len(raw)-1; {
		if raw[i] != '\\' {
			end := i
			for end < len(raw)-1 && raw[end] != '\\' {
				end++
			}
			units = append(units, utf16.Encode([]rune(raw[i:end]))...)
			i = end
			continue
		}
		c := raw[i+1]
		i += 2
		if c == 'u' {
			n, _ := strconv.ParseUint(raw[i:i+4], 16, 16)
			units = append(units, uint16(n))
			i += 4
			continue
		}
		if at := strings.IndexByte("bfnrt", c); at >= 0 {
			c = "\b\f\n\r\t"[at]
		}
		units = append(units, uint16(c))
	}
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(units); i++ {
		r := rune(units[i])
		if utf16.IsSurrogate(r) {
			pair := rune(0xfffd)
			if i+1 < len(units) {
				pair = utf16.DecodeRune(r, rune(units[i+1]))
			}
			if pair == 0xfffd {
				fmt.Fprintf(&b, `\u%04x`, r)
				continue
			}
			r = pair
			i++
		}
		q := quote(string(r))
		b.WriteString(q[1 : len(q)-1])
	}
	b.WriteByte('"')
	return b.String()
}
