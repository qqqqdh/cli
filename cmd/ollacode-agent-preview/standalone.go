package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/mcp"
	"github.com/qqqqdh/ollacode/internal/provider"
	"github.com/qqqqdh/ollacode/internal/team"
	"github.com/qqqqdh/ollacode/internal/team/verify"
	"github.com/qqqqdh/ollacode/internal/update"
)

var version = "2.1.0-alpha.0" // overridden by -ldflags -X main.version=...
const standaloneHelp = `ollacode [옵션] | 명령
  /team start A | B | C · 대화형 팀 작업
  doctor [--compat] | setup | -v | --version | study | collab
  project-check | trust [allow|revoke|status] | skills [검색어] | usage [개수|all|cost|audit]
  checkpoint [list|save|restore ID] | diff [--staged] [파일] | isolate JS파일
  mail 팀ID 수신자 메시지 | queue [list|add|show|cancel|resume] | service [status|start|stop]
  mcp help | duo-mcp [--root 폴더] | update [status|check --base-version 버전]
  update install 배포폴더 공개키.pem | update upgrade 배포폴더 | update rollback | update recover
  update upgrade --github 버전
  update migrate 배포폴더 공개키.pem npm폴더 | update native-status
  sandbox 제공자 파일 요청 (파일 전송) | trio 요청 (세 CLI가 프로젝트 읽기)
  외부 요청과 대기열 실행은 계정 사용량이 발생할 수 있습니다.`

const collaborationHelp = `Ollacode · 협업 선택
Duo · /duo plan 요청 또는 /duo sprint 요청 · 설계와 검토
duo-mcp · 외부 MCP 클라이언트에 Duo 제공
Trio · /trio plan 요청 또는 /trio sprint 요청 · 세 CLI 협업
Team · /team auto 목표 또는 /team start A | B | C · 별도 Git 작업 트리에서 구현 후 검토·적용
/team show ID → /team apply ID · 통합 변경 확인 후 적용`

func bundledSkills() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Dir(exe)
	if filepath.Base(dir) == "dist" || filepath.Base(dir) == "bin" {
		dir = filepath.Dir(dir)
	}
	return filepath.Join(dir, "skills")
}

func standalone(ctx context.Context, h config.Home, dir string, argv []string, in io.Reader, out, diag io.Writer) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name, args := argv[0], argv[1:]
	arg := strings.Join(args, " ")
	bad := errors.New("명령과 인수를 확인하세요 · --help")
	switch name {
	case "--version", "-v", "collab", "doctor", "setup":
		if slices.Equal(argv, []string{"doctor", "--compat"}) {
			name = "setup"
		} else if len(args) != 0 {
			return "", bad
		}
		switch name {
		case "--version", "-v":
			return version, nil
		case "collab":
			return collaborationHelp, nil
		default:
			return diagnostics(ctx, h, dir, name)
		}
	case "update":
		if len(args) > 0 && slices.Contains([]string{"install", "migrate", "upgrade", "rollback", "recover", "native-status"}, args[0]) {
			return nativeUpdate(ctx, h, dir, args)
		}
		root := filepath.Join(h.Dir(), "updates")
		if slices.Equal(args, []string{"github"}) {
			return "GitHub 자동 설치에는 신뢰한 공개키가 필요합니다. update github 공개키.pem", nil
		}
		if len(args) > 0 && (args[0] == "github" || args[0] == "off" || args[0] == "watch") {
			policy, err := h.Policy("ollama")
			if err != nil {
				return "", err
			}
			if policy.HasSandbox || policy.Denied("read") || policy.Denied("write") || policy.Denied("edit") {
				return "", errors.New("업데이트 설정 권한이 없습니다.")
			}
			return update.Configure(root, dir, args)
		}
		if len(args) == 0 || slices.Equal(args, []string{"status"}) {
			var state struct{ Channel struct{ File string } }
			f, e := os.Open(filepath.Join(root, "state.json"))
			if e == nil {
				defer f.Close()
				e = json.NewDecoder(io.LimitReader(f, 2_000_000)).Decode(&state)
			}
			if e != nil && !os.IsNotExist(e) {
				return "", e
			}
			channel := state.Channel.File
			if channel == "" {
				channel = "꺼짐"
			}
			return "Go " + version + " · npm 자동 업데이트 채널 " + channel, nil
		}
		base, _, _ := strings.Cut(version, "-")
		if len(args) == 3 && args[0] == "check" && args[1] == "--base-version" {
			base = args[2]
		} else if !slices.Equal(args, []string{"check"}) {
			return "", errors.New("update status | check --base-version 정식버전 | native-status | install 배포폴더 공개키.pem | upgrade 배포폴더 | upgrade --github 버전 | rollback | recover")
		}
		v, err := update.Check(ctx, root, base)
		if err != nil {
			return "", err
		}
		if v == "" {
			return "최신 상태", nil
		}
		return "업데이트 후보 " + v + " · 서명 검증 완료 · 미설치", nil
	case "trust":
		if len(args) > 1 {
			return "", bad
		}
		return h.Trust(dir, arg)
	case "usage":
		if len(args) > 1 {
			return "", bad
		}
		return h.Usage(dir, arg)
	}
	policy, err := h.Policy("ollama")
	if err != nil {
		return "", err
	}
	if policy.HasSandbox {
		return "", errors.New("샌드박스 정책으로 제한된 명령입니다.")
	}
	m := &chat{ctx: ctx, media: &media{home: h, dir: dir}}
	switch name {
	case "study":
		if len(args) != 0 || policy.Denied("write") {
			return "", bad
		}
		return study(ctx, dir, in, out)
	case "mail":
		if len(args) < 3 || policy.Denied("write") {
			return "", bad
		}
		return team.Post(h, dir, args[0], args[1], strings.Join(args[2:], " "))
	case "project-check", "checkpoint", "diff", "isolate", "skills", "mcp", "queue", "service", "sandbox", "trio":
		if policy.Denied("read") {
			return "", errors.New("파일 읽기 제한")
		}
	default:
		return "", bad
	}
	switch name {
	case "project-check":
		if len(args) != 0 {
			return "", bad
		}
		return inspectProject(ctx, dir, 150000)
	case "checkpoint":
		action, id := splitArg(arg)
		if action != "list" && action != "" && (policy.Denied("write") || policy.Denied("edit")) {
			return "", errors.New("Git 변경 제한")
		}
		if action != "restore" && id != "" {
			return "", bad
		}
		return m.checkpoint(ctx, action, id)
	case "diff":
		staged := len(args) > 0 && args[0] == "--staged"
		if staged {
			arg = strings.Join(args[1:], " ")
		}
		if arg != "" && !filepath.IsLocal(arg) {
			return "", bad
		}
		return gitDiff(ctx, dir, filepath.Clean(arg), staged)
	case "isolate":
		if len(args) != 1 || policy.Denied("shell") {
			return "", bad
		}
		result, err := verify.Isolated(ctx, dir, args[0])
		if err != nil {
			return "", err
		}
		if !result.OK {
			return "", errors.New("FAIL · " + result.Log)
		}
		return "PASS · " + result.Log, nil
	}
	loaded, err := h.Load(dir, false)
	if err != nil {
		return "", err
	}
	for _, w := range loaded.Warnings {
		fmt.Fprintln(diag, w)
	}
	m.ext = &extensions{cfg: loaded.Config, client: &provider.Client{Home: h, Start: provider.Start}}
	switch name {
	case "skills":
		m.loadSkills()
		list := m.ext.registry.List()
		if arg != "" {
			list = m.ext.registry.Search(arg, 30)
		}
		var b strings.Builder
		for _, s := range list {
			fmt.Fprintf(&b, "%s [%s] %s\n", s.Name, s.Source, s.Description)
		}
		return fmt.Sprintf("%s총 %d개", b.String(), len(list)), nil
	case "mcp":
		return m.standaloneMCP(args, policy)
	}
	m.usage.limit, err = configuredBudget(loaded.Config)
	if err != nil {
		return "", err
	}
	if name == "service" || name == "queue" {
		action, _ := splitArg(arg)
		if !slices.Contains([]string{"", "status", "list", "show"}, action) && (policy.Denied("write") || policy.Denied("shell")) {
			return "", errors.New("백그라운드 작업 제한")
		}
		return m.service(ctx, name, arg)
	}
	if strings.TrimSpace(arg) == "" || name == "sandbox" && len(args) < 3 {
		return "", bad
	}
	var result string
	_, err = h.Track(ctx, dir, name, m.usage.limit, func(s string) { fmt.Fprintln(diag, s) }, func(ctx context.Context) error {
		var e error
		if name == "sandbox" {
			result, e = m.sandboxReview(ctx, args[0], args[1], strings.Join(args[2:], " "), nil)
		} else {
			result, e = m.ext.trio(ctx, dir, arg, false)
		}
		return e
	})
	return result, err
}

func (m *chat) standaloneMCP(args []string, policy config.Policy) (string, error) {
	if policy.Denied("mcp") {
		return "", errors.New("MCP 정책 제한")
	}
	action := "list"
	if len(args) > 0 {
		action, args = args[0], args[1:]
	}
	switch action {
	case "ls":
		action = "list"
	case "--help", "-h":
		action = "help"
	case "rm":
		action = "remove"
	}
	bad := errors.New("mcp help 에서 사용법을 확인하세요.")
	h, dir := m.media.home, m.media.dir
	servers := m.ext.cfg.Get("mcpServers")
	switch action {
	case "help":
		return `MCP 명령
  mcp list | presets | get 이름
  mcp add 이름 [-s user|project] [-e KEY=VALUE] -- 명령 [인자...]
  mcp add 이름 --url URL [-H 헤더] [-t sse]
  mcp import [all|claude|codex|agy] [이름...] [-s user|project]
  mcp remove|enable|disable 이름... [-s user|project]
  mcp essential 이름 [on|off] [-s user|project]
  connect, reconnect, stop은 대화형 모드에서 지원합니다.`, nil
	case "list", "presets", "get":
		if action == "get" && len(args) != 1 || action != "get" && len(args) != 0 {
			return "", bad
		}
		m.ext.manager = mcp.New(mcp.Options{})
		defer m.ext.manager.Close()
		if _, err := m.mcpCommand("mcp", strings.Join(append([]string{action}, args...), " ")); err != nil {
			return "", err
		}
		return m.panel.title + "\n" + strings.Join(m.panel.lines, "\n"), nil
	case "connect", "reconnect", "stop", "disconnect":
		return "대화형 모드에서만 사용할 수 있습니다.", nil
	}
	if policy.Denied("write") {
		return "", errors.New("MCP 설정 쓰기 제한")
	}
	scope := "user"
	var add mcp.Addition
	if action == "add" {
		a, err := mcp.ParseAdd(args, dir)
		if err != nil {
			return "", err
		}
		scope, add = a.Scope, a
	} else {
		for i, word := range args {
			if word == "-s" || word == "--scope" {
				if i+1 >= len(args) {
					return "", bad
				}
				scope = args[i+1]
				args = slices.Delete(args, i, i+2)
				break
			}
		}
	}
	if scope != "user" && scope != "project" {
		return "", bad
	}
	if scope == "project" && !h.Trusted(dir) {
		return "", errors.New("신뢰된 프로젝트만 설정할 수 있습니다.")
	}
	switch action {
	case "add":
		return mcp.Add(h, add.Name, add.Definition, scope, dir)
	case "import":
		source := "all"
		if len(args) > 0 {
			source, args = args[0], args[1:]
		}
		sources, err := mcp.Discover(h, source, dir)
		if err != nil {
			return "", err
		}
		var added []string
		for _, src := range sources {
			for _, k := range src.Servers.Keys() {
				if servers.Get(k) != nil || slices.Contains(added, k) || len(args) > 0 && !slices.Contains(args, k) {
					continue
				}
				def := src.Servers.Get(k).Clone()
				if err = def.Set("disabled", true); err != nil {
					return "", err
				}
				if _, err = mcp.Add(h, k, def, scope, dir); err != nil {
					return "", err
				}
				added = append(added, k)
			}
		}
		return fmt.Sprintf("비활성으로 가져옴 · %d개 %s", len(added), strings.Join(added, " ")), nil
	case "enable", "disable", "essential", "remove":
		if len(args) == 0 {
			return "", bad
		}
		flag, on := "disabled", action == "disable"
		if action == "essential" {
			if len(args) > 2 || len(args) == 2 && args[1] != "on" && args[1] != "off" {
				return "", bad
			}
			flag, on = "essential", len(args) == 1 || args[1] == "on"
			args = args[:1]
		}
		for _, k := range args {
			if k == "" || servers.Get(k) == nil {
				return "", fmt.Errorf("알 수 없는 서버 · %s", k)
			}
		}
		for _, k := range args {
			var err error
			if action == "remove" {
				err = mcp.Remove(h, k, scope, dir)
			} else {
				err = mcp.SetFlag(h, k, flag, on, servers.Get(k), scope, dir)
			}
			if err != nil {
				return "", err
			}
		}
		return action + " · " + strings.Join(args, ", "), nil
	default:
		return "", bad
	}
}
