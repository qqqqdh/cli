package config

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func write(t *testing.T, h Home, text string) {
	t.Helper()
	if err := os.MkdirAll(h.Dir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.UserConfig(), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestBrokenSettingsAreNotReplaced(t *testing.T) {
	h := Home(t.TempDir())
	const broken = `{"model":"mine",`
	write(t, h, broken)
	if h.SaveModelChoice("codex", "m", "") == nil {
		t.Fatal("must refuse")
	}
	if data, _ := os.ReadFile(h.UserConfig()); string(data) != broken {
		t.Fatalf("overwritten: %s", data)
	}
	got, err := h.Load(string(h), true)
	if err != nil || len(got.Warnings) != 1 || got.Config.Get("model").Text() != "llama3.1:8b" {
		t.Fatal(got, err)
	}
	if _, err := h.Policy("codex"); err == nil {
		t.Fatal("unreadable policy must not allow")
	}
}

func TestPolicy(t *testing.T) {
	h := Home(t.TempDir())
	if p, err := h.Policy("claude"); err != nil || p.Denied("shell") {
		t.Fatal(p, err)
	}
	write(t, h, "\uFEFF"+`{"policies":{"claude":{"shell":false,"read":true,"sandboxFiles":["a.js"]},"codex":{"edit":"no"},"antigravity":{"sandboxFiles":"all"}}}`)
	p, err := h.Policy("claude")
	if err != nil || !p.Denied("shell") || p.Denied("read") || p.Denied("edit") || !p.HasSandbox || len(p.SandboxFiles) != 1 {
		t.Fatal(p, err)
	}
	if _, err := h.Policy("codex"); err == nil {
		t.Fatal("a rule has to be true or false")
	}
	if p, err := h.Policy("antigravity"); err != nil || !p.HasSandbox || len(p.SandboxFiles) != 0 {
		t.Fatal(p, err)
	}
}

func TestTrustFollowsContent(t *testing.T) {
	h, cwd := Home(t.TempDir()), t.TempDir()
	if h.Trusted(cwd) {
		t.Fatal("trusted by default")
	}
	if _, err := h.Trust(cwd, "allow"); err != nil || !h.Trusted(cwd) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cwd+"/.ollacode", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ProjectConfig(cwd), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if h.Trusted(cwd) {
		t.Fatal("changed settings need a new decision")
	}
	if _, err := h.Trust(cwd, "maybe"); err == nil {
		t.Fatal("unknown action")
	}
}

func TestBudgetReservesParallelCalls(t *testing.T) {
	h := Home(t.TempDir())
	var notes []string
	one := 1000.0
	task, err := h.Track(context.Background(), string(h), "t", 2000, func(s string) { notes = append(notes, s) }, func(ctx context.Context) error {
		m := MeterFrom(ctx)
		release, err := m.Reserve(strings.Repeat("x", 3000))
		if err != nil {
			return err
		}
		if _, err := m.Reserve(strings.Repeat("x", 3000)); err == nil {
			t.Error("two estimates exceed the budget")
		}
		release()
		release()
		m.Add(Call{Provider: "p", Input: &one, Output: &one})
		if _, err := m.Reserve(""); err == nil {
			t.Error("budget is used up")
		}
		return context.Canceled
	})
	if err != context.Canceled || task.Status != "취소" || task.Pending != 0 || task.Spent != 2000 || len(notes) != 1 {
		t.Fatal(task, err, notes)
	}
	if text, err := h.Usage(string(h), "all"); err != nil || strings.Count(text, "취소") != 1 {
		t.Fatal(text, err) // logged exactly once
	}
}

func TestPanicIsStillLogged(t *testing.T) {
	h := Home(t.TempDir())
	func() {
		defer func() { _ = recover() }()
		_, _ = h.Track(context.Background(), string(h), "t", 0, nil, func(context.Context) error { panic("x") })
	}()
	if text, err := h.Usage(string(h), "all"); err != nil || strings.Count(text, "오류") != 1 {
		t.Fatal(text, err)
	}
}

func TestRecentUsageReadsWholeLines(t *testing.T) {
	file, tail := t.TempDir()+"/log", strings.Repeat("테스트", 9000)+"\n끝\n"
	if err := os.WriteFile(file, []byte(strings.Repeat("a\n", 100000)+tail), 0o600); err != nil {
		t.Fatal(err)
	}
	data, err := recentUsage(file, 2)
	if err != nil || !strings.HasSuffix(string(data), tail) || len(data) > 150000 { // of 281 KB: only the last blocks
		t.Fatal(len(data), err)
	}
}

func TestInvalidProfileChangesNothing(t *testing.T) {
	h := Home(t.TempDir())
	good, _ := jscompat.Parse([]byte(`{"providerModels":{"claude":"c"}}`))
	if _, err := h.SaveProfile(string(h), good, 0); err != nil {
		t.Fatal(err)
	}
	file, _ := h.profileFile(string(h))
	if err := os.WriteFile(file, []byte(`{"models":{"claude":"new","codex":{"model":3}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.LoadProfile(string(h), good, 7); err == nil || good.Get("providerModels").Get("claude").Text() != "c" {
		t.Fatal(string(good.Bytes()), err)
	}
}

func TestRoleAndWindow(t *testing.T) {
	cfg := jscompat.NewObject()
	if s, err := SetRole(cfg, "claude 검토 담당"); err != nil || s != "claude · 검토 담당" {
		t.Fatal(s, err)
	}
	if s, err := SetRole(cfg, "claude off"); err != nil || s != "claude · 기본 역할" {
		t.Fatal(s, err)
	}
	for _, bad := range []string{"", "gpt x", "claude", "claude " + strings.Repeat("x", 501)} {
		if _, err := SetRole(cfg, bad); err == nil {
			t.Error("accepted", len(bad))
		}
	}
	for value, ok := range map[string]bool{"4096": true, "2047": false, "2000001": false, "-1": false, "x": false, "default": true} {
		if err := SetWindow(cfg, "m", value); (err == nil) != ok {
			t.Error(value, err)
		}
	}
}
