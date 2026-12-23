package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/ollama"
)

func testEditor(t *testing.T) *editor {
	t.Helper()
	e := &editor{home: config.Home(t.TempDir()), dir: t.TempDir(), file: "a.txt"}
	put(t, filepath.Join(e.dir, e.file), "first\r\n")
	return e
}

func put(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
}

func checkFile(t *testing.T, e *editor, want string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.dir, e.file))
	if err != nil || string(data) != want {
		t.Fatalf("got %q, %v", data, err)
	}
}

func TestEditGuard(t *testing.T) {
	for _, tc := range []string{"deny", "cancel", "external", "policy", "editPolicy", "PATH", "missing", "other", "binary", "shell"} {
		t.Run(tc, func(t *testing.T) {
			e := testEditor(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			turn := &agent.Turn{Context: ctx}
			want := "first\r\n"
			args := jscompat.NewObject()
			_ = args.Set("path", e.file)
			_ = args.Set("content", "after")
			name := "write_file"
			prompt := true
			switch tc {
			case "PATH":
				_ = args.Set("PATH", "b.txt")
				prompt = false
			case "missing":
				e.file = "missing"
				_ = args.Set("path", e.file)
				prompt = false
			case "other":
				_ = args.Set("path", "b.txt")
				prompt = false
			case "binary":
				_ = args.Set("content", "a\x00b")
				prompt = false
			case "shell":
				name = "run_shell"
				prompt = false
			}
			asked := false
			execute := e.executor(turn, func(msg tea.Msg) {
				req := msg.(*approval)
				asked = true
				checkFile(t, e, want)
				switch tc {
				case "cancel":
					cancel()
				case "external":
					want = "outside"
					put(t, filepath.Join(e.dir, e.file), want)
				case "policy", "editPolicy":
					key := "write"
					if tc == "editPolicy" {
						key = "edit"
					}
					put(t, e.home.UserConfig(), "{\"policies\":{\"ollama\":{\""+key+"\":false}}}")
				}
				req.answer <- tc != "deny"
			})
			out := execute(ctx, name, args)
			if !out.Failed || asked != prompt {
				t.Fatal(out, asked)
			}
			if tc == "missing" {
				if _, err := os.Stat(filepath.Join(e.dir, e.file)); !os.IsNotExist(err) {
					t.Fatal("created")
				}
				return
			}
			checkFile(t, e, want)
			if err := e.undo(ctx); err == nil {
				t.Fatal("failed edit recorded")
			}
		})
	}
}

func TestEditUndo(t *testing.T) {
	e := testEditor(t)
	ctx := t.Context()
	exec := e.executor(&agent.Turn{Context: ctx}, func(msg tea.Msg) { msg.(*approval).answer <- true })
	for _, pair := range [][2]string{{"first", "mid"}, {"mid", "last"}} {
		args, _ := jscompat.From(map[string]string{"path": e.file, "old_string": pair[0], "new_string": pair[1]})
		if out := exec(ctx, "edit_file", args); out.Failed {
			t.Fatal(out)
		}
	}
	checkFile(t, e, "last\r\n")
	put(t, filepath.Join(e.dir, e.file), "outside")
	if err := e.undo(ctx); err == nil {
		t.Fatal("overwrote outside changes")
	}
	checkFile(t, e, "outside")
	put(t, filepath.Join(e.dir, e.file), "last\r\n")
	if err := e.undo(ctx); err != nil {
		t.Fatal(err)
	}
	checkFile(t, e, "first\r\n")
	if e.undo(ctx) == nil {
		t.Fatal("double undo")
	}
}

func TestApprovalKeys(t *testing.T) {
	for _, approve := range []bool{true, false} {
		m := &chat{ctx: t.Context(), draft: []rune("keep")}
		_ = m.turns.Submit("request", false)
		m.current = m.turns.Next(m.ctx)
		m.Update(tea.WindowSizeMsg{Width: 70, Height: 10})
		req := &approval{turn: m.current, file: "a.txt", before: "old한글\x1b[2J", after: strings.Repeat("x", 500) + "END", answer: make(chan bool, 1)}
		m.Update(req)
		m.Update(tea.PasteMsg{Content: "y"})
		if len(req.answer) != 0 || string(m.draft) != "keep" || strings.Contains(m.View().Content, "\x1b") || !strings.Contains(m.View().Content, "old한글") {
			t.Fatal(m.View())
		}
		m.Update(tea.KeyPressMsg{Code: tea.KeyPgDown})
		if !strings.Contains(m.View().Content, "END") {
			t.Fatal(m.View())
		}
		if approve {
			m.Update(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
		} else {
			m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
		}
		if len(req.answer) != 1 || <-req.answer != approve {
			t.Fatal("approval")
		}
		m.turns.Interrupt(true)
		m.Update(req)
		if len(req.answer) != 1 || <-req.answer {
			t.Fatal("stale")
		}
	}
}

func TestEditChatLoop(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	e := testEditor(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		switch calls.Add(1) {
		case 1:
			if !strings.Contains(string(body), "edit_file") {
				t.Error("missing schema")
			}
			fmt.Fprintln(w, `{"message":{"tool_calls":[{"function":{"name":"edit_file","arguments":{"path":"a.txt","old_string":"first","new_string":"다음"}}}]},"done":true}`)
		case 2:
			if !strings.Contains(string(body), "Edited ") {
				t.Error("no edit result")
			}
			fmt.Fprintln(w, `{"message":{"content":"ok"},"done":true}`)
		default:
			t.Error("unexpected model round")
		}
	}))
	defer server.Close()
	a := agent.New(agent.Config{Model: "local", Dir: e.dir, NumCtx: 8192, Threshold: 512, MaxTurns: 3, Restricted: true, Interactive: true, Tools: editTools(e.file), Ollama: ollama.New(server.URL)})
	h, err := newHistory(e.home, a)
	if err != nil {
		t.Fatal(err)
	}
	m := &chat{ctx: ctx, a: a, editor: e, history: h, ask: func(turn *agent.Turn, emit func(string, string)) (string, error) {
		a.Emit = emit
		return a.RunInput(turn.Context, agent.Input{Text: turn.Text})
	}}
	events := make(chan string, 4)
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithoutRenderer(), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutSignalHandler(), tea.WithFilter(func(_ tea.Model, msg tea.Msg) tea.Msg {
		switch msg.(type) {
		case *approval:
			events <- "approval"
		case completed:
			events <- "completed"
		}
		return msg
	}))
	m.send = p.Send
	done := make(chan error, 1)
	go func() { _, err := p.Run(); done <- err }()
	expect := func(want string) {
		t.Helper()
		select {
		case got := <-events:
			if got != want {
				t.Fatalf("got %q, want %q", got, want)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case err := <-done:
			t.Fatal("ended", err)
		}
	}
	p.Send(tea.PasteMsg{Content: "change"})
	p.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	expect("approval")
	checkFile(t, e, "first\r\n")
	p.Send(tea.KeyPressMsg{Code: 'y', Mod: tea.ModCtrl})
	expect("completed")
	checkFile(t, e, "다음\r\n")
	p.Send(tea.PasteMsg{Content: "/undo"})
	p.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	p.Send(tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl})
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	checkFile(t, e, "first\r\n")
	if calls.Load() != 2 || !strings.Contains(m.transcript, "되돌렸") || len(h.store.List(e.dir, 30)) != 1 {
		t.Fatal("incomplete chat", m.note)
	}
}

func TestPreviewFlags(t *testing.T) {
	e := testEditor(t)
	for _, args := range [][]string{{"-p", "hello", "--edit", e.file}, {"-p", "hello", "--save"}, {"--chat", "--edit", e.file, "--file", e.file}, {"--chat", "--edit", "missing"}, {"--chat", "--edit", ".env"}} {
		if run(t.Context(), e.home, e.dir, "", append([]string{"--model", "test"}, args...), io.Discard, io.Discard) != 1 {
			t.Fatal(args)
		}
	}
	checkFile(t, e, "first\r\n")
}
