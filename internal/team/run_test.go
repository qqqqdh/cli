package team

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	// Avoid logging every Windows PATH candidate for each Git subprocess.
	if runtime.GOOS == "windows" {
		gitPath, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", filepath.Dir(gitPath)+";"+os.Getenv("PATH"))
	}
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
	r, release, err := Open(ctx, root, filepath.Base(r.Dir()), opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if err = r.Resume(ctx); err == nil || r.Status() != "검토 보류" {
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

func TestTeamRetryOnlySelectedWorker(t *testing.T) {
	root, p, opt := setupTeam(t)
	ctx := t.Context()
	first := true
	opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
		if req.Access == provider.Read {
			return provider.Result{Text: "TEAM_APPROVED"}, nil
		}
		if first && name != "claude" {
			return provider.Result{}, errors.New("offline")
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, name+".txt"), []byte(name+"\n"), 0600)
	}
	r, err := Start(ctx, root, p, opt)
	if err == nil || r == nil || r.Status() != "중단" {
		t.Fatal(err)
	}
	first = false
	if r.RetryWorker(ctx, "claude") == nil || r.RetryWorker(ctx, "../codex") == nil {
		t.Fatal("invalid retry")
	}
	r.opt.Confirm = func(string, string) bool { return false }
	if !errors.Is(r.RetryWorker(ctx, "codex"), context.Canceled) || len(r.state.Attempts) != 3 {
		t.Fatal("denied retry")
	}
	r.opt.Confirm = opt.Confirm
	if err := r.RetryWorker(ctx, "codex"); err != nil || r.Status() != "중단" || len(r.state.Attempts) != 4 || r.state.Attempts[3].Provider != "codex" {
		t.Fatal(err, r.Status(), len(r.state.Attempts))
	}
	if err := r.RetryWorker(ctx, "antigravity"); err != nil || r.Status() != "적용 대기" || len(r.state.Attempts) != 5 {
		t.Fatal(err, r.Status(), len(r.state.Attempts))
	}
	list, err := History(ctx, opt.Home, root, "")
	if err != nil || list != filepath.Base(r.Dir())+" · 적용 대기" {
		t.Fatal(list, err)
	}
	unchanged(t, root)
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
	r, release, err := Open(ctx, root, filepath.Base(r.Dir()), opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	unchanged(t, root)
	put(t, r.path("merged"), "base.txt", "resolved\n")
	if _, err = git(ctx, r.path("merged"), "", "add", "base.txt"); err != nil {
		t.Fatal(err)
	}
	if err = r.Resume(ctx); err != nil {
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
