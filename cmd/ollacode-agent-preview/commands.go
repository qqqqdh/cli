package main

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/session"
	ui "github.com/qqqqdh/ollacode/internal/ui/text"
)

func (m *chat) dispatch(text string) (tea.Cmd, error) {
	if text == "/" {
		text = "/help"
	}
	name, arg := splitArg(text[1:])
	c := lookup(name)
	if c == nil {
		if cmd, ok, err := m.dispatchSkill(name, arg); ok {
			return cmd, err
		}
		return nil, errors.New("명령을 찾을 수 없습니다. /help 에서 목록을 확인하세요.")
	}
	if c.run == nil {
		return nil, fmt.Errorf("/%s · Go 미리보기 미지원 · /help %s", name, name)
	}
	if err := m.privateGate(name, arg); err != nil {
		return nil, err
	}
	if cmd, handled := m.privateAskGate(name, arg, func() (tea.Cmd, error) {
		return m.execCommand(c, name, arg)
	}); handled {
		return cmd, nil
	}
	return m.execCommand(c, name, arg)
}

func (m *chat) execCommand(c *command, name, arg string) (tea.Cmd, error) {
	if m.ext != nil && m.ext.source != "ollama" && (name == "model" || name == "models" || name == "compact" || name == "think" || name == "image") {
		return nil, errors.New("로컬 모델 전용 명령입니다. /provider ollama 로 전환하세요.")
	}
	if arg != "" {
		switch name {
		case "exit", "clear", "undo", "sessions", "attachments", "archive", "retry":
			return nil, fmt.Errorf("사용법 · /%s", name)
		}
	}
	return c.run(m, name, arg)
}

func localCommand(m *chat, name, arg string) (tea.Cmd, error) {
	if m.ext != nil && m.ext.source != "ollama" && (name == "recover" || name == "resume" || name == "archive") {
		return nil, errors.New("저장된 대화가 외부에 전송되지 않도록 /provider ollama 로 전환 후 복구하세요.")
	}
	if m.media != nil && len(m.media.staged) > 0 && arg != "" && name == "recover" {
		return nil, errors.New("대화 전환 전에 Ctrl+G로 대기 이미지를 제거하세요.")
	}
	if name == "resume" || name == "archive" || name == "fork" {
		if err := m.canSwitch(); err != nil {
			return nil, err
		}
	}
	return nil, m.local(jscompat.Trim("/" + name + " " + arg))
}
func imagesCommand(m *chat, name, arg string) (tea.Cmd, error) {
	return m.imageCommand(jscompat.Trim("/" + name + " " + arg))
}
func pendingCommand(m *chat, _, arg string) (tea.Cmd, error) {
	if arg != "" {
		if err := m.turns.Command(arg); err != nil {
			return nil, err
		}
		return m.start(), nil
	}
	m.note = fmt.Sprintf("예약 %d건", len(m.turns.Items))
	for i, s := range m.turns.Items {
		m.note += fmt.Sprintf("\n%d · %s", i+1, jscompat.OneLine(s, 80))
	}
	return nil, nil
}
func exitCommand(m *chat, _, _ string) (tea.Cmd, error) {
	return m.closeChat(), nil
}

func clearCommand(m *chat, _, _ string) (tea.Cmd, error) {
	if err := m.canSwitch(); err != nil {
		return nil, err
	}
	if m.history != nil {
		if m.history.dirty {
			if err := m.save(); err != nil {
				return nil, err
			}
		}
		m.history.doc = session.New(m.a.Dir, m.a.Model)
	}
	if m.a != nil {
		m.a.Messages = slices.Clone(m.a.Messages[:1])
		m.a.Checkpoint = nil
	}
	m.resetBranch()
	m.transcript = ""
	m.note = "새 대화를 시작합니다."
	return nil, nil
}

var actions = map[string]string{"home": "home", "history": "transcript", "search": "find", "logs": "logs", "progress": "progress"}

func (m *chat) bind(arg string) error {
	fields := strings.Fields(strings.ToLower(arg))
	bad := errors.New("/bind F2~F12 home|history|search|logs|progress|off")
	if len(fields) != 2 {
		return bad
	}
	key, value := fields[0], fields[1]
	n, err := strconv.Atoi(strings.TrimPrefix(key, "f"))
	if err != nil || n < 2 || n > 12 || key != "f"+strconv.Itoa(n) {
		return bad
	}
	if value == "off" {
		delete(m.bindings, key)
	} else {
		if actions[value] == "" {
			return bad
		}
		if m.bindings == nil {
			m.bindings = map[string]string{}
		}
		m.bindings[key] = value
	}
	m.note = "현재 실행에 적용 · " + strings.ToUpper(key) + " " + value
	return nil
}

func (m *chat) state() string {
	if m.current != nil {
		if !m.turns.Accepts(m.current) {
			return "중단 중"
		}
		return "응답 중"
	}
	if m.turns.Paused {
		return "보류"
	}
	return "대기"
}

func (m *chat) summary() []string {
	lines := []string{fmt.Sprintf("%s · 예약 %d건", m.state(), len(m.turns.Items))}
	if m.a != nil {
		model := "Ollama · " + m.a.Model
		if m.ext != nil && m.ext.source != "ollama" {
			model = m.ext.source + " · " + m.ext.cfg.Get("providerModels").Get(m.ext.source).Text()
		}
		lines = append(lines, model, fmt.Sprintf("문맥 한도 %d · 도구 %d개", m.a.Config.NumCtx, len(m.a.Tools)))
		// The worker owns message history and accounting during a turn.
		if m.current == nil {
			lines = append(lines, fmt.Sprintf("누적 토큰 · 입력 %d · 출력 %d", m.a.Stats.Input, m.a.Stats.Output))
		}
	}
	if m.history != nil {
		lines = append(lines, "암호화 저장 · /sessions")
	}
	return lines
}

func showCommand(m *chat, name, arg string) (tea.Cmd, error) {
	var lines []string
	title := "/" + name
	switch name {
	case "help":
		title = "명령 안내 · F1 홈"
		if arg != "" {
			title = "명령 사용법"
			if c := lookup(strings.TrimPrefix(arg, "/")); c != nil && c.run == nil {
				title += " · 미지원"
			}
		}
		m.panel = &page{title: title, help: true, topic: arg}
		return nil, nil
	case "home", "start":
		title = "홈 · Go 미리보기"
		if m.a != nil {
			lines = append(lines, ui.CompactPath(clean(m.a.Dir), m.cols()))
		}
		lines = append(lines, m.summary()...)
		lines = append(lines, "", "다음 작업")
		for _, key := range []string{"resume", "tools", "pending", "help", "keys"} {
			c := lookup(key)
			if key == "resume" && m.history == nil {
				continue
			}
			lines = append(lines, ui.PadEnd("/"+c.name, 11)+c.desc)
		}
	case "keys", "bind":
		if name == "bind" && arg != "" {
			return nil, m.bind(arg)
		}
		lines = []string{"F1 홈 · / 명령 · Tab 명령 완성", "↑↓ 입력 기록 · Ctrl+R 검색", "Alt+Enter 줄바꿈 · Ctrl+U 초안 지우기", "Ctrl+F 대화 검색 · Ctrl+O 도구 기록", "Enter 전송·예약 · Tab 끼어들기", "Esc 중단 · Ctrl+P 보류 · Ctrl+X 전체 취소", "Ctrl+G 이미지 관리 · Ctrl+D 종료", "PgUp/PgDn 기록 · End 복귀", "/bind F2~F12 home|history|search|logs|progress|off", "현재 실행에만 적용"}
		for i := 2; i <= 12; i++ {
			k := "f" + strconv.Itoa(i)
			if v := m.bindings[k]; v != "" {
				lines = append(lines, strings.ToUpper(k)+" "+v)
			}
		}
	case "status", "progress":
		lines = m.summary()
		if m.current != nil && m.note != "" {
			lines = append(lines, m.note)
		}
		if name == "status" {
			lines = append(lines, m.extensionStatus())
		}
	case "changes":
		if arg != "" {
			return nil, errors.New("미리보기는 /changes로 최근 편집 한 건만 지원합니다.")
		}
		if m.current != nil {
			return nil, errors.New("응답이 끝난 뒤 변경을 확인하세요.")
		}
		if m.editor == nil || m.editor.last == nil {
			return nil, errors.New("표시할 편집이 없습니다.")
		}
		m.panel = &page{title: "최근 편집 · 읽기 전용", change: m.editor}
		return nil, nil
	case "config":
		if m.media != nil {
			lines = append(lines, m.media.home.UserConfig())
		}
	case "tools":
		if m.ext != nil && m.current == nil && !m.ext.fast && m.ext.mode != "설계" {
			for key, f := range m.ext.pins {
				if strings.Contains(strings.ToLower(key), strings.ToLower(arg)) {
					lines = append(lines, key+" · "+f.Tool.Description)
				}
			}
			slices.Sort(lines)
		}
		if m.a != nil {
			for _, t := range m.a.Tools {
				if m.ext != nil && m.ext.mode == "설계" && t.Name != "read_file" {
					continue
				}
				s := t.Name + " · " + t.Description
				if strings.Contains(strings.ToLower(s), strings.ToLower(arg)) {
					lines = append(lines, s)
				}
			}
		}
		if len(lines) == 0 {
			lines = append(lines, "표시할 도구가 없습니다.")
		}
	case "transcript", "find", "logs":
		if name == "transcript" && arg == "" {
			lines = strings.Split(m.transcript, "\n")
			break
		}
		if m.current != nil {
			return nil, errors.New("응답이 끝난 뒤 기록을 검색하세요.")
		}
		if m.a != nil {
			for i, msg := range slices.Backward(m.a.Messages) {
				role := msg.Get("role").Text()
				if name == "logs" && role != "tool" || name != "logs" && role != "user" && role != "assistant" {
					continue
				}
				body := session.Mask(clean(msg.Get("content").Text()))
				if body == "" || !strings.Contains(strings.ToLower(body), strings.ToLower(arg)) {
					continue
				}
				if role == "tool" {
					role = msg.Get("tool_name").Text()
				}
				lines = append(lines, fmt.Sprintf("#%d · %s", i, role), body, "")
			}
		}
		if len(lines) == 0 {
			lines = append(lines, "일치하는 기록이 없습니다.")
		}
	}
	m.panel = &page{title: title, lines: lines, topic: arg}
	if name == "find" || name == "logs" {
		m.panel.filter = name
	}
	return nil, nil
}
