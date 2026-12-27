package session

import (
	"errors"
	"os"

	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// PrivateDirectory prepares a directory for session data and encrypted backups.
func PrivateDirectory(dir string) error {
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
	return restrict(dir)
}
