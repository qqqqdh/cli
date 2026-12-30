package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// Preview-only command, kept out of builtins so the JS catalog parity holds.
// Macros share the Computer Use template store, so /computeruse --run name
// and /macro run name are the same task. Runs go through /computeruse --local
// and keep its approvals and the /private gate.
var macroCommand = command{"macro", "반복 작업 저장·재생 · /macro save 이름 명령 | run 이름 [--변수 값] | show | list | delete", true, runMacro}

var (
	macroVar = regexp.MustCompile(`\{([가-힣A-Za-z0-9_]{1,24})\}`)
	macroKey = regexp.MustCompile(`^[가-힣A-Za-z0-9_]{1,24}$`)
	// Steps a stored macro must never press or fill without a fresh request.
	macroRisky = regexp.MustCompile(`(?i)삭제|전송|송금|결제|구매|주문 확정|승인|동의|로그인|비밀번호|암호|인증|password|passcode|otp|delete|remove|send|submit|pay|purchase|checkout|confirm|approve|login|sign in`)
)

// Replaced in tests to see the exact /computeruse request.
var macroDispatch = func(m *chat, text string) (tea.Cmd, error) { return m.dispatch(text) }

// macroLastRun returns the last background Computer Use plan whose steps were
// all sent. It is wired to (*chat).lastCompletedDesktop when Computer Use
// 479e757 (claude/cu17) is integrated: see macro_last.go in the handoff.
var macroLastRun func(*chat) (desktopPlan, bool)

const macroUsage = "사용법 · /macro save 이름 명령 | /macro run 이름 [--변수 값] | /macro show 이름 | /macro list | /macro delete 이름"

func runMacro(m *chat, _ string, arg string) (tea.Cmd, error) {
	if m.ext == nil || m.media == nil {
		return nil, errors.New("대화 세션이 필요합니다.")
	}
	op, rest := splitArg(strings.TrimSpace(arg))
	switch op {
	case "list":
		return nil, m.desktopTemplates("--list", rest)
	case "delete":
		return nil, m.desktopTemplates("--delete", rest)
	case "save", "update":
		name, task := splitArg(rest)
		if op == "save" && (task == "" || strings.HasPrefix(task, "--")) {
			return nil, m.macroSaveLast(name, task)
		}
		p, err := parseLocalDesktop(task)
		if err != nil {
			return nil, err
		}
		if err := macroCheck(p); err != nil {
			return nil, err
		}
		if op == "update" {
			return nil, m.desktopTemplates("--update", name+" "+task)
		}
		if err := m.desktopTemplates("--save", name+" "+task); err != nil {
			return nil, err
		}
		if vars := macroVars(p); len(vars) > 0 {
			m.note = fmt.Sprintf("매크로 저장 완료 · 변수 %s · 실행 /macro run %s --%s 값", strings.Join(vars, ", "), name, vars[0])
		} else {
			m.note = "매크로 저장 완료 · 실행 /macro run " + name
		}
		return nil, nil
	case "show":
		p, err := desktopTemplate(m.media.home, rest, nil)
		if err != nil {
			return nil, fmt.Errorf("매크로를 읽을 수 없습니다 · %w", err)
		}
		lines := []string{"창 · " + p.Window}
		for i, s := range p.Actions {
			lines = append(lines, fmt.Sprintf("%d. %s", i+1, macroStep(s)))
		}
		if vars := macroVars(p); len(vars) > 0 {
			lines = append(lines, "변수 · "+strings.Join(vars, ", "))
		}
		m.panel = &page{title: "/macro " + rest, lines: lines}
		return nil, nil
	case "run":
		name, tail := splitArg(rest)
		values, err := macroArgs(tail)
		if err != nil {
			return nil, err
		}
		p, err := desktopTemplate(m.media.home, name, nil)
		if err != nil {
			return nil, fmt.Errorf("매크로를 읽을 수 없습니다 · %w", err)
		}
		filled, err := macroFill(p, values)
		if err != nil {
			return nil, err
		}
		text, err := macroText(filled)
		if err != nil {
			return nil, err
		}
		return macroDispatch(m, "/computeruse --local "+text)
	}
	return nil, errors.New(macroUsage)
}

// macroSaveLast offers the last completed plan for saving. Values are what was
// actually typed, so the user sees them and confirms; nothing is saved
// automatically. "--name value" turns that typed value into {name}.
func (m *chat) macroSaveLast(name, args string) error {
	if macroLastRun == nil {
		return errors.New("직전 성공 절차 저장은 Computer Use 통합(claude/cu17 479e757) 후 사용할 수 있습니다 · 지금은 /macro save 이름 명령")
	}
	if !templateName.MatchString(name) {
		return errors.New(macroUsage)
	}
	vars, err := macroArgs(args)
	if err != nil {
		return err
	}
	p, ok := macroLastRun(m)
	if !ok {
		return errors.New("저장할 직전 성공 절차가 없습니다 · 10분 안에 이 대화에서 모든 단계를 보낸 백그라운드 실행만 저장할 수 있습니다")
	}
	if err := macroCheck(p); err != nil {
		return err
	}
	// Replace each named value. A value that is not in the plan is a mistake.
	used := map[string]bool{}
	for _, s := range p.Actions {
		text, ok := s["text"].(string)
		if !ok {
			continue
		}
		for _, k := range slices.Sorted(maps.Keys(vars)) {
			if strings.Contains(text, vars[k]) {
				text = strings.ReplaceAll(text, vars[k], "{"+k+"}")
				used[k] = true
			}
		}
		s["text"] = text
	}
	for k := range vars {
		if !used[k] {
			return fmt.Errorf("직전 절차에 --%s 값이 없습니다", k)
		}
	}
	text, err := macroText(p)
	if err != nil {
		return err
	}
	lines := []string{"직전에 성공한 절차를 매크로 " + name + "(으)로 저장합니다", "창 · " + p.Window}
	for i, s := range p.Actions {
		lines = append(lines, fmt.Sprintf("%d. %s", i+1, macroStep(s)))
	}
	if v := macroVars(p); len(v) > 0 {
		lines = append(lines, "변수 · "+strings.Join(v, ", "))
	}
	lines = append(lines, "값은 실제로 입력한 그대로 저장됩니다 · 매번 바뀔 값은 --이름 값 으로 변수로 바꾸세요")
	m.panel = &page{title: "/macro save " + name, lines: lines, confirmLabel: "저장", confirm: func() tea.Cmd {
		if err := m.desktopTemplates("--save", name+" "+text); err != nil {
			m.note = err.Error()
		} else {
			m.note = "매크로 저장 완료 · 실행 /macro run " + name
		}
		return nil
	}}
	return nil
}

// macroCheck refuses steps that send, delete, pay or touch credentials.
func macroCheck(p desktopPlan) error {
	for _, s := range p.Actions {
		label, _ := s["control"].(string)
		if macroRisky.MatchString(label) || macroRisky.MatchString(p.Window) && s["action"] == "invoke" {
			return fmt.Errorf("전송·삭제·결제·인증과 관련된 단계는 매크로로 저장하지 않습니다 · %s", label)
		}
	}
	return nil
}

func macroVars(p desktopPlan) []string {
	var out []string
	for _, s := range p.Actions {
		text, _ := s["text"].(string)
		for _, g := range macroVar.FindAllStringSubmatch(text, -1) {
			if !slices.Contains(out, g[1]) {
				out = append(out, g[1])
			}
		}
	}
	return out
}

func macroStep(s map[string]any) string {
	label, _ := s["control"].(string)
	if s["action"] == "set" {
		text, _ := s["text"].(string)
		return fmt.Sprintf("%s에 %q 입력", label, text)
	}
	return label + " 클릭"
}

// macroArgs reads "--name value" pairs. A value may be a quoted JSON string.
func macroArgs(s string) (map[string]string, error) {
	values := map[string]string{}
	rest := strings.TrimSpace(s)
	for rest != "" {
		key, tail := splitArg(rest)
		name, ok := strings.CutPrefix(key, "--")
		if !ok || !macroKey.MatchString(name) {
			return nil, fmt.Errorf("변수는 --이름 값 형식으로 지정하세요 · %s", key)
		}
		tail = strings.TrimSpace(tail)
		var value string
		if strings.HasPrefix(tail, `"`) {
			dec := json.NewDecoder(strings.NewReader(tail))
			if err := dec.Decode(&value); err != nil {
				return nil, fmt.Errorf("--%s 의 따옴표 값을 확인하세요", name)
			}
			tail = tail[dec.InputOffset():]
		} else {
			value, tail = splitArg(tail)
		}
		if value == "" || len([]rune(value)) > 200 || strings.IndexFunc(value, unicode.IsControl) >= 0 {
			return nil, fmt.Errorf("--%s 값은 줄바꿈 없이 1~200자로 지정하세요", name)
		}
		if _, dup := values[name]; dup {
			return nil, fmt.Errorf("--%s 를 두 번 지정했습니다", name)
		}
		values[name] = value
		rest = strings.TrimSpace(tail)
	}
	return values, nil
}

// macroFill replaces every {name}. Missing and unused values are errors, so a
// typo never runs a step with a placeholder or silently drops a value.
func macroFill(p desktopPlan, values map[string]string) (desktopPlan, error) {
	vars := macroVars(p)
	for _, v := range vars {
		if _, ok := values[v]; !ok {
			return p, fmt.Errorf("변수 %s 값이 필요합니다 · --%s 값", v, v)
		}
	}
	for k := range values {
		if !slices.Contains(vars, k) {
			return p, fmt.Errorf("이 매크로에 없는 변수입니다 · --%s", k)
		}
	}
	out := desktopPlan{Window: p.Window}
	for _, s := range p.Actions {
		step := map[string]any{}
		for k, v := range s {
			step[k] = v
		}
		if text, ok := s["text"].(string); ok {
			step["text"] = macroVar.ReplaceAllStringFunc(text, func(m string) string { return values[m[1:len(m)-1]] })
		}
		out.Actions = append(out.Actions, step)
	}
	return out, nil
}

// macroText writes the local grammar and proves it parses back to the same plan.
func macroText(p desktopPlan) (string, error) {
	parts := make([]string, len(p.Actions))
	for i, s := range p.Actions {
		label, _ := s["control"].(string)
		if s["action"] == "set" {
			text, _ := s["text"].(string)
			b, _ := json.Marshal(text)
			parts[i] = label + "에 " + string(b) + " 입력"
		} else {
			parts[i] = label + " 클릭"
		}
	}
	text := p.Window + " 창에서 " + strings.Join(parts, "; ")
	back, err := parseLocalDesktop(text)
	if err != nil || !reflect.DeepEqual(back, p) {
		return "", errors.New("매크로를 실행 형식으로 바꿀 수 없어 중단했습니다")
	}
	return text, nil
}
