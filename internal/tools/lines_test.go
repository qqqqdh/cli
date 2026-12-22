package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestToolLineEndings(t *testing.T) {
	const text = "첫째\r\n\n셋째\r"
	if got := number(text, ReadArgs{}, false); got != "    1\t첫째\n    2\t\n    3\t셋째\r" {
		t.Fatalf("number: %q", got)
	}
	off, limit := 2.0, 1.0
	if got := number(text, ReadArgs{Offset: &off, Limit: &limit}, false); got != "    2\t\n… (3 lines total; use offset to read more)" {
		t.Fatalf("range: %q", got)
	}
	dir, name, pattern := t.TempDir(), "lines.txt", "^$"
	if err := os.WriteFile(filepath.Join(dir, name), []byte("a\r\n\nb\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := grep(dir, args{Path: &name, Pattern: &pattern}, false)
	if err != nil {
		t.Fatal(err)
	}
	out, err := p.Run(context.Background())
	if err != nil || out.Text != "lines.txt:2: \nlines.txt:4: " {
		t.Fatalf("grep: %q, %v", out.Text, err)
	}
}

func TestReplaceLineEndings(t *testing.T) {
	for _, tc := range []struct{ text, old, want string }{
		{"x\r\nx\r\n", "x\n", "a\r\nba\r\nb"},
		{"x\r\nx\nx", "x", "a\r\nb\r\na\nb\na\r\nb"},
		{"xx\nx\r\n", "x", "a\nba\nb\na\r\nb\r\n"},
		{"x\nx\r\nx\n", "x\n", "a\nbx\r\na\nb"},
	} {
		got, n, err := replace(tc.text, tc.old, "a\nb", true)
		if err != nil || got != tc.want || n != strings.Count(tc.want, "a") {
			t.Errorf("%q: %q (%d), %v", tc.text, got, n, err)
		}
	}
}

func BenchmarkReadPage(b *testing.B) {
	text := strings.Repeat("a\n", 1_000_000)
	for b.Loop() {
		number(text, ReadArgs{}, true)
	}
}
