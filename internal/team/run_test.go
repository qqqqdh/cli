package team

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/provider"
)

func TestHunkSelectionMatchesJS(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node unavailable")
	}
	header := "diff --git a/x b/x\n--- a/x\n+++ b/x\n"
	a, b := "@@ -1 +1 @@\n-a\n+b\n", "@@ -22 +22 @@\n-c\n+d\n"
	file := header + a + b
	other := strings.ReplaceAll(file, "/x", "/y")
	diff := file + other
	choices := []string{diff, file, other, header + b, header + a + other, other + file, file + file, header + a + a, header + b + a, file + "+extra\n", ""}
	raw, _ := json.Marshal(choices)
	cmd := exec.Command("node", "--input-type=module", "-e", `import{approvedSubset}from'./src/hunks.js';const a=JSON.parse(process.argv[1]);console.log(JSON.stringify(a.map(x=>approvedSubset(a[0],x))))`, string(raw))
	cmd.Dir = "../.."
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatal(err, string(data))
	}
	var want []bool
	if err = json.Unmarshal(data, &want); err != nil {
		t.Fatal(err)
	}
	for i, s := range choices {
		if ApprovedSubset(diff, s) != want[i] {
			t.Errorf("case %d", i)
		}
	}
}

func setupTeam(t *testing.T) (string, Plan, Options) {
	t.Helper()
	root := t.TempDir()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	put(t, root, "base.txt", "base\n")
	for _, args := range [][]string{{"init", "-q"}, {"add", "base.txt"}, {"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "base"}} {
		if _, err := git(t.Context(), root, "", args...); err != nil {
			t.Fatal(err)
		}
	}
	p := Plan{}
	for _, n := range workers {
		p[n] = Task{Task: "edit " + n, After: []string{}}
	}
	return root, p, Options{Home: config.Home(home), Confirm: func(string, string) bool { return true }}
}

func unchanged(t *testing.T, root string) {
	t.Helper()
	if _, err := cleanBase(t.Context(), root, ""); err != nil {
		t.Fatal(err)
	}
}

func TestTeamRetryReviewAndApply(t *testing.T) {
	root, p, opt := setupTeam(t)
	var mu sync.Mutex
	counts := map[string]int{}
	ready := make(chan struct{})
	var cross int
	review := "needs review"
	opt.Launch = func(ctx context.Context, name string, req provider.Request) (provider.Result, error) {
		if req.Access == provider.Read {
			if filepath.Base(req.Dir) == "claude" && name == "codex" {
				cross++
				return provider.Result{Text: "looks good"}, nil
			}
			return provider.Result{Text: review}, nil
		}
		mu.Lock()
		counts[name]++
		fail := name == "codex" && counts[name] == 1
		if len(counts) == 3 && counts[name] == 1 {
			close(ready)
		}
		mu.Unlock()
		select {
		case <-ready:
		case <-time.After(10 * time.Second):
			return provider.Result{}, errors.New("workers did not overlap")
		}
		if fail {
			return provider.Result{}, errors.New("failed worker")
		}
		prompt := "TEAM_OK"
		if name == "claude" {
			prompt = "@codex check this\nTEAM_OK"
			outbox := ".ollacode-" + filepath.Base(filepath.Dir(req.Dir)) + ".outbox"
			if err := os.WriteFile(filepath.Join(req.Dir, outbox), []byte("@codex hello\n"), 0600); err != nil {
				return provider.Result{}, err
			}
		}
		return provider.Result{Text: prompt}, os.WriteFile(filepath.Join(req.Dir, name+".txt"), []byte(name+"\n"), 0600)
	}
	ctx := t.Context()
	r, err := Start(ctx, root, p, opt)
	if err == nil || r == nil || r.Status() != "중단" {
		t.Fatal(err)
	}
	unchanged(t, root)
	if err = r.Retry(ctx); err == nil || r.Status() != "검토 보류" {
		t.Fatal(r.Status(), err)
	}
	if counts["claude"] != 1 || counts["codex"] != 2 || counts["antigravity"] != 1 || cross != 1 {
		t.Fatal(counts, cross)
	}
	if len(r.state.Attempts) != 4 || len(r.state.Messages) != 1 || r.state.Messages[0] != "claude → codex hello" {
		t.Fatal(r.state.Messages)
	}
	if r.Apply(ctx, nil) == nil {
		t.Fatal("applied rejected review")
	}
	unchanged(t, root)
	for _, review = range []string{"NOT_TEAM_APPROVED", "Do not emit TEAM_APPROVED", "TEAM_APPROVED\nRejected"} {
		if err = r.Review(ctx); err == nil || r.Status() != "검토 보류" || r.Apply(ctx, nil) == nil {
			t.Fatalf("review %q: %s, %v", review, r.Status(), err)
		}
		unchanged(t, root)
	}
	review = "Checked all tasks.\r\nTEAM_APPROVED\r\n \r\n"
	if err = r.Review(ctx); err != nil || r.Status() != "적용 대기" {
		t.Fatal(r.Status(), err)
	}
	if r.Apply(ctx, func(s string) string { return s + "+extra\n" }) == nil {
		t.Fatal("edited bytes accepted")
	}
	r.opt.Confirm = func(string, string) bool { return false }
	if !errors.Is(r.Apply(ctx, nil), context.Canceled) {
		t.Fatal("denied approval")
	}
	unchanged(t, root)
	r.opt.Confirm = opt.Confirm
	put(t, r.path("merged"), "extra.txt", "changed\n")
	if r.Apply(ctx, nil) == nil {
		t.Fatal("changed tree accepted")
	}
	unchanged(t, root)
	if err = r.Review(ctx); err != nil {
		t.Fatal(err)
	}
	if err = r.Apply(ctx, func(s string) string { return parts(s, fileStart)[0] }); err != nil {
		t.Fatal(err)
	}
	files, err := git(ctx, root, "", "ls-files", "--others", "--exclude-standard")
	if err != nil || strings.TrimSpace(files) != "antigravity.txt" || r.Status() != "부분 적용" {
		t.Fatal(files, err)
	}
}

func TestTeamConflictAndFullApply(t *testing.T) {
	root, p, opt := setupTeam(t)
	opt.Launch = func(ctx context.Context, name string, req provider.Request) (provider.Result, error) {
		if req.Access == provider.Read {
			return provider.Result{Text: "TEAM_APPROVED"}, nil
		}
		file := "base.txt"
		if name == "antigravity" {
			file = "last.txt"
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, file), []byte(name+"\n"), 0600)
	}
	ctx := t.Context()
	r, err := Start(ctx, root, p, opt)
	if err == nil || r == nil || r.Status() != "충돌 또는 통합 실패" {
		t.Fatal(err)
	}
	if r.Finish(ctx) == nil {
		t.Fatal("unresolved conflict accepted")
	}
	unchanged(t, root)
	put(t, r.path("merged"), "base.txt", "resolved\n")
	if _, err = git(ctx, r.path("merged"), "", "add", "base.txt"); err != nil {
		t.Fatal(err)
	}
	if err = r.Finish(ctx); err != nil {
		t.Fatal(err)
	}
	if err = r.Apply(ctx, nil); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{"base.txt": "resolved", "last.txt": "antigravity"} {
		data, err := os.ReadFile(filepath.Join(root, file))
		if err != nil || strings.TrimSpace(string(data)) != want {
			t.Fatal(file, err)
		}
	}
	if !slices.Contains(r.state.History, "충돌 또는 통합 실패") || r.Status() != "적용 완료" {
		t.Fatal(r.state.History)
	}
}

func TestResumeStoppedTeam(t *testing.T) {
	root, p, opt := setupTeam(t)
	p["codex"] = Task{"second", []string{"claude"}}
	p["antigravity"] = Task{"last", []string{"codex"}}
	ctx := t.Context()
	var calls []string
	opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
		if req.Access == provider.Read {
			return provider.Result{Text: "TEAM_APPROVED"}, nil
		}
		calls = append(calls, name)
		if name == "codex" {
			id := filepath.Base(filepath.Dir(req.Dir))
			if _, err := Post(opt.Home, root, id, "claude", "same"); err != nil {
				return provider.Result{}, err
			}
			rows := "@claude once\n"
			if len(calls) == 3 {
				for i := range 60 {
					rows += fmt.Sprintf("@claude new-%d\n", i)
				}
			}
			if err := os.WriteFile(filepath.Join(req.Dir, ".ollacode-"+id+".outbox"), []byte(rows), 0600); err != nil {
				return provider.Result{}, err
			}
		}
		if len(calls) == 2 {
			return provider.Result{}, errors.New("stop")
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, name), []byte("new\n"), 0600)
	}
	r, err := Start(ctx, root, p, opt)
	if err == nil || r == nil || r.Status() != "중단" || strings.Join(calls, ",") != "claude,codex" {
		t.Fatal(err, calls)
	}
	dir := r.Dir()
	id := filepath.Base(dir)
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	state, patch := read("state.json"), read("claude.patch")
	if len(r.state.Messages) != 2 {
		t.Fatal(r.state.Messages)
	}
	r = nil
	reject := func(repo string) {
		t.Helper()
		before := read("state.json")
		if got, err := Resume(ctx, repo, id, opt); err == nil || got != nil || len(calls) != 2 || before != read("state.json") {
			t.Fatal(err, calls)
		}
		unchanged(t, root)
	}
	other := t.TempDir()
	if _, err := git(ctx, root, "", "clone", "-q", root, other); err != nil {
		t.Fatal(err)
	}
	reject(other)
	unchanged(t, other)
	for _, bad := range []string{"{", strings.Replace(state, "edit claude", "changed", 1), strings.Replace(state, "중단", "작업 중", 1), strings.Replace(state, "mailSeen", "missing", 1)} {
		put(t, dir, "state.json", bad)
		reject(root)
	}
	put(t, dir, "state.json", state)
	if read("claude.patch") != patch {
		t.Fatal("patch changed")
	}
	if err := os.Remove(filepath.Join(dir, "claude.patch")); err != nil {
		t.Fatal(err)
	}
	reject(root)
	put(t, dir, "claude.patch", patch+"bad")
	reject(root)
	put(t, dir, "claude.patch", patch)
	r, err = Resume(ctx, root, id, opt)
	if err != nil || r.Status() != "적용 대기" || strings.Join(calls, ",") != "claude,codex,codex,antigravity" || read("claude.patch") != patch {
		t.Fatal(err, calls)
	}
	inbox := read(filepath.Join("claude", ".ollacode-"+id+".inbox"))
	if len(r.state.Messages) != 60 || strings.Join(r.state.Messages, "\n")+"\n" != inbox ||
		strings.Count(inbox, "codex → claude once\n") != 1 || strings.Count(inbox, "user → claude same\n") != 2 ||
		!strings.HasSuffix(inbox, "codex → claude new-56\n") {
		t.Fatal(r.state.Messages, inbox)
	}
	unchanged(t, root)
}
