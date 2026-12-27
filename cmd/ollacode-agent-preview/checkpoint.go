package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

var snapshotID = regexp.MustCompile("^[0-9]{13}-[0-9a-f]{8}$")

func (m *chat) checkpoint(ctx context.Context, action, id string) (string, error) {
	home, dir := m.media.home, m.media.dir
	store, err := home.Storage(dir, "checkpoints")
	if err != nil {
		return "", err
	}
	if action == "" || action == "list" {
		entries, e := os.ReadDir(store)
		if e != nil && !os.IsNotExist(e) {
			return "", e
		}
		var ids []string
		for _, entry := range entries {
			if entry.IsDir() && snapshotID.MatchString(entry.Name()) {
				ids = append(ids, entry.Name())
			}
		}
		if len(ids) == 0 {
			return "저장된 체크포인트 없음", nil
		}
		slices.Reverse(ids)
		return strings.Join(ids, "\n"), nil
	}
	src, dst := dir, store
	var files []string
	switch action {
	case "save":
		prefix, e := runGit(ctx, dir, "rev-parse", "--show-prefix")
		if e != nil {
			return "", e
		}
		if prefix != "" {
			return "", errors.New("Git 저장소 루트에서 실행하세요.")
		}
		names, e := runGit(ctx, dir, "ls-files", "--cached", "--others", "--exclude-standard", "-z")
		if e != nil {
			return "", e
		}
		if names != "" && !strings.HasSuffix(names, "\x00") {
			return "", errors.New("파일 목록을 읽지 못했습니다.")
		}
		files = strings.Split(strings.TrimSuffix(names, "\x00"), "\x00")
		id = fmt.Sprintf("%d-%s", time.Now().UnixMilli(), atomicfile.UUID()[:8])
	case "restore":
		if !snapshotID.MatchString(id) {
			return "", errors.New("체크포인트 ID 오류")
		}
		src = filepath.Join(store, id)
		info, e := os.Lstat(src)
		if e != nil {
			return "", e
		}
		if !info.IsDir() || jscompat.IsLink(src, info) {
			return "", errors.New("체크포인트 경로 오류")
		}
		dst, err = home.Storage(dir, "recovered")
		if err != nil {
			return "", err
		}
		id += "-" + atomicfile.UUID()[:8]
	default:
		return "", errors.New("/checkpoint save|list|restore ID")
	}
	root, err := os.OpenRoot(src)
	if err != nil {
		return "", err
	}
	defer root.Close()
	if action == "restore" {
		err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if !d.IsDir() {
				files = append(files, path)
			}
			return ctx.Err()
		})
		if err != nil {
			return "", err
		}
	}
	if err = os.MkdirAll(dst, 0700); err != nil {
		return "", err
	}
	temp, err := os.MkdirTemp(dst, ".snapshot-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(temp)
	for _, name := range slices.Compact(files) {
		if name == "" {
			continue
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if !filepath.IsLocal(name) {
			return "", errors.New("잘못된 파일 경로")
		}
		if action == "save" {
			if _, e := root.Lstat(name); os.IsNotExist(e) {
				continue
			}
		}
		if err = copySnapshotFile(ctx, root, temp, name); err != nil {
			return "", err
		}
	}
	final := filepath.Join(dst, id)
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = os.Rename(temp, final); err != nil {
		return "", err
	}
	if action == "save" {
		return id, nil
	}
	return final, nil
}

func copySnapshotFile(ctx context.Context, src *os.Root, dst, name string) error {
	info, err := src.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || jscompat.IsLink(filepath.Join(src.Name(), name), info) {
		return errors.New("링크 또는 하위 저장소 확인 필요 · " + name)
	}
	f, err := src.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	path := filepath.Join(dst, name)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600|info.Mode().Perm()&0111)
	if err != nil {
		return err
	}
	var n int64
	for ctx.Err() == nil {
		size, e := io.CopyN(out, f, 1<<20)
		n += size
		if e != nil {
			if e != io.EOF {
				err = e
			}
			break
		}
	}
	if e := errors.Join(err, ctx.Err(), out.Close()); e != nil {
		return e
	}
	after, err := f.Stat()
	if err != nil {
		return err
	}
	if n != info.Size() || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) {
		return errors.New("복사 중 변경 · " + name)
	}
	return nil
}
