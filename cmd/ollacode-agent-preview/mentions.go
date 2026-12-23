package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/session"
)

var mentionPattern = regexp.MustCompile("(?:^|[" + jscompat.Space + "])@(\"[^\"]+\"|[^" + jscompat.Space + "]+)")

type mention struct {
	ref        string
	start, end int // byte offsets including @ and optional quotes
}

func mentionsIn(s string) []mention {
	var out []mention
	for _, idx := range mentionPattern.FindAllStringSubmatchIndex(s, -1) {
		ref := strings.TrimSuffix(strings.TrimPrefix(s[idx[2]:idx[3]], "\""), "\"")
		if ref != "" {
			out = append(out, mention{ref, idx[2] - 1, idx[3]})
		}
	}
	return out
}

func imagePath(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpeg", ".jpg", ".webp", ".gif", ".bmp":
		return true
	}
	return false
}

func (s *media) input(ctx context.Context, text string) (agent.Input, error) {
	if err := ctx.Err(); err != nil {
		return agent.Input{}, err
	}
	in := agent.Input{Text: text}
	pending := s.active
	if s.mentions {
		blocks, images, err := s.expand(ctx, text)
		if err != nil {
			return agent.Input{}, err
		}
		if len(blocks) > 0 {
			in.Text += "\n\n" + strings.Join(blocks, "\n\n")
		}
		pending = append(slices.Clone(pending), images...)
	}
	for _, p := range pending {
		if err := ctx.Err(); err != nil {
			return agent.Input{}, err
		}
		if p.clip != "" {
			if err := s.clipAllowed(); err != nil {
				return agent.Input{}, err
			}
			in.Images = append(in.Images, agent.Image{Name: p.name, Base64: p.clip})
		} else {
			imgs, err := attachments(s.home, s.dir, []string{p.name})
			if err != nil {
				return agent.Input{}, err
			}
			in.Images = append(in.Images, imgs...)
		}
	}
	return in, nil
}

func (s *media) expand(ctx context.Context, text string) ([]string, []pendingImage, error) {
	var blocks []string
	var images []pendingImage
	seen := map[string]bool{}
	remaining := 60_000
	for _, m := range mentionsIn(text) {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		name := filepath.ToSlash(filepath.Clean(m.ref))
		if seen[name] {
			continue
		}
		seen[name] = true
		if len(seen) > 32 {
			return nil, nil, errors.New("본문 참조는 최대 32개입니다.")
		}
		if err := allowed(s.home, s.dir, name); err != nil {
			return nil, nil, fmt.Errorf("@%s: %w", m.ref, err)
		}
		info, err := os.Lstat(filepath.Join(s.dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		kind := "file"
		var body string
		switch {
		case info.IsDir():
			kind = "directory"
			body, err = s.directory(ctx, name)
			if err != nil {
				return nil, nil, err
			}
		case !info.Mode().IsRegular():
			return nil, nil, errors.New("일반 파일과 폴더만 참조할 수 있습니다.")
		case imagePath(name):
			if len(images)+len(s.active) >= maxImages {
				return nil, nil, errImageCount
			}
			images = append(images, pendingImage{name: name})
			continue
		case info.Size() > 2_000_000:
			continue
		default:
			b, err := readBounded(s.home, s.dir, name, 2_000_000)
			if err != nil {
				return nil, nil, err
			}
			if bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b) {
				continue
			}
			body = session.Mask(string(b))
		}
		if size := jscompat.Len(body); size > 20000 {
			body = jscompat.Cut(body, 20000)
			body += fmt.Sprintf("\n…[%d chars truncated; use read_file for more]", size-jscompat.Len(body))
		}
		block := fmt.Sprintf("<%s path=\"%s\">\n%s\n</%s>", kind, html.EscapeString(m.ref), body, kind)
		remaining -= jscompat.Len(block)
		if remaining < 0 {
			return nil, nil, errors.New("본문 참조 합계가 60,000자를 초과했습니다.")
		}
		blocks = append(blocks, block)
	}
	return blocks, images, nil
}

func (s *media) directory(ctx context.Context, name string) (string, error) {
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		return "", err
	}
	defer f.Close()
	entries, err := f.ReadDir(513)
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	if len(entries) > 512 {
		return "", errors.New("항목이 512개를 넘는 폴더는 참조할 수 없습니다.")
	}
	policy, err := s.home.Policy("ollama")
	if err != nil {
		return "", err
	}
	// Match readdirSync order before adding the directory suffix.
	slices.SortFunc(entries, func(a, b os.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	var list []string
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		child := filepath.ToSlash(filepath.Join(name, e.Name()))
		if allowedFile(policy, s.dir, child) != nil {
			continue
		}
		label := e.Name()
		if e.IsDir() {
			label += "/"
		}
		list = append(list, label)
	}
	return strings.Join(list, "\n"), nil
}
