package jscompat

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// IsLink also reports Windows junctions, which Go marks irregular and Node treats as links.
func IsLink(path string, info fs.FileInfo) bool {
	if info.Mode()&fs.ModeSymlink != 0 {
		return true
	}
	if runtime.GOOS != "windows" || info.Mode()&fs.ModeIrregular == 0 {
		return false
	}
	target, err := os.Readlink(path)
	return err == nil && !strings.HasPrefix(target, `\\?\Volume{`)
}

// Realpath matches fs.realpathSync. filepath.EvalSymlinks is not a substitute:
// on Windows it also fixes letter case and short names, and project keys hash the
// spelling that JavaScript produced.
func Realpath(path string) (string, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	for range 255 {
		root := filepath.VolumeName(path) + string(filepath.Separator)
		at, rest := root, strings.TrimPrefix(path[min(len(root), len(path)):], string(filepath.Separator))
		linked := false
		for rest != "" {
			var part string
			part, rest, _ = strings.Cut(rest, string(filepath.Separator))
			next := filepath.Join(at, part)
			info, err := os.Lstat(next)
			if err != nil {
				return "", err
			}
			if !IsLink(next, info) {
				at = next
				continue
			}
			target, err := os.Readlink(next)
			if err != nil {
				return "", err
			}
			if !filepath.IsAbs(target) {
				if target != "" && os.IsPathSeparator(target[0]) {
					target = filepath.VolumeName(at) + target
				} else {
					target = filepath.Join(at, target)
				}
			}
			path, linked = filepath.Join(target, rest), true
			break
		}
		if !linked {
			return at, nil
		}
	}
	return "", &fs.PathError{Op: "realpath", Path: path, Err: errors.New("too many links")}
}
