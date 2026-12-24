package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
)

const countedResponse = `{"message":{"content":"private-answer"},"done":true,"prompt_eval_count":11,"eval_count":4}`

func TestUsagePrint(t *testing.T) {
	home, dir := config.Home(t.TempDir()), t.TempDir()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		fmt.Fprintln(w, countedResponse)
	}))
	defer server.Close()
	invoke := func(flags ...string) (int, string, string) {
		var out, diag bytes.Buffer
		args := append([]string{"--model", "local", "-p", "private-question"}, flags...)
		n := run(t.Context(), home, dir, server.URL, args, &out, &diag)
		return n, out.String(), diag.String()
	}
	private := config.Home(filepath.Join(home.Dir(), "agent-preview"))
	logs := filepath.Join(private.Dir(), "usage")
	if n, out, _ := invoke(); n != 0 || out != "private-answer\n" {
		t.Fatal(n, out)
	}
	if _, err := os.Stat(logs); !os.IsNotExist(err) {
		t.Fatal("unexpected usage log", err)
	}
	if n, out, err := invoke("--usage", "--budget", "1"); n != 1 || out != "" || calls.Load() != 1 || !strings.Contains(err, "예산 초과") {
		t.Fatal(n, out, err, calls.Load())
	}
	if n, out, err := invoke("--usage", "--budget", "off"); n != 0 || out != "private-answer\n" || calls.Load() != 2 {
		t.Fatal(n, out, err, calls.Load())
	}
	report, err := private.Usage(dir, "audit")
	if err != nil || !strings.Contains(report, "15 토큰 · 기록 합계 일치") || !strings.Contains(report, "호출 기록 없음") {
		t.Fatal(report, err)
	}
	if other, _ := private.Usage(t.TempDir(), "all"); !strings.Contains(other, "없습니다") {
		t.Fatal(other)
	}
	files, err := filepath.Glob(filepath.Join(logs, "*.jsonl"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	data, err := os.ReadFile(files[0])
	if err != nil || bytes.Contains(data, []byte("private-")) || bytes.Count(data, []byte("\n")) != 2 {
		t.Fatal("invalid or sensitive usage log", err)
	}
	if _, err := os.Stat(filepath.Join(home.Dir(), "usage")); !os.IsNotExist(err) {
		t.Fatal("product log changed")
	}
}

func TestUsageChatAndCompact(t *testing.T) {
	var calls atomic.Int32
	m := modelChat(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1); fmt.Fprintln(w, countedResponse) })
	m.history = nil
	m.usage, _ = newUsage(m.media.home, m.a.Dir, true, "")
	m.ask = func(turn *agent.Turn, emit func(string, string)) (string, error) {
		m.a.Emit = emit
		return m.a.Run(turn.Context, turn.Text, "")
	}
	m.send = func(msg tea.Msg) { m.Update(msg) }
	enter(m, "/budget 1")
	for _, bad := range []string{"/budget -1", "/budget 9007199254740992", "/usage 0", "/usage unknown"} {
		if _, err := m.dispatch(bad); err == nil || m.usage.limit != 1 {
			t.Fatal(bad)
		}
	}
	enter(m, "/budget")
	if !strings.Contains(m.note, "1") {
		t.Fatal(m.note)
	}
	cmd := enter(m, "first")
	if cmd == nil {
		t.Fatal(m.note)
	}
	if _, err := m.dispatch("/budget off"); err == nil {
		t.Fatal("changed active budget")
	}
	m.Update(cmd())
	if calls.Load() != 0 || !strings.Contains(m.note, "예산 초과") {
		t.Fatal(calls.Load(), m.note)
	}
	enter(m, "/budget off")
	enter(m, "/retry")
	cmd = keypress(m, 'y', tea.ModCtrl)
	if cmd == nil {
		t.Fatal("retry", m.note)
	}
	m.Update(cmd())
	if calls.Load() != 1 || !strings.Contains(m.transcript, "private-answer") {
		t.Fatal(m.note)
	}
	m.Update(modelTask(t, m, "/compact")())
	if m.a.Checkpoint == nil || calls.Load() != 2 {
		t.Fatal("summary", m.note)
	}
	keypress(m, tea.KeyEsc, 0)
	for _, arg := range []string{"audit", "1", "all", "cost", ""} {
		enter(m, strings.TrimSpace("/usage "+arg))
		if m.panel == nil {
			t.Fatal(arg, m.note)
		}
		view := strings.Join(m.panel.lines, "\n")
		if arg == "audit" && (strings.Count(view, "15 토큰 · 기록 합계 일치") != 2 || !strings.Contains(view, "compact") || !strings.Contains(view, "호출 기록 없음")) {
			t.Fatal(view)
		}
		if arg == "1" && (strings.Contains(view, "chat") || !strings.Contains(view, "compact")) {
			t.Fatal(view)
		}
		keypress(m, tea.KeyEsc, 0)
	}
}

func TestUsageTaskStatus(t *testing.T) {
	home, dir := config.Home(t.TempDir()), t.TempDir()
	u, err := newUsage(home, dir, true, "500")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"stop", "cancel", "complete"} {
		ctx, cancel := context.WithCancel(t.Context())
		ask := func(turn *agent.Turn, emit func(string, string)) (string, error) {
			meter := config.MeterFrom(turn.Context)
			release, err := meter.Reserve("first")
			if err != nil {
				t.Fatal("budget carried over", err)
			}
			release()
			amount := 510.0
			meter.Add(config.Call{Provider: "ollama", Model: "model", Input: &amount})
			if _, err = meter.Reserve("next"); err == nil {
				t.Fatal("second call allowed")
			}
			switch mode {
			case "stop":
				return "limit", nil
			case "cancel":
				cancel()
				return "", turn.Context.Err()
			}
			return "", nil
		}
		var warning string
		stop, err := u.ask(ask, &agent.Turn{Context: ctx}, func(kind, s string) { warning = s })
		cancel()
		if !strings.Contains(warning, "예산 도달") || (mode == "stop" && stop != "limit") || (mode == "cancel") != (err == context.Canceled) {
			t.Fatal(mode, warning, stop, err)
		}
	}
	text, err := u.home.Usage(dir, "all")
	if err != nil || strings.Count(text, "취소") != 1 || strings.Count(text, "중단") != 1 || strings.Count(text, "완료") != 1 {
		t.Fatal(text, err)
	}
}

func TestUsageOptIn(t *testing.T) {
	m := &chat{ctx: t.Context()}
	for _, s := range []string{"/usage", "/budget 12"} {
		if _, err := m.dispatch(s); err == nil || !strings.Contains(err.Error(), "--usage") {
			t.Fatal(s, err)
		}
	}
}
