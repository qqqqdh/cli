// Package config loads the settings, project trust, profiles and usage records
// that Ollacode 2.0.22 keeps under ~/.ollacode, without changing their format.
package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"

	"github.com/qqqqdh/ollacode/internal/atomicfile"
	"github.com/qqqqdh/ollacode/internal/jscompat"
)

// Home is the user's home directory. Tests use a temporary one.
type Home string

// UserHome matches os.homedir in Node.
func UserHome() (Home, error) {
	if dir, err := os.UserHomeDir(); err == nil {
		return Home(filepath.Clean(dir)), nil
	}
	u, err := user.Current()
	if err != nil {
		return "", err
	}
	return Home(filepath.Clean(u.HomeDir)), nil
}

func (h Home) Dir() string        { return filepath.Join(string(h), ".ollacode") }
func (h Home) UserConfig() string { return filepath.Join(h.Dir(), "config.json") }
func (h Home) Skills() string     { return filepath.Join(h.Dir(), "skills") }
func (h Home) Sessions() string   { return filepath.Join(h.Dir(), "sessions") }

func ProjectConfig(cwd string) string { return filepath.Join(cwd, ".ollacode", "config.json") }

var homePrefix = regexp.MustCompile(`^~($|[\\/])`)

// Expand replaces a leading ~ with the home directory.
func (h Home) Expand(p string) string {
	if homePrefix.MatchString(p) {
		return string(h) + p[1:]
	}
	return p
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// ProjectKey identifies a project by its real path.
func ProjectKey(cwd string) (string, error) {
	root, err := jscompat.Realpath(cwd)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		root = jscompat.Lower(root)
	}
	return digest([]byte(root)), nil
}

// Storage is the per-project location of one kind of data.
func (h Home) Storage(cwd, kind string) (string, error) {
	key, err := ProjectKey(cwd)
	if err != nil {
		return "", err
	}
	if kind == "teams" {
		key = key[:16]
	}
	return filepath.Join(h.Dir(), kind, key), nil
}

func stamp(cwd string) (string, error) {
	data, err := os.ReadFile(ProjectConfig(cwd))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	return digest(data), nil
}

// Trusted reports whether the user allowed the current content of the project settings.
func (h Home) Trusted(cwd string) bool {
	file, err := h.Storage(cwd, "trust")
	if err != nil {
		return false
	}
	saved, err := atomicfile.Read(file)
	if err != nil {
		return false
	}
	now, err := stamp(cwd)
	return err == nil && string(saved) == now
}

// Trust runs "ollacode trust [allow|revoke|status]" and returns the status line.
func (h Home) Trust(cwd, action string) (string, error) {
	file, err := h.Storage(cwd, "trust")
	if err != nil {
		return "", err
	}
	switch action {
	case "allow":
		s, err := stamp(cwd)
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			return "", err
		}
		if err := atomicfile.Write(file, []byte(s), 0o600); err != nil {
			return "", err
		}
	case "revoke":
		if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
	case "", "status":
	default:
		return "", errors.New("ollacode trust [allow|revoke|status]")
	}
	state := "프로젝트 설정 무시"
	if h.Trusted(cwd) {
		state = "프로젝트 설정 허용"
	}
	return cwd + " · " + state + " · 승인 권한은 사용자 설정을 따릅니다.", nil
}
