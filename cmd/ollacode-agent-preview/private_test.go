package main

import (
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/egress"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/mcp"
	"github.com/qqqqdh/ollacode/internal/provider"
)

func TestPrivateHostAndModel(t *testing.T) {
	for host, want := range map[string]bool{
		"": true, "http://127.0.0.1:11434": true, "localhost:11434": true, "http://[::1]:11434": true,
		"http://192.168.0.5:11434": false, "https://ollama.example.com": false, "http://127.0.0.1.evil.com:11434": false,
	} {
		if privateLoopback(host) != want {
			t.Errorf("host %q", host)
		}
	}
	for model, want := range map[string]bool{"gpt-oss:120b-cloud": true, "qwen3:CLOUD": true, "llama3.1:8b": false, "": false} {
		if privateCloud(model) != want {
			t.Errorf("model %q", model)
		}
	}
}

func TestPrivateStrict(t *testing.T) {
	t.Cleanup(func() { egress.Set(false, nil) })
	m := nativeChat(t)
	errFake := errors.New("fake start")
	m.ext.client.Start = func(provider.Command) (provider.Process, error) { return nil, errFake }
	if got := nativeRun(t, m, "/private"); !strings.Contains(got, "상태 · 꺼짐") || !strings.Contains(got, "차단한 요청 · 없음") {
		t.Fatal(got)
	}
	refuse := func(why string, setup, undo func()) {
		t.Helper()
		setup()
		if _, err := m.dispatch("/private strict"); err == nil || m.ext.privacy().strict.Load() {
			t.Fatal("accepted with " + why)
		}
		undo()
	}
	cfg := m.ext.cfg
	refuse("external provider", func() { m.ext.source = "codex" }, func() { m.ext.source = "ollama" })
	refuse("remote host", func() {
		m.ext.cfg, _ = jscompat.From(map[string]any{"ollamaHost": "http://10.0.0.2:11434"})
	}, func() { m.ext.cfg = cfg })
	model := m.a.Model
	refuse("cloud model", func() { m.a.Model = "gpt-oss:120b-cloud" }, func() { m.a.Model = model })
	refuse("pinned MCP tool", func() { m.ext.pins["mcp__a__b"] = mcp.Found{} }, func() { delete(m.ext.pins, "mcp__a__b") })
	refuse("running task", func() { m.task = func() {} }, func() { m.task = nil })

	if got := nativeRun(t, m, "/private strict"); !strings.Contains(got, "strict 켜짐") {
		t.Fatal(got)
	}
	for _, input := range []string{"/auto 비밀 내용 secret-42", "/provider codex", "/duo plan x", "/team auto x", "/mcp connect web", "/model gpt-oss:120b-cloud", "/computeruse 메모장 창에서 확인 클릭", "/accounts", "/doctor", "/mode 협업", "/pin a/b", "/duel --with claude,codex 목표"} {
		if _, err := m.dispatch(input); err == nil || !strings.Contains(err.Error(), "/private strict") {
			t.Fatalf("%s: %v", input, err)
		}
	}
	for _, input := range []string{"/provider ollama", "/mcp list", "/model llama3.1:8b", "/windev", "/private status", "/mode 일반"} {
		name, arg := splitArg(input[1:])
		if err := m.privateGate(name, arg); err != nil {
			t.Fatalf("%s blocked: %v", input, err)
		}
	}
	if _, err := m.ext.client.Start(provider.Command{Path: `C:\Tools\codex.exe`}); !errors.Is(err, errPrivate) {
		t.Fatal("external CLI started", err)
	}
	// The internal gate sees the same switch: a Run that skips the commands still stops.
	if !egress.Strict() {
		t.Fatal("internal switch not set")
	}
	if _, err := m.ext.client.Run(t.Context(), "claude", provider.Request{Prompt: "x"}); !errors.Is(err, egress.ErrBlocked) {
		t.Fatal("Run not blocked", err)
	}
	report := nativeRun(t, m, "/private status")
	for _, s := range []string{"상태 · strict", "차단한 요청 · 14건", "외부 모델 선택 · /auto", "외부 CLI 독립 구현 비교 · /duel", "외부 CLI 실행 · codex.exe", "외부 CLI 요청 · claude", "내부 최종 차단", "통제하지 않음"} {
		if !strings.Contains(report, s) {
			t.Fatalf("missing %q\n%s", s, report)
		}
	}
	if strings.Contains(report, "secret-42") || strings.Contains(report, "비밀") || strings.Contains(report, "Tools") {
		t.Fatal("request content recorded\n" + report)
	}

	if got := nativeRun(t, m, "/private off"); !strings.Contains(got, "꺼짐") || egress.Strict() {
		t.Fatal(got)
	}
	if _, err := m.ext.client.Start(provider.Command{Path: "codex"}); !errors.Is(err, errFake) {
		t.Fatal("original start not restored", err)
	}
	if err := m.privateGate("auto", "x"); err != nil {
		t.Fatal(err)
	}
	// Turning strict on again must not wrap Start twice.
	nativeRun(t, m, "/private strict")
	nativeRun(t, m, "/private off")
	if _, err := m.ext.client.Start(provider.Command{Path: "codex"}); !errors.Is(err, errFake) {
		t.Fatal(err)
	}
}

func TestPrivateRemovesDesktopTools(t *testing.T) {
	t.Cleanup(func() { egress.Set(false, nil) })
	m := nativeChat(t)
	if !slices.ContainsFunc(m.a.Tools, isDesktopTool) {
		m.a.Tools = append(m.a.Tools, desktopTools(false)...)
	}
	nativeRun(t, m, "/private strict")
	if slices.ContainsFunc(m.a.Tools, isDesktopTool) {
		t.Fatal("Computer Use tools still exposed in strict mode")
	}
	nativeRun(t, m, "/private off")
	if got := slices.ContainsFunc(m.a.Tools, isDesktopTool); got != (m.desktopEnabled() && m.desktopPolicy(false) == nil) {
		t.Fatal("tools not restored as at start", got)
	}
	if n := len(slices.DeleteFunc(slices.Clone(m.a.Tools), func(t agent.Tool) bool { return !isDesktopTool(t) })); n != 0 && n != len(desktopTools(false)) {
		t.Fatal("duplicated tools", n)
	}
}

func TestPrivateAsk(t *testing.T) {
	t.Cleanup(func() { egress.Set(false, nil) })
	m := nativeChat(t)
	started := 0
	m.ext.client.Start = func(provider.Command) (provider.Process, error) {
		started++
		return nil, nil
	}
	if got := nativeRun(t, m, "/private ask"); !strings.Contains(got, "ask 켜짐") {
		t.Fatal(got)
	}
	// Dispatching a gated command opens a confirmation panel with masked arguments.
	if _, err := m.dispatch("/auto 요청 api_key=sk-1234567890abcdef123456"); err != nil {
		t.Fatal(err)
	}
	if m.panel == nil || m.panel.confirm == nil || m.panel.decline == nil {
		t.Fatal("expected ask confirmation panel")
	}
	panelText := strings.Join(m.panel.lines, "\n")
	if !strings.Contains(panelText, "목적지 · /auto") || !strings.Contains(panelText, "[REDACTED]") {
		t.Fatalf("panel missing destination or redaction:\n%s", panelText)
	}
	if strings.Contains(panelText, "sk-1234567890abcdef123456") {
		t.Fatalf("raw secret shown in ask panel:\n%s", panelText)
	}
	// Declining via Ctrl+N closes the panel, records rejection, and does not execute (#77).
	m.Update(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	if m.panel != nil || started != 0 {
		t.Fatalf("panel=%v started=%d after Ctrl+N", m.panel != nil, started)
	}

	// Approving via Ctrl+Y records approval, runs the command, and records actual Start calls.
	if _, err := m.dispatch("/provider codex"); err != nil {
		t.Fatal(err)
	}
	if m.panel == nil || m.panel.confirm == nil {
		t.Fatal("expected ask panel for /provider codex")
	}
	// Ctrl+Y closes the ask panel and runs /provider, which opens its own switch confirmation.
	m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if m.panel == nil || !strings.HasPrefix(m.panel.title, "새 대화 · codex") {
		t.Fatalf("expected provider switch panel after Ctrl+Y, got %+v", m.panel)
	}
	m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if m.panel != nil || m.ext.source != "codex" {
		t.Fatalf("provider switch panel=%v source=%q", m.panel != nil, m.ext.source)
	}
	if _, err := m.ext.client.Start(provider.Command{Path: `C:\Tools\codex.exe`}); err != nil {
		t.Fatal(err)
	}
	if started != 1 {
		t.Fatalf("expected 1 start, got %d", started)
	}

	report := nativeRun(t, m, "/private status")
	for _, want := range []string{
		"상태 · ask",
		"건별 승인 기록 · 승인 1건 · 거절 1건 · 실제 전송 1건",
		"[거절] 외부 모델 선택 · /auto",
		"[승인] 외부 제공자 전환 · /provider",
		"[실제 전송] 외부 CLI 실행 · codex.exe",
	} {
		if !strings.Contains(report, want) {
			t.Fatalf("missing %q in:\n%s", want, report)
		}
	}
	if strings.Contains(report, "sk-1234567890abcdef123456") {
		t.Fatalf("raw secret leaked in status:\n%s", report)
	}

	// Switching ask -> strict -> off cleans up cleanly (strict requires the local provider).
	if _, err := m.dispatch("/provider ollama"); err != nil {
		t.Fatal(err)
	}
	m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if m.panel != nil || m.ext.source != "ollama" {
		t.Fatalf("switch back panel=%v source=%q", m.panel != nil, m.ext.source)
	}
	if got := nativeRun(t, m, "/private strict"); !strings.Contains(got, "strict 켜짐") || !egress.Strict() {
		t.Fatal(got)
	}
	if got := nativeRun(t, m, "/private off"); !strings.Contains(got, "꺼짐") || egress.Strict() {
		t.Fatal(got)
	}
}

type fakeAskProc struct {
	strings.Builder
	done chan struct{}
	help bool
}

func (p *fakeAskProc) CloseInput() error { close(p.done); return nil }
func (p *fakeAskProc) Stdout() io.Reader {
	<-p.done
	if p.help {
		return strings.NewReader("--model --json --sandbox --ephemeral\n")
	}
	return strings.NewReader("{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"ok\"}}\n{\"type\":\"turn.completed\",\"usage\":{\"input_tokens\":1}}\n")
}
func (p *fakeAskProc) Stop()              {}
func (p *fakeAskProc) Wait() (int, error) { return 0, nil }

func TestPrivateAskChatAndProbe(t *testing.T) {
	t.Cleanup(func() { egress.Set(false, nil) })
	m := nativeChat(t)
	m.ext.source = "codex"
	var calls []*fakeAskProc
	prompted := 0
	m.send = func(msg tea.Msg) {
		switch msg.(type) {
		case nativeApproval, *approval:
			m.Update(msg)
			if m.dialog != nil || (m.panel != nil && m.panel.confirm != nil) {
				prompted++
				m.Update(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
			}
		}
	}
	m.ext.client.Start = func(c provider.Command) (provider.Process, error) {
		p := &fakeAskProc{done: make(chan struct{}), help: slices.Contains(c.Args, "--help")}
		calls = append(calls, p)
		return p, nil
	}
	if got := nativeRun(t, m, "/private ask"); !strings.Contains(got, "ask 켜짐") {
		t.Fatal(got)
	}

	// Ordinary chat must open a masked approval panel and never call the CLI before approval (#72).
	m.setDraft("민감 채팅 token=ghp_1234567890123456789012345678")
	if cmd := m.submit(false); cmd != nil {
		t.Fatal("chat started before approval")
	}
	if m.panel == nil || m.panel.confirm == nil || m.panel.decline == nil {
		t.Fatal("expected ask approval panel for external chat")
	}
	panelBody := strings.Join(m.panel.lines, "\n")
	if !strings.Contains(panelBody, "목적지 · codex") || !strings.Contains(panelBody, "[REDACTED]") || strings.Contains(panelBody, "ghp_1234567890123456789012345678") {
		t.Fatalf("bad panel body:\n%s", panelBody)
	}
	if len(calls) != 0 {
		t.Fatalf("CLI called before approval: %d", len(calls))
	}
	// Decline via real Ctrl+N key event closes panel, logs rejection, and makes 0 calls (#77).
	m.Update(tea.KeyPressMsg{Code: 'n', Mod: tea.ModCtrl})
	if m.panel != nil || len(calls) != 0 {
		t.Fatalf("after Ctrl+N panel=%v calls=%d", m.panel != nil, len(calls))
	}

	// Approve via real Ctrl+Y executes once; --help probe must not be counted as an actual transmission (#74).
	m.setDraft("일반 요청")
	if cmd := m.submit(false); cmd != nil {
		t.Fatal("chat started before approval")
	}
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	if m.panel != nil || cmd == nil {
		t.Fatalf("approved chat panel=%v cmd=%v", m.panel != nil, cmd != nil)
	}
	msg := cmd()
	m.Update(msg)

	report := nativeRun(t, m, "/private status")
	if !strings.Contains(report, "건별 승인 기록 · 승인 1건 · 거절 1건 · 실제 전송 1건") {
		t.Fatalf("unexpected counts (probe likely miscounted):\n%s", report)
	}

	// Direct queued turn bypassing submit() shows turn approval dialog and blocks on Ctrl+N (#76).
	beforeCalls := len(calls)
	if err := m.turns.Submit("직접 큐잉 요청", false); err != nil {
		t.Fatal(err)
	}
	if cmd := m.start(); cmd != nil {
		msg := cmd()
		m.Update(msg)
	}
	if prompted != 1 || len(calls) != beforeCalls {
		t.Fatalf("queued turn approval failed: prompted=%d calls=%d->%d", prompted, beforeCalls, len(calls))
	}
}

func TestPrivateAskSkillAndDismiss(t *testing.T) {
	t.Cleanup(func() { egress.Set(false, nil) })
	dir, err := filepath.Abs("../../skills")
	if err != nil {
		t.Fatal(err)
	}
	m := skillChat(t, dir)
	m.ext.source = "codex"
	var calls []*fakeAskProc
	var approveNext bool
	prompted := 0
	m.send = func(msg tea.Msg) {
		switch msg.(type) {
		case nativeApproval, *approval:
			m.Update(msg)
			if m.dialog != nil {
				prompted++
				key := 'n'
				if approveNext {
					key = 'y'
				}
				m.Update(tea.KeyPressMsg{Code: key, Mod: tea.ModCtrl})
			}
		}
	}
	m.ext.client.Start = func(c provider.Command) (provider.Process, error) {
		p := &fakeAskProc{done: make(chan struct{}), help: slices.Contains(c.Args, "--help")}
		calls = append(calls, p)
		return p, nil
	}
	if got := nativeRun(t, m, "/private ask"); !strings.Contains(got, "ask 켜짐") {
		t.Fatal(got)
	}

	// Esc dismisses the ask confirmation panel and records rejection (#77).
	m.setDraft("취소할 채팅")
	if cmd := m.submit(false); cmd != nil {
		t.Fatal("chat started before approval")
	}
	if m.panel == nil || m.panel.decline == nil {
		t.Fatal("expected ask panel")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.panel != nil || len(calls) != 0 {
		t.Fatalf("after Esc panel=%v calls=%d", m.panel != nil, len(calls))
	}

	// Skill dispatch (/learn) shows turn approval dialog and blocks on Ctrl+N (#76).
	approveNext = false
	m.setDraft("/learn QA_SAMPLE")
	if cmd := m.submit(false); cmd != nil {
		m.Update(cmd())
	}
	if prompted != 1 || len(calls) != 0 {
		t.Fatalf("skill reject: prompted=%d calls=%d", prompted, len(calls))
	}

	// Skill dispatch (/learn) approved via Ctrl+Y runs the external CLI once (#76).
	approveNext = true
	m.setDraft("/learn QA_SAMPLE")
	if cmd := m.submit(false); cmd != nil {
		m.Update(cmd())
	}
	if prompted != 2 || len(calls) != 2 || !strings.Contains(calls[1].String(), "QA_SAMPLE") {
		t.Fatalf("skill approve: prompted=%d calls=%d", prompted, len(calls))
	}
	report := nativeRun(t, m, "/private status")
	if !strings.Contains(report, "건별 승인 기록 · 승인 1건 · 거절 2건 · 실제 전송 1건") {
		t.Fatalf("unexpected status report:\n%s", report)
	}
}
