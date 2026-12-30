package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/computeruse"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/ollama"
)

const desktopPlanner = "Translate the user's Windows UI request into an ordered JSON plan. window is only the target window name from the request. One step per action. Keep literal values and exact coordinates. Never invent coordinates or add actions. Use key with text for each key or chord (e.g. ctrl+a). Scroll down uses negative steps, up positive. For drag use x,y,to_x,to_y. For set use the exact field label in control and replacement in text. For invoke use the button label in control. If unsupported return an empty actions array."

type desktopPlan struct {
	Window  string           `json:"window"`
	Actions []map[string]any `json:"actions"`
}

// Private to the synchronous plan executor. Tool arguments cannot opt into a batch.
type desktopBatchKey struct{}
type desktopBatch struct {
	expected                string
	plan                    desktopPlan
	identity, title, window string
	step                    int
	tab                     string
}

func (b *desktopBatch) acceptTab(tab string) bool {
	if b.tab != "" && b.tab != tab {
		return false
	}
	b.tab = tab
	return true
}

func (b *desktopBatch) bind(raw string, confirm func(string) bool) (string, error) {
	token, err := matchWindow(raw, b.plan.Window)
	if err != nil {
		return "", err
	}
	var list []struct{ Window, Title, Identity string }
	if json.Unmarshal([]byte(raw), &list) != nil {
		return "", errors.New("창 목록 오류")
	}
	for _, w := range list {
		if w.Window != token {
			continue
		}
		if b.expected != "" && b.identity == "" && token != b.expected {
			return "", errors.New("계획 생성 중 대상 창 변경")
		}
		if w.Identity == "" || (b.identity != "" && w.Identity != b.identity) {
			return "", errors.New("대상 창이 교체되어 중단했습니다")
		}
		if b.window == "" || w.Title != b.title {
			data := desktopSummary(b.plan.Actions[b.step:])
			body := fmt.Sprintf("창 %q · 컨트롤 조회 및 입력란 전체 교체\n%s", w.Title, data)
			if b.identity != "" {
				body = fmt.Sprintf("이전 창 %q · 대상 변경 또는 버튼 실행 후 재확인\n", b.title) + body
			}
			if !confirm(body) {
				return "", errors.New("computeruse 취소")
			}
		}
		b.identity, b.title, b.window = w.Identity, w.Title, w.Window
		selected, _ := json.Marshal([]struct{ Window, Title string }{{w.Window, w.Title}})
		return string(selected), nil
	}
	return "", errors.New("창 없음")
}

func (b *desktopBatch) covers(r computeruse.Request, label, role string) bool {
	if b == nil {
		return false
	}
	if r.Action == "windows" {
		return true
	} // bind filters locally before returning results.
	if b.window == "" || r.Window != b.window || b.step >= len(b.plan.Actions) {
		return false
	}
	if r.Action == "inspect" {
		return true
	}
	s := b.plan.Actions[b.step]
	if r.Action != "set" || s["action"] != "set" || s["control"] != label || r.Text == nil || s["text"] != *r.Text || role != "edit" {
		return false
	}
	for _, word := range []string{"password", "login", "sign in", "delete", "send", "pay", "purchase", "confirm", "otp", "로그인", "비밀", "삭제", "전송", "결제", "구매", "인증", "동의"} {
		if strings.Contains(strings.ToLower(label+" "+b.title), word) {
			return false
		}
	}
	return true
}

func planFormat(physical bool) *jscompat.Value {
	names := []string{"set", "invoke"}
	if physical {
		names = append(computeruse.Actions(true), "invoke")
	}
	var variants []any
	for _, name := range names {
		variants = append(variants, computeruse.Schema(name, true))
	}
	schema, _ := jscompat.From(map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"window", "actions"},
		"properties": map[string]any{"window": map[string]string{"type": "string"}, "actions": map[string]any{
			"type": "array", "maxItems": 12, "items": map[string]any{"oneOf": variants},
		}},
	})
	return schema
}

// Resolve only a unique match. Never let the model supply handles or UI tokens.
func matchWindow(raw string, name string) (string, error) {
	var windows []struct{ Window, Title string }
	if json.Unmarshal([]byte(raw), &windows) != nil {
		return "", errors.New("창 목록 오류")
	}
	var matches []string
	for _, w := range windows {
		if strings.Contains(strings.ToLower(w.Title), strings.ToLower(name)) {
			matches = append(matches, w.Window)
		}
	}
	if name == "" || len(matches) != 1 {
		return "", fmt.Errorf("창 %q 일치 %d개 · 고유한 창 제목을 지정하세요", name, len(matches))
	}
	return matches[0], nil
}

func matchControl(raw, label, action string) (string, error) {
	var snapshot struct {
		Partial  bool
		Controls []struct {
			Label, Control string
			Actions        []string
		}
	}
	if json.Unmarshal([]byte(raw), &snapshot) != nil || snapshot.Partial {
		return "", errors.New("불완전한 컨트롤 목록")
	}
	var matches []string
	if action == "pointclick" {
		action = "invoke"
	}
	for _, c := range snapshot.Controls {
		if c.Control != "" && strings.EqualFold(c.Label, label) && slices.Contains(c.Actions, action) {
			matches = append(matches, c.Control)
		}
	}
	if label == "" || len(matches) != 1 {
		return "", fmt.Errorf("컨트롤 %q 일치 %d개 · 이름과 지원 동작을 확인하세요", label, len(matches))
	}
	return matches[0], nil
}

func decodeDesktopPlan(raw string, physical bool) (desktopPlan, error) {
	var p desktopPlan
	if json.Unmarshal([]byte(raw), &p) != nil || strings.TrimSpace(p.Window) == "" || len(p.Actions) == 0 || len(p.Actions) > 12 {
		return p, errors.New("실행 가능한 계획이 없습니다. 창과 작업을 구체적으로 지정하세요")
	}
	p.Window = strings.TrimSpace(p.Window)
	// Check the whole plan before sending any input. Tokens are bound later.
	for _, step := range p.Actions {
		action, _ := step["action"].(string)
		if action != "invoke" && ((physical && !computeruse.Physical(action)) || (!physical && action != "set")) {
			return p, errors.New("모드와 맞지 않는 동작")
		}
		fields := computeruse.Schema(action, true)["required"].([]string)
		if len(fields) != len(step) {
			return p, errors.New("잘못된 단계 인자")
		}
		for _, k := range fields {
			if step[k] == nil {
				return p, errors.New("누락된 단계 인자")
			}
		}
		args := map[string]any{"window": "w0000000000000000"}
		for k, v := range step {
			if k != "action" {
				args[k] = v
			}
		}
		if !physical || action == "invoke" || action == "pointclick" {
			label, _ := step["control"].(string)
			if strings.TrimSpace(label) == "" {
				return p, errors.New("컨트롤 이름 누락")
			}
			args["control"] = "c0000000000000000"
		}
		data, _ := json.Marshal(args)
		if _, err := computeruse.Arguments(action, data); err != nil {
			return p, err
		}
	}
	return p, nil
}

// Only a complete local parse can claim an ordinary background request.
// Explicit local requests stay local even if parsing or loading fails.
func (m *chat) localDesktopPlan(goal string, physical bool) (desktopPlan, bool, error) {
	if physical {
		return desktopPlan{}, false, nil
	}
	op, rest := splitArg(goal)
	switch op {
	case "--run":
		p, err := desktopTemplate(m.media.home, rest, nil)
		return p, true, err
	case "--local":
		p, err := parseLocalDesktop(rest)
		return p, true, err
	}
	p, err := parseLocalDesktop(goal)
	return p, err == nil, nil
}

type locateKey struct{}

func (m *chat) runDesktopPlan(t *agent.Turn, physical bool, emit func(string, string)) (string, error) {
	a := m.a
	if !m.desktopPlanEnabled() || a.Execute == nil || !slices.ContainsFunc(a.Tools, isDesktopTool) {
		return "", errors.New("computeruse 사용 불가")
	}
	target, vision := strings.CutPrefix(t.Text, "Computer Use --vision ")
	where, locate := strings.CutPrefix(t.Text, "Computer Use --locate ")
	if err := m.desktopActionPolicy(!vision && !locate, true); err != nil {
		return "", err
	}
	if vision || locate {
		if locate {
			target = where
		}
		if err := m.desktopPolicy(false); err != nil {
			return "", err
		}
		ctx, cancel := computeruse.WatchPlan(t.Context)
		defer cancel()
		empty, _ := jscompat.From(map[string]string{})
		list := a.Execute(ctx, "computeruse_windows", empty)
		if list.Failed {
			return "", errors.New(list.Text)
		}
		id, err := matchWindow(list.Text, target)
		if err != nil {
			return "", err
		}
		args, _ := jscompat.From(map[string]string{"window": id})
		result := a.Execute(context.WithValue(ctx, locateKey{}, locate), "computeruse_screenshot", args)
		if result.Failed {
			return "", errors.New(result.Text)
		}
		emit("text", "비전 참고 정보 · "+result.Text)
		return "", nil
	}
	mode := "--background"
	if physical {
		mode = "--foreground"
	}
	goal := strings.TrimPrefix(t.Text, "Computer Use "+mode+" ")
	parent := t.Context
	if !physical {
		parent = computeruse.BackgroundPlan(parent)
	}
	ctx, cancel := computeruse.WatchPlan(parent)
	defer cancel()
	var reuse, auto, hit bool
	var key [32]byte
	var binding *desktopBinding
	if !physical {
		op, rest := splitArg(goal)
		reuse, auto = op == "--reuse", op == "--auto"
		if reuse || auto {
			goal = rest
		}
	}
	plan, local, err := m.localDesktopPlan(goal, physical)
	if !local {
		if err := m.desktopPolicy(true); err != nil {
			return "", err
		}
		if room, _, ok := strings.Cut(goal, "에서 "); !physical && ok && strings.TrimSpace(room) != "" {
			room = strings.TrimSpace(strings.TrimSuffix(room, " 창"))
			if err = computeruse.BackgroundPhase(ctx, "조회"); err != nil {
				return "", err
			}
			binding, err = m.discoverDesktop(ctx, room)
			if err != nil {
				return "", err
			}
			if err = computeruse.BackgroundPhase(ctx, "계획"); err != nil {
				return "", err
			}
			key = desktopKey(m.ext.source, goal, binding)
			binding.choices = filterDesktop(desktopBody(goal), binding.choices)
			if len(binding.choices) == 0 {
				return "", errors.New("사용할 수 있는 고유 후보가 없습니다")
			}
			ctx = context.WithValue(ctx, desktopBindingKey{}, binding)
			if reuse {
				plan, hit = m.recallDesktop(key, goal, binding)
			}
			if hit {
				if !m.confirmTurn(m.current, "computeruse · 계획 재사용", "앞선 실행 결과가 맞는지 확인하고 같은 계획을 다시 사용합니다.\n"+desktopSummary(plan.Actions)) {
					return "", context.Canceled
				}
				if err = m.desktopPolicy(true); err != nil {
					return "", err
				}
			} else {
				plan, err = m.selectDesktop(ctx, binding, goal, auto)
			}

		} else {
			plan, err = m.makeDesktopPlan(ctx, goal, physical)
		}
	} else {
		ctx = context.WithValue(ctx, desktopLocalKey{}, true)
	}
	if err != nil {
		return "", err
	}
	if !physical && !local {
		if err := verifyDesktopIntent(goal, plan); err != nil {
			return "", err
		}
	}
	if binding != nil {
		if err = computeruse.BackgroundPhase(ctx, "계획 검토"); err != nil {
			return "", err
		}
		if warning := mappingWarning(goal, binding.choices, plan); warning != "" {
			if !m.confirmTurn(t, "computeruse · 입력 대상 확인", warning) {
				return "", context.Canceled
			}
			if err = ctx.Err(); err != nil {
				return "", err
			}
			if err = m.desktopPolicy(true); err != nil {
				return "", err
			}
		}
	}
	n, err := executeDesktopPlan(ctx, a, plan, physical)
	body := fmt.Sprintf("창 %q · 입력 요청 %d/%d건 전송. 앱 결과를 확인하세요.", plan.Window, n, len(plan.Actions))
	if err != nil {
		body += " 중단 · " + err.Error()
	}
	if hit {
		body = "계획 재사용 · 모델 호출 0회 · " + body
	}
	if reuse && !hit && binding != nil && err == nil && n == len(plan.Actions) && ctx.Err() == nil {
		m.rememberDesktop(key, goal, binding, plan)
	}
	m.recordDesktopRun(ctx, plan, physical, n, err)
	if local {
		body = "로컬 실행 · 모델 호출 0회 · " + body
		status := "전송"
		if err != nil {
			status = "중단"
		}
		appendPair(m, "Computer Use 로컬 작업", fmt.Sprintf("로컬 실행 · 모델 호출 0회 · %d/%d건 전송 · %s", n, len(plan.Actions), status))
	} else {
		appendPair(m, t.Text, body)
	}
	emit("text", body)
	return "", err
}

func (m *chat) makeDesktopPlan(ctx context.Context, goal string, physical bool) (desktopPlan, error) {
	a := m.a
	if m.ext.source != "ollama" && ctx.Value(preferLocalDesktop{}) != true {
		return m.externalDesktopPlan(ctx, goal, physical)
	}
	if a.Ollama == nil {
		return desktopPlan{}, errors.New("Ollama 연결 필요")
	}
	msg := func(role, text string) *jscompat.Value {
		v, _ := jscompat.From(map[string]string{"role": role, "content": text})
		return v
	}
	limit := 768
	planner := desktopPlanner
	format := planFormat(physical)
	binding, _ := ctx.Value(desktopBindingKey{}).(*desktopBinding)
	if !physical && binding != nil {
		limit = desktopBudget(goal, binding)
		planner = ollamaDesktopPlanner
		format = binding.format()
	}
	if physical {
		planner += " For a physical mouse click on a named button use pointclick with the exact label. For semantic activation use invoke. Never estimate coordinates."
	}
	opts, _ := jscompat.From(map[string]any{"temperature": 0, "num_ctx": a.Config.NumCtx, "num_predict": limit})
	reply, err := a.Ollama.Complete(ctx, ollama.Request{Model: a.Model, Messages: []*jscompat.Value{msg("system", planner), msg("user", goal)}, Options: opts, KeepAlive: a.KeepAlive, Think: a.Think, Whole: true, Format: format})
	if err != nil {
		return desktopPlan{}, err
	}
	a.Stats.Input += reply.Input
	a.Stats.Output += reply.Output
	a.Stats.Turns++
	if !reply.Done {
		return desktopPlan{}, errors.New("계획 생성 중단")
	}
	if !physical && binding != nil {
		return binding.decode(reply.Text)
	}
	return decodeDesktopPlan(reply.Text, physical)
}

func executeDesktopPlan(ctx context.Context, a *agent.Agent, plan desktopPlan, physical bool) (int, error) {
	batch := &desktopBatch{plan: plan}
	if pin, ok := ctx.Value(desktopBindingKey{}).(*desktopBinding); ok {
		batch.tab = pin.tab
		batch.expected = pin.window
	}
	if !physical {
		ctx = context.WithValue(ctx, desktopBatchKey{}, batch)
	}
	call := func(name string, args map[string]any) (string, error) {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		v, err := jscompat.From(args)
		if err != nil {
			return "", err
		}
		if err := computeruse.BackgroundPhase(ctx, fmt.Sprintf("%d. %s", batch.step+1, name)); err != nil {
			return "", err
		}
		result := a.Execute(ctx, "computeruse_"+name, v)
		if result.Failed {
			return "", errors.New(result.Text)
		}
		return result.Text, nil
	}
	var window string
	for i, step := range plan.Actions {
		batch.step = i
		if i == 0 || !physical {
			if i > 0 && plan.Actions[i-1]["action"] == "invoke" {
				batch.window = ""
			}
			raw, err := call("windows", map[string]any{})
			if err != nil {
				return i, err
			}
			window, err = matchWindow(raw, plan.Window)
			if err != nil {
				return i, err
			}
		}
		action := step["action"].(string)
		args := map[string]any{"window": window}
		for k, v := range step {
			if k != "action" {
				args[k] = v
			}
		}
		if !physical || action == "invoke" || action == "pointclick" {
			snapshot, err := call("inspect", map[string]any{"window": window})
			// A newly loaded page may not have published its accessibility
			// subtree yet. Repeat only empty, complete, local reads.
			for tries := 0; !physical && err == nil && tries < 4; tries++ {
				var view struct {
					Partial  bool
					Controls []json.RawMessage
				}
				if json.Unmarshal([]byte(snapshot), &view) != nil || view.Partial || len(view.Controls) > 0 {
					break
				}
				select {
				case <-ctx.Done():
					return i, ctx.Err()
				case <-time.After(250 * time.Millisecond):
				}
				snapshot, err = call("inspect", map[string]any{"window": window})
			}
			if err != nil {
				return i, err
			}
			id, err := matchControl(snapshot, step["control"].(string), action)
			if err != nil {
				// A vision description is advisory only. Never turn approximate
				// coordinates from the screenshot into automatic physical input.
				if physical && action == "invoke" {
					hint, e := call("screenshot", map[string]any{"window": window})
					if e == nil {
						return i, fmt.Errorf("%w · 클릭 중단 · 비전 참고 정보 %q", err, hint)
					}
				}
				return i, err
			}
			args["control"] = id
		}
		if _, err := call(action, args); err != nil {
			return i, err
		}
		// Let the application's message loop handle this action. Never retry a write.
		if i+1 < len(plan.Actions) {
			select {
			case <-ctx.Done():
				return i + 1, ctx.Err()
			case <-time.After(150 * time.Millisecond):
			}
		}
	}
	return len(plan.Actions), nil
}
