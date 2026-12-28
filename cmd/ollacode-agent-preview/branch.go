package main

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/convo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/session"
)

func (m *chat) canSwitch() error {
	if m.current != nil || m.job != nil || len(m.turns.Items) > 0 || m.media != nil && (len(m.media.staged) > 0 || m.media.loading != nil) {
		return errors.New("요청·예약·첨부를 먼저 처리하세요.")
	}
	return nil
}

func (m *chat) resetBranch() {
	m.retry = nil
	if m.editor != nil {
		m.editor.clear()
	}
	if m.history != nil {
		m.history.listed = nil
	}
	m.reviewing, m.top = false, 0
}

func hasUser(messages []convo.Message) bool {
	return slices.ContainsFunc(messages, func(v convo.Message) bool { return v.Get("role").Text() == "user" })
}

func (m *chat) fork(title string) error {
	h, a := m.history, m.a
	if !hasUser(a.Messages) {
		return errors.New("복제할 대화가 없습니다.")
	}
	// Completed turns are saved eagerly and local flushes dirty saves.
	// After /resume the source already exists. Do not save an empty branch ID.
	if title == "" {
		title = h.doc.Title() + " (복사)"
	}
	doc := session.New(a.Dir, a.Model)
	_ = doc.Doc.Set("title", title)
	if err := h.persist(doc, a.Messages, a.Checkpoint); err != nil {
		return err
	}
	h.doc = doc
	m.resetBranch()
	m.note = "새 대화 · " + jscompat.OneLine(session.Mask(title), 80) + " · /resume 으로 원본 열기"
	return nil
}

func (m *chat) pickSession(archive bool, id string) error {
	h := m.history
	var entries []session.Session
	title := "이어할 대화 선택"
	if archive {
		entries = h.store.Archived(m.a.Dir)
		title = "보관된 대화 · 원본 보기"
	} else {
		entries = h.store.List(m.a.Dir, 30)
	}
	if id != "" {
		for _, s := range entries {
			if s.ID() == id {
				return m.resumeSession(s, false)
			}
		}
		return errors.New("/sessions에서 대화 ID를 확인하세요.")
	}
	if len(entries) == 0 {
		m.note = "저장된 대화가 없습니다."
		if archive {
			m.note = "보관된 대화 없음"
		}
		return nil
	}
	labels := make([]string, len(entries))
	for i, s := range entries {
		labels[i] = fmt.Sprintf("%s · %s · %s", s.ID(), jscompat.OneLine(s.Title(), 80), s.Updated())
	}
	m.panel = &page{title: title, lines: labels, pick: func(i int) {
		s := entries[i]
		if !archive {
			if err := m.resumeSession(s, false); err != nil {
				m.note = err.Error()
			}
			return
		}
		var lines []string
		for _, v := range s.Messages() {
			lines = append(lines, v.Get("role").Text())
			lines = append(lines, strings.Split(v.Get("content").Text(), "\n")...)
		}
		m.panel = &page{title: "보관된 대화 · " + s.ID(), lines: lines, confirmLabel: "새 대화로 복사", confirm: func() tea.Cmd {
			if err := m.resumeSession(s, true); err != nil {
				m.note = err.Error()
			}
			return nil
		}}
	}}
	return nil
}

func (m *chat) resumeSession(s session.Session, archive bool) error {
	if err := m.canSwitch(); err != nil {
		return err
	}
	if s.CWD() != m.a.Dir || !hasUser(s.Messages()) {
		return errors.New("재개할 수 없는 대화입니다.")
	}
	a := m.a
	messages := append([]convo.Message{a.Messages[0]}, s.Messages()...)
	point := convo.ReadCheckpoint(messages, s.Doc.Get("checkpoint"))
	doc := session.New(a.Dir, a.Model)
	_ = doc.Doc.Set("title", s.Title())
	if archive {
		if err := m.history.persist(doc, messages, point); err != nil {
			return err
		}
	}
	m.history.doc = doc
	a.Messages, a.Checkpoint = messages, point
	m.resetBranch()
	m.setTranscript(session.Markdown(s.Messages()))
	m.note = "새 대화로 재개 · " + s.ID()
	return nil
}

type retryRequest struct {
	text   string
	images []pendingImage
}

func retryCommand(m *chat, _, _ string) (tea.Cmd, error) {
	if err := m.canSwitch(); err != nil {
		return nil, err
	}
	r := m.retry
	if r == nil {
		m.note = "다시 시도할 요청이 없습니다."
		return nil, nil
	}
	m.panel = &page{title: "이전 변경이 남아 있을 수 있습니다.", confirmLabel: "다시 요청",
		lines: []string{session.Mask(r.text), fmt.Sprintf("첨부 %d개 · 파일은 다시 읽습니다.", len(r.images))},
		confirm: func() tea.Cmd {
			if err := m.canSwitch(); err != nil {
				m.note = err.Error()
				return nil
			}
			if m.history != nil && m.history.dirty {
				if err := m.save(); err != nil {
					m.note = err.Error()
					return nil
				}
			}
			if err := m.turns.Submit(r.text, false); err != nil {
				m.note = err.Error()
				return nil
			}
			if m.media != nil {
				m.media.staged = r.images
			}
			cmd := m.start()
			if cmd == nil {
				// Journal failure must not enqueue a second, attachment-free retry.
				m.turns.Interrupt(true)
				if m.media != nil {
					m.media.staged = nil
				}
			}
			return cmd
		}}
	return nil, nil
}
