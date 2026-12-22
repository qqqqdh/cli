package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/permission"
)

func skipDir(name string) bool {
	switch name {
	case "node_modules", ".git", "dist", "build", ".venv", "__pycache__", ".next":
		return true
	}
	return false
}

func listDir(cwd string, a args, _ bool) (*Prepared, error) {
	t, err := locate(cwd, a.path())
	if err != nil {
		return nil, err
	}
	return &Prepared{Run: func(context.Context) (Output, error) {
		p := t.Path()
		info, err := os.Stat(p)
		if err == nil && !info.IsDir() {
			return Output{}, &Error{"ENOTDIR", "ENOTDIR: not a directory, scandir '" + p + "'"}
		}
		if err != nil {
			return Output{}, convert(err, "scandir", p)
		}
		list, err := readNames(p)
		if err != nil {
			return Output{}, convert(err, "scandir", p)
		}
		var names []string
		for _, e := range list {
			name := e.Name()
			if e.IsDir() {
				name += "/"
			}
			names = append(names, name)
		}
		slices.SortFunc(names, compareUTF16)
		return Output{Text: orElse(strings.Join(names, "\n"), "(empty)")}, nil
	}}, nil
}

// compareUTF16 orders strings as Array.prototype.sort does.
func compareUTF16(a, b string) int {
	key := func(r rune) rune { // surrogates sort below U+E000..U+FFFF
		if r >= 0xe000 && r <= 0xffff {
			return r + 0x110000
		}
		return r
	}
	return slices.CompareFunc([]rune(a), []rune(b), func(x, y rune) int { return int(key(x)) - int(key(y)) })
}

func orElse(s, empty string) string {
	if s == "" {
		return empty
	}
	return s
}

func glob(cwd string, a args, _ bool) (*Prepared, error) {
	if a.Pattern == nil {
		return nil, &ArgError{"glob"}
	}
	pattern := *a.Pattern
	if strings.HasPrefix(pattern, "/") || strings.HasPrefix(pattern, `\`) && filepath.Separator == '\\' ||
		strings.Contains(pattern, "..") || strings.Contains(pattern, ":") {
		return nil, errors.New("작업 폴더 내부 패턴만 허용")
	}
	t, err := locate(cwd, a.path())
	if err != nil {
		return nil, err
	}
	return &Prepared{Run: func(ctx context.Context) (Output, error) {
		var out []string
		err := walkGlob(ctx, t.Path(), pattern, func(p string) bool { return skipDir(path.Base(p)) }, func(p string) bool {
			if _, err := permission.SafePath(t.Path(), filepath.FromSlash(p)); err == nil {
				out = append(out, p)
			}
			return len(out) < 300
		})
		return Output{Text: orElse(strings.Join(out, "\n"), "No files matched")}, err
	}}, nil
}

func grep(cwd string, a args, _ bool) (*Prepared, error) {
	if a.Pattern == nil {
		return nil, &ArgError{"grep"}
	}
	match, err := compileJS(*a.Pattern, a.IgnoreCase)
	if err != nil {
		return nil, err
	}
	t, err := locate(cwd, a.path())
	if err != nil {
		return nil, err
	}
	return &Prepared{Run: func(ctx context.Context) (Output, error) {
		const limit = 200
		var hits []string
		var visit func(permission.Target) error
		visit = func(t permission.Target) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			info, err := os.Lstat(t.Path())
			if err != nil {
				return convert(err, "lstat", t.Path())
			}
			if info.IsDir() {
				list, err := readNames(t.Path())
				if err != nil {
					return convert(err, "scandir", t.Path())
				}
				for _, e := range list {
					if len(hits) >= limit {
						return nil
					}
					if skipDir(e.Name()) {
						continue
					}
					child, err := t.Child(e.Name())
					if err != nil {
						continue // sensitive names, links and special files stay unseen
					}
					if err := visit(child); err != nil {
						return err
					}
				}
				return nil
			}
			if info.Size() >= 2_000_000 {
				return nil
			}
			text, err := readText(t)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(cwd, t.Path())
			if err != nil {
				return err
			}
			for i, line := range linesOf(text) {
				if len(hits) >= limit {
					break
				}
				if err := ctx.Err(); err != nil {
					return err
				}
				ok, err := match(line)
				if err != nil {
					return err
				}
				if ok {
					hits = append(hits, fmt.Sprintf("%s:%d: %s", rel, i+1, jscompat.Cut(line, 300)))
				}
			}
			return nil
		}
		// The real path has to be inside the folder as the user named it.
		if _, err := permission.SafePath(cwd, t.Path()); err != nil {
			return Output{Text: "No matches"}, nil
		}
		if err := visit(t); err != nil {
			return Output{}, err
		}
		return Output{Text: orElse(strings.Join(hits, "\n"), "No matches")}, nil
	}}, nil
}
