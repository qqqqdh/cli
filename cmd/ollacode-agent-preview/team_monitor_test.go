package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/team"
)

func TestTeamMonitorRequests(t *testing.T) {
	b := teamMonitor{Progress: team.Progress{ID: "deadbeef-001", Status: "검토 보류", Rows: []team.WorkerProgress{{Name: "codex", Provider: "claude", Ended: 1, Unconfirmed: 1, Pending: []string{"#21 block 미확인 · 만료 토큰", "#32 request 확인"}}}}}
	view := b.view(80).Content
	for _, text := range []string{"codex → claude", "미확인 1", "미해결 2", "#21 block", "#32 request"} {
		if !strings.Contains(view, text) {
			t.Fatal(view)
		}
	}
}
func TestTeamMonitorKeysAndCancel(t *testing.T) {
	m := nativeChat(t)
	const id = "deadc0de-123"
	base, err := m.media.home.Storage(m.media.dir, "teams")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, id)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	raw := `{"status":"작업 중","plan":{"codex":{"task":"second task"}},"workers":{"claude":{"provider":"claude","ended":1},"codex":{"provider":"codex","started":1,"changes":"two files"}}}`
	if err = os.WriteFile(filepath.Join(dir, "state.json"), []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	events := make(chan tea.Msg, 2)
	m.send = func(v tea.Msg) { events <- v }
	cmd, err := m.dispatch("/team monitor " + id)
	if err != nil || cmd == nil {
		t.Fatal(err)
	}
	go func() { events <- cmd() }()
	next := func() tea.Msg {
		select {
		case v := <-events:
			return v
		case <-time.After(4 * time.Second):
			t.Fatal("monitor timeout")
			return nil
		}
	}
	msg := next()
	if _, ok := msg.(team.Progress); !ok {
		t.Fatalf("%+v", msg)
	}
	m.Update(msg)
	press := func(code rune) { m.Update(tea.KeyPressMsg{Code: code}) }
	check := func(s string) {
		if got := m.View().Content; !strings.Contains(got, s) {
			t.Fatal(got)
		}
	}
	check("완료 1/3")
	press(tea.KeyTab)
	check("second task")
	press('d')
	check("two files")
	press('i')
	press(tea.KeyEsc)
	if m.monitor.typing || m.task == nil {
		t.Fatal("draft cancellation stopped monitor")
	}
	press('p')
	m.Update(tea.PasteMsg{Content: "check this"})
	press(tea.KeyEnter)
	files, err := filepath.Glob(filepath.Join(dir, "message-*"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	data, err := os.ReadFile(files[0])
	var note struct{ To, Body string }
	if err != nil || json.Unmarshal(data, &note) != nil || note.To != "codex" || note.Body != "우선 처리 요청 · check this" {
		t.Fatal(string(data), err)
	}
	press(tea.KeyEsc)
	for m.task != nil {
		m.Update(next())
	}
	if m.monitor != nil {
		t.Fatal("stale monitor")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.teamCommand(ctx, "monitor", "../bad"); err == nil {
		t.Fatal("invalid id")
	}
}
