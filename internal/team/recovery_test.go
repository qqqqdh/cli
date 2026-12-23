package team

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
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
