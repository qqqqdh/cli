package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/qqqqdh/ollacode/internal/egress"
)

func TestCrosscheckArgs(t *testing.T) {
	staged, pair, focus, err := crossArgs("--staged --with codex,agy 동시 저장 유실")
	if err != nil || !staged || !reflect.DeepEqual(pair, []string{"codex", "antigravity"}) || focus != "동시 저장 유실" {
		t.Fatal(staged, pair, focus, err)
	}
	if staged, pair, focus, err := crossArgs(""); err != nil || staged || pair != nil || focus != "" {
		t.Fatal(staged, pair, focus, err)
	}
	for _, bad := range []string{"--with codex,codex", "--with codex", "--with codex,ollama", "--fix", "--with codex,claude,agy"} {
		if _, _, _, err := crossArgs(bad); err == nil {
			t.Fatal("accepted " + bad)
		}
	}
}

func TestCrosscheckParseAndMatch(t *testing.T) {
	found, other := crossParse("- [high] b/src/a.go:10 · nil deref · call with nil\n* [중간] src\\b.go:5 - race · run -race\n- none\nOverall fine.\n")
	want := []crossFinding{{"높음", "src/a.go", "nil deref · call with nil", 10}, {"중간", "src/b.go", "race · run -race", 5}}
	if !reflect.DeepEqual(found, want) || !reflect.DeepEqual(other, []string{"Overall fine."}) {
		t.Fatalf("%+v %q", found, other)
	}
	a := []crossFinding{{path: "src/a.go", line: 10}, {path: "src/c.go", line: 1}, {path: "src/d.go", line: 10}}
	b := []crossFinding{{path: "SRC/a.go", line: 13}, {path: "src/b.go", line: 5}, {path: "src/d.go", line: 14}}
	both, onlyA, onlyB := crossMatch(a, b)
	if len(both) != 1 || both[0][1].line != 13 || len(onlyA) != 2 || len(onlyB) != 2 {
		t.Fatalf("%v %v %v", both, onlyA, onlyB)
	}
}

func crossRepo(t *testing.T, m *chat) {
	t.Helper()
	dir := m.media.dir
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatal(e, string(out))
		}
	}
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	git("config", "user.name", "test")
	git("config", "user.email", "test@example.invalid")
	git("config", "core.autocrlf", "false")
	write("store.go", "package store\n\nfunc Save() {}\n")
	git("add", "store.go")
	git("commit", "-qm", "base")
	write("store.go", "package store\n\nfunc Save() {\n\tgo write()\n}\n")
	write("secret.txt", "TOPSECRET")
}

func TestCrosscheckCommand(t *testing.T) {
	ask, installed := crossAsk, crossInstalled
	t.Cleanup(func() { crossAsk, crossInstalled = ask, installed })
	crossInstalled = func(p, _ string) bool { return p == "claude" || p == "codex" }
	var mu sync.Mutex
	prompts := map[string]string{}
	failCodex := false
	crossAsk = func(_ context.Context, _ *extensions, p, _, prompt string) (string, error) {
		mu.Lock()
		prompts[p] = prompt
		mu.Unlock()
		if p == "codex" {
			if failCodex {
				return "", errors.New("codex timeout")
			}
			return "- [medium] b/store.go:5 · unsynchronised write · go test -race\n- [low] store.go:1 · missing doc", nil
		}
		return "- [high] store.go:4 · goroutine loses errors · call Save twice\nLooks risky overall.", nil
	}
	m := nativeChat(t)
	if _, err := m.dispatch("/crosscheck"); err != nil {
		t.Fatal(err)
	}
	crossRepo(t, m)
	var title, body string
	m.send = func(msg tea.Msg) {
		v := msg.(nativeApproval)
		title, body = v.title, v.body
		v.answer <- approve
	}
	report := nativeRun(t, m, "/crosscheck 동시 저장")
	for _, s := range []string{"검토 · claude 완료 · 지적 1건", "검토 · codex 완료 · 지적 2건", "양쪽 발견 1건", "[높음/중간] store.go:4", "합의는 통과가 아닙니다", "codex만 발견 1건", "claude만 발견 0건", "형식 밖 의견 · claude 1줄"} {
		if !strings.Contains(report, s) {
			t.Fatalf("missing %q\n%s", s, report)
		}
	}
	if prompts["claude"] == "" || prompts["claude"] != prompts["codex"] || !strings.Contains(prompts["codex"], "go write()") || !strings.Contains(prompts["codex"], "Focus: 동시 저장") {
		t.Fatalf("different or incomplete prompts\n%q", prompts)
	}
	if strings.Contains(prompts["codex"], "TOPSECRET") || strings.Contains(body, "TOPSECRET") {
		t.Fatal("untracked file sent")
	}
	if !strings.Contains(title, "claude, codex") || !strings.Contains(body, "파일 1개") || !strings.Contains(body, "a/store.go b/store.go") {
		t.Fatalf("approval did not show the scope\n%s\n%s", title, body)
	}

	failCodex = true
	if got := nativeRun(t, m, "/crosscheck"); !strings.Contains(got, "codex 실패 · codex timeout") || !strings.Contains(got, "비교가 불완전") {
		t.Fatal(got)
	}

	clear(prompts)
	m.send = func(msg tea.Msg) { msg.(nativeApproval).answer <- reject }
	cmd, err := m.dispatch("/crosscheck")
	if err != nil {
		t.Fatal(err)
	}
	if r := cmd().(nativeResult); !errors.Is(r.err, context.Canceled) || len(prompts) != 0 {
		t.Fatal("sent without approval", r.err, len(prompts))
	}
	m.Update(nativeResult{title: "/crosscheck", err: context.Canceled})

	crossInstalled = func(p, _ string) bool { return p == "codex" }
	if _, err := m.dispatch("/crosscheck"); err == nil {
		t.Fatal("ran with one provider")
	}
	if _, err := m.dispatch("/crosscheck --with codex,claude"); err != nil {
		t.Fatal(err)
	}
}

// Issue 64 review cases (QA/results/go-skills/20261230-1301) and neighbours.
func TestCrosscheckSensitive(t *testing.T) {
	for _, c := range []struct {
		path, body string
		want       bool
	}{
		{"config.json", "+ {}", true},
		{".env.local", "+ ENV=qa", true},
		{"src/main.go", "+ const apiKey = \"QA_ONLY_12345\"", true},
		{"config/production.yaml", "+ endpoint: demo.invalid", true},
		{"deploy/settings/app.toml", "+ x = 1", true},
		{"application.yml", "+ example: demo", true},
		{"src/main/resources/application-prod.properties", "+ a=b", true},
		{"src/sample.go", "+ const header = \"Authorization: Bearer DEMO_ONLY_FOR_QA\"", true},
		{"src/client.go", "-\treq.Header.Set(\"Authorization\", \"Bearer \" + tok)", false},
		{"src/client.go", " h := \"bearer abcdefghijklmnopqrstuvwxyz0123\"", true},
		{"api_token.txt", "+ x", true},
		{"secrets.json", "+ {}", true},
		{"src/tokenizer.go", "+ func Split() {}", false},
		{"src/lexer.go", "+ // example", false},
		{"docs/configuring.md", "+ how to configure", false},
		{"src/conf/reader.go", "+ package conf", false},
	} {
		reason := crossSensitive(crossFile{path: c.path, section: c.body})
		if (reason != "") != c.want {
			t.Errorf("%s %q: got %q", c.path, c.body, reason)
		}
	}
}

// Issues 62-65: only what the approval shows may leave the machine.
func TestCrosscheckScope(t *testing.T) {
	ask, installed := crossAsk, crossInstalled
	t.Cleanup(func() { crossAsk, crossInstalled = ask, installed })
	crossInstalled = func(string, string) bool { return true }
	var mu sync.Mutex
	var prompts []string
	crossAsk = func(_ context.Context, _ *extensions, _, _, prompt string) (string, error) {
		mu.Lock()
		prompts = append(prompts, prompt)
		mu.Unlock()
		return "- none", nil
	}
	type approval struct{ title, body string }
	run := func(t *testing.T, m *chat, args string, answers ...decision) ([]approval, string) {
		t.Helper()
		prompts = nil
		var seen []approval
		m.send = func(msg tea.Msg) {
			v := msg.(nativeApproval)
			seen = append(seen, approval{v.title, v.body})
			answer := approve
			if len(answers) > 0 {
				answer, answers = answers[0], answers[1:]
			}
			v.answer <- answer
		}
		return seen, nativeRun(t, m, "/crosscheck --with codex,claude "+args)
	}
	git := func(t *testing.T, m *chat, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = m.media.dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
	write := func(t *testing.T, m *chat, name, s string) {
		t.Helper()
		path := filepath.Join(m.media.dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("62 untracked names stay local", func(t *testing.T) {
		m := nativeChat(t)
		crossRepo(t, m)
		seen, _ := run(t, m, "")
		if len(prompts) != 2 || len(seen) != 1 || strings.Contains(prompts[0], "secret.txt") || strings.Contains(seen[0].body, "secret.txt") || strings.Contains(prompts[0], "미추적") {
			t.Fatalf("%d %d\n%s", len(prompts), len(seen), prompts)
		}
	})
	t.Run("63 focus is in the approval", func(t *testing.T) {
		m := nativeChat(t)
		crossRepo(t, m)
		seen, _ := run(t, m, "QA_FOCUS_ONLY")
		if !strings.Contains(prompts[0], "QA_FOCUS_ONLY") || !strings.Contains(seen[0].body, "검토 초점(함께 전송) · QA_FOCUS_ONLY") || !strings.Contains(seen[0].body, prompts[0]) {
			t.Fatal("approval does not show the sent text")
		}
	})
	t.Run("64 config needs its own consent", func(t *testing.T) {
		m := nativeChat(t)
		crossRepo(t, m)
		write(t, m, "config.json", "{\"token\":\"QA_CONFIG_ONLY\"}\n")
		git(t, m, "add", "config.json", "store.go")
		seen, report := run(t, m, "--staged", reject)
		if len(seen) != 2 || !strings.Contains(seen[0].title, "민감할 수 있는 파일 1개") || !strings.Contains(seen[0].body, "config.json · 설정 파일") {
			t.Fatalf("%+v", seen)
		}
		if len(prompts) != 2 || strings.Contains(prompts[0], "QA_CONFIG_ONLY") || strings.Contains(seen[1].body, "QA_CONFIG_ONLY") || !strings.Contains(report, "제외한 파일 1개") {
			t.Fatalf("config sent after refusal\n%s", report)
		}
		seen, _ = run(t, m, "--staged")
		if len(seen) != 2 || !strings.Contains(prompts[0], "QA_CONFIG_ONLY") || !strings.Contains(seen[1].body, "QA_CONFIG_ONLY") {
			t.Fatal("config not included after consent")
		}
	})
	t.Run("64 credential in code and nothing left", func(t *testing.T) {
		m := nativeChat(t)
		crossRepo(t, m)
		write(t, m, "store.go", "package store\n\nconst apiKey = \"abcd1234efgh5678\"\n\nfunc Save() {}\n")
		seen, report := run(t, m, "", reject)
		if len(seen) != 1 || !strings.Contains(seen[0].body, "store.go · 추가된 줄에 비밀값 후보") || len(prompts) != 0 || !strings.Contains(report, "보낼 변경이 없습니다") {
			t.Fatalf("%+v\n%s", seen, report)
		}
		write(t, m, "store.go", "package store\n\n// tokenize splits input. The password field is optional.\nfunc Save() {}\n")
		if seen, _ = run(t, m, ""); len(seen) != 1 || len(prompts) != 2 {
			t.Fatal("ordinary words treated as secrets", len(seen))
		}
	})
	// Issue 66: removed lines and unchanged context also reach the prompt.
	for _, tc := range []struct{ name, before, after, why string }{
		{"66 added", "", "const apiKey = \"QA_DEMO_123456\"\n", "추가된 줄"},
		{"66 removed", "const apiKey = \"QA_DEMO_123456\"\n", "", "삭제된 줄"},
		{"66 context", "const apiKey = \"QA_DEMO_123456\"\n", "const apiKey = \"QA_DEMO_123456\"\n", "변경 주변 줄"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := nativeChat(t)
			crossRepo(t, m)
			write(t, m, "store.go", "package store\n"+tc.before+"func Save() {}\n")
			git(t, m, "add", "store.go")
			write(t, m, "store.go", "package store\n"+tc.after+"func Save() { return }\n")
			seen, report := run(t, m, "", reject)
			if len(seen) != 1 || !strings.Contains(seen[0].body, "store.go · "+tc.why+"에 비밀값 후보") || len(prompts) != 0 || !strings.Contains(report, "보낼 변경이 없습니다") {
				t.Fatalf("%+v\n%s", seen, report)
			}
			if seen, _ = run(t, m, ""); len(seen) != 2 || len(prompts) != 2 || !strings.Contains(prompts[0], "QA_DEMO_123456") {
				t.Fatal("not included after separate consent", len(seen), len(prompts))
			}
		})
	}
	t.Run("65 Korean path with a space", func(t *testing.T) {
		m := nativeChat(t)
		crossRepo(t, m)
		write(t, m, "한글 폴더/login.go", "package login\n")
		git(t, m, "add", ".")
		git(t, m, "commit", "-qm", "login")
		write(t, m, "한글 폴더/login.go", "package login\n\nfunc Login() {}\n")
		files, err := crossDiff(t.Context(), m.media.dir, false)
		// store.go was committed with the new folder, so only login.go changed.
		if err != nil || len(files) != 1 || files[0].path != "한글 폴더/login.go" || !strings.Contains(files[0].section, "diff --git a/한글 폴더/login.go") {
			t.Fatalf("%v %+v", err, files)
		}
		report := crossReport("qa", 1, []string{"codex", "claude"}, [2]string{"- [high] b/한글 폴더/login.go:12 · check · test", "- none"}, [2]error{})
		if !strings.Contains(report, "[높음] 한글 폴더/login.go:12 · check · test · 한쪽만 찾은 높음, 우선 확인") || strings.Contains(report, "형식 밖") {
			t.Fatal(report)
		}
	})
}

func TestCrosscheckNoChangeAndPrivate(t *testing.T) {
	ask, installed := crossAsk, crossInstalled
	t.Cleanup(func() { crossAsk, crossInstalled = ask, installed; egress.Set(false, nil) })
	crossInstalled = func(string, string) bool { return true }
	asked := false
	crossAsk = func(context.Context, *extensions, string, string, string) (string, error) {
		asked = true
		return "", nil
	}
	m := nativeChat(t)
	crossRepo(t, m)
	cmd := exec.Command("git", "checkout", "--", "store.go")
	cmd.Dir = m.media.dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if got := nativeRun(t, m, "/crosscheck"); !strings.Contains(got, "변경이 없습니다") || asked {
		t.Fatal(got)
	}
	nativeRun(t, m, "/private strict")
	if _, err := m.dispatch("/crosscheck"); err == nil || !strings.Contains(err.Error(), "교차 검토") {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(previewCommands, func(c *command) bool { return c.name == "crosscheck" }) {
		t.Fatal("not registered")
	}
}
