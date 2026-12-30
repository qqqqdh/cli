package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/egress"
)

func routeStubs(t *testing.T, installed []string, tools, known bool) {
	t.Helper()
	inst, tl := routeInstalled, routeTools
	t.Cleanup(func() { routeInstalled, routeTools = inst, tl; egress.Set(false, nil) })
	routeInstalled = func(p, _ string) bool { return strings.Contains(strings.Join(installed, ","), p) }
	routeTools = func(*chat) (bool, bool) { return tools, known }
}

func TestRouteTokens(t *testing.T) {
	if n := routeTokens("abcdefgh"); n != 3 {
		t.Fatal(n)
	}
	if n := routeTokens("한글세글자"); n != 4 {
		t.Fatal(n)
	}
}

func TestRouteRecommend(t *testing.T) {
	routeStubs(t, []string{"codex", "claude"}, true, true)
	m := nativeChat(t)
	m.a.Config.NumCtx = 4096

	// Issue 69: an unverified local model does not go first while a CLI can run.
	got := nativeRunPanel(t, m, "/route README에서 Windows 설치 절차만 요약해줘")
	if !strings.Contains(got.text, "추천 · codex") || !strings.Contains(got.text, "품질이 검증되지 않음") || !strings.Contains(got.text, "요약·설명 품질 미검증") || !strings.Contains(got.text, "routeLocal") || got.confirm != "" {
		t.Fatalf("%+v", got)
	}
	// Measured evidence is mentioned, never applied: the pick stays external.
	if !strings.Contains(got.text, "실측 참고 · gemma3:4b가 요약·설명 요청을 통과") {
		t.Fatal(got.text)
	}
	if got := nativeRunPanel(t, m, "/route 이 코드를 리팩터해줘"); strings.Contains(got.text, "실측 참고") {
		t.Fatal("no model passed refactoring, nothing should be suggested")
	}
	// Recorded as verified for summaries: local first, with a confirm that
	// submits to the local chat. Translation stays unverified.
	_ = m.ext.cfg.Set("routeLocal", map[string]any{m.a.Model: []any{"요약·설명"}})
	if got := nativeRunPanel(t, m, "/route '파일을 저장했습니다'를 영어로 번역해줘"); !strings.Contains(got.text, "추천 · codex") || !strings.Contains(got.text, "번역 품질 미검증") {
		t.Fatalf("translation treated as a verified summary\n%s", got.text)
	}
	got = nativeRunPanel(t, m, "/route README에서 Windows 설치 절차만 요약해줘")
	if !strings.Contains(got.text, "추천 · ollama") || !strings.Contains(got.text, "품질이 검증됨") || !strings.Contains(got.text, "전송 · 없음") || got.confirm == "" {
		t.Fatalf("%+v", got)
	}
	got.run()
	if s := submitted(m); s != "README에서 Windows 설치 절차만 요약해줘" {
		t.Fatalf("local run submitted %q", s)
	}

	// Design: claude first, no automatic external run, cost unknown without a rate.
	m = nativeChat(t)
	m.a.Config.NumCtx = 4096
	got = nativeRunPanel(t, m, "/route 인증 모듈 아키텍처를 설계해줘")
	if !strings.Contains(got.text, "추천 · claude") || got.confirm != "" || !strings.Contains(got.text, "외부 실행은 자동으로 하지 않습니다") || !strings.Contains(got.text, "claude · 사용 가능 · 단가 없음 · 추정 불가") {
		t.Fatalf("%+v", got)
	}
	_ = m.ext.cfg.Set("pricesUSD", map[string]any{"claude": map[string]any{"input": 3.0, "output": 15.0}})
	if got = nativeRunPanel(t, m, "/route 인증 모듈 아키텍처를 설계해줘"); !strings.Contains(got.text, "입력 약 $0.0000") || !strings.Contains(got.text, "출력 비용은 응답 길이에 따라 추가") {
		t.Fatal(got.text)
	}

	// /private strict leaves only the local model.
	nativeRun(t, m, "/private strict")
	got = nativeRunPanel(t, m, "/route 인증 모듈 아키텍처를 설계해줘")
	if !strings.Contains(got.text, "추천 · ollama") || !strings.Contains(got.text, "외부 CLI가 없어 로컬로 대체") || !strings.Contains(got.text, "설계 품질 미검증, 결과를 확인하세요") || !strings.Contains(got.text, "차단 · /private strict") || got.confirm == "" {
		t.Fatalf("%+v", got)
	}
	nativeRun(t, m, "/private off")

	// Too large for the local context: external, and the reason says so.
	big := filepath.Join(m.media.dir, "big.txt")
	if err := os.WriteFile(big, []byte(strings.Repeat("x", 20000)), 0600); err != nil {
		t.Fatal(err)
	}
	got = nativeRunPanel(t, m, "/route @big.txt 내용을 요약해줘")
	if !strings.Contains(got.text, "추천 · codex") || !strings.Contains(got.text, "컨텍스트 4096의 70%를 넘음") || !strings.Contains(got.text, "첨부 1개") {
		t.Fatalf("%+v", got)
	}
	if got = nativeRunPanel(t, m, "/route @../outside.txt 요약해줘"); !strings.Contains(got.text, "첨부 0개") {
		t.Fatal("outside file measured")
	}
	if _, err := m.dispatch("/route"); err == nil {
		t.Fatal("empty request accepted")
	}
}

func TestRouteLocalLimits(t *testing.T) {
	// A code change with a local model that cannot call tools, and no CLI.
	routeStubs(t, nil, false, true)
	m := nativeChat(t)
	got := nativeRunPanel(t, m, "/route store.go 의 저장 버그를 고쳐줘")
	if !strings.Contains(got.text, "사용할 수 있는 모델이 없음") || !strings.Contains(got.text, "도구 호출을 지원하지 않아") || got.confirm != "" {
		t.Fatalf("%+v", got)
	}
	// A local recommendation inside an external CLI chat is not run here.
	routeStubs(t, nil, true, true)
	m.ext.source = "codex"
	got = nativeRunPanel(t, m, "/route 이 함수 설명해줘")
	if !strings.Contains(got.text, "/provider ollama 후 요청하세요") || got.confirm != "" {
		t.Fatalf("%+v", got)
	}
}

type panelResult struct {
	text, confirm string
	run           func()
}

func nativeRunPanel(t *testing.T, m *chat, input string) panelResult {
	t.Helper()
	m.panel = nil
	if _, err := m.dispatch(input); err != nil {
		t.Fatalf("%s: %v", input, err)
	}
	if m.panel == nil {
		t.Fatal("no panel for " + input)
	}
	p := m.panel
	r := panelResult{text: strings.Join(p.lines, "\n"), confirm: p.confirmLabel}
	r.run = func() {
		if p.confirm != nil {
			p.confirm()
		}
	}
	return r
}
