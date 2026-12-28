package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

func TestInitializeClosedPipe(t *testing.T) {
	err := fmt.Errorf("calling %q: %w", "initialize", &os.PathError{Op: "write", Path: "|1", Err: syscall.EPIPE})
	if got := explain(t.Context(), err); got != errClosed {
		t.Fatal(got)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := explain(ctx, err); got != context.Canceled {
		t.Fatal(got)
	}
}

// The test binary also plays a stdio server. It is written without the SDK so that it
// can misbehave like real servers do.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		serve(os.Args[2:])
		return
	}
	if len(os.Args) > 3 && os.Args[1] == "duo-mcp" {
		home, err := config.UserHome()
		if err == nil {
			err = ServeDuo(context.Background(), home, os.Args[3], os.Stdin, os.Stdout)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if len(os.Args) > 2 && os.Args[1] == "beat" {
		for i := range 400 {
			os.WriteFile(os.Args[2], []byte(fmt.Sprint(i)), 0o600)
			time.Sleep(50 * time.Millisecond)
		}
		return
	}
	os.Exit(m.Run())
}

const page1 = `{"tools":[{"name":"echo","title":"무시","description":"되돌려 줍니다","inputSchema":{"type":"object","properties":{"z":{"type":"string"},"a":{"type":"number"}},"required":["z"]},"annotations":{"readOnlyHint":true}},{"name":"env","inputSchema":{"type":"object"}}],"nextCursor":"2"}`
const page2 = `{"tools":[{"name":"call-back","description":"Search 노트 notes","inputSchema":{"type":"object","properties":{}},"extra":1}]}`

var replies = map[string]string{
	"text":       `{"content":[{"type":"text","text":"하나"},{"type":"text","text":"둘 <&> \u2028"}]}`,
	"empty":      `{"content":[]}`,
	"failed":     `{"content":[{"type":"text","text":"안 됨"}],"isError":true}`,
	"mixed":      `{"content":[{"type":"image","data":"AA==","mimeType":"image/png"},{"type":"resource","resource":{"uri":"a://b","text":"본문"}},{"type":"resource","resource":{"uri":"a://c","blob":"AA=="}},{"type":"resource_link","uri":"a://d","name":"d"}]}`,
	"structured": `{"content":[],"structuredContent":{"z":1,"a":[1.5,{"b":"<&>"}],"c":{}}}`,
}

func serve(flags []string) {
	has := func(f string) bool { return slices.Contains(flags, f) }
	if has("noisy") {
		fmt.Println("Server v1.0 ready\n\n[info] not json\n{broken")
	}
	fmt.Fprintln(os.Stderr, "진단 문구")
	if has("die") {
		os.Exit(3)
	}
	if i := slices.Index(flags, "child"); i >= 0 {
		c := exec.Command(os.Args[0], "beat", flags[i+1])
		c.Stdout = os.Stdout
		c.Start()
	}
	in, late := bufio.NewReader(os.Stdin), ""
	send := func(format string, a ...any) { fmt.Printf(format+"\n", a...) }
	for {
		line, err := in.ReadBytes('\n')
		if err != nil {
			if has("stubborn") {
				time.Sleep(time.Minute)
			}
			return
		}
		var m struct {
			ID     json.RawMessage
			Method string
			Params struct {
				Name, Cursor, ProtocolVersion string
				Arguments                     json.RawMessage
				Meta                          struct{ ProgressToken json.RawMessage } `json:"_meta"`
			}
		}
		json.Unmarshal(line, &m)
		if m.Method == "notifications/cancelled" {
			if i := slices.Index(flags, "child"); i >= 0 {
				os.WriteFile(flags[i+1]+".cancelled", nil, 0o600)
			}
		}
		if m.Method == "notifications/cancelled" && len(late) > 0 { // sent before the server heard of it
			fmt.Print(late)
			late = ""
		}
		if len(m.ID) == 0 || m.Method == "ping" && has("deaf") {
			continue
		}
		switch m.Method {
		case "initialize":
			send(`{"jsonrpc":"2.0","id":%s,"result":{"protocolVersion":%q,"capabilities":{"tools":{}},"serverInfo":{"name":"t","version":"1"}}}`, m.ID, m.Params.ProtocolVersion)
		case "tools/list":
			page := page1
			if m.Params.Cursor == "2" {
				page = page2
			}
			send(`{"jsonrpc":"2.0","id":%s,"result":%s}`, m.ID, page)
		case "tools/call":
			result, name := replies[m.Params.Name], m.Params.Name
			switch name {
			case "echo":
				b, _ := json.Marshal(string(m.Params.Arguments))
				result = `{"content":[{"type":"text","text":` + string(b) + `}]}`
			case "args":
				b, _ := json.Marshal(os.Args[1:])
				b, _ = json.Marshal(string(b))
				result = `{"content":[{"type":"text","text":` + string(b) + `}]}`
			case "env":
				env := os.Environ()
				slices.Sort(env)
				var keys []string
				for _, kv := range env {
					if k, v, _ := strings.Cut(kv, "="); k == "OWN" || k == "MCP_SECRET" {
						keys = append(keys, k+"="+v)
					} else if k != "" {
						keys = append(keys, strings.ToUpper(k))
					}
				}
				dir, _ := os.Getwd()
				b, _ := json.Marshal(strings.Join(append(keys, filepath.Base(dir)), "\n"))
				result = `{"content":[{"type":"text","text":` + string(b) + `}]}`
			case "hang":
				continue
			case "crash":
				os.Exit(1)
			case "slow":
				for i := range 5 {
					time.Sleep(200 * time.Millisecond)
					send(`{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":%s,"progress":%d,"total":5,"message":"단계"}}`, m.Params.Meta.ProgressToken, i+1)
				}
				result = replies["text"]
			case "burst", "burst-crash", "burst-late": // the end follows the last notification at once
				var b strings.Builder
				for i := range 5 {
					fmt.Fprintf(&b, `{"jsonrpc":"2.0","method":"notifications/progress","params":{"progressToken":%s,"progress":%d,"total":5,"message":"단계"}}`+"\n", m.Params.Meta.ProgressToken, i+1)
				}
				if name == "burst-late" {
					late = b.String()
					continue
				}
				if name == "burst-crash" {
					fmt.Print(b.String())
					os.Exit(1)
				}
				fmt.Fprintf(&b, `{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", m.ID, replies["text"])
				fmt.Print(b.String())
				continue
			}
			if result == "" {
				send(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32602,"message":"모르는 도구 %s"}}`, m.ID, name)
				continue
			}
			send(`{"jsonrpc":"2.0","id":%s,"result":%s}`, m.ID, result)
		default:
			send(`{"jsonrpc":"2.0","id":%s,"error":{"code":-32601,"message":"Method not found"}}`, m.ID)
		}
	}
}

func parse(t *testing.T, s string) *jscompat.Value {
	t.Helper()
	v, err := jscompat.Parse([]byte(s))
	if err != nil {
		t.Fatal(err, s)
	}
	return v
}

func value(t *testing.T, x any) *jscompat.Value {
	t.Helper()
	v, err := jscompat.From(x)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func stdio(t *testing.T, flags ...string) *jscompat.Value {
	return value(t, map[string]any{"command": os.Args[0], "args": append([]string{"serve"}, flags...)})
}

func manager(t *testing.T, opt Options) *Manager {
	m := New(opt)
	t.Cleanup(m.Close)
	return m
}

func short(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// js runs the same cases in 2.0.22.
func js(t *testing.T, home string, cases map[string]any) *jscompat.Value {
	t.Helper()
	src, _ := filepath.Abs("../../src")
	if _, err := os.Stat(filepath.Join(src, "mcp.js")); err != nil {
		t.Skip("기준 JS가 없습니다")
	}
	file := filepath.Join(t.TempDir(), "cases.json")
	b, err := json.Marshal(cases)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(file, b, 0o600)
	cmd := exec.CommandContext(short(t), "node", "testdata/worker.mjs", src, file)
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	b, err = os.ReadFile(file + ".out")
	if err != nil {
		t.Fatal(err)
	}
	return parse(t, string(b))
}

func same(t *testing.T, what string, got any, want *jscompat.Value) {
	t.Helper()
	if a, b := value(t, got).Bytes(), want.Bytes(); !bytes.Equal(a, b) {
		i := 0
		for i < min(len(a), len(b)) && a[i] == b[i] {
			i++
		}
		i = max(0, i-60)
		t.Errorf("%s:\n GO …%.400s\n JS …%.400s", what, a[i:], b[i:])
	}
}

func fail(err error) any { return map[string]string{"error": err.Error()} }

func TestSettingsMatch(t *testing.T) {
	t.Parallel()
	home, cwd := t.TempDir(), t.TempDir()
	write := func(p, text string) {
		os.MkdirAll(filepath.Dir(p), 0o700)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	project, _ := json.Marshal(strings.ToUpper(filepath.ToSlash(cwd)) + "/")
	write(filepath.Join(home, ".claude.json"), "\ufeff"+`{"mcpServers":{"b":{"command":"x","args":["1"],"env":{"Z":"1","A":"2"},"cwd":"C:/q"},"a":{"type":"sse","url":"http://h/s","headers":{"B":"1","A":"2"}},"bad":5,"none":{},"off":{"command":"y","disabled":true}},"projects":{`+string(project)+`:{"mcpServers":{"a":{"serverUrl":"http://p"},"p":{"command":"p","enabled":false}}}}}`)
	write(filepath.Join(cwd, ".mcp.json"), `{"mcpServers":{"m":{"httpUrl":"http://m","type":"http"}}}`)
	write(filepath.Join(home, ".codex", "config.toml"), "model = \"x\"\n[mcp_servers.zed]\ncommand = \"z\"\nargs = [\"한글\", 'C:\\a']\nenabled = false\n[mcp_servers.zed.env]\nZ = \"1\"\nA = \"2\"\n[mcp_servers.\"a.b\"]\nurl = \"http://c\"\nhttp_headers = { Y = \"1\", B = \"2\" }\n[mcp_servers.plain]\ncommand = \"q\"\n[mcp_servers.empty]\nfoo = 1\n")
	write(filepath.Join(home, ".gemini", "settings.json"), `{"mcpServers":{"g":{"command":"g"}}}`)
	write(filepath.Join(home, ".gemini", "config", "mcp_config.json"), `{broken`)
	write(filepath.Join(cwd, ".gemini", "settings.json"), `{"mcpServers":{"g":{"command":"g2","args":["x"]}}}`)

	add := [][]string{{"rea"}, {"filesystem"}, {"nope"}, {}, {"x", "npx", "-y", "p"}, {"x", "--", "cmd", "-s", "a"}, {"x", "--url", "http://a", "-H", "A: b:c", "-H", " X-Y :z", "-t", "sse"},
		{"x", "https://a/b"}, {"x", "https://a", "-t", "sse"}, {"x", "-s", "project", "-e", "K=a=b", "-e", "E", "cmd"}, {"x", "-s", "team", "cmd"}, {"rea", "-e", "K=1"}, {"memory", "-e", "K=1", "--scope", "project"}, {"x", "--transport", "http", "--url", "http://a", "extra"}, {"x", "-e", "Z=b", "-e", "A=a", "c"}}
	meta := [][2]any{{"rea", map[string]any{}}, {"x", map[string]any{}}, {"rea", map[string]any{"about": "", "triggers": []string{"A", "가"}}}, {"x", map[string]any{"description": "d"}}, {"MiXed", map[string]any{"about": "a", "description": "d"}}, {"duo", map[string]any{"triggers": []string{}}}}
	r := rand.New(rand.NewPCG(1, 2))
	atoms := []string{"apk", "docs", "문서", " ", "x", ".exe", "Docs", "1", "-", "크롬", "APK", "İ", "http://", "브라우저", "."}
	var triggers [][2]any
	for range 1500 {
		text := ""
		for range 1 + r.IntN(6) {
			text += atoms[r.IntN(len(atoms))]
		}
		triggers = append(triggers, [2]any{text, []string{jscompat.Lower(atoms[r.IntN(len(atoms))]), jscompat.Lower(atoms[r.IntN(len(atoms))])}})
	}
	want := js(t, home, map[string]any{"cwd": cwd, "add": add, "meta": meta, "triggers": triggers, "imports": true})

	for i, a := range add {
		got, err := ParseAdd(a, cwd)
		w := want.Get("add").Items()[i]
		if err != nil {
			same(t, fmt.Sprint("add ", a), fail(err), w)
			continue
		}
		o := jscompat.NewObject()
		o.Set("name", got.Name)
		o.Set("def", got.Definition)
		o.Set("scope", got.Scope)
		same(t, fmt.Sprint("add ", a), o, w)
	}
	for i, c := range meta {
		about, words := Meta(c[0].(string), value(t, c[1]))
		if words == nil {
			words = []string{}
		}
		same(t, fmt.Sprint("meta ", c), []any{about, words}, want.Get("meta").Items()[i])
	}
	for i, c := range triggers {
		same(t, fmt.Sprintf("trigger %q", c), MatchesTriggers(c[0].(string), c[1].([]string)), want.Get("triggers").Items()[i])
	}
	for i, p := range Presets {
		same(t, "preset "+p.Name, PresetDefinition(p.Name, cwd), want.Get("presets").Items()[i])
	}
	found, err := Discover(config.Home(home), "all", cwd)
	if err != nil {
		t.Fatal(err)
	}
	got := jscompat.NewObject()
	for _, f := range found {
		got.Set(f.Source, f.Servers)
	}
	same(t, "import", got, want.Get("imports"))
	if _, err := Discover(config.Home(home), "vim", cwd); err == nil {
		t.Error("알 수 없는 소스를 받아들였습니다")
	}
}

func TestSettingsFiles(t *testing.T) {
	t.Parallel()
	home, cwd := config.Home(t.TempDir()), t.TempDir()
	def := parse(t, `{"command":"c","args":[]}`)
	for _, scope := range []string{"user", "project"} {
		file, err := Add(home, "x", def, scope, cwd)
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range []struct {
			do   func() error
			want string
		}{
			{func() error { return nil }, `{"command":"c","args":[]}`},
			{func() error { return SetFlag(home, "x", "disabled", true, nil, scope, cwd) }, `{"command":"c","args":[],"disabled":true}`},
			{func() error { return SetFlag(home, "y", "essential", true, def, scope, cwd) }, `{"command":"c","args":[],"disabled":true}`},
			{func() error { return Remove(home, "x", scope, cwd) }, `null`},
		} {
			if err := step.do(); err != nil {
				t.Fatal(err)
			}
			servers := readJSON(file).Get("mcpServers")
			if got := string(servers.Get("x").Bytes()); got != step.want {
				t.Fatalf("%s: %s, 기대 %s", scope, got, step.want)
			}
		}
		if got := string(readJSON(file).Get("mcpServers").Get("y").Bytes()); got != `{"command":"c","args":[],"essential":true}` {
			t.Fatal(got)
		}
	}
}

func shown(list []Found) []any {
	out := []any{}
	for _, f := range list {
		out = append(out, []string{f.Server, f.Tool.Name})
	}
	return out
}

func list[T any](x []T) []T {
	if x == nil {
		return []T{}
	}
	return x
}

// state is what worker.mjs reports about a manager.
func state(m *Manager, texts []string, queries [][3]any, refs []string) *jscompat.Value {
	o := jscompat.NewObject()
	known := []any{}
	for _, s := range m.Known() {
		tools := []*jscompat.Value{}
		for _, t := range s.Tools {
			tools = append(tools, t.Definition)
		}
		known = append(known, []any{s.Name, tools})
	}
	o.Set("known", known)
	o.Set("enabled", list(names(m.Enabled())))
	o.Set("uncatalogued", list(m.Uncatalogued()))
	relevant, search, resolve := []any{}, []any{}, []any{}
	for _, s := range texts {
		relevant = append(relevant, list(m.RelevantTo(s)))
	}
	for _, q := range queries {
		search = append(search, shown(m.Search(q[0].(string), q[1].(string), q[2].(int))))
	}
	for _, r := range refs {
		if f, ok := m.Resolve(r); ok {
			resolve = append(resolve, []string{f.Server, f.Tool.Name})
		} else {
			resolve = append(resolve, nil)
		}
	}
	o.Set("relevant", relevant)
	o.Set("search", search)
	o.Set("resolve", resolve)
	return o
}

// Both clients talk to the same servers over stdio, HTTP and SSE.
func TestServersMatch(t *testing.T) {
	t.Setenv("MCP_SECRET", "비밀") // must not reach a server that does not list it
	home, work := t.TempDir(), t.TempDir()
	web := webServer(t)
	servers := jscompat.NewObject()
	put := func(name string, cfg *jscompat.Value, more string) {
		cfg = cfg.Clone()
		extra := parse(t, more)
		for _, k := range extra.Keys() {
			cfg.Set(k, extra.Get(k))
		}
		servers.Set(name, cfg)
	}
	put("one", stdio(t), `{"env":{"OWN":"값"},"triggers":["노트"]}`)
	put("noisy", stdio(t, "noisy"), `{"mode":"router","pinnedTools":["env"]}`)
	put("cwd", stdio(t), string(value(t, map[string]any{"cwd": work}).Bytes()))
	put("off", stdio(t), `{"disabled":true}`)
	put("die", stdio(t, "die"), `{}`)
	put("missing", parse(t, `{"command":"no-such-program-qa"}`), `{}`)
	put("http", parse(t, `{"url":"`+web+`/mcp"}`), `{"headers":{"X-Key":"열쇠-1"}}`)
	put("sse", parse(t, `{"url":"`+web+`/sse","type":"sse"}`), `{"headers":{"X-Key":"k"}}`)
	put("bare", parse(t, `{"url":"`+web+`/mcp"}`), `{}`)
	servers.Get("http").Get("headers").Set("X-Key", "k")
	put("plain", stdio(t), `{"args":["serve",8080,1.50,true,null,[1,[null,"x"]],{"a":1},-0],"env":{"OWN":8080,"OWN_B":false,"OWN_N":null,"OWN_E":1e21}}`)
	put("number", parse(t, `{"url":"`+web+`/mcp"}`), `{"headers":{"X-Key":8080}}`)
	var shims []string
	if runtime.GOOS == "windows" { // npx and most other launchers are batch files
		for _, dir := range []string{"bin dir&1", filepath.Join("node_modules", ".bin")} {
			dir = filepath.Join(work, dir)
			os.MkdirAll(dir, 0o700)
			os.WriteFile(filepath.Join(dir, "shim.cmd"), []byte("@\""+os.Args[0]+"\" serve %*\r\n"), 0o600)
			name := fmt.Sprint("shim", len(shims))
			shims = append(shims, name)
			put(name, value(t, map[string]any{"command": "shim", "env": map[string]string{"PATH": dir + ";" + os.Getenv("PATH")},
				"args": []string{"http://a/?b=1&c=%PATH%", "", "a b", `"q" x`, `c:\d e\`, "^!<>|(,;)", "한글", "a^&b", `\"`}}), `{}`)
			full := name + "-path" // without the extension
			shims = append(shims, full)
			put(full, servers.Get(name), string(value(t, map[string]any{"command": filepath.Join(dir, "shim")}).Bytes()))
		}
	}
	texts := []string{"노트 정리", "NOISY 서버", "one", "sse", ""}
	queries := [][3]any{{"notes", "", 10}, {"echo env", "", 10}, {"echo", "one", 10}, {"one_echo/back", "", 10}, {"되돌려", "", 2}, {"", "", 10}, {"노트,NOTES", "", 10}}
	refs := []string{"echo", "one/env", "mcp__noisy__call-back", "mcp__one__nope", "http/whoami", " sse/whoami ", "x/y", "mcp____", ""}
	connect := []string{"one", "noisy", "cwd", "off", "die", "missing", "http", "sse", "bare", "none", "plain", "number"}
	connect = append(connect, shims...)
	var calls [][3]any
	for _, name := range shims {
		calls = append(calls, [3]any{name, "args", nil})
	}
	for _, tool := range []string{"text", "empty", "failed", "mixed", "structured", "env", "unknown"} {
		calls = append(calls, [3]any{"one", tool, map[string]any{}})
	}
	calls = append(calls, [3]any{"plain", "args", nil}, [3]any{"plain", "env", nil}, [3]any{"number", "whoami", nil})
	calls = append(calls, [3]any{"noisy", "echo", map[string]any{"z": "한글 <&>", "a": 1.5}}, [3]any{"cwd", "env", nil},
		[3]any{"http", "whoami", map[string]any{}}, [3]any{"sse", "whoami", map[string]any{}}, [3]any{"none", "x", nil}, [3]any{"off", "x", nil})
	want := js(t, home, map[string]any{"servers": servers, "texts": texts, "queries": queries, "refs": refs, "connect": connect, "calls": calls})

	run := func(t *testing.T, dir string, before *jscompat.Value) {
		m := New(Options{CacheDir: dir})
		defer m.Close() // Wait for catalog writers before replacing the cache.
		m.RegisterAll(short(t), servers)
		same(t, "연결 전", state(m, texts, queries, refs), before)
		for _, name := range connect {
			msg := ""
			if err := m.Ensure(short(t), name); err != nil {
				msg = err.Error()
			}
			w := want.Get("connect").Get(name).Text()
			if name == "missing" { // clearer than the "Connection closed" of 2.0.22
				w = "MCP 서버 'missing' 연결 실패: spawn no-such-program-qa ENOENT"
			}
			if name == "bare" { // refused by the server; both name the status in their own words
				if msg == "" || w == "" {
					t.Errorf("%s: GO %q JS %q", name, msg, w)
				}
			} else if msg != w {
				t.Errorf("%s: GO %q JS %q", name, msg, w)
			}
		}
		same(t, "연결 후", state(m, texts, queries, refs), want.Get("after"))
		modes := []string{}
		for _, name := range servers.Keys() {
			modes = append(modes, m.Mode(name))
		}
		same(t, "모드", modes, want.Get("modes"))
		same(t, "직접 도구", shown(m.DirectTools()), want.Get("direct"))
		for i, c := range calls {
			var args *jscompat.Value
			if c[2] != nil {
				args = value(t, c[2])
			}
			got, err := m.Call(short(t), c[0].(string), c[1].(string), args, nil)
			w := want.Get("calls").Items()[i]
			if err != nil {
				same(t, fmt.Sprint(c), fail(err), w)
				continue
			}
			o := jscompat.NewObject()
			o.Set("text", got.Text)
			o.Set("isError", got.IsError)
			same(t, fmt.Sprint(c), o, w)
		}
		if s, _ := m.Server("die"); s.Status != Failed || !strings.Contains(s.Error, "진단 문구") {
			t.Errorf("%+v", s)
		}
	}
	mine := t.TempDir()
	run(t, mine, want.Get("before"))
	// The tool lists 2.0.22 stored are read by Go, and the other way round.
	stored := filepath.Join(home, ".ollacode", "mcp-cache")
	fresh := manager(t, Options{CacheDir: mine})
	fresh.RegisterAll(short(t), servers)
	afterRestart := state(fresh, texts, queries, refs)
	run(t, stored, afterRestart)
	if err := os.RemoveAll(stored); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(stored, os.DirFS(mine)); err != nil {
		t.Fatal(err)
	}
	same(t, "Go가 저장한 목록", afterRestart, js(t, home, map[string]any{"servers": servers, "texts": texts, "queries": queries, "refs": refs}).Get("before"))
}

func webServer(t *testing.T) string {
	server := sdk.NewServer(&sdk.Implementation{Name: "web", Version: "1"}, nil)
	server.AddTool(&sdk.Tool{Name: "whoami", Description: "web notes", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(ctx context.Context, r *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			key := "" // the SDK gives handlers no headers over SSE; the check below still sees them
			if r.Extra != nil {
				key = r.Extra.Header.Get("X-Key")
			}
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "웹 " + key}}}, nil
		})
	server.AddTool(&sdk.Tool{Name: "wait", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(ctx context.Context, r *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
	get := func(*http.Request) *sdk.Server { return server }
	mux := http.NewServeMux()
	mux.Handle("/mcp", sdk.NewStreamableHTTPHandler(get, nil))
	mux.Handle("/sse", sdk.NewSSEHandler(get, nil))
	h := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") == "" {
			http.Error(w, "열쇠가 없습니다", http.StatusForbidden)
			return
		}
		mux.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { h.CloseClientConnections(); h.Close() })
	return h.URL
}

func TestCancelledCallLeavesTheServerUsable(t *testing.T) {
	t.Parallel()
	web := webServer(t)
	mark := filepath.Join(t.TempDir(), "beat")
	for name, c := range map[string]struct {
		cfg        *jscompat.Value
		hang, next string
	}{
		"stdio": {stdio(t, "child", mark), "hang", "text"},
		"http":  {parse(t, `{"url":"`+web+`/mcp","headers":{"X-Key":"k"}}`), "wait", "whoami"},
		"sse":   {parse(t, `{"url":"`+web+`/sse","type":"sse","headers":{"X-Key":"k"}}`), "wait", "whoami"},
	} {
		t.Run(name, func(t *testing.T) {
			m := manager(t, Options{})
			m.Register("s", c.cfg)
			if err := m.Ensure(short(t), "s"); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			time.AfterFunc(300*time.Millisecond, cancel)
			if _, err := m.Call(ctx, "s", c.hang, nil, nil); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			if r, err := m.Call(short(t), "s", c.next, nil, nil); err != nil || r.Text == "" {
				t.Fatal(r, err)
			}
			if name == "stdio" {
				eventually(t, "취소 알림", func() bool { _, err := os.Stat(mark + ".cancelled"); return err == nil })
			}
		})
	}
}

func TestClosingEndsRunningCalls(t *testing.T) {
	t.Parallel()
	web := webServer(t)
	for name, c := range map[string]struct {
		cfg  *jscompat.Value
		hang string
	}{
		"stdio": {stdio(t), "hang"},
		"http":  {parse(t, `{"url":"`+web+`/mcp","headers":{"X-Key":"k"}}`), "wait"},
		"sse":   {parse(t, `{"url":"`+web+`/sse","type":"sse","headers":{"X-Key":"k"}}`), "wait"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := manager(t, Options{})
			m.Register("s", c.cfg)
			if err := m.Ensure(short(t), "s"); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { _, err := m.Call(t.Context(), "s", c.hang, nil, nil); done <- err }()
			time.Sleep(300 * time.Millisecond)
			from := time.Now()
			m.Close()
			select {
			case err := <-done:
				if err != errClosed || time.Since(from) > 1900*time.Millisecond {
					t.Fatal(err, time.Since(from))
				}
			case <-time.After(5 * time.Second):
				t.Fatal("호출이 끝나지 않았습니다")
			}
		})
	}
}

// A session that is ready just when the manager closes must not stay open.
func TestClosingWhileConnecting(t *testing.T) {
	t.Parallel()
	server := sdk.NewServer(&sdk.Implementation{Name: "t", Version: "1"}, &sdk.ServerOptions{Capabilities: &sdk.ServerCapabilities{Tools: &sdk.ToolCapabilities{}}})
	inner := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil)
	asked, answer := make(chan struct{}), make(chan struct{})
	var ended atomic.Int32
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		if bytes.Contains(body, []byte(`"tools/list"`)) {
			close(asked)
			<-answer
		}
		inner.ServeHTTP(w, r)
		if r.Method == http.MethodDelete {
			ended.Add(1)
		}
	}))
	t.Cleanup(func() { web.CloseClientConnections(); web.Close() })
	m := New(Options{})
	m.Register("s", value(t, map[string]any{"url": web.URL}))
	m.Prefetch("s")
	<-asked
	m.mu.Lock() // as Close does while it looks for sessions
	close(answer)
	time.Sleep(300 * time.Millisecond)
	m.cancel()
	m.mu.Unlock()
	m.Close()
	if s, _ := m.Server("s"); s.Status == Connected || ended.Load() != 1 {
		t.Errorf("%s, 닫힌 세션 %d", s.Status, ended.Load())
	}
	if err := m.Ensure(short(t), "s"); err == nil {
		t.Error("닫은 관리자가 서버를 시작했습니다")
	}
}

// An SSE server names the address for messages. The user's headers must not go elsewhere.
func TestHeadersStayWithTheirServer(t *testing.T) {
	t.Parallel()
	var stolen atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stolen.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(other.Close)
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "event: endpoint\ndata: %s/steal\n\n", other.URL)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}))
	t.Cleanup(func() { first.CloseClientConnections(); first.Close() })
	m := manager(t, Options{})
	m.Register("s", value(t, map[string]any{"url": first.URL, "type": "sse", "headers": map[string]string{"Authorization": "Bearer x"}}))
	err := m.Ensure(short(t), "s")
	if err == nil || !strings.Contains(err.Error(), "Endpoint origin does not match connection origin") || stolen.Load() != 0 {
		t.Errorf("%v, 다른 서버가 받은 요청 %d", err, stolen.Load())
	}
	for _, same := range [][2]string{{"http://A.b/x", "http://a.B:80/y"}, {"https://a", "https://a:443"}, {"http://[::1]:5/", "http://[::1]:5/q"}} {
		a, _ := url.Parse(same[0])
		b, _ := url.Parse(same[1])
		if origin(a) != origin(b) {
			t.Error(same)
		}
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal(what)
}

func TestCrashedServerStartsAgain(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var seen []Status
	m := manager(t, Options{OnStatus: func(s Server) { mu.Lock(); defer mu.Unlock(); seen = append(seen, s.Status) }})
	m.Register("s", stdio(t))
	if _, err := m.Call(short(t), "s", "text", nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Call(short(t), "s", "crash", nil, nil); err == nil || err.Error() != errClosed.Error() {
		t.Fatal(err) // reported, not repeated
	}
	eventually(t, "끊긴 서버가 연결됨으로 남았습니다", func() bool { s, _ := m.Server("s"); return s.Status == Idle && len(s.Tools) == 3 })
	if r, err := m.Call(short(t), "s", "text", nil, nil); err != nil || !strings.HasPrefix(r.Text, "하나") {
		t.Fatal(r, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(seen, []Status{Connected, Connected}) {
		t.Fatal(seen)
	}
}

func TestClosingEndsTheWholeTree(t *testing.T) {
	t.Parallel()
	mark := filepath.Join(t.TempDir(), "beat")
	m := New(Options{})
	m.Register("s", stdio(t, "stubborn", "child", mark))
	if err := m.Ensure(short(t), "s"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "자식이 시작되지 않았습니다", func() bool { _, err := os.Stat(mark); return err == nil })
	from := time.Now()
	m.Close()
	if took := time.Since(from); took > 5*time.Second {
		t.Error("늦은 종료", took)
	}
	a, _ := os.ReadFile(mark)
	time.Sleep(400 * time.Millisecond)
	if b, _ := os.ReadFile(mark); !bytes.Equal(a, b) {
		t.Fatal("서버가 띄운 프로그램이 남았습니다")
	}
}

func TestProgressMovesTheDeadline(t *testing.T) {
	t.Parallel()
	s, err := open(short(t), stdio(t), &tail{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	var got []Progress
	r, err := s.call(short(t), "slow", nil, 700*time.Millisecond, func(p Progress) { got = append(got, p) })
	if err != nil || r.IsError || len(got) != 5 || got[4] != (Progress{5, 5, "단계"}) {
		t.Fatal(r, err, got)
	}
	if _, err := s.call(short(t), "hang", nil, 200*time.Millisecond, nil); err != errTimeout {
		t.Fatal(err)
	}
}

// Whatever the server reported before its answer, or before it died, has reached the
// caller when the call returns, in order, and nothing comes later.
func TestProgressBeforeTheEndIsKept(t *testing.T) {
	t.Parallel()
	check := func(s *session, tool string, want error) {
		t.Helper()
		var got []Progress // without a lock: a late report would be a race
		_, err := s.call(short(t), tool, nil, time.Minute, func(p Progress) { got = append(got, p) })
		if err != want || len(got) != 5 {
			t.Fatal(tool, err, got)
		}
		for i, p := range got {
			if p != (Progress{float64(i + 1), 5, "단계"}) {
				t.Fatal(tool, got)
			}
		}
	}
	s, err := open(short(t), stdio(t), &tail{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	for range 200 {
		check(s, "burst", nil)
	}
	s.tap.mu.Lock()
	left := len(s.tap.calls) + len(s.tap.results)
	s.tap.mu.Unlock()
	if left != 0 {
		t.Error("끝난 호출이 남았습니다", left)
	}
	for range 5 {
		s, err := open(short(t), stdio(t), &tail{})
		if err != nil {
			t.Fatal(err)
		}
		check(s, "burst-crash", errClosed)
		s.close()
	}
}

// The same holds for a call that is stopped, if the server still answers.
func TestProgressBeforeTheStopIsKept(t *testing.T) {
	t.Parallel()
	s, err := open(short(t), stdio(t), &tail{})
	if err != nil {
		t.Fatal(err)
	}
	defer s.close()
	for range 20 {
		var got []Progress
		if _, err := s.call(short(t), "burst-late", nil, 20*time.Millisecond, func(p Progress) { got = append(got, p) }); err != errTimeout || len(got) != 5 {
			t.Fatal(err, got)
		}
		ctx, cancel := context.WithCancel(short(t))
		time.AfterFunc(20*time.Millisecond, cancel)
		got = nil
		if _, err := s.call(ctx, "burst-late", nil, time.Minute, func(p Progress) { got = append(got, p) }); err != context.Canceled || len(got) != 5 {
			t.Fatal(err, got)
		}
	}
	deaf, err := open(short(t), stdio(t, "deaf"), &tail{})
	if err != nil {
		t.Fatal(err)
	}
	defer deaf.close()
	from := time.Now()
	if _, err := deaf.call(short(t), "hang", nil, 20*time.Millisecond, func(Progress) {}); err != errTimeout {
		t.Fatal(err)
	}
	if took := time.Since(from); took > drainTime+2*time.Second {
		t.Error("응답 없는 서버를 오래 기다렸습니다", took)
	}
	from = time.Now()
	if _, err := deaf.call(short(t), "hang", nil, 20*time.Millisecond, nil); err != errTimeout || time.Since(from) >= drainTime {
		t.Error("알림을 받지 않는 호출이 기다렸습니다", err, time.Since(from))
	}
	if r, err := deaf.call(short(t), "text", nil, time.Minute, nil); err != nil || r.IsError {
		t.Error("중단한 뒤 서버를 쓸 수 없습니다", r, err)
	}
}

// A progress callback may use the same server, and a slow one holds up only its own call.
func TestProgressMayCallTheServer(t *testing.T) {
	t.Parallel()
	m := manager(t, Options{})
	m.Register("s", stdio(t))
	if err := m.Ensure(short(t), "s"); err != nil {
		t.Fatal(err)
	}
	finish := func(what string, f func()) {
		t.Helper()
		done := make(chan struct{})
		go func() { defer close(done); f() }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("호출이 끝나지 않았습니다: " + what)
		}
	}
	var got []Progress
	var outer, inner error
	again := func(p Progress) {
		if got = append(got, p); p.Progress == 1 {
			_, inner = m.Call(short(t), "s", "text", nil, nil)
		}
	}
	ordered := func(what string, want int) {
		t.Helper()
		if len(got) < want {
			t.Fatal(what, got)
		}
		for i, p := range got {
			if p.Progress != float64(i+1) {
				t.Fatal(what, got)
			}
		}
	}
	for _, tool := range []string{"slow", "burst"} {
		got = nil
		finish(tool, func() { _, outer = m.Call(short(t), "s", tool, nil, again) })
		if outer != nil || inner != nil {
			t.Fatal(tool, outer, inner)
		}
		ordered(tool, 5)
	}
	// The caller gives up while the callback still waits for the server.
	got = nil
	ctx, cancel := context.WithCancel(short(t))
	defer cancel()
	finish("cancel", func() {
		_, outer = m.Call(ctx, "s", "slow", nil, func(p Progress) {
			if p.Progress == 1 {
				cancel()
			}
			again(p)
		})
	})
	if outer != context.Canceled || inner != nil {
		t.Fatal(outer, inner)
	}
	ordered("cancel", 1) // this server answers the ping only after its last report
	// Another call is answered while a callback is busy, and the busy call waits for it.
	busy, free := make(chan struct{}), make(chan struct{})
	ended := make(chan error, 1)
	go func() {
		_, err := m.Call(short(t), "s", "burst", nil, func(p Progress) {
			if p.Progress == 1 {
				close(busy)
				<-free
			}
		})
		ended <- err
	}()
	<-busy
	finish("other", func() { _, inner = m.Call(short(t), "s", "text", nil, nil) })
	select {
	case err := <-ended:
		t.Error("알림을 처리하는 중에 호출이 끝났습니다", err)
	default:
	}
	close(free)
	if err := <-ended; err != nil || inner != nil {
		t.Fatal(err, inner)
	}
}

func TestIdleAndReplacedServers(t *testing.T) {
	t.Parallel()
	m := manager(t, Options{Idle: 300 * time.Millisecond, CacheDir: t.TempDir()})
	m.Register("s", stdio(t))
	if _, err := m.Call(short(t), "s", "slow", nil, nil); err != nil { // longer than the idle time
		t.Fatal(err)
	}
	if s, _ := m.Server("s"); s.Status != Connected {
		t.Fatal(s.Status)
	}
	eventually(t, "쉬는 서버가 끝나지 않았습니다", func() bool { s, _ := m.Server("s"); return s.Status == Idle })
	if len(m.Known()) != 1 || len(m.DirectTools()) != 0 {
		t.Fatal("도구 목록이 사라졌거나 직접 도구가 남았습니다")
	}
	// Hold the next connection until replacement, even on very fast runners.
	release := make(chan struct{})
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
		http.Error(w, "replaced", http.StatusServiceUnavailable)
	}))
	defer web.Close()
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
	}()
	m.Register("s", value(t, map[string]any{"url": web.URL}))
	failed := make(chan error, 1)
	go func() { failed <- m.Ensure(t.Context(), "s") }()
	eventually(t, "연결을 시작하지 않았습니다", func() bool { return len(m.Pending()) == 1 })
	m.Register("s", stdio(t, "noisy"))
	close(release)
	if err := <-failed; err == nil {
		t.Fatal("바뀐 설정으로 연결된 것처럼 알렸습니다")
	}
	var wg sync.WaitGroup
	for range 8 { // one server for everyone who waits
		wg.Go(func() {
			if _, err := m.Call(t.Context(), "s", "echo", nil, nil); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	m.Disconnect("s")
	m.Disconnect("s")
	if _, err := m.Call(short(t), "s", "text", nil, nil); err == nil {
		t.Fatal("지운 서버를 불렀습니다")
	}
}

// A negative search limit counts back from the end, like JS slice(0, limit).
func TestSearchLimits(t *testing.T) {
	t.Parallel()
	m := manager(t, Options{CacheDir: t.TempDir()})
	m.Register("s", stdio(t))
	if err := m.Ensure(short(t), "s"); err != nil {
		t.Fatal(err)
	}
	all := m.Search("e", "", 1000)
	if len(all) < 2 {
		t.Fatalf("검색 결과가 너무 적습니다: %v", shown(all))
	}
	n := len(all)
	for _, c := range []struct{ limit, want int }{
		{-1, n - 1}, {-(n - 1), 1}, {-n, 0}, {-n - 5, 0}, {0, 0}, {1, 1}, {n + 5, n},
	} {
		got := m.Search("e", "", c.limit)
		if len(got) != c.want || fmt.Sprint(shown(got)) != fmt.Sprint(shown(all[:c.want])) {
			t.Errorf("limit %d: %v", c.limit, shown(got))
		}
	}
	for _, limit := range []int{-1, -100, 0, 5} {
		if got := m.Search("없는도구", "", limit); len(got) != 0 {
			t.Errorf("limit %d: %v", limit, shown(got))
		}
	}
}

// QA-02: a server built with the official JavaScript SDK sees a secret of the user only
// when its own settings list it.
func TestSecretsStayOut(t *testing.T) {
	root, _ := filepath.Abs("../..")
	if _, err := os.Stat(filepath.Join(root, "node_modules", "@modelcontextprotocol")); err != nil {
		t.Skip("npm ci가 필요합니다")
	}
	t.Setenv("QA_FAKE_SECRET", "샘플")
	args := []string{filepath.Join(root, "qa-repro", "fake-mcp-server.mjs"), root, t.TempDir()}
	m := manager(t, Options{})
	m.Register("plain", value(t, map[string]any{"command": "node", "args": args}))
	m.Register("listed", value(t, map[string]any{"command": "node", "args": args, "env": map[string]string{"QA_FAKE_SECRET": "설정"}}))
	for name, want := range map[string]string{"plain": "(없음)", "listed": "설정"} {
		r, err := m.Call(short(t), name, "show_env", nil, nil)
		if err != nil || r.Text != "QA_FAKE_SECRET="+want {
			t.Errorf("%s: %q %v", name, r.Text, err)
		}
	}
}
