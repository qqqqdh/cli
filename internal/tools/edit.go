package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/qqqqdh/ollacode/internal/permission"
)

var errChanged = errors.New("미리보기 이후 파일이 변경되었습니다. 다시 읽고 변경 내용을 확인하세요.")

func writeFile(cwd string, a args, _ bool) (*Prepared, error) {
	if a.Path == nil {
		return nil, &ArgError{"write_file"}
	}
	t, err := locate(cwd, *a.Path)
	if err != nil {
		return nil, err
	}
	e := &Edit{Path: t.Path()}
	if a.Content != nil {
		e.After = *a.Content
	}
	text, err := readText(t)
	var te *Error
	if err == nil {
		e.Before = &text
	} else if !errors.As(err, &te) || te.Code != "ENOENT" {
		return nil, err
	}
	done := "Wrote "
	if e.Before == nil {
		done = "Created "
	}
	return &Prepared{Edit: e, Run: func(ctx context.Context) (Output, error) {
		return Output{Text: done + e.Path}, apply(ctx, cwd, *a.Path, t, e)
	}}, nil
}

func editFile(cwd string, a args, _ bool) (*Prepared, error) {
	if a.Path == nil || a.Old == nil || a.New == nil {
		return nil, &ArgError{"edit_file"}
	}
	t, err := locate(cwd, *a.Path)
	if err != nil {
		return nil, err
	}
	text, err := readText(t)
	if err != nil {
		return nil, err
	}
	after, count, err := replace(text, *a.Old, *a.New, a.ReplaceAll)
	if err != nil {
		return nil, err
	}
	e := &Edit{Path: t.Path(), Before: &text, After: after, Count: count}
	return &Prepared{Edit: e, Run: func(ctx context.Context) (Output, error) {
		s := ""
		if count > 1 {
			s = "s"
		}
		return Output{Text: fmt.Sprintf("Edited %s (%d replacement%s)", e.Path, count, s)}, apply(ctx, cwd, *a.Path, t, e)
	}}, nil
}

var lineBreak = regexp.MustCompile(`\r?\n`)

func adapt(s, eol string) string {
	if eol == "" {
		return s
	}
	return lineBreak.ReplaceAllLiteralString(s, eol)
}

// replace keeps the line endings of the file. Text with one convention is searched and
// written in that convention; mixed text takes the ending found next to each match.
func replace(text, old, new string, all bool) (string, int, error) {
	if old == "" {
		return "", 0, errors.New("old_string must not be empty")
	}
	first := lineBreak.FindString(text)
	crlf := strings.Count(text, "\r\n")
	uniform := first != "" && (crlf == 0 || crlf == strings.Count(text, "\n"))
	search := old
	if uniform {
		search = adapt(old, first)
	}
	count := strings.Count(text, search)
	if count == 0 {
		return "", 0, errors.New("old_string not found in file")
	}
	if count > 1 && !all {
		return "", 0, fmt.Errorf("old_string matches %d times; add context or set replace_all", count)
	}
	if uniform || first == "" {
		return strings.ReplaceAll(text, search, adapt(new, first)), count, nil
	}
	if eol := lineBreak.FindString(search); eol != "" {
		return strings.ReplaceAll(text, search, adapt(new, eol)), count, nil
	}
	lf, crlfText := adapt(new, "\n"), adapt(new, "\r\n")
	var b strings.Builder
	head, rest, _ := strings.Cut(text, search)
	b.WriteString(head)
	for piece := range strings.SplitSeq(rest, search) {
		if orElse(lineBreak.FindString(piece), first) == "\r\n" {
			b.WriteString(crlfText)
		} else {
			b.WriteString(lf)
		}
		b.WriteString(piece)
	}
	return b.String(), count, nil
}

// writing lets one edit at a time compare a file with its preview and write it, so that
// two edits planned from the same content cannot both succeed.
var writing sync.Mutex

// apply writes the approved bytes if the file still is what the preview showed.
func apply(ctx context.Context, cwd, p string, t permission.Target, e *Edit) error {
	writing.Lock()
	defer writing.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	now, err := locate(cwd, p)
	if err != nil {
		return err
	}
	if now != t {
		return errChanged
	}
	if e.Before == nil {
		return create(t, e.After)
	}
	f, size, err := openText(t, os.O_RDWR)
	if err != nil {
		var te *Error
		if errors.As(err, &te) && te.Code == "ENOENT" {
			return errChanged
		}
		return err
	}
	defer f.Close()
	text, err := readAll(f, size)
	if err != nil {
		return err
	}
	if text != *e.Before {
		return errChanged
	}
	info, err := f.Stat()
	if err != nil {
		return err
	}
	w := writable(f)
	if err := overwrite(w, t.Path(), e.After); err != nil {
		// The handle still points at the file that was checked, whatever the path holds now.
		if overwrite(w, t.Path(), *e.Before) != nil || w.Close() != nil {
			return noted(err, unrestored)
		}
		return err
	}
	if err := w.Close(); err != nil {
		return restore(t, info, *e.Before, e.After, convert(err, "close", t.Path()))
	}
	return nil
}

const unrestored = "원래 내용을 되돌리지 못해 파일이 일부만 바뀌었을 수 있습니다"

// file is what edits write through; tests replace writable to make writes fail.
type file interface {
	io.Seeker
	io.StringWriter
	Truncate(int64) error
	Close() error
}

var writable = func(f *os.File) file { return f }

// overwrite replaces the whole content of w with text.
func overwrite(w file, path, text string) error {
	if _, err := w.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := w.WriteString(text); err != nil {
		return convert(err, "write", path)
	}
	if err := w.Truncate(int64(len(text))); err != nil {
		return convert(err, "ftruncate", path)
	}
	return nil
}

// restore puts the approved original back after a failed close, when the handle is gone.
// The path is only written again if it still is the file that was edited and holds exactly
// what the edit wrote; anything else may be someone else's and is left with a warning.
func restore(t permission.Target, was os.FileInfo, before, after string, cause error) error {
	f, size, err := openText(t, os.O_RDWR)
	if err != nil {
		return noted(cause, unrestored)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !os.SameFile(was, info) {
		return noted(cause, unrestored)
	}
	if text, err := readAll(f, size); err != nil || text != after {
		return noted(cause, unrestored)
	}
	w := writable(f)
	if overwrite(w, t.Path(), before) != nil || w.Close() != nil {
		return noted(cause, unrestored)
	}
	return cause
}

// noted adds a note to err and keeps its code.
func noted(err error, note string) error {
	var te *Error
	if errors.As(err, &te) {
		return &Error{te.Code, te.Message + " (" + note + ")"}
	}
	return fmt.Errorf("%w (%s)", err, note)
}

func create(t permission.Target, text string) error {
	root, err := os.OpenRoot(t.Base)
	if err != nil {
		return convert(err, "open", t.Base)
	}
	defer root.Close()
	if dir := filepath.Dir(t.Rel); dir != "." {
		if err := root.MkdirAll(dir, 0o777); err != nil {
			// Node names the file that is in the way of the folder.
			for up := filepath.Dir(dir); up != "."; up = filepath.Dir(up) {
				if info, e := root.Lstat(up); e == nil && !info.IsDir() {
					return &Error{"ENOTDIR", "ENOTDIR: not a directory, mkdir '" + filepath.Join(t.Base, up) + "'"}
				}
			}
			return convert(err, "mkdir", filepath.Join(t.Base, dir))
		}
	}
	f, err := root.OpenFile(t.Rel, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if errors.Is(err, os.ErrExist) {
		return errChanged
	}
	if err != nil {
		return convert(err, "open", t.Path())
	}
	defer f.Close()
	// A file that is not ours any more must not be removed, so a failed write leaves it.
	w := writable(f)
	if _, err := w.WriteString(text); err != nil {
		w.Close()
		return noted(convert(err, "write", t.Path()), "만든 파일에 일부 내용만 남아 있을 수 있습니다")
	}
	if err := w.Close(); err != nil {
		return noted(convert(err, "close", t.Path()), "만든 파일에 일부 내용만 남아 있을 수 있습니다")
	}
	return nil
}
