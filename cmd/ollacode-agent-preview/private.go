package main

import (
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/mcp"
	"github.com/qqqqdh/ollacode/internal/provider"
)

// Preview-only command, kept out of builtins so the JS catalog parity holds.
// A Go command, so a user or project skill of the same name cannot replace it.
var privateCommand = command{"private", "외부 전송 차단 · /private strict | off | status", false, runPrivate}

var errPrivate = errors.New("/private strict · 외부 전송이 차단돼 실행하지 않았습니다 · /private status")

type privateBlock struct {
	at           time.Time
	kind, target string
}

type privateState struct {
	strict    atomic.Bool
	installed bool
	desktop   bool // Computer Use tools were removed and must come back on off
	mu        sync.Mutex
	blocked   []privateBlock
}

// Kept beside extensions so the shared struct does not change.
var privateStates sync.Map

func (x *extensions) privacy() *privateState {
	v, _ := privateStates.LoadOrStore(x, &privateState{})
	return v.(*privateState)
}

func (s *privateState) record(kind, target string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.blocked) >= 50 {
		s.blocked = s.blocked[1:]
	}
	s.blocked = append(s.blocked, privateBlock{time.Now(), kind, target})
}

func privateCloud(model string) bool {
	lower := strings.ToLower(strings.TrimSpace(model))
	return strings.HasSuffix(lower, ":cloud") || strings.HasSuffix(lower, "-cloud")
}

func privateLoopback(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return true // the default is http://127.0.0.1:11434
	}
	if !strings.Contains(host, "://") {
		host = "http://" + host
	}
	u, err := url.Parse(host)
	if err != nil {
		return false
	}
	switch u.Hostname() {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}

func runPrivate(m *chat, _ string, arg string) (tea.Cmd, error) {
	if m.ext == nil {
		return nil, errors.New("대화 세션이 필요합니다.")
	}
	s := m.ext.privacy()
	switch strings.TrimSpace(arg) {
	case "strict":
		if err := m.privateStrict(s); err != nil {
			return nil, err
		}
		m.note = "/private strict 켜짐 · 외부 CLI·MCP 연결·외부 앱 조작을 차단합니다 · 범위는 /private status"
	case "off":
		if err := m.privateOff(s); err != nil {
			return nil, err
		}
		m.note = "/private 꺼짐 · 외부 전송 차단 해제"
	case "", "status":
		m.panel = &page{title: "/private", lines: m.privateReport(s)}
	case "ask":
		return nil, errors.New("/private ask 는 아직 지원하지 않습니다 · strict 만 사용할 수 있습니다")
	default:
		return nil, errors.New("사용법 · /private strict | off | status")
	}
	return nil, nil
}

// privateStrict turns strict mode on only from a state it can control.
func (m *chat) privateStrict(s *privateState) error {
	x := m.ext
	if x.source != "ollama" {
		return errors.New("먼저 /provider ollama 로 전환하세요 · 외부 CLI 대화 중에는 켤 수 없습니다")
	}
	if x.mode == "협업" {
		return errors.New("협업 모드는 외부 CLI를 사용합니다 · /mode 일반 으로 바꾼 뒤 켜세요")
	}
	if host := x.cfg.Get("ollamaHost").Text(); !privateLoopback(host) {
		return fmt.Errorf("Ollama 주소가 이 컴퓨터가 아닙니다 · %s", host)
	}
	for _, model := range []string{m.a.Model, x.cfg.Get("visionModel").Text()} {
		if privateCloud(model) {
			return fmt.Errorf("클라우드 모델은 사용할 수 없습니다 · %s", model)
		}
	}
	if x.live != nil {
		return errors.New("실행 중인 /live 세션이 있습니다 · /live stop 후 켜세요")
	}
	if len(x.pins) > 0 {
		return errors.New("고정된 MCP 도구가 있습니다 · /unpin 후 켜세요")
	}
	for _, srv := range x.manager.Servers() {
		if srv.Status == mcp.Connected || srv.Status == mcp.Connecting {
			return fmt.Errorf("연결된 MCP 서버가 있습니다 · /mcp disconnect %s 후 켜세요", srv.Name)
		}
	}
	for _, j := range x.jobs {
		select {
		case <-j.done:
		default:
			return errors.New("실행 중인 백그라운드 작업이 있습니다 · 끝난 뒤 켜세요")
		}
	}
	// No work or turn may read Start or the tool list while they change.
	if m.task != nil || m.current != nil || m.job != nil || !x.workMu.TryLock() {
		return errors.New("실행 중인 작업이 있습니다 · 끝난 뒤 켜세요")
	}
	defer x.workMu.Unlock()
	// Ordinary chats expose Computer Use tools. Other apps can send data.
	if slices.ContainsFunc(m.a.Tools, isDesktopTool) {
		m.a.Tools = slices.DeleteFunc(slices.Clone(m.a.Tools), isDesktopTool)
		s.desktop = true
	}
	if !s.installed {
		start := x.client.Start
		x.client.Start = func(c provider.Command) (provider.Process, error) {
			if s.strict.Load() {
				s.record("외부 CLI 실행", filepath.Base(strings.ReplaceAll(c.Path, `\`, "/")))
				return nil, errPrivate
			}
			return start(c)
		}
		s.installed = true
	}
	s.strict.Store(true)
	return nil
}

func (m *chat) privateOff(s *privateState) error {
	if !s.strict.Load() {
		return nil
	}
	x := m.ext
	if m.task != nil || m.current != nil || m.job != nil || !x.workMu.TryLock() {
		return errors.New("실행 중인 작업이 있습니다 · 끝난 뒤 해제하세요")
	}
	defer x.workMu.Unlock()
	if s.desktop {
		if m.desktopEnabled() && m.desktopPolicy(false) == nil {
			m.a.Tools = append(slices.Clone(m.a.Tools), desktopTools(false)...)
		}
		s.desktop = false
	}
	s.strict.Store(false)
	return nil
}

// Commands that reach other providers, accounts, MCP servers or other apps.
var privateBlocked = map[string]string{
	"accounts": "외부 CLI 계정 조회", "doctor": "외부 CLI 진단", "setup": "외부 CLI 진단",
	"auto": "외부 모델 선택", "trio": "외부 CLI 협업", "duo": "외부 CLI 협업", "bg": "외부 CLI 검토",
	"live": "외부 CLI 대화", "sandbox": "외부 모델 파일 검토", "team": "외부 CLI 팀 작업",
	"service": "백그라운드 워커", "queue": "백그라운드 워커", "pin": "MCP 도구 노출",
	"computeruse": "외부 앱 조작",
}

// privateGate runs before every slash command. It never blocks /private itself.
func (m *chat) privateGate(name, arg string) error {
	if m.ext == nil {
		return nil
	}
	s := m.ext.privacy()
	if !s.strict.Load() {
		return nil
	}
	kind := privateBlocked[name]
	action, _ := splitArg(arg)
	switch name {
	case "provider":
		if strings.TrimSpace(arg) != "ollama" {
			kind = "외부 제공자 전환"
		}
	case "mcp":
		if action == "connect" || action == "reconnect" {
			kind = "MCP 서버 연결"
		}
	case "model":
		if privateCloud(arg) {
			kind = "클라우드 모델 선택"
		}
	case "mode":
		if strings.TrimSpace(arg) == "협업" {
			kind = "협업 모드"
		}
	}
	if kind == "" {
		return nil
	}
	s.record(kind, "/"+name)
	return fmt.Errorf("/private strict · %s 은(는) 차단됩니다 · /private off 로 해제", kind)
}

func (m *chat) privateReport(s *privateState) []string {
	state := "꺼짐"
	if s.strict.Load() {
		state = "strict"
	}
	lines := []string{
		"상태 · " + state,
		"차단 · 외부 CLI 실행(모든 경로), 외부 제공자 전환, 협업·Duo·Trio·Team·Live·Auto·Sandbox, 계정 조회·CLI 진단, MCP 연결·도구 고정, 백그라운드 워커, Computer Use(명령과 대화 도구 모두)",
		"켜기 전 확인 · Ollama 주소가 이 컴퓨터, 클라우드 모델 아님, Live·MCP 연결·고정 도구·백그라운드 작업 없음",
		"통제하지 않음 · 별도로 실행한 ollacode 명령(update 등), 이미 실행 중인 서비스 워커, Git 훅, 로컬 Ollama 서버 자체의 통신, OS 수준 확인은 하지 않음",
		"기록 · 요청 내용은 남기지 않고 종류와 대상만 남깁니다",
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.blocked) == 0 {
		return append(lines, "차단한 요청 · 없음")
	}
	lines = append(lines, fmt.Sprintf("차단한 요청 · %d건", len(s.blocked)))
	for _, b := range s.blocked {
		lines = append(lines, fmt.Sprintf("  %s · %s · %s", b.at.Format("15:04:05"), b.kind, b.target))
	}
	return lines
}
