package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/qqqqdh/ollacode/internal/provider"
)

const compactDesktopPrompt = `No tools. Only minified JSON [window,step,...]. Use exact window name and labels. Steps: ["set",label,stringValue] or ["invoke",button]. Preserve order, no extra actions. Unsupported: []. Request:
`

func (m *chat) externalDesktopPlan(ctx context.Context, goal string, physical bool) (desktopPlan, error) {
	x := m.ext
	if x.client == nil || len(m.media.active) > 0 {
		return desktopPlan{}, errors.New("외부 CLI 연결과 이미지 첨부 여부를 확인하세요")
	}
	prompt := compactDesktopPrompt
	binding, _ := ctx.Value(desktopBindingKey{}).(*desktopBinding)
	if !physical && binding != nil {
		prompt = numberedPlanner
	}
	if physical {
		prompt = desktopPlanner + " Output only minified JSON with window and actions. Allowed action objects: click(x,y), drag(x,y,to_x,to_y), scroll(x,y,steps), key(text), pointclick(control), invoke(control). Include action name in action. Request:\n"
	}
	result, err := x.client.Run(ctx, x.source, provider.Request{
		Access: provider.Model, Dir: m.media.dir, Prompt: prompt + goal,
		Model: x.cfg.Get("providerModels").Get(x.source).Text(), Effort: x.cfg.Get("providerEfforts").Get(x.source).Text(),
	})
	if err != nil {
		return desktopPlan{}, err
	}
	in, out := result.Counts(x.source)
	m.a.Stats.Turns++
	m.a.Stats.Input += in
	m.a.Stats.Output += out
	raw := strings.TrimSpace(result.Text)
	if strings.HasPrefix(raw, "```json\n") && strings.HasSuffix(raw, "\n```") {
		raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(raw, "```json\n"), "```"))
	}
	if physical {
		return decodeDesktopPlan(raw, true)
	}
	if binding != nil {
		return binding.decode(raw)
	}
	return compactDesktopPlan(raw)
}

// Expand only a closed set of operations, then use the ordinary plan validator.
func compactDesktopPlan(raw string) (desktopPlan, error) {
	bad := errors.New("외부 계획 형식 오류 · 창과 입력란 이름을 정확히 지정하세요")
	var parts []any
	if json.Unmarshal([]byte(raw), &parts) != nil || len(parts) < 2 || len(parts) > 13 {
		return desktopPlan{}, bad
	}
	var p desktopPlan
	p.Window, _ = parts[0].(string)
	for _, part := range parts[1:] {
		step, ok := part.([]any)
		if !ok || len(step) < 2 {
			return desktopPlan{}, bad
		}
		a := map[string]any{"action": step[0], "control": step[1]}
		switch {
		case step[0] == "set" && len(step) == 3:
			if _, ok := step[2].(string); !ok {
				return desktopPlan{}, bad
			}
			a["text"] = step[2]
		case step[0] == "invoke" && len(step) == 2:
		default:
			return desktopPlan{}, bad
		}
		p.Actions = append(p.Actions, a)
	}
	data, err := json.Marshal(p)
	if err != nil {
		return desktopPlan{}, err
	}
	return decodeDesktopPlan(string(data), false)
}
