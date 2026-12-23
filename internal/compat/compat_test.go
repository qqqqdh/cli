// Package compat checks the Go storage packages against the JavaScript modules they
// replace. Both sides work on the same temporary home, which has a space and Korean
// letters in its path.
package compat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/session"
	"github.com/qqqqdh/ollacode/internal/skills"
)

type box struct {
	t    *testing.T
	home config.Home
	cwd  string
	env  []string
}

type op []any

func newBox(t *testing.T) *box {
	t.Helper()
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node가 없어 JS와 비교하지 못함")
	}
	dir := t.TempDir()
	b := &box{t: t, home: config.Home(filepath.Join(dir, "한글 사용자")), cwd: filepath.Join(dir, "프로젝트 A")}
	must(t, os.Mkdir(string(b.home), 0o755))
	must(t, os.Mkdir(b.cwd, 0o755))
	b.env = append(os.Environ(), "HOME="+string(b.home), "USERPROFILE="+string(b.home), "OLLAMA_HOST=", "NO_COLOR=1")
	return b
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (b *box) command(ctx context.Context, ops []op) *exec.Cmd {
	in, err := json.Marshal(ops)
	must(b.t, err)
	src, err := filepath.Abs("../../src")
	must(b.t, err)
	worker, err := filepath.Abs("testdata/worker.mjs")
	must(b.t, err)
	cmd := exec.CommandContext(ctx, "node", worker, src)
	cmd.Dir, cmd.Env, cmd.Stdin = b.cwd, b.env, bytes.NewReader(in)
	return cmd
}

// js runs the calls in one Node process and returns their results.
func (b *box) js(ops ...op) []*jscompat.Value {
	b.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := b.command(ctx, ops)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		b.t.Fatalf("node: %v\n%s", err, stderr.String())
	}
	v, err := jscompat.Parse(out)
	must(b.t, err)
	return v.Items()
}

// same compares two values as JSON, ignoring key order.
func same(t *testing.T, what string, got, want any) {
	t.Helper()
	norm := func(x any) (out any) {
		data, err := json.Marshal(x)
		must(t, err)
		must(t, json.Unmarshal(data, &out))
		return out
	}
	if g, w := norm(got), norm(want); !reflect.DeepEqual(g, w) {
		a, _ := json.Marshal(g)
		c, _ := json.Marshal(w)
		t.Errorf("%s\n GO %.1500s\n JS %.1500s", what, a, c)
	}
}

func object(t *testing.T, text string) *jscompat.Value {
	t.Helper()
	v, err := jscompat.Parse([]byte(text))
	must(t, err)
	return v
}

func docs(list []session.Session) []*jscompat.Value {
	out := []*jscompat.Value{}
	for _, s := range list {
		out = append(out, s.Doc)
	}
	return out
}

func conversation(t *testing.T, cwd, model, text string) session.Session {
	s := session.New(cwd, model)
	must(t, s.Doc.Set("messages", object(t, `[{"role":"system","content":"s"},{"role":"user","content":`+string(jscompat.NewString(text).Bytes())+`,"images":["a","b"]}]`)))
	must(t, s.Doc.Set("provider", "codex"))
	must(t, s.Doc.Set("checkpoint", object(t, `{"z":1.50,"end":2,"a":"<&\u2028>"}`)))
	return s
}

func TestVaultBothWays(t *testing.T) {
	b := newBox(t)
	// JS creates the key, Go reads it.
	sealed := b.js(op{"seal", "비밀 😀", "history:" + string(b.home)})[0].Text()
	v := session.NewVault(b.home)
	text, err := v.Unseal(sealed, "history:"+string(b.home))
	if err != nil || text != "비밀 😀" {
		t.Fatalf("%q %v", text, err)
	}
	if _, err := v.Unseal(sealed, "other"); err != session.ErrIntegrity {
		t.Fatal("scope must be checked", err)
	}
	// Go creates the key, JS reads it.
	other := *b
	other.home = config.Home(filepath.Join(filepath.Dir(b.cwd), "Go 먼저"))
	other.env = append(slices.Clone(b.env), "HOME="+string(other.home), "USERPROFILE="+string(other.home))
	sealed, err = session.NewVault(other.home).Seal("Go에서 저장", "x")
	must(t, err)
	if got := other.js(op{"unseal", sealed, "x"})[0].Text(); got != "Go에서 저장" {
		t.Fatal(got)
	}
}

func TestSessionRoundTrips(t *testing.T) {
	b := newBox(t)
	st := session.NewStore(b.home, session.NewVault(b.home))
	// Go → JS
	first := conversation(t, b.cwd, "m", "첫   요청\npassword=hunter2hunter2")
	must(t, st.Save(first))
	seen := b.js(op{"list"})[0]
	same(t, "JS reads a Go session", docs(st.List(b.cwd, 30)), seen)
	if len(seen.Items()) != 1 {
		t.Fatal("missing session")
	}
	doc := seen.Items()[0]
	if doc.Get("title").Text() != "첫 요청 password=[REDACTED]" || doc.Get("messages").Items()[0].Get("content").Text() != "첫   요청\npassword=[REDACTED]\n[이미지 2개]" {
		t.Fatalf("%s", doc.Bytes())
	}
	// JS → Go → JS, with a system message in front as the agent has it
	full := doc.Clone()
	must(t, full.Set("messages", jscompat.NewArray(append([]*jscompat.Value{object(t, `{"role":"system","content":"s"}`)},
		append(doc.Get("messages").Items(), object(t, `{"role":"assistant","content":"답"}`))...)...)))
	b.js(op{"save", full})
	got := st.List(b.cwd, 30)
	if len(got) != 1 || len(got[0].Messages()) != 2 {
		t.Fatalf("%v", got)
	}
	if string(got[0].Doc.Get("checkpoint").Bytes()) != string(b.js(op{"list"})[0].Items()[0].Get("checkpoint").Bytes()) {
		t.Fatal("unknown fields changed")
	}
	next := session.Session{Doc: got[0].Doc.Clone()}
	must(t, next.Doc.Set("messages", full.Get("messages")))
	must(t, st.Save(next))
	res := b.js(op{"list"}, op{"markdown", full.Get("messages")})
	same(t, "JS reads the third save", docs(st.List(b.cwd, 30)), res[0])
	if res[1].Text() != session.Markdown(full.Get("messages").Items()) {
		t.Fatal("export differs")
	}
}

func TestQA07RetentionAndSecrets(t *testing.T) {
	b := newBox(t)
	st := session.NewStore(b.home, session.NewVault(b.home))
	secret := "Qa" + "Passw0rd"
	for i := range 35 {
		s := conversation(t, b.cwd, "qa", fmt.Sprintf("세션 %d DATABASE_URL=postgres://admin:%s@db/prod", i, secret))
		must(t, st.Save(s))
	}
	entries, err := os.ReadDir(b.home.Sessions())
	must(t, err)
	live := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		live++
		data, err := os.ReadFile(filepath.Join(b.home.Sessions(), e.Name()))
		must(t, err)
		if !strings.HasPrefix(string(data), "olla1.") || strings.Contains(string(data), secret) {
			t.Fatal("not sealed", e.Name())
		}
	}
	res := b.js(op{"list"}, op{"archived"})
	if live != 30 || len(st.List(b.cwd, 100)) != 30 || len(st.Archived(b.cwd)) != 5 {
		t.Fatal(live, len(st.Archived(b.cwd)))
	}
	same(t, "archived", docs(st.Archived(b.cwd)), res[1])
	if strings.Contains(string(res[0].Bytes()), secret) {
		t.Fatal("secret stored")
	}
	if runtime.GOOS == "windows" {
		out, err := exec.Command("icacls", filepath.Join(b.home.Sessions(), entries[0].Name())).Output()
		if must(t, err); strings.Count(string(out), ":(") != 2 {
			t.Fatalf("access is not limited to the user and SYSTEM: %s", out)
		}
	}
}

func TestHistoryBothWays(t *testing.T) {
	b := newBox(t)
	key := "sk" + "-" + strings.Repeat("a1", 12)
	b.js(op{"remember", []string{"첫 줄", "여러\n줄 \"인용\"", "첫 줄"}})
	h, err := session.OpenHistory(b.home, session.NewVault(b.home), b.cwd)
	must(t, err)
	same(t, "history from JS", h.Items, []string{"여러\n줄 \"인용\"", "첫 줄"})
	must(t, h.Add("키 "+key))
	if h.Items[2] != "키 "+key {
		t.Fatal("the running session keeps the original text")
	}
	same(t, "history from Go", []string{"여러\n줄 \"인용\"", "첫 줄", "키 [REDACTED]"}, b.js(op{"history"})[0])
}

func TestRecoveryBothWays(t *testing.T) {
	b := newBox(t)
	r, err := session.NewRecovery(b.home, session.NewVault(b.home), b.cwd)
	must(t, err)
	// A JS process that is still running owns its record; after a kill it is recoverable.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := b.command(ctx, []op{{"pend", "진행 중", []string{"다음"}, false}})
	cmd.Env = append(slices.Clone(cmd.Env), "HOLD=1")
	out, err := cmd.StdoutPipe()
	must(t, err)
	must(t, cmd.Start())
	line, err := bufio.NewReader(out).ReadString('\n')
	must(t, err)
	if list, err := r.List(); err != nil || len(list) != 0 {
		t.Fatal("a live owner's record must stay hidden", list, err, line)
	}
	cancel()
	_ = cmd.Wait()
	list, err := r.List()
	if err != nil || len(list) != 1 || list[0].Request != "진행 중" || !slices.Equal(list[0].Items, []string{"다음"}) {
		t.Fatal(list, err)
	}
	must(t, r.Discard(list[0]))
	// Go → JS: hidden while this process runs, visible once closed.
	must(t, r.Save("Go 요청", []string{"예약"}, "go", false))
	if n := len(b.js(op{"recover"})[0].Items()); n != 0 {
		t.Fatal("JS took a live record", n)
	}
	must(t, r.Save("Go 요청", []string{"예약"}, "go", true))
	got := b.js(op{"recover"})[0].Items()
	if len(got) != 1 || got[0].Get("request").Text() != "Go 요청" || got[0].Get("session").Text() != "go" {
		t.Fatal(got)
	}
	must(t, r.Save("", nil, "go", false))
	if n := len(b.js(op{"recover"})[0].Items()); n != 0 {
		t.Fatal("record not removed")
	}
}

func TestMaskMatches(t *testing.T) {
	b := newBox(t)
	pieces := []string{"sk-", "ghp_", "github_pat_", "AKIA", "eyJ", "xoxb-", "Bearer ", "bearer\u00a0", "API_KEY", "x-api-key", "password", "Password", "\"", "'", ":", "=", " ", "\n", ".", "-", "_", "token",
		"access_token", "client_secret", "https://", "user:pw@", "@", "/", ",", ";", "{", "}", "abc", "ABCDEF123456", "0123456789abcdef", "한글", "😀", "😀😀", "ſk-", "toKen", "\u3000", "\ufeff",
		"-----BEGIN ", "-----END ", "RSA ", "PRIVATE KEY", "-----", "private key", "QQQQQQQQQQQQQQQQQQQQ"}
	rng := rand.New(rand.NewPCG(2, 22))
	texts := []string{"", "-----BEGIN RSA PRIVATE KEY-----\nabc\n-----END RSA PRIVATE KEY----- 뒤", "-----BEGIN PRIVATE KEY-----\nabc"}
	for range 20000 {
		var s strings.Builder
		for range 1 + rng.IntN(9) {
			s.WriteString(pieces[rng.IntN(len(pieces))])
		}
		texts = append(texts, s.String())
	}
	bad, changed := 0, 0
	for i, want := range b.js(op{"mask", texts})[0].Items() {
		got := session.Mask(texts[i])
		if got != texts[i] {
			changed++
		}
		if got != want.Text() {
			if bad++; bad <= 5 {
				t.Errorf("%q\n GO %q\n JS %q", texts[i], got, want.Text())
			}
		}
	}
	if changed < 1000 {
		t.Error("the samples hardly mask anything:", changed)
	}
	t.Logf("%d개 중 마스킹 %d, 차이 %d", len(texts), changed, bad)
}

func TestTextHelpersMatch(t *testing.T) {
	b := newBox(t)
	lines := []string{"  a \u00a0 b\ufeff", strings.Repeat("가나", 15), strings.Repeat("😀", 9) + "ab", "\u0085x\u0085", "정확히 스무 글자가 되는 문장 입니다"}
	cases := []string{"C:\\Users\\İSTANBUL", "ΟΔΟΣ ΟΔΟΣ.", "ÀÉ", "Kelvin K", "ẞ"}
	numbers := [][2]any{{1.25, 1}, {1.05, 1}, {1.15, 1}, {0.0078125, 6}, {0.0, 1}, {12.3456789, 6}, {99.95, 1}}
	res := b.js(op{"oneLine", lines}, op{"lower", cases}, op{"fixed", numbers})
	for i, s := range lines {
		if got := jscompat.OneLine(s, 20); got != res[0].Items()[i].Text() {
			t.Errorf("oneLine %q: %q, JS %q", s, got, res[0].Items()[i].Text())
		}
	}
	for i, s := range cases {
		if got := jscompat.Lower(s); got != res[1].Items()[i].Text() {
			t.Errorf("lower %q: %q, JS %q", s, got, res[1].Items()[i].Text())
		}
	}
	for i, n := range numbers {
		if got := jscompat.Fixed(n[0].(float64), n[1].(int)); got != res[2].Items()[i].Text() {
			t.Errorf("fixed %v: %s, JS %s", n, got, res[2].Items()[i].Text())
		}
	}
}

func link(t *testing.T, target, name string) {
	if runtime.GOOS == "windows" { // junctions need no privilege
		must(t, exec.Command("cmd", "/c", "mklink", "/J", name, target).Run())
		return
	}
	must(t, os.Symlink(target, name))
}

func TestProjectKeysMatch(t *testing.T) {
	b := newBox(t)
	parent := filepath.Dir(b.cwd)
	must(t, os.MkdirAll(filepath.Join(b.cwd, "하위", "Deep"), 0o755))
	link(t, b.cwd, filepath.Join(parent, "연결"))
	link(t, filepath.Join(parent, "연결", "하위"), filepath.Join(parent, "두번"))
	dirs := []string{b.cwd, b.cwd + string(filepath.Separator), filepath.Join(parent, "연결"), filepath.Join(parent, "두번", "Deep"), filepath.VolumeName(parent) + string(filepath.Separator)}
	if runtime.GOOS == "windows" {
		dirs = append(dirs, strings.ToUpper(b.cwd), strings.ReplaceAll(b.cwd, `\`, "/"), strings.ToLower(b.cwd[:1])+b.cwd[1:])
	}
	var ops []op
	for _, d := range dirs {
		ops = append(ops, op{"storage", d, "trust"}, op{"storage", d, "teams"})
	}
	for i, want := range b.js(ops...) {
		got, err := b.home.Storage(dirs[i/2], []string{"trust", "teams"}[i%2])
		if err != nil || got != want.Text() {
			t.Errorf("%s: %s %v, JS %s", dirs[i/2], got, err, want.Text())
		}
	}
}

func TestConfigMatches(t *testing.T) {
	b := newBox(t)
	load := func(what string) {
		t.Helper()
		want := b.js(op{"config"})[0].Text()
		got, err := b.home.Load(b.cwd, true)
		must(t, err)
		if string(got.Config.Bytes()) != want { // includes the key order
			t.Errorf("%s\n GO %s\n JS %s", what, got.Config.Bytes(), want)
		}
	}
	must(t, os.MkdirAll(filepath.Join(b.cwd, ".ollacode"), 0o755))
	load("created by JS")
	created, err := os.ReadFile(b.home.UserConfig())
	must(t, err)
	if string(created) != string(config.Defaults().Indented()) {
		t.Error("first settings file differs")
	}
	must(t, os.WriteFile(b.home.UserConfig(), []byte("\uFEFF"+`{"z":1,"model":"u","ollamaHost":"0.0.0.0:1//","mcpServers":{"rea":null,"new":{"command":"x"}},"providerModels":{"codex":"a"}}`), 0o600))
	must(t, os.WriteFile(config.ProjectConfig(b.cwd), []byte(`{"permissionMode":"auto","restricted":false,"model":"p","providerModels":{"claude":"b"},"mcpServers":{"duo":null}}`), 0o600))
	load("untrusted project")
	_, err = b.home.Trust(b.cwd, "allow")
	must(t, err)
	load("trusted by Go")
	if c, _ := b.home.Load(b.cwd, false); c.Config.Get("permissionMode").Text() != "ask" || c.Config.Get("model").Text() != "p" {
		t.Error("project settings")
	}
	b.js(op{"trust", "revoke"})
	if b.home.Trusted(b.cwd) {
		t.Error("revoked by JS")
	}
	status, err := b.home.Trust(b.cwd, "status")
	must(t, err)
	want := b.js(op{"trust", "status"}, op{"trust", "allow"})
	if status != want[0].Text() || !b.home.Trusted(b.cwd) {
		t.Error("trust status")
	}
	must(t, b.home.SaveModelChoice("codex", "gpt", "high"))
	goFile, err := os.ReadFile(b.home.UserConfig())
	must(t, err)
	b.js(op{"choose", "codex", "gpt", "high"})
	jsFile, err := os.ReadFile(b.home.UserConfig())
	must(t, err)
	if string(goFile) != string(jsFile) {
		t.Errorf("saved settings\n GO %s\n JS %s", goFile, jsFile)
	}
}

func TestProfilesMatch(t *testing.T) {
	b := newBox(t)
	cfg := func() *jscompat.Value {
		return object(t, `{"providerModels":{"claude":"c","codex":"x","other":null},"providerEfforts":{"codex":"high"},"teamRoles":{"claude":"검토"},"modelWindows":{"c":4096}}`)
	}
	text, err := b.home.SaveProfile(b.cwd, cfg(), 5000)
	must(t, err)
	empty := object(t, `{"providerEfforts":{"claude":"low"}}`)
	res := b.js(op{"profile", empty, "load"}, op{"profile", cfg(), "save"})
	target := empty.Clone()
	got, budget, err := b.home.LoadProfile(b.cwd, target, 0)
	must(t, err)
	if got != text || text != res[0].Items()[0].Text() || text != res[1].Items()[0].Text() || budget != 5000 {
		t.Errorf("GO %s\nJS %s", got, res[1].Bytes())
	}
	same(t, "loaded profile", target, res[0].Items()[1])
}

// A profile written by hand or by an older version: a rejected one changes neither
// the settings nor the budget, on both sides.
func TestProfileLoadEdgesMatch(t *testing.T) {
	b := newBox(t)
	file, err := b.home.Storage(b.cwd, "profiles")
	must(t, err)
	file += ".json"
	texts := []string{
		`{"models":{"claude":{"model":"c","effort":"high"},"codex":"x"},"budget":0}`,
		`{"models":{},"roles":{"codex":"한글 역할"}}`,
		`{"models":{"antigravity":"a"},"budget":"off","windows":{"a":2048}}`,
		`{"models":{"codex":{"effort":"low"}},"budget":5}`,
		`{"models":{"claude":"c"},"budget":"x"}`,
		`{"models":{"claude":"c"},"budget":-1}`,
		`{"models":{"claude":"c"},"budget":1.5}`,
		`{"models":{"claude":3}}`,
		`{"budget":1}`,
		`{"models":`,
	}
	cfg := `{"providerModels":{"claude":"old","other":"keep"},"providerEfforts":{"codex":"high"},"teamRoles":{"claude":"검토"},"modelWindows":{"old":4096}}`
	// The first three load; the rest are rejected.
	const loads = 3
	loaded := 0
	for i, text := range texts {
		want := b.js(op{"loadText", text, object(t, cfg), 7})[0]
		must(t, os.WriteFile(file, []byte(text), 0o600))
		got := object(t, cfg)
		shown, budget, err := b.home.LoadProfile(b.cwd, got, 7)
		if ok := want.Get("ok").Truthy(); ok != (i < loads) {
			t.Errorf("%s: JS ok=%v, want %v", text, ok, i < loads)
		}
		if (err == nil) != want.Get("ok").Truthy() || budget != jsBudget(want) {
			t.Errorf("%s: GO %v %d, JS %s", text, err, budget, want.Bytes())
			continue
		}
		same(t, text, got, want.Get("cfg"))
		if err == nil {
			loaded++
		}
		if err == nil && shown != want.Get("text").Text() {
			t.Errorf("%s: shown\n GO %s\n JS %s", text, shown, want.Get("text").Text())
		}
	}
	if loaded != loads {
		t.Errorf("loaded %d profiles, want %d", loaded, loads)
	}
}

func TestUsageMatches(t *testing.T) {
	b := newBox(t)
	b.js(op{"track", "JS 작업", []any{[]any{"claude", "a", map[string]int{"input_tokens": 2000, "cache_read_input_tokens": 3, "output_tokens": 1}}, []any{"antigravity", "b", map[string]int{}}}})
	n := func(x float64) *float64 { return &x }
	_, err := b.home.Track(context.Background(), b.cwd, "Go 작업", 0, nil, func(ctx context.Context) error {
		m := config.MeterFrom(ctx)
		m.Add(config.Call{Provider: "claude", Model: "a", Input: n(1000000), Output: n(20), Cached: n(500)})
		m.Add(config.Call{Provider: "codex", Input: n(7), Output: n(8)})
		return config.ErrStopped
	})
	if err != config.ErrStopped {
		t.Fatal(err)
	}
	_, err = b.home.Track(context.Background(), b.cwd, "빈 작업", 0, nil, func(context.Context) error { return nil })
	must(t, err)
	must(t, config.Update(b.home.UserConfig(), func(c *jscompat.Value) error {
		return c.Set("pricesUSD", object(t, `{"claude":{"input":3,"output":15,"cached":0.3},"codex":{"input":"x","output":1}}`))
	}))
	args := []string{"1", "2", "10", "all", "cost", "audit"}
	var ops []op
	for _, a := range args {
		ops = append(ops, op{"usage", a})
	}
	for i, want := range b.js(ops...) {
		got, err := b.home.Usage(b.cwd, args[i])
		if err != nil || got != want.Text() {
			t.Errorf("usage %s %v\n GO %s\n JS %s", args[i], err, got, want.Text())
		}
	}
}

func TestCheckpointBothWays(t *testing.T) {
	b := newBox(t)
	must(t, os.MkdirAll(filepath.Join(b.cwd, "한글 폴더"), 0o755))
	for name, text := range map[string]string{".gitignore": "ignored", "ignored": "x", "한글 폴더/a b.txt": "old\r\n"} {
		must(t, os.WriteFile(filepath.Join(b.cwd, name), []byte(text), 0o644))
	}
	must(t, exec.Command("git", "-C", b.cwd, "init", "-q").Run())
	goID, err := session.Checkpoint(b.home, b.cwd, "save")
	must(t, err)
	jsID := b.js(op{"checkpoint", "save"})[0].Text()
	must(t, os.WriteFile(filepath.Join(b.cwd, "한글 폴더/a b.txt"), []byte("new"), 0o644))
	res := b.js(op{"checkpoint", "restore " + goID}, op{"checkpoint", "list"})
	out, err := session.Checkpoint(b.home, b.cwd, "restore "+jsID)
	must(t, err)
	for _, dir := range []string{res[0].Text(), out} {
		data, err := os.ReadFile(filepath.Join(dir, "한글 폴더", "a b.txt"))
		if err != nil || string(data) != "old\r\n" {
			t.Errorf("%s: %q %v", dir, data, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "ignored")); err == nil {
			t.Error("ignored file copied")
		}
	}
	list, err := session.Checkpoint(b.home, b.cwd, "list")
	if err != nil || list != res[1].Text() || strings.Count(list, "\n") != 1 {
		t.Error(list, err)
	}
	if data, _ := os.ReadFile(filepath.Join(b.cwd, "한글 폴더/a b.txt")); string(data) != "new" {
		t.Error("restore touched the working file")
	}
	for _, bad := range []string{"restore ../x", "restore 1", "remove"} {
		if _, err := session.Checkpoint(b.home, b.cwd, bad); err == nil {
			t.Error("accepted", bad)
		}
	}
}

func TestSkillsMatch(t *testing.T) {
	b := newBox(t)
	write := func(dir, text string) {
		must(t, os.MkdirAll(dir, 0o755))
		must(t, os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(text), 0o644))
	}
	write(filepath.Join(b.home.Skills(), "commit"), "---\nname: commit\ndescription: >-\n  사용자 \"커밋해줘\"\n\n  둘째 줄\nargument-hint: '[메시지]'\n---\n내용 $ARGUMENTS 그리고 $ARGUMENTS\n")
	write(filepath.Join(string(b.home), ".claude", "skills", "묶음", "deep"), "\uFEFF---\r\ndescription: |\r\n  a\r\n  b\r\n---\r\n본문")
	write(filepath.Join(b.cwd, ".claude", "skills", "local"), "머리말 없음")
	external := []string{"~/.claude/skills", "~/.codex/skills"}
	// Node resolves the module's junction before deriving BUNDLED_SKILLS.
	repo, err := jscompat.Realpath("../..")
	must(t, err)
	queries := []string{"commit", "커밋 review", "코드 리뷰해줘 커밋해줘", "debug this", "/", "Deep"}
	texts := []string{"---\na: \"x\"\nb: 'y\"\nc:\n---\n", "---\r\nk: v\r\n---", "없음", "---\nx: >\n---\nz", "---\nk:  \u00a0v\u0085\n---\n"}
	for _, trusted := range []string{"revoke", "allow"} {
		res := b.js(op{"trust", trusted}, op{"skills", external}, op{"search", external, queries}, op{"suggest", external, queries}, op{"render", external, "commit", "$& 값"}, op{"frontmatter", texts})
		r := skills.New(skills.Options{Home: b.home, CWD: b.cwd, Bundled: filepath.Join(repo, "skills"), External: external})
		rows := [][]any{}
		for _, s := range r.List() {
			rows = append(rows, []any{s.Name, s.Description, s.ArgumentHint, s.Dir, s.Source, s.Core})
		}
		same(t, "skills "+trusted, rows, res[1])
		names := func(list []skills.Skill) []string {
			out := []string{}
			for _, s := range list {
				out = append(out, s.Name)
			}
			return out
		}
		var search, suggest [][]string
		for _, q := range queries {
			search, suggest = append(search, names(r.Search(q, 10))), append(suggest, names(r.Suggest(q, 2)))
		}
		same(t, "search", search, res[2])
		same(t, "suggest", suggest, res[3])
		s, _ := r.Get("/commit")
		text, err := r.Render(s, "$& 값")
		must(t, err)
		same(t, "render", text, res[4])
		var parsed [][]any
		for _, x := range texts {
			meta, body := skills.Frontmatter(x)
			parsed = append(parsed, []any{meta, body})
		}
		same(t, "frontmatter", parsed, res[5])
	}
}

func jsBudget(v *jscompat.Value) int64 {
	n, _ := v.Get("budget").Num()
	return int64(n)
}
