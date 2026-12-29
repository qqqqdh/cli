package duo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
	"github.com/qqqqdh/ollacode/internal/provider"
)

type row = []any

func TestMain(m *testing.M) {
	os.Unsetenv("OLLACODE_DUO_CHILD")
	os.Exit(m.Run())
}

// shards runs parts of a comparison at the same time, each with its own samples.
func shards(t *testing.T, n int, run func(t *testing.T, seed uint64)) {
	for i := range n {
		t.Run(strconv.Itoa(i), func(t *testing.T) { t.Parallel(); run(t, uint64(i)) })
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func js(t *testing.T, calls ...row) []*jscompat.Value {
	t.Helper()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node가 없어 JS와 비교하지 못함")
	}
	in, err := json.Marshal(calls)
	must(t, err)
	src, _ := filepath.Abs("../../src")
	home := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/worker.mjs", src)
	cmd.Stdin = bytes.NewReader(in)
	cmd.Env = append(os.Environ(), "HOME="+home, "USERPROFILE="+home, "OLLAMA_HOST=", "OLLACODE_DUO_CHILD=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, stderr.String())
	}
	v, err := jscompat.Parse(out)
	must(t, err)
	return v.Items()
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
	i := 0
	for i < min(len(a), len(b)) && a[i] == b[i] {
		i++
	}
	i = max(0, i-150)
	t.Errorf("%.1500s\n GO …%.700s\n JS …%.700s", what, a[i:], b[min(i, len(b)):])
	return false
}

func text(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func value(t *testing.T, v any) *jscompat.Value {
	t.Helper()
	out, err := jscompat.From(v)
	must(t, err)
	return out
}

// change writes files; nil removes one.
type change [2]any

func apply(t *testing.T, dir string, list []change) {
	t.Helper()
	for _, c := range list {
		file := filepath.Join(dir, c[0].(string))
		if c[1] == nil {
			_ = os.Remove(file)
			continue
		}
		must(t, errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(c[1].(string)), 0o600)))
	}
}

// tree returns every file below dir.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	must(t, filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		out[rel] = string(data)
		return err
	}))
	return out
}

func TestRolesMatch(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(32, 1))
	pick := func(s ...string) string { return s[r.IntN(len(s))] }
	role := func() string {
		return pick("codex", "claude", "ollama", "antigravity", "gpt") + pick("", "", "/m", "/team/coder:8b", "/", "/-x", "/한글", "/"+strings.Repeat("a", 190), "/"+strings.Repeat("a", 200))
	}
	var roles, commands, files []string
	var owned []row
	for range 1500 {
		roles = append(roles, role())
		s := pick("plan", "sprint", "plans", " plan", "", "PLAN") + pick(" ", "\n", "\u00a0 ", "")
		for range r.IntN(3) {
			s += pick("--architect", "--reviewer", "--reviewers", "--architect-x", "--architect한글") + pick(" ", "=", "\t", "") + role() + pick(" ", "\n")
		}
		commands = append(commands, s+pick("", "작업\n두 번째 줄 ", "--other x", "\u3000"))
		list := func() string {
			var parts []string
			for range r.IntN(4) {
				parts = append(parts, pick(`"a.txt"`, `"src/"`, `"src/a.go"`, `"../x"`, `"a//b"`, `"C:/x"`, `"a\\b"`, `"/"`, `""`, `1`, `"한글 파일"`))
			}
			return pick("[", "[", "[", "{") + strings.Join(parts, ",") + "]"
		}
		files = append(files, pick("", "DUO_FILES: 이전\n")+pick("", " ", "\t")+pick("DUO_FILES:", "DUO_FILES: ", "duo_files: ", "DUO_FILES")+
			pick(`{"architect":`+list()+`,"reviewer":`+list()+`}`, `{"architect":[],"reviewer":["a.txt"]}`, `null`)+pick("", "\r\nDUO_STATUS: OK", "  "))
		owned = append(owned, row{[]string{pick("a.txt", "src/", "SRC/", "Ä/"), pick("b", "src/a.go")}, pick("a.txt", "A.TXT", "src/a.go", `src\a.go`, "src", "srcs/a", "ä/x", "b/c")})
	}
	want := js(t, row{"roles", roles}, row{"commands", commands}, row{"files", files}, row{"owns", owned})
	good := 0
	for i := range roles {
		p, err := ParseRole(roles[i])
		got := row{row{p.Provider, p.Model}, text(err)}
		if err != nil {
			got[0] = nil
		}
		same(t, roles[i], got, want[0].Items()[i])
		name, input, err := ParseCommand(commands[i])
		got = row{row{name, input}, text(err)}
		if err != nil {
			got[0] = nil
		} else {
			good++
		}
		same(t, commands[i], got, want[1].Items()[i])
		lists, err := assignedFiles(files[i])
		got = row{lists, text(err)}
		if err != nil {
			got[0] = nil
		} else {
			good++
		}
		same(t, files[i], got, want[2].Items()[i])
		same(t, fmt.Sprint(owned[i]), owns(owned[i][0].([]string), owned[i][1].(string)), want[3].Items()[i])
		if t.Failed() {
			return
		}
	}
	if good < 200 {
		t.Error("the samples are rarely valid:", good)
	}
}

func TestSnapshotsMatch(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(32, 2))
	names := []string{"a.txt", "src/a.go", "src/deep/b.go", "node_modules/x", "src/node_modules/x", ".git/HEAD", ".duo-session.json", "src/.duo-session.json", ".env", "한글 파일.txt"}
	rounds := [][]change{}
	for range 60 {
		round := []change{}
		for range r.IntN(5) {
			c := change{names[r.IntN(len(names))], strconv.Itoa(r.IntN(3))} // the same size every time
			if r.IntN(4) == 0 {
				c[1] = nil
			}
			round = append(round, c)
		}
		rounds = append(rounds, round)
	}
	want := js(t, row{"snapshots", t.TempDir(), rounds})[0].Items()
	dir, changed := t.TempDir(), 0
	last, err := take(context.Background(), dir, nil)
	must(t, err)
	for i, round := range rounds {
		apply(t, dir, round)
		next, err := take(context.Background(), dir, last)
		must(t, err)
		got := changes(last, next)
		slices.Sort(got)
		changed += len(got)
		same(t, fmt.Sprint(i, round), got, want[i])
		last = next
	}
	if changed < 50 {
		t.Error("the samples rarely change:", changed)
	}
}

func TestSnapshotReusesOnlySettledFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	outside := t.TempDir()
	apply(t, outside, []change{{"secret.txt", "1"}})
	apply(t, dir, []change{{"a.txt", "1"}, {"b.txt", "1"}})
	link := filepath.Join(dir, "link")
	if err := os.Symlink(outside, link); err != nil {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, outside).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, out)
		}
	}
	old := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(filepath.Join(dir, "a.txt"), old, old))
	ctx := context.Background()
	first, err := take(ctx, dir, nil)
	must(t, err)
	if first["a.txt"].stable { // an old date was set, but the file itself is new
		t.Error("trusted a date that a program can set")
	}
	if _, ok := first["link/secret.txt"]; ok || !strings.HasPrefix(first["link"].digest, "link:") {
		t.Errorf("followed a link: %+v", first)
	}
	time.Sleep(3200 * time.Millisecond)
	second, err := take(ctx, dir, first)
	must(t, err)
	if !second["b.txt"].stable {
		t.Fatal("never settles")
	}
	marked := second["b.txt"]
	marked.digest = "reused"
	second["b.txt"] = marked
	third, err := take(ctx, dir, second)
	must(t, err)
	if third["b.txt"].digest != "reused" {
		t.Error("read an unchanged file again")
	}
	// The same size and date, but other content.
	info, err := os.Stat(filepath.Join(dir, "b.txt"))
	must(t, err)
	apply(t, dir, []change{{"b.txt", "2"}})
	must(t, os.Chtimes(filepath.Join(dir, "b.txt"), info.ModTime(), info.ModTime()))
	fourth, err := take(ctx, dir, third)
	must(t, err)
	if fourth["b.txt"].digest == "reused" {
		t.Error("missed a change that restored the date")
	}
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := take(stopped, dir, nil); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

type reply struct {
	status int
	body   string
}

// ollamaServer answers /go/3/api/chat and /js/3/api/chat from the same script.
func ollamaServer(t *testing.T, scripts [][]reply) (host string, sent func(who string, i int) []any) {
	var mu sync.Mutex
	got := map[string][]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		var body any
		_ = json.NewDecoder(q.Body).Decode(&body)
		part := strings.Split(q.URL.Path, "/")
		i, _ := strconv.Atoi(part[2])
		mu.Lock()
		key := part[1] + part[2]
		n := len(got[key])
		got[key] = append(got[key], body)
		mu.Unlock()
		if n >= len(scripts[i]) {
			w.WriteHeader(http.StatusTeapot)
			return
		}
		w.WriteHeader(scripts[i][n].status)
		io.WriteString(w, scripts[i][n].body)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func(who string, i int) []any {
		mu.Lock()
		defer mu.Unlock()
		return append([]any{}, got[who+strconv.Itoa(i)]...)
	}
}

func say(t *testing.T, answer any) reply {
	t.Helper()
	inner, err := json.Marshal(answer)
	must(t, err)
	outer, err := json.Marshal(map[string]any{"done": true, "message": map[string]any{"content": string(inner)}, "prompt_eval_count": 5, "eval_count": 2})
	must(t, err)
	return reply{200, string(outer)}
}

type localCase struct {
	Files     []change `json:"files"`
	Prompt    string   `json:"prompt"`
	Access    string   `json:"access"`
	Review    bool     `json:"review"`
	Role      string   `json:"role"`
	Assigned  []string `json:"assigned"`
	Want      bool     `json:"want"`
	Observed  []string `json:"observed"`
	Satisfied bool     `json:"satisfied"`
}

func TestLocalStagesMatch(t *testing.T) { shards(t, 4, localStages) }

func localStages(t *testing.T, seed uint64) {
	r := rand.New(rand.NewPCG(33, seed))
	names := []any{"a.txt", "b.txt", "src/a.go", "new/x/y.txt", "none.txt", ".", "src", "../out.txt", "/abs", ".git/config", "a.txt/b", "big.txt", "bin.dat", "latin.txt", "con.txt", "trail.", "a:b", `src\a.go`, "./a.txt", "", 7, nil, "한글.txt"}
	usual := names[:5]
	some := func(list []any) any { return list[r.IntN(len(list))] }
	odd := func() any {
		if r.IntN(12) == 0 {
			return some(names)
		}
		return some(usual)
	}
	small := []change{{"a.txt", "old\r\n"}, {"b.txt", "b 😀"}, {"src/a.go", "package a"}}
	large := []change{{"big.txt", strings.Repeat("x", 32769)}, {"bin.dat", "a\x00b"}, {"한글.txt", strings.Repeat("가", 9000)}, {"node_modules/m", "1"}, {".git/config", "1"}}
	var cases []localCase
	var scripts [][]reply
	for i := range 100 {
		c := localCase{Files: small, Prompt: "질문 <" + strconv.Itoa(i) + ">", Access: []string{"read", "edit", "edit", "edit"}[r.IntN(4)], Review: r.IntN(3) == 0, Role: []string{"architect", "reviewer"}[r.IntN(2)],
			Want: r.IntN(5) == 0, Observed: []string{}, Satisfied: r.IntN(2) == 0}
		if i%5 == 0 {
			c.Files = slices.Concat(small, large)
		}
		switch r.IntN(8) {
		case 0:
		case 1:
			c.Assigned = []string{}
		case 2:
			c.Assigned = []string{"src/", "a.txt"}
		default:
			c.Assigned = []string{"a.txt", "b.txt", "src/a.go", "new/x/y.txt", "none.txt"}
		}
		if c.Review {
			for range r.IntN(3) {
				if name, ok := odd().(string); ok {
					c.Observed = append(c.Observed, name)
				}
			}
			if r.IntN(20) == 0 {
				for k := range 33 {
					c.Observed = append(c.Observed, fmt.Sprint("gone", k))
				}
			}
		}
		var script []reply
		for turn := range 10 {
			if turn == 0 || r.IntN(6) == 0 {
				list := row{}
				if turn == 0 && r.IntN(4) > 0 {
					list = row{"a.txt", "b.txt", "src/a.go"}
				}
				for range 1 + r.IntN(4) {
					list = append(list, odd())
				}
				if r.IntN(30) == 0 {
					list = row{}
				}
				if i == 0 { // more than a stage may read
					list = slices.Repeat(row{"한글.txt"}, 8)
				}
				script = append(script, say(t, map[string]any{"status": "INSPECT", "report": "", "paths": list}))
				continue
			}
			answer := map[string]any{"status": []string{"OK", "OK", "APPROVED", "APPROVED", "BLOCKED", "ALREADY_SATISFIED", "CHANGES_REQUESTED", "?"}[r.IntN(8)], "report": []any{" 보고 ", "보고\nCHECK: 확인", "보고", "", nil}[max(0, r.IntN(40)-35)], "paths": row{}}
			if r.IntN(8) > 0 {
				answer["status"] = "OK"
				if c.Review && (c.Access == "read" || len(c.Assigned) == 0 || turn > 1) {
					answer["status"] = "APPROVED"
				}
			}
			if c.Access == "edit" && r.IntN(5) > 0 && (!c.Review || turn == 1) || r.IntN(30) == 0 {
				writes := row{}
				for range r.IntN(3) {
					writes = append(writes, map[string]any{"path": odd(), "content": []any{"새 내용", "old\r\n", "", "b 😀", strings.Repeat("가", 11000), nil}[r.IntN(18)%6]})
					if r.IntN(3) > 0 {
						writes[len(writes)-1].(map[string]any)["content"] = "내용 " + strconv.Itoa(r.IntN(9))
					}
				}
				answer["writes"] = writes
			}
			if c.Want {
				answer["architectFiles"] = []string{"a.txt"}
			}
			next := say(t, answer)
			switch r.IntN(40) {
			case 0:
				next = reply{500, "모델 오류"}
			case 1:
				next = reply{200, `{"done":false,"message":{"content":"{}"}}`}
			case 2:
				next.body = strings.Replace(next.body, `"done":true`, `"done":true,"done_reason":"length"`, 1)
			case 3:
				next = reply{200, `{"done":true,"message":{"content":"JSON 아님"}}`}
			case 4, 5, 6: // one answer on several lines
				var lines bytes.Buffer
				must(t, json.Indent(&lines, []byte(next.body), "", "  "))
				next.body = lines.String()
			}
			script = append(script, next)
		}
		cases, scripts = append(cases, c), append(scripts, script)
	}
	host, sent := ollamaServer(t, scripts)
	jsRoot, goRoot := t.TempDir(), t.TempDir()
	start := time.Now()
	want := js(t, row{"local", host, jsRoot, cases})[0].Items()
	middle := time.Now()
	done, edited := 0, 0
	for i, c := range cases {
		dir := filepath.Join(goRoot, strconv.Itoa(i))
		apply(t, dir, c.Files)
		cfg := value(t, map[string]any{"ollamaHost": host + "/go/" + strconv.Itoa(i), "numCtx": 4096, "keepAlive": "5m"})
		report, err := Local(context.Background(), cfg, Task{Prompt: c.Prompt, Dir: dir, Model: "m:1", Role: c.Role, Access: provider.Access(c.Access), Review: c.Review,
			Observed: c.Observed, AllowSatisfied: c.Satisfied, WantFiles: c.Want, Assigned: c.Assigned})
		got := row{report, text(err)}
		if err != nil {
			got[0] = nil
			if strings.Contains(err.Error(), "정해진 형식") || strings.Contains(err.Error(), "상위 폴더") { // JavaScript shows Node's message
				got[1] = want[i].Items()[1]
			}
		} else {
			done++
		}
		what := fmt.Sprintf("%d %+v", i, c)
		a, b := tree(t, dir), tree(t, filepath.Join(jsRoot, strconv.Itoa(i)))
		if !same(t, what, got, want[i]) || !same(t, "requests "+what, sent("go", i), sent("js", i)) || !same(t, "files "+what, a, b) {
			return
		}
		if len(a) != len(c.Files) || a["a.txt"] != "old\r\n" || a["b.txt"] != "b 😀" || a[filepath.Join("src", "a.go")] != "package a" {
			edited++
		}
	}
	if done < 25 || edited < 8 {
		t.Error("the samples rarely succeed:", done, edited)
	}
	t.Logf("단계 %d개 · 성공 %d · 파일 변경 %d · JS %s · Go %s", len(cases), done, edited, middle.Sub(start).Round(time.Millisecond), time.Since(middle).Round(time.Millisecond))
}

type step struct {
	Edits []change `json:"edits"`
	Text  string   `json:"text"`
	Fail  string   `json:"fail,omitempty"`
	Stop  string   `json:"stop,omitempty"` // the reason to stop the run after the edits
}

type runCase struct {
	Name   string         `json:"name"`
	Files  []change       `json:"files"`
	Input  map[string]any `json:"input"`
	Config map[string]any `json:"config"`
	Steps  []step         `json:"steps"`
}

func TestRunsMatch(t *testing.T) { shards(t, 3, runs) }

func runs(t *testing.T, seed uint64) {
	r := rand.New(rand.NewPCG(34, seed))
	pick := func(s ...string) string { return s[r.IntN(len(s))] }
	var cases []runCase
	for range 200 {
		c := runCase{Name: pick("duo_sprint", "duo_sprint", "duo_sprint", "duo_plan"), Files: []change{{"a.txt", "1"}, {"b.txt", "1"}, {"src/c.go", "1"}}, Input: map[string]any{"goal": "작업 요청 \"인용\""}, Config: map[string]any{}}
		for _, role := range []string{"architect", "reviewer"} {
			if r.IntN(3) > 0 {
				c.Input[role] = pick("codex", "claude/opus", "ollama/a:1", "ollama/b", "antigravity")
			}
		}
		switch r.IntN(40) {
		case 0:
			c.Input["goal"] = pick("", " \u3000", strings.Repeat("가", 24001))
		case 1:
			c.Input["cwd"] = "/x"
		case 2:
			c.Input["architect"] = nil
		case 3:
			c.Name = "duo_other"
		case 4:
			c.Config["duoStageTimeoutMs"] = []any{1000, 0, -1, 1.5, 3600001, "9"}[r.IntN(6)]
		}
		files := pick(`{"architect":["a.txt","src/"],"reviewer":["b.txt","new.txt"]}`, `{"architect":["a.txt","src/"],"reviewer":["b.txt","new.txt"]}`, `{"architect":["a.txt"],"reviewer":[]}`, `{}`)
		for k := range 5 {
			s := step{Edits: []change{}, Text: "보고 " + strconv.Itoa(k) + "\n"}
			if k == 1 {
				s.Text += "DUO_FILES: " + files + "\n"
			}
			if k == 2 || k == 3 {
				own := [][]string{{"a.txt", "src/c.go"}, {"b.txt", "new.txt"}}[k-2]
				for range r.IntN(3) {
					name := pick(own...)
					if r.IntN(12) == 0 {
						name = pick("a.txt", "b.txt", "src/c.go", "new.txt")
					}
					e := change{name, pick("1", "2", "3")}
					if r.IntN(6) == 0 {
						e[1] = nil
					}
					s.Edits = append(s.Edits, e)
				}
			}
			if k < 3 {
				s.Text += pick("DUO_STATUS: OK", "DUO_STATUS: OK", "DUO_STATUS: OK", "DUO_STATUS: OK", "**DUO_STATUS: ok**", "> - `DUO_STATUS:OK`  \n\n")
			} else {
				s.Text += pick("VERDICT: APPROVED", "VERDICT: APPROVED", "**Verdict:** approved", "CHECK: a.txt 확인\nVERDICT: ALREADY_SATISFIED", "VERDICT: ALREADY_SATISFIED")
			}
			switch r.IntN(60) {
			case 0:
				s.Fail = "login required"
			case 1:
				s.Text = "**DUO_BLOCKED**: 작업 불가\n" + s.Text
			case 2:
				s.Text = "- DUO_STATUS: BLOCKED"
			case 3:
				s.Text = pick("", "VERDICT: UNVERIFIED", "VERDICT: CHANGES_REQUESTED", "DUO_STATUS: OK 아님", "DUO_ſTATUS: OK")
			}
			c.Steps = append(c.Steps, s)
		}
		cases = append(cases, c)
	}
	jsRoot, goRoot := t.TempDir(), t.TempDir()
	want := js(t, row{"run", jsRoot, cases})[0].Items()
	outcomes := map[int]int{}
	for i, c := range cases {
		dir := filepath.Join(goRoot, strconv.Itoa(i))
		apply(t, dir, c.Files)
		calls, stages := row{}, row{}
		report, err := Run(context.Background(), c.Name, value(t, c.Input), Options{Dir: dir, Config: value(t, c.Config),
			Progress: func(s string, n int) error { stages = append(stages, row{s, n}); return nil },
			Run: func(_ context.Context, name string, k Task) (string, error) {
				s := c.Steps[len(calls)]
				var assigned any
				if k.Assigned != nil {
					assigned = k.Assigned
				}
				calls = append(calls, row{name, k.Prompt, k.Access, k.Model, k.Role, k.Review, append([]string{}, k.Observed...), k.AllowSatisfied, k.WantFiles, assigned, k.Timeout.Milliseconds(), k.Dir == dir})
				apply(t, dir, s.Edits)
				if s.Fail != "" {
					return "", errors.New(s.Fail)
				}
				return s.Text, nil
			}})
		got := row{report, text(err), calls, stages}
		if err != nil {
			got[0] = nil
		} else {
			outcomes[len(calls)]++
		}
		if !same(t, fmt.Sprintf("%d %+v", i, c), got, want[i]) {
			return
		}
	}
	if outcomes[2] < 12 || outcomes[4] < 6 || outcomes[5] < 10 {
		t.Error("the samples rarely succeed:", outcomes)
	}
	t.Logf("작업 %d개 · 성공한 작업의 단계 수 %v", len(cases), outcomes)
}

func TestCancelAndTimeLimit(t *testing.T) {
	goal := value(t, map[string]any{"goal": "작업"})
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	_, err := Run(ctx, "duo_plan", goal, Options{Dir: t.TempDir(), Run: func(context.Context, string, Task) (string, error) {
		calls++
		cancel()
		return "DUO_STATUS: OK", nil
	}})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Error(err, calls)
	}
	_, err = Run(context.Background(), "duo_plan", goal, Options{Dir: t.TempDir(), Config: value(t, map[string]any{"duoStageTimeoutMs": 50}), Run: func(ctx context.Context, _ string, _ Task) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}})
	if !errors.Is(err, errTimeout) || !strings.Contains(err.Error(), "설계 및 분담 (antigravity) 실패") {
		t.Error(err)
	}
	t.Setenv("OLLACODE_DUO_CHILD", "1")
	if _, err = Run(context.Background(), "duo_plan", goal, Options{}); err == nil || !strings.Contains(err.Error(), "중첩") {
		t.Error(err)
	}
}

// TestFailedCheckMentionsEdits checks the hint after a model may have edited files.
func TestFailedCheckMentionsEdits(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "work")
	apply(t, dir, []change{{"a.txt", "1"}})
	calls := 0
	_, err := Run(context.Background(), "duo_sprint", value(t, map[string]any{"goal": "작업"}), Options{Dir: dir, Run: func(context.Context, string, Task) (string, error) {
		if calls++; calls == 3 {
			must(t, os.RemoveAll(dir))
		}
		return "DUO_STATUS: OK", nil
	}})
	if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "부분 변경") || !strings.Contains(err.Error(), "담당 구현 (antigravity)") {
		t.Error(err)
	}
}

// TestLocalSprint runs a whole sprint with two local models and counts the usage.
func TestLocalSprint(t *testing.T) {
	a, b := []string{"a.txt"}, []string{"b.txt"}
	write := func(p, s string) []map[string]string { return []map[string]string{{"path": p, "content": s}} }
	host, sent := ollamaServer(t, [][]reply{{
		say(t, map[string]any{"status": "OK", "report": "분담", "architectFiles": a, "reviewerFiles": b}),
		say(t, map[string]any{"status": "OK", "report": "동의", "architectFiles": a, "reviewerFiles": b}),
		say(t, map[string]any{"status": "INSPECT", "paths": a}),
		say(t, map[string]any{"status": "OK", "report": "a 수정", "writes": write("a.txt", "alpha")}),
		say(t, map[string]any{"status": "OK", "report": "b 추가", "writes": write("b.txt", "bravo")}),
		say(t, map[string]any{"status": "APPROVED", "report": "확인"}),
		say(t, map[string]any{"status": "APPROVED", "report": "둘 다 확인"}),
	}})
	dir, home := t.TempDir(), config.Home(t.TempDir())
	apply(t, dir, []change{{"a.txt", "old"}})
	cfg := value(t, map[string]any{"ollamaHost": host + "/go/0", "numCtx": 4096})
	var report string
	task, err := home.Track(context.Background(), dir, "duo", 0, nil, func(ctx context.Context) (err error) {
		report, err = Run(ctx, "duo_sprint", value(t, map[string]any{"goal": "파일 두 개", "architect": "ollama/m:1", "reviewer": "ollama/m:2"}),
			Options{Dir: dir, Config: cfg, Run: Participants(&provider.Client{Home: home}, cfg)})
		return err
	})
	must(t, err)
	if got := tree(t, dir); got["a.txt"] != "alpha" || got["b.txt"] != "bravo" || len(got) != 2 {
		t.Error(got)
	}
	if !strings.Contains(report, "## 최종 교차 리뷰 · ollama/m:1") || len(sent("go", 0)) != 7 || len(task.Calls) != 7 || *task.Calls[6].Input != 5 {
		t.Error(report, len(task.Calls))
	}
}

// TestLinksStayOutside checks that a model cannot read or write through a link.
func TestLinksStayOutside(t *testing.T) {
	t.Parallel()
	dir, outside := t.TempDir(), t.TempDir()
	apply(t, outside, []change{{"secret.txt", "비밀"}})
	apply(t, dir, []change{{"src/a.txt", "안쪽"}})
	for name, target := range map[string]string{"link": outside, "inner": filepath.Join(dir, "src")} {
		if link := filepath.Join(dir, name); runtime.GOOS != "windows" {
			must(t, os.Symlink(target, link))
		} else if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil { // needs no special right
			t.Fatalf("%v %s", err, out)
		}
	}
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer root.Close()
	w := &workspace{dir, root, map[string]string{}, contextLimit}
	str := jscompat.NewString
	seen, failed := w.observe([]*jscompat.Value{str("."), str("link"), str("link/secret.txt")})
	if strings.Contains(seen, "비밀") || strings.Contains(seen, `"content":"link`) || !failed {
		t.Error(seen)
	}
	for _, name := range []string{"link", "inner"} {
		if _, err := w.inspect(str(name + "/a.txt")); err == nil || !strings.Contains(err.Error(), "링크") {
			t.Error("read through a link:", err)
		}
		if _, err := w.write(context.Background(), str(name+"/new.txt"), str("x")); err == nil || !strings.Contains(err.Error(), "링크") {
			t.Error("wrote through a link:", err)
		}
	}
	// The link check cannot see a folder that is replaced a moment later; os.Root can.
	if f, err := root.OpenFile(filepath.Join("link", "new.txt"), os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		f.Close()
		t.Error("os.Root left the workspace")
	}
	if len(tree(t, outside)) != 1 {
		t.Error("changed a file outside")
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := w.write(stopped, str("a.txt"), str("x")); !errors.Is(err, context.Canceled) || len(tree(t, outside)) != 1 {
		t.Error(err)
	}
}

// lateStop is stopped at its second check, which a write makes after closing its file, and runs then first.
type lateStop struct {
	context.Context
	checks int
	then   func()
}

func (c *lateStop) Err() error {
	if c.checks++; c.checks < 2 {
		return nil
	}
	c.then()
	return context.Canceled
}

// TestStoppedWriteKeepsOthersFiles checks that a stopped write removes only its own temporary file.
func TestStoppedWriteKeepsOthersFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	apply(t, dir, []change{{"old.txt", "이전"}})
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer root.Close()
	w := &workspace{dir, root, map[string]string{}, contextLimit}
	str := jscompat.NewString

	// Another worker puts its own file at the new path right after the write closes it.
	other := func() {
		must(t, os.WriteFile(filepath.Join(dir, "새 폴더", "new.txt"), []byte("다른 작업자"), 0o666))
	}
	_, err = w.write(&lateStop{Context: context.Background(), then: other}, str("새 폴더/new.txt"), str("모델"))
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "새 파일이 일부만 쓰인 채 남아 있을 수 있습니다: 새 폴더/new.txt") {
		t.Error(err)
	}

	_, err = w.inspect(str("old.txt"))
	must(t, err)
	_, err = w.write(&lateStop{Context: context.Background(), then: func() {}}, str("old.txt"), str("새 내용"))
	if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "남아 있을 수") {
		t.Error(err)
	}
	want := map[string]string{"old.txt": "이전", filepath.Join("새 폴더", "new.txt"): "다른 작업자"}
	if got := tree(t, dir); !reflect.DeepEqual(got, want) {
		t.Error(got)
	}
}
