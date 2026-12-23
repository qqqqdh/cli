package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/agent"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/ollama"
)

func modelChat(t *testing.T, handle http.HandlerFunc) *chat {
	t.Helper()
	srv := httptest.NewServer(handle)
	t.Cleanup(srv.Close)
	home, dir := config.Home(t.TempDir()), t.TempDir()
	m := savedChat(t, home, dir)
	m.media = &media{home: home, dir: dir}
	opts, _ := jscompat.Parse([]byte(`{"num_ctx":16384,"temperature":0.2}`))
	m.a = agent.New(agent.Config{Dir: dir, System: "system", Model: "local", Options: opts, NumCtx: 16384, Threshold: 12000, MaxTurns: 2, Ollama: ollama.New(srv.URL), Tools: []agent.Tool{{Name: "read_file"}}})
	return m
}

func modelTask(t *testing.T, m *chat, s string) tea.Cmd {
	t.Helper()
	cmd := enter(m, s)
	if cmd == nil {
		t.Fatalf("%s did not start: %s", s, m.note)
	}
	return cmd
}

func TestModelSettings(t *testing.T) {
	m := modelChat(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected HTTP") })
	for _, n := range []int{2048, 2000000, 4096} {
		enter(m, fmt.Sprintf("/window %d", n))
		got, _ := m.a.Options.Get("num_ctx").Num()
		if m.a.Config.NumCtx != n || m.a.Conversation.NumCtx != n || m.a.Conversation.Threshold != min(n, 12000) || int(got) != n {
			t.Fatal(n, m.note)
		}
	}
	for _, s := range []string{"/window 2047", "/window 2000001", "/window +4096", "/window 2e4", "/think bad", "/economy bad", "/models extra"} {
		if _, err := m.dispatch(s); err == nil || m.a.Config.NumCtx != 4096 {
			t.Fatal(s)
		}
	}
	enter(m, "/window default")
	enter(m, "/economy on")
	enter(m, "/economy")
	enter(m, "/think")
	if m.a.Conversation.NumCtx != 16384 || !m.a.Conversation.Economy || !m.a.Think.Truthy() || !m.a.ShowThinking {
		t.Fatal(m.note)
	}
	enter(m, "/think off")
	enter(m, "/economy off")
	if m.a.Think == nil || m.a.Think.Truthy() || m.a.ShowThinking || m.a.Conversation.Economy {
		t.Fatal("off")
	}
	enter(m, "active")
	for _, s := range []string{"/model b", "/compact", "/window 2048", "/think on", "/economy on"} {
		if _, err := m.dispatch(s); err == nil {
			t.Fatal("changed during request", s)
		}
	}
}

const modelTags = `{"models":[{"name":"local"},{"name":"second:1"},{"name":"bad\nname"},{"name":"second:1"},{"name":"remote:cloud"},{"name":"remote:5b-cloud"},{"name":"remote:test","remote_host":"https://invalid.example"}]}`

func TestModelPickerAndRequest(t *testing.T) {
	bodies := make(chan *jscompat.Value, 5)
	m := modelChat(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/tags":
			fmt.Fprint(w, modelTags)
		case "/api/chat":
			data, _ := io.ReadAll(r.Body)
			body, _ := jscompat.Parse(data)
			bodies <- body
			if body.Get("model").Text() == "local" && len(body.Get("tools").Items()) > 0 {
				http.Error(w, "model does not support tools", 400)
				return
			}
			fmt.Fprintln(w, `{"done":true,"message":{"content":"ok"}}`)
		default:
			t.Error(r.URL.Path)
		}
	})
	if _, err := m.a.Run(t.Context(), "first", ""); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 2 {
		t.Fatal("expected tools retry", len(bodies))
	}
	<-bodies
	<-bodies
	enter(m, "/window 4096")
	m.Update(modelTask(t, m, "/models")())
	if !strings.Contains(m.View().Content, "second:1") || strings.Contains(m.View().Content, "bad") || strings.Contains(m.View().Content, "remote") || strings.Count(m.View().Content, "second:1") != 1 {
		t.Fatal(m.View())
	}
	keypress(m, tea.KeyEsc, 0)
	m.Update(modelTask(t, m, "/model")())
	keypress(m, tea.KeyDown, 0)
	keypress(m, tea.KeyEsc, 0)
	if m.a.Model != "local" {
		t.Fatal("changed on cancel")
	}
	m.Update(modelTask(t, m, "/model")())
	keypress(m, tea.KeyDown, 0)
	keypress(m, tea.KeyEnter, 0)
	if m.a.Model != "second:1" || m.a.Config.NumCtx != 16384 || len(m.a.Messages) != 3 {
		t.Fatal(m.a.Model, m.note)
	}
	enter(m, "/window 2048")
	enter(m, "/think on")
	if _, err := m.a.Run(t.Context(), "next", ""); err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 1 {
		t.Fatal(len(bodies))
	}
	b := <-bodies
	n, _ := b.Get("options").Get("num_ctx").Num()
	temp, _ := b.Get("options").Get("temperature").Num()
	if b.Get("model").Text() != "second:1" || !b.Get("think").Truthy() || n != 2048 || temp != 0.2 || len(b.Get("tools").Items()) != 1 || len(b.Get("messages").Items()) != 4 {
		t.Fatal(string(b.Bytes()))
	}
	if err := m.save(); err != nil || m.history.store.List(m.a.Dir, 1)[0].Doc.Get("model").Text() != "second:1" {
		t.Fatal("saved model", err)
	}
	m.Update(modelTask(t, m, "/model missing")())
	if m.a.Model != "second:1" || m.note == "" {
		t.Fatal("unknown model")
	}
	m.Update(modelTask(t, m, "/model local")())
	if m.a.Model != "local" || m.a.Config.NumCtx != 4096 {
		t.Fatal(m.note)
	}
}

func TestModelCancelAndPolicy(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	m := modelChat(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-started:
			fmt.Fprint(w, modelTags)
		default:
			close(started)
			select {
			case <-r.Context().Done():
				close(stopped)
			case <-time.After(3 * time.Second):
			}
		}
	})
	work := modelTask(t, m, "/models")
	results := make(chan tea.Msg, 1)
	go func() { results <- work() }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("no request")
	}
	enter(m, "ignored")
	keypress(m, tea.KeyEsc, 0)
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("request still running")
	}
	m.Update(<-results)
	if m.panel != nil || m.current != nil || len(m.draft) > 0 {
		t.Fatal("input leaked")
	}
	late := modelTask(t, m, "/model second:1")()
	keypress(m, tea.KeyEsc, 0)
	m.Update(late)
	if m.a.Model != "local" {
		t.Fatal("late switch")
	}
	m.Update(modelTask(t, m, "/model")())
	home := m.media.home
	if err := os.MkdirAll(home.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(home.UserConfig(), []byte(`{"policies":{"ollama":{"model":false}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	keypress(m, tea.KeyDown, 0)
	keypress(m, tea.KeyEnter, 0)
	if m.a.Model != "local" || !strings.Contains(m.note, "차단") {
		t.Fatal(m.note)
	}
	for _, s := range []string{"/models", "/model second:1", "/compact"} {
		if _, err := m.dispatch(s); err == nil {
			t.Fatal("ignored policy", s)
		}
	}
}

func TestModelHint(t *testing.T) {
	m := &chat{ctx: t.Context()}
	m.insert("/model")
	if got := m.choices()[0].label; strings.Contains(got, "Codex") || !strings.Contains(got, "로컬") {
		t.Fatal(got)
	}
}

func TestModelThinkingDisplay(t *testing.T) {
	m := modelChat(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected HTTP") })
	enter(m, "/think on")
	enter(m, "question")
	m.Update(output{m.current, "thinking", "one"})
	m.Update(output{m.current, "thinking", "two"})
	if !strings.Contains(m.View().Content, "onetwo") {
		t.Fatal("missing stream")
	}
	m.Update(output{m.current, "text", "answer"})
	if !strings.Contains(m.transcript, "\nanswer") || strings.Contains(m.transcript, "onetwo") {
		t.Fatal("thought included in answer", m.transcript)
	}
	m.Update(completed{turn: m.current})
}

func TestModelLocalOllama(t *testing.T) {
	if os.Getenv("OLLACODE_PREVIEW_LLAMA") != "1" {
		t.Skip("set OLLACODE_PREVIEW_LLAMA=1 with local llama3.1:8b installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	home, dir := config.Home(t.TempDir()), t.TempDir()
	a := agent.New(agent.Config{Dir: dir, System: "Answer briefly.", Model: "initial", MaxTurns: 2, NumCtx: 16384, Threshold: 12000, Ollama: ollama.New("http://127.0.0.1:11434")})
	m := &chat{a: a, media: &media{home: home, dir: dir}, ctx: ctx}
	m.Update(modelTask(t, m, "/model llama3.1:8b")())
	if a.Model != "llama3.1:8b" {
		t.Fatal(m.note)
	}
	enter(m, "/window 16384")
	enter(m, "/economy on")
	if stop, err := a.Run(ctx, "What is the capital of France? Answer in one word.", ""); err != nil || stop != "" || len(a.Messages) != 3 || !strings.Contains(a.Messages[2].Get("content").Text(), "Paris") {
		t.Fatal("unexpected local answer", stop, err)
	}
	m.Update(modelTask(t, m, "/compact")())
	if a.Checkpoint == nil || a.Checkpoint.End != 3 || strings.HasPrefix(a.Checkpoint.Summary, "[원문 발췌]") || len(a.Messages) != 3 {
		t.Fatal("no completed local summary", m.note)
	}
}

func TestModelCompact(t *testing.T) {
	m := modelChat(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected HTTP") })
	for _, role := range []string{"user", "assistant"} {
		v, _ := jscompat.From(map[string]string{"role": role, "content": "original " + role})
		m.a.Messages = append(m.a.Messages, v)
	}
	m.a.Summarize = func(ctx context.Context, msgs []*jscompat.Value, limit int) (string, bool, error) {
		if !strings.Contains(msgs[0].Get("content").Text(), "결정") || !strings.Contains(msgs[1].Get("content").Text(), "original user") {
			t.Error("focus or original lost")
		}
		return "summary", true, nil
	}
	late := modelTask(t, m, "/compact 결정")()
	keypress(m, tea.KeyEsc, 0)
	m.Update(late)
	if m.a.Checkpoint != nil || len(m.history.store.List(m.a.Dir, 1)) != 0 {
		t.Fatal("stored cancelled summary")
	}
	m.Update(modelTask(t, m, "/compact 결정")())
	if m.a.Checkpoint == nil || m.a.Checkpoint.End != 3 || m.a.Checkpoint.Summary != "summary" || len(m.a.Messages) != 3 || !strings.Contains(m.View().Content, "summary") {
		t.Fatal(m.note)
	}
	list := m.history.store.List(m.a.Dir, 1)
	if len(list) != 1 || len(list[0].Messages()) != 2 || list[0].Doc.Get("checkpoint").Get("summary").Text() != "summary" {
		t.Fatal("missing checkpoint")
	}
	keypress(m, tea.KeyEsc, 0)
	m.Update(modelTask(t, m, "/compact")())
	if !strings.Contains(m.note, "없습니다") {
		t.Fatal(m.note)
	}
}
