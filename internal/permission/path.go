// Package permission holds the access rules shared by every tool.
package permission

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Rules mirror safePath in src/permissions.js at 2.0.22.
var (
	ErrOutside   = errors.New("작업 폴더 외부 경로")
	ErrSensitive = errors.New("작업 폴더 외부 또는 민감한 경로")
	ErrLinked    = errors.New("링크 또는 특수 파일 차단")
)

// Matched against ASCII-lowercased names: JavaScript's /i does not fold
// non-ASCII letters such as U+017F into ASCII, while Go's (?i) does.
var sensitive = regexp.MustCompile(`[:\x00-\x1f]|[. ]$|^(\.git|\.ssh|\.aws|\.env(?:\..*)?|id_rsa|id_ed25519|credentials|secrets?)(\.|$)|\.(pem|key|pfx|p12|kdbx)$`)

func lowerASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// Target is a checked location below a real workspace directory.
type Target struct {
	Base string // workspace with links resolved
	Rel  string // path below Base, "." for Base itself
}

func (t Target) Path() string { return filepath.Join(t.Base, t.Rel) }

// SafePath resolves p below cwd and rejects outside, sensitive and linked paths.
func SafePath(cwd, p string) (Target, error) {
	if !filepath.IsAbs(cwd) {
		return Target{}, errors.New("작업 폴더는 절대 경로여야 합니다")
	}
	base, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return Target{}, err
	}
	abs, err := resolve(filepath.Clean(cwd), p)
	if err != nil {
		return Target{}, err
	}
	rel, err := filepath.Rel(filepath.Clean(cwd), abs)
	if err != nil || filepath.IsAbs(rel) {
		return Target{}, ErrOutside
	}
	t := Target{Base: base, Rel: rel}
	if rel == "." {
		return t, nil
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for _, part := range parts {
		if part == ".." {
			return Target{}, ErrOutside
		}
	}
	at := base
	for _, part := range parts {
		if sensitive.MatchString(lowerASCII(part)) {
			return Target{}, ErrSensitive
		}
		at = filepath.Join(at, part)
		if err := plain(at, ErrLinked); err != nil {
			return Target{}, err
		}
	}
	return t, nil
}

// Child checks one more name below an already checked directory.
func (t Target) Child(name string) (Target, error) {
	if sensitive.MatchString(lowerASCII(name)) {
		return Target{}, ErrSensitive
	}
	c := Target{Base: t.Base, Rel: filepath.Join(t.Rel, name)}
	return c, plain(c.Path(), ErrLinked)
}

// plain accepts directories, regular files with one name, and missing entries.
func plain(at string, blocked error) error {
	info, err := os.Lstat(at)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.IsDir() {
		return nil
	}
	if !info.Mode().IsRegular() {
		return blocked
	}
	n, err := linkCount(at)
	if err != nil {
		return err
	}
	if n != 1 {
		return blocked
	}
	return nil
}

// resolve follows path.resolve(cwd, p), including drive-relative Windows paths.
func resolve(cwd, p string) (string, error) {
	if filepath.IsAbs(p) {
		return filepath.Clean(p), nil
	}
	if vol := filepath.VolumeName(p); vol != "" {
		if !strings.EqualFold(vol, filepath.VolumeName(cwd)) {
			return "", ErrOutside
		}
		p = p[len(vol):]
	}
	if p != "" && os.IsPathSeparator(p[0]) {
		return filepath.Clean(filepath.VolumeName(cwd) + p), nil
	}
	// Join elements by hand so a name such as "a:b" reaches the name check.
	return filepath.Clean(cwd + string(filepath.Separator) + p), nil
}
