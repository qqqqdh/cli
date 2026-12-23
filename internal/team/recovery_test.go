package team

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/provider"
)

type recoveryFile struct {
	mode  fs.FileMode
	mtime int64
	data  string
}

// Include Git administration files, linked trees, queued mail and inboxes.
func recoverySnapshot(t *testing.T, roots ...string) map[string]recoveryFile {
	t.Helper()
	files := map[string]recoveryFile{}
	for _, root := range roots {
		err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			// On Windows the parent directory entry can still report the
			// timestamp from before the fixture's last write. Stat the handle.
			f, err := os.Open(path)
			if err != nil {
				return err
			}
			defer f.Close()
			info, err := f.Stat()
			if err != nil {
				return err
			}
			var data []byte
			if info.Mode().IsRegular() {
				data, err = io.ReadAll(f)
				if err != nil {
					return err
				}
			}
			files[path] = recoveryFile{info.Mode(), info.ModTime().UnixNano(), string(data)}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return files
}

func checkSnapshot(t *testing.T, before, after map[string]recoveryFile) {
	t.Helper()
	for path, old := range before {
		if now, ok := after[path]; !ok || old != now {
			t.Errorf("%s: exists=%t, mode=%v→%v, mtime=%d→%d, content changed=%t", path, ok, old.mode, now.mode, old.mtime, now.mtime, old.data != now.data)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			t.Errorf("inspection added %s", path)
		}
	}
}

func checkRecovery(t *testing.T, root, id string, home config.Home, want RecoveryPreview) {
	t.Helper()
	before := recoverySnapshot(t, root, string(home))
	got, err := InspectRecovery(t.Context(), root, id, home)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("preview = %+v, %v, want %+v", got, err, want)
	}
	checkSnapshot(t, before, recoverySnapshot(t, root, string(home)))
}

func checkBlocked(t *testing.T, root, id string, home config.Home, reason string) {
	t.Helper()
	checkRecovery(t, root, id, home, RecoveryPreview{Reason: reason, Workers: []WorkerRecovery{
		{"claude", RecoveryBlocked}, {"codex", RecoveryBlocked}, {"antigravity", RecoveryBlocked},
	}})
}

func TestResumeRechecksAfterConfirmation(t *testing.T) {
	for _, change := range []string{"original", "patch", "state", "unknownField", "unknownFieldRetry", "inbox", "cancel"} {
		t.Run(change, func(t *testing.T) {
			root, plan, opt := setupTeam(t)
			plan["codex"] = Task{"second", []string{"claude"}}
			plan["antigravity"] = Task{"last", []string{"codex"}}
			opt.Launch = func(_ context.Context, name string, req provider.Request) (provider.Result, error) {
				if name != "claude" {
					return provider.Result{}, errors.New("stopped")
				}
				return provider.Result{Text: "TEAM_OK"}, os.WriteFile(filepath.Join(req.Dir, name), []byte("first\n"), 0600)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			r, err := Start(ctx, root, plan, opt)
			if err == nil || r == nil || r.Status() != "중단" {
				t.Fatal(err)
			}
			id := filepath.Base(r.Dir())
			var before map[string]recoveryFile
			opt.Confirm = func(string, string) bool {
				switch change {
				case "original":
					put(t, root, "base.txt", "user edit\n")
				case "patch":
					// A replacement patch can still agree with the Git index.
					put(t, r.path("claude"), "claude", "changed\n")
					diff, err := r.patch(ctx, "claude")
					if err != nil {
						t.Fatal(err)
					}
					put(t, r.Dir(), "claude.patch", diff)
				case "state", "unknownField", "unknownFieldRetry":
					data, err := os.ReadFile(r.path("state.json"))
					if err != nil {
						t.Fatal(err)
					}
					updated := strings.ReplaceAll(string(data), "second", "reassigned")
					if change != "state" {
						// Only add a field that decoding into record would discard.
						updated = strings.Replace(string(data), "{", `{"recoveryNote":"keep me",`, 1)
					}
					put(t, r.Dir(), "state.json", updated)
				case "inbox":
					put(t, r.path("codex"), ".ollacode-"+id+".inbox", strings.Repeat("x", inboxLimit+1))
				case "cancel":
					cancel()
				}
				before = recoverySnapshot(t, root, string(opt.Home))
				return true
			}
			opt.Launch = func(context.Context, string, provider.Request) (provider.Result, error) {
				t.Error("launched after confirmation became stale")
				return provider.Result{}, errors.New("unexpected launch")
			}
			if change == "unknownFieldRetry" {
				r.opt = opt
				err = r.Retry(ctx)
			} else {
				_, err = Resume(ctx, root, id, opt)
			}
			if before == nil || err == nil || change == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatalf("confirmed=%t err=%v", before != nil, err)
			}
			checkSnapshot(t, before, recoverySnapshot(t, root, string(opt.Home)))
		})
	}
}

func TestInspectRecovery(t *testing.T) {
	root, plan, opt := setupTeam(t)
	opt.Launch = func(context.Context, string, provider.Request) (provider.Result, error) {
		return provider.Result{}, errors.New("stopped")
	}
	ctx := t.Context()
	r, err := Start(ctx, root, plan, opt)
	if err == nil || r == nil || r.Status() != "중단" {
		t.Fatal(err)
	}
	id := filepath.Base(r.Dir())
	before := recoverySnapshot(t, root, string(opt.Home))
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := InspectRecovery(canceled, root, id, opt.Home); !errors.Is(err, context.Canceled) || got.Ready || len(got.Workers) != 0 {
		t.Fatal(got, err)
	}
	if _, err := InspectRecovery(ctx, root, "../"+id, opt.Home); err == nil {
		t.Fatal("invalid ID accepted")
	}
	checkSnapshot(t, before, recoverySnapshot(t, root, string(opt.Home)))
	t.Run("inbox", func(t *testing.T) {
		dest := filepath.Join("codex", ".ollacode-"+id+".inbox")
		full := strings.Repeat("x", inboxLimit)
		put(t, r.Dir(), dest, full)
		t.Cleanup(func() {
			if err := os.Remove(r.path(dest)); err != nil {
				t.Error(err)
			}
		})
		checkRecovery(t, root, id, opt.Home, RecoveryPreview{Ready: true, Workers: []WorkerRecovery{
			{"claude", RecoveryRetry}, {"codex", RecoveryRetry}, {"antigravity", RecoveryRetry},
		}})

		retry := opt
		retry.Confirm = func(string, string) bool {
			t.Error("asked for confirmation with an unsafe inbox")
			return false
		}
		retry.Launch = func(context.Context, string, provider.Request) (provider.Result, error) {
			t.Error("launched with an unsafe inbox")
			return provider.Result{}, errors.New("unexpected launch")
		}
		checkUnsafeInbox := func(t *testing.T) {
			t.Helper()
			before := recoverySnapshot(t, root, string(opt.Home))
			if got, err := Resume(ctx, root, id, retry); err == nil || got != nil {
				t.Errorf("unsafe inbox accepted: run=%t err=%v", got != nil, err)
			}
			checkSnapshot(t, before, recoverySnapshot(t, root, string(opt.Home)))
			checkBlocked(t, root, id, opt.Home, "codex 수신함 크기 초과 또는 확인 실패")
		}
		// The inbox can change after the preview and before Resume.
		t.Run("oversized", func(t *testing.T) {
			put(t, r.Dir(), dest, full+"x")
			checkUnsafeInbox(t)
		})
		t.Run("directory", func(t *testing.T) {
			if err := os.Remove(r.path(dest)); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(r.path(dest), 0700); err != nil {
				t.Fatal(err)
			}
			checkUnsafeInbox(t)
		})
	})
	for _, tc := range []struct{ path, reason string }{
		{"codex.patch", "codex.patch 잔존 또는 확인 실패"},
		{filepath.Join("merged", "extra"), "merged 작업 폴더 또는 HEAD 불일치"},
	} {
		put(t, r.Dir(), tc.path, "unexpected")
		checkBlocked(t, root, id, opt.Home, tc.reason)
		if err := os.Remove(r.path(tc.path)); err != nil {
			t.Fatal(err)
		}
	}
	put(t, root, "base.txt", "user changes\n")
	checkBlocked(t, root, id, opt.Home, "원본 폴더 변경 또는 HEAD 불일치")
	if _, err := git(ctx, root, "", "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qam", "new HEAD"); err != nil {
		t.Fatal(err)
	}
	unchanged(t, root)
	checkBlocked(t, root, id, opt.Home, "원본 폴더 변경 또는 HEAD 불일치")
	if err := os.Remove(r.path("state.json")); err != nil {
		t.Fatal(err)
	}
	checkBlocked(t, root, id, opt.Home, "state.json 누락 또는 읽기 실패")
}
