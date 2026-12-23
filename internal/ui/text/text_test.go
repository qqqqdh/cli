package text

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestColumns(t *testing.T) {
	for _, s := range []string{"권한 모드", "컨텍스트", "MCP", "e\u0301", "🐴", "\x1b[31m빨강\x1b[0m"} {
		if Width(PadEnd(s, 10)) != 10 {
			t.Fatal(s)
		}
		for n := 0; n < 10; n++ {
			got := Fit(s, n)
			if Width(got) > n || strings.Contains(got, "\x1b") {
				t.Fatal(n, got)
			}
		}
	}
}

func TestWrapAndPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if v := CompactPath(filepath.Join(home, "README"), 40); v != "~"+string(filepath.Separator)+"README" {
		t.Fatal(v)
	}
	p := "C:\\프로젝트\\긴 경로\\자료\\테스트.js"
	for n := 8; n < 40; n++ {
		for _, s := range WrapWords("한글 단어\n"+p+"\n"+strings.Repeat("예", 41), n) {
			if Width(s) > n {
				t.Fatal(n, s)
			}
		}
	}
	if v := CompactPath(p, 22); !strings.HasSuffix(v, "테스트.js") || !strings.Contains(v, "…") {
		t.Fatal(v)
	}
}
