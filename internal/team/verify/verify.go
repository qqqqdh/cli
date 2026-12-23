// Package verify checks trusted JavaScript with Node permissions or runs
// a read-only snapshot of tracked files in a dedicated Docker container.
package verify

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/permission"
	"github.com/qqqqdh/ollacode/internal/proc"
	"github.com/qqqqdh/ollacode/internal/session"
)

type Result struct {
	OK      bool   `json:"ok"`
	Log     string `json:"log"`
	Repairs int    `json:"repairs"`
}

type Check func(ctx context.Context, dir, file string) (Result, error)
type Repair func(ctx context.Context, log string, attempt int) error

func target(dir, file string) (string, string, error) {
	base, err := jscompat.Realpath(dir)
	if err != nil {
		return "", "", err
	}
	if err := permission.RestrictedPath(base, file); err != nil {
		return "", "", err
	}
	if !filepath.IsAbs(file) {
		if filepath.VolumeName(file) != "" || len(file) > 0 && os.IsPathSeparator(file[0]) {
			return "", "", errors.New("제한 경로")
		}
		file = filepath.Join(base, file)
	}
	rel, err := filepath.Rel(base, file)
	if err != nil || !filepath.IsLocal(rel) {
		return "", "", errors.New("제한 경로")
	}
	return base, rel, nil
}

func javascript(file string) bool {
	switch filepath.Ext(file) {
	case ".js", ".cjs", ".mjs":
		return true
	}
	return false
}

func tail(text string, n int) string {
	i := len(text)
	for i > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:i])
		if n -= utf16.RuneLen(r); n < 0 {
			break
		}
		i -= size
	}
	return text[i:]
}

// Node requires an explicit executable. A failing assertion (exit 1) is
// repairable. Startup failures, cancellation and output overflow are not.
func Node(exe string) Check {
	return func(ctx context.Context, dir, file string) (Result, error) {
		base, rel, err := target(dir, file)
		if err != nil {
			return Result{}, err
		}
		path := filepath.Join(base, rel)
		info, err := os.Stat(path)
		if err != nil {
			return Result{}, err
		}
		if !javascript(rel) || !info.Mode().IsRegular() {
			return Result{}, errors.New("검증할 JS 파일 경로를 입력하세요.")
		}
		if strings.Contains(base, "*") {
			return Result{}, errors.New("제한 경로")
		}
		if !filepath.IsAbs(exe) {
			return Result{}, errors.New("Node.js 실행 파일의 절대 경로를 지정하세요.")
		}
		spec := proc.StreamSpec{Name: exe, Dir: base, Args: []string{"--permission", "--allow-fs-read=" + base, "--", path}, Env: environment("PATH", "SystemRoot")}
		out, err := run(ctx, spec, 30*time.Second, 512000)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return Result{}, fmt.Errorf("Node.js 실행 파일을 확인하세요: %w", err)
			}
			return Result{}, err
		}
		switch out.code {
		case 0:
			return Result{OK: true, Log: tail(jscompat.StripVT(out.stdout), 3000)}, nil
		case 1:
			return Result{Log: tail(session.Mask(jscompat.StripVT(out.stdout+"\n"+out.stderr)), 4000)}, nil
		default:
			return Result{}, fmt.Errorf("Node.js 검증 실행 오류 (종료 코드 %d)", out.code)
		}
	}
}

func fingerprint(ctx context.Context, dir, file string) ([sha256.Size]byte, error) {
	var sum [sha256.Size]byte
	base, rel, err := target(dir, file)
	if err != nil {
		return sum, err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return sum, err
	}
	defer root.Close()
	f, err := root.Open(rel)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, contextReader{ctx, f}); err != nil {
		return sum, err
	}
	h.Sum(sum[:0])
	return sum, nil
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// Loop permits at most two repairs, checking the original test before
// each retry. Callers obtain approval before supplying a repair function.
func Loop(ctx context.Context, dir, file string, check Check, repair Repair) (Result, error) {
	original, err := fingerprint(ctx, dir, file)
	if err != nil {
		return Result{}, err
	}
	for i := 0; ; i++ {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		if i > 0 {
			current, err := fingerprint(ctx, dir, file)
			if err != nil {
				return Result{}, err
			}
			if current != original {
				return Result{}, errors.New("검증 파일 변경 감지")
			}
		}
		result, err := check(ctx, dir, file)
		if err != nil {
			return Result{}, err
		}
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		result.Repairs = i
		if result.OK || i == 2 || repair == nil {
			return result, nil
		}
		if err := repair(ctx, result.Log, i+1); err != nil {
			return Result{}, err
		}
	}
}
