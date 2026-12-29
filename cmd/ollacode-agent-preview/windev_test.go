package main

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWindevClassify(t *testing.T) {
	for in, want := range map[string]string{
		"":                      "ascii",
		"Write-Host hi":         "ascii",
		"\xEF\xBB\xBF한글":        "utf8-bom",
		"한글":                    "utf8",
		"\xFF\xFEa\x00":         "utf16le",
		"\xFE\xFF\x00a":         "utf16be",
		"\xC7\xD1\xB1\xDB":      "legacy", // 한글 in CP949
		"echo \xC7\xD1\xB1\xDB": "legacy",
	} {
		if got := windevClassify([]byte(in)); got != want {
			t.Errorf("%q: got %s want %s", in, got, want)
		}
	}
}

func TestWindevRisk(t *testing.T) {
	for _, c := range []struct {
		ext, kind string
		cp        uint32
		level     string
	}{
		{".ps1", "utf8", 949, "주의"}, {".ps1", "legacy", 949, "주의"}, {".ps1", "utf8-bom", 949, ""}, {".ps1", "ascii", 949, ""},
		{".psm1", "utf16le", 949, "참고"}, {".cmd", "utf8-bom", 949, "주의"}, {".bat", "utf16le", 949, "주의"},
		{".bat", "utf8", 949, "주의"}, {".bat", "utf8", 65001, "참고"}, {".bat", "legacy", 949, "참고"}, {".bat", "ascii", 949, ""},
		{".txt", "utf8", 949, ""},
	} {
		if level, _ := windevRisk(c.ext, c.kind, c.cp); level != c.level {
			t.Errorf("%s %s %d: got %q want %q", c.ext, c.kind, c.cp, level, c.level)
		}
	}
}

func windevFixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for name, data := range map[string]string{
		"a.ps1":                "Write-Host '한글'",
		"b.ps1":                "\xEF\xBB\xBFWrite-Host '한글'",
		"c.cmd":                "\xEF\xBB\xBF@echo off",
		"sub/d.bat":            "echo 한글",
		"sub/e.ps1":            "Write-Host '\xC7\xD1\xB1\xDB'",
		"f.ps1":                "Write-Host hi",
		"readme.md":            "한글",
		"node_modules/x/x.ps1": "Write-Host '한글'",
		".git/hooks/h.ps1":     "Write-Host '한글'",
	} {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestWindevScan(t *testing.T) {
	root := windevFixture(t)
	findings, scanned, partial, err := windevScan(t.Context(), root, 949)
	if err != nil || partial || scanned != 6 {
		t.Fatal(scanned, partial, err)
	}
	got := map[string]string{}
	for _, f := range findings {
		got[filepath.ToSlash(f.path)] = f.level
	}
	want := map[string]string{"a.ps1": "주의", "c.cmd": "주의", "sub/d.bat": "주의", "sub/e.ps1": "주의"}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatal(k, got)
		}
	}
}

func TestWindevCommand(t *testing.T) {
	m := nativeChat(t)
	root := windevFixture(t)
	m.media.dir = root
	sum := func() [32]byte {
		data, _ := os.ReadFile(filepath.Join(root, "a.ps1"))
		return sha256.Sum256(data)
	}
	before := sum()
	report := nativeRun(t, m, "/windev")
	total, subset, batch := "스크립트 6개 검사 · 주의 4개", "스크립트 2개 검사 · 주의 2개", "주의 d.bat"
	if _, _, cp := windevCodePages(); cp == 65001 {
		total, subset, batch = "스크립트 6개 검사 · 주의 3개", "스크립트 2개 검사 · 주의 1개", "참고 d.bat"
	}
	for _, s := range []string{"읽기 전용", total, "a.ps1", "PowerShell 5.1", "수정하지 않았습니다"} {
		if !strings.Contains(report, s) {
			t.Fatalf("missing %q\n%s", s, report)
		}
	}
	if strings.Contains(report, "node_modules") || strings.Contains(report, "b.ps1") || sum() != before {
		t.Fatal("unexpected scan or change\n" + report)
	}
	if sub := nativeRun(t, m, "/windev diagnose sub"); !strings.Contains(sub, subset) || !strings.Contains(sub, batch) {
		t.Fatal(sub)
	}
	if _, err := m.dispatch("/windev missing-dir"); err == nil {
		t.Fatal("missing path accepted")
	}
	if _, err := m.dispatch("/windev --fix"); err == nil {
		t.Fatal("unknown option accepted")
	}
	path := m.media.home.UserConfig()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"policies":{"ollama":{"read":false}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.dispatch("/windev"); err == nil {
		t.Fatal("read policy ignored")
	}
}
