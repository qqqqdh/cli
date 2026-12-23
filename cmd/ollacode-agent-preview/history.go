package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/convo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/session"
)

type history struct {
	store   *session.Store
	input   *session.History
	warning error
	rec     *session.Recovery
	doc     session.Session
	listed  []session.Record
	dirty   bool
}

func newHistory(home config.Home, a *agent.Agent) (*history, error) {
	// Store.Save rotates old sessions. Never rotate the product's sessions.
	private := config.Home(filepath.Join(home.Dir(), "agent-preview"))
	vault := session.NewVault(private)
	rec, err := session.NewRecovery(private, vault, a.Dir)
	if err != nil {
		return nil, err
	}
	input, warn := session.OpenHistory(private, vault, a.Dir)
	return &history{store: session.NewStore(private, vault), rec: rec, doc: session.New(a.Dir, a.Model), input: input, warning: warn}, nil
}

func (m *chat) save() error {
	h := m.history
	if h == nil {
		return nil
	}
	_ = h.doc.Doc.Set("provider", "ollama")
	_ = h.doc.Doc.Set("messages", jscompat.NewArray(m.a.Messages...))
	_ = h.doc.Doc.Set("checkpoint", m.a.Checkpoint)
	err := h.store.Save(h.doc)
	h.dirty = err != nil
	return err
}

// Journal the request before handing it to the worker. Never erase the last
// recovery record when the conversation itself could not be saved.
func (m *chat) journal() error {
	h := m.history
	if h == nil || h.dirty {
		return nil
	}
	request := ""
	if m.turns.Accepts(m.current) {
		request = m.current.Text
	}
	return h.rec.Save(request, m.turns.Items, h.doc.ID(), m.quitting)
}

func (m *chat) local(text string) error {
	if m.current != nil {
		return errors.New("요청이 끝난 뒤 실행하세요.")
	}
	if m.history != nil && m.history.dirty {
		if err := m.save(); err != nil {
			return err
		}
	}
	cmd, arg, _ := strings.Cut(text, " ")
	arg = jscompat.Trim(arg)
	if cmd == "/undo" {
		if err := m.editor.undo(m.ctx); err != nil {
			return err
		}
		m.note = "최근 편집을 되돌렸습니다."
		m.transcript += "\n" + m.note
		notice, _ := jscompat.From(map[string]string{"role": "user", "content": "[Ollacode] The last file edit was undone. Read the file again before editing."})
		m.a.Messages = append(m.a.Messages, notice)
		return m.save()
	}
	h := m.history
	if h == nil {
		return errors.New("--chat --save 옵션이 필요합니다.")
	}
	switch cmd {
	case "/sessions":
		m.note = "현재 폴더 대화 · /resume ID"
		for _, s := range h.store.List(m.a.Dir, 30) {
			m.note += fmt.Sprintf("\n%s · %s", s.ID(), jscompat.OneLine(s.Title(), 80))
		}
	case "/resume":
		if len(m.turns.Items) != 0 {
			return errors.New("예약을 먼저 처리하세요.")
		}
		for _, s := range h.store.List(m.a.Dir, 30) {
			if arg != s.ID() {
				continue
			}
			m.a.Messages = append([]convo.Message{m.a.Messages[0]}, s.Messages()...)
			m.a.Checkpoint = convo.ReadCheckpoint(m.a.Messages, s.Doc.Get("checkpoint"))
			h.doc = session.New(m.a.Dir, m.a.Model)
			if m.editor != nil {
				m.editor.clear()
			}
			m.transcript = session.Markdown(s.Messages())
			m.reviewing = false
			m.note = "새 대화로 재개 · " + arg
			return nil
		}
		return errors.New("/sessions에서 대화 ID를 확인하세요.")
	case "/recover":
		if arg == "" {
			records, err := h.rec.List()
			h.listed = records
			m.note = "복구 목록 · /recover 번호"
			for i, r := range records {
				first := r.Request
				if first == "" && len(r.Items) > 0 {
					first = r.Items[0]
				}
				m.note += fmt.Sprintf("\n%d · %s · %s", i+1, r.Session, jscompat.OneLine(first, 80))
			}
			if err != nil {
				m.note += "\n" + err.Error()
			}
			return nil
		}
		n, err := strconv.Atoi(arg)
		if err != nil || n < 1 || n > len(h.listed) {
			return errors.New("/recover 목록에서 번호를 확인하세요.")
		}
		if len(m.turns.Items) > 0 {
			return errors.New("예약을 먼저 처리하세요.")
		}
		r := h.listed[n-1]
		var pending convo.Pending
		pending.Restore(r.Request, r.Items)
		if err := h.rec.Save("", pending.Items, h.doc.ID(), false); err != nil {
			return err
		}
		m.turns.Pending = pending
		h.listed = nil
		m.note = "복구 요청 보류 · /pending 확인 · /pending resume 실행"
		return h.rec.Discard(r)
	}
	return nil
}
