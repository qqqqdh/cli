package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

type row = []any

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

const help = "--model --json --sandbox --ephemeral --effort --input-format --output-format --tools"

var realPath string

// TestMain puts one fake program for all three CLIs first in PATH.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "fake cli 한글-")
	if err != nil {
		panic(err)
	}
	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}
	first := filepath.Join(dir, "codex"+exe)
	if out, err := exec.Command("go", "build", "-o", first, "./testdata/fakecli").CombinedOutput(); err != nil {
		panic(string(out))
	}
	data, err := os.ReadFile(first)
	for _, name := range []string{"claude", "agy"} {
		err = errors.Join(err, os.WriteFile(filepath.Join(dir, name+exe), data, 0o700))
	}
	if err != nil {
		panic(err)
	}
	realPath = os.Getenv("PATH")
	os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	os.Unsetenv("OLLACODE_CLI_ISOLATION")
	os.Unsetenv("OLLACODE_DOCKER_NETWORK")
	code := m.Run()
	for range 20 { // Windows keeps a program locked for a moment after it ended
		if os.RemoveAll(dir) == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	os.Exit(code)
}

func js(t *testing.T, home string, calls ...row) []*jscompat.Value {
	t.Helper()
	out, stderr, err := work(t, home, calls...)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, stderr)
	}
	v, err := jscompat.Parse(out)
	must(t, err)
	return v.Items()
}

// work runs the JavaScript worker and returns its output, its diagnostics and how it ended.
func work(t *testing.T, home string, calls ...row) ([]byte, string, error) {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node가 없어 JS와 비교하지 못함")
	}
	in, err := json.Marshal(calls)
	must(t, err)
	src, _ := filepath.Abs("../../src")
	worker, _ := filepath.Abs("testdata/worker.mjs")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", worker, src)
	cmd.Dir, cmd.Stdin = home, bytes.NewReader(in)
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "FAKE_HELP="+help)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	return out, stderr.String(), err
}

func same(t *testing.T, what string, got, want any) bool {
	t.Helper()
	var g, w any
	a, err := json.Marshal(got)
	must(t, err)
	b, err := json.Marshal(want)
	must(t, err)
	must(t, errors.Join(json.Unmarshal(a, &g), json.Unmarshal(b, &w)))
	if reflect.DeepEqual(g, w) {
		return true
	}
	t.Errorf("%s\n GO %.1500s\n JS %.1500s", what, a, b)
	return false
}

func text(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

type box struct {
	*Client
	home string
	log  string
	env  []string // read by Start
}

func newBox(t *testing.T) *box {
	b := &box{home: t.TempDir()}
	b.log = filepath.Join(b.home, "log")
	var running sync.WaitGroup
	t.Cleanup(running.Wait) // a folder in use cannot be removed on Windows
	b.Client = &Client{Home: config.Home(b.home), Start: func(c Command) (Process, error) {
		c.Env = slices.Concat([]string{"FAKE_HELP=" + help, "FAKE_LOG=" + b.log}, b.env, c.Env)
		p, err := Start(c)
		if err != nil {
			return nil, err
		}
		running.Add(1)
		return &tracked{p, running.Done}, nil
	}}
	return b
}

// whenHung is cancelled shortly after the fake program reported that it hangs.
func (b *box) whenHung() (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for ctx.Err() == nil {
			if os.Remove(b.log+".hang") == nil {
				time.Sleep(200 * time.Millisecond)
				cancel()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	return ctx, cancel
}

type tracked struct {
	Process
	done func()
}

func (p *tracked) Wait() (int, error) { defer p.done(); return p.Process.Wait() }

// logged compares what the programs of both sides received.
func logged(t *testing.T, what, goLog, jsLog string) {
	t.Helper()
	a, err := os.ReadFile(goLog)
	must(t, err)
	b, err := os.ReadFile(jsLog)
	must(t, err)
	x, y := strings.Split(string(a), "\n"), strings.Split(string(b), "\n")
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			t.Errorf("%s: input %d\n GO %s\n JS %s", what, i, x[i], y[i])
			return
		}
	}
	if len(x) != len(y) {
		t.Errorf("%s: %d and %d inputs", what, len(x), len(y))
	}
}

func TestArgumentsMatch(t *testing.T) { // sets the environment, so it runs alone
	home := t.TempDir()
	must(t, os.Mkdir(filepath.Join(home, "a,b"), 0o700))
	var calls, boxes, helps []row
	for _, p := range Names {
		for _, access := range []Access{Model, Read, Edit} {
			for _, effort := range append([]string{"", "HIGH", "high "}, levels...) {
				calls = append(calls, row{p, access, []string{"", "gpt \"x\" & calc"}[len(calls)%2], effort, "질문 <\"&\u2028>\n", 1000*len(calls) + len(calls)%3})
			}
			for _, cwd := range []string{home, filepath.Join(home, "a,b"), filepath.VolumeName(home) + string(filepath.Separator), ""} {
				for _, network := range []any{"none", "default", "invalid", "", nil} {
					boxes = append(boxes, row{map[string]any{"OLLACODE_CLI_ISOLATION": "docker", "OLLACODE_DOCKER_NETWORK": network}, p, access, cwd})
				}
			}
		}
		if p != "ollama" {
			for _, text := range []string{"", help, "--tools --input-format --output-format --model --effort-extra", "--json,--MODEL [--sandbox] --ephemeral=1"} {
				helps = append(helps, row{p, text})
			}
			boxes = append(boxes, row{map[string]any{"OLLACODE_CLI_ISOLATION": "other", "OLLACODE_DOCKER_NETWORK": nil}, p, Model, ""},
				row{map[string]any{"OLLACODE_CLI_ISOLATION": "", "OLLACODE_DOCKER_NETWORK": nil}, p, Model, ""},
				row{map[string]any{"OLLACODE_CLI_ISOLATION": nil, "OLLACODE_DOCKER_NETWORK": nil}, p, Model, ""})
		}
	}
	want := js(t, home, row{"invocation", calls}, row{"container", boxes}, row{"missing", helps})
	for i, w := range want[0].Items() {
		c := calls[i]
		args, input, err := Invocation(c[0].(string), c[1].(Access), c[2].(string), c[3].(string), c[4].(string), time.Duration(c[5].(int))*time.Millisecond)
		got := row{map[string]any{"args": args, "input": input}, ""}
		if err != nil {
			got = row{nil, err.Error()}
		}
		same(t, fmt.Sprint(c), got, w)
	}
	for i, w := range want[1].Items() {
		b := boxes[i]
		for k, v := range b[0].(map[string]any) {
			t.Setenv(k, fmt.Sprint(v))
			if v == nil {
				os.Unsetenv(k)
			}
		}
		command, err := Executable(b[1].(string), b[2].(Access), b[3].(string))
		if err != nil {
			same(t, fmt.Sprint(b), row{nil, err.Error()}, w)
		} else {
			same(t, fmt.Sprint(b), row{command, ""}, w)
		}
	}
	for i, w := range want[2].Items() {
		same(t, fmt.Sprint(helps[i]), append([]string{}, MissingFlags(helps[i][0].(string), helps[i][1].(string))...), w)
	}
}

func pickAll(r *rand.Rand, words []string, n int) string {
	var b strings.Builder
	for range n {
		b.WriteString(words[r.IntN(len(words))])
	}
	return b.String()
}

func cut(r *rand.Rand, s string) (parts []string) {
	runes := []rune(s)
	for len(runes) > 0 {
		n := 1 + r.IntN(min(9, len(runes)))
		parts = append(parts, string(runes[:n]))
		runes = runes[n:]
	}
	return parts
}

func TestTextMatches(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(31, 1))
	codes := []string{"\x1b", "\x1b[", "\u009b", "[", "]", "(", ")", "#", ";", "?", "0", "12", "12345", "m", "K", "A", "S", "Z", "b", "x", "=", ">", "~", "/", ":", "한", "\x07", "\x1b\\", "\u009c", "\n", " ", "8;;http://a.b/?c=d", "-", "_", ".", "\x1b]"}
	body := []string{"a", " ", "한글", "😀", `\n`, `\"`, `\\`, `\ud83d\ude00`, `\u001b[31m`, `\u001b`, "[0m", `\u00e9`, `\t`, "```", "{", "}", `"`, `\x`, "\n", `\/`}
	heads := []string{`{"answer":"`, " \n{ \"ANSWER\" :\u00a0\"", "```json\n{\"answer\":\"", "```\n{\"answer\": \"", `{"tool":"run_shell","arguments":{"answer":"no"}}`, "일반 답변 ", "", strings.Repeat(" ", 250) + `{"answer":"`}
	texts, streams := []string{}, [][]string{}
	for range 6000 {
		texts = append(texts, pickAll(r, codes, r.IntN(14)))
	}
	for range 3000 {
		s := heads[r.IntN(len(heads))] + pickAll(r, body, r.IntN(12))
		if r.IntN(3) > 0 {
			s += `"}`
		}
		streams = append(streams, append([]string{}, cut(r, s)...))
	}
	want := js(t, t.TempDir(), row{"strip", texts}, row{"stream", streams}, row{"strip", []string{"\x1b]a b\x07"}})
	strip := jscompat.StripVT
	if want[2].Items()[0].Text() != "" {
		strip = jscompat.StripVTLegacy
	}
	bad := 0
	for i, w := range want[0].Items() {
		if got := strip(texts[i]); got != w.Text() && bad < 5 {
			bad++
			t.Errorf("%q\n GO %q\n JS %q", texts[i], got, w.Text())
		}
	}
	printed := 0
	for i, w := range want[1].Items() {
		got := ""
		send := answerStream(func(s string) { got += s })
		for _, p := range streams[i] {
			send(p)
		}
		if got != "" {
			printed++
		}
		// JavaScript shows half an emoji when the answer breaks off inside it.
		if got != strings.TrimSuffix(w.Text(), "\uFFFD") && bad < 5 {
			bad++
			t.Errorf("%q\n GO %q\n JS %q", streams[i], got, w.Text())
		}
	}
	if printed < 1000 {
		t.Error("the samples rarely contain an answer:", printed)
	}
}

type talker struct {
	parts []string
	r     Result
}

func (k talker) Ask(_ context.Context, _ string, print func(string)) (Result, error) {
	for _, p := range k.parts {
		print(p)
	}
	return k.r, nil
}
func (talker) Alive() bool { return false }
func (talker) Close()      {}

func parsed(t *testing.T, s string) *jscompat.Value {
	t.Helper()
	v, err := jscompat.Parse([]byte(s))
	must(t, err)
	return v
}

func TestRepliesMatch(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(31, 2))
	values := []string{`"read_file"`, `""`, `{"path":"a"}`, `{}`, `[]`, `null`, `1`, `true`, `"답변 <b>"`, `{"1":1.0,"a":"\u003c"}`}
	usages := []string{`{}`, `{"input_tokens":3,"cache_read_input_tokens":4,"output_tokens":2}`, `{"input_tokens":null,"output_tokens":0.5,"cache_creation_input_tokens":1}`}
	wraps := []string{"%s", "```json\n%s\n```", "```\n%s\n```", "```JSON \n\n%s\n```", "``` json\n%s\n```", "설명 %s", "%s\n%s", "[%s]"}
	type input struct {
		Text  string          `json:"text"`
		Parts []string        `json:"parts"`
		Tools []string        `json:"tools"`
		Usage *jscompat.Value `json:"usage"`
	}
	var list []input
	for range 2500 {
		var fields []string
		for _, k := range []string{"tool", "arguments", "answer"} {
			if r.IntN(3) > 0 {
				v := values[r.IntN(len(values))]
				if r.IntN(2) == 0 {
					v = map[string]string{"tool": `"read_file"`, "arguments": `{"path":"a"}`, "answer": `"답변"`}[k]
				}
				fields = append(fields, `"`+k+`":`+v)
			}
		}
		s := strings.ReplaceAll(wraps[r.IntN(len(wraps))], "%s", "{"+strings.Join(fields, ",")+"}")
		c := input{s, []string{}, []string{"t"}[:r.IntN(2)], parsed(t, usages[r.IntN(len(usages))])}
		if len(c.Tools) == 0 && r.IntN(2) == 0 { // plain text that was shown up to some point
			c.Parts = append(c.Parts, cut(r, s[:len(s)-r.IntN(2)])...)
			if !strings.HasPrefix(s, strings.Join(c.Parts, "")) {
				c.Parts = []string{}
			}
		}
		list = append(list, c)
	}
	calls := 0
	for i, w := range js(t, t.TempDir(), row{"reply", list})[0].Items() {
		c := list[i]
		var tools []*jscompat.Value
		for _, name := range c.Tools {
			tools = append(tools, jscompat.NewString(name))
		}
		shown := ""
		chunk, err := new(Client).Chat(context.Background(), "claude", ChatRequest{Tools: tools, Session: NewSession(talker{c.Parts, Result{c.Text, c.Usage}}), Preview: func(s string) { shown += s }})
		got := row{row{chunk, shown}, ""}
		if err != nil {
			got = row{nil, err.Error()}
		} else if chunk.Get("message").Get("tool_calls") != nil {
			calls++
		}
		if !same(t, c.Text, got, w) {
			return
		}
	}
	if calls < 100 {
		t.Error("the samples rarely call a tool:", calls)
	}
}

func TestCatalogsAndChoicesMatch(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(31, 3))
	pick := func(s ...string) string { return s[r.IntN(len(s))] }
	var catalogs []row
	for i := range 600 {
		p := Names[1+i%3]
		var items []string
		for range r.IntN(7) {
			effort := pick(append([]string{"High", "turbo"}, levels...)...)
			switch p {
			case "codex":
				items = append(items, fmt.Sprintf(`{"slug":%s,"visibility":%s,"display_name":%s%s,"supported_reasoning_levels":[{"effort":"%s"},{"effort":"low"}]}`,
					pick(`"gpt-a"`, `"-bad"`, `""`, `"m[1m]"`, `7`, `"a b"`), pick(`"hide"`, `"list"`, `null`), pick(`"GPT A"`, `""`, `null`), pick("", `,"description":"\u001b[1m설명"`, `,"description":""`), effort))
			case "claude":
				items = append(items, fmt.Sprintf(`{"value":%s,"displayName":%s%s}`, pick(`"default"`, `"opus"`, `"claude-x:1"`, `null`), pick(`"Opus"`, `null`), pick("", `,"supportedEffortLevels":["`+effort+`","max"]`)))
			default:
				name := pick("neon", "neon", "plain-x", "orc", "bad name", "")
				items = append(items, fmt.Sprintf("%s-%s%s%s (%s)%s", name, effort, pick("\t", "\t\t", "  "), pick("Neon", "Orchestrator", " "), pick(effort, strings.ToUpper(effort), "x"), pick("", "\tmore", "  ")))
			}
		}
		data := strings.Join(items, ",")
		switch p {
		case "codex":
			data = `{"models":[` + data + `]}`
		case "claude":
			data = "경고\r\n{\"type\":\"system\"}\r\nnull\r\n" + `{"response":{"response":{"models":[` + data + `]}}}` + "\n"
		default:
			data = strings.Join(items, pick("\n", "\r\n"))
		}
		catalogs = append(catalogs, row{p, data})
	}
	home := t.TempDir()
	type question struct {
		Provider string      `json:"provider"`
		Current  string      `json:"current"`
		Effort   string      `json:"effort"`
		Models   []ModelInfo `json:"models"`
		Failed   bool        `json:"failed"`
		Quick    string      `json:"quick"`
		Picks    []int       `json:"picks"`
	}
	var questions []question
	for i, w := range js(t, home, row{"catalog", catalogs})[0].Items() {
		p := catalogs[i][0].(string)
		got, err := ParseCatalog(p, catalogs[i][1].(string))
		must(t, err)
		if !same(t, fmt.Sprint(catalogs[i]), got, w) {
			return
		}
		for range 4 {
			q := question{p, pick("", "gpt-a", "opus", "neon-high", "neon-low", "이전 모델"), pick("", "high", "low", "max", "odd"), got, r.IntN(8) == 0, pick("", "", "pick", "default", "high", "low", "odd"), []int{r.IntN(6) - 1, r.IntN(5) - 1}}
			if len(got) > 0 && r.IntN(2) == 0 {
				q.Current = got[r.IntN(len(got))].Model
			}
			if q.Failed {
				q.Models = []ModelInfo{}
			}
			questions = append(questions, q)
		}
	}
	chosen := 0
	for i, w := range js(t, home, row{"choose", questions})[0].Items() {
		q := questions[i]
		asked, picks := row{}, q.Picks
		choice, ok, err := Choose(func(title string, rows []Row, initial int) int {
			asked = append(asked, row{title, rows, initial})
			n := min(picks[0], len(rows)-1)
			picks = picks[1:]
			return n
		}, q.Provider, Choice{q.Current, q.Effort}, q.Models, q.Failed, q.Quick)
		got := row{choice, text(err), asked}
		if !ok {
			got[0] = nil
		} else if choice.Effort != "" {
			chosen++
		}
		if !same(t, fmt.Sprintf("%+v", q), got, w) {
			return
		}
	}
	if chosen < 200 {
		t.Error("the samples rarely choose an effort:", chosen)
	}
}

type request struct {
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	Stdout   []string `json:"stdout"`
	Stderr   string   `json:"stderr"`
	Exit     int      `json:"exit"`
	Hang     bool     `json:"hang"`
	Cancel   bool     `json:"cancel"`
	Access   Access   `json:"access,omitempty"`
	Prompt   string   `json:"prompt"`
	Model    string   `json:"model,omitempty"`
	Effort   string   `json:"effort,omitempty"`
}

// TestRecordedOutputMatches replays the recorded output of stage 0 and further cases.
func TestRecordedOutputMatches(t *testing.T) {
	data, err := os.ReadFile("../../test/diff/cli-fixtures.json")
	must(t, err)
	var cases []request
	must(t, json.Unmarshal(data, &cases))
	secret := "api_key=" + strings.Repeat("a1", 12)
	ok := map[string][]string{
		"codex":       {`{"type":"item.completed","item":{"type":"agent_message","text":" 결과 "}}`, `{"type":"turn.completed","usage":{"input_tokens":1}}`},
		"claude":      {`{"type":"result","subtype":"success","result":"결과\n"}`},
		"antigravity": {`null`, `{"event":"result"}`, `{"event":"result","result":{"status":"SUCCESS","response":"결과"}}`},
	}
	for _, p := range Names[1:] {
		for _, access := range []Access{Model, Read, Edit} {
			cases = append(cases, request{Name: p + " " + string(access), Provider: p, Access: access, Prompt: "질문 " + secret + strings.Repeat("긴 내용 ", 40000), Model: "m", Effort: "high", Stdout: ok[p]})
		}
	}
	cases = append(cases,
		request{Name: "긴 진단", Provider: "claude", Stderr: strings.Repeat("진단😀 ", 900), Exit: 2},
		request{Name: "claude errors", Provider: "claude", Stdout: []string{`{"type":"result","subtype":"error_max_turns","errors":["가","나"]}`}},
		request{Name: "codex 실패 후 완료", Provider: "codex", Stdout: append([]string{`{"type":"turn.failed"}`}, ok["codex"]...)},
		request{Name: "공백 응답", Provider: "claude", Stdout: []string{`{"type":"result","subtype":"success","result":" \u00a0"}`}})
	for _, p := range Names[1:] {
		t.Run(p, func(t *testing.T) {
			t.Parallel()
			replay(t, slices.DeleteFunc(slices.Clone(cases), func(c request) bool { return c.Provider != p }))
		})
	}
}

func replay(t *testing.T, cases []request) {
	home := t.TempDir()
	b := newBox(t)
	mcp := `[{"name":"a-1","enabled":true},{"name":"b","enabled":false},{"name":"c_2"}]`
	want := js(t, home, row{"chat", map[string]string{"FAKE_LOG": filepath.Join(home, "log"), "FAKE_MCP": mcp}, cases})[0].Items()
	for i, c := range cases {
		// The prompt goes through stdin, never through the fake CLI environment.
		response := c
		response.Prompt = ""
		one, err := json.Marshal(response)
		must(t, err)
		b.env = []string{"FAKE_CASE=" + string(one), "FAKE_MCP=" + mcp}
		ctx, stop := context.Background(), func() {}
		if c.Cancel {
			ctx, stop = b.whenHung()
		}
		var got row
		if c.Access != "" {
			r, err := b.Run(ctx, c.Provider, Request{Prompt: c.Prompt, Access: c.Access, Model: c.Model, Effort: c.Effort, Dir: home})
			if got = (row{nil, text(err)}); err == nil {
				got[0] = map[string]any{"text": r.Text, "usage": r.Usage}
			}
		} else {
			chunk, err := b.Chat(ctx, c.Provider, ChatRequest{Messages: []*jscompat.Value{object("role", "user", "content", "안녕")},
				Tools: []*jscompat.Value{object("function", object("name", "read_file"))}, Model: c.Model, Effort: c.Effort})
			if got = (row{nil, text(err)}); err == nil {
				got[0] = chunk
			}
			if c.Cancel && !errors.Is(err, context.Canceled) {
				t.Error(c.Name, err)
			}
		}
		stop()
		if c.Cancel { // the wording differs
			got[1] = want[i].Items()[1]
		}
		// The two pipes can deliver the malformed stdout line and stderr in either order.
		if c.Name == "codex 비정상 종료" {
			const prefix = "codex CLI 실행 실패 (7): "
			a, b := prefix+"not jsonboom", prefix+"boom\n\nnot json"
			if expected := want[i].Items()[1].Text(); (got[1] == a && expected == b) || (got[1] == b && expected == a) {
				got[1] = expected
			}
		}
		same(t, c.Name, got, want[i])
	}
	logged(t, "programs", b.log, filepath.Join(home, "log"))
	log, err := os.ReadFile(b.log)
	must(t, err)
	if strings.Contains(string(log), strings.Repeat("a1", 12)) {
		t.Error("a secret reached a program")
	}
}

// TestWorkerReportsBrokenCancellation makes the cancellation of the JavaScript side go wrong.
// The worker must fail with the cause and leave no program, not report a cancelled call.
func TestWorkerReportsBrokenCancellation(t *testing.T) {
	t.Parallel()
	script, err := json.Marshal(liveAnswers["claude"])
	must(t, err)
	chat := func(c request) row { c.Cancel = true; return row{"chat", nil, []request{c}} }
	live := func(n int) row {
		return row{"live", nil, map[string]any{"provider": "claude", "asks": []ask{{fmt.Sprint("#", n), true}}}}
	}
	const locked, silent, early = "cannot be deleted", "did not report", "ended without the cancellation"
	for _, c := range []struct {
		name string
		call row
		want string
		code string
	}{
		{"chat locked", chat(request{Provider: "claude", Hang: true}), locked, "code: 'E"},
		{"chat silent", chat(request{Provider: "antigravity", Stdout: []string{"null"}}), silent, "ENOENT"},
		{"chat failed", chat(request{Provider: "claude", Stderr: "boom", Exit: 2}), early, "boom"},
		{"live locked", live(4), locked, "code: 'E"},
		{"live answered", live(0), early, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			log, pid := filepath.Join(home, "log"), filepath.Join(home, "pid")
			vars := map[string]string{"FAKE_LOG": log, "FAKE_PID": pid}
			if c.call[0] == "live" {
				vars["FAKE_LIVE"] = string(script)
			}
			switch c.want {
			case locked: // by the call itself, once it hangs
				vars["FAKE_LOCK"] = "1"
			case silent: // leaves a slow machine time to start the call
				vars["FAKE_WAIT"] = "10000"
			}
			c.call[1] = vars
			out, stderr, err := work(t, home, c.call)
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || len(out) > 0 || !strings.Contains(stderr, c.want) || !strings.Contains(stderr, c.code) {
				t.Errorf("%v %s\n%s", err, out, stderr)
			}
			id, err := os.ReadFile(pid)
			if err != nil {
				t.Fatalf("the call was not started: %v\n%s", err, stderr)
			}
			var n int
			_, err = fmt.Sscan(string(id), &n)
			must(t, err)
			if running(n) {
				t.Error("the program is still running:", n)
			}
		})
	}
}

// running reports whether the program lives on. A hanging one would for a minute.
func running(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	if runtime.GOOS != "windows" {
		return p.Signal(syscall.Signal(0)) == nil
	}
	ended := make(chan struct{})
	go func() { _, _ = p.Wait(); close(ended) }() // waits for any program on Windows
	select {
	case <-ended:
		return false
	case <-time.After(time.Second):
		return true
	}
}

type ask struct {
	Text   string
	Cancel bool
}

func (a ask) MarshalJSON() ([]byte, error) { return json.Marshal(row{a.Text, a.Cancel}) }

var liveAnswers = map[string][][]string{
	"claude": {
		{`{"type":"system"}`, `{"type":"stream_event","event":{"delta":{"type":"text_delta","text":"가"}}}`, `{"type":"stream_event","event":{"delta":{"type":"thinking_delta","text":"생각"}}}`,
			`{"type":"stream_event","event":{"delta":{"type":"text_delta","text":"\u001b[31m나"}}}`, `{"type":"result","result":"가\u001b[31m나다","usage":{"input_tokens":3,"cache_read_input_tokens":4,"output_tokens":2}}`},
		{`{"type":"result","is_error":true,"result":"한도 초과"}`},
		{`{"type":"result","result":" "}`},
		{`{"type":"stream_event","event":{"delta":{"type":"text_delta","text":"부분"}}}`, "@exit 로그인 만료 \x1b[1mx"},
		{`{"type":"stream_event","event":{"delta":{"type":"text_delta","text":"부분"}}}`, "@hang"},
		{`{"type":"result","result":"끝"}`, `{"type":"result","result":"늦은 이벤트"}`},
	},
	"antigravity": {
		{`{"step_update":{"step_type":"PLANNER_THINKING","text_delta":"생각"}}`, `{"step_update":{"text_delta":"가"}}`, `{"step_update":{"step_type":"response","text_delta":"나"}}`,
			`{"event":"result","result":{"status":"SUCCESS","response":"가나다","usage":{"input_tokens":3,"cache_read_tokens":1}}}`},
		{`{"event":"result","result":{"status":"ERROR","error":"quota"}}`},
		{`{"event":"result","result":{"status":"SUCCESS"}}`},
		{`{"step_update":{"text_delta":"부분"}}`, "@exit "},
		{"@hang"},
		{`{"event":"result","result":{"status":"SUCCESS","response":"끝"}}`},
	},
	"codex": {
		{`{"id":3,"result":{}}`, `{"id":9,"method":"item/commandExecution/requestApproval","params":{}}`, `{"method":"item/agentMessage/delta","params":{"delta":"가"}}`,
			`{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"가나"}}}`, `{"method":"thread/tokenUsage/updated","params":{"tokenUsage":{"last":{"inputTokens":5,"outputTokens":2,"cachedInputTokens":1}}}}`,
			`{"method":"turn/completed","params":{"turn":{"status":"completed"}}}`},
		{`{"method":"turn/completed","params":{"turn":{"status":"failed","error":{"message":"한도"}}}}`},
		{`{"id":3,"error":{"message":"모델 없음"}}`},
		{`{"method":"item/agentMessage/delta","params":{"delta":"부분"}}`, "@exit 종료"},
		{"@hang"},
		{`{"method":"item/completed","params":{"item":{"type":"agentMessage","text":"끝"}}}`, `{"method":"turn/completed","params":{"turn":{"status":"interrupted"}}}`},
	},
}

func TestLiveMatches(t *testing.T) {
	for _, p := range Names[1:] {
		t.Run(p, func(t *testing.T) {
			t.Parallel()
			script, err := json.Marshal(liveAnswers[p])
			must(t, err)
			var asks []ask
			for _, n := range []int{0, 0, 1, 0, 2, 3, 0, 4, 0, 5} {
				asks = append(asks, ask{fmt.Sprintf("질문 #%d", n), n == 4})
			}
			home := t.TempDir()
			b := newBox(t)
			b.env = []string{"FAKE_LIVE=" + string(script), "FAKE_MCP=[]"}
			want := js(t, home, row{"live", map[string]string{"FAKE_LOG": filepath.Join(home, "log"), "FAKE_LIVE": string(script), "FAKE_MCP": "[]"},
				map[string]any{"provider": p, "model": "m", "effort": "high", "asks": asks}})[0].Items()
			live, err := b.Live(p, "m", "high")
			must(t, err)
			defer live.Close()
			for i, a := range asks {
				ctx, stop := context.Background(), func() {}
				if a.Cancel {
					ctx, stop = b.whenHung()
				}
				shown := []string{}
				r, err := live.Ask(ctx, a.Text, func(s string) { shown = append(shown, s) })
				stop()
				got := row{r.Text, text(err), shown, r.Usage, live.Alive()}
				if err != nil {
					got[0] = nil
				}
				if a.Cancel {
					if !errors.Is(err, context.Canceled) {
						t.Error(err)
					}
					got[1] = want[i].Items()[1]
				}
				same(t, fmt.Sprint(i, " ", a.Text), got, want[i])
			}
			logged(t, p, b.log, filepath.Join(home, "log"))
		})
	}
}

func TestSessionMatches(t *testing.T) {
	t.Parallel()
	answer := func(s string) string {
		return string(object("type", "result", "result", s, "usage", object("input_tokens", 1)).Bytes())
	}
	script, err := json.Marshal([][]string{{answer(`{"answer":"하나 \ud83d\ude00"}`)}, {answer(`{"tool":"read_file","arguments":{"path":"a"}}`)}, {answer("그냥 답")}, {`{"type":"result","is_error":true,"result":"실패"}`}})
	must(t, err)
	user := func(s string) *jscompat.Value { return object("role", "user", "content", s) }
	mine := object("role", "assistant", "content", "하나 😀")
	tools := []*jscompat.Value{object("function", object("name", "read_file"))}
	type turn struct {
		Messages []*jscompat.Value `json:"messages"`
		Tools    []*jscompat.Value `json:"tools"`
	}
	turns := []turn{
		{[]*jscompat.Value{user("긴 처음 #0")}, tools},
		{[]*jscompat.Value{user("긴 처음 #0"), mine, user("다음 #1")}, tools},                                         // continues
		{[]*jscompat.Value{user("긴 처음 #0"), mine, user("다음 #1")}, tools},                                         // nothing new
		{[]*jscompat.Value{user("긴 처음 #0"), mine, user("다음 #1"), user("더 #2")}, tools},                           // not an answer
		{[]*jscompat.Value{user("긴 처음 #0"), mine, user("다음 #1"), user("더 #2"), user("#2")}, []*jscompat.Value{}}, // other tools
		{[]*jscompat.Value{user("바뀜 #2")}, []*jscompat.Value{}},
		{[]*jscompat.Value{user("바뀜 #2"), user("#3")}, []*jscompat.Value{}}, // fails
		{[]*jscompat.Value{user("바뀜 #2"), user("#3"), user("#0")}, tools},
	}
	home := t.TempDir()
	b := newBox(t)
	b.env = []string{"FAKE_LIVE=" + string(script)}
	want := js(t, home, row{"session", map[string]string{"FAKE_LOG": filepath.Join(home, "log"), "FAKE_LIVE": string(script)}, "claude", turns})[0].Items()
	live, err := b.Live("claude", "", "")
	must(t, err)
	s := NewSession(live)
	defer s.Reset()
	for i, c := range turns {
		shown := ""
		chunk, err := b.Chat(context.Background(), "claude", ChatRequest{Messages: c.Messages, Tools: c.Tools, Session: s, Preview: func(p string) { shown += p }})
		got := row{chunk, text(err), shown}
		if err != nil {
			got[0] = nil
		}
		same(t, fmt.Sprint("turn ", i), got, want[i])
	}
	logged(t, "session", b.log, filepath.Join(home, "log"))
}

func TestLimitsAndRules(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	set := func(s string) {
		t.Helper()
		file := b.Home.UserConfig()
		must(t, errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(s), 0o600)))
	}
	ctx := context.Background()
	set(`{"policies":{"claude":{"model":false},"codex":{"edit":false}}}`)
	live, err := b.Live("claude", "", "")
	must(t, err)
	_, errLive := live.Ask(ctx, "x", func(string) {})
	_, errRun := b.Run(ctx, "claude", Request{Prompt: "x"})
	_, errEdit := b.Run(ctx, "codex", Request{Prompt: "x", Access: Edit, Dir: b.home})
	set("{broken")
	_, errBroken := b.Run(ctx, "claude", Request{Prompt: "x"})
	for _, err := range []error{errLive, errRun, errEdit, errBroken} {
		if err == nil {
			t.Error("a rule was ignored")
		}
	}
	if _, err := os.Stat(b.log); err == nil {
		t.Error("a blocked program was started")
	}
	set("{}")

	// Usage is counted, and a budget stops the call before the program gets the text.
	b.env = []string{`FAKE_CASE={"stdout":["{\"type\":\"result\",\"subtype\":\"success\",\"result\":\"a\",\"usage\":{\"input_tokens\":3,\"cache_read_input_tokens\":4,\"output_tokens\":2}}"]}`}
	run := func(ctx context.Context) error {
		_, err := b.Run(ctx, "claude", Request{Prompt: "x", Model: "m"})
		return err
	}
	task, err := b.Home.Track(ctx, b.home, "t", 0, nil, run)
	if err != nil || len(task.Calls) != 1 || *task.Calls[0].Input != 7 || *task.Calls[0].Cached != 4 || task.Calls[0].Model != "m" || task.Pending != 0 {
		t.Errorf("%+v %v", task, err)
	}
	if _, err = b.Home.Track(ctx, b.home, "t", 10, nil, run); err == nil || !strings.Contains(err.Error(), "예산") {
		t.Error(err)
	}

	// The option check runs once and names what is missing.
	other := newBox(t)
	other.env = []string{"FAKE_HELP=--model --tools"}
	if _, err := other.Run(ctx, "claude", Request{Prompt: "x"}); err == nil || !strings.Contains(err.Error(), "필수 옵션 누락 · --effort, --input-format") {
		t.Error(err)
	}
	other = newBox(t)
	other.env = []string{`FAKE_MCP=[{"name":"a b"}]`, `FAKE_CASE={}`}
	if _, err := other.Run(ctx, "codex", Request{Prompt: "x", Access: Read, Dir: other.home}); err == nil || !strings.Contains(err.Error(), "읽기 전용 설정") {
		t.Error(err)
	}
	log, _ := os.ReadFile(other.log)
	if strings.Contains(string(log), "--sandbox") {
		t.Error("codex started without the read-only settings")
	}

	// A slow program ends at the time limit.
	b.env = []string{`FAKE_CASE={"hang":true}`}
	start := time.Now()
	if _, err := b.Run(ctx, "claude", Request{Prompt: "x", Timeout: 300 * time.Millisecond}); !errors.Is(err, errTimeout) || time.Since(start) > 5*time.Second {
		t.Error(err, time.Since(start))
	}
}

// TestCloseDuringTurn closes the session from another goroutine and from the callback.
func TestCloseDuringTurn(t *testing.T) {
	t.Parallel()
	script, err := json.Marshal(liveAnswers["claude"])
	must(t, err)
	b := newBox(t)
	b.env = []string{"FAKE_LIVE=" + string(script)}
	live, err := b.Live("claude", "", "")
	must(t, err)
	if _, err := live.Ask(context.Background(), "#4", func(string) { live.Close() }); !errors.Is(err, ErrEnded) {
		t.Error("callback:", err)
	}
	ready := make(chan struct{})
	go func() { <-ready; live.Close() }()
	var second error
	_, err = live.Ask(context.Background(), "#4", func(string) {
		_, second = live.Ask(context.Background(), "#0", func(string) {})
		close(ready)
	})
	if !errors.Is(err, ErrEnded) || second == nil || live.Alive() {
		t.Error("goroutine:", err, second)
	}
	if r, err := live.Ask(context.Background(), "#0", func(string) {}); err != nil || r.Text == "" { // starts again
		t.Error(err)
	}
	live.Close()
	live.Close()
}

// TestInstalledPrograms checks the options and model lists of the real programs. It asks
// no model. Run it with OLLACODE_REAL_CLI=1.
func TestInstalledPrograms(t *testing.T) {
	if os.Getenv("OLLACODE_REAL_CLI") == "" {
		t.Skip("OLLACODE_REAL_CLI=1 로 실제 CLI를 확인")
	}
	t.Setenv("PATH", realPath)
	for _, p := range Names[1:] {
		b := newBox(t)
		dir, err := os.MkdirTemp("", "ollacode-real-")
		must(t, err)
		defer os.RemoveAll(dir) // agy's background service may keep it for a while
		b.Home = config.Home(dir)
		start := time.Now()
		command, err := b.launcher(context.Background(), p, Model, "")
		if err != nil {
			t.Error(p, err)
			continue
		}
		if p == "codex" {
			dir, err := b.workspace(p)
			must(t, err)
			flags, err := b.readOnly(context.Background(), command, dir)
			t.Logf("codex 읽기 전용 옵션 %d개 %v", len(flags), err)
			if err != nil {
				t.Error(err)
			}
		}
		models, err := b.Catalog(context.Background(), p)
		if err != nil {
			t.Error(p, err)
		}
		t.Logf("%s 모델 %d개 · %s", p, len(models), time.Since(start).Round(time.Millisecond))
	}
}
