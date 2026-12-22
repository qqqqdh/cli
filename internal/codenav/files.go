package codenav

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const textLimit = 32 << 20

func (s *server) relative(raw string) (string, error) {
	if raw == "" {
		raw = "."
	}
	p := filepath.Clean(raw)
	if filepath.IsAbs(p) {
		var err error
		p, err = filepath.Rel(s.path, p)
		if err != nil {
			return "", err
		}
	}
	if !filepath.IsLocal(p) {
		return "", errors.New("path is outside the workspace")
	}
	return filepath.ToSlash(p), nil
}

func readText(root *os.Root, name string) (string, error) {
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !fi.Mode().IsRegular() {
		return "", errors.New("a regular text file is required")
	}
	if fi.Size() > textLimit {
		return "", errors.New("file exceeds the 32 MiB limit")
	}
	data, err := io.ReadAll(io.LimitReader(f, textLimit+1))
	if err != nil {
		return "", err
	}
	if len(data) > textLimit {
		return "", errors.New("file exceeds the 32 MiB limit")
	}
	if !utf8.Valid(data) || strings.IndexByte(string(data), 0) >= 0 {
		return "", errors.New("binary or invalid UTF-8 file")
	}
	return string(data), nil
}
