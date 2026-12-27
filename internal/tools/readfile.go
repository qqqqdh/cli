// Package tools implements the built-in tools on top of permission checks.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"iter"
	"math"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/qqqqdh/ollacode/internal/permission"
)

const maxText = 4194304

// Error carries the Node style code that the JavaScript agent looks at.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Message }

// ReadArgs keeps numbers as float64 so any integer accepted by Number.isInteger works.
type ReadArgs struct {
	Path   *string  `json:"path"`
	Offset *float64 `json:"offset"`
	Limit  *float64 `json:"limit"`
}

func ParseRead(raw json.RawMessage) (ReadArgs, error) {
	var a ReadArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return a, errors.New("read_file 인자 형식 오류")
	}
	if a.Path == nil {
		return a, errors.New("read_file에는 path가 필요합니다")
	}
	for _, n := range []*float64{a.Offset, a.Limit} {
		if n != nil && *n != math.Trunc(*n) {
			return a, errors.New("offset과 limit은 정수여야 합니다")
		}
	}
	return a, nil
}

// CheckRead validates everything that can be rejected before the file is read.
func CheckRead(cwd string, a ReadArgs) error {
	t, err := locate(cwd, *a.Path)
	if err != nil {
		return err
	}
	f, _, err := openText(t, os.O_RDONLY)
	if err != nil {
		return err
	}
	return f.Close()
}

// ReadFile returns the numbered lines the 2.0.22 read_file tool returns.
func ReadFile(ctx context.Context, cwd string, a ReadArgs, fast bool) (string, error) {
	t, err := locate(cwd, *a.Path)
	if err != nil {
		return "", err
	}
	text, err := readText(t)
	if err != nil {
		return "", err
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return number(text, a, fast), nil
}

func readText(t permission.Target) (string, error) {
	f, size, err := openText(t, os.O_RDONLY)
	if err != nil {
		return "", err
	}
	defer f.Close()
	return readAll(f, size)
}

func readAll(f *os.File, size int64) (string, error) {
	buf := make([]byte, size+1)
	n, err := io.ReadFull(f, buf)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", convert(err, "read", "")
	}
	if int64(n) != size || bytes.IndexByte(buf[:n], 0) >= 0 {
		return "", errors.New("바이너리 또는 변경 중인 파일")
	}
	if !utf8.Valid(buf[:n]) {
		return "", &Error{"ERR_ENCODING_INVALID_ENCODED_DATA", "The encoded data was not valid for encoding utf-8"}
	}
	return string(buf[:n]), nil
}

// linesOf matches JS split(/\r?\n/), including the final empty line.
func linesOf(text string) iter.Seq2[int, string] {
	return func(yield func(int, string) bool) {
		rest := text
		for i := 0; ; i++ {
			line, tail, found := strings.Cut(rest, "\n")
			if !found {
				yield(i, line)
				return
			}
			if !yield(i, strings.TrimSuffix(line, "\r")) {
				return
			}
			rest = tail
		}
	}
}

func number(text string, a ReadArgs, fast bool) string {
	total := float64(strings.Count(text, "\n") + 1)
	start, limit := 1.0, 2000.0
	if fast {
		limit = 250
	}
	if a.Offset != nil {
		start = math.Max(1, *a.Offset)
	}
	if a.Limit != nil {
		limit = *a.Limit
	}
	end := math.Min(total, start-1+limit)
	from, to := slice(start-1, total), slice(end, total)
	var b strings.Builder
	for i, line := range linesOf(text) {
		if i >= to {
			break
		}
		if i < from {
			continue
		}
		if i > from {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%5d\t%s", i+1, line)
	}
	if end < total {
		fmt.Fprintf(&b, "\n… (%d lines total; use offset to read more)", int(total))
	}
	return b.String()
}

// slice maps an index the way Array.prototype.slice does.
func slice(i, n float64) int {
	if i < 0 {
		return int(math.Max(0, n+i))
	}
	return int(math.Min(i, n))
}

func locate(cwd, p string) (permission.Target, error) {
	t, err := permission.SafePath(cwd, p)
	if err != nil {
		return t, convert(err, "lstat", "")
	}
	return t, nil
}

func openText(t permission.Target, flag int) (*os.File, int64, error) {
	root, err := os.OpenRoot(t.Base)
	if err != nil {
		return nil, 0, convert(err, "open", t.Base)
	}
	defer root.Close()
	// Never block on a pipe that replaced the checked file.
	f, err := root.OpenFile(t.Rel, flag|nonblock, 0)
	if err != nil {
		return nil, 0, convert(err, "open", t.Path())
	}
	info, err := f.Stat()
	if err == nil {
		var links uint32
		if info.Mode().IsRegular() {
			links, err = permission.FileLinks(f)
		}
		if err == nil && (links != 1 || info.Size() > maxText) {
			err = errors.New("4 MiB 이하 일반 텍스트 파일만 허용됩니다.")
		}
	}
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, info.Size(), nil
}

// convert reproduces Node's code and message for the errors a model is likely to hit.
func convert(err error, op, path string) error {
	var pe *fs.PathError
	if path == "" && errors.As(err, &pe) {
		path = pe.Path
	}
	if runtime.GOOS != "windows" && errors.Is(err, syscall.EACCES) {
		return &Error{"EACCES", fmt.Sprintf("EACCES: permission denied, %s '%s'", op, path)}
	}
	for _, m := range []struct {
		is         error
		code, text string
	}{
		{fs.ErrNotExist, "ENOENT", "no such file or directory"},
		{fs.ErrExist, "EEXIST", "file already exists"},
		{syscall.ENOTDIR, "ENOTDIR", "not a directory"},
		{syscall.EISDIR, "EISDIR", "illegal operation on a directory"},
		{fs.ErrPermission, "EPERM", "operation not permitted"},
	} {
		if errors.Is(err, m.is) {
			return &Error{m.code, fmt.Sprintf("%s: %s, %s '%s'", m.code, m.text, op, path)}
		}
	}
	return err
}
