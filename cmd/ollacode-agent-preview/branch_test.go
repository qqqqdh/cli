package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/convo"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/session"
)

func branchChat(t *testing.T, home config.Home, dir string) *chat {
	t.Helper()
	m := savedChat(t, home, dir)
	for _, role := range []string{"user", "assistant"} {
		v, _ := jscompat.From(map[string]string{"role": role, "content": "original " + role})
		m.a.Messages = append(m.a.Messages, v)
	}
	m.a.Checkpoint = &convo.Checkpoint{End: 3, Summary: "decisions"}
	m.editor = &editor{last: &agent.Turn{}, before: "one", after: "two"}
	if err := m.save(); err != nil {
		t.Fatal(err)
	}
	return m
}

func branchBytes(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil || bytes.Contains(b, []byte("original user")) {
		t.Fatal("missing or plaintext", err)
	}
	return b
}

func TestBranchFork(t *testing.T) {
	home, dir := config.Home(t.TempDir()), t.TempDir()
	m := branchChat(t, home, dir)
	id := m.history.doc.ID()
	file := filepath.Join(config.Home(filepath.Join(home.Dir(), "agent-preview")).Sessions(), id+".json")
	before := branchBytes(t, file)
	enter(m, "/fork 다음 단계")
	if m.history.doc.ID() == id || m.history.doc.Title() != "다음 단계" || m.editor.last != nil || m.a.Checkpoint == nil {
		t.Fatal(m.note)
	}
	if len(m.history.store.List(dir, 30)) != 2 {
		t.Fatal("copy not saved")
	}
	enter(m, "/fork")
	if m.history.doc.Title() != "다음 단계 (복사)" || len(m.history.store.List(dir, 30)) != 3 {
		t.Fatal(m.note)
	}
	if !bytes.Equal(before, branchBytes(t, file)) {
		t.Fatal("original rewritten")
	}
	n := savedChat(t, home, dir)
	enter(n, "/resume")
	if n.panel == nil || !strings.Contains(n.View().Content, "다음 단계") {
		t.Fatal(n.note)
	}
	keypress(n, tea.KeyEnd, 0)
	keypress(n, tea.KeyEnter, 0)
	if n.panel != nil || n.history.doc.ID() == id || len(n.a.Messages) != 3 || n.a.Checkpoint == nil || n.a.Checkpoint.Summary != "decisions" {
		t.Fatal("resume picker", n.note)
	}
}

func TestBranchForkAfterResume(t *testing.T) {
	home, dir := config.Home(t.TempDir()), t.TempDir()
	m := branchChat(t, home, dir)
	enter(m, "/fork custom")
	n := savedChat(t, home, dir)
	enter(n, "/resume "+m.history.doc.ID())
	enter(n, "/fork")
	if n.history.doc.Title() != "custom (복사)" || len(n.history.store.List(dir, 30)) != 3 {
		t.Fatal("duplicate or unnamed copy", n.history.doc.Title(), len(n.history.store.List(dir, 30)))
	}
}

func TestRetryJournalAndPolicy(t *testing.T) {
	s := fixtureMedia(t)
	m := savedChat(t, s.home, s.dir)
	m.media = s
	m.Update(enter(m, "/image")())
	if len(s.staged) != 1 {
		t.Fatal(m.note)
	}
	attempts := 0
	m.ask = func(turn *agent.Turn, _ func(string, string)) (string, error) {
		attempts++
		in, err := s.input(turn.Context, turn.Text)
		if attempts == 1 {
			if err != nil || len(in.Images) != 1 {
				t.Fatal("missing clip", err)
			}
			return "", errors.New("offline")
		}
		if err == nil || len(in.Images) != 0 {
			t.Fatal("ignored read policy")
		}
		return "", err
	}
	m.Update(enter(m, "retry with clip")())
	good := m.history.rec
	blocked := config.Home(filepath.Join(t.TempDir(), "file"))
	put(t, string(blocked), "block")
	m.history.rec = savedChat(t, blocked, s.dir).history.rec
	enter(m, "/retry")
	if keypress(m, 'y', tea.ModCtrl) != nil || len(m.turns.Items) != 0 || len(s.staged) != 0 || m.current != nil || !strings.Contains(m.note, "저장 실패") {
		t.Fatal(m.note)
	}
	m.history.rec = good
	enter(m, "/retry")
	put(t, s.home.UserConfig(), `{"policies":{"ollama":{"read":false}}}`)
	cmd := keypress(m, 'y', tea.ModCtrl)
	if cmd == nil {
		t.Fatal(m.note)
	}
	m.Update(cmd())
	if attempts != 2 || !strings.Contains(m.note, "차단") {
		t.Fatal(attempts, m.note)
	}
}

func TestBranchGuards(t *testing.T) {
	m := savedChat(t, config.Home(t.TempDir()), t.TempDir())
	if _, err := m.dispatch("/fork"); err == nil || len(m.history.store.List(m.a.Dir, 30)) > 0 {
		t.Fatal("empty copy")
	}
	n := &chat{ctx: t.Context()}
	for _, s := range []string{"/archive", "/fork"} {
		if _, err := n.dispatch(s); err == nil || !strings.Contains(err.Error(), "--save") {
			t.Fatal("missing opt-in", s, err)
		}
	}
	m = branchChat(t, config.Home(t.TempDir()), t.TempDir())
	id := m.history.doc.ID()
	m.media = &media{staged: []pendingImage{{name: "new.png"}}}
	for _, s := range []string{"/fork", "/resume", "/archive"} {
		if _, err := m.dispatch(s); err == nil {
			t.Fatal("staged", s)
		}
	}
	m.media = nil
	m.turns.Items = []string{"pending"}
	if _, err := m.dispatch("/fork"); err == nil {
		t.Fatal("queued")
	}
	m.turns.Items = nil
	blocked := config.Home(filepath.Join(t.TempDir(), "bad"))
	put(t, string(blocked), "file")
	m.history.store = session.NewStore(blocked, session.NewVault(blocked))
	if _, err := m.dispatch("/fork failure"); err == nil || m.history.doc.ID() != id || m.editor.last == nil || m.history.dirty {
		t.Fatal("failed copy replaced original", err)
	}
}

func TestBranchArchive(t *testing.T) {
	home, dir := config.Home(t.TempDir()), t.TempDir()
	m := branchChat(t, home, dir)
	root := config.Home(filepath.Join(home.Dir(), "agent-preview")).Sessions()
	// Force the first record to be the oldest even on coarse clocks.
	id := m.history.doc.ID()
	path := filepath.Join(root, id+".json")
	before := branchBytes(t, path)
	old := time.Unix(1700000000, 0)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 30; i++ {
		m.history.doc = session.New(dir, "local")
		if err := m.save(); err != nil {
			t.Fatal(err)
		}
	}
	files, err := filepath.Glob(filepath.Join(root, "archive", "*-"+id+".json"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	other := savedChat(t, home, t.TempDir())
	enter(other, "/archive")
	if other.panel != nil || !strings.Contains(other.note, "없음") {
		t.Fatal("foreign archive", other.note)
	}
	n := savedChat(t, home, dir)
	n.Update(tea.WindowSizeMsg{Width: 44, Height: 9})
	original := n.history.doc.ID()
	enter(n, "/archive")
	if n.panel == nil || !strings.Contains(n.View().Content, "original user") {
		t.Fatal(n.note, n.View())
	}
	keypress(n, tea.KeyEnter, 0)
	if !strings.Contains(n.View().Content, "original assistant") || !strings.Contains(n.View().Content, "Ctrl+Y") {
		t.Fatal(n.View())
	}
	keypress(n, tea.KeyEsc, 0)
	if n.history.doc.ID() != original || len(n.a.Messages) != 1 {
		t.Fatal("changed while browsing")
	}
	enter(n, "/archive")
	keypress(n, tea.KeyEnter, 0)
	keypress(n, 'y', tea.ModCtrl)
	if n.panel != nil || n.history.doc.ID() == id || n.history.doc.ID() == original || n.a.Checkpoint == nil || n.a.Checkpoint.Summary != "decisions" || !strings.Contains(n.transcript, "original assistant") {
		t.Fatal("archive restore", n.note)
	}
	found := false
	for _, s := range n.history.store.List(dir, 30) {
		if s.ID() == n.history.doc.ID() {
			found = true
		}
	}
	if !found || !bytes.Equal(before, branchBytes(t, files[0])) {
		t.Fatal("copy missing or archive changed")
	}
}

func TestRetryConfirmation(t *testing.T) {
	m := &chat{ctx: t.Context(), media: &media{staged: []pendingImage{{name: "clip.png", clip: "bytes"}}}}
	enter(m, "ask")
	first := m.current
	keypress(m, tea.KeyEsc, 0)
	m.Update(completed{turn: first, err: context.Canceled})
	if !strings.Contains(m.note, "/retry") {
		t.Fatal(m.note)
	}
	enter(m, "/retry")
	if m.panel == nil || m.current != nil || !strings.Contains(m.View().Content, "Ctrl+Y") || !strings.Contains(m.View().Content, "ask") {
		t.Fatal(m.View())
	}
	keypress(m, tea.KeyEnter, 0)
	if m.current != nil || m.panel != nil {
		t.Fatal("Enter retried")
	}
	enter(m, "/retry")
	keypress(m, tea.KeyEsc, 0)
	if m.current != nil || m.panel != nil {
		t.Fatal("Esc retried")
	}
	enter(m, "/retry")
	if keypress(m, 'y', tea.ModCtrl) == nil || m.current == nil || m.current == first || m.current.Text != "ask" || len(m.media.active) != 1 || m.media.active[0].clip != "bytes" {
		t.Fatal(m.note)
	}
	next := m.current
	m.Update(completed{turn: first, err: errors.New("late")})
	if next != m.current {
		t.Fatal("late completion")
	}
	m.Update(completed{turn: next})
	enter(m, "/retry")
	if m.panel != nil || m.current != nil || !strings.Contains(m.note, "없습니다") {
		t.Fatal(m.note)
	}
}

func TestRetryIsolation(t *testing.T) {
	for _, action := range []string{"discard", "clear", "fork", "pending", "staged", "stop", "failed"} {
		t.Run(action, func(t *testing.T) {
			m := branchChat(t, config.Home(t.TempDir()), t.TempDir())
			enter(m, "again")
			done := completed{turn: m.current, err: errors.New("offline")}
			switch action {
			case "discard":
				keypress(m, 'x', tea.ModCtrl)
			case "pending":
				enter(m, "queued")
			case "stop":
				done.stop = "limit"
				done.err = nil
			}
			m.Update(done)
			switch action {
			case "clear", "fork":
				enter(m, "/"+action)
			case "staged":
				m.media = &media{staged: []pendingImage{{name: "other"}}}
			}
			enter(m, "/retry")
			want := action == "stop" || action == "failed"
			if (m.panel != nil) != want || m.current != nil {
				t.Fatal(m.note)
			}
		})
	}
}
