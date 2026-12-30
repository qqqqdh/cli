package main

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

// Preview-only command, kept out of builtins so the JS catalog parity holds.
var liteCommand = command{"lite", "저사양 모드 · /lite on | off | status · 외부 CLI 한 번에 하나, 로컬 모델 빨리 내리기", false, runLite}

// Ollama unloads an idle model after this, freeing memory for builds and tests.
const liteKeepAlive = "1m"

type liteState struct {
	on   bool
	keep *jscompat.Value // keep_alive before /lite on
}

// Kept beside extensions so the shared struct does not change.
var liteStates sync.Map

func (x *extensions) lite() *liteState {
	v, _ := liteStates.LoadOrStore(x, &liteState{})
	return v.(*liteState)
}

func runLite(m *chat, _ string, arg string) (tea.Cmd, error) {
	if m.ext == nil {
		return nil, errors.New("대화 세션이 필요합니다.")
	}
	s := m.ext.lite()
	switch strings.TrimSpace(arg) {
	case "on", "off":
		on := strings.TrimSpace(arg) == "on"
		if on == s.on {
			break
		}
		// A running turn reads KeepAlive. Change it only between requests.
		if m.task != nil || m.current != nil || m.job != nil || !m.ext.workMu.TryLock() {
			return nil, errors.New("실행 중인 작업이 있습니다 · 끝난 뒤 바꾸세요")
		}
		defer m.ext.workMu.Unlock()
		if on {
			s.keep = m.a.KeepAlive
			m.a.KeepAlive, _ = jscompat.From(liteKeepAlive)
			provider.SetLimit(1)
		} else {
			m.a.KeepAlive = s.keep
			provider.SetLimit(0)
		}
		s.on = on
	case "", "status":
	default:
		return nil, errors.New("사용법 · /lite on | off | status")
	}
	m.panel = &page{title: "/lite", lines: m.liteReport(s)}
	return nil, nil
}

func liteKeep(v *jscompat.Value) string {
	if !v.Truthy() {
		return "Ollama 기본값"
	}
	if n, ok := v.Num(); ok {
		return fmt.Sprintf("%g초", n)
	}
	return v.Text()
}

func (m *chat) liteReport(s *liteState) []string {
	limit, running, waiting := provider.Load()
	state, bound := "꺼짐", "제한 없음"
	if s.on {
		state = "켜짐"
	}
	if limit > 0 {
		bound = fmt.Sprintf("%d개", limit)
	}
	lines := []string{
		"상태 · " + state,
		fmt.Sprintf("외부 CLI 동시 실행 · %s · 실행 중 %d · 대기 %d", bound, running, waiting),
		"Ollama 모델 유지 · " + liteKeep(m.a.KeepAlive),
		"적용 · 이 대화에서 시작한 Trio·Crosscheck·Team·Duo·Auto·Review 등 모든 외부 CLI 요청이 차례로 실행됩니다",
		"적용하지 않음 · 별도 프로세스의 서비스·대기열 워커, Team 검증 명령, 로컬 Ollama 추론 자체, 검사는 생략하지 않습니다",
	}
	if s.on {
		lines = append(lines, "원래 모델 유지 · "+liteKeep(s.keep)+" · /lite off 로 복원")
	}
	return lines
}
