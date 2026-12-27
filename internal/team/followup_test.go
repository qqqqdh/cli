package team

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/provider"
)

func TestTeamFollowupAndVerify(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("Node unavailable")
	}
	root, plan, opt := setupTeam(t)
	ctx := t.Context()
	repairs := 0
	opt.Launch = func(_ context.Context, name string, q provider.Request) (provider.Result, error) {
		if q.Access == provider.Read {
			if strings.HasPrefix(q.Prompt, "Read-only follow-up.") {
				if name != "claude" || filepath.Base(q.Dir) != "merged" || !strings.Contains(q.Prompt, "TEAM_OK") {
					return provider.Result{}, errors.New("wrong followup")
				}
				return provider.Result{Text: "reply token=secret123"}, nil
			}
			return provider.Result{Text: "TEAM_APPROVED"}, nil
		}
		if filepath.Base(q.Dir) == "merged" {
			if name != "codex" {
				return provider.Result{}, errors.New("wrong repair provider")
			}
			repairs++
			return provider.Result{}, os.WriteFile(filepath.Join(q.Dir, "result.txt"), []byte("ok"), 0600)
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(q.Dir, name+".txt"), []byte(name+"\n"), 0600)
	}
	r, err := Start(ctx, root, plan, opt)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Ask(ctx, "other", "test"); err == nil {
		t.Fatal("unsupported worker")
	}
	reply, err := r.Ask(ctx, "claude", "why?")
	if err != nil || !strings.Contains(reply, "reply") || strings.Contains(reply, "secret123") || r.Status() != "적용 대기" {
		t.Fatal(reply, err)
	}
	dir := r.path("merged")
	put(t, dir, "check.mjs", "process.exitCode=1\n")
	r.opt.Confirm = func(string, string) bool { return false }
	if _, err = r.Verify(ctx, "check.mjs", true); !errors.Is(err, context.Canceled) || r.Status() != "적용 대기" {
		t.Fatal(err)
	}
	r.opt.Confirm = opt.Confirm
	if _, lookupErr := exec.LookPath("docker"); errors.Is(lookupErr, exec.ErrNotFound) {
		_, err = r.Verify(ctx, "check.mjs", true)
		if err == nil || !strings.Contains(err.Error(), "Docker 실행 불가") || repairs != 0 || r.Status() != "검증 실패" || r.Apply(ctx, nil) == nil || r.Resume(ctx) == nil {
			t.Fatal("missing Docker must block repair, review and apply", err, repairs, r.Status())
		}
		unchanged(t, root)
	}
	if _, err = r.Verify(ctx, "check.mjs", false); err == nil || repairs != 2 || r.Apply(ctx, nil) == nil || r.Review(ctx) == nil {
		t.Fatal("failed checks bypassed", err, repairs)
	}
	put(t, dir, "check.mjs", "import fs from 'node:fs'; if(fs.readFileSync('result.txt','utf8')!=='ok')throw Error();\n")
	if _, err = r.Verify(ctx, "check.mjs", false); err != nil || r.Status() != "적용 대기" {
		t.Fatal(err, r.Status())
	}
	put(t, dir, "result.txt", "changed")
	if r.Review(ctx) == nil || r.Apply(ctx, nil) == nil {
		t.Fatal("accepted unverified tree")
	}
	unchanged(t, root)
}
