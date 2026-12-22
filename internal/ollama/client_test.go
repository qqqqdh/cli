package ollama

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func value(t *testing.T, s string) *jscompat.Value {
	t.Helper()
	v, err := jscompat.Parse([]byte(s))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

type answer struct {
	status int
	parts  []string // flushed one by one
}

var answers = []answer{
	{200, []string{"{\"message\":{\"content\":\"한\"}}\n{\"message\":{\"content\":\"\xea", "\xb8\x80 \\u003cb\\u003e\"}}\n", "\n \r\n{\"done\":true,\"eval_count\":3}\n"}},
	{200, []string{`{"message":{"content":"끝 줄바꿈 없음","tool_calls":[{"function":{"name":"x","arguments":{"n":1.0}}}]},"done":true}`}},
	{200, []string{"{\"message\":{\"content\":\"a\"}}\n", "{\"error\":\"model crashed\"}\n{\"done\":true}\n"}},
	{200, []string{"{\"message\":{\"content\":\"미완료\"}}\n"}},
	{200, []string{"{\"done\":true}\n{\"message\":{\"content\":\"뒤늦은\"}}\n"}},
	{200, []string{"{\"error\":\"last line\"}"}},
	{200, nil},
	{400, []string{`{"error":"mock does not support tools"}`}},
	{404, []string{"not found"}},
	{500, []string{`{"other":1}`}},
	{503, nil},
}

func server(t *testing.T) (*httptest.Server, func(string) string) {
	var mu sync.Mutex
	bodies := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		body, _ := io.ReadAll(q.Body)
		switch q.URL.Path {
		case "/api/tags":
			io.WriteString(w, `{"models":[{"name":"m","size":3}]}`)
			return
		case "/api/show":
			if strings.Contains(string(body), "none") {
				w.WriteHeader(404)
				return
			}
			io.WriteString(w, `{"capabilities":["completion","tools"]}`)
			return
		}
		mu.Lock()
		bodies[q.URL.Path] = string(body)
		mu.Unlock()
		n, _ := strconv.Atoi(strings.Split(q.URL.Path, "/")[2])
		w.WriteHeader(answers[n].status)
		for _, p := range answers[n].parts {
			io.WriteString(w, p)
			w.(http.Flusher).Flush()
			time.Sleep(5 * time.Millisecond)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func(path string) string { mu.Lock(); defer mu.Unlock(); return bodies[path] }
}

func TestMatchesJavaScriptClient(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node가 없어 JS와 비교하지 못함")
	}
	srv, sent := server(t)
	const request = `{"model":"m","messages":[{"role":"user","content":"<&> 한글"}],"tools":[{"type":"function"}],"options":{"num_ctx":8,"temperature":0.2},"think":false,"keepAlive":"30m"}`
	src, _ := filepath.Abs("../../src")
	in, _ := json.Marshal([]any{[]any{"chat", srv.URL, len(answers), json.RawMessage(request)}, []any{"models", srv.URL}})
	cmd := exec.Command("node", filepath.Join("..", "convo", "testdata", "worker.mjs"), src)
	home := t.TempDir()
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	cmd.Stdin, cmd.Stderr = strings.NewReader(string(in)), os.Stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	want := value(t, string(out)).Items()
	r := value(t, request)
	for i, w := range want[0].Items() {
		chunks, failure := []*jscompat.Value{}, any(nil)
		for v, err := range New(srv.URL+fmt.Sprint("/go/", i)).Chat(context.Background(), Request{Model: "m", Messages: r.Get("messages").Items(),
			Tools: r.Get("tools").Items(), Options: r.Get("options"), Think: r.Get("think"), KeepAlive: r.Get("keepAlive")}) {
			var e *Error
			if errors.As(err, &e) {
				failure = []any{e.Message, e.Status, e.Body}
			} else if err != nil {
				t.Fatal(err)
			} else {
				chunks = append(chunks, v)
			}
		}
		same(t, fmt.Sprint("answer ", i), []any{chunks, failure}, w)
		if a, b := sent(fmt.Sprintf("/go/%d/api/chat", i)), sent(fmt.Sprintf("/js/%d/api/chat", i)); a != b || a == "" {
			t.Errorf("request\n GO %s\n JS %s", a, b)
		}
	}
	models, err := New(srv.URL).Models(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	known, _ := New(srv.URL).Capabilities(context.Background(), "m")
	if _, ok := New(srv.URL).Capabilities(context.Background(), "none"); ok {
		t.Error("unknown model")
	}
	same(t, "models", []any{models, known, nil}, want[1])
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	var g, w any
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(want)
	_, _ = json.Unmarshal(a, &g), json.Unmarshal(b, &w)
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s\n GO %s\n JS %s", what, a, b)
	}
}

func first(c *Client, ctx context.Context) error {
	for _, err := range c.Chat(ctx, Request{Model: "m"}) {
		return err
	}
	return nil
}

func TestCancelAndDisconnect(t *testing.T) {
	gone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		_, _ = io.ReadAll(q.Body)
		if strings.HasPrefix(q.URL.Path, "/cut") {
			conn, _, _ := w.(http.Hijacker).Hijack()
			io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 1000\r\n\r\n{\"message\":")
			conn.Close()
			return
		}
		w.(http.Flusher).Flush()
		<-q.Context().Done()
		close(gone)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	if err := first(New(srv.URL), ctx); !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 2*time.Second {
		t.Fatal(err, time.Since(started))
	}
	select {
	case <-gone: // the server stops generating
	case <-time.After(5 * time.Second):
		t.Fatal("connection left open")
	}
	var e *Error
	if err := first(New(srv.URL+"/cut"), context.Background()); !errors.As(err, &e) || e.Message != errUnfinished.Message {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l.Close()
	if err := first(New("http://"+l.Addr().String()), context.Background()); err == nil || !strings.HasSuffix(err.Error(), "(ECONNREFUSED)") {
		t.Fatal(err)
	}
}

func TestStoppingEarlyClosesTheStream(t *testing.T) {
	gone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		_, _ = io.ReadAll(q.Body)
		io.WriteString(w, "{\"message\":{\"content\":\"a\"}}\n")
		w.(http.Flusher).Flush()
		<-q.Context().Done()
		close(gone)
	}))
	defer srv.Close()
	if err := first(New(srv.URL), context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-gone:
	case <-time.After(5 * time.Second):
		t.Fatal("connection left open")
	}
}

func TestUsageAndBudget(t *testing.T) {
	srv, _ := server(t)
	home := config.Home(t.TempDir())
	task, err := home.Track(context.Background(), string(home), "t", 0, nil, func(ctx context.Context) error {
		return first2(New(srv.URL+"/go/0"), ctx)
	})
	if err != nil || len(task.Calls) != 1 || task.Calls[0].Input != nil || *task.Calls[0].Output != 3 || task.Pending != 0 {
		t.Fatal(task, err)
	}
	_, err = home.Track(context.Background(), string(home), "t", 10, nil, func(ctx context.Context) error { return first(New(srv.URL+"/go/1"), ctx) })
	if err == nil || !strings.Contains(err.Error(), "예산") {
		t.Fatal(err)
	}
	if err := first(New(srv.URL+"/go/7"), context.Background()); !LacksTools(err) || LacksThinking(err) {
		t.Fatal(err)
	}
}

func first2(c *Client, ctx context.Context) error {
	_, err := c.Complete(ctx, Request{Model: "m"})
	return err
}

// TestWholeAnswer reads one JSON value, which a proxy may spread over several lines.
func TestWholeAnswer(t *testing.T) {
	body := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if strings.HasPrefix(q.URL.Path, "/cut") {
			w.Header().Set("Content-Length", "9999")
		}
		io.WriteString(w, body)
	}))
	defer srv.Close()
	for _, c := range []struct{ path, body, text, err string }{
		{"", "{\n  \"done\": true,\r\n  \"message\": {\n\"content\": \"답\"}\n}\n", "답", ""},
		{"", `{"done":true,"message":{"content":"답"}}`, "답", ""},
		{"", "", "", errIncomplete.Message},
		{"", "{\n\"done\": false}", "", errIncomplete.Message},
		{"/cut", "{\n\"done\": true}", "", errIncomplete.Message},
		{"", "{\n\"done\": true", "", "해석하지 못했습니다"},
		{"", "{\"done\":true}\n{\"done\":true}", "", "해석하지 못했습니다"},
	} {
		body = c.body
		got, err := New(srv.URL+c.path).Complete(context.Background(), Request{Model: "m", Whole: true})
		if got.Text != c.text || (err == nil) != (c.err == "") || err != nil && !strings.Contains(err.Error(), c.err) {
			t.Errorf("%q: %+v %v", c.body, got, err)
		}
	}
}
