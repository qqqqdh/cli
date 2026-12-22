package session

import (
	"errors"
	"os"
	"sync"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

var (
	securedMu sync.Mutex
	secured   = map[string]bool{}
)

// privateDirectory creates dir and limits access to the user, once per process.
func privateDirectory(dir string) error {
	securedMu.Lock()
	defer securedMu.Unlock()
	if _, err := os.Stat(dir); err == nil && secured[dir] {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || jscompat.IsLink(dir, info) {
		return errors.New("세션 폴더 링크 거부")
	}
	if err := restrict(dir); err != nil {
		return err
	}
	secured[dir] = true
	return nil
}
