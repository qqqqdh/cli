package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/mcp"
	"github.com/qqqqdh/ollacode/internal/proc"
	"github.com/qqqqdh/ollacode/internal/provider"
	"github.com/qqqqdh/ollacode/internal/session"
)

var versionNumber = regexp.MustCompile(`\bv?\d+\.\d+(?:\.\d+)?\b`)

func cliVersion(ctx context.Context, command []string) string {
	r, err := proc.Run(ctx, proc.Spec{Name: command[0], Args: append(command[1:], "--version"), Dir: os.TempDir(), Timeout: 15 * time.Second, Limit: 1 << 20})
	if err != nil || r.Code != 0 || r.Truncated || r.Reason != "" {
		return ""
	}
	// proc.Run combines stderr and stdout. Launcher warnings can precede the version.
	for line := range strings.SplitSeq(jscompat.StripVT(string(r.Output)), "\n") {
		if !strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "warning") && versionNumber.MatchString(line) {
			return jscompat.OneLine(session.Mask(line), 100)
		}
	}
	return ""
}

func diagnostics(ctx context.Context, home config.Home, dir, name string) (string, error) {
	var lines []string
	compatible := 0
	versions := map[string]string{}
	var cache string
	if name == "setup" {
		mode, err := provider.Isolation()
		if err != nil {
			return "", err
		}
		lines = append(lines, "Ollacode 시작 점검 · "+mode)
		cache = filepath.Join(home.Dir(), "compat-"+mode+".json")
		raw, err := atomicfile.Read(cache)
		if err == nil {
			if err = json.Unmarshal(raw, &versions); err != nil || versions == nil {
				return "", errors.New("CLI 버전 기록을 확인하세요 · " + cache)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	if name == "doctor" {
		for _, bin := range []string{"node", "git", "ollama", "docker"} {
			path, e := exec.LookPath(bin)
			status := "미설치"
			if e == nil {
				status = cliVersion(ctx, []string{path})
				if status == "" {
					status = "버전 확인 실패"
				}
				status += " · " + path
			}
			lines = append(lines, bin+" · "+status)
		}
	}
	flags := map[string][]string{"codex": {"login", "status"}, "claude": {"auth", "status", "--json"}, "antigravity": {"usage", "--json"}}
	for _, p := range trioNames {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		command, err := provider.Executable(p, provider.Model, dir)
		if err != nil || len(command) == 0 {
			lines = append(lines, p+" · 실행 파일 없음")
			continue
		}
		var version string
		if name != "accounts" {
			version = cliVersion(ctx, command)
			if version == "" {
				lines = append(lines, p+" · 버전 확인 실패")
				continue
			}
			if name == "doctor" {
				lines = append(lines, p+" · "+version)
				continue
			}
		}
		var args []string
		if name == "accounts" {
			args = flags[p]
		} else {
			args = []string{"--help"}
			if p == "codex" {
				args = []string{"exec", "--help"}
			}
		}
		r, e := proc.Run(ctx, proc.Spec{Name: command[0], Args: append(command[1:], args...), Dir: os.TempDir(), Timeout: 15 * time.Second, Limit: 1 << 20})
		text := string(r.Output)
		status := "확인 실패"
		if e != nil {
			status = "실행 불가"
		} else if name == "accounts" {
			status = "인증 미확인"
			switch {
			case regexp.MustCompile(`(?i)not logged in|login required|please sign in|"loggedIn"\s*:\s*false`).MatchString(text):
				status = "로그인 필요"
			case r.Code == 0 && regexp.MustCompile(`(?i)logged in|"loggedIn"\s*:\s*true|"status"\s*:\s*"SUCCESS"`).MatchString(text):
				status = "로그인됨"
			}
		} else if r.Code == 0 && !r.Truncated && r.Reason == "" {
			status = version + " · 필수 옵션 확인"
			if missing := provider.MissingFlags(p, text); len(missing) > 0 {
				status = version + " · 누락 · " + strings.Join(missing, " ")
			} else {
				if old := versions[p]; old != "" && old != version {
					status += " · 버전 변경"
				}
				versions[p] = version
				compatible++
			}
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		lines = append(lines, p+" · "+status)
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if cache != "" {
		raw, err := json.Marshal(versions)
		if err != nil {
			return "", err
		}
		if err = os.MkdirAll(home.Dir(), 0700); err != nil {
			return "", err
		}
		if err = atomicfile.Write(cache, raw, 0600); err != nil {
			return "", err
		}
		if compatible != len(trioNames) {
			return strings.Join(lines, "\n"), errIncompatible
		}
	}
	return strings.Join(lines, "\n"), nil
}

var errIncompatible = errors.New("외부 CLI 설치와 필수 옵션을 확인하세요.")

// Quotes group arguments without interpreting Windows backslashes or shell syntax.
func mcpArgs(line string) ([]string, error) {
	var args []string
	for line = jscompat.Trim(line); line != ""; {
		var value string
		if line[0] == '"' || line[0] == '\'' {
			var ok bool
			value, line, ok = strings.Cut(line[1:], line[:1])
			if !ok {
				return nil, errors.New("MCP 인수의 따옴표를 닫으세요.")
			}
			line = jscompat.Trim(line)
		} else {
			value, line = splitArg(line)
		}
		args = append(args, value)
	}
	return args, nil
}

func (m *chat) mcpCommand(name, arg string) (tea.Cmd, error) {
	x, h, dir := m.ext, m.media.home, m.media.dir
	p, err := h.Policy("ollama")
	if err != nil {
		return nil, err
	}
	if p.Denied("mcp") || p.HasSandbox {
		return nil, errors.New("MCP 정책 제한")
	}
	if name == "pin" || name == "unpin" {
		found, ok := x.manager.Resolve(arg)
		if !ok {
			return nil, errors.New("/mcp connect 서버 후 서버/도구를 지정하세요.")
		}
		key := "mcp__" + found.Server + "__" + found.Tool.Name
		if name == "pin" {
			x.pins[key] = found
		} else {
			delete(x.pins, key)
		}
		m.note = name + " · " + key
		return nil, nil
	}
	action, rest := splitArg(arg)
	servers := x.cfg.Get("mcpServers")
	switch action {
	case "help":
		m.panel = &page{title: "MCP", lines: []string{"list · presets · get 이름 · tools 검색어", "add 이름 -- 명령 인자 · import claude|codex|agy|all", "enable · disable · remove · essential 이름 on|off", "connect · reconnect · stop · disconnect", "/pin 서버/도구 · /unpin 서버/도구"}}
		return nil, nil
	case "presets":
		m.panel = &page{title: "MCP 프리셋"}
		for _, v := range mcp.Presets {
			m.panel.lines = append(m.panel.lines, v.Name+" · "+v.Description)
		}
		return nil, nil
	case "get":
		def := servers.Get(rest)
		if def == nil {
			return nil, errors.New("서버를 찾을 수 없습니다.")
		}
		about, triggers := mcp.Meta(rest, def)
		m.panel = &page{title: rest, lines: []string{about, strings.Join(triggers, ", "), def.Get("builtin").Text(), def.Get("command").Text(), fmt.Sprintf("비활성 %t · 필수 %t", def.Get("disabled").Truthy(), def.Get("essential").Truthy())}}
		return nil, nil
	case "", "list", "status":
		lines := []string{"connect 이름 · tools · add · import · enable · disable · remove · disconnect"}
		for _, key := range servers.Keys() {
			status := "대기"
			if servers.Get(key).Get("disabled").Truthy() {
				status = "꺼짐"
			}
			if s, ok := x.manager.Server(key); ok {
				status = string(s.Status)
			}
			lines = append(lines, key+" · "+status)
		}
		m.panel = &page{title: "MCP", lines: lines}
		return nil, nil
	case "tools":
		var lines []string
		for _, f := range x.manager.Search(rest, "", 100) {
			lines = append(lines, f.Server+"/"+f.Tool.Name+" · "+f.Tool.Description)
		}
		if len(lines) == 0 {
			lines = []string{"먼저 /mcp connect 서버를 실행하세요."}
		}
		m.panel = &page{title: "MCP 도구", lines: lines}
		return nil, nil
	case "disconnect", "stop":
		x.manager.Disconnect(rest)
		for k, f := range x.pins {
			if f.Server == rest {
				delete(x.pins, k)
			}
		}
		m.note = "연결 해제 · " + rest
		return nil, nil
	case "connect", "reconnect":
		def := servers.Get(rest)
		if def.Kind() != jscompat.Object || def.Get("disabled").Truthy() {
			return nil, errors.New("활성 서버 이름을 확인하세요.")
		}
		exe, e := os.Executable()
		if e != nil {
			return nil, e
		}
		defs := servers.Clone()
		if e = mcp.ResolveBuiltins(defs, exe, dir); e != nil {
			return nil, e
		}
		m.panel = &page{title: "MCP 연결 · " + rest, lines: []string{"서버 실행 또는 네트워크 접속 · 설정의 명령과 권한을 확인하세요.", def.Get("builtin").Text(), def.Get("command").Text()}, confirmLabel: "연결", confirm: func() tea.Cmd {
			return m.work(name, func(ctx context.Context) (string, error) {
				for k, f := range x.pins {
					if f.Server == rest {
						delete(x.pins, k)
					}
				}
				x.manager.Register(rest, defs.Get(rest))
				if err := x.manager.Ensure(ctx, rest); err != nil {
					x.manager.Disconnect(rest)
					return "", err
				}
				s, _ := x.manager.Server(rest)
				var lines []string
				for _, tool := range s.Tools {
					lines = append(lines, rest+"/"+tool.Name)
				}
				return fmt.Sprintf("연결됨 · %d개\n", len(lines)) + strings.Join(lines, "\n"), nil
			})
		}}
		return nil, nil
	}
	var apply func() error
	if p.Denied("write") {
		return nil, errors.New("MCP 설정 쓰기 제한")
	}
	var targets []string
	switch action {
	case "essential":
		key, state := splitArg(rest)
		if servers.Get(key) == nil || state != "on" && state != "off" {
			return nil, errors.New("/mcp essential 이름 on|off")
		}
		targets = []string{key + " · " + state}
		apply = func() error { return mcp.SetFlag(h, key, "essential", state == "on", servers.Get(key), "user", dir) }
	case "add":
		args, e := mcpArgs(rest)
		if e != nil {
			return nil, e
		}
		a, e := mcp.ParseAdd(args, dir)
		if e != nil {
			return nil, e
		}
		if a.Scope == "project" && !h.Trusted(dir) {
			return nil, errors.New("신뢰된 프로젝트만 설정할 수 있습니다.")
		}
		targets = []string{a.Name + " · " + a.Scope}
		apply = func() error { _, e := mcp.Add(h, a.Name, a.Definition, a.Scope, dir); return e }
	case "import":
		list, e := mcp.Discover(h, rest, dir)
		if e != nil {
			return nil, e
		}
		defs := map[string]*jscompat.Value{}
		for _, s := range list {
			for _, key := range s.Servers.Keys() {
				if servers.Get(key) == nil && defs[key] == nil {
					targets = append(targets, key)
					defs[key] = s.Servers.Get(key).Clone()
					_ = defs[key].Set("disabled", true)
				}
			}
		}
		if len(targets) == 0 {
			return nil, errors.New("새 서버가 없습니다.")
		}
		apply = func() error {
			for _, k := range targets {
				if _, e := mcp.Add(h, k, defs[k], "user", dir); e != nil {
					return e
				}
			}
			return nil
		}
	case "enable", "disable", "remove":
		if servers.Get(rest) == nil {
			return nil, errors.New("서버를 찾을 수 없습니다.")
		}
		targets = []string{rest}
		apply = func() error {
			if action == "remove" {
				return mcp.Remove(h, rest, "user", dir)
			}
			return mcp.SetFlag(h, rest, "disabled", action == "disable", servers.Get(rest), "user", dir)
		}
	default:
		return nil, errors.New("/mcp list|connect|disconnect|tools|add|import|enable|disable|remove")
	}
	m.panel = &page{title: "MCP 설정 변경 · " + action, lines: append(targets, "변경 후 연결과 고정이 초기화됩니다. 가져온 서버는 비활성 상태입니다."), confirmLabel: "저장", confirm: func() tea.Cmd {
		if e := apply(); e != nil {
			m.note = e.Error()
			return nil
		}
		x.manager.Close()
		x.manager = mcp.New(mcp.Options{})
		clear(x.pins)
		l, e := h.Load(dir, false)
		if e != nil {
			m.note = e.Error()
			return nil
		}
		_ = x.cfg.Set("mcpServers", l.Config.Get("mcpServers"))
		m.note = "MCP 설정 저장 완료"
		return nil
	}}
	return nil, nil
}

func (m *chat) confirmTurn(t *agent.Turn, label, body string) bool {
	req := &approval{turn: t, file: label, after: body, answer: make(chan bool, 1), confirm: true}
	if m.send == nil || t.Context.Err() != nil {
		return false
	}
	m.send(req)
	select {
	case <-t.Context.Done():
		return false
	case yes := <-req.answer:
		return yes && t.Context.Err() == nil
	}
}

func (m *chat) addPins(c *agent.Config) {
	x := m.ext
	if len(x.pins) == 0 {
		return
	}
	var names []string
	for k := range x.pins {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		f := x.pins[k]
		c.Tools = append(c.Tools, agent.Tool{Name: k, Kind: "mcp", Description: f.Tool.Description, Parameters: f.Tool.Definition.Get("inputSchema")})
	}
	base, turn := c.Execute, m.current
	c.Execute = func(ctx context.Context, name string, args *jscompat.Value) agent.Outcome {
		f, ok := x.pins[name]
		if !ok {
			if base != nil {
				return base(ctx, name, args)
			}
			return agent.Outcome{Failed: true, Text: "도구 없음"}
		}
		if !m.confirmTurn(turn, "MCP 호출 · "+name, string(args.Indented())) {
			return agent.Outcome{Failed: true, Text: "MCP 호출 취소"}
		}
		p, err := m.media.home.Policy("ollama")
		if err != nil || p.Denied("mcp") || p.HasSandbox {
			return agent.Outcome{Failed: true, Text: "MCP 차단"}
		}
		result, err := x.manager.Call(ctx, f.Server, f.Tool.Name, args, nil)
		if err != nil {
			return agent.Outcome{Failed: true, Text: err.Error()}
		}
		return agent.Outcome{Failed: result.IsError, Text: result.Text}
	}
}
