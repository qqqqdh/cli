package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image/png"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

const maxImages = 8
const maxImageBytes = 20_000_000

var errImageCount = errors.New("이미지는 최대 8개까지 첨부할 수 있습니다.")

type pendingImage struct {
	name string
	clip string // base64 for clipboard images only, never written to a file
}

type clipRead struct{ cancel context.CancelFunc }
type clipResult struct {
	task *clipRead
	data string
	err  error
}

// The UI transfers staged images to one worker at start and clears active
// only after completion. Neither field is part of the recovery journal.
type media struct {
	home           config.Home
	dir            string
	mentions       bool
	clipboard      func(context.Context) ([]byte, error)
	staged, active []pendingImage
	loading        *clipRead
}

func (s *media) clipAllowed() error {
	if s.clipboard == nil {
		return errors.New("클립보드 이미지는 --chat --clipboard로 허용하세요.")
	}
	p, err := s.home.Policy("ollama")
	if err != nil {
		return err
	}
	if p.Denied("model") || p.Denied("read") || p.HasSandbox {
		return errors.New("사용자 정책으로 클립보드 접근 차단")
	}
	return nil
}

func (s *media) cancel() {
	if s != nil && s.loading != nil {
		s.loading.cancel()
		s.loading = nil
	}
}

func (m *chat) imageCommand(text string) (tea.Cmd, error) {
	s := m.media
	if s == nil {
		return nil, errors.New("이미지 첨부를 사용할 수 없습니다.")
	}
	if text == "/attachments" {
		m.note = fmt.Sprintf("대기 이미지 %d개 · Ctrl+G로 제거", len(s.staged))
		for i, p := range s.staged {
			m.note += fmt.Sprintf("\n%d · %s", i+1, p.name)
		}
		return nil, nil
	}
	if m.current != nil || len(m.turns.Items) != 0 {
		return nil, errors.New("현재 요청과 예약을 처리한 뒤 첨부하세요.")
	}
	if len(s.staged) >= maxImages {
		return nil, errImageCount
	}
	arg := jscompat.Trim(strings.TrimPrefix(text, "/image"))
	if arg != "" {
		if !s.mentions {
			return nil, errors.New("경로 첨부는 --mentions로 허용하세요.")
		}
		name := strings.Trim(strings.TrimPrefix(arg, "@"), "\"")
		name = filepath.ToSlash(filepath.Clean(name))
		if !imagePath(name) {
			return nil, errors.New("이미지 파일을 지정하세요.")
		}
		if err := allowed(s.home, s.dir, name); err != nil {
			return nil, err
		}
		if err := checkImage(s.dir, name); err != nil {
			return nil, err
		}
		s.staged = append(s.staged, pendingImage{name: name})
		m.note = filepath.Base(name) + " 첨부 대기 · Ctrl+G로 제거"
		return nil, nil
	}
	if err := s.clipAllowed(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(m.ctx, 15*time.Second)
	task := &clipRead{cancel}
	s.loading = task
	m.note = "클립보드 이미지 읽는 중 · Esc 취소"
	read := s.clipboard
	return func() tea.Msg {
		defer cancel()
		b, err := read(ctx)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		if err == nil && len(b) <= maxImageBytes {
			// Bound decoded pixels before allocating a full image. A valid
			// header alone does not guarantee a complete PNG.
			cfg, e := png.DecodeConfig(bytes.NewReader(b))
			if e == nil && int64(cfg.Width)*int64(cfg.Height) <= 24_000_000 {
				if _, e = png.Decode(bytes.NewReader(b)); e == nil && ctx.Err() == nil {
					return clipResult{task, base64.StdEncoding.EncodeToString(b), nil}
				}
			}
		}
		if err == nil {
			err = errors.New("클립보드에 사용할 수 있는 PNG 이미지가 없습니다 (최대 20 MB, 2,400만 픽셀).")
		}
		return clipResult{task, "", err}
	}, nil
}

func (m *chat) finishClip(v clipResult) {
	s := m.media
	if s == nil || s.loading != v.task || m.quitting {
		return
	}
	s.loading = nil
	if v.err != nil {
		m.note = v.err.Error()
		return
	}
	if err := s.clipAllowed(); err != nil {
		m.note = err.Error()
		return
	}
	s.staged = append(s.staged, pendingImage{"clipboard.png", v.data})
	m.note = "클립보드 이미지 첨부 대기 · Ctrl+G로 제거"
}

type imageMenu struct {
	entries  []mention
	selected int
}

func (m *chat) manageImages() {
	if m.media == nil || m.current != nil {
		return
	}
	menu := &imageMenu{}
	for _, p := range m.media.staged {
		menu.entries = append(menu.entries, mention{ref: p.name})
	}
	if m.media.mentions {
		for _, v := range mentionsIn(string(m.draft)) {
			if imagePath(v.ref) {
				menu.entries = append(menu.entries, v)
			}
		}
	}
	if len(menu.entries) == 0 {
		m.note = "첨부된 이미지가 없습니다."
		return
	}
	m.menu = menu
}

func (m *chat) menuKey(key string) {
	menu := m.menu
	switch key {
	case "up":
		menu.selected = max(0, menu.selected-1)
	case "down":
		menu.selected = min(len(menu.entries)-1, menu.selected+1)
	case "esc", "ctrl+g":
		m.menu = nil
	case "enter":
		i := menu.selected
		if i < len(m.media.staged) {
			m.media.staged = slices.Delete(m.media.staged, i, i+1)
		} else {
			entry := menu.entries[i]
			draft := string(m.draft)
			lo := utf8.RuneCountInString(draft[:entry.start])
			hi := lo + utf8.RuneCountInString(draft[entry.start:entry.end])
			m.draft = slices.Delete(m.draft, lo, hi)
			m.cursor -= max(0, min(m.cursor, hi)-lo)
		}
		m.note = "이미지를 제거했습니다."
		m.menu = nil
	}
}

func (m *chat) menuView() tea.View {
	var b strings.Builder
	b.WriteString("이미지 첨부 · ↑↓ 선택 · Enter 제거 · Esc 닫기")
	rows := m.rows
	if rows == 0 {
		rows = maxImages
	}
	first := max(0, m.menu.selected-rows+1)
	for i := first; i < min(len(m.menu.entries), first+rows); i++ {
		marker := " "
		if i == m.menu.selected {
			marker = "›"
		}
		fmt.Fprintf(&b, "\n%s %d · %q", marker, i+1, m.menu.entries[i].ref)
	}
	return tea.NewView(b.String())
}
