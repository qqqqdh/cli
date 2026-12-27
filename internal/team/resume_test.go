package team

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/provider"
)

func TestTeamResumeFinalConflict(t *testing.T) {
	root, plan, opt := setupTeam(t)
	ctx := t.Context()
	plan["antigravity"] = Task{Task: "edit base", After: []string{"claude", "codex"}}
	opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
		if req.Access == provider.Read {
			return provider.Result{Text: "TEAM_APPROVED"}, nil
		}
		file := "base.txt"
		if name == "codex" {
			file = "note.txt"
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, file), []byte(name+"\n"), 0600)
	}
	first, err := Start(ctx, root, plan, opt)
	if err == nil || first == nil || first.Status() != "충돌 또는 통합 실패" || len(first.state.Remaining) != 1 {
		t.Fatal("expected final patch conflict", err)
	}
	r, release, err := Open(ctx, root, filepath.Base(first.Dir()), opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if r.Resume(ctx) == nil || r.Apply(ctx, nil) == nil {
		t.Fatal("accepted unresolved conflict")
	}
	put(t, r.path("merged"), "base.txt", "resolved\n")
	if _, err = git(ctx, r.path("merged"), "", "add", "base.txt"); err != nil {
		t.Fatal(err)
	}
	if err = r.Resume(ctx); err != nil || r.Status() != "적용 대기" {
		t.Fatal(r.Status(), err)
	}
	unchanged(t, root)
	if err = r.Apply(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root, "base.txt")); err != nil || strings.TrimSpace(string(b)) != "resolved" {
		t.Fatal("resolution lost", err)
	}
}

func TestTeamRestartReassignAndReview(t *testing.T) {
	root, p, opt := setupTeam(t)
	ctx := t.Context()
	opt.Models = map[string]Model{"claude": {Model: "alternative"}}
	var snapshots []Progress
	opt.Progress = func(v Progress) { snapshots = append(snapshots, v) }
	opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
		if name == "codex" {
			return provider.Result{}, errors.New("interrupted")
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, name+".txt"), []byte("done\n"), 0600)
	}
	first, err := Start(ctx, root, p, opt)
	if err == nil || first == nil || first.Status() != "중단" {
		t.Fatal(err)
	}
	id := filepath.Base(first.Dir())
	if len(snapshots) < 5 || snapshots[len(snapshots)-1].Status != "중단" {
		t.Fatal(snapshots)
	}
	// Simulate a process exit with a running worker in the last persisted snapshot.
	first.state.Workers["codex"].Ended = 0
	first.state.Workers["codex"].Error = ""
	if err := first.save("작업 중"); err != nil {
		t.Fatal(err)
	}
	edits, reviews := 0, 0
	opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
		if req.Access == provider.Read {
			reviews++
			return provider.Result{Text: "TEAM_APPROVED"}, nil
		}
		edits++
		if name != "claude" || req.Dir != first.path("codex") || req.Model != "alternative" || !strings.Contains(req.Prompt, "extra details") {
			return provider.Result{}, errors.New("wrong assignment")
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, "codex.txt"), []byte("recovered\n"), 0600)
	}
	r, release, err := Open(ctx, root, id, opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, unlock, err := Open(ctx, root, id, opt, nil); err == nil {
		unlock()
		t.Fatal("second writer")
	}
	if r.Reassign(ctx, "claude", "codex", "overwrite") == nil || r.Reassign(ctx, "codex", "../other", "wrong") == nil {
		t.Fatal("invalid assignment")
	}
	r.opt.Confirm = func(string, string) bool { return false }
	if !errors.Is(r.Reassign(ctx, "codex", "claude", "rejected"), context.Canceled) || edits != 0 {
		t.Fatal("denied edit")
	}
	r.opt.Confirm = opt.Confirm
	if err = r.Reassign(ctx, "codex", "claude", "extra details"); err != nil {
		t.Fatal(err)
	}
	if edits != 1 || reviews != 1 || r.Status() != "적용 대기" {
		t.Fatal(edits, reviews, r.Status())
	}
	release()
	unchanged(t, root)
	r, release2, err := Open(ctx, root, id, opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release2()
	if r.Apply(ctx, nil) == nil {
		t.Fatal("inherited approval")
	}
	if err = r.Resume(ctx); err != nil || reviews != 2 || edits != 1 {
		t.Fatal(err, edits, reviews)
	}
	release2()
	r, release3, err := Open(ctx, root, id, opt, r)
	if err != nil {
		t.Fatal(err)
	}
	defer release3()
	if err = r.Apply(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "codex.txt")); err != nil || string(data) != "recovered\n" {
		t.Fatal(err, string(data))
	}
}

func TestTeamResumeRefusesChangedPatch(t *testing.T) {
	root, p, opt := setupTeam(t)
	ctx := t.Context()
	opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
		if name == "codex" {
			return provider.Result{}, errors.New("stop")
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, name), []byte("ok\n"), 0600)
	}
	r, err := Start(ctx, root, p, opt)
	if err == nil || r == nil {
		t.Fatal(err)
	}
	put(t, r.Dir(), "claude.patch", "tampered")
	if _, release, err := Open(ctx, root, filepath.Base(r.Dir()), opt, nil); err == nil {
		release()
		t.Fatal("accepted changed patch")
	}
	unchanged(t, root)
}
