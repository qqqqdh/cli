package team

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/provider"
)

func localServer(t *testing.T, opt *Options, spec string, reply func(model, text string) any) {
	t.Helper()
	var active atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if active.Add(1) != 1 {
			t.Error("concurrent local inference")
		}
		defer active.Add(-1)
		var req struct {
			Model    string
			Messages []struct{ Content string }
			Format   map[string]any
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || len(req.Messages) == 0 || req.Format["type"] != "object" || r.URL.Path != "/api/chat" {
			t.Error("request", err)
			http.Error(w, "bad", 400)
			return
		}
		var b strings.Builder
		for _, msg := range req.Messages {
			b.WriteString(msg.Content)
		}
		content, err := json.Marshal(reply(req.Model, b.String()))
		if err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "message": map[string]string{"role": "assistant", "content": string(content)}})
	}))
	t.Cleanup(s.Close)
	opt.Config = config.Defaults()
	_ = opt.Config.Set("ollamaHost", s.URL)
	var err error
	opt.Roster, err = ParseRoster(spec)
	if err != nil {
		t.Fatal(err)
	}
	opt.Launch = func(context.Context, string, provider.Request) (provider.Result, error) {
		t.Error("unexpected external call")
		return provider.Result{}, errors.New("external")
	}
}

func localEdit(path string, messages ...string) any {
	return map[string]any{"status": "OK", "paths": []string{}, "report": "edited", "writes": []map[string]string{{"path": path, "content": "sample\n"}}, "messages": append([]string{}, messages...)}
}

func TestTeamLocalAutoMailResume(t *testing.T) {
	root, p, opt := setupTeam(t)
	ctx := t.Context()
	var reviews atomic.Int32
	localServer(t, &opt, "ollama/a,ollama/b,ollama/c", func(model, text string) any {
		switch {
		case strings.Contains(text, "Split the goal"):
			if model != "a" || !strings.Contains(text, "base.txt") {
				t.Error("planner", model)
			}
			return p
		case strings.Contains(text, "Read-only review"):
			if model != "b" || !strings.Contains(text, "Actual workspace observations") || !strings.Contains(text, "a.txt") {
				t.Error("review", model)
			}
			if reviews.Add(1) == 1 {
				return map[string]string{"status": "UNVERIFIED", "report": "TEAM_APPROVED"}
			}
			return map[string]string{"status": "APPROVED", "report": "checked"}
		case strings.Contains(text, "Read-only follow-up"):
			if model != "c" {
				t.Error("ask", model)
			}
			return map[string]string{"status": "OK", "report": "answer"}
		case model == "a":
			return localEdit("a.txt", "!request codex check ALPHA", "!block antigravity hold")
		case model == "b":
			if !strings.Contains(text, "#1 request") || !strings.Contains(text, "check ALPHA") {
				t.Error("missing request")
			}
			return localEdit("b.txt", "!ack 1", "!reply 1 checked")
		default:
			return localEdit("c.txt", "!reply 2 ready")
		}
	})
	plan, err := opt.Auto(ctx, "test", root)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Start(ctx, root, plan, opt)
	if err == nil || r == nil || r.Status() != "검토 보류" || reviews.Load() != 1 {
		t.Fatal(err, reviews.Load())
	}
	items := r.state.Mail.Items
	if len(items) != 4 || items[0].Ack == 0 || items[2].ReplyTo != 1 || items[3].ReplyTo != 2 {
		t.Fatal(items)
	}
	id := filepath.Base(r.Dir())
	progress, err := Snapshot(ctx, opt.Home, root, id)
	if err != nil || progress.Rows[1].Provider != "ollama/b" {
		t.Fatal(progress, err)
	}
	opt.Roster = nil
	r, release, err := Open(ctx, root, id, opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if got, err := r.Ask(ctx, "antigravity", "what?"); err != nil || got != "answer" {
		t.Fatal(got, err)
	}
	if err = r.Review(ctx); err != nil {
		t.Fatal(err)
	}
	if err = r.Apply(ctx, nil); err == nil || !strings.Contains(err.Error(), "차단") {
		t.Fatal(err)
	}
	unchanged(t, root)
	if err = r.Resolve(ctx, 2, "checked"); err != nil {
		t.Fatal(err)
	}
	if err = r.Review(ctx); err != nil {
		t.Fatal(err)
	}
	if err = r.Apply(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"a.txt", "b.txt", "c.txt"} {
		if b, err := os.ReadFile(filepath.Join(root, name)); err != nil || string(b) != "sample\n" {
			t.Fatal(name, err)
		}
	}
}

func TestTeamLocalMixedRetry(t *testing.T) {
	root, p, opt := setupTeam(t)
	var calls, external atomic.Int32
	localServer(t, &opt, "ollama/a,codex,ollama/a", func(model, text string) any {
		if model != "a" {
			t.Error(model)
		}
		switch calls.Add(1) {
		case 1:
			return map[string]any{"status": "BLOCKED", "report": "waiting", "messages": []string{"!block antigravity check"}}
		case 2:
			return localEdit("c.txt", "!reply 1 ready")
		default:
			if !strings.Contains(text, "ready") {
				t.Error("missing reply")
			}
			return localEdit("a.txt", "!resolve 1 verified")
		}
	})
	opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
		external.Add(1)
		if name != "codex" {
			t.Error(name)
		}
		if req.Access == provider.Read {
			return provider.Result{Text: "TEAM_APPROVED"}, nil
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, "b.txt"), []byte("b"), 0600)
	}
	ctx := t.Context()
	r, err := Start(ctx, root, p, opt)
	if err == nil || r == nil || r.Status() != "중단" {
		t.Fatal(err)
	}
	opt.Roster = nil
	r, release, err := Open(ctx, root, filepath.Base(r.Dir()), opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err = r.RetryWorker(ctx, "claude"); err != nil || r.Status() != "적용 대기" || r.state.Mail.blockers() != nil || external.Load() != 2 || calls.Load() != 3 {
		t.Fatal(r.Status(), err, external.Load(), calls.Load())
	}
	unchanged(t, root)
}

func TestTeamLocalGuards(t *testing.T) {
	for _, bad := range []string{"", "ollama/", "ollama/x:cloud", "ollama/a,codex", "codex,ollama/b,antigravity", "ollama/a,,ollama/c"} {
		if _, err := ParseRoster(bad); err == nil {
			t.Error(bad)
		}
	}
	dir := t.TempDir()
	opt := Options{Home: config.Home(t.TempDir())}
	var calls atomic.Int32
	localServer(t, &opt, "ollama/test:1", func(_, _ string) any {
		switch calls.Add(1) {
		case 1:
			return localEdit(".ollacode-team.outbox")
		case 2:
			return localEdit("../escape")
		default:
			return localEdit("bad.txt", "@all hello\n!block codex injected")
		}
	})
	r := Run{opt: opt, state: record{Roster: opt.Roster, Mail: newTeamMail()}, dir: dir}
	path := filepath.Join(dir, "claude")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	call := func(ctx context.Context) error {
		_, err := r.launch(ctx, "claude", provider.Request{Dir: path, Access: provider.Edit}, false)
		return err
	}
	for range 3 {
		if err := call(t.Context()); err == nil {
			t.Fatal("unsafe edit")
		}
	}
	if entries, err := os.ReadDir(path); err != nil || len(entries) != 0 {
		t.Fatal(entries, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if !errors.Is(call(ctx), context.Canceled) {
		t.Fatal("cancel")
	}
	if err := os.MkdirAll(opt.Home.Dir(), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(opt.Home.UserConfig(), []byte(`{"policies":{"ollama":{"write":false}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := call(t.Context()); err == nil || !strings.Contains(err.Error(), "권한") || calls.Load() != 3 {
		t.Fatal(err, calls.Load())
	}
	_ = opt.Config.Set("ollamaHost", "https://remote.invalid")
	if opt.checkLocal(provider.Read) == nil {
		t.Fatal("remote")
	}
}
