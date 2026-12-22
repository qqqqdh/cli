package convo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/ollama"
)

type list = []any

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// js calls the 2.0.22 modules in one Node process.
func js(t *testing.T, call ...any) *jscompat.Value {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node가 없어 JS와 비교하지 못함")
	}
	in, err := json.Marshal(list{call})
	must(t, err)
	src, err := filepath.Abs("../../src")
	must(t, err)
	worker, err := filepath.Abs("testdata/worker.mjs")
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", worker, src)
	home := t.TempDir()
	cmd.Dir, cmd.Stdin = home, bytes.NewReader(in)
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "OLLAMA_HOST=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, stderr.String())
	}
	v, err := jscompat.Parse(out)
	must(t, err)
	return v.Items()[0]
}

func plainJSON(t *testing.T, x any) (out any) {
	t.Helper()
	data, err := json.Marshal(x)
	must(t, err)
	must(t, json.Unmarshal(data, &out))
	return out
}

func same(t *testing.T, what string, got, want any) bool {
	t.Helper()
	g, w := plainJSON(t, got), plainJSON(t, want)
	if reflect.DeepEqual(g, w) {
		return true
	}
	a, _ := json.Marshal(g)
	b, _ := json.Marshal(w)
	i := 0
	for i < min(len(a), len(b)) && a[i] == b[i] {
		i++
	}
	i = max(0, i-100)
	t.Errorf("%s\n GO …%.500s\n JS …%.500s", what, a[i:], b[min(i, len(b)):])
	return false
}

var words = []string{"line ", "한글 내용 ", "😀", "\n", "\n", "\r\n", "\u2028", "ERROR E_ID at parser.go:42", "Failed", "exit code 1", "exit 0", "status exit status 12", "panic", "errors", "_error", "오류 발생", "실패", "warning: x", "Exception", " ", "\t", "abcdefghij", "eſit 3", "\u00a0"}

func randomText(r *rand.Rand, n int) string {
	var b strings.Builder
	for range n {
		w := words[r.IntN(len(words))]
		b.WriteString(w)
		if r.IntN(6) == 0 {
			b.WriteString(strings.Repeat(w, r.IntN(40)))
		}
	}
	return b.String()
}

func randomHistory(t *testing.T, r *rand.Rand, turns, size int) []Message {
	h := []Message{object("role", "system", "content", "system")}
	log := randomText(r, size*3)
	for range turns {
		u := object("role", "user", "content", randomText(r, 1+r.IntN(size)))
		if r.IntN(8) == 0 {
			must(t, u.Set("images", []string{"a", "b"}))
		}
		h = append(h, u)
		for range r.IntN(4) {
			calls, results := list{}, []Message{}
			for range 1 + r.IntN(2) {
				name := []string{"read_file", "run_shell"}[r.IntN(2)]
				calls = append(calls, map[string]any{"function": map[string]any{"name": name, "arguments": map[string]any{"path": randomText(r, r.IntN(9)), "n": r.IntN(9)}}})
				text := randomText(r, 1+r.IntN(size*3))
				if r.IntN(3) == 0 {
					text = log
				}
				m := object("role", "tool", "tool_name", name, "content", text)
				if r.IntN(6) == 0 {
					must(t, m.Set("toolSummary", "요약 "+text[:min(9, len(text))]))
				}
				results = append(results, m)
			}
			h = append(append(h, object("role", "assistant", "content", "", "tool_calls", calls)), results...)
		}
		if r.IntN(5) > 0 {
			h = append(h, object("role", "assistant", "content", randomText(r, 1+r.IntN(size))))
		}
	}
	for i, m := range h { // the same escapes on both sides
		v, err := jscompat.Parse(m.Bytes())
		must(t, err)
		h[i] = v.MapStrings(func(s string) string { return strings.ToValidUTF8(s, "") }).Normalize()
	}
	return h
}

func randomPoint(r *rand.Rand, h []Message) *Checkpoint {
	if r.IntN(2) == 0 {
		return nil
	}
	return &Checkpoint{r.IntN(len(h) + 2), []string{"이전 결정 E_ID", " ", strings.Repeat("긴 요약 ", 200)}[r.IntN(3)]}
}

func TestTextMatches(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(4, 1))
	var cut, diag []list
	for range 1500 {
		text := randomText(r, r.IntN(60))
		cut = append(cut, list{text, r.IntN(700) - 10})
		diag = append(diag, list{randomText(r, r.IntN(6)), text, 1 + r.IntN(480)})
	}
	bad := 0
	for i, want := range js(t, "excerpt", cut).Items() {
		if got := Excerpt(cut[i][0].(string), cut[i][1].(int)); got != want.Text() && bad < 3 {
			bad++
			t.Errorf("excerpt %q %d\n GO %q\n JS %q", cut[i][0], cut[i][1], got, want.Text())
		}
	}
	for i, want := range js(t, "diagnostics", diag).Items() {
		if got := KeepDiagnostics(diag[i][0].(string), diag[i][1].(string), diag[i][2].(int)); got != want.Text() && bad < 6 {
			bad++
			t.Errorf("diagnostics %q\n GO %q\n JS %q", diag[i], got, want.Text())
		}
	}
}

func TestJSONMatches(t *testing.T) {
	t.Parallel()
	texts := []string{`{"b":1,"10":2,"2":3,"01":4,"4294967295":5}`, `[1.0,1e21,1e-7,123456789012345678901,-0,1E3,0.1e1,1e999,5e-324]`,
		`"\u003ca\u003e\/\u2028\ud83d\ude00\ud83d x\udc00\u0001\u007f\"\\"`, ` { "a" : [ ] , "a" : { } } `, `"한글 😀"`}
	for i, want := range js(t, "json", texts).Items() {
		v, err := jscompat.Parse([]byte(texts[i]))
		must(t, err)
		if got := jscompat.NewString(string(v.Normalize().Bytes())); got.Text() != want.Text() {
			t.Errorf("%s\n GO %s\n JS %s", texts[i], got.Text(), want.Text())
		}
	}
}

func TestHistoryMatches(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(4, 2))
	type input struct {
		Messages []Message         `json:"messages"`
		Point    *Checkpoint       `json:"point"`
		NumCtx   int               `json:"numCtx"`
		Tools    []*jscompat.Value `json:"tools"`
	}
	var cases []input
	for range 250 {
		h := randomHistory(t, r, 1+r.IntN(8), 12)
		c := input{h, randomPoint(r, h), 400 + r.IntN(6000), []*jscompat.Value{}}
		if r.IntN(2) == 0 {
			c.Tools = append(c.Tools, object("description", "도구 <설명>"))
		}
		cases = append(cases, c)
	}
	cuts, shortened := 0, 0
	for i, want := range js(t, "history", cases).Items() {
		c := cases[i]
		wire := ContextMessages(c.Messages, c.Point)
		size := EstimatedTokens(wire, c.Tools)
		unique := UniqueResults(wire)
		small := CompactTools(unique, 800)
		cut := boundary(c.Messages, c.Point, size, c.NumCtx)
		saved := max(0, EstimatedTokens(wire, nil)-EstimatedTokens(small, nil))
		if cut > 0 {
			cuts++
		}
		if saved > 0 {
			shortened++
		}
		if !same(t, fmt.Sprint("history ", i), map[string]any{"wire": wire, "size": size, "boundary": cut, "notes": notes(c.Messages, c.Point, len(c.Messages), c.NumCtx),
			"unique": unique, "small": small, "saved": saved}, want) {
			return
		}
	}
	if cuts < 25 || shortened < 25 {
		t.Error("the samples rarely reach the limits:", cuts, shortened)
	}
	t.Logf("대화 %d개 · 압축 경계 %d · 결과 축약 %d", len(cases), cuts, shortened)
}

func TestToolCallsMatch(t *testing.T) {
	t.Parallel()
	schemas := `{"read_file":{"kind":"builtin","parameters":{"required":["path"],"properties":{"path":{"type":"string"},"offset":{"type":"integer"},"limit":{"type":"integer"},"all":{"type":"boolean"}}}},
		"mcp_search_tools":{"kind":"router"},"mcp_call_tool":{"kind":"router"},"mcp_get_tool_schema":{"kind":"router"},"direct":{"kind":"mcp"},"bare":{"kind":"builtin"}}`
	values := []string{`"a"`, `""`, `" "`, `"12"`, `"012"`, `"123456789"`, `null`, `1`, `1.0`, `1.5`, `0`, `-1`, `1e300`, `true`, `[]`, `{}`, `"{}"`, `"[1]"`, `"srv/tool"`}
	names := []string{`"read_file"`, `" read_file "`, `"mcp_search_tools"`, `"mcp_call_tool"`, `"mcp_get_tool_schema"`, `"direct"`, `"bare"`, `"nope"`, `""`, `7`, `null`}
	keys := []string{"path", "offset", "limit", "all", "query", "name", "arguments", "other"}
	r := rand.New(rand.NewPCG(4, 3))
	raws := []*jscompat.Value{}
	add := func(s string) {
		v, err := jscompat.Parse([]byte(s))
		must(t, err)
		raws = append(raws, v)
	}
	for _, s := range []string{`{}`, `null`, `{"function":null}`, `{"function":{"name":"read_file"}}`, `{"id":"1","function":{"arguments":"{bad","name":"read_file","index":0}}`, `{"function":{"name":"direct","arguments":[1]}}`} {
		add(s)
	}
	for range 3000 {
		var args []string
		for range r.IntN(4) {
			args = append(args, `"`+keys[r.IntN(len(keys))]+`":`+values[r.IntN(len(values))])
		}
		text := "{" + strings.Join(args, ",") + "}"
		if r.IntN(4) == 0 {
			text = string(jscompat.NewString(text).Bytes())
		}
		add(`{"id":"x","function":{"name":` + names[r.IntN(len(names))] + `,"arguments":` + text + `}}`)
	}
	v, err := jscompat.Parse([]byte(schemas))
	must(t, err)
	handlers := map[string]Handler{}
	for _, k := range v.Keys() {
		handlers[k] = Handler{v.Get(k).Get("kind").Text(), v.Get(k).Get("parameters")}
	}
	for i, want := range js(t, "calls", raws, v).Items() {
		call, problem := ParseToolCall(raws[i])
		invalid := ToolInputError(call.Get("function").Get("name").Text(), call.Get("function").Get("arguments"), handlers, func(n string) bool { return n == "srv/tool" })
		if !same(t, string(raws[i].Bytes()), list{call, problem, invalid}, want) {
			return
		}
	}
}

func TestPendingMatches(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(4, 4))
	commands := []string{"clear", "resume", "pause", "first 2", "remove 1", "remove 9", "edit 1 새 요청 ", "edit 2 /exit", "edit 1  !rm", "edit 1", "first", "bad 1", "bad", "remove 0", "edit 1 여러\n줄"}
	var runs [][]list
	for range 800 {
		steps := []list{}
		for range 12 {
			switch r.IntN(6) {
			case 0, 1:
				steps = append(steps, list{"push", fmt.Sprint("요청", r.IntN(100))})
			case 2:
				steps = append(steps, list{"take", nil})
			case 3:
				steps = append(steps, list{"stop", []string{"pause", "priority", "all"}[r.IntN(3)]})
			case 4:
				steps = append(steps, list{"front", "급함"})
			default:
				steps = append(steps, list{"command", commands[r.IntN(len(commands))]})
			}
		}
		runs = append(runs, steps)
	}
	for i, want := range js(t, "pending", runs).Items() {
		var p Pending
		got := list{}
		for _, s := range runs[i] {
			var out any
			switch s[0] {
			case "push":
				p.Items = append(p.Items, s[1].(string))
			case "front":
				p.Items = append([]string{s[1].(string)}, p.Items...)
			case "take":
				if v, ok := p.Take(); ok {
					out = v
				}
			case "stop":
				p.Stop(map[any]StopReason{"pause": StopPause, "priority": StopPriority, "all": StopAll}[s[1]])
			default:
				if err := p.Command(s[1].(string)); err != nil {
					out = err.Error()
				}
			}
			got = append(got, list{out, append([]string{}, p.Items...), p.Paused})
		}
		if !same(t, fmt.Sprint(runs[i]), got, want) {
			return
		}
	}
}

func TestRestoredCommandsStayText(t *testing.T) {
	p := Pending{Items: []string{"old"}}
	p.Restore("/exit", []string{"", " !rm -rf x", "일반 요청"})
	if want := []string{"복구된 요청 검토 · /exit", "복구된 요청 검토 ·  !rm -rf x", "일반 요청"}; !slices.Equal(p.Items, want) || !p.Paused {
		t.Fatalf("%q", p.Items)
	}
	if _, ok := p.Take(); ok {
		t.Fatal("must wait for the user")
	}
}

// TestPrepareMatchesAgent lets the real Agent and Conversation talk to the same fake
// server and compares the sent messages, the transcript and every summary request.
func TestPrepareMatchesAgent(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	requests := map[string][]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		// Compare what a Go server such as Ollama reads: JavaScript sends half of a cut
		// emoji as \ud83d, Go as U+FFFD, and both decode to U+FFFD.
		var read any
		_ = json.NewDecoder(q.Body).Decode(&read)
		body, _ := json.Marshal(read)
		who := strings.TrimSuffix(q.URL.Path, "/api/chat")
		mu.Lock()
		requests[who] = append(requests[who], string(body))
		mu.Unlock()
		h := fnv.New32a()
		h.Write(body)
		reply := "요약: parser.go 수정, E_ID 확인"
		switch h.Sum32() % 7 {
		case 0:
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		case 1:
			reply = "  "
		case 2:
			reply = strings.Repeat("긴 요약 문장 error E_LONG\n", 200)
		case 3:
			fmt.Fprintln(w, `{"message":{"content":"잘린"},"done":false}`)
			return
		}
		line, _ := json.Marshal(map[string]any{"message": map[string]any{"content": reply}, "done": true, "prompt_eval_count": 7, "eval_count": 3})
		w.Write(append(line, '\n'))
	}))
	defer srv.Close()
	r := rand.New(rand.NewPCG(4, 5))
	type input struct {
		Messages  []Message         `json:"messages"`
		Point     *Checkpoint       `json:"point"`
		NumCtx    int               `json:"numCtx"`
		Threshold int               `json:"threshold"`
		Economy   bool              `json:"economy"`
		Focus     string            `json:"focus"`
		Tools     []*jscompat.Value `json:"tools"`
	}
	var cases []input
	for i := range 80 {
		h := randomHistory(t, r, 1+r.IntN(10), 14)
		if i%4 == 0 { // the usual state before a request: results at the end
			for role(h[len(h)-1]) != "tool" && len(h) > 2 {
				h = h[:len(h)-1]
			}
		}
		p := randomPoint(r, h)
		if !p.valid(h) {
			p = nil
		}
		cases = append(cases, input{h, p, 300 + r.IntN(5000), []int{50, 300, 600, 3000}[r.IntN(4)], r.IntN(2) == 0, []string{"", "", "결정 사항"}[r.IntN(3)], []*jscompat.Value{}})
	}
	summaries, points := 0, 0
	for i, want := range js(t, "agent", srv.URL, cases).Items() {
		c := cases[i]
		client := ollama.New(srv.URL + fmt.Sprint("/go/", i))
		in, out := 0, 0
		conv := Conversation{Messages: slices.Clone(c.Messages), Checkpoint: c.Point, NumCtx: c.NumCtx, Threshold: min(c.Threshold, c.NumCtx), Economy: c.Economy,
			Summarize: func(ctx context.Context, m []Message, limit int) (string, bool, error) {
				reply, err := client.Complete(ctx, ollama.Request{Model: "llama3.1:8b", Messages: m, KeepAlive: jscompat.NewString("30m"),
					Options: object("num_ctx", c.NumCtx, "temperature", 0, "num_predict", limit)})
				in, out = in+reply.Input, out+reply.Output
				return reply.Text, reply.Done, err
			}}
		wire, err := conv.Prepare(context.Background(), c.Tools)
		must(t, err)
		var compact any
		if c.Focus != "" {
			done, err := conv.Compact(context.Background(), nil, c.Focus, len(conv.Messages))
			must(t, err)
			if done != nil {
				compact = map[string]any{"summary": done.Summary, "before": done.Before, "after": done.After}
			}
		}
		got := map[string]any{"wire": wire, "messages": conv.Messages, "point": conv.Checkpoint, "saved": conv.Saved, "compact": compact, "input": in, "output": out}
		if !same(t, fmt.Sprint("agent ", i), got, want) || !same(t, fmt.Sprint("requests ", i), requests[fmt.Sprint("/go/", i)], requests[fmt.Sprint("/js/", i)]) {
			return
		}
		summaries += len(requests[fmt.Sprint("/go/", i)])
		if conv.Checkpoint != nil && conv.Checkpoint != c.Point {
			points++
		}
	}
	if summaries < 40 || points < 10 {
		t.Error("the samples rarely summarize:", summaries, points)
	}
	t.Logf("대화 %d개 · 요약 요청 %d · 새 체크포인트 %d", len(cases), summaries, points)
}

func TestCancelStoresNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c := Conversation{NumCtx: 4000, Threshold: 600, Messages: []Message{object("role", "system", "content", "s"), object("role", "user", "content", "read"),
		object("role", "tool", "tool_name", "shell", "content", strings.Repeat("line\n", 700))},
		Summarize: func(context.Context, []Message, int) (string, bool, error) { cancel(); return "부분", true, nil }}
	if _, err := c.Prepare(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if c.Messages[2].Get("toolSummary") != nil || c.Checkpoint != nil {
		t.Fatal("stored a cancelled summary")
	}
}
