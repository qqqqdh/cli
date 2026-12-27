package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	ui "github.com/qqqqdh/ollacode/internal/ui/text"
)

// Compare the compiled catalog with the actual JS commands and guide at runtime.
// Only the differential test needs Node or the original source tree.
func TestCommandParity(t *testing.T) {
	root := os.Getenv("OLLACODE_TARGET")
	if root == "" {
		root = "../.."
	}
	home := t.TempDir()
	cmd := exec.CommandContext(t.Context(), "node", "--input-type=module", "-e", `
 import fs from 'node:fs'
 import {rank} from './src/repl.js'
 import {commandGuide,quickMenu,wrapWords,compactPath} from './src/guide.js'
 const source=fs.readFileSync('src/repl.js','utf8')
 const entries=Array.from(source.matchAll(/^    (\w+):\s*cmd\('([^']+)'/gm),m=>({name:m[1],desc:m[2]}))
 const commands=Object.fromEntries(entries.map(e=>[e.name,e]))
 const needsArg=source.match(/const needsArg = new Set\(\[(.+?)\]\)/)[1].replaceAll("'","").split(',')
 const names=items=>items.map(e=>e.name)
 const ranks=Object.fromEntries(['model','re','ll','pn','작업','모델','team','zzz'].map(q=>[q,names(rank(entries,q))]))
 const guides=[18,40,80].flatMap(width=>['','/team','toString',...names(entries)].map(topic=>({width,topic,lines:commandGuide(commands,width,topic)})))
 const file='C:\\프로젝트\\긴 경로\\자료\\테스트.js'
 const words='연결 오류가 발생했습니다. 다음 명령으로 확인하세요.'
 console.log(JSON.stringify({entries,needsArg,ranks,quick:names(quickMenu),guides,file,words,short:compactPath(file,22),wrapped:wrapWords(words,20)}))`)
	cmd.Dir = root
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "SystemRoot=" + os.Getenv("SystemRoot"), "NO_COLOR=1", "PATH=" + os.Getenv("PATH")}
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(raw))
	}
	var ref struct {
		Entries                  []struct{ Name, Desc string }
		NeedsArg, Quick, Wrapped []string
		Ranks                    map[string][]string
		Guides                   []struct {
			Width int
			Topic string
			Lines []string
		}
		File, Words, Short string
	}
	if err := json.Unmarshal(bytes.TrimSpace(raw), &ref); err != nil {
		t.Fatal(err)
	}
	if len(ref.Entries) != 72 || len(builtins) != 72 {
		t.Fatal("expected 72 builtins")
	}
	seen := map[string]bool{}
	for i, j := range ref.Entries {
		c := builtins[i]
		if seen[c.name] || j.Name != c.name || j.Desc != c.desc || slices.Contains(ref.NeedsArg, c.name) != c.needsArg {
			t.Fatalf("catalog mismatch %q", j.Name)
		}
		seen[c.name] = true
	}
	ref.Ranks[""] = ref.Quick
	for q, want := range ref.Ranks {
		var got []string
		for _, c := range matches(q) {
			got = append(got, c.name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("rank %q: %v want %v", q, got, want)
		}
	}
	for _, tc := range ref.Guides {
		got := guide(tc.Width, tc.Topic, false)
		if !slices.Equal(got, tc.Lines) {
			t.Fatalf("guide mismatch width %d topic %s: %v want %v", tc.Width, tc.Topic, got, tc.Lines)
		}
	}
	if ui.CompactPath(ref.File, 22) != ref.Short || !slices.Equal(ui.WrapWords(ref.Words, 20), ref.Wrapped) {
		t.Fatal("UI-05/06 mismatch")
	}
}

func keypress(m *chat, k rune, mod tea.KeyMod) tea.Cmd {
	_, cmd := m.Update(tea.KeyPressMsg{Code: k, Mod: mod})
	return cmd
}

func TestCommandMenu(t *testing.T) {
	m := &chat{ctx: t.Context()}
	m.Update(tea.WindowSizeMsg{Width: 42, Height: 8})
	m.Update(tea.PasteMsg{Content: "/"})
	if !strings.Contains(m.View().Content, "/model") {
		t.Fatal(m.View().Content)
	}
	keypress(m, tea.KeyDown, 0)
	keypress(m, tea.KeyTab, 0)
	if string(m.draft) != "/resume " || m.current != nil {
		t.Fatal("tab submitted", string(m.draft))
	}
	keypress(m, 'u', tea.ModCtrl)
	enter(m, "/plan")
	if string(m.draft) != "/plan " || m.current != nil {
		t.Fatal("needs arg")
	}
	enter(m, "한글")
	if m.current != nil || !strings.Contains(m.note, "대화 세션") || string(m.draft) != "/plan 한글" {
		t.Fatal(m.note)
	}
	keypress(m, 'u', tea.ModCtrl)
	enter(m, "/help")
	if !strings.Contains(m.View().Content, "명령") {
		t.Fatal(m.View())
	}
	keypress(m, tea.KeyEnd, 0)
	if !strings.Contains(m.View().Content, "/yolo") {
		t.Fatal("last page", m.View())
	}
	m.Update(tea.WindowSizeMsg{Width: 21, Height: 6})
	for _, line := range strings.Split(m.View().Content, "\n") {
		if ui.Width(line) > 21 {
			t.Fatal(line)
		}
	}
	if strings.Count(m.View().Content, "\n") >= 6 {
		t.Fatal("height")
	}
	keypress(m, tea.KeyEsc, 0)
	enter(m, "/help /team")
	if !strings.Contains(m.View().Content, "/team") {
		t.Fatal(m.View())
	}
	keypress(m, tea.KeyEsc, 0)
	enter(m, "/toString")
	if m.current != nil || !strings.Contains(m.note, "찾을 수") {
		t.Fatal("unknown command", m.note)
	}
}

func TestInputRecall(t *testing.T) {
	h, dir := config.Home(t.TempDir()), t.TempDir()
	m := savedChat(t, h, dir)
	for _, s := range []string{"첫 질문", "다른 질문", "첫 질문"} {
		enter(m, s)
		m.Update(completed{turn: m.current})
	}
	m.Update(tea.PasteMsg{Content: "작성 중"})
	keypress(m, tea.KeyUp, 0)
	if string(m.draft) != "첫 질문" {
		t.Fatal("up", string(m.draft))
	}
	keypress(m, tea.KeyDown, 0)
	if string(m.draft) != "작성 중" {
		t.Fatal("lost draft")
	}
	keypress(m, tea.KeyF1, 0)
	if !strings.Contains(m.View().Content, "local") {
		t.Fatal(m.View())
	}
	keypress(m, tea.KeyEsc, 0)
	if string(m.draft) != "작성 중" {
		t.Fatal("home lost draft")
	}
	n := savedChat(t, h, dir)
	keypress(n, 'r', tea.ModCtrl)
	n.Update(tea.PasteMsg{Content: "다른"})
	keypress(n, tea.KeyEnter, 0)
	if string(n.draft) != "다른 질문" || n.current != nil {
		t.Fatal("search", string(n.draft))
	}
	if _, err := os.Stat(filepath.Join(h.Dir(), "input-history-v2")); !os.IsNotExist(err) {
		t.Fatal("product history touched")
	}
}

func TestCommandRouting(t *testing.T) {
	m := savedChat(t, config.Home(t.TempDir()), t.TempDir())
	enter(m, "/bind F3 home")
	keypress(m, tea.KeyF3, 0)
	if !strings.Contains(m.View().Content, "홈") {
		t.Fatal("binding", m.View())
	}
	keypress(m, tea.KeyEsc, 0)
	enter(m, "/bind F3 off")
	keypress(m, tea.KeyF3, 0)
	if strings.Contains(m.View().Content, "다음 작업") {
		t.Fatal("binding not removed")
	}
	enter(m, "/bind F2 shell")
	if !strings.Contains(m.note, "F2") {
		t.Fatal("invalid bind")
	}
	keypress(m, 'u', tea.ModCtrl)
	enter(m, "running")
	first := m.current
	enter(m, "next")
	enter(m, "/pending pause")
	if !m.turns.Paused || !m.turns.Accepts(first) {
		t.Fatal("paused wrong turn")
	}
	enter(m, "/help pending")
	if !m.turns.Accepts(first) || !strings.Contains(m.View().Content, "/pending") {
		t.Fatal("help interrupted work")
	}
	keypress(m, tea.KeyEsc, 0)
	if !m.turns.Accepts(first) {
		t.Fatal("esc interrupted worker")
	}
	m.Update(completed{turn: first})
	if m.current != nil || len(m.turns.Items) != 1 {
		t.Fatal("resumed queue")
	}
	enter(m, "/pending clear")
	if enter(m, "/exit") == nil || !m.quitting {
		t.Fatal("exit")
	}
}

func TestCommandErrorVisible(t *testing.T) {
	m := &chat{ctx: t.Context()}
	enter(m, "/recover")
	if !strings.Contains(m.View().Content, "--save") {
		t.Fatal("error hidden behind completions")
	}
	keypress(m, 'u', tea.ModCtrl)
	enter(m, "/ex")
	if m.quitting || string(m.draft) != "/exit " {
		t.Fatal("partial command was executed")
	}
}

func TestFindPreservesDraft(t *testing.T) {
	m := savedChat(t, config.Home(t.TempDir()), t.TempDir())
	for _, s := range []string{"한국어 질문", "other text"} {
		msg, _ := jscompat.From(map[string]string{"role": "user", "content": s})
		m.a.Messages = append(m.a.Messages, msg)
	}
	m.Update(tea.PasteMsg{Content: "unfinished"})
	keypress(m, 'f', tea.ModCtrl)
	m.Update(tea.PasteMsg{Content: "한국어"})
	if v := m.View().Content; !strings.Contains(v, "한국어 질문") || strings.Contains(v, "other text") {
		t.Fatal("search results", v)
	}
	keypress(m, tea.KeyEsc, 0)
	if string(m.draft) != "unfinished" {
		t.Fatal("lost draft", string(m.draft))
	}
}

func TestChangesIsReadOnly(t *testing.T) {
	m := savedChat(t, config.Home(t.TempDir()), t.TempDir())
	e := testEditor(t)
	m.editor = e
	e.before, e.after, e.last = "line\nhello\n", "line\nworld\n", &agent.Turn{}
	enter(m, "/changes")
	if v := m.View().Content; !strings.Contains(v, "hello") || !strings.Contains(v, "world") || strings.Contains(v, "Ctrl+Y") {
		t.Fatal(v)
	}
	keypress(m, 'y', tea.ModCtrl)
	keypress(m, tea.KeyEsc, 0)
	if e.last == nil || m.dialog != nil || m.current != nil {
		t.Fatal("edit state changed")
	}
	checkFile(t, e, "first\r\n")
}

func TestCommandIsolation(t *testing.T) {
	m := savedChat(t, config.Home(t.TempDir()), t.TempDir())
	enter(m, "active")
	turn := m.current
	for _, name := range []string{"plan", "edit", "review", "mode", "team", "duo", "git", "mcp", "rewind", "provider", "yolo"} {
		if _, err := m.dispatch("/" + name + " example"); err == nil || m.current != turn || m.task != nil || len(m.turns.Items) > 0 {
			t.Fatal(name)
		}
	}
	enter(m, "/clear")
	if !m.turns.Accepts(turn) {
		t.Fatal("cleared active request")
	}
	m.Update(completed{turn: turn})
	id := m.history.doc.ID()
	keypress(m, 'u', tea.ModCtrl)
	enter(m, "/clear")
	if m.history.doc.ID() == id || m.transcript != "" || len(m.a.Messages) != 1 {
		t.Fatal("not cleared")
	}
}

func TestNavigationProgram(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	m := &chat{ctx: ctx}
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(nil), tea.WithoutRenderer(), tea.WithOutput(io.Discard), tea.WithoutSignalHandler())
	m.send = p.Send
	done := make(chan error, 1)
	go func() { _, err := p.Run(); done <- err }()
	p.Send(tea.WindowSizeMsg{Width: 42, Height: 8})
	p.Send(tea.PasteMsg{Content: "/help"})
	for _, k := range []rune{tea.KeyEnter, tea.KeyEnd, tea.KeyEsc, tea.KeyF1, tea.KeyEsc} {
		p.Send(tea.KeyPressMsg{Code: k})
	}
	p.Send(tea.PasteMsg{Content: "/exit"})
	p.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	select {
	case err := <-done:
		if err != nil || !m.quitting || m.current != nil || m.panel != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestApprovalBeforeMenu(t *testing.T) {
	m := &chat{ctx: t.Context()}
	enter(m, "request")
	m.Update(tea.PasteMsg{Content: "/h"})
	req := &approval{turn: m.current, file: "a.txt", before: "x", after: "y", answer: make(chan bool, 1)}
	m.Update(req)
	keypress(m, tea.KeyEsc, 0)
	if m.turns.Accepts(m.current) || len(req.answer) != 1 || <-req.answer || string(m.draft) != "/h" {
		t.Fatal("completion intercepted approval cancellation")
	}
}
