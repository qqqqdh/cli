package tools

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var errFull = errors.New("디스크 공간 부족")

// faulty fails the chosen steps of a write once, or every time when stuck; a failing write
// still writes the first few bytes. closed runs after the file is really closed.
type faulty struct {
	*os.File
	write, truncate, close error
	stuck                  bool
	closed                 func()
}

func (f *faulty) fail(err *error) error {
	e := *err
	if !f.stuck {
		*err = nil
	}
	return e
}

func (f *faulty) WriteString(s string) (int, error) {
	if f.write == nil {
		return f.File.WriteString(s)
	}
	n, _ := f.File.WriteString(s[:min(len(s), 3)])
	return n, f.fail(&f.write)
}

func (f *faulty) Truncate(n int64) error {
	if f.truncate != nil {
		return f.fail(&f.truncate)
	}
	return f.File.Truncate(n)
}

func (f *faulty) Close() error {
	err := f.File.Close()
	if f.closed != nil {
		f.closed()
	}
	if f.close != nil {
		return f.fail(&f.close)
	}
	return err
}

// inject makes the next writes fail in turn; later ones work.
func inject(t *testing.T, faults ...faulty) {
	old := writable
	t.Cleanup(func() { writable = old })
	writable = func(f *os.File) file {
		if len(faults) == 0 {
			return f
		}
		x := faults[0]
		faults = faults[1:]
		x.File = f
		return &x
	}
}

func plan(t *testing.T, dir, path, content string) *Prepared {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"path": path, "content": content})
	p, err := Prepare("write_file", dir, raw, false)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A failed write to an existing file leaves the original and returns the error.
func TestFailedWriteKeepsOriginal(t *testing.T) {
	for _, c := range []struct {
		name, after string
		fault       faulty
	}{
		{"부분 쓰기", "새 내용이 훨씬 더 깁니다", faulty{write: errFull}},
		{"Truncate", "짧음", faulty{truncate: errFull}},
		{"Close", "닫기 실패", faulty{close: errFull}},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			a := filepath.Join(dir, "a.txt")
			if err := os.WriteFile(a, []byte("원래 내용입니다\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			p := plan(t, dir, "a.txt", c.after)
			inject(t, c.fault)
			_, err := p.Run(t.Context())
			if !errors.Is(err, errFull) || strings.Contains(err.Error(), "되돌리지") {
				t.Errorf("오류 %v", err)
			}
			if got := content(t, a); got != "원래 내용입니다\n" {
				t.Errorf("내용 %q", got)
			}
		})
	}
}

// When the original cannot be put back either, the error says so and keeps its code.
func TestFailedRestoreIsReported(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("원래"), 0o600); err != nil {
		t.Fatal(err)
	}
	p := plan(t, dir, "a.txt", "새 내용")
	inject(t, faulty{write: os.ErrPermission, stuck: true})
	_, err := p.Run(t.Context())
	var te *Error
	if !errors.As(err, &te) || te.Code != "EPERM" || !strings.Contains(te.Message, "일부만 바뀌었을 수 있습니다") {
		t.Errorf("오류 %v", err)
	}
}

// After a failed close the path is only written back while it holds what the edit wrote,
// so a file that replaced it or was changed meanwhile is kept, with a warning.
func TestFailedCloseKeepsOthers(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(a string) error
	}{
		{"교체", func(a string) error {
			if err := os.Rename(a, a+".old"); err != nil {
				return err
			}
			return os.WriteFile(a, []byte("other"), 0o600)
		}},
		{"외부 변경", func(a string) error { return os.WriteFile(a, []byte("other"), 0o600) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			a := filepath.Join(dir, "a.txt")
			if err := os.WriteFile(a, []byte("original"), 0o600); err != nil {
				t.Fatal(err)
			}
			p := plan(t, dir, "a.txt", "새 내용")
			inject(t, faulty{close: errFull, closed: func() {
				if err := c.change(a); err != nil {
					t.Fatal(err)
				}
			}})
			_, err := p.Run(t.Context())
			if !errors.Is(err, errFull) || !strings.Contains(err.Error(), "되돌리지") {
				t.Errorf("오류 %v", err)
			}
			if got := content(t, a); got != "other" {
				t.Errorf("내용 %q", got)
			}
		})
	}
}

// A failed new file stays where it is with a warning, and nobody else's file is touched.
func TestFailedCreateWarns(t *testing.T) {
	for _, fault := range []faulty{{write: errFull}, {close: errFull}} {
		dir := t.TempDir()
		p := plan(t, dir, "sub/b.txt", "새 파일 내용")
		inject(t, fault)
		_, err := p.Run(t.Context())
		if !errors.Is(err, errFull) || !strings.Contains(err.Error(), "일부 내용만 남아 있을 수 있습니다") {
			t.Errorf("오류 %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "sub", "b.txt")); err != nil {
			t.Errorf("만든 파일이 지워졌습니다: %v", err)
		}
	}
}

// Changes made after the preview still stop the write, for new and existing files.
func TestChangeAfterPreviewIsKept(t *testing.T) {
	dir := t.TempDir()
	b := filepath.Join(dir, "b.txt")
	p := plan(t, dir, "b.txt", "내 내용")
	if err := os.WriteFile(b, []byte("다른 사람"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Run(t.Context()); !errors.Is(err, errChanged) {
		t.Errorf("새 파일: %v", err)
	}
	if got := content(t, b); got != "다른 사람" {
		t.Errorf("새 파일 내용 %q", got)
	}
	p = plan(t, dir, "b.txt", "내 내용")
	if err := os.WriteFile(b, []byte("또 바뀜"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Run(t.Context()); !errors.Is(err, errChanged) {
		t.Errorf("기존 파일: %v", err)
	}
	if got := content(t, b); got != "또 바뀜" {
		t.Errorf("기존 파일 내용 %q", got)
	}
}
