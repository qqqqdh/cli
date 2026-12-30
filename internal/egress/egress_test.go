package egress

import (
	"errors"
	"testing"
)

func TestCheck(t *testing.T) {
	t.Cleanup(func() { Set(false, nil) })
	if err := Check("x", "y"); err != nil || Strict() {
		t.Fatal("blocked while off")
	}
	var got []string
	Set(true, func(kind, target string) { got = append(got, kind+"|"+target) })
	if err := Check("외부 CLI", "codex"); !errors.Is(err, ErrBlocked) || len(got) != 1 || got[0] != "외부 CLI|codex" {
		t.Fatal(err, got)
	}
	Set(true, nil)
	if err := Check("a", "b"); !errors.Is(err, ErrBlocked) || len(got) != 1 {
		t.Fatal("hook not cleared")
	}
	Set(false, nil)
	if err := Check("a", "b"); err != nil {
		t.Fatal(err)
	}
}

func TestHostAndModel(t *testing.T) {
	for host, want := range map[string]bool{
		"": true, "http://127.0.0.1:11434": true, "localhost:11434": true, "http://[::1]:11434": true,
		"http://192.168.0.5:11434": false, "https://ollama.example.com": false, "http://127.0.0.1.evil.com:11434": false,
	} {
		if Loopback(host) != want {
			t.Errorf("host %q", host)
		}
	}
	for model, want := range map[string]bool{"gpt-oss:120b-cloud": true, "qwen3:CLOUD": true, "llama3.1:8b": false, "": false} {
		if CloudModel(model) != want {
			t.Errorf("model %q", model)
		}
	}
}
