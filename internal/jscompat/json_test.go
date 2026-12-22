package jscompat

import "testing"

func TestStringDecoding(t *testing.T) {
	v, err := Parse([]byte(`{"한글":"😀","empty":"","\u0061":"a\n\\b","bad":"\ud83d"}`))
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"한글": "😀", "empty": "", "a": "a\n\\b", "bad": "\uFFFD"} {
		if s := v.Get(key); s.Kind() != String || s.Text() != want {
			t.Errorf("%q: got %q, want %q", key, s.Text(), want)
		}
	}
}

func BenchmarkPlainText(b *testing.B) {
	v := NewString("assistant")
	for b.Loop() {
		v.Text()
	}
}

func TestJSONKeepsWhatItDoesNotKnow(t *testing.T) {
	const in = `{"z":1.50,"2":[],"a":{"b":"\ud83d","c":"<&>\/","d":null},"n":[1e3,true,{}],"z2":"\u2028"}`
	v, err := Parse([]byte(" " + in + "\n"))
	if err != nil || string(v.Clone().Bytes()) != in {
		t.Fatalf("%s %v", v.Bytes(), err)
	}
	for _, bad := range []string{"", "{", "[1,]", "{} {}", `{"a":01}`, "nul"} {
		if _, err := Parse([]byte(bad)); err == nil {
			t.Error("accepted", bad)
		}
	}
	if s := string(NewString("\"\\\n\x01<\u2028😀").Bytes()); s != "\"\\\"\\\\\\n\\u0001<\u2028😀\"" {
		t.Error(s)
	}
}

func TestSetKeepsPosition(t *testing.T) {
	v, _ := Parse([]byte(`{"a":1,"b":2,"a":3}`))
	_ = v.Set("a", "x")
	_ = v.Set("c", nil)
	v.Delete("b")
	v.Delete("missing")
	if string(v.Bytes()) != `{"a":"x","c":null}` {
		t.Fatalf("%s", v.Bytes())
	}
	if (*Value)(nil).Get("a").Get("b").Truthy() || NewString("a").Set("x", 1) == nil {
		t.Fatal("missing and scalar values")
	}
}
