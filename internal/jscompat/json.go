// Package jscompat reproduces the JavaScript behaviour that files written by
// Ollacode 2.0.22 depend on: key order, string units and path resolution.
package jscompat

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type Kind byte

const (
	Null Kind = iota
	Bool
	Number
	String
	Array
	Object
)

// Value is a JSON value that keeps object key order and the source text of
// scalars, so data this version does not know about survives a rewrite.
type Value struct {
	kind  Kind
	raw   string
	items []*Value
	keys  []string
	byKey map[string]*Value
}

func NewObject() *Value           { return &Value{kind: Object, byKey: map[string]*Value{}} }
func NewArray(v ...*Value) *Value { return &Value{kind: Array, items: v} }
func NewString(s string) *Value   { return &Value{kind: String, raw: quote(s)} }

// From converts any value encoding/json can encode.
func From(v any) (*Value, error) {
	if v, ok := v.(*Value); ok {
		return v, nil
	}
	if s, ok := v.(string); ok {
		return NewString(s), nil
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return Parse(b.Bytes())
}

// Parse accepts exactly one JSON text.
func Parse(data []byte) (*Value, error) {
	data = bytes.ToValidUTF8(data, []byte("\uFFFD"))
	var probe json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, err
	}
	p := parser{s: string(data)}
	return p.value(), nil
}

// parser only sees text that encoding/json has already validated.
type parser struct {
	s string
	i int
}

func (p *parser) space() {
	for p.i < len(p.s) && strings.IndexByte(" \t\r\n", p.s[p.i]) >= 0 {
		p.i++
	}
}

func (p *parser) text() string {
	start := p.i
	for p.i++; p.s[p.i] != '"'; p.i++ {
		if p.s[p.i] == '\\' {
			p.i++
		}
	}
	p.i++
	return p.s[start:p.i]
}

func (p *parser) value() *Value {
	p.space()
	defer p.space()
	switch c := p.s[p.i]; c {
	case '"':
		return &Value{kind: String, raw: p.text()}
	case '{':
		v := NewObject()
		p.i++
		for p.space(); p.s[p.i] != '}'; p.space() {
			if p.s[p.i] == ',' {
				p.i++
				p.space()
			}
			key := unquote(p.text())
			p.space()
			p.i++ // colon
			v.set(key, p.value())
		}
		p.i++
		return v
	case '[':
		v := NewArray()
		p.i++
		for p.space(); p.s[p.i] != ']'; p.space() {
			if p.s[p.i] == ',' {
				p.i++
			}
			v.items = append(v.items, p.value())
		}
		p.i++
		return v
	default:
		start := p.i
		for p.i < len(p.s) && strings.IndexByte(",]} \t\r\n", p.s[p.i]) < 0 {
			p.i++
		}
		v := &Value{raw: p.s[start:p.i]}
		switch c {
		case 'n':
			v.kind = Null
		case 't', 'f':
			v.kind = Bool
		default:
			v.kind = Number
		}
		return v
	}
}

func unquote(raw string) string {
	// Parsed and generated strings are valid UTF-8. Avoid retaining the entire JSON document.
	if !strings.Contains(raw, "\\") {
		return strings.Clone(raw[1 : len(raw)-1])
	}
	var s string
	_ = json.Unmarshal([]byte(raw), &s)
	return s
}

// quote escapes the way JSON.stringify does.
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r == '\b':
			b.WriteString(`\b`)
		case r == '\f':
			b.WriteString(`\f`)
		case r < 0x20:
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Kind is Null for a missing value.
func (v *Value) Kind() Kind {
	if v == nil {
		return Null
	}
	return v.kind
}

// Text returns a string value, or "" for every other kind.
func (v *Value) Text() string {
	if v.Kind() != String {
		return ""
	}
	return unquote(v.raw)
}

// Truthy follows JavaScript's boolean conversion.
func (v *Value) Truthy() bool {
	switch v.Kind() {
	case Null:
		return false
	case Bool:
		return v.raw == "true"
	case Number:
		n, ok := v.Num()
		return !ok || n != 0
	case String:
		return v.raw != `""`
	}
	return true
}

func (v *Value) Num() (float64, bool) {
	if v.Kind() != Number {
		return 0, false
	}
	n, err := json.Number(v.raw).Float64()
	return n, err == nil
}

func (v *Value) Items() []*Value {
	if v == nil {
		return nil
	}
	return v.items
}

func (v *Value) Keys() []string {
	if v == nil {
		return nil
	}
	return append([]string(nil), v.keys...)
}

// Get returns nil when the key is missing.
func (v *Value) Get(key string) *Value {
	if v == nil {
		return nil
	}
	return v.byKey[key]
}

func (v *Value) set(key string, x *Value) {
	if _, ok := v.byKey[key]; !ok {
		v.keys = append(v.keys, key)
	}
	v.byKey[key] = x
}

// Set replaces a key in place or appends it, like an assignment in JavaScript.
func (v *Value) Set(key string, x any) error {
	if v.Kind() != Object {
		return errors.New("JSON 객체가 아닙니다")
	}
	n, err := From(x)
	if err == nil {
		v.set(key, n)
	}
	return err
}

func (v *Value) Delete(key string) {
	if v == nil || v.byKey[key] == nil {
		return
	}
	delete(v.byKey, key)
	for i, k := range v.keys {
		if k == key {
			v.keys = append(v.keys[:i:i], v.keys[i+1:]...)
			return
		}
	}
}

func (v *Value) Clone() *Value {
	return v.MapStrings(func(s string) string { return s })
}

// MapStrings copies v and rewrites every string value, but not object keys.
func (v *Value) MapStrings(f func(string) string) *Value {
	if v == nil {
		return nil
	}
	out := &Value{kind: v.kind, raw: v.raw}
	switch v.kind {
	case String:
		s := unquote(v.raw)
		if t := f(s); t != s {
			out.raw = quote(t)
		}
	case Array:
		for _, x := range v.items {
			out.items = append(out.items, x.MapStrings(f))
		}
	case Object:
		out.byKey = make(map[string]*Value, len(v.keys))
		for _, k := range v.keys {
			out.set(k, v.byKey[k].MapStrings(f))
		}
	}
	return out
}

func (v *Value) write(b *bytes.Buffer) {
	switch v.Kind() {
	case Null:
		b.WriteString("null")
	case Array:
		b.WriteByte('[')
		for i, x := range v.items {
			if i > 0 {
				b.WriteByte(',')
			}
			x.write(b)
		}
		b.WriteByte(']')
	case Object:
		b.WriteByte('{')
		for i, k := range v.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(quote(k))
			b.WriteByte(':')
			v.byKey[k].write(b)
		}
		b.WriteByte('}')
	default:
		b.WriteString(v.raw)
	}
}

// Bytes matches JSON.stringify(v).
func (v *Value) Bytes() []byte {
	var b bytes.Buffer
	v.write(&b)
	return b.Bytes()
}

// Indented matches JSON.stringify(v, null, 2).
func (v *Value) Indented() []byte {
	var b bytes.Buffer
	_ = json.Indent(&b, v.Bytes(), "", "  ")
	return b.Bytes()
}

func (v *Value) MarshalJSON() ([]byte, error) { return v.Bytes(), nil }

func (v *Value) Decode(to any) error { return json.Unmarshal(v.Bytes(), to) }
