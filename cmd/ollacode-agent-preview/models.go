package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/convo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// A model job owns the agent until its result is drained, even after Esc.
// This keeps summary accounting and chat turns serialized.
type modelJob struct {
	ctx       context.Context
	cancel    context.CancelFunc
	name, arg string
}

type modelResult struct {
	job     *modelJob
	names   []string
	summary *convo.Compacted
	err     error
}

func modelCommand(m *chat, name, arg string) (tea.Cmd, error) {
	if m.current != nil || len(m.turns.Items) > 0 || m.job != nil {
		return nil, errors.New("요청·예약을 먼저 처리하세요.")
	}
	a := m.a
	if a == nil {
		return nil, errors.New("모델이 없습니다.")
	}
	switch name {
	case "window":
		if arg != "" {
			if m.windows == nil {
				m.windows = make(map[string]int)
			}
			if arg == "default" {
				delete(m.windows, a.Model)
			} else {
				n, err := strconv.ParseUint(arg, 10, 32)
				if err != nil || n < 2048 || n > 2000000 {
					return nil, errors.New("/window 2048~2000000 | default")
				}
				m.windows[a.Model] = int(n)
			}
			m.applyWindow(a.Model)
		}
		m.note = fmt.Sprintf("%s · 예상 문맥 %d / %d · Ollacode 내부 압축 기준", a.Model, a.EstimatedTokens(), a.Config.NumCtx)
		return nil, nil
	case "think", "economy":
		if arg != "" && arg != "on" && arg != "off" {
			return nil, fmt.Errorf("/%s on|off", name)
		}
		if name == "think" {
			on := arg == "on" || arg == "" && !a.Think.Truthy()
			a.Think, _ = jscompat.From(on)
			a.ShowThinking = on
			m.note = "thinking: off"
			if on {
				m.note = "thinking: on"
			}
		} else {
			if arg != "" {
				a.Config.Economy = arg == "on"
				a.Conversation.Economy = a.Config.Economy
			}
			state := "OFF"
			if a.Conversation.Economy {
				state = "ON"
			}
			m.note = fmt.Sprintf("절약 모드 %s · 직전 요청 중복·축약 절감 추정 %d 토큰", state, a.Saved)
		}
		return nil, nil
	case "models":
		if arg != "" {
			return nil, errors.New("사용법 · /models")
		}
	}
	if a.Ollama == nil || m.media == nil {
		return nil, errors.New("로컬 Ollama 연결이 필요합니다.")
	}
	if err := m.modelAllowed(); err != nil {
		return nil, err
	}
	j := &modelJob{name: name, arg: arg}
	if name == "compact" {
		j.ctx, j.cancel = context.WithCancel(m.ctx)
		m.note = "대화 요약 중 · Esc 취소"
	} else {
		j.ctx, j.cancel = context.WithTimeout(m.ctx, 15*time.Second)
		m.note = "설치 모델 조회 중 · Esc 취소"
	}
	m.job = j
	return func() tea.Msg {
		r := modelResult{job: j}
		if j.ctx.Err() != nil {
			return r
		}
		if r.err = m.modelAllowed(); r.err != nil {
			return r
		}
		if name == "compact" {
			r.summary, r.err = a.PreviewCompact(j.ctx, arg)
			return r
		}
		models, err := a.Ollama.Models(j.ctx)
		r.err = err
		seen := map[string]bool{}
		for _, item := range models {
			n := item.Get("name").Text()
			if !seen[n] && localTag(item, n) {
				seen[n] = true
				r.names = append(r.names, n)
			}
		}
		return r
	}, nil
}

// Ignore remote entries and ambiguous labels in the local picker.
func localTag(item *jscompat.Value, name string) bool {
	if name == "" || item.Get("remote_host").Truthy() || item.Get("remote_model").Truthy() {
		return false
	}
	lower := strings.ToLower(name)
	if strings.HasSuffix(lower, ":cloud") || strings.HasSuffix(lower, "-cloud") {
		return false
	}
	return strings.IndexFunc(name, func(c rune) bool { return unicode.IsControl(c) || unicode.IsSpace(c) }) < 0
}

func (m *chat) modelAllowed() error {
	return allowed(m.media.home, m.media.dir, "")
}

func (m *chat) applyWindow(model string) {
	if m.defaultWindow == 0 {
		m.defaultWindow = m.a.Config.NumCtx
	}
	n := m.windows[model]
	if n == 0 {
		n = m.defaultWindow
	}
	m.a.SelectModel(model, n)
}

func (m *chat) chooseModel(name string) {
	if err := m.modelAllowed(); err != nil {
		m.note = err.Error()
		return
	}
	m.applyWindow(name)
	if m.history != nil {
		_ = m.history.doc.Doc.Set("model", name)
	}
	m.note = "Ollama · " + name + " · 현재 실행에만 적용"
}

func (m *chat) finishModel(r modelResult) {
	j := r.job
	if j != m.job || j == nil {
		return
	}
	m.job = nil
	defer j.cancel()
	if errors.Is(j.ctx.Err(), context.Canceled) {
		m.note = "중단됨"
		return
	}
	if err := j.ctx.Err(); err != nil {
		m.note = err.Error()
		return
	}
	if r.err != nil {
		m.note = r.err.Error()
		return
	}
	if err := m.modelAllowed(); err != nil {
		m.note = err.Error()
		return
	}
	m.note = ""
	switch {
	case j.name == "compact":
		if r.summary == nil {
			m.note = "요약할 대화가 없습니다."
			return
		}
		s := r.summary
		m.a.Checkpoint = &convo.Checkpoint{End: len(m.a.Messages), Summary: s.Summary}
		if err := m.save(); err != nil {
			m.note = "저장 실패 · " + err.Error()
			return
		}
		m.panel = &page{title: fmt.Sprintf("요약 완료 · ~%d → ~%d 토큰", s.Before, s.After), lines: strings.Split(s.Summary, "\n")}
	case len(r.names) == 0:
		m.note = "설치된 Ollama 모델이 없습니다."
	case j.name == "models":
		lines := make([]string, len(r.names))
		for i, n := range r.names {
			lines[i] = m.modelLabel(n)
		}
		m.panel = &page{title: "설치된 Ollama 모델", lines: lines}
	case j.arg == "":
		m.panel = &page{title: "로컬 Ollama 모델 선택", pickModel: true, lines: r.names, top: max(0, slices.Index(r.names, m.a.Model))}
	case slices.Contains(r.names, j.arg):
		m.chooseModel(j.arg)
	default:
		m.note = "설치된 모델을 찾을 수 없습니다. /models 로 이름을 확인하세요."
	}
}

func (m *chat) modelLabel(name string) string {
	if name == m.a.Model {
		return "● " + name + " (현재)"
	}
	return "  " + name
}

func (m *chat) modelView() tea.View {
	p, n := m.panel, m.pageSize()
	first := max(0, min(p.top-n/2, len(p.lines)-n))
	rows := []string{p.title}
	for i := first; i < min(first+n, len(p.lines)); i++ {
		mark := "  "
		if i == p.top {
			mark = "› "
		}
		rows = append(rows, mark+m.modelLabel(p.lines[i]))
	}
	rows = append(rows, fmt.Sprintf("↑↓ 선택 · Enter 적용 · Esc 취소 · %d/%d", p.top+1, len(p.lines)))
	return m.renderLines(rows)
}
