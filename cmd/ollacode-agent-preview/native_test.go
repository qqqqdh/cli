package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func nativeChat(t *testing.T) *chat {
	t.Helper()
	m := modelChat(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		if strings.Contains(string(raw), "write_file") {
			t.Error("read-only exposed writes")
		}
		fmt.Fprintln(w, `{"done":true,"message":{"role":"assistant","content":"model reply"}}`)
	})
	if err := m.initExtensions(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.ext.close)
	return m
}
func nativeRun(t *testing.T, m *chat, input string) string {
	t.Helper()
	m.panel = nil
	m.note = ""
	cmd, err := m.dispatch(input)
	if err != nil {
		t.Fatalf("%s: %v", input, err)
	}
	if m.panel != nil && m.panel.confirm != nil {
		f := m.panel.confirm
		m.panel = nil
		cmd = f()
	}
	if cmd != nil {
		result := cmd()
		if r, ok := result.(nativeResult); ok && r.err != nil {
			t.Fatalf("%s: %v", input, r.err)
		}
		m.Update(result)
	}
	if m.panel != nil {
		return strings.Join(m.panel.lines, "\n")
	}
	return m.note
}
func TestNativeTeamHistory(t *testing.T) {
	m := nativeChat(t)
	base, err := m.media.home.Storage(m.media.dir, "teams")
	if err != nil {
		t.Fatal(err)
	}
	const id = "12345678-abc"
	for key, data := range map[string]string{
		id:             `{"status":"적용 대기","reports":{"codex":"token=secret123"}}`,
		"12345678-def": "{",
		"invalid":      "{}",
	} {
		dir := filepath.Join(base, key)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "state.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, cmd := range []string{"/team list", "/team status"} {
		got := nativeRun(t, m, cmd)
		if !strings.Contains(got, id+" · 적용 대기") || !strings.Contains(got, "확인 필요") || strings.Contains(got, "invalid") {
			t.Fatal(got)
		}
	}
	if got := nativeRun(t, m, "/team show "+id); !strings.Contains(got, "codex") || strings.Contains(got, "secret123") {
		t.Fatal(got)
	}
	for _, cmd := range []string{"show ../" + id, "show 12345678-def", "apply " + id, "retry " + id + " codex"} {
		action, args := splitArg(cmd)
		if _, err := m.teamCommand(t.Context(), action, args); err == nil {
			t.Fatal(cmd)
		}
	}
	m.media.dir = t.TempDir()
	if got := nativeRun(t, m, "/team list"); strings.Contains(got, id) {
		t.Fatal("other project visible")
	}
}

func TestNativeSettings(t *testing.T) {
	m := nativeChat(t)
	for _, c := range builtins {
		if c.run == nil {
			t.Error(c.name)
		}
	}
	for _, s := range []string{"/mode 설계", "/ponytail full", "/fast default on", "/role claude 설계", "/profile save", "/role claude off", "/profile load", "/newskill abc-check", "/skills reload", "/collab", "/queue list", "/service status", "/team status", "/jobs", "/dashboard", "/live stop"} {
		nativeRun(t, m, s)
	}
	if m.ext.mode != "설계" || !m.ext.fast || m.ext.pony != "full" || m.ext.cfg.Get("teamRoles").Get("claude").Text() != "설계" {
		t.Fatal("settings")
	}
	if !strings.Contains(nativeRun(t, m, "/skills abc-check"), "abc-check") {
		t.Fatal("skill missing")
	}
	if !strings.Contains(nativeRun(t, m, "/mcp list"), "code-nav") {
		t.Fatal("no builtin")
	}
	for _, s := range []string{"add temp-server -- tool", "disable temp-server", "enable temp-server", "essential temp-server on", "get temp-server", "remove temp-server"} {
		out := nativeRun(t, m, "/mcp "+s)
		if !strings.Contains(out, "완료") && !strings.Contains(out, "필수 true") {
			t.Fatalf("%s: %s", s, out)
		}
	}
	for _, s := range []string{"/pin missing", "/unpin missing", "/mode invalid", "/fast maybe", "/provider invalid", "/cancel 0", "/jobs 9", "/edit ../x", "/copy", "/rewind", "/role hacker", "/mcp connect missing"} {
		if _, err := m.dispatch(s); err == nil {
			t.Error(s)
		}
	}
	m.editor = &editor{}
	if _, err := m.dispatch("/yolo"); err != nil || m.editor.auto {
		t.Fatal("automatic approval without confirmation")
	}
	m.pageKey("esc")
	nativeRun(t, m, "/permissions acceptEdits")
	if !m.editor.auto {
		t.Fatal("did not apply")
	}
	nativeRun(t, m, "/permissions ask")
	if m.editor.auto {
		t.Fatal("did not reset")
	}
	nativeRun(t, m, "/provider codex")
	nativeRun(t, m, "/effort medium")
	if m.ext.cfg.Get("providerEfforts").Get("codex").Text() != "medium" {
		t.Fatal("effort")
	}
	nativeRun(t, m, "/provider ollama")
}
func TestNativeConfirmAndPlan(t *testing.T) {
	m := nativeChat(t)
	for _, s := range []string{"/auto 설명", "/sandbox codex a test", "/bg goal", "/duo plan goal", "/trio sprint goal", "/live codex hi", "/queue add hi", "/service start", "/team start A | B | C", "/mcp connect code-nav", "/git stage a", "/checkpoint save", "/provider codex"} {
		cmd, err := m.dispatch(s)
		if err != nil || cmd != nil || m.panel == nil || m.panel.confirm == nil || m.task != nil {
			t.Fatalf("confirmation %s: %v", s, err)
		}
		m.pageKey("esc")
	}
	if m.ext.source != "ollama" || len(m.ext.jobs) != 0 {
		t.Fatal("cancel changed state")
	}
	m.a.Tools = append(m.a.Tools, agent.Tool{Name: "write_file"})
	if got := nativeRun(t, m, "/plan 설계"); got != "model reply" {
		t.Fatal(got)
	}
	if route("architecture") != "claude" || route("test") != "antigravity" || route("요약") != "ollama" || route("fix") != "codex" {
		t.Fatal("route")
	}
	ctx, cancel := context.WithCancel(t.Context())
	j := &background{cancel: cancel, done: make(chan struct{})}
	m.ext.jobs = append(m.ext.jobs, j)
	nativeRun(t, m, "/cancel 1")
	if ctx.Err() == nil {
		t.Fatal("not cancelled")
	}
	j.body = "finished"
	close(j.done)
	if nativeRun(t, m, "/jobs 1") != "finished" {
		t.Fatal("result")
	}
}
func TestNativeFiles(t *testing.T) {
	m := nativeChat(t)
	dir := m.media.dir
	appendPair(m, "질문", "대답")
	nativeRun(t, m, "/export out.md")
	data, err := os.ReadFile(filepath.Join(dir, "out.md"))
	if err != nil || !strings.Contains(string(data), "대답") {
		t.Fatal(err, string(data))
	}
	if _, err = m.dispatch("/export out.md"); err == nil {
		t.Fatal("overwrite")
	}
	if _, err = m.dispatch("/export ../out.md"); err == nil {
		t.Fatal("escape")
	}
	file := filepath.Join(dir, "a.txt")
	if err = os.WriteFile(file, []byte("new"), 0600); err != nil {
		t.Fatal(err)
	}
	m.editor = &editor{home: m.media.home, dir: dir, file: "a.txt", last: &agent.Turn{}, before: "old", after: "new", rewindAt: 1}
	nativeRun(t, m, "/rewind")
	data, err = os.ReadFile(file)
	if err != nil || string(data) != "old" || len(m.a.Messages) != 1 {
		t.Fatal(err, string(data), m.note)
	}
	m.finishEditor(editedFile{dir, "a.txt", data, []byte("edited"), nil})
	m.panel.confirm()
	if data, err = os.ReadFile(file); err != nil || string(data) != "edited" {
		t.Fatal(err, string(data), m.note)
	}
	if _, err = m.dispatch("/memory project"); err != nil || m.panel.confirm == nil {
		t.Fatal(err)
	}
}
func TestNativeGit(t *testing.T) {
	m := nativeChat(t)
	dir := m.media.dir
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(e, string(out))
		}
	}
	git("init", "-q")
	git("config", "user.name", "test")
	git("config", "user.email", "test@example.invalid")
	git("config", "core.autocrlf", "false")
	file := filepath.Join(dir, "a.txt")
	write := func(s string) {
		if err := os.WriteFile(file, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("old")
	git("add", "a.txt")
	git("commit", "-qm", "baseline")
	write("new")
	nativeRun(t, m, "/git stage a.txt")
	if !strings.Contains(nativeRun(t, m, "/git status"), "M  a.txt") {
		t.Fatal("not staged")
	}
	nativeRun(t, m, "/git unstage a.txt")
	if err := os.WriteFile(filepath.Join(dir, "extra"), []byte("untracked"), 0600); err != nil {
		t.Fatal(err)
	}
	id := nativeRun(t, m, "/checkpoint save")
	if id == "" || !strings.Contains(nativeRun(t, m, "/checkpoint list"), id) {
		t.Fatal(id)
	}
	write("old")
	recovered := nativeRun(t, m, "/checkpoint restore "+id)
	if b, _ := os.ReadFile(filepath.Join(recovered, "extra")); string(b) != "untracked" {
		t.Fatal(string(b))
	}
	if b, _ := os.ReadFile(filepath.Join(recovered, "a.txt")); string(b) != "new" {
		t.Fatal(string(b))
	}
	if b, _ := os.ReadFile(file); string(b) != "old" {
		t.Fatal(string(b))
	}
	write("new")
	m.send = func(msg tea.Msg) { msg.(nativeApproval).answer <- approve }
	if got := nativeRun(t, m, "/review"); got != "model reply" {
		t.Fatal(got)
	}
}
func TestNativePolicy(t *testing.T) {
	m := nativeChat(t)
	if err := config.Update(m.media.home.UserConfig(), func(v *jscompat.Value) error {
		return v.Set("policies", map[string]any{"ollama": map[string]bool{"read": false, "write": false, "mcp": false}})
	}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"/mcp list", "/export test.md", "/git status", "/review", "/edit a.txt"} {
		if _, err := m.dispatch(s); err == nil {
			t.Error(s)
		}
	}
}

func TestNativeChatTurn(t *testing.T) {
	m := nativeChat(t)
	m.a.Tools = append(m.a.Tools, agent.Tool{Name: "write_file"})
	m.ask = func(turn *agent.Turn, emit func(string, string)) (string, error) {
		m.a.Emit = emit
		if len(m.a.Tools) != 1 || !strings.Contains(m.a.Messages[0].Get("content").Text(), "Plan only") {
			t.Fatal("mode")
		}
		return m.a.Run(turn.Context, turn.Text, "")
	}
	m.send = func(v tea.Msg) { m.Update(v) }
	nativeRun(t, m, "/mode 설계")
	nativeRun(t, m, "/fast on")
	m.panel = nil
	cmd := enter(m, "질문")
	if cmd == nil {
		t.Fatal(m.note)
	}
	m.Update(cmd())
	if m.current != nil || len(m.a.Tools) != 2 || m.a.Messages[0].Get("content").Text() != "system" || lastAnswer(m.a) != "model reply" {
		t.Fatal(m.note, m.transcript)
	}
}
