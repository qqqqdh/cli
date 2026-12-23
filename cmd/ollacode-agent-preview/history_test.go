package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/convo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func savedChat(t *testing.T, home config.Home, dir string) *chat {
	t.Helper()
	a := agent.New(agent.Config{Dir: dir, Model: "local", System: "system"})
	h, err := newHistory(home, a)
	if err != nil {
		t.Fatal(err)
	}
	return &chat{ctx: t.Context(), a: a, history: h}
}

func enter(m *chat, s string) tea.Cmd {
	m.Update(tea.PasteMsg{Content: s})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	return cmd
}

func TestSaveResume(t *testing.T) {
	home, dir := config.Home(t.TempDir()), t.TempDir()
	m := savedChat(t, home, dir)
	enter(m, "private-text")
	user, _ := jscompat.From(map[string]any{"role": "user", "content": "private-text", "images": []string{"image-data"}})
	m.a.Messages = append(m.a.Messages, user)
	m.a.Checkpoint = &convo.Checkpoint{End: 2, Summary: "summary"}
	m.Update(completed{turn: m.current})
	list := m.history.store.List(dir, 30)
	if len(list) != 1 || len(list[0].Messages()) != 1 || list[0].Messages()[0].Get("images") != nil {
		t.Fatal("bad history", m.note)
	}
	if len(m.history.store.List(t.TempDir(), 30)) != 0 {
		t.Fatal("foreign directory")
	}
	if _, err := os.Stat(home.Sessions()); !os.IsNotExist(err) {
		t.Fatal("wrote product sessions")
	}
	if err := filepath.WalkDir(home.Dir(), func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if bytes.Contains(data, []byte("private-text")) {
			t.Fatal("plaintext")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	n := savedChat(t, home, dir)
	enter(n, "/sessions")
	if !strings.Contains(n.note, list[0].ID()) {
		t.Fatal(n.note)
	}
	enter(n, "/resume "+list[0].ID())
	if n.a.Checkpoint == nil || n.a.Checkpoint.Summary != "summary" {
		t.Fatal("checkpoint lost")
	}
	if len(n.a.Messages) != 2 || n.a.Messages[1].Get("content").Text() != "private-text\n[이미지 1개]" || n.history.doc.ID() == list[0].ID() {
		t.Fatal("resume", n.note)
	}
	enter(n, "next")
	n.Update(completed{turn: n.current})
	if len(n.history.store.List(dir, 30)) != 2 {
		t.Fatal("did not branch")
	}
}

func TestClosedRecovery(t *testing.T) {
	home, dir := config.Home(t.TempDir()), t.TempDir()
	m := savedChat(t, home, dir)
	enter(m, "interrupted")
	enter(m, "second")
	n := savedChat(t, home, dir)
	if items, err := n.history.rec.List(); err != nil || len(items) != 0 {
		t.Fatal("live record", err)
	}
	m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	m.Update(completed{turn: m.current})
	enter(n, "/recover")
	if !strings.Contains(n.note, "interrupted") {
		t.Fatal(n.note)
	}
	if enter(n, "/recover 1") != nil || n.current != nil || !n.turns.Paused || strings.Join(n.turns.Items, ",") != "interrupted,second" {
		t.Fatal(n.note, n.turns)
	}
	if items, err := n.history.rec.List(); err != nil || len(items) != 0 {
		t.Fatal("not claimed", err)
	}
	if enter(n, "/pending resume") == nil || n.current.Text != "interrupted" {
		t.Fatal("resume")
	}
	n.turns.Interrupt(true)
	n.Update(completed{turn: n.current})
}

func TestCancelledIsNotRecovered(t *testing.T) {
	home, dir := config.Home(t.TempDir()), t.TempDir()
	m := savedChat(t, home, dir)
	enter(m, "discard")
	enter(m, "also discard")
	m.Update(tea.KeyPressMsg{Code: 'x', Mod: tea.ModCtrl})
	m.Update(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	m.Update(completed{turn: m.current})
	n := savedChat(t, home, dir)
	if items, err := n.history.rec.List(); err != nil || len(items) != 0 {
		t.Fatal("restored cancelled request", err)
	}
}

func TestRecoverFailureRetainsOriginal(t *testing.T) {
	home, dir := config.Home(t.TempDir()), t.TempDir()
	m := savedChat(t, home, dir)
	if err := m.history.rec.Save("/undo", []string{"next"}, "previous", true); err != nil {
		t.Fatal(err)
	}
	n := savedChat(t, home, dir)
	enter(n, "/recover")
	if len(n.history.listed) != 1 {
		t.Fatal(n.note)
	}
	orig := n.history.listed[0].File
	badHome := config.Home(filepath.Join(t.TempDir(), "block"))
	put(t, string(badHome), "block")
	bad := savedChat(t, badHome, dir)
	good := n.history.rec
	n.history.rec = bad.history.rec
	enter(n, "/recover 1")
	if _, err := os.Stat(orig); err != nil || len(n.turns.Items) != 0 {
		t.Fatal("lost recovery", err)
	}
	n.history.rec = good
	if n.submit(false) != nil || len(n.turns.Items) != 2 || !strings.HasPrefix(n.turns.Items[0], "복구된 요청 검토") || !n.turns.Paused {
		t.Fatal("unsafe restore", n.note)
	}
}

func TestJournalFailurePauses(t *testing.T) {
	home := config.Home(filepath.Join(t.TempDir(), "blocked"))
	put(t, string(home), "block")
	m := savedChat(t, home, t.TempDir())
	if enter(m, "queue") != nil || !m.turns.Paused || len(m.turns.Items) != 1 || m.current != nil {
		t.Fatal("started without journal")
	}
}

func TestAbandonedRequest(t *testing.T) {
	// Exit a separate process without a completion or normal chat shutdown.
	if len(os.Args) == 5 && os.Args[2] == "--" {
		m := savedChat(t, config.Home(os.Args[3]), os.Args[4])
		if enter(m, "unfinished") == nil {
			t.Fatal(m.note)
		}
		enter(m, "later")
		return
	}
	home, dir := config.Home(t.TempDir()), t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestAbandonedRequest$", "--", string(home), dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	m := savedChat(t, home, dir)
	enter(m, "/recover")
	if enter(m, "/recover 1") != nil || !m.turns.Paused || strings.Join(m.turns.Items, ",") != "unfinished,later" {
		t.Fatal("abandoned record", m.note)
	}
}
