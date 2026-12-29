package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/mcp"
	"github.com/qqqqdh/ollacode/internal/provider"
	"github.com/qqqqdh/ollacode/internal/skills"
	"github.com/qqqqdh/ollacode/internal/team"
)

type extensions struct {
	desktopMode                     string // set only while dispatching a slash command
	cfg                             *jscompat.Value
	client                          *provider.Client
	registry                        *skills.Registry
	manager                         *mcp.Manager
	pins                            map[string]mcp.Found
	mode, permissions, pony, source string
	fast                            bool
	live                            *provider.Live
	liveKey                         string
	jobs                            []*background
	runs                            map[string]*team.Run
	workMu                          sync.Mutex
}

func (m *chat) initExtensions() error {
	if m.ext != nil {
		return nil
	}
	if m.media == nil || m.a == nil {
		return errors.New("대화 세션이 필요합니다.")
	}
	home := m.media.home
	l, err := home.Load(m.media.dir, false)
	if err != nil {
		return err
	}
	x := &extensions{cfg: l.Config, client: &provider.Client{Home: home, Start: provider.Start}, mode: "일반", permissions: "ask", source: "ollama", runs: map[string]*team.Run{}, pins: map[string]mcp.Found{}, manager: mcp.New(mcp.Options{})}
	x.fast = x.cfg.Get("fast").Truthy()
	x.pony = x.cfg.Get("ponytail").Text()
	m.ext = x
	if m.desktopEnabled() && m.desktopPolicy(false) == nil {
		m.a.Tools = append(m.a.Tools, desktopTools(false)...)
	}
	return nil
}
func (x *extensions) close() {
	x.workMu.Lock()
	defer x.workMu.Unlock()
	for _, j := range x.jobs {
		j.cancel()
		<-j.done
	}
	if x.live != nil {
		x.live.Close()
	}
	x.manager.Close()
}
func (m *chat) extensionStatus() string {
	if m.ext == nil {
		return "제한 모드 · 로컬 Ollama"
	}
	x := m.ext
	return fmt.Sprintf("%s · %s · 권한 %s · MCP 고정 %d", x.source, x.mode, x.permissions, len(x.pins))
}

type nativeResult struct {
	title, body string
	err         error
}
type decision int

const (
	reject decision = iota
	approve
	pickHunks
)

type nativeApproval struct {
	title, body string
	canSplit    bool
	answer      chan decision
}

func (m *chat) confirmWork(ctx context.Context, title, body string) bool {
	return m.decide(ctx, title, body, false) == approve
}

func (m *chat) decide(ctx context.Context, title, body string, canSplit bool) decision {
	if m.send == nil || ctx.Err() != nil {
		return reject
	}
	ch := make(chan decision, 1)
	m.send(nativeApproval{title, body, canSplit, ch})
	select {
	case <-ctx.Done():
		return reject
	case choice := <-ch:
		if ctx.Err() != nil {
			return reject
		}
		return choice
	}
}
func (m *chat) work(name string, f func(context.Context) (string, error)) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.task = cancel
	m.note = "/" + name + " 실행 중 · Esc 취소"
	return func() tea.Msg {
		m.ext.workMu.Lock()
		defer m.ext.workMu.Unlock()
		if err := ctx.Err(); err != nil {
			return nativeResult{title: "/" + name, err: err}
		}
		var body string
		err := m.usage.trackIfModel(ctx, name, func(ctx context.Context) error {
			var e error
			body, e = f(ctx)
			return e
		})
		if err == nil && ctx.Err() != nil {
			err = ctx.Err()
		}
		if err != nil && body != "" {
			body += "\n" + err.Error()
		}
		return nativeResult{"/" + name, body, err}
	}
}
func (u usageLog) trackIfModel(ctx context.Context, name string, run func(context.Context) error) error {
	switch name {
	case "auto", "trio", "duo", "sandbox", "live", "team", "review", "plan":
		return u.track(ctx, name, func(string) {}, run)
	}
	return run(ctx)
}
func splitArg(s string) (string, string) {
	if i := strings.IndexFunc(s, jscompat.IsSpace); i >= 0 {
		return s[:i], jscompat.Trim(s[i:])
	}
	return s, ""
}

func nativeCommand(m *chat, name, arg string) (tea.Cmd, error) {
	if err := m.canSwitch(); err != nil {
		return nil, err
	}
	if m.task != nil {
		return nil, errors.New("명령 실행 중")
	}
	if err := m.initExtensions(); err != nil {
		return nil, err
	}
	if lookup(name).needsArg && arg == "" {
		return nil, errors.New(lookup(name).desc)
	}
	x := m.ext
	if name == "doctor" && arg == "--compat" {
		name = "setup"
	}
	action, rest := splitArg(arg)
	m.commandInput = ""
	if name == "plan" || name == "review" || name == "trio" || name == "duo" {
		m.commandInput = jscompat.Trim("/" + name + " " + arg)
	}
	message := ""
	switch name {
	case "mode", "permissions", "yolo", "provider", "effort", "fast", "ponytail", "profile", "role":
		return m.settings(name, arg)
	case "collab":
		message = collaborationHelp
	case "skills", "newskill":
		m.loadSkills()
		if name == "newskill" {
			policy, err := m.media.home.Policy("ollama")
			if err != nil {
				return nil, err
			}
			if policy.Denied("write") || policy.HasSandbox {
				return nil, errors.New("스킬 생성 제한")
			}
			path, err := x.registry.Create(arg)
			if err != nil {
				return nil, err
			}
			message = path
		} else {
			if arg == "reload" {
				x.registry.Reload()
				arg = ""
			}
			list := x.registry.List()
			if arg != "" {
				list = x.registry.Search(arg, 100)
			}
			var lines []string
			for _, s := range list {
				lines = append(lines, s.Name+" · "+s.Source+" · "+s.Description)
			}
			message = strings.Join(lines, "\n")
			if message == "" {
				message = "스킬이 없습니다."
			}
		}
	case "rewind", "export", "copy", "memory", "edit":
		return m.localFiles(name, arg)
	case "jobs", "cancel", "dashboard":
		return m.jobCommand(name, arg)
	case "git", "checkpoint", "review":
		return m.gitCommand(name, arg)
	case "mcp", "pin", "unpin":
		return m.mcpCommand(name, arg)
	case "plan":
		return m.work(name, func(ctx context.Context) (string, error) {
			return m.readOnly(ctx, "Inspect the project and propose a plan with paths, risks and tests. Do not implement.\n"+arg, x.source)
		}), nil
	default:
		var warning string
		switch name {
		case "live", "auto", "sandbox", "duo", "trio", "bg", "team":
			warning = "외부 모델에 요청과 관련 자료 전송 · 읽기 전용"
			if name == "live" && arg == "stop" || name == "team" && slices.Contains([]string{"", "status", "list", "show", "monitor"}, action) {
				warning = ""
			}
			if action == "sprint" {
				warning = "외부 CLI가 현재 프로젝트 파일을 직접 수정할 수 있습니다."
			}
			if name == "team" && warning != "" {
				warning = "팀 설정에 따라 Ollama 또는 외부 CLI에 프로젝트 접근·편집 허용 · 원본 적용 전 별도 확인"
				if action == "ask" {
					warning = "선택한 팀 모델에 질문과 관련 자료 전송 · 읽기 전용"
				}
			}
			if name == "auto" {
				warning = route(arg) + " · 별도 요청 · 현재 대화 제외"
			}
		case "service", "queue":
			if !slices.Contains([]string{"", "status", "list", "show"}, action) {
				warning = "백그라운드 상태 변경 · 외부 CLI 실행 및 디스크 기록 가능"
				if name == "service" {
					warning += " · 대기 작업에 프로젝트 편집·명령 실행 권한 부여"
				}
			}
		case "accounts", "doctor", "setup":
		default:
			return nil, errors.New("잘못된 명령")
		}
		launch := func() tea.Cmd {
			return m.work(name, func(ctx context.Context) (string, error) {
				switch name {
				case "accounts", "doctor", "setup":
					report, err := diagnostics(ctx, m.media.home, m.media.dir, name)
					if err == errIncompatible {
						return report, nil
					}
					return report, err
				case "queue", "service":
					return m.service(ctx, name, arg)
				case "team":
					return m.teamCommand(ctx, action, rest)
				default:
					return m.collaborate(ctx, name, arg)
				}
			})
		}
		if warning == "" {
			return launch(), nil
		}
		m.panel = &page{title: "/" + name, lines: []string{warning, arg}, confirmLabel: "실행", confirm: launch}
		return nil, nil
	}
	m.panel = &page{title: "/" + name, lines: strings.Split(message, "\n")}
	return nil, nil
}
func (m *chat) loadSkills() {
	if m.ext.registry != nil {
		return
	}
	var external []string
	for _, path := range m.ext.cfg.Get("externalSkillDirs").Items() {
		if path.Text() != "" {
			external = append(external, path.Text())
		}
	}
	m.ext.registry = skills.New(skills.Options{Home: m.media.home, CWD: m.media.dir, External: external, Bundled: bundledSkills(), ComputerUse: true})
}
