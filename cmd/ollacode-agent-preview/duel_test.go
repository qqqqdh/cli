package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func initDuelRepo(t *testing.T, dir string) {
	t.Helper()
	run := func(args ...string) {
		t.Helper()
		if _, err := runGit(t.Context(), dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	run("init")
	run("config", "user.email", "test@example.invalid")
	run("config", "user.name", "Test")
	run("config", "core.autocrlf", "false")
	if err := os.WriteFile(filepath.Join(dir, "app.txt"), []byte("v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-m", "base")
}

func TestDuelCompareAndApply(t *testing.T) {
	m := nativeChat(t)
	initDuelRepo(t, m.media.dir)
	m.send = func(msg tea.Msg) {
		msg.(nativeApproval).answer <- approve
	}

	oldAsk, oldInst, oldVerify := duelAsk, duelInstalled, duelVerify
	t.Cleanup(func() { duelAsk, duelInstalled, duelVerify = oldAsk, oldInst, oldVerify })

	duelInstalled = func(p, _ string) bool { return p == "claude" || p == "codex" }
	duelAsk = func(_ context.Context, _ *extensions, p, wtDir, _ string) (string, error) {
		if p == "claude" {
			return "ok", os.WriteFile(filepath.Join(wtDir, "app.txt"), []byte("v1\nclaude-solution\n"), 0o600)
		}
		if err := os.WriteFile(filepath.Join(wtDir, "app.txt"), []byte("v1\ncodex-solution\n"), 0o600); err != nil {
			return "", err
		}
		return "ok", os.WriteFile(filepath.Join(wtDir, "go.mod"), []byte("module example.com/demo\n\ngo 1.24\n// extra dep\n"), 0o600)
	}
	duelVerify = func(_ context.Context, wtDir, cmdLine string) (bool, string, error) {
		raw, err := os.ReadFile(filepath.Join(wtDir, "app.txt"))
		if err != nil {
			return false, "", err
		}
		if strings.Contains(string(raw), "claude-solution") {
			return true, "PASS " + cmdLine, nil
		}
		return false, "FAIL token=secret-12345678", nil
	}

	got := nativeRun(t, m, `/duel --with claude,codex --verify "go test ./..." 기능 추가`)
	for _, want := range []string{
		"독립 구현 비교",
		"[claude]", "파일 1개 (+1 / -0)", "의존성 변경 · 없음", "검증 · 통과",
		"[codex]", "파일 2개 (+2 / -0)", "의존성 변경 · go.mod", "검증 · 실패", "[REDACTED]",
		"/duel apply claude 또는 codex",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "secret-12345678") {
		t.Fatalf("secret leaked in verify log:\n%s", got)
	}
	// Original workspace must still be untouched before apply.
	raw, err := os.ReadFile(filepath.Join(m.media.dir, "app.txt"))
	if err != nil || string(raw) != "v1\n" {
		t.Fatalf("workspace modified before apply: %q %v", string(raw), err)
	}

	// Status shows the recorded comparison.
	statusOut := nativeRun(t, m, "/duel status")
	if !strings.Contains(statusOut, "[claude]") || !strings.Contains(statusOut, "[codex]") {
		t.Fatalf("unexpected status:\n%s", statusOut)
	}

	// Rejecting apply keeps the workspace unchanged.
	m.send = func(msg tea.Msg) { msg.(nativeApproval).answer <- reject }
	cmd, err := m.dispatch("/duel apply claude")
	if err != nil {
		t.Fatal(err)
	}
	if r := cmd().(nativeResult); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("expected cancel on reject: %v", r.err)
	}
	m.Update(nativeResult{title: "/duel apply", err: context.Canceled})

	// Explicit apply applies the chosen patch after approval.
	m.send = func(msg tea.Msg) { msg.(nativeApproval).answer <- approve }
	applied := nativeRun(t, m, "/duel apply claude")
	if !strings.Contains(applied, "claude 구현을 작업 폴더에 적용했습니다") {
		t.Fatalf("apply failed:\n%s", applied)
	}
	raw, err = os.ReadFile(filepath.Join(m.media.dir, "app.txt"))
	if err != nil || string(raw) != "v1\nclaude-solution\n" {
		t.Fatalf("applied content mismatch: %q %v", string(raw), err)
	}
}

func TestDuelRejectsDirtyAndHeadTamper(t *testing.T) {
	m := nativeChat(t)
	initDuelRepo(t, m.media.dir)
	m.send = func(msg tea.Msg) { msg.(nativeApproval).answer <- approve }

	oldAsk, oldInst := duelAsk, duelInstalled
	t.Cleanup(func() { duelAsk, duelInstalled = oldAsk, oldInst })
	duelInstalled = func(p, _ string) bool { return p == "claude" || p == "codex" }

	// Dirty workspace must be rejected.
	if err := os.WriteFile(filepath.Join(m.media.dir, "dirty.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd, err := m.dispatch(`/duel --with claude,codex 목표`)
	if err != nil {
		t.Fatal(err)
	}
	if r := cmd().(nativeResult); r.err == nil || !strings.Contains(r.err.Error(), "깨끗한 Git 저장소 루트") {
		t.Fatalf("expected dirty repo rejection: %v", r.err)
	}
	m.Update(nativeResult{title: "/duel", err: errors.New("dirty")})
	_ = os.Remove(filepath.Join(m.media.dir, "dirty.txt"))

	// Contender that commits inside worktree is flagged as HEAD tamper.
	duelAsk = func(ctx context.Context, _ *extensions, p, wtDir, _ string) (string, error) {
		if p == "claude" {
			_ = os.WriteFile(filepath.Join(wtDir, "app.txt"), []byte("tamper\n"), 0o600)
			_, _ = runGit(ctx, wtDir, "add", ".")
			_, _ = runGit(ctx, wtDir, "commit", "-m", "unauthorized")
			return "committed", nil
		}
		return "nothing", nil
	}
	got := nativeRun(t, m, `/duel --with claude,codex 목표`)
	if !strings.Contains(got, "HEAD 변경 감지") || !strings.Contains(got, "변경 없음") || !strings.Contains(got, "적용 가능한 패치가 없습니다") {
		t.Fatalf("expected tamper and no-change handling:\n%s", got)
	}
}

func TestDuelRemovePreservesOtherWorktrees(t *testing.T) {
	m := nativeChat(t)
	dir := m.media.dir
	initDuelRepo(t, dir)
	root := t.TempDir()
	other := filepath.Join(root, "other")
	owned := filepath.Join(root, "owned")
	for _, wt := range []string{other, owned} {
		if _, err := runGit(t.Context(), dir, "worktree", "add", "--detach", wt, "HEAD"); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(other, other+"-moved"); err != nil {
		t.Fatal(err)
	}
	defer os.Rename(other+"-moved", other)
	before, err := runGit(t.Context(), dir, "worktree", "list", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	duelRemoveWorktrees(dir, []string{owned})
	after, err := runGit(t.Context(), dir, "worktree", "list", "--porcelain")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(before, "worktree ") != 3 || strings.Count(after, "worktree ") != 2 || !strings.Contains(after, "/other") {
		t.Fatalf("other worktree registration lost: before=%d after=%d\n%s", strings.Count(before, "worktree "), strings.Count(after, "worktree "), after)
	}
}
