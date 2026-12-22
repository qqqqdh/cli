package permission

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

func TestSafePath(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "sub", "in"), 0o700)
	os.WriteFile(filepath.Join(dir, "sub", "a.txt"), []byte("a"), 0o600)
	os.WriteFile(filepath.Join(dir, "one"), []byte("a"), 0o600)
	if err := os.Link(filepath.Join(dir, "one"), filepath.Join(dir, "two")); err != nil {
		t.Fatal(err)
	}
	cases := map[string]error{
		".": nil, "": nil, "sub/a.txt": nil, "sub/../sub/a.txt": nil, "missing/x": nil,
		filepath.Join(dir, "sub"): nil, "environment": nil, "my.env": nil, "secretary": nil, "\u017fecret": nil, "..name": nil,
		"..": ErrOutside, "../x": ErrOutside, "sub/../../x": ErrOutside,
		".env": ErrSensitive, ".ENV.local": ErrSensitive, "sub/.git/config": ErrSensitive, "Secrets.json": ErrSensitive, "secret": ErrSensitive,
		"id_rsa.pub": ErrSensitive, "x.PEM": ErrSensitive, "sub/a.txt:stream": ErrSensitive, "x\x00": ErrSensitive, "credentials": ErrSensitive,
		"one": ErrLinked, "two": ErrLinked,
	}
	if runtime.GOOS == "windows" {
		cases[`Z:\x`], cases[`Z:x`], cases[`\\server\share\x`], cases[`\x`] = ErrOutside, ErrOutside, ErrOutside, ErrOutside
		cases[`sub\a.txt`] = nil
		cases["a:b"] = ErrOutside // a drive, as in path.resolve
		cases["sub/a.txt/x"] = nil
	} else {
		cases["sub/a.txt/x"] = syscall.ENOTDIR
		cases["a:b"] = ErrSensitive
	}
	for p, want := range cases {
		if _, err := SafePath(dir, p); !errors.Is(err, want) {
			t.Errorf("%q: %v, 기대 %v", p, err, want)
		}
	}
	if os.Symlink(filepath.Join(dir, "sub"), filepath.Join(dir, "link")) == nil {
		if _, err := SafePath(dir, "link/a.txt"); !errors.Is(err, ErrLinked) {
			t.Error("루트 안 링크 허용:", err)
		}
	}
}
