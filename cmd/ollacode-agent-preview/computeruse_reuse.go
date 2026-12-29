package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
	"weak"
)

// One volatile entry. No raw requests, window handles, labels, or values.
type desktopRecipeStep struct{ Index, Start, End, Slot int }
type desktopRecipe struct {
	owner weak.Pointer[chat]
	key   [32]byte
	until time.Time
	steps []desktopRecipeStep
}

var recentDesktop struct {
	sync.Mutex
	entry desktopRecipe
}

func desktopKey(source, goal string, b *desktopBinding) [32]byte {
	shape, slots := recipeSlots(goal)
	data, _ := json.Marshal([]any{source, shape, len(slots), b.window, b.tab, b.choices})
	return sha256.Sum256(data)
}

func (m *chat) rememberDesktop(key [32]byte, goal string, b *desktopBinding, p desktopPlan) {
	if riskyDesktop.MatchString(goal) {
		return
	}
	_, slots := recipeSlots(goal)
	used := 0
	entry := desktopRecipe{weak.Make(m), key, time.Now().Add(10 * time.Minute), nil}
	for _, a := range p.Actions {
		i := slices.IndexFunc(b.choices, func(c desktopChoice) bool { return c.Label == a["control"] && c.Action == a["action"] })
		if i < 0 || riskyDesktop.MatchString(b.choices[i].Label) {
			return
		}
		s := desktopRecipeStep{Index: i}
		if text, ok := a["text"].(string); ok {
			if len(slots) > 0 {
				if used >= len(slots) || goal[slots[used][0]:slots[used][1]] != text {
					return
				}
				used++
				s.Slot = used
			} else {
				s.Start = strings.Index(goal, text)
				if s.Start < 0 || text == "" {
					return
				}
				s.End = s.Start + len(text)
			}
		}
		entry.steps = append(entry.steps, s)
	}
	if used != len(slots) {
		return
	}
	recentDesktop.Lock()
	recentDesktop.entry = entry
	recentDesktop.Unlock()
}

func (m *chat) recallDesktop(key [32]byte, goal string, b *desktopBinding) (desktopPlan, bool) {
	recentDesktop.Lock()
	e := recentDesktop.entry
	recentDesktop.Unlock()
	if e.owner.Value() != m || key != e.key || time.Now().After(e.until) {
		return desktopPlan{}, false
	}
	p := desktopPlan{Window: b.room}
	_, slots := recipeSlots(goal)
	for _, s := range e.steps {
		if s.Slot > 0 {
			if s.Slot > len(slots) {
				return desktopPlan{}, false
			}
			s.Start, s.End = slots[s.Slot-1][0], slots[s.Slot-1][1]
		}
		if s.Index < 0 || s.Index >= len(b.choices) || s.Start < 0 || s.End > len(goal) || s.End < s.Start {
			return desktopPlan{}, false
		}
		c := b.choices[s.Index]
		a := map[string]any{"action": c.Action, "control": c.Label}
		if c.Action == "set" {
			a["text"] = goal[s.Start:s.End]
		}
		p.Actions = append(p.Actions, a)
	}
	raw, _ := json.Marshal(p)
	p, err := decodeDesktopPlan(string(raw), false)
	return p, err == nil && b.resolve(&p) == nil && verifyBoundIntent(goal, b, p) == nil
}

type preferLocalDesktop struct{}

var emptyDesktop = errors.New("빈 계획입니다")

func (m *chat) numberedPlan(ctx context.Context, b *desktopBinding, goal string, local bool) (desktopPlan, error) {
	var p desktopPlan
	if ctx.Err() != nil {
		return p, ctx.Err()
	}
	if err := m.desktopPolicy(true); err != nil {
		return p, err
	}
	if local {
		ctx = context.WithValue(ctx, preferLocalDesktop{}, true)
	}
	ctx = context.WithValue(ctx, desktopBindingKey{}, b)
	ask := func(pin *desktopBinding, hint string) (desktopPlan, error) {
		if err := ctx.Err(); err != nil {
			return desktopPlan{}, err
		}
		if err := m.desktopPolicy(true); err != nil {
			return desktopPlan{}, err
		}
		prompt := pin.prompt(goal)
		if local {
			prompt = pin.ollamaPrompt(goal)
		}
		plan, err := m.makeDesktopPlan(context.WithValue(ctx, desktopBindingKey{}, pin), hint+prompt, false)
		if err == nil {
			err = pin.resolve(&plan)
		}
		return plan, err
	}
	p, err := ask(b, "")
	if local && errors.Is(err, emptyDesktop) {
		n := 0
		for _, c := range b.choices {
			if c.Action == "set" {
				n++
			}
		}
		if n == 1 {
			p, err = ask(b, "One writable input. Use its ID for text replacement.\n")
		}
	}
	if err != nil {
		return p, err
	}
	if err = verifyBoundIntent(goal, b, p); err != nil {
		return p, err
	}
	fields := map[string]bool{}
	ambiguous := false
	for _, s := range p.Actions {
		if s["action"] == "set" {
			name := s["control"].(string)
			fields[name] = true
			ambiguous = ambiguous || labelPosition(desktopBody(goal), name) < 0
		}
	}
	if local && len(fields) > 1 && ambiguous {
		reversed := *b
		reversed.choices = slices.Clone(b.choices)
		slices.Reverse(reversed.choices)
		second, e := ask(&reversed, "")
		if e != nil {
			return p, e
		}
		if !reflect.DeepEqual(p, second) {
			return p, errors.New("입력란과 값의 연결이 두 계획에서 다릅니다. 입력란 이름을 명시하세요")
		}
	}
	return p, nil
}

func (m *chat) selectDesktop(ctx context.Context, b *desktopBinding, goal string, auto bool) (desktopPlan, error) {
	source := m.ext.source
	if auto {
		if !privateLoopback(m.ext.cfg.Get("ollamaHost").Text()) || privateCloud(m.a.Model) {
			return desktopPlan{}, errors.New("--auto에는 로컬 Ollama 모델이 필요합니다")
		}
		source = "ollama"
	}
	request := func(target string) (desktopPlan, error) {
		data, _ := json.MarshalIndent(b.choices, "", "  ")
		if !m.confirmTurn(m.current, "computeruse · "+target+"에 요청과 후보 전송", string(data)) {
			return desktopPlan{}, context.Canceled
		}
		return m.numberedPlan(ctx, b, goal, target == "ollama")
	}
	plan, err := request(source)
	if err != nil && auto && m.ext.source != "ollama" && ctx.Err() == nil && !errors.Is(err, context.Canceled) {
		if e := m.desktopPolicy(true); e != nil {
			return desktopPlan{}, e
		}
		if !m.confirmTurn(m.current, "computeruse · 외부 계획 전환", fmt.Sprintf("Ollama 계획 실패 · %s에 요청을 보낼까요?\n%q", m.ext.source, goal)) {
			return desktopPlan{}, context.Canceled
		}
		return request(m.ext.source)
	}
	return plan, err
}
