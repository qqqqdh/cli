package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/egress"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/mcp"
	"github.com/qqqqdh/ollacode/internal/provider"
	"github.com/qqqqdh/ollacode/internal/session"
)

// Preview-only command, kept out of builtins so the JS catalog parity holds.
// A Go command, so a user or project skill of the same name cannot replace it.
var privateCommand = command{"private", "외부 전송 통제 · /private strict | ask | off | status", false, runPrivate}

var errPrivate = egress.ErrBlocked

type privateBlock struct {
	at                    time.Time
	outcome, kind, target string
}

type privateState struct {
	strict        atomic.Bool
	ask           atomic.Bool
	installed     bool
	desktop       bool // Computer Use tools were removed and must come back on off
	mu            sync.Mutex
	blocked       []privateBlock
	events        []privateBlock
	approvedChats []string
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
	s.blocked = append(s.blocked, privateBlock{time.Now(), "차단", kind, target})
}

func (s *privateState) recordEvent(outcome, kind, target string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.events) >= 100 {
		s.events = s.events[1:]
	}
	s.events = append(s.events, privateBlock{time.Now(), outcome, kind, target})
}

func privateCloud(model string) bool   { return egress.CloudModel(model) }
func privateLoopback(host string) bool { return egress.Loopback(host) }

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
	case "ask":
		if err := m.privateAsk(s); err != nil {
			return nil, err
		}
		m.note = "/private ask 켜짐 · 외부 전송 전 목적지와 가린 내용을 확인합니다 · 범위는 /private status"
	case "off":
		if err := m.privateOff(s); err != nil {
			return nil, err
		}
		m.note = "/private 꺼짐 · 외부 전송 차단 해제"
	case "", "status":
		m.panel = &page{title: "/private", lines: m.privateReport(s)}
	default:
		return nil, errors.New("사용법 · /private strict | ask | off | status")
	}
	return nil, nil
}

func (s *privateState) allowChatApproval(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.approvedChats = append(s.approvedChats, text)
}

func (s *privateState) consumeChatApproval(text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, t := range s.approvedChats {
		if t == text {
			s.approvedChats = slices.Delete(s.approvedChats, i, i+1)
			return true
		}
	}
	return false
}

// privateIsLocalProbe identifies local CLI capability/help/version checks that
// do not send user prompts to an external model.
func privateIsLocalProbe(args []string) bool {
	for i, a := range args {
		switch a {
		case "--help", "-h", "--version", "-v", "-V":
			return true
		case "mcp":
			if i+1 < len(args) && args[i+1] == "list" {
				return true
			}
		}
	}
	if len(args) >= 1 && (args[0] == "help" || args[0] == "version") {
		return true
	}
	return false
}

func (m *chat) privateInstallHook(s *privateState) {
	if s.installed {
		return
	}
	x := m.ext
	start := x.client.Start
	x.client.Start = func(c provider.Command) (provider.Process, error) {
		target := filepath.Base(strings.ReplaceAll(c.Path, `\`, "/"))
		if s.strict.Load() {
			s.record("외부 CLI 실행", target)
			return nil, errPrivate
		}
		proc, err := start(c)
		if s.ask.Load() && err == nil && !privateIsLocalProbe(c.Args) {
			s.recordEvent("실제 전송", "외부 CLI 실행", target)
		}
		return proc, err
	}
	s.installed = true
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
	m.privateInstallHook(s)
	s.ask.Store(false)
	s.strict.Store(true)
	// The same switch guards provider, Ollama, update and MCP inside internal/.
	egress.Set(true, s.record)
	return nil
}

// privateAsk turns per-request approval mode on for external commands.
func (m *chat) privateAsk(s *privateState) error {
	x := m.ext
	if m.task != nil || m.current != nil || m.job != nil || !x.workMu.TryLock() {
		return errors.New("실행 중인 작업이 있습니다 · 끝난 뒤 전환하세요")
	}
	defer x.workMu.Unlock()
	if s.strict.Load() {
		if s.desktop {
			if m.desktopEnabled() && m.desktopPolicy(false) == nil {
				m.a.Tools = append(slices.Clone(m.a.Tools), desktopTools(false)...)
			}
			s.desktop = false
		}
		s.strict.Store(false)
		egress.Set(false, nil)
	}
	m.privateInstallHook(s)
	s.ask.Store(true)
	return nil
}

func (m *chat) privateOff(s *privateState) error {
	if !s.strict.Load() && !s.ask.Load() {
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
	s.ask.Store(false)
	egress.Set(false, nil)
	return nil
}

// Commands that reach other providers, accounts, MCP servers or other apps.
var privateBlocked = map[string]string{
	"accounts": "외부 CLI 계정 조회", "doctor": "외부 CLI 진단", "setup": "외부 CLI 진단",
	"auto": "외부 모델 선택", "trio": "외부 CLI 협업", "duo": "외부 CLI 협업", "bg": "외부 CLI 검토",
	"live": "외부 CLI 대화", "sandbox": "외부 모델 파일 검토", "team": "외부 CLI 팀 작업",
	"service": "백그라운드 워커", "queue": "백그라운드 워커", "pin": "MCP 도구 노출",
	"computeruse": "외부 앱 조작", "crosscheck": "외부 CLI 교차 검토", "duel": "외부 CLI 독립 구현 비교",
}

func privateCommandKind(name, arg string) string {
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
	return kind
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
	kind := privateCommandKind(name, arg)
	if kind == "" {
		return nil
	}
	s.record(kind, "/"+name)
	return fmt.Errorf("/private strict · %s 은(는) 차단됩니다 · /private off 로 해제", kind)
}

// privateExternalTarget returns the external destination of an ordinary chat
// turn, or "" when the chat stays strictly on local loopback Ollama.
func (m *chat) privateExternalTarget() string {
	if m.ext == nil {
		return ""
	}
	x := m.ext
	if x.source != "ollama" {
		return x.source
	}
	if x.mode == "협업" {
		return "협업(외부 CLI)"
	}
	if host := x.cfg.Get("ollamaHost").Text(); !privateLoopback(host) {
		return "원격 Ollama(" + host + ")"
	}
	if m.a != nil && privateCloud(m.a.Model) {
		return "클라우드 모델(" + m.a.Model + ")"
	}
	return ""
}

// privateAskChat intercepts ordinary chat turns when /private ask is active and
// the current chat targets an external provider, remote Ollama or cloud model.
func (m *chat) privateAskChat(text string, priority bool) (tea.Cmd, bool) {
	if m.ext == nil {
		return nil, false
	}
	s := m.ext.privacy()
	if !s.ask.Load() {
		return nil, false
	}
	target := m.privateExternalTarget()
	if target == "" {
		return nil, false
	}
	masked := jscompat.OneLine(session.Mask(strings.TrimSpace(text)), 240)
	m.panel = &page{
		title: fmt.Sprintf("/private ask · 외부 대화 전송 승인 (%s)", target),
		lines: []string{
			"목적지 · " + target,
			"종류 · 일반 대화",
			"가린 내용 · " + masked,
			"승인·거절·실제 전송 결과는 /private status 에 구분해 기록됩니다.",
		},
		confirmLabel: "전송 승인",
		confirm: func() tea.Cmd {
			s.recordEvent("승인", "일반 대화", target)
			s.allowChatApproval(text)
			if err := m.turns.Submit(text, priority); err != nil {
				s.consumeChatApproval(text)
				m.note = err.Error()
				return nil
			}
			return m.start()
		},
		decline: func() {
			s.recordEvent("거절", "일반 대화", target)
			m.note = "/private ask · 외부 전송 거절 · " + target
		},
	}
	return nil, true
}

// privateAskGate asks per-request approval with masked arguments when /private ask is active.
func (m *chat) privateAskGate(name, arg string, run func() (tea.Cmd, error)) (tea.Cmd, bool) {
	if m.ext == nil {
		return nil, false
	}
	s := m.ext.privacy()
	if !s.ask.Load() {
		return nil, false
	}
	kind := privateCommandKind(name, arg)
	if kind == "" && (name == "plan" || name == "review") {
		if target := m.privateExternalTarget(); target != "" {
			kind = "외부 모델 요청(" + target + ")"
		}
	}
	if kind == "" {
		return nil, false
	}
	masked := "(인수 없음)"
	if strings.TrimSpace(arg) != "" {
		masked = jscompat.OneLine(session.Mask(strings.TrimSpace(arg)), 240)
	}
	target := "/" + name
	m.panel = &page{
		title: fmt.Sprintf("/private ask · 외부 전송 승인 (%s)", kind),
		lines: []string{
			"목적지 · " + target,
			"종류 · " + kind,
			"가린 내용 · " + masked,
			"승인·거절·실제 전송 결과는 /private status 에 구분해 기록됩니다.",
		},
		confirmLabel: "전송 승인",
		confirm: func() tea.Cmd {
			s.recordEvent("승인", kind, target)
			cmd, err := run()
			if err != nil {
				m.note = err.Error()
				return nil
			}
			return cmd
		},
		decline: func() {
			s.recordEvent("거절", kind, target)
			m.note = "/private ask · 외부 전송 거절 · " + target
		},
	}
	return nil, true
}

func (m *chat) privateReport(s *privateState) []string {
	state := "꺼짐"
	switch {
	case s.strict.Load():
		state = "strict"
	case s.ask.Load():
		state = "ask"
	}
	lines := []string{
		"상태 · " + state,
		"차단 · 외부 CLI 실행(모든 경로), 외부 제공자 전환, 협업·Duo·Trio·Team·Live·Auto·Sandbox·Crosscheck·Duel, 계정 조회·CLI 진단, MCP 연결·도구 고정, 백그라운드 워커, Computer Use(명령과 대화 도구 모두)",
		"승인 모드(ask) · 위 외부 명령 실행 전 목적지와 가린 내용을 확인해 건별 승인하고 승인·거절·실제 전송을 구분해 기록합니다",
		"내부 최종 차단 · 외부 CLI 요청과 Live 메시지, 원격 Ollama·클라우드 모델 요청, 업데이트 다운로드, MCP 원격 연결·서버 실행",
		"켜기 전 확인 · Ollama 주소가 이 컴퓨터, 클라우드 모델 아님, Live·MCP 연결·고정 도구·백그라운드 작업 없음",
		"통제하지 않음 · 별도 프로세스로 실행한 ollacode 명령(update 등)·이미 실행 중인 서비스 워커, Git 훅, 로컬 Ollama 서버 자체의 통신, OS 수준 확인은 하지 않음",
		"기록 · 요청 내용은 남기지 않고 종류와 대상만 남깁니다",
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.blocked) == 0 {
		lines = append(lines, "차단한 요청 · 없음")
	} else {
		lines = append(lines, fmt.Sprintf("차단한 요청 · %d건", len(s.blocked)))
		for _, b := range s.blocked {
			lines = append(lines, fmt.Sprintf("  %s · %s · %s", b.at.Format("15:04:05"), b.kind, b.target))
		}
	}
	if s.ask.Load() || len(s.events) > 0 {
		approved, rejected, sent := 0, 0, 0
		for _, e := range s.events {
			switch e.outcome {
			case "승인":
				approved++
			case "거절":
				rejected++
			case "실제 전송":
				sent++
			}
		}
		lines = append(lines, fmt.Sprintf("건별 승인 기록 · 승인 %d건 · 거절 %d건 · 실제 전송 %d건", approved, rejected, sent))
		for _, e := range s.events {
			lines = append(lines, fmt.Sprintf("  %s · [%s] %s · %s", e.at.Format("15:04:05"), e.outcome, e.kind, e.target))
		}
	}
	return lines
}
