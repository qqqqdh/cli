package team

import (
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/provider"
)

func TestRecoveryAcrossProcesses(t *testing.T) {
	if flag.Arg(0) == "team-recovery" {
		runRecoveryProcess(t, flag.Arg(1), config.Home(flag.Arg(2)), flag.Arg(3))
		return
	}

	// Only the parent owns the temporary directories. Wait for Start's process
	// to exit before discovering the saved ID and launching a fresh test binary.
	root, _, opt := setupTeam(t)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(id string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), exe, "-test.run=^"+t.Name()+"$", "--", "team-recovery", root, string(opt.Home), id)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("recovery process (id=%q): %v\n%s", id, err, out)
		}
	}
	run("")
	store, err := opt.Home.Storage(root, "teams")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(store)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		t.Fatalf("saved teams: %v, %v", entries, err)
	}
	run(entries[0].Name())
	unchanged(t, root)
}

func runRecoveryProcess(t *testing.T, root string, home config.Home, id string) {
	ctx := t.Context()
	var edits []string
	confirms, reviews := 0, 0
	opt := Options{Home: home, Confirm: func(string, string) bool {
		confirms++
		return true
	}}
	// The dependency chain serializes edits. The final read-only review is
	// separate from a worker retry.
	opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
		if req.Access == provider.Read {
			reviews++
			return provider.Result{Text: "TEAM_APPROVED"}, nil
		}
		edits = append(edits, name)
		if id == "" && name == "codex" {
			return provider.Result{}, errors.New("interrupted worker")
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, name), []byte(name+"\n"), 0600)
	}
	if id == "" {
		plan := Plan{
			"claude":      {"first", []string{}},
			"codex":       {"second", []string{"claude"}},
			"antigravity": {"last", []string{"codex"}},
		}
		r, err := Start(ctx, root, plan, opt)
		if err == nil || r == nil {
			t.Fatalf("expected a stopped run, got run=%t err=%v", r != nil, err)
		}
		if r.Status() != "중단" || !slices.Equal(edits, []string{"claude", "codex"}) || reviews != 0 {
			t.Fatalf("start: status=%s edits=%v reviews=%d err=%v", r.Status(), edits, reviews, err)
		}
		unchanged(t, root)
		return
	}

	store, err := home.Storage(root, "teams")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(store, id)
	want := RecoveryPreview{Ready: true, Workers: []WorkerRecovery{
		{"claude", RecoveryKeep}, {"codex", RecoveryRetry}, {"antigravity", RecoveryPending},
	}}
	// A successful inspection must never authorize a later, changed input.
	for _, file := range []string{filepath.Join(root, "base.txt"), filepath.Join(dir, "claude.patch")} {
		checkRecovery(t, root, id, home, want)
		saved, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Dir(file), filepath.Base(file), string(saved)+"user edit\n")
		before := recoverySnapshot(t, root, string(home))
		r, err := Resume(ctx, root, id, opt)
		if err == nil || r != nil || confirms != 0 || len(edits) != 0 || reviews != 0 {
			t.Fatalf("changed %s: confirms=%d edits=%v reviews=%d err=%v", file, confirms, edits, reviews, err)
		}
		checkSnapshot(t, before, recoverySnapshot(t, root, string(home)))
		put(t, filepath.Dir(file), filepath.Base(file), string(saved))
	}

	checkRecovery(t, root, id, home, want)
	patch := filepath.Join(dir, "claude.patch")
	before := recoverySnapshot(t, patch)
	r, err := Resume(ctx, root, id, opt)
	if err != nil || r == nil {
		t.Fatalf("resume: edits=%v err=%v", edits, err)
	}
	if r.Status() != "적용 대기" || confirms != 1 || reviews != 1 || !slices.Equal(edits, []string{"codex", "antigravity"}) {
		t.Fatalf("resume: status=%s confirms=%d edits=%v reviews=%d", r.Status(), confirms, edits, reviews)
	}
	checkSnapshot(t, before, recoverySnapshot(t, patch))
	// A preserved patch must also reach the merged tree alongside the new edits.
	for _, name := range workers {
		got, err := os.ReadFile(filepath.Join(dir, "merged", name))
		if err != nil || string(got) != name+"\n" {
			t.Errorf("merged/%s: got %q, err=%v", name, got, err)
		}
	}
	if _, err := cleanBase(ctx, root, r.state.Base); err != nil {
		t.Fatal(err)
	}
}
