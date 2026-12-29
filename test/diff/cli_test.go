package main

import "testing"

func TestNormalizeCLI(t *testing.T) {
	const prefix = "codex CLI 실행 실패 (7): "
	for _, c := range []struct{ name, detail, want string }{
		{"codex 비정상 종료", prefix + "boom\n\nnot json", prefix + "not jsonboom"},
		{"codex 비정상 종료", prefix + "boom", prefix + "boom"},
		{"codex 비정상 종료", "codex CLI 실행 실패 (8): boom\n\nnot json", "codex CLI 실행 실패 (8): boom\n\nnot json"},
		{"other", prefix + "boom\n\nnot json", prefix + "boom\n\nnot json"},
	} {
		v := row{"name": c.name, "error": []any{"Error", c.detail}}
		normalizeCLI(v)
		if got := v["error"].([]any)[1]; got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
