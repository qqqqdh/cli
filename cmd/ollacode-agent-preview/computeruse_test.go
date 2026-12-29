package main

import (
	tea "charm.land/bubbletea/v2"
	"context"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestComputerUse(t *testing.T) {
	m := &chat{ctx: t.Context(), a: agent.New(agent.Config{Interactive: true, Restricted: true}), media: &media{home: config.Home(t.TempDir()), dir: t.TempDir()}}
	if err := m.initExtensions(); err != nil {
		t.Fatal(err)
	}
	defer m.ext.close()
	m.loadSkills()
	skill, ok := m.ext.registry.Get("/computeruse")
	if !ok || skill.Source != "builtin" {
		t.Fatal(skill)
	}
	text, err := m.ext.registry.Render(skill, "계산")
	if err != nil || !strings.Contains(text, "Goal: 계산") {
		t.Fatal(text, err)
	}
	if runtime.GOOS != "windows" || runtime.GOARCH == "386" {
		if m.desktopEnabled() {
			t.Fatal("unsupported platform")
		}
		return
	}
	if len(m.a.Tools) != 5 || m.a.Tools[0].Name != "computeruse_windows" {
		t.Fatal(m.a.Tools)
	}
	if _, err := m.dispatch("/computeruse 계산"); err != nil {
		t.Fatal(err)
	}
	if m.current == nil || m.current.Text != "Computer Use --background 계산" {
		t.Fatal("missing skill turn")
	}
	args, _ := jscompat.Parse([]byte(`{}`))
	call := func(ctx context.Context) agent.Outcome { return m.a.Execute(ctx, "computeruse_windows", args) }
	count := 0
	m.send = func(v tea.Msg) { count++; v.(*approval).answer <- false }
	if result := call(t.Context()); !result.Failed || count != 1 || !strings.Contains(result.Text, "취소") {
		t.Fatal(result)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !call(ctx).Failed || count != 1 {
		t.Fatal("cancelled call requested permission")
	}
	path := m.media.home.UserConfig()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	m.send = func(v tea.Msg) {
		count++
		if err := os.WriteFile(path, []byte(`{"policies":{"ollama":{"shell":false}}}`), 0600); err != nil {
			t.Fatal(err)
		}
		v.(*approval).answer <- true
	}
	if result := call(t.Context()); !result.Failed || !strings.Contains(result.Text, "차단") || count != 2 {
		t.Fatal(result)
	}
	if !call(t.Context()).Failed || count != 2 {
		t.Fatal("policy denial must precede approval")
	}
	m.ext.mode = "설계"
	if m.desktopEnabled() {
		t.Fatal("plan mode")
	}
	m.ext.mode = "일반"
	m.ext.source = "codex"
	if m.desktopEnabled() {
		t.Fatal("external provider")
	}
	if !m.desktopPlanEnabled() || m.desktopPolicy(true) == nil {
		t.Fatal("lost local desktop policy")
	}
	for _, src := range []string{"antigravity", "claude", "codex"} {
		m.ext.source = src
		if err := os.WriteFile(path, []byte(`{"policies":{"`+src+`":{"write":false}}}`), 0700); err != nil {
			t.Fatal(err)
		}
		if !m.desktopPlanEnabled() || m.desktopEnabled() || m.desktopPolicy(true) == nil || m.desktopPolicy(false) != nil {
			t.Fatal(src)
		}
	}
	m.ext.source = "unknown"
	if m.desktopPlanEnabled() {
		t.Fatal("unknown provider")
	}
}
