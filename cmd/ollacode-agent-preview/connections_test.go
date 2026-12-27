package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func TestNativeMCP(t *testing.T) {
	m := nativeChat(t)
	exe := filepath.Join(t.TempDir(), "preview.exe")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	def, _ := jscompat.From(map[string]any{"command": exe, "args": []string{"code-nav", "--root", m.media.dir}})
	if err := m.ext.cfg.Get("mcpServers").Set("testnav", def); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(m.media.dir, "example.go"), []byte("package example\nfunc Example(){}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if output := nativeRun(t, m, "/mcp connect testnav"); !strings.Contains(output, "testnav/graph_ask") {
		t.Fatal(output)
	}
	nativeRun(t, m, "/pin testnav/graph_ask")
	c := agent.Config{}
	m.current = &agent.Turn{Context: t.Context()}
	approved := false
	m.send = func(v tea.Msg) { v.(*approval).answer <- approved }
	m.addPins(&c)
	if len(c.Tools) != 1 {
		t.Fatal(c.Tools)
	}
	args, _ := jscompat.From(map[string]string{"query": "Example"})
	if r := c.Execute(t.Context(), c.Tools[0].Name, args); !r.Failed {
		t.Fatal("unapproved execution")
	}
	approved = true
	if r := c.Execute(t.Context(), c.Tools[0].Name, args); r.Failed || !strings.Contains(r.Text, "example.go") {
		t.Fatal(r)
	}
	m.current = nil
	nativeRun(t, m, "/unpin testnav/graph_ask")
	nativeRun(t, m, "/mcp stop testnav")
	if len(m.ext.pins) != 0 {
		t.Fatal("pin retained")
	}
}

func TestMCPQuotedArguments(t *testing.T) {
	m := nativeChat(t)
	nativeRun(t, m, `/mcp add local-check -e 'LABEL=한 글' -- "C:\Program Files\도구\서버.exe" "" 'two words'`)
	def := m.ext.cfg.Get("mcpServers").Get("local-check")
	args := def.Get("args").Items()
	if def.Get("command").Text() != `C:\Program Files\도구\서버.exe` || def.Get("env").Get("LABEL").Text() != "한 글" || len(args) != 2 || args[0].Text() != "" || args[1].Text() != "two words" {
		t.Fatal(string(def.Bytes()))
	}
	nativeRun(t, m, `/mcp add web-check -H "X-Test: two words" --url https://example.invalid`)
	if m.ext.cfg.Get("mcpServers").Get("web-check").Get("headers").Get("X-Test").Text() != "two words" {
		t.Fatal("split header")
	}
	if _, err := m.dispatch(`/mcp add broken -- "missing quote`); err == nil {
		t.Fatal("unterminated quote accepted")
	}
}

func TestInstalledDiagnostics(t *testing.T) {
	if os.Getenv("OLLACODE_REAL_CLI") != "1" {
		t.Skip("set OLLACODE_REAL_CLI=1 for installed CLI version and help checks")
	}
	m := nativeChat(t)
	t.Setenv("OLLACODE_CLI_ISOLATION", "native")
	doctor := nativeRun(t, m, "/doctor")
	t.Log(doctor)
	setup := nativeRun(t, m, "/doctor --compat")
	t.Log(setup)
	if strings.Count(setup, "필수 옵션 확인") != len(trioNames) {
		t.Fatal("CLI compatibility check failed")
	}
	for _, name := range trioNames {
		if !strings.Contains(doctor, name+" · ") || strings.Contains(doctor, name+" · 버전 확인 실패") || strings.Contains(doctor, "WARNING:") {
			t.Fatal(name)
		}
	}
}

func TestNativeExternal(t *testing.T) {
	m := nativeChat(t)
	bin := t.TempDir()
	ext := ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	first := filepath.Join(bin, "codex"+ext)
	if out, e := exec.CommandContext(t.Context(), "go", "build", "-o", first, "../../internal/provider/testdata/fakecli").CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	data, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"claude", "agy"} {
		if e := os.WriteFile(filepath.Join(bin, p+ext), data, 0700); e != nil {
			t.Fatal(e)
		}
	}
	// Only the fixture executables may be discovered in this test.
	t.Setenv("PATH", bin)
	t.Setenv("OLLACODE_CLI_ISOLATION", "native")
	t.Setenv("FAKE_HELP", "--model --json --sandbox --ephemeral --effort --input-format --output-format --tools")
	t.Setenv("FAKE_LOG", filepath.Join(bin, "calls.log"))
	t.Setenv("FAKE_MCP", "[]")
	t.Setenv("FAKE_LIVE", "")
	cache := filepath.Join(m.media.home.Dir(), "compat-native.json")
	put(t, cache, `{"codex":"previous"}`)
	t.Setenv("FAKE_CASE", `{"Stdout":["{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"mock\"}}","{\"type\":\"turn.completed\"}","{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"mock\"}","{\"event\":\"result\",\"result\":{\"status\":\"SUCCESS\",\"response\":\"mock\"}}"]}`)
	replies := os.Getenv("FAKE_CASE")
	t.Setenv("FAKE_CASE", `{"Stdout":["WARNING: old 0.9.1","cli 2.4.1"]}`)
	if got := nativeRun(t, m, "/doctor --compat"); !strings.Contains(got, "버전 변경") || !strings.Contains(got, "필수 옵션 확인") || !strings.Contains(got, "cli 2.4.1") || strings.Contains(got, "WARNING") {
		t.Fatal(got)
	}
	if got := nativeRun(t, m, "/setup"); strings.Contains(got, "버전 변경") {
		t.Fatal(got)
	}
	help := os.Getenv("FAKE_HELP")
	t.Setenv("FAKE_HELP", "--model")
	check := func(code int, want string, args ...string) {
		t.Helper()
		var out, diag strings.Builder
		got := run(t.Context(), m.media.home, m.media.dir, "", args, &out, &diag)
		if got != code || !strings.Contains(out.String()+diag.String(), want) {
			t.Fatalf("%v: %d %s %s", args, got, out.String(), diag.String())
		}
	}
	check(1, "누락", "doctor", "--compat")
	if got := nativeRun(t, m, "/setup"); !strings.Contains(got, "누락") {
		t.Fatal(got)
	}
	t.Setenv("FAKE_HELP", help)
	check(0, "필수 옵션 확인", "setup")
	check(0, "codex · cli", "doctor")
	for _, name := range []string{"setup", "accounts", "doctor"} {
		if got := nativeRun(t, m, "/"+name); !strings.Contains(got, "codex") || strings.Contains(got, "실행 불가") || strings.Contains(got, "누락") {
			t.Fatal(name, got)
		}
	}
	t.Setenv("FAKE_CASE", replies)
	put(t, filepath.Join(m.media.dir, "space name.txt"), "sample")
	check(0, "mock", "sandbox", "codex", "space name.txt", "inspect")
	check(0, "mock", "trio", "review")
	check(1, "민감", "sandbox", "claude", "credentials.json", "inspect")
	check(1, "민감", "sandbox", "codex", "dir/../space name.txt", "inspect")
	check(1, "민감", "sandbox", "antigravity", "test.kdbx", "inspect")
	check(1, "명령", "trio")
	check(0, "codex", "usage", "all")
	for _, p := range trioNames {
		check(0, "mock", "--provider", p, "--print", "question", "--usage")
	}
	check(1, "--provider", "--provider", "codex", "-p", "question", "--file", "input.txt")
	check(1, "--provider", "--provider", "unknown", "-p", "question")
	check(1, "모델 이름", "--provider", "claude", "-m", "--help", "-p", "question")
	check(1, "예산 초과", "--provider", "codex", "-p", "question", "--usage", "--budget", "1")
	put(t, m.media.home.UserConfig(), `{"providerModels":{"codex":"saved"},"providerEfforts":{"codex":"high"},"taskTokenBudget":1}`)
	check(1, "taskTokenBudget", "--provider", "codex", "-p", "question")
	check(1, "예산 초과", "--provider", "codex", "-p", "question", "--usage")
	check(0, "mock", "--provider", "codex", "-p", "question", "--usage", "--budget", "off")
	check(0, "mock", "--provider", "codex", "-p", "question", "--usage", "--budget", "off", "-m", "different")
	log, err := os.ReadFile(os.Getenv("FAKE_LOG"))
	if err != nil || strings.Count(string(log), "model_reasoning_effort") != 1 || !strings.Contains(string(log), `"--model","saved"`) || !strings.Contains(string(log), `"--model","different"`) {
		t.Fatal("model and effort", err)
	}
	put(t, m.media.home.UserConfig(), `{"policies":{"codex":{"model":false}}}`)
	check(1, "차단", "--provider", "codex", "-p", "question")
	put(t, m.media.home.UserConfig(), "{}")
	for _, input := range []string{"/auto fix", "/auto test", "/auto design", "/trio plan work"} {
		if got := nativeRun(t, m, input); !strings.Contains(got, "mock") {
			t.Fatal(input, got)
		}
	}
	if err := os.WriteFile(filepath.Join(m.media.dir, "input.txt"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	m.send = func(msg tea.Msg) { msg.(nativeApproval).answer <- approve }
	if got := nativeRun(t, m, "/sandbox codex input.txt question"); got != "mock" {
		t.Fatal(got)
	}
	nativeRun(t, m, "/bg plan")
	<-m.ext.jobs[0].done
	if got := nativeRun(t, m, "/jobs 1"); strings.Count(got, "mock") != 3 {
		t.Fatal(got)
	}
	nativeRun(t, m, "/provider codex")
	if got := nativeRun(t, m, "/plan design"); got != "mock" {
		t.Fatal(got)
	}
	if lastAnswer(m.a) != "mock" || m.history.doc.Doc.Get("provider").Text() != "codex" {
		t.Fatal("provider history")
	}
	original := os.Getenv("FAKE_CASE")
	t.Setenv("FAKE_CASE", strings.ReplaceAll(original, "mock", "mock\\\\nDUO_STATUS: OK"))
	_ = m.ext.cfg.Set("duoStageTimeoutMs", 5000)
	if got := nativeRun(t, m, "/duo plan goal"); strings.Count(got, "DUO_STATUS: OK") < 2 {
		t.Fatal(got)
	}
	t.Setenv("FAKE_CASE", original)
	t.Setenv("FAKE_LIVE", `[["{\"type\":\"result\",\"result\":\"live response\"}"]]`)
	if got := nativeRun(t, m, "/live claude #0"); !strings.Contains(got, "live response") {
		t.Fatal(got)
	}
	nativeRun(t, m, "/live stop")
}

func TestNativeCancellation(t *testing.T) {
	m := nativeChat(t)
	c := m.work("test", func(ctx context.Context) (string, error) { <-ctx.Done(); return "", ctx.Err() })
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	m.Update(c())
	if m.task != nil || !strings.Contains(m.note, "canceled") {
		t.Fatal(m.note)
	}
}
