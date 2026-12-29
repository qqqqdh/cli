package team

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qqqqdh/ollacode/internal/provider"
)

type recoveryStamp struct {
	hash  [sha256.Size]byte
	mtime time.Time
	mode  os.FileMode
}

func recoveryFiles(t *testing.T, r *Run, inbox string) map[string]recoveryStamp {
	t.Helper()
	got := map[string]recoveryStamp{}
	for _, file := range []string{filepath.Join(r.root, "base.txt"), r.path("state.json"),
		r.path("claude.patch"), r.path("antigravity.patch"), r.path("codex.patch"), r.path(inbox)} {
		info, err := os.Stat(file)
		if file == r.path("codex.patch") && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		var data []byte
		if info.Mode().IsRegular() {
			data, err = os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
		}
		got[file] = recoveryStamp{sha256.Sum256(data), info.ModTime(), info.Mode()}
	}
	return got
}

func TestStoppedRecoveryGuards(t *testing.T) {
	for _, tc := range []struct {
		when, change string
		retry        bool
	}{
		{"open", "overflow", false}, {"open", "directory", false},
		{"before", "overflow", false}, {"before", "directory", true},
		{"before", "state", true}, {"before", "cancel", false},
		{"confirm", "overflow", false}, {"confirm", "directory", true},
		{"confirm", "state", false}, {"confirm", "patch", true},
		{"confirm", "restaged", true}, {"confirm", "project", false},
		{"confirm", "newPatch", false}, {"confirm", "cancel", true},
	} {
		t.Run(tc.when+"/"+tc.change, func(t *testing.T) {
			root, plan, opt := setupTeam(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
				if name == "codex" {
					return provider.Result{}, errors.New("stop")
				}
				return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, name), []byte("ok\n"), 0600)
			}
			first, err := Start(ctx, root, plan, opt)
			if err == nil || first == nil || first.Status() != "중단" {
				t.Fatal(err)
			}
			id := filepath.Base(first.Dir())
			inbox := filepath.Join("codex", ".ollacode-"+id+".inbox")
			full := strings.Repeat("x", 262144)
			put(t, first.Dir(), inbox, full)
			var before map[string]recoveryStamp
			change := func() {
				switch tc.change {
				case "overflow":
					put(t, first.Dir(), inbox, full+"x")
				case "directory":
					if err := os.Remove(first.path(inbox)); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(first.path(inbox), 0700); err != nil {
						t.Fatal(err)
					}
				case "state":
					data, err := os.ReadFile(first.path("state.json"))
					if err != nil {
						t.Fatal(err)
					}
					put(t, first.Dir(), "state.json", `{"unknown":true,`+string(data[1:]))
				case "patch":
					put(t, first.Dir(), "claude.patch", "changed")
				case "restaged":
					// The replacement passes Open in isolation. It was never confirmed.
					put(t, first.path("claude"), "claude", "replacement\n")
					diff, err := first.patch(ctx, "claude")
					if err != nil {
						t.Fatal(err)
					}
					put(t, first.Dir(), "claude.patch", diff)
				case "project":
					put(t, root, "base.txt", "user changes\n")
				case "newPatch":
					put(t, first.Dir(), "codex.patch", "keep")
				case "cancel":
					cancel()
				}
				before = recoveryFiles(t, first, inbox)
			}
			confirms := 0
			opt.Confirm = func(string, string) bool {
				confirms++
				if tc.when == "confirm" {
					change()
				}
				return true
			}
			opt.Launch = func(context.Context, string, provider.Request) (provider.Result, error) {
				t.Error("launched after unsafe recovery")
				return provider.Result{}, errors.New("unexpected launch")
			}
			if tc.when == "open" {
				change()
			}
			r, release, err := Open(ctx, root, id, opt, nil)
			if err == nil {
				defer release()
			}
			if tc.when != "open" {
				if err != nil {
					t.Fatal(err)
				}
				if tc.when == "before" {
					change()
				}
				if tc.retry {
					err = r.Retry(ctx)
				} else {
					err = r.Resume(ctx)
				}
			}
			want := 0
			if tc.when == "confirm" {
				want = 1
			}
			if err == nil || confirms != want || tc.change == "cancel" && !errors.Is(err, context.Canceled) {
				t.Errorf("confirmations=%d, want %d, err=%v", confirms, want, err)
			}
			if after := recoveryFiles(t, first, inbox); !maps.Equal(before, after) {
				t.Errorf("recovery modified files: before=%v after=%v", before, after)
			}
			if tc.change != "project" {
				unchanged(t, root)
			}
		})
	}
}

func TestStoppedRecoveryTwice(t *testing.T) {
	root, plan, opt := setupTeam(t)
	ctx := t.Context()
	round := 0
	opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
		if req.Access == provider.Read {
			return provider.Result{Text: "TEAM_APPROVED"}, nil
		}
		if name == "codex" && round < 2 {
			return provider.Result{}, errors.New("interrupted")
		}
		if name == "claude" {
			out := ".ollacode-" + filepath.Base(filepath.Dir(req.Dir)) + ".outbox"
			if err := os.WriteFile(filepath.Join(req.Dir, out), []byte("@antigravity once\n"), 0600); err != nil {
				return provider.Result{}, err
			}
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, name), []byte("ok\n"), 0600)
	}
	// Exercise pre-structured mailbox snapshots and their per-recipient receipts.
	first, err := startTeam(ctx, root, plan, opt, nil)
	if err == nil || first == nil || first.Status() != "중단" || len(first.state.Messages) != 1 {
		t.Fatal(err)
	}
	id := filepath.Base(first.Dir())
	inbox := ".ollacode-" + id + ".inbox"
	full := strings.Repeat("x", 262144)
	put(t, first.path("codex"), inbox, full)
	for round = 1; round <= 2; round++ {
		r, release, err := Open(ctx, root, id, opt, nil)
		if err != nil {
			t.Fatal(err)
		}
		err = r.Resume(ctx)
		release()
		if round == 1 && (err == nil || r.Status() != "중단") || round == 2 && (err != nil || r.Status() != "적용 대기") {
			t.Fatal(round, r.Status(), err)
		}
		if len(r.state.Attempts) != 3+round || r.state.Attempts[2+round].Provider != "codex" ||
			len(r.state.Messages) != 1 || !maps.Equal(r.state.Receipts, first.state.Receipts) {
			t.Fatal("unexpected retry or delivery", round, r.state.Messages, r.state.Receipts)
		}
		for name, want := range map[string]string{"codex": full, "antigravity": "claude → antigravity once\n"} {
			if got, err := os.ReadFile(filepath.Join(r.path(name), inbox)); err != nil || string(got) != want {
				t.Fatalf("round %d: %s inbox changed (%d bytes): %v", round, name, len(got), err)
			}
		}
		unchanged(t, root)
	}
}

func TestTeamResumePartialBroadcastAtLimit(t *testing.T) {
	t.Run("legacy", func(t *testing.T) { resumePartialBroadcast(t, false) })
	t.Run("laterPost", func(t *testing.T) { resumePartialBroadcast(t, true) })
}

func resumePartialBroadcast(t *testing.T, laterPost bool) {
	root, plan, opt := setupTeam(t)
	ctx := t.Context()
	var rows, prior strings.Builder
	for i := range 59 {
		fmt.Fprintf(&rows, "@claude 메시지 오류 · note %d\n", i)
		fmt.Fprintf(&prior, "codex → claude 메시지 오류 · note %d\n", i)
	}
	rows.WriteString("@all final\n")
	if !laterPost {
		rows.WriteString("@all over-limit\n")
	}
	const final = "codex → all final\n"
	full := strings.Repeat("x", inboxLimit)
	polled := make(chan string, 1)
	opt.Progress = func(p Progress) {
		if strings.HasPrefix(p.Message, "메시지 오류 · ") {
			select {
			case polled <- p.Message:
			default:
			}
		}
	}
	var diagnostic string
	opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
		if req.Access == provider.Read {
			return provider.Result{Text: "TEAM_APPROVED"}, nil
		}
		if name == "codex" && diagnostic == "" {
			base := filepath.Join(req.Dir, ".ollacode-"+filepath.Base(filepath.Dir(req.Dir)))
			if err := os.WriteFile(base+".inbox", []byte(full), 0600); err != nil {
				return provider.Result{}, err
			}
			if err := os.WriteFile(base+".outbox", []byte(rows.String()), 0600); err != nil {
				return provider.Result{}, err
			}
			select {
			case diagnostic = <-polled:
				if laterPost {
					id := filepath.Base(filepath.Dir(req.Dir))
					if _, err := Post(opt.Home, root, id, "antigravity", "later"); err != nil {
						t.Errorf("post: %v", err)
					}
				}
				return provider.Result{}, errors.New("interrupted")
			case <-time.After(15 * time.Second):
				return provider.Result{}, errors.New("no mailbox diagnostic")
			}
		}
		return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, name+".txt"), []byte("ok\n"), 0600)
	}
	// Exercise pre-structured mailbox snapshots and their per-recipient receipts.
	first, err := startTeam(ctx, root, plan, opt, nil)
	if err == nil || first == nil || first.Status() != "중단" || !strings.Contains(diagnostic, "256KiB") {
		t.Fatalf("expected interrupted delivery, diagnostic=%q err=%v", diagnostic, err)
	}
	id := filepath.Base(first.Dir())
	inbox := ".ollacode-" + id + ".inbox"
	check := func(name, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(first.path(name), inbox))
		if err != nil || string(got) != want {
			t.Errorf("%s: got %d bytes, want %d: %v", name, len(got), len(want), err)
		}
	}
	check("claude", prior.String()+final)
	check("codex", full)
	if p, err := Snapshot(ctx, opt.Home, root, id); err != nil || p.Message != diagnostic {
		t.Errorf("stopped snapshot: message=%q err=%v", p.Message, err)
	}
	if len(first.state.Messages) != 59 || len(first.state.Receipts) != 119 {
		t.Errorf("stopped: messages=%d receipts=%d", len(first.state.Messages), len(first.state.Receipts))
	}

	// Older runs persisted each failed poll alongside successful deliveries.
	if !laterPost {
		first.state.MailError = ""
		for range 4 {
			first.state.Messages = append(first.state.Messages, diagnostic)
		}
		if err := first.save(""); err != nil {
			t.Fatal(err)
		}
	}
	put(t, first.path("codex"), inbox, "")
	r, release, err := Open(ctx, root, id, opt, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if len(r.mail.history) != 59 || len(r.mail.seen) != 119 {
		t.Errorf("restored: messages=%d receipts=%d", len(r.mail.history), len(r.mail.seen))
	}
	if err := r.Resume(ctx); err != nil || r.Status() != "적용 대기" {
		t.Fatal(r.Status(), err)
	}
	check("claude", prior.String()+final)
	check("codex", final)
	check("antigravity", final)
	if p, err := Snapshot(ctx, opt.Home, root, id); err != nil || p.Message != strings.TrimSpace(final) {
		t.Errorf("resumed snapshot: message=%q err=%v", p.Message, err)
	}
	if len(r.state.Messages) != 60 || len(r.state.Receipts) != 122 || strings.Join(r.state.Messages, "\n")+"\n" != prior.String()+final {
		t.Errorf("resumed: messages=%d receipts=%d", len(r.state.Messages), len(r.state.Receipts))
	}
	unchanged(t, root)
}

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
