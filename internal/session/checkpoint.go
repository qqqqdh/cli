package session

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/config"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

var checkpointID = regexp.MustCompile(`^\d{13}-[a-f0-9]{8}$`)

// Checkpoint handles "/checkpoint save | list | restore ID". Restoring copies into a
// new folder and never touches the working files. The result is an ID, a listing or
// the folder with the recovered files.
func Checkpoint(home config.Home, cwd, arg string) (string, error) {
	store, err := home.Storage(cwd, "checkpoints")
	if err != nil {
		return "", err
	}
	id, restore := strings.CutPrefix(arg, "restore ")
	switch {
	case arg == "" || arg == "list":
		entries, err := os.ReadDir(store)
		if err != nil {
			return "저장된 체크포인트 없음", nil
		}
		var ids []string
		for _, e := range slices.Backward(entries) {
			if !strings.HasSuffix(e.Name(), ".tmp") {
				ids = append(ids, e.Name())
			}
		}
		return strings.Join(ids, "\n"), nil
	case arg == "save":
		return saveCheckpoint(store, cwd)
	case !restore || !checkpointID.MatchString(id):
		return "", errors.New("/checkpoint save | list | restore ID")
	}
	snapshot := filepath.Join(store, id)
	if info, err := os.Stat(snapshot); err != nil || !info.IsDir() {
		return "", errors.New("체크포인트를 찾지 못했습니다.")
	}
	recovered, err := home.Storage(cwd, "recovered")
	if err != nil {
		return "", err
	}
	out := filepath.Join(recovered, id+"-"+atomicfile.UUID()[:8])
	if err := os.MkdirAll(out, 0o700); err != nil {
		return "", err
	}
	return out, os.CopyFS(out, os.DirFS(snapshot))
}

func saveCheckpoint(store, cwd string) (id string, err error) {
	git := func(args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		cmd.Dir = cwd
		hideWindow(cmd)
		out, err := cmd.Output()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			err = fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(exit.Stderr)))
		}
		return string(out), err
	}
	prefix, err := git("rev-parse", "--show-prefix")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(prefix) != "" {
		return "", errors.New("Git 저장소 루트에서 실행하세요.")
	}
	names, err := git("ls-files", "--cached", "--others", "--exclude-standard", "-z")
	if err != nil {
		return "", err
	}
	root, err := jscompat.Realpath(cwd)
	if err != nil {
		return "", err
	}
	id = fmt.Sprintf("%d-%s", time.Now().UnixMilli(), atomicfile.UUID()[:8])
	snapshot := filepath.Join(store, id)
	staging := snapshot + ".tmp"
	if err := os.MkdirAll(staging, 0o700); err != nil {
		return "", err
	}
	defer os.RemoveAll(staging) // gone already after a successful rename
	seen := map[string]bool{"": true}
	for rel := range strings.SplitSeq(names, "\x00") {
		if seen[rel] {
			continue
		}
		seen[rel] = true
		src := filepath.Join(cwd, rel)
		info, err := os.Lstat(src)
		if err != nil {
			if os.IsNotExist(err) {
				continue // deleted but still in the index
			}
			return "", err
		}
		real, err := jscompat.Realpath(src)
		if err != nil {
			return "", err
		}
		inside, err := filepath.Rel(root, real)
		if err != nil || !info.Mode().IsRegular() || strings.HasPrefix(inside, "..") {
			return "", errors.New("링크 또는 하위 저장소 확인 필요 · " + rel)
		}
		if err := copyFile(src, filepath.Join(staging, rel), info.Mode().Perm()); err != nil {
			return "", err
		}
	}
	return id, atomicfile.Rename(staging, snapshot)
}

func copyFile(src, dst string, perm os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
