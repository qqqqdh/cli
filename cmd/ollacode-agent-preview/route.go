package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Preview-only command, kept out of builtins so the JS catalog parity holds.
// It recommends only. Local work runs after a confirmation; external work never
// starts from here.
var routeCommand = command{"route", "요청에 맞는 모델 추천과 예상 비용 · /route 요청 · 외부 자동 실행 없음", true, runRoute}

// Both are replaced in tests.
var routeInstalled = func(p, dir string) bool { return crossInstalled(p, dir) }
var routeTools = func(m *chat) (tools, known bool) {
	if m.a.Ollama == nil {
		return false, false
	}
	ctx, cancel := context.WithTimeout(m.ctx, time.Second)
	defer cancel()
	caps, ok := m.a.Ollama.Capabilities(ctx, m.a.Model)
	return slices.Contains(caps, "tools"), ok
}

var (
	routeDesign    = regexp.MustCompile(`(?i)설계|아키텍처|architecture|design|마이그레이션|migration`)
	routeTest      = regexp.MustCompile(`(?i)테스트|검증|예외 처리|test|coverage|edge case`)
	routeEdit      = regexp.MustCompile(`(?i)수정|고쳐|구현|추가해|리팩터|리팩토링|refactor|fix|implement|rewrite`)
	routeSummary   = regexp.MustCompile(`(?i)설명|요약|정리|summari[sz]e|explain`)
	routeTranslate = regexp.MustCompile(`(?i)번역|translate`)
)

// routeVerified reports whether the user recorded that this local model does
// this kind of request well enough, as config routeLocal: {"model": ["요약·설명"]}.
// "*" allows every kind. Measured on 12-30, llama3.1:8b met none of summary,
// explanation, translation or refactoring, so nothing is assumed by default.
// routeMeasured is evidence only, never a setting: local models that passed
// a kind in QA/results/go-skills/20261230-route-live (one sample per kind).
// /route mentions them; the user decides with routeLocal.
var routeMeasured = map[string][]string{"gemma3:4b": {"요약·설명", "번역"}}

func routeVerified(cfg *jscompat.Value, model, kind string) bool {
	for _, v := range cfg.Get("routeLocal").Get(model).Items() {
		if k := v.Text(); k == kind || k == "*" {
			return true
		}
	}
	return false
}

type routeChoice struct {
	name, model, status, cost string
	usable, local             bool
}

// routeTokens is a rough count: about 4 ASCII characters or 1.5 Korean
// characters per token. It is labelled as an estimate everywhere it is shown.
func routeTokens(s string) int {
	ascii, other := 0, 0
	for _, r := range s {
		if r < utf8.RuneSelf {
			ascii++
		} else {
			other++
		}
	}
	return ascii/4 + other*2/3 + 1
}

func runRoute(m *chat, _ string, arg string) (tea.Cmd, error) {
	goal := strings.TrimSpace(arg)
	if goal == "" {
		return nil, errors.New("사용법 · /route 요청")
	}
	if m.ext == nil {
		return nil, errors.New("대화 세션이 필요합니다.")
	}
	lines, local := m.routePlan(goal)
	m.panel = &page{title: "/route", lines: lines}
	if local && m.ext.source == "ollama" {
		m.panel.confirmLabel = "로컬에서 실행"
		m.panel.confirm = func() tea.Cmd {
			if err := m.turns.Submit(goal, false); err != nil {
				m.note = err.Error()
				return nil
			}
			return m.start()
		}
	}
	return nil, nil
}

// routePlan returns the report and whether the local model is recommended.
func (m *chat) routePlan(goal string) ([]string, bool) {
	x, dir := m.ext, m.media.dir
	tokens := routeTokens(goal)
	attached := 0
	for _, ref := range mentionsIn(goal) {
		// Size only, inside the project. Nothing is read or sent from here.
		if !filepath.IsLocal(filepath.FromSlash(ref.ref)) {
			continue
		}
		if info, err := os.Stat(filepath.Join(dir, filepath.FromSlash(ref.ref))); err == nil && info.Mode().IsRegular() {
			attached++
			tokens += int(info.Size()) / 4
		}
	}
	kind, external := "일반", "codex"
	switch {
	case routeDesign.MatchString(goal):
		kind, external = "설계", "claude"
	case routeTest.MatchString(goal):
		kind, external = "테스트·검증", "antigravity"
	case routeEdit.MatchString(goal):
		kind, external = "코드 수정", "codex"
	case routeTranslate.MatchString(goal):
		kind = "번역"
	case routeSummary.MatchString(goal):
		kind = "요약·설명"
	}
	numCtx := m.a.Config.NumCtx
	if numCtx <= 0 {
		numCtx = 4096
	}
	strict := x.privacy().strict.Load()

	// Local first unless the task or its size calls for another model.
	localWhy := ""
	switch {
	case tokens*10 > numCtx*7:
		localWhy = fmt.Sprintf("입력 약 %d토큰이 컨텍스트 %d의 70%%를 넘음", tokens, numCtx)
	case kind == "코드 수정":
		if tools, known := routeTools(m); known && !tools {
			localWhy = "현재 로컬 모델이 도구 호출을 지원하지 않아 파일을 고칠 수 없음"
		}
	}
	local := routeChoice{name: "ollama", model: m.a.Model, local: true, usable: localWhy == "", cost: "비용 없음 · 이 컴퓨터에서 실행"}
	verified := routeVerified(x.cfg, m.a.Model, kind)
	local.status = "사용 가능 · " + kind + " 품질 검증됨(routeLocal)"
	if !verified {
		local.status = "사용 가능 · " + kind + " 품질 미검증"
	}
	if localWhy != "" {
		local.status = "부적합 · " + localWhy
	}

	prices := map[string]config.Rate{}
	for _, key := range x.cfg.Get("pricesUSD").Keys() {
		var r config.Rate
		if x.cfg.Get("pricesUSD").Get(key).Decode(&r) == nil {
			prices[key] = r
		}
	}
	var others []routeChoice
	for _, p := range append([]string{external}, slices.DeleteFunc(slices.Clone(trioNames), func(n string) bool { return n == external })...) {
		c := routeChoice{name: p, model: x.cfg.Get("providerModels").Get(p).Text()}
		policy, err := m.media.home.Policy(p)
		switch {
		case strict:
			c.status = "차단 · /private strict"
		case err != nil || policy.Denied("model") || policy.Denied("network") || policy.HasSandbox:
			c.status = "차단 · 사용자 정책"
		case !routeInstalled(p, dir):
			c.status = "설치 안 됨"
		default:
			c.usable, c.status = true, "사용 가능"
		}
		rate, ok := prices[p+"/"+c.model]
		if !ok {
			rate = prices[p]
		}
		if rate.Input != nil && *rate.Input >= 0 {
			c.cost = fmt.Sprintf("입력 약 $%s(설정 단가) · 출력 비용은 응답 길이에 따라 추가", jscompat.Fixed(float64(tokens)**rate.Input/1e6, 6))
		} else {
			c.cost = "단가 없음 · 추정 불가"
		}
		others = append(others, c)
	}

	pick, why := local, kind+" 요청이 짧고 이 로컬 모델의 품질이 검증됨"
	// Saving tokens with a wrong answer is not a saving: an unverified local
	// model goes first only when nothing else may run.
	preferExternal := !local.usable || !verified || kind == "설계" || kind == "테스트·검증" || kind == "코드 수정" && tokens > 1500
	if preferExternal {
		i := slices.IndexFunc(others, func(c routeChoice) bool { return c.usable })
		switch {
		case i >= 0:
			pick, why = others[i], kind+" 요청"
			if !local.usable {
				why = local.status
			} else if !verified {
				why = kind + " 요청 · 로컬 " + m.a.Model + "의 품질이 검증되지 않음"
			}
		case local.usable && !verified:
			why = "사용할 수 있는 외부 CLI가 없어 로컬로 대체 · " + kind + " 품질 미검증, 결과를 확인하세요"
		case local.usable:
			why = kind + " 요청이지만 사용할 수 있는 외부 CLI가 없어 로컬로 대체"
		default:
			why = "사용할 수 있는 모델이 없음 · " + local.status
		}
	}
	name := pick.name
	if pick.model != "" {
		name += " (" + pick.model + ")"
	}
	lines := []string{
		fmt.Sprintf("추천 · %s · %s", name, why),
		fmt.Sprintf("요청 · %s · 입력 약 %d토큰(추정) · 첨부 %d개 · 로컬 컨텍스트 %d", kind, tokens, attached, numCtx),
		"후보",
	}
	for _, c := range append([]routeChoice{local}, others...) {
		label := c.name
		if c.model != "" {
			label += " (" + c.model + ")"
		}
		lines = append(lines, fmt.Sprintf("  %s · %s · %s", label, c.status, c.cost))
	}
	switch {
	case pick.local && pick.usable && x.source == "ollama":
		lines = append(lines, "전송 · 없음 · 확인하면 현재 로컬 대화로 보냅니다")
	case pick.local && pick.usable:
		lines = append(lines, "전송 · 현재 대화가 외부 CLI라 여기서 실행하지 않습니다 · /provider ollama 후 요청하세요")
	case !pick.local:
		lines = append(lines, fmt.Sprintf("전송 · 외부 실행은 자동으로 하지 않습니다 · /provider %s 로 새 대화를 시작해 요청하면 요청 문장과 첨부가 전송됩니다", pick.name))
	}
	if !verified && local.usable {
		lines = append(lines, fmt.Sprintf("로컬 우선 설정 · %s의 %s 답변을 확인한 뒤 설정 routeLocal 에 {%q: [%q]} 를 추가하면 로컬을 먼저 추천합니다", m.a.Model, kind, m.a.Model, kind))
		for _, model := range slices.Sorted(maps.Keys(routeMeasured)) {
			if model != m.a.Model && slices.Contains(routeMeasured[model], kind) {
				lines = append(lines, fmt.Sprintf("실측 참고 · %s가 %s 요청을 통과했습니다(12-30, 표본 1건) · 쓰려면 /model %s 후 routeLocal 에 기록하세요", model, kind, model))
			}
		}
	}
	lines = append(lines, "실측 토큰과 비용은 실행 후 /usage, /usage cost 에서 확인합니다 · 구독 요금은 포함하지 않습니다")
	return lines, pick.local && pick.usable
}
