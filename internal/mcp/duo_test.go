package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// models plays Ollama for both servers. A model called slow answers after the request
// has been given up, one called later does so from its second request on.
func models(t *testing.T) (address string, requests func() []string) {
	var mu sync.Mutex
	var seen []string
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Model string }
		json.NewDecoder(r.Body).Decode(&q)
		mu.Lock()
		seen = append(seen, q.Model)
		again := strings.Count(strings.Join(seen, " "), "later") > 1
		mu.Unlock()
		if strings.HasPrefix(q.Model, "slow") || q.Model == "later" && again {
			<-r.Context().Done()
			return
		}
		reply := `{"status":"OK","report":"` + q.Model + `의 계획","architectFiles":["a.txt"],"reviewerFiles":["b.txt"]}`
		if q.Model == "blocked" {
			reply = `{"status":"BLOCKED","report":"할 수 없음"}`
		}
		b, _ := json.Marshal(map[string]any{"done": true, "message": map[string]string{"content": reply}, "prompt_eval_count": 3, "eval_count": 4})
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	}))
	t.Cleanup(func() { s.CloseClientConnections(); s.Close() })
	return s.URL, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), seen...) }
}

// duoPair registers the server of 2.0.22 and the Go one with the same home and folder.
func duoPair(t *testing.T, env map[string]string) (m *Manager, home string, asked func() []string) {
	t.Helper()
	script, _ := filepath.Abs("testdata/duo-mcp-2.0.22.mjs")
	home, cwd := t.TempDir(), t.TempDir()
	address, asked := models(t)
	os.MkdirAll(filepath.Join(home, ".ollacode"), 0o700)
	if err := os.WriteFile(filepath.Join(home, ".ollacode", "config.json"), []byte(`{"ollamaHost":"`+address+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	all := map[string]string{"HOME": home, "USERPROFILE": home}
	for k, v := range env {
		all[k] = v
	}
	servers := parse(t, `{"js":{},"go":{"builtin":"duo"}}`)
	if err := ResolveBuiltins(servers, os.Args[0], cwd); err != nil {
		t.Fatal(err)
	}
	servers.Get("js").Set("command", "node")
	servers.Get("js").Set("args", []string{script, cwd})
	m = manager(t, Options{})
	for _, name := range servers.Keys() {
		servers.Get(name).Set("env", all)
		m.Register(name, servers.Get(name))
	}
	return m, home, asked
}

func TestDuoServersMatch(t *testing.T) {
	t.Parallel()
	m, home, asked := duoPair(t, nil)
	ask := func(name, tool, args string) (string, []Progress) {
		var steps []Progress
		r, err := m.Call(short(t), name, tool, parse(t, args), func(p Progress) { steps = append(steps, p) })
		return fmt.Sprintln(r.IsError, err, r.Text), steps
	}
	for _, c := range [][2]string{
		{"duo_plan", `{"goal":"나누기","architect":"ollama/one","reviewer":"ollama/two:7b"}`},
		{"duo_plan", `{"goal":"나누기","architect":"ollama/one","reviewer":"ollama/blocked"}`},
		{"duo_plan", `{}`}, {"duo_plan", `{"goal":" "}`}, {"duo_plan", `{"goal":"x","root":"C:/"}`},
		{"duo_plan", `{"goal":"x","architect":"codex","reviewer":"codex"}`}, {"duo_plan", `{"goal":"x","architect":"ollama"}`}, {"duo_other", `{"goal":"x"}`},
	} {
		js, jsSteps := ask("js", c[0], c[1])
		got, steps := ask("go", c[0], c[1])
		if got != js || fmt.Sprint(steps) != fmt.Sprint(jsSteps) {
			t.Errorf("%s\n GO %s %v\n JS %s %v", c, got, steps, js, jsSteps)
		}
	}
	if n := len(asked()); n != 8 {
		t.Errorf("모델 호출 %d회", n)
	}
	var lists []*jscompat.Value
	for _, name := range []string{"js", "go"} {
		s, _ := m.Server(name)
		var tools []*jscompat.Value
		for _, tool := range s.Tools {
			tools = append(tools, tool.Definition)
		}
		lists = append(lists, jscompat.NewArray(tools...))
	}
	var a, b any
	json.Unmarshal(lists[0].Bytes(), &a)
	json.Unmarshal(lists[1].Bytes(), &b)
	for _, tool := range b.([]any) { // the SDK writes out this default
		delete(tool.(map[string]any)["annotations"].(map[string]any), "idempotentHint")
	}
	x, _ := json.MarshalIndent(a, "", " ") // the order of keys does not matter to a model
	y, _ := json.MarshalIndent(b, "", " ")
	if string(x) != string(y) {
		t.Errorf("도구 목록\n GO %s\n JS %s", y, x)
	}
	logs, _ := filepath.Glob(filepath.Join(home, ".ollacode", "usage", "*.jsonl"))
	if len(logs) != 1 {
		t.Fatal("사용량 기록", logs)
	}
	log, _ := os.ReadFile(logs[0])
	if n := strings.Count(string(log), `"mcp duo_plan"`); n != 14 {
		t.Errorf("사용량 기록 %d줄", n)
	}
}

func TestNestedDuoOffersNothing(t *testing.T) {
	t.Parallel()
	m, _, asked := duoPair(t, map[string]string{"OLLACODE_DUO_CHILD": "1"})
	var got [2]string
	for i, name := range []string{"js", "go"} {
		r, err := m.Call(short(t), name, "duo_plan", parse(t, `{"goal":"x"}`), nil)
		s, _ := m.Server(name)
		got[i] = fmt.Sprint(len(s.Tools), r, err)
	}
	if got[0] != got[1] || !strings.Contains(got[1], "중첩") || len(asked()) != 0 {
		t.Fatal(got, asked())
	}
}

func TestDuoStopsWithItsCaller(t *testing.T) {
	t.Parallel()
	m, _, asked := duoPair(t, nil)
	goal := parse(t, `{"goal":"x","architect":"ollama/slow","reviewer":"ollama/two"}`)
	started := func(n int) {
		eventually(t, "모델을 부르지 않았습니다", func() bool { return len(asked()) == n })
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { _, err := m.Call(ctx, "go", "duo_plan", goal, nil); done <- err }()
	started(1)
	if r, err := m.Call(short(t), "go", "duo_plan", goal, nil); err != nil || !r.IsError || !strings.Contains(r.Text, "진행 중") {
		t.Fatal(r, err)
	}
	cancel()
	if err := <-done; err != context.Canceled {
		t.Fatal(err)
	}
	eventually(t, "취소한 작업이 남았습니다", func() bool {
		r, err := m.Call(short(t), "go", "duo_plan", parse(t, `{"goal":"x","architect":"ollama/one","reviewer":"ollama/two"}`), nil)
		return err == nil && !r.IsError
	})
	// A client that leaves takes the running work with it.
	go func() { _, err := m.Call(t.Context(), "go", "duo_plan", goal, nil); done <- err }()
	started(4)
	from := time.Now()
	m.Close()
	if err := <-done; err == nil || time.Since(from) > 1900*time.Millisecond { // later means it had to be killed
		t.Fatal(err, time.Since(from))
	}
}

// The limit of a whole run is told in Korean, with the warning only when files may have changed.
func TestDuoTimeLimit(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		tool, architect string
		note            bool
	}{{"duo_plan", "slow", false}, {"duo_sprint", "slow", false}, {"duo_sprint", "later", true}} {
		m, _, asked := duoPair(t, map[string]string{"DUO_TEST_SPARE": "-1495s"}) // five stages of 5 minutes, less this
		r, err := m.Call(short(t), "go", c.tool, parse(t, `{"goal":"x","architect":"ollama/`+c.architect+`","reviewer":"ollama/two"}`), nil)
		want := "ERROR: " + errDuoTimeout.Error()
		if c.note {
			want += PartialEdits
		}
		if err != nil || !r.IsError || r.Text != want {
			t.Errorf("%v %v %v %v", c, r, err, asked())
		}
	}
}
