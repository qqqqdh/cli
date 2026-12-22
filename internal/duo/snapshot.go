package duo

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

type file struct {
	stamp, digest string
	stable        bool
}

// snapshot holds the state of every file in a folder, tracked by Git or not.
type snapshot map[string]file

// take reads the files below root without following links. It reuses the digest of an
// unchanged file, except when the file was changed just before the digest was made: a
// coarse clock can give the next change of the same size the same time.
func take(ctx context.Context, root string, previous snapshot) (snapshot, error) {
	files, settled := snapshot{}, time.Now().Add(-3*time.Second)
	var visit func(dir, prefix string) error
	visit = func(dir, prefix string) error {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := context.Cause(ctx); err != nil {
				return err
			}
			name, full := prefix+e.Name(), filepath.Join(dir, e.Name())
			if e.Name() == ".git" || e.Name() == "node_modules" || name == ".duo-session.json" || name == ".duo-session.json.tmp" {
				continue
			}
			if e.IsDir() {
				if err := visit(full, name+"/"); err != nil {
					return err
				}
				continue
			}
			if e.Type().IsRegular() {
				if files[name], err = read(ctx, full, previous[name], settled); err != nil {
					return err
				}
				continue
			}
			info, err := e.Info()
			if err != nil {
				return err
			}
			if jscompat.IsLink(full, info) {
				target, err := os.Readlink(full)
				if err != nil {
					return err
				}
				files[name] = file{digest: "link:" + target}
			}
		}
		return nil
	}
	return files, visit(root, "")
}

func read(ctx context.Context, path string, known file, settled time.Time) (file, error) {
	// The stamp comes first, so that a change while reading shows up the next time.
	id, changed, unknown := stamp(path)
	if unknown == nil && known.stable && known.stamp == id {
		return known, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return file{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return file{}, err
	}
	hash := sha256.New()
	if _, err := io.Copy(hash, reader{ctx, f}); err != nil {
		return file{}, err
	}
	return file{id, fmt.Sprintf("%v:%x", info.Mode(), hash.Sum(nil)), unknown == nil && info.ModTime().Before(settled) && changed.Before(settled)}, nil
}

type reader struct {
	ctx context.Context
	io.Reader
}

func (r reader) Read(p []byte) (int, error) {
	if err := context.Cause(r.ctx); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

// changes lists the files that were changed or removed, then those that were added.
func changes(before, after snapshot) []string {
	old, added := []string{}, []string{}
	for name, f := range before {
		if now, ok := after[name]; !ok || now.digest != f.digest {
			old = append(old, name)
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			added = append(added, name)
		}
	}
	slices.Sort(old)
	slices.Sort(added)
	return append(old, added...)
}
